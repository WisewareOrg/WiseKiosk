import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { readCrafting } from './crafting';

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** The configuration a placement carries: each craft's count, with a window no smaller than it. */
const configuration = (counts: Record<CraftingCraft, number>) =>
  Object.fromEntries(
    CRAFTS.map((craft) => [craft, { count: counts[craft], from_newest: counts[craft] + 4 }]),
  ) as unknown as ModuleOptions;
const one = { knitting: 1, sewing: 1, quilting: 1 };

/** One place's answer: what the route says to the request that asked it, or what makes it reject. */
type Answer = () => Response;

/** A 200 carrying a card titled `title`, its photo the platform's own base64 of the title's bytes. */
const card = (title: string): Answer => () =>
  Response.json({ title, mediaType: 'image/png', photo: Buffer.from(title).toString('base64') } satisfies CraftingPayload);
const none: Answer = () => new Response(null, { status: 204 });
const failureBody = (message: string) => ({ module: 'crafting', cause: 'upstream-status', message });
const failing = (status = 502, message = 'down'): Answer => () => Response.json(failureBody(message), { status });
const rejected = (reason: () => unknown): Answer => () => {
  throw reason();
};

const network = () => new TypeError('network');
const timedOut = () => new DOMException('the request’s deadline', 'TimeoutError');

/** The page's surroundings for one case: its wrapper, its device pixel ratio, its route, its object URLs. */
class Stand {
  /** The wrapper's measured width, or null where there is no wrapper. */
  width: number | null = 300;
  /** Each place's answer, by `craft/position`; a place with none answers a card titled `craft-position`. */
  answers = new Map<string, Answer>();
  silent = new Set<string>();
  asked: CraftingRequest[] = [];
  /** The requests the route holds unanswered, and the most it held at once. */
  outstanding = 0;
  peakOutstanding = 0;
  created: string[] = [];
  revoked: string[] = [];

  install() {
    vi.stubGlobal('document', {
      querySelector: (selector: string) =>
        selector === '[data-crafting]' && this.width !== null
          ? { getBoundingClientRect: () => ({ width: this.width }) }
          : null,
    });
    vi.stubGlobal('devicePixelRatio', 1);
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) !== '/api/crafting') throw new Error(`unexpected request to ${String(input)}`);
      init?.signal?.throwIfAborted();
      const asked = JSON.parse(String(init?.body)) as CraftingRequest;
      this.asked.push(asked);
      this.peakOutstanding = Math.max(this.peakOutstanding, ++this.outstanding);
      // Every answer is held open across a macrotask, so a request issued before it returned overlaps it; a silent place is held until the request is aborted, as a real fetch is.
      await new Promise((resolve, reject) => {
        if (!this.silent.has(`${asked.craft}/${asked.position}`)) setTimeout(resolve, 0);
        init?.signal?.addEventListener('abort', () => reject(init.signal?.reason));
      }).finally(() => this.outstanding--);
      const response = (this.answers.get(`${asked.craft}/${asked.position}`) ?? card(`${asked.craft}-${asked.position}`))();
      init?.signal?.throwIfAborted();
      return response;
    });
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => this.created[this.created.push(`blob:test/${this.created.length}`) - 1]);
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation((url) => void this.revoked.push(url));
  }

  /** Stages the answer for one place. */
  answer(craft: CraftingCraft, position: number, answer: Answer) {
    this.answers.set(`${craft}/${position}`, answer);
  }
}

let stand: Stand;

beforeEach(() => {
  stand = new Stand();
  stand.install();
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** The wordings, by why the craft's first place has no project, are literals on purpose: a test that derived them from the code would pass on any wording. */
const WORDING = {
  knitting: { failed: 'Knitting feed unavailable', none: 'No knitting project to show', unread: 'Knitting not loaded' },
  sewing: { failed: 'Sewing feed unavailable', none: 'No sewing project to show', unread: 'Sewing not loaded' },
  quilting: { failed: 'Quilting feed unavailable', none: 'No quilting project to show', unread: 'Quilting not loaded' },
} as const;
const failure = (craft: CraftingCraft, why: keyof (typeof WORDING)[CraftingCraft]) => ({ available: false, craft, message: WORDING[craft][why] });
const shown = (craft: CraftingCraft, position: number, url: string) => ({ available: true, craft, title: `${craft}-${position}`, photo: url });

describe('the crafting reading', () => {
  it('TST116: shows a craft none of whose places comes back as its failure in its first place, and the crafts interleaved by position', async () => {
    stand.answer('knitting', 1, rejected(network));
    stand.answer('sewing', 1, none);
    stand.answer('sewing', 2, failing());
    stand.answer('sewing', 3, rejected(timedOut));
    stand.answer('quilting', 2, failing());
    stand.answer('quilting', 3, none);

    const answer = await readCrafting(configuration({ knitting: 4, sewing: 3, quilting: 3 }));

    expect(answer).toEqual({
      status: 200,
      data: [
        failure('sewing', 'none'),
        shown('quilting', 1, stand.created[0]),
        shown('knitting', 2, stand.created[1]),
        shown('knitting', 3, stand.created[2]),
        shown('knitting', 4, stand.created[3]),
      ],
    });
  });

  it('TST116: a read in which one place answers as having none and every other fails shows each craft as its failure', async () => {
    stand.answer('knitting', 1, none);
    stand.answer('sewing', 1, failing(502, 'A'));
    stand.answer('quilting', 1, failing(502, 'B'));

    const answer = await readCrafting(configuration(one));

    expect(answer).toEqual({ status: 200, data: [failure('knitting', 'none'), failure('sewing', 'failed'), failure('quilting', 'failed')] });
  });

  it('TST099: a place the read’s deadline leaves unanswered is left out, and every later place is still asked', async () => {
    let now = 0;
    vi.spyOn(performance, 'now').mockImplementation(() => now);
    const timeouts: { at: number; ms: number; cut: AbortController }[] = [];
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const cut = new AbortController();
      timeouts.push({ at: now, ms, cut });
      return cut.signal;
    });
    stand.answer('sewing', 1, () => {
      now += REQUEST_TIMEOUT_MS / 2;
      if (REQUEST_TIMEOUT_MS / 2 > (timeouts.at(-1)?.ms ?? Infinity)) timeouts.at(-1)?.cut.abort();
      return card('sewing-1')();
    });

    const answer = await readCrafting(configuration({ knitting: 2, sewing: 1, quilting: 1 }));

    expect(REQUEST_TIMEOUT_MS, 'the read deadline is within the 35 s TST123’s anchor row leaves').toBeLessThanOrEqual(35_000);
    expect(stand.asked, 'every place was asked').toHaveLength(4);
    expect(Math.max(...timeouts.map(({ at, ms }) => at + ms)), 'no share ends past the read’s deadline').toBeLessThanOrEqual(REQUEST_TIMEOUT_MS);
    const [k1, q1, k2] = stand.created;
    expect(answer).toEqual({ status: 200, data: [shown('knitting', 1, k1), failure('sewing', 'unread'), shown('quilting', 1, q1), shown('knitting', 2, k2)] });
  });

  it('TST118: asks for one card at a time, never a second while one is outstanding, one given up on included', async () => {
    const timeout = AbortSignal.timeout.bind(AbortSignal);
    vi.spyOn(AbortSignal, 'timeout').mockImplementation(() => timeout(20));
    stand.silent.add('sewing/1');

    await readCrafting(configuration({ knitting: 2, sewing: 1, quilting: 1 }));

    expect(stand.asked, 'every place was asked').toHaveLength(4);
    expect(stand.peakOutstanding, 'requests outstanding at once').toBe(1);
  });

  it('TST118: a read begun while the placement’s read is running sends nothing and settles with that read’s reading', async () => {
    const [configA, configB] = [configuration(one), configuration(one)];

    const [first, joined] = await Promise.all([readCrafting(configA), readCrafting(configA), readCrafting(configB)]);
    const askedByTheThree = stand.asked.length;
    await readCrafting(configA);

    expect(joined, 'the joined read settles with the running read’s reading').toBe(first);
    expect(askedByTheThree, 'each placement asked its three places once, and the joined read none').toBe(6);
    expect(stand.asked, 'a read begun after the first settled sends its own requests').toHaveLength(9);
  });

  it.each([
    ['there is no [data-crafting] element', null],
    ['the element is measured at width 0', 0],
  ])('TST119: asks for nothing when %s', async (_name, width) => {
    stand.width = width;

    const answer = await readCrafting(configuration(one));

    expect(stand.asked).toEqual([]);
    expect(answer).toEqual({ status: 200, data: CRAFTS.map((craft) => failure(craft, 'unread')) });
  });

  it.each([
    ['answers the first failing status in ask order', [rejected(network), failing(502, 'A'), failing(503, 'B')], { status: 502, data: failureBody('A'), headers: expect.any(Headers) }],
    ['rejects when none came back', [rejected(timedOut), rejected(network), rejected(network)], expect.any(Error)],
    ['rejects when every answer is a 200 whose photo does not decode', CRAFTS.map(() => (): Response => Response.json({ title: 't', mediaType: 'image/png', photo: '!' })), expect.any(Error)],
  ])('when no place comes back with a project or as having none, it %s', async (_name, answers, expected) => {
    CRAFTS.forEach((craft, at) => stand.answer(craft, 1, answers[at]));

    const answer = await readCrafting(configuration(one)).catch((error: unknown) => error);

    expect(answer).toEqual(expected);
    expect(stand.created, 'no object URL was made').toEqual([]);
  });

  it('revokes a placement’s object URLs once a later read of it assembles a reading, a read that failed between them included', async () => {
    const [config, other] = [configuration(one), configuration(one)];
    await readCrafting(config);
    await readCrafting(other);
    for (const craft of CRAFTS) stand.answer(craft, 1, failing());
    await readCrafting(config);
    const revokedByTheFailedRead = [...stand.revoked];
    stand.answers.clear();

    await readCrafting(config);

    expect(revokedByTheFailedRead, 'the read that failed revoked nothing').toEqual([]);
    expect(stand.revoked, 'the first reading’s URLs, and none of the other placement’s').toEqual(stand.created.slice(0, 3));
  });
});
