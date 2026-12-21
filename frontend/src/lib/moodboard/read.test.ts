import { describe, expect, test, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import { REQUEST_TIMEOUT_MS } from '../liveness';
import { base64, failing as sharedFailing, network, never, none, ReadMock, rejected } from '../../../tests/unit/read-mock';
import { createPlaceReader, objectUrls, type Place } from './read';

/** The shared place reader against itself, over a mock module: its asks are named places, its card is the object URL of the photo the route answered. */

type Ask = { name: string };
type Card = { name: string; url: string };
type Failure = { status: number; message: string };
type Entry = { place: number; name: string; url: string };
type Reading = { status: 200; data: { entries: readonly Entry[] } };
type Places = ReadonlyMap<number, Place<Card, Failure>>;

const NAMES = ['a', 'b', 'c'];
const config = () => ({}) as ModuleOptions;
const failing = (status = 502) => sharedFailing('mock', status);
/** A place answered with a photo of its own `afterMs` into its request. */
const cardAfter = (afterMs: number) => ({ afterMs, reply: () => Response.json({ photo: base64('late') }) });

/** A module whose route is one POST per place to `post`, whose entries are its cards and its failures, and which keeps the places it was last handed in `seen`. */
function spec(names: readonly string[], post: typeof fetch, seen: { places?: Places }) {
  return {
    asks: () => names.map((name) => ({ name })),
    async fetch(ask: Ask, box: { width: number; height: number }, signal: AbortSignal) {
      const answer = await post('/api/mock', { method: 'POST', body: JSON.stringify({ ...ask, ...box }), signal });
      if (answer.status === 204) return { kind: 'none' } as const;
      if (answer.status !== 200) return { kind: 'failed', failure: { status: answer.status, message: ask.name } } as const;
      const [url] = objectUrls([((await answer.json()) as { photo: string }).photo], 'image/jpeg');
      return { kind: 'card', card: { name: ask.name, url } } as const;
    },
    release: (card: Card) => URL.revokeObjectURL(card.url),
    entries(places: Places, asks: readonly Ask[]): Entry[] {
      seen.places = places;
      return asks.flatMap((ask, place) => {
        const answer = places.get(place);
        if (answer?.kind === 'failed') return [{ place, name: ask.name, url: '' }];
        return answer?.kind === 'card' ? [{ place, name: ask.name, url: answer.card.url }] : [];
      });
    },
  };
}

/** A reader over `names` and its route `post`, the page's mocked surroundings installed: the mock, the read, and the places the reader last handed its entries. */
type Reader = { mock: ReadMock<Ask>; read: (config: ModuleOptions) => Promise<unknown>; places: () => Places | undefined };

const it = test.extend<{ reader: (names?: readonly string[], post?: typeof fetch) => Reader }>({
  // eslint-disable-next-line no-empty-pattern -- Vitest requires the destructuring form even when a fixture depends on none of the others
  reader: async ({}, use) =>
    use((names = NAMES, post = (input, init) => fetch(input, init)) => {
      const seen: { places?: Places } = {};
      const { read, photoBox } = createPlaceReader(spec(names, post, seen));
      const mock = new ReadMock<Ask>({ read, photoBox, keyOf: (body) => body.name, defaultReply: (key, pass) => Response.json({ photo: base64(`${key}/${pass}`) }) });
      mock.install();
      return { mock, read, places: () => seen.places };
    }),
});

describe('the place reader', () => {
  it('a later pass on which every place fails hands on the first failure, not the earlier reading', async ({ reader }) => {
    const { mock } = reader();
    const same = config();
    await mock.pass(same);
    mock.answer('a', failing(502));
    mock.answer('b', failing(503));
    mock.answer('c', failing(504));

    const answer = await mock.pass(same);

    expect(answer, 'the first place’s failure').toEqual({ status: 502, message: 'a' });
  });

  it.for([
    { name: 'every ask throws', fails: (mock: ReadMock<Ask>) => NAMES.forEach((name) => mock.answer(name, rejected(network))), settles: new Error('no card request was answered') },
    { name: 'the fonts fail', fails: (mock: ReadMock<Ask>) => (mock.fonts.ready = Promise.reject(new Error('fonts failed'))), settles: new Error('fonts failed') },
  ])('a pass in which nothing comes back and nothing fails rejects, and the next read starts afresh: $name', async ({ fails, settles }, { reader }) => {
    const { mock } = reader();
    const same = config();
    fails(mock);
    const failed = await mock.pass(same);
    mock.answers.clear();
    mock.fonts.ready = Promise.resolve();
    const asked = mock.asked.length;

    const next = await mock.pass(same);

    expect(failed, 'the pass rejects').toEqual(settles);
    expect(mock.asked.length - asked, 'the next read asked its three places').toBe(3);
    expect(next, 'and settled with a reading').toMatchObject({ status: 200 });
  });

  it('hands the reading on as each place answers, behind a first that never does, keeping an answer just inside its deadline and cutting one at it', async ({ reader }) => {
    let handed: Reading | undefined;
    let shownWhenEIsAsked: string[] | undefined;
    const { mock, read, places } = reader(['a', 'b', 'c', 'd', 'e'], (input, init) => {
      if (JSON.parse(init?.body as string).name === 'e') shownWhenEIsAsked = handed?.data.entries.map((entry) => entry.name);
      return fetch(input, init);
    });
    mock.answer('a', never);
    mock.answer('b', failing());
    mock.answer('c', none);
    mock.answer('d', cardAfter(REQUEST_TIMEOUT_MS - 1));
    mock.answer('e', cardAfter(REQUEST_TIMEOUT_MS));
    const same = config();
    mock.mount(same);

    const running = read(same).then((reading) => (handed = reading as Reading));
    await vi.runAllTimersAsync();
    await running;

    expect(shownWhenEIsAsked, 'b’s failure and d’s card were handed on before e was asked').toEqual(['b', 'd']);
    expect(places()?.get(0)?.kind, 'a, never answering, is cut at its deadline').toBe('unread');
    expect(places()?.get(3)?.kind, 'd, answering 1 ms inside its deadline, is kept').toBe('card');
    expect(places()?.get(4)?.kind, 'e, answering at its deadline, is cut').toBe('unread');
  });

  it('asks for the box its photo element is drawn in, in device pixels rounded down, once the fonts are in', async ({ reader }) => {
    const { mock, read } = reader();
    vi.stubGlobal('devicePixelRatio', 1.5);
    let fontsIn!: (value: unknown) => void;
    mock.fonts.ready = new Promise((resolve) => (fontsIn = resolve));
    const same = config();
    mock.mount(same);
    const running = read(same);

    await vi.advanceTimersByTimeAsync(1_000);
    const askedBeforeTheFonts = mock.asked.length;
    fontsIn(undefined);
    await vi.runAllTimersAsync();
    await running;

    expect(askedBeforeTheFonts, 'nothing is asked while the fonts are loading').toBe(0);
    expect(
      (mock.asked as (Ask & { width: number; height: number })[]).map(({ width, height }) => `${width}×${height}`),
      'each place at 300.5 × 200.5 drawn at a ratio of 1.5, 450.75 × 300.75, rounded down',
    ).toEqual(Array(3).fill('450×300'));
  });

  it('releases a place’s card when the next pass replaces it', async ({ reader }) => {
    const { mock } = reader();
    const same = config();
    await mock.pass(same);
    const first = [...mock.created];

    await mock.pass(same);

    expect(mock.revoked, 'every card of the first pass, and none of the second').toEqual(first);
  });

  it('keeps each place’s last answer in the reading until the next pass answers it', async ({ reader }) => {
    const { mock, read } = reader();
    const same = config();
    const reading = (await mock.pass(same)) as Reading;
    const [, , lastOfC] = reading.data.entries.map((entry) => entry.url);
    mock.answer('c', never);

    void read(same);
    await vi.advanceTimersByTimeAsync(REQUEST_TIMEOUT_MS / 2);

    expect(reading.data.entries.map((entry) => entry.name), 'every place is in the reading while c is still asked').toEqual(NAMES);
    expect(reading.data.entries[2].url, 'c keeps the card of the pass before').toBe(lastOfC);
  });

  it('standing down aborts the running pass, releases every card it holds, and writes no answer that arrives after', async ({ reader }) => {
    let holding = false;
    const signals: AbortSignal[] = [];
    const opens: (() => void)[] = [];
    const { mock, read } = reader(NAMES, async (input, init) => {
      if (!holding) return JSON.parse(init?.body as string).name === 'b' ? new Response(null, { status: 204 }) : fetch(input, init);
      signals.push(init?.signal as AbortSignal);
      await new Promise<void>((resolve) => opens.push(resolve));
      return Response.json({ photo: base64('late') });
    });
    const same = config();
    const reading = (await mock.pass(same)) as Reading;
    expect(reading.data.entries, 'two cards held after the first pass, place b answering none').toHaveLength(2);
    holding = true;
    const running = read(same).catch((error: unknown) => error);
    await vi.advanceTimersByTimeAsync(10);

    mock.standDown();
    const runningSignals = signals.length;
    const abortedAtStandDown = signals.filter((signal) => signal.aborted).length;
    for (const open of opens) open();
    await vi.runAllTimersAsync();
    const settled = await running;

    expect(runningSignals, 'a request was running when the placement stood down').toBeGreaterThan(0);
    expect(abortedAtStandDown, 'and every one was aborted').toBe(runningSignals);
    expect(settled, 'the read rejects, for the torn-down host to discard').toBeInstanceOf(Error);
    expect([...mock.revoked].sort(), 'every photo made was released, the one that arrived late included').toEqual([...mock.created].sort());
    expect(reading.data.entries, 'and the placement holds nothing').toEqual([]);
  });

  it('rejects a read while no photo element is registered', async ({ reader }) => {
    const { mock } = reader();

    const answer = await mock.pass(config(), { mounted: false });

    expect(answer, 'the read rejects').toBeInstanceOf(Error);
    expect(mock.asked, 'nothing was asked').toEqual([]);
  });

  it('revokes the photos already made when one cannot be', ({ reader }) => {
    const { mock } = reader();
    const made = () => objectUrls([base64('one'), base64('two'), '!'], 'image/jpeg');

    expect(made, 'a photo that cannot be made throws').toThrow();
    expect(mock.created, 'two photos were made before the third failed').toHaveLength(2);
    expect(mock.revoked, 'and both were revoked').toEqual(mock.created);
  });

  it('reads a place whose photos cannot all be made as not answered', async ({ reader }) => {
    const { mock, places } = reader(['a'], async () => Response.json({ photo: '!' }));

    await mock.pass(config());

    expect(places()?.get(0), 'a place whose photos could not all be made').toEqual({ kind: 'unread' });
  });
});
