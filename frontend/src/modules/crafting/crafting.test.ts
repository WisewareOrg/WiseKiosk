import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, CraftingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { modules } from '../../lib/modules';
import { readCrafting } from './crafting';

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** The configuration a placement carries: each craft's count, with a window no smaller than it. */
const configuration = (counts: Record<CraftingCraft, number>) =>
  Object.fromEntries(
    CRAFTS.map((craft) => [craft, { count: counts[craft], from_newest: counts[craft] + 4 }]),
  ) as unknown as ModuleOptions;
const one = { knitting: 1, sewing: 1, quilting: 1 };
const largest = { knitting: 16, sewing: 16, quilting: 16 };

/** One place's answer, given `afterMs` into its request on the fake clock; with no reply, it is held until its deadline cuts it. */
type Answer = { reply?: () => Response; afterMs?: number };

/** A 200 carrying a card titled `title`, its photo the platform's own base64 of `photo`'s bytes. */
const card = (title: string, afterMs = 0, photo = title): Answer => ({
  afterMs,
  reply: () => Response.json({ title, mediaType: 'image/jpeg', photo: Buffer.from(photo).toString('base64') } satisfies CraftingPayload),
});
const none: Answer = { reply: () => new Response(null, { status: 204 }) };
const failureBody = (message: string) => ({ module: 'crafting', cause: 'upstream-status', message }) satisfies UpstreamFailure;
const failing = (status = 502, message = 'down'): Answer => ({ reply: () => Response.json(failureBody(message), { status }) });
const rejected = (reason: () => unknown): Answer => ({
  reply: () => {
    throw reason();
  },
});
const never: Answer = {};
/** A 200 whose photo is not base64, so the page cannot decode it: an unanswered place. */
const undecodable: Answer = { reply: () => Response.json({ title: 't', mediaType: 'image/jpeg', photo: '!' }) };

const network = () => new TypeError('network');
const timedOut = () => new DOMException('the request’s deadline', 'TimeoutError');

/** The page's surroundings for one case: a fake clock, its photo box, its route, its object URLs. */
class Stand {
  /** Each place's answer, by `craft/position`; a place with none answers a card titled `craft-position` after `afterMs`, its photo new on each pass. */
  answers = new Map<string, Answer>();
  afterMs = 0;
  passes = 0;
  /** The document's font loading. */
  fonts = { ready: Promise.resolve() as Promise<unknown> };
  asked: CraftingRequest[] = [];
  /** The requests the route holds unanswered, and the most it held at once. */
  outstanding = 0;
  peakOutstanding = 0;
  created: string[] = [];
  revoked: string[] = [];

  install() {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    vi.stubGlobal('document', {
      fonts: this.fonts,
      querySelector: (selector: string) => (selector === '[data-crafting-photo]' ? { getBoundingClientRect: () => ({ width: 300.5, height: 200.5 }) } : null),
    });
    vi.stubGlobal('devicePixelRatio', 1);
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const deadline = new AbortController();
      setTimeout(() => deadline.abort(timedOut()), ms);
      return deadline.signal;
    });
    vi.stubGlobal('fetch', async (_input: RequestInfo | URL, init?: RequestInit) => {
      const asked = JSON.parse(String(init?.body)) as CraftingRequest;
      this.asked.push(asked);
      this.peakOutstanding = Math.max(this.peakOutstanding, ++this.outstanding);
      const name = `${asked.craft}-${asked.position}`;
      const answer = this.answers.get(`${asked.craft}/${asked.position}`) ?? card(name, this.afterMs, `${name}/${this.passes}`);
      await new Promise((resolve, reject) => {
        if (answer.reply) setTimeout(resolve, answer.afterMs ?? 0);
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason));
      }).finally(() => this.outstanding--);
      return answer.reply!();
    });
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => this.created[this.created.push(`blob:test/${this.created.length}`) - 1]);
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation((url) => void this.revoked.push(url));
  }

  /** Stages the answer for one place. */
  answer(craft: CraftingCraft, position: number, answer: Answer) {
    this.answers.set(`${craft}/${position}`, answer);
  }

  /** Runs one whole read of `config` as the host calls it, under a host signal its deadline aborts, and returns what it settled with or threw. */
  async pass(config: ModuleOptions): Promise<unknown> {
    this.passes++;
    const host = new AbortController();
    setTimeout(() => host.abort(), REQUEST_TIMEOUT_MS);
    const settled = modules.crafting.read!(config, { signal: host.signal }).catch((error: unknown) => error);
    await vi.runAllTimersAsync();
    return settled;
  }

  /** The object URLs made and not yet revoked. */
  live() {
    return this.created.length - this.revoked.length;
  }
}

let stand: Stand;

beforeEach(() => {
  stand = new Stand();
  stand.install();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** The wordings, by why the craft's first place has no project, are literals on purpose: a test that derived them from the code would pass on any wording. */
const WORDING = {
  knitting: { failed: 'Knitting feed unavailable', none: 'No knitting project to show', unread: 'Knitting not loaded' },
  sewing: { failed: 'Sewing feed unavailable', none: 'No sewing project to show', unread: 'Sewing not loaded' },
  quilting: { failed: 'Quilting feed unavailable', none: 'No quilting project to show', unread: 'Quilting not loaded' },
} as const;
/** Each entry carries its place, its index in the ask order. */
const failure = (place: number, craft: CraftingCraft, why: keyof (typeof WORDING)[CraftingCraft]) => ({ available: false, place, craft, message: WORDING[craft][why] });
const shown = (place: number, craft: CraftingCraft, position: number, url: string) => ({ available: true, place, craft, title: `${craft}-${position}`, photo: url });
const reading = (...entries: unknown[]) => ({ status: 200, data: { entries } });

describe('the crafting reading', () => {
  it('TST116: shows a craft none of whose places comes back as its failure in its first place, and the crafts interleaved by position', async () => {
    stand.answer('knitting', 1, rejected(network));
    stand.answer('sewing', 1, undecodable);
    stand.answer('sewing', 2, none);
    stand.answer('sewing', 3, failing());
    stand.answer('quilting', 2, failing());
    stand.answer('quilting', 3, none);

    const answer = await stand.pass(configuration({ knitting: 4, sewing: 3, quilting: 3 }));

    const [q1, k2, k3, k4] = stand.created;
    expect(answer).toEqual(reading(failure(1, 'sewing', 'unread'), shown(2, 'quilting', 1, q1), shown(3, 'knitting', 2, k2), shown(6, 'knitting', 3, k3), shown(9, 'knitting', 4, k4)));
  });

  it('TST116: a read in which one place answers as having none and every other fails shows each craft as its failure', async () => {
    stand.answer('knitting', 1, none);
    stand.answer('sewing', 1, failing(502, 'A'));
    stand.answer('quilting', 1, failing(502, 'B'));

    const answer = await stand.pass(configuration(one));

    expect(answer).toEqual(reading(failure(0, 'knitting', 'none'), failure(1, 'sewing', 'failed'), failure(2, 'quilting', 'failed')));
  });

  it('TST105: hands on every place of a cold read at the largest count, each answered just inside the time the framework gives one read', async () => {
    stand.afterMs = REQUEST_TIMEOUT_MS - 1;

    const answer = await stand.pass(configuration(largest));

    const everyPlace = stand.created.map((url, at) => shown(at, CRAFTS[at % 3], Math.floor(at / 3) + 1, url));
    expect(everyPlace, 'a project for each of the 48 places').toHaveLength(48);
    expect(answer).toEqual(reading(...everyPlace));
  });

  // Each craft's count and window are the places asked of it, and three crafts hold the same two
  // numeric fields: a swap between them compiles clean, so each takes a distinct value. The Stand's
  // box is 300.5 × 200.5, so each side asked is floored on its own.
  it('TST096: asks for each craft’s places by its own count and window, and for no other', async () => {
    await stand.pass({
      rotation_interval_seconds: 11,
      knitting: { count: 1, from_newest: 2 },
      sewing: { count: 3, from_newest: 4 },
      quilting: { count: 5, from_newest: 6 },
    });

    expect(stand.asked).toEqual([
      { craft: 'knitting', position: 1, fromNewest: 2, width: 300, height: 200 },
      { craft: 'sewing', position: 1, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 1, fromNewest: 6, width: 300, height: 200 },
      { craft: 'sewing', position: 2, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 2, fromNewest: 6, width: 300, height: 200 },
      { craft: 'sewing', position: 3, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 3, fromNewest: 6, width: 300, height: 200 },
      { craft: 'quilting', position: 4, fromNewest: 6, width: 300, height: 200 },
      { craft: 'quilting', position: 5, fromNewest: 6, width: 300, height: 200 },
    ]);
  });

  it('TST096: asks every other place on the read, one at a time, whatever one place’s answer does, leaving out the place that never answers', async () => {
    stand.answer('sewing', 1, never);

    const answer = await stand.pass(configuration({ knitting: 2, sewing: 1, quilting: 1 }));

    expect(stand.asked, 'every place was asked').toHaveLength(4);
    expect(stand.peakOutstanding, 'requests outstanding at once, the one its deadline cut included').toBe(1);
    const [k1, q1, k2] = stand.created;
    expect(answer).toEqual(reading(shown(0, 'knitting', 1, k1), failure(1, 'sewing', 'unread'), shown(2, 'quilting', 1, q1), shown(3, 'knitting', 2, k2)));
  });

  it('a read begun while the placement’s pass is running sends nothing and settles with that pass’s reading', async () => {
    const config = configuration(one);

    const [first, joined] = [readCrafting(config), readCrafting(config)];
    await vi.runAllTimersAsync();
    const askedByTheTwo = stand.asked.length;
    await stand.pass(config);

    expect(await joined, 'the joined read settles with the running pass’s reading').toBe(await first);
    expect(askedByTheTwo, 'the placement asked its three places once, and the joined read none').toBe(3);
    expect(stand.asked, 'a read begun after the pass ended sends its own requests').toHaveLength(6);
  });

  it('shows a craft’s failure only once every place of the craft has answered', async () => {
    stand.answer('sewing', 1, failing());
    stand.answer('sewing', 2, never);
    const read = readCrafting(configuration({ knitting: 1, sewing: 2, quilting: 1 }));
    const entries = async () => ((await read) as ReturnType<typeof reading>).data.entries;

    await vi.advanceTimersByTimeAsync(REQUEST_TIMEOUT_MS - 1);
    const whileItsSecondIsAsked = await entries();
    await vi.runAllTimersAsync();

    const [k1, q1] = stand.created;
    expect(whileItsSecondIsAsked, 'no sewing turn while its second place is asked').toEqual([shown(0, 'knitting', 1, k1), shown(2, 'quilting', 1, q1)]);
    expect(await entries(), 'sewing’s failure once its second place went unanswered').toEqual([shown(0, 'knitting', 1, k1), failure(1, 'sewing', 'failed'), shown(2, 'quilting', 1, q1)]);
  });

  it('stays loading until a place that came back leaves something to draw', async () => {
    stand.answer('knitting', 1, none);
    stand.answer('sewing', 1, { ...failing(), afterMs: 1000 });
    let settled = false;
    const read = readCrafting(configuration({ knitting: 2, sewing: 1, quilting: 1 }));
    void read.then(() => (settled = true));

    await vi.advanceTimersByTimeAsync(999);
    const settledWithNothingToDraw = settled;
    await vi.runAllTimersAsync();

    const [q1, k2] = stand.created;
    expect(settledWithNothingToDraw, 'settled with knitting 1 back as having none and knitting 2 still to ask').toBe(false);
    expect(await read, 'settled once sewing’s failure could be drawn').toEqual(reading(failure(1, 'sewing', 'failed'), shown(2, 'quilting', 1, q1), shown(3, 'knitting', 2, k2)));
  });

  it('rejects a read whose pass throws, and a later read is not joined to it', async () => {
    stand.fonts.ready = Promise.reject(new Error('the fonts failed'));
    const config = configuration(one);

    const answer = await stand.pass(config);
    stand.fonts.ready = Promise.resolve();
    await stand.pass(config);

    expect(answer, 'the read whose pass threw').toEqual(expect.any(Error));
    expect(stand.asked, 'the later read, not joined to the thrown pass, asks its three places').toHaveLength(3);
  });

  it.each([
    ['resolves with the first failing answer in ask order, unchanged', [rejected(network), failing(502, 'A'), failing(503, 'B')], { status: 502, data: failureBody('A'), headers: expect.any(Headers) }],
    ['rejects when every answer threw', [rejected(timedOut), rejected(network), rejected(network)], expect.any(Error)],
  ])('when no place comes back with a project or as having none, it %s', async (_name, answers, expected) => {
    CRAFTS.forEach((craft, at) => stand.answer(craft, 1, answers[at]));

    const answer = await stand.pass(configuration(one));

    expect(answer).toEqual(expected);
    expect(stand.created, 'no object URL was made').toEqual([]);
  });

  it('revokes a place’s object URL once its next answer replaces it, a failure included', async () => {
    const config = configuration(one);
    await stand.pass(config);
    for (const craft of CRAFTS) stand.answer(craft, 1, failing());

    await stand.pass(config);

    expect(stand.revoked, 'the first pass’s URLs, each replaced by a failure').toEqual(stand.created.slice(0, 3));
  });

  it('TST118: holds no more photos after many reads at the largest count than after the first', async () => {
    const config = configuration(largest);
    await stand.pass(config);
    const afterTheFirst = stand.live();
    expect(afterTheFirst, 'the first read holds a photo for each place').toBe(48);

    for (let read = 2; read <= 5; read++) await stand.pass(config);

    expect(stand.live(), 'photos held after the fifth read, each read bringing every place a new one').toBeLessThanOrEqual(afterTheFirst);
  });
});
