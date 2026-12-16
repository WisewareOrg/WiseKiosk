import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import { readCrafting } from './crafting';

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** The configuration a placement carries: each craft's count, with a window no smaller than it. */
const configuration = (counts: Record<CraftingCraft, number>) =>
  Object.fromEntries(
    CRAFTS.map((craft) => [craft, { count: counts[craft], from_newest: counts[craft] + 4 }]),
  ) as unknown as ModuleOptions;
const one = { knitting: 1, sewing: 1, quilting: 1 };

/** One place's answer: what the route says to the request that asked it. */
type Answer = (asked: CraftingRequest) => Promise<Response>;
type FailingAnswer = Answer & { readonly status: number; readonly data: { module: string; cause: string; message: string } };

/** A 200 carrying a card titled `title`, its photo the platform's own base64 of the title's bytes. */
const card =
  (title: string): Answer =>
  () =>
    Promise.resolve(
      Response.json({
        title,
        mediaType: 'image/png',
        photo: Buffer.from(title).toString('base64'),
      } satisfies CraftingPayload),
    );
const none = (): Answer => () => Promise.resolve(new Response(null, { status: 204 }));
const failing = (status = 502, message = 'down'): FailingAnswer => {
  const data = { module: 'crafting', cause: 'upstream-status', message };
  return Object.assign((() => Promise.resolve(Response.json(data, { status }))) as Answer, { status, data });
};
const rejected =
  (reason: unknown): Answer =>
  () =>
    Promise.reject(reason);

const network = () => new TypeError('network');
const timedOut = () => new DOMException('the request’s deadline', 'TimeoutError');

const defaultTitle = (asked: CraftingRequest) => `${asked.craft}-${asked.position}`;

/** The page's surroundings for one case: its wrapper, its device pixel ratio, its route, its object URLs. */
class Stand {
  /** The wrapper's measured width, or null where there is no wrapper. */
  width: number | null = 300;
  devicePixelRatio = 1;
  /** Each place's answer, by `craft/position`; a place with none answers a card titled `craft-position`. */
  answers = new Map<string, Answer>();
  asked: CraftingRequest[] = [];
  created: string[] = [];
  /** The release of each answer `heldOpen` is holding, oldest first. */
  outstanding: (() => void)[] = [];
  /** Requests sent and not yet answered, and the most there have been at once. */
  inFlight = 0;
  peakInFlight = 0;

  install() {
    vi.stubGlobal('document', {
      querySelector: (selector: string) =>
        selector === '[data-crafting]' && this.width !== null
          ? { getBoundingClientRect: () => ({ width: this.width }) }
          : null,
    });
    vi.stubGlobal('devicePixelRatio', this.devicePixelRatio);
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) !== '/api/crafting') throw new Error(`unexpected request to ${String(input)}`);
      const asked = JSON.parse(String(init?.body)) as CraftingRequest;
      this.asked.push(asked);
      this.inFlight++;
      this.peakInFlight = Math.max(this.peakInFlight, this.inFlight);
      try {
        return await (this.answers.get(`${asked.craft}/${asked.position}`) ?? card(defaultTitle(asked)))(asked);
      } finally {
        this.inFlight--;
      }
    });
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => this.created[this.created.push(`blob:test/${this.created.length}`) - 1]);
  }

  /** Stages the answer for one place. */
  answer(craft: CraftingCraft, position: number, answer: Answer) {
    this.answers.set(`${craft}/${position}`, answer);
  }

  /** An answer that stays out until `releaseOldest` settles it as the place's default card. */
  heldOpen(): Answer {
    return (asked) =>
      new Promise<Response>((resolve) => {
        this.outstanding.push(() => void card(defaultTitle(asked))(asked).then(resolve));
      });
  }

  releaseOldest() {
    this.outstanding.shift()?.();
  }

  /** Releases each held answer as it arrives, until every one of `reads` has settled. */
  async releaseUntilSettled(reads: Promise<unknown>[]) {
    let settled = false;
    void Promise.all(reads).then(() => (settled = true));
    await vi.waitFor(
      () => {
        this.releaseOldest();
        expect(settled).toBe(true);
      },
      { interval: 1 },
    );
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

/** The wordings are literals on purpose: a test that derived them from the code would pass on any wording. */
const WORDING = {
  knitting: 'Knitting feed unavailable',
  sewing: 'Sewing feed unavailable',
  quilting: 'Quilting feed unavailable',
} as const;
const failure = (craft: CraftingCraft) => ({ available: false, craft, message: WORDING[craft] });
const shown = (craft: CraftingCraft, position: number, url: string) => ({
  available: true,
  craft,
  title: `${craft}-${position}`,
  photo: url,
});

describe('the crafting reading', () => {
  it('TST116: shows a craft none of whose places comes back as its failure in its first place, and the crafts interleaved by position', async () => {
    stand.answer('knitting', 1, rejected(network()));
    stand.answer('sewing', 1, none());
    stand.answer('sewing', 2, failing());
    stand.answer('sewing', 3, rejected(timedOut()));
    stand.answer('quilting', 2, failing());
    stand.answer('quilting', 3, none());

    const answer = await readCrafting(configuration({ knitting: 3, sewing: 3, quilting: 3 }));

    expect(answer).toEqual({
      status: 200,
      data: [
        failure('sewing'),
        shown('quilting', 1, stand.created[0]),
        shown('knitting', 2, stand.created[1]),
        shown('knitting', 3, stand.created[2]),
      ],
    });
  });

  it.each(CRAFTS)('TST116: words %s’s failure in its own wording', async (craft) => {
    stand.answer(craft, 1, failing());

    const answer = await readCrafting(configuration(one));

    const others = CRAFTS.filter((other) => other !== craft);
    expect(answer).toEqual({
      status: 200,
      data: CRAFTS.map((other) =>
        other === craft ? failure(other) : shown(other, 1, stand.created[others.indexOf(other)]),
      ),
    });
  });

  it('TST118: asks for one card at a time, never a second while one is outstanding', async () => {
    for (const [craft, position] of [['knitting', 1], ['sewing', 1], ['quilting', 1], ['knitting', 2]] as const) {
      stand.answer(craft, position, stand.heldOpen());
    }

    const read = readCrafting(configuration({ knitting: 2, sewing: 1, quilting: 1 }));
    for (let step = 0; step < 4; step++) {
      await vi.waitFor(() => expect(stand.outstanding).toHaveLength(1));
      expect(stand.inFlight, `card ${step} is the only one outstanding`).toBe(1);
      stand.releaseOldest();
    }
    await read;

    expect(stand.peakInFlight).toBe(1);
  });

  it('TST118: a read begun while the placement’s read is running sends nothing and settles with that read’s reading', async () => {
    for (const craft of CRAFTS) stand.answer(craft, 1, stand.heldOpen());
    const [configA, configB] = [configuration(one), configuration(one)];

    const first = readCrafting(configA);
    const second = readCrafting(configA);
    const other = readCrafting(configB);
    await vi.waitFor(() => expect(stand.asked).toHaveLength(2));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(stand.asked, 'only the first read’s and the other placement’s first requests were sent').toHaveLength(2);

    await stand.releaseUntilSettled([first, second, other]);

    expect(await second).toEqual(await first);
    expect(stand.asked, 'each placement asked its three places once, and the joined read none').toHaveLength(6);

    stand.answers.clear();
    await readCrafting(configA);
    expect(stand.asked, 'a read begun after the first settled sends its own requests').toHaveLength(9);
  });

  describe('when no place can be measured', () => {
    it.each([
      ['there is no [data-crafting] element', null],
      ['the element is measured at width 0', 0],
    ])('TST119: asks for nothing when %s', async (_name, width) => {
      stand.width = width;

      const answer = await readCrafting(configuration(one));

      expect(stand.asked).toEqual([]);
      expect(answer).toEqual({ status: 200, data: CRAFTS.map(failure) });
    });
  });

  describe('when no place comes back with a project or as having none', () => {
    it('it answers the first failing status in ask order', async () => {
      stand.answer('knitting', 1, rejected(network()));
      const first = failing(502, 'A');
      stand.answer('sewing', 1, first);
      stand.answer('quilting', 1, failing(503, 'B'));

      const answer = await readCrafting(configuration(one));

      expect(answer).toEqual({ status: first.status, data: first.data, headers: expect.any(Headers) });
      expect(stand.created).toEqual([]);
    });

    it('it rejects when none came back', async () => {
      stand.answer('knitting', 1, rejected(timedOut()));
      stand.answer('sewing', 1, rejected(network()));
      stand.answer('quilting', 1, rejected(network()));

      await expect(readCrafting(configuration(one))).rejects.toThrow();
      expect(stand.created).toEqual([]);
    });
  });

  it('TST116: a read in which one place answers as having none and every other fails shows each craft as its failure', async () => {
    stand.answer('knitting', 1, none());
    stand.answer('sewing', 1, failing(502, 'A'));
    stand.answer('quilting', 1, failing(502, 'B'));

    const answer = await readCrafting(configuration(one));

    expect(answer).toEqual({ status: 200, data: CRAFTS.map(failure) });
  });
});
