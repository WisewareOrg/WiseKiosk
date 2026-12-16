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
const failureBody = (message: string) => ({ module: 'crafting', cause: 'upstream-status', message });
const failing =
  (status = 502, message = 'down'): Answer =>
  () =>
    Promise.resolve(Response.json(failureBody(message), { status }));
const rejected =
  (reason: unknown): Answer =>
  () =>
    Promise.reject(reason);

const network = () => new TypeError('network');
const timedOut = () => new DOMException('the request’s deadline', 'TimeoutError');

/** The page's surroundings for one case: its wrapper, its device pixel ratio, its route, its object URLs. */
class Stand {
  /** The wrapper's measured width, or null where there is no wrapper. */
  width: number | null = 300;
  /** Each place's answer, by `craft/position`; a place with none answers a card titled `craft-position`. */
  answers = new Map<string, Answer>();
  asked: CraftingRequest[] = [];
  created: string[] = [];
  revoked: string[] = [];
  /** While set, each request is held until released; `held` keeps the releases, oldest first. */
  holding = false;
  held: (() => void)[] = [];
  /** The most requests held at once. */
  peakHeld = 0;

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
      const asked = JSON.parse(String(init?.body)) as CraftingRequest;
      this.asked.push(asked);
      if (this.holding) {
        await new Promise<void>((release) => (this.peakHeld = Math.max(this.peakHeld, this.held.push(release))));
      }
      return (this.answers.get(`${asked.craft}/${asked.position}`) ?? card(`${asked.craft}-${asked.position}`))(asked);
    });
    vi.spyOn(URL, 'createObjectURL').mockImplementation(() => this.created[this.created.push(`blob:test/${this.created.length}`) - 1]);
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation((url) => void this.revoked.push(url));
  }

  /** Stages the answer for one place. */
  answer(craft: CraftingCraft, position: number, answer: Answer) {
    this.answers.set(`${craft}/${position}`, answer);
  }

  releaseOldest() {
    this.held.shift()?.();
  }

  /** Stops holding, and releases every request held. */
  releaseAll() {
    this.holding = false;
    this.held.splice(0).forEach((release) => release());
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

    const answer = await readCrafting(configuration({ knitting: 4, sewing: 3, quilting: 3 }));

    expect(answer).toEqual({
      status: 200,
      data: [
        failure('sewing'),
        shown('quilting', 1, stand.created[0]),
        shown('knitting', 2, stand.created[1]),
        shown('knitting', 3, stand.created[2]),
        shown('knitting', 4, stand.created[3]),
      ],
    });
  });

  it('TST118: asks for one card at a time, never a second while one is outstanding', async () => {
    stand.holding = true;

    const read = readCrafting(configuration({ knitting: 2, sewing: 1, quilting: 1 }));
    for (let step = 0; step < 4; step++) {
      await vi.waitFor(() => expect(stand.held).toHaveLength(1));
      stand.releaseOldest();
    }
    await read;

    expect(stand.peakHeld, 'requests outstanding at once').toBe(1);
  });

  it('TST118: a read begun while the placement’s read is running sends nothing and settles with that read’s reading', async () => {
    stand.holding = true;
    const [configA, configB] = [configuration(one), configuration(one)];

    const first = readCrafting(configA);
    const second = readCrafting(configA);
    const other = readCrafting(configB);
    await vi.waitFor(() => expect(stand.asked).toHaveLength(2));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(stand.asked, 'only the first read’s and the other placement’s first requests were sent').toHaveLength(2);
    stand.releaseAll();

    expect(await second).toEqual(await first);
    await other;
    expect(stand.asked, 'each placement asked its three places once, and the joined read none').toHaveLength(6);
    await readCrafting(configA);
    expect(stand.asked, 'a read begun after the first settled sends its own requests').toHaveLength(9);
  });

  it('revokes a placement’s object URLs once a later read of it assembles a reading, a read that failed between them included', async () => {
    const [config, other] = [configuration(one), configuration(one)];
    await readCrafting(config);
    await readCrafting(other);
    for (const craft of CRAFTS) stand.answer(craft, 1, failing());
    await readCrafting(config);
    expect(stand.revoked, 'the read that failed revoked nothing').toEqual([]);
    stand.answers.clear();

    await readCrafting(config);

    expect(stand.revoked, 'the first reading’s URLs, and none of the other placement’s').toEqual(stand.created.slice(0, 3));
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
      stand.answer('sewing', 1, failing(502, 'A'));
      stand.answer('quilting', 1, failing(503, 'B'));

      const answer = await readCrafting(configuration(one));

      expect(answer).toEqual({ status: 502, data: failureBody('A'), headers: expect.any(Headers) });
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
