import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import { failing as sharedFailing, rejected, network, Stand } from '../../../tests/unit/read-stand';
import { createPlaceReader, objectUrls, type Place } from './read';

/** The shared place reader against itself, over a fake module: its asks are named places, its card is the object URL of the photo the route answered. */

type Ask = { name: string };
type Card = { name: string; url: string };
type Failure = { status: number; message: string };
type Entry = { place: number; name: string; url: string };

const NAMES = ['a', 'b', 'c'];
const config = () => ({}) as ModuleOptions;

const standOptions = {
  keyOf: (body: Ask) => body.name,
  defaultReply: (key: string, pass: number) => Response.json({ photo: Buffer.from(`${key}/${pass}`).toString('base64') }),
};
let stand: Stand<Ask>;
let read: (config: ModuleOptions) => Promise<unknown>;

/** The places the reader last handed `entries`, so a test reads how it classified each. */
let lastPlaces: ReadonlyMap<number, Place<Card, Failure>>;

/** A module whose route is one POST per place and whose entries are its cards. */
const spec = (names: readonly string[] = NAMES, post: typeof fetch = (input, init) => fetch(input, init)) => ({
  asks: () => names.map((name) => ({ name })),
  async fetch(ask: Ask, box: { width: number; height: number }, signal: AbortSignal) {
    const answer = await post('/api/fake', { method: 'POST', body: JSON.stringify({ ...ask, ...box }), signal });
    if (answer.status === 204) return { kind: 'none' } as const;
    if (answer.status !== 200) return { kind: 'failed', failure: { status: answer.status, message: ask.name } } as const;
    const [url] = objectUrls([((await answer.json()) as { photo: string }).photo], 'image/jpeg');
    return { kind: 'card', card: { name: ask.name, url } } as const;
  },
  release: (card: Card) => URL.revokeObjectURL(card.url),
  entries(places: ReadonlyMap<number, Place<Card, Failure>>, asks: readonly Ask[]): Entry[] {
    lastPlaces = places;
    return asks.flatMap((ask, place) => {
      const answer = places.get(place);
      if (answer?.kind === 'failed') return [{ place, name: ask.name, url: '' }];
      return answer?.kind === 'card' ? [{ place, name: ask.name, url: answer.card.url }] : [];
    });
  },
});

const failing = (status = 502) => sharedFailing('fake', status);

/** A stand over a reader of `spec`'s places. */
const standOf = (places = spec()) => {
  const reader = createPlaceReader(places);
  const { photoBox } = reader;
  read = reader.read;
  stand = new Stand({ ...standOptions, read, photoBox });
  stand.install();
};

beforeEach(() => standOf());

describe('the place reader', () => {
  it('a later pass on which every place fails hands on the first failure, not the earlier reading', async () => {
    const same = config();
    await stand.pass(same);
    stand.answer('a', failing(502));
    stand.answer('b', failing(503));
    stand.answer('c', failing(504));

    const answer = await stand.pass(same);

    expect(answer, 'the first place’s failure').toEqual({ status: 502, message: 'a' });
  });

  it('a pass in which nothing comes back and nothing fails rejects, fonts failing included, and the next read starts afresh', async () => {
    const same = config();
    for (const name of NAMES) stand.answer(name, rejected(network));
    const unanswered = await stand.pass(same);
    stand.answers.clear();
    stand.fonts.ready = Promise.reject(new Error('fonts failed'));
    const unfonted = await stand.pass(same);
    stand.fonts.ready = Promise.resolve();
    const asked = stand.asked.length;

    const next = await stand.pass(same);

    expect(unanswered, 'every ask threw').toEqual(new Error('no card request was answered'));
    expect(unfonted, 'the fonts failed').toEqual(new Error('fonts failed'));
    expect(stand.asked.length - asked, 'the next read asked its three places').toBe(3);
    expect(next, 'and settled with a reading').toMatchObject({ status: 200 });
  });

  it('standing down aborts the running pass, releases every card it holds, and writes no answer that arrives after', async () => {
    let holding = false;
    const signals: AbortSignal[] = [];
    const opens: (() => void)[] = [];
    standOf(
      spec(NAMES, async (input, init) => {
        if (!holding) return JSON.parse(init?.body as string).name === 'b' ? new Response(null, { status: 204 }) : fetch(input, init);
        signals.push(init?.signal as AbortSignal);
        await new Promise<void>((resolve) => opens.push(resolve));
        return Response.json({ photo: Buffer.from('late').toString('base64') });
      }),
    );
    const same = config();
    const reading = (await stand.pass(same)) as { data: { entries: readonly Entry[] } };
    expect(reading.data.entries, 'two cards held after the first pass, place b answering none').toHaveLength(2);
    holding = true;
    const running = read(same).catch((error: unknown) => error);
    await vi.advanceTimersByTimeAsync(10);

    stand.standDown();
    const abortedAtStandDown = signals.length > 0 && signals.every((signal) => signal.aborted);
    for (const open of opens) open();
    await vi.runAllTimersAsync();
    const settled = await running;

    expect(abortedAtStandDown, 'every request running when the placement stood down was aborted').toBe(true);
    expect(settled, 'the read rejects, for the torn-down host to discard').toBeInstanceOf(Error);
    expect([...stand.revoked].sort(), 'every photo made was released, the one that arrived late included').toEqual([...stand.created].sort());
    expect(reading.data.entries, 'and the placement holds nothing').toEqual([]);
  });

  it('rejects a read while no photo element is registered', async () => {
    const answer = await stand.pass(config(), { mounted: false });

    expect(answer, 'the read rejects').toBeInstanceOf(Error);
    expect(stand.asked, 'nothing was asked').toEqual([]);
  });

  it('revokes the photos already made when one cannot be', () => {
    const made = () => objectUrls([Buffer.from('one').toString('base64'), Buffer.from('two').toString('base64'), '!'], 'image/jpeg');

    expect(made, 'a photo that cannot be made throws').toThrow();
    expect(stand.created, 'two photos were made before the third failed').toHaveLength(2);
    expect(stand.revoked, 'and both were revoked').toEqual(stand.created);
  });

  it('reads a place whose photos cannot all be made as not answered', async () => {
    standOf(spec(['a'], async () => Response.json({ photo: '!' })));

    await stand.pass(config());

    expect(lastPlaces.get(0), 'a place whose photos could not all be made').toEqual({ kind: 'unread' });
  });
});
