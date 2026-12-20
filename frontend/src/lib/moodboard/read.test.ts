import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import { failing as sharedFailing, never, none, rejected, network, Stand } from '../../../tests/unit/read-stand';
import { REQUEST_TIMEOUT_MS } from '../liveness';
import { createPlaceReader, objectUrls, type Place } from './read';

/** The shared place reader against itself, over a fake module: its asks are named places, its card is the object URL of the photo the route answered. */

type Ask = { name: string };
type Card = { name: string; url: string };
type Failure = { status: number; message: string };
type Entry = { place: number; name: string; url: string };

const NAMES = ['a', 'b', 'c'];
const config = () => ({}) as ModuleOptions;

const standOptions = {
  selector: '[data-fake-photo]',
  keyOf: (body: Ask) => body.name,
  defaultReply: (key: string, pass: number) => Response.json({ photo: Buffer.from(`${key}/${pass}`).toString('base64') }),
};
let stand: Stand<Ask>;
let read: (config: ModuleOptions) => Promise<unknown>;

/** The places the reader last handed `entries`, so a test reads how it classified each. */
let lastPlaces: ReadonlyMap<number, Place<Card, Failure>>;

/** A module whose route is one POST per place and whose entries are its cards. */
const spec = (names: readonly string[] = NAMES) => ({
  asks: () => names.map((name) => ({ name })),
  boxSelector: '[data-fake-photo]',
  async fetch(ask: Ask, box: { width: number; height: number }, signal: AbortSignal) {
    const answer = await fetch('/api/fake', { method: 'POST', body: JSON.stringify({ ...ask, ...box }), signal });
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
const throws = rejected(network);

beforeEach(() => {
  read = createPlaceReader(spec());
  stand = new Stand({ ...standOptions, read });
  stand.install();
});

describe('the place reader', () => {
  it('SRS102: asks one place at a time, each with its own deadline, so a place that never answers does not cut the ones after it', async () => {
    stand.answer('a', never);

    const answer = await stand.pass(config());

    expect(stand.asked, 'every place was asked').toHaveLength(3);
    expect(stand.peakOutstanding, 'requests outstanding at once, the one its deadline cut included').toBe(1);
    expect(answer).toEqual({ status: 200, data: { entries: [expect.objectContaining({ place: 1, name: 'b' }), expect.objectContaining({ place: 2, name: 'c' })] } });
  });

  it('SRS102: a fetch that throws is that place’s unread, and the places after it are still asked', async () => {
    stand.answer('a', throws);
    stand.answer('b', never);

    await stand.pass(config());

    expect(lastPlaces.get(0), 'a place whose fetch threw').toEqual({ kind: 'unread' });
    expect(lastPlaces.get(1), 'a place whose fetch was cut by its deadline').toEqual({ kind: 'unread' });
    expect(lastPlaces.get(2)?.kind, 'the place after them').toBe('card');
    expect(stand.asked, 'every place was asked').toHaveLength(3);
  });

  it('SRS118: releases a place’s card once its next answer replaces it, a failure included', async () => {
    const same = config();
    await stand.pass(same);
    for (const name of NAMES) stand.answer(name, failing());

    await stand.pass(same);

    expect(stand.revoked, 'the first pass’s object URLs, each replaced by a failure').toEqual(stand.created.slice(0, 3));
  });

  it('SRS102: hands the reading over once something is drawable and a place has come back, not before', async () => {
    stand.answer('a', none);
    stand.answer('b', { ...failing(), afterMs: 1000 });
    let settled = false;
    void read(config()).then(() => (settled = true));

    await vi.advanceTimersByTimeAsync(999);
    const settledWithNothingDrawable = settled;
    await vi.runAllTimersAsync();

    expect(settledWithNothingDrawable, 'a place back as having none and one still asked: nothing to draw').toBe(false);
    expect(settled, 'settled once the second place’s failure could be drawn').toBe(true);
  });

  it('SRS102: settles with the first failure, as the module’s fetch reported it, when no place came back with a card or as having none, though a failure is drawable', async () => {
    stand.answer('a', throws);
    stand.answer('b', failing(502));
    stand.answer('c', failing(503));

    const answer = await stand.pass(config());

    expect(answer).toEqual({ status: 502, message: 'b' });
  });

  it('SRS118: holds no more photos after the last of many reads than after the first', async () => {
    const same = config();
    await stand.pass(same);
    const afterFirst = stand.created.length - stand.revoked.length;

    for (let reads = 1; reads < 6; reads++) await stand.pass(same);

    expect(afterFirst, 'a photo held for each place').toBe(NAMES.length);
    expect(stand.created.length - stand.revoked.length, 'after six reads, each answered with a new photo').toBe(afterFirst);
  });

  it('SRS102: rejects with “no card request was answered” when every ask threw', async () => {
    for (const name of NAMES) stand.answer(name, throws);

    const answer = await stand.pass(config());

    expect(answer).toEqual(new Error('no card request was answered'));
    expect(stand.created, 'no object URL was made').toEqual([]);
  });

  it('SRS081, SRS102: hands on a place answered just inside its own deadline, however long the places before it took', async () => {
    stand.afterMs = REQUEST_TIMEOUT_MS - 1;

    const answer = await stand.pass(config());

    expect(answer).toEqual({ status: 200, data: { entries: NAMES.map((name, place) => expect.objectContaining({ place, name })) } });
  });

  it('SRS081, SRS102: a place answering after the reading was handed over appears in that same reading', async () => {
    stand.answer('c', { afterMs: 1000, reply: () => Response.json({ photo: Buffer.from('c').toString('base64') }) });
    let handed: { data: { entries: readonly Entry[] } } | undefined;
    void read(config()).then((reading) => (handed = reading as typeof handed));

    await vi.advanceTimersByTimeAsync(999);
    const namesAtHandOver = handed?.data.entries.map((entry) => entry.name);
    await vi.runAllTimersAsync();

    expect(namesAtHandOver, 'the reading settled with the two places that had answered').toEqual(['a', 'b']);
    expect(handed?.data.entries.map((entry) => entry.name), 'and the same object follows the third once it answers').toEqual(['a', 'b', 'c']);
  });

  it('asks at the photo’s box in device pixels, each side floored on its own', async () => {
    vi.stubGlobal('devicePixelRatio', 2);
    vi.stubGlobal('document', {
      fonts: stand.fonts,
      querySelector: () => ({ getBoundingClientRect: () => ({ width: 300.25, height: 200.75 }) }),
    });

    await stand.pass(config());

    expect(stand.asked[0]).toMatchObject({ width: 600, height: 401 });
  });

  it('SRS118: a read begun while the placement’s pass is running sends nothing and settles with that pass’s reading', async () => {
    const same = config();

    const [first, joined] = [read(same), read(same)];
    await vi.runAllTimersAsync();
    const askedByTheTwo = stand.asked.length;

    expect(await joined, 'the joined read settles with the running pass’s reading').toBe(await first);
    expect(askedByTheTwo, 'the three places asked once, and the joined read none').toBe(3);
  });

  it('SRS118: a read begun after the pass ended sends its own requests', async () => {
    const same = config();
    await stand.pass(same);

    await stand.pass(same);

    expect(stand.asked, 'three places on each of two passes').toHaveLength(6);
  });

  it('SRS102: rejects when the fonts fail to load, and the next read is not joined to the failed pass', async () => {
    const same = config();
    stand.fonts.ready = Promise.reject(new Error('fonts failed'));
    const failed = await stand.pass(same);
    stand.fonts.ready = Promise.resolve();

    const next = await stand.pass(same);

    expect(failed, 'the read rejects with the fonts’ failure').toEqual(new Error('fonts failed'));
    expect(stand.asked, 'the failed pass asked nothing and the next read asked its three places').toHaveLength(3);
    expect(next, 'and the next read settles with a reading').toMatchObject({ status: 200 });
  });
});

describe('objectUrls', () => {
  it('SRS118, TST150: revokes the URLs it made when a later photo cannot be decoded, and rethrows', () => {
    const photos = [Buffer.from('one').toString('base64'), Buffer.from('two').toString('base64'), '!'];

    const made = () => objectUrls(photos, 'image/jpeg');

    expect(made).toThrow();
    expect(stand.created, 'two photos were made before the third failed').toHaveLength(2);
    expect(stand.revoked, 'and both were revoked').toEqual(stand.created);
  });

  it('SRS118: returns one URL per photo, in order, typed by the media type', () => {
    const urls = objectUrls([Buffer.from('one').toString('base64'), Buffer.from('two').toString('base64')], 'image/png');

    expect(urls).toEqual(stand.created);
    expect(vi.mocked(URL.createObjectURL).mock.calls.map(([blob]) => (blob as Blob).type)).toEqual(['image/png', 'image/png']);
  });
});
