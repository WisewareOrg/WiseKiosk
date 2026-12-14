import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingEntry } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { readCrafting } from './crafting';

type Failing = { status: number; data: unknown };

/** One staged answer: an entry, a failing answer, a request that throws, or one held until its signal aborts. */
type Staged = CraftingEntry | Failing | 'throws' | 'held';

const picture = (title: string): CraftingEntry => ({ available: true, title, photo: `data:image/png;base64,${title}` });
const craftFailure = (message: string): CraftingEntry => ({ available: false, message });
const failing = (message: string): Failing => ({ status: 503, data: { module: 'crafting', cause: 'shutting-down', message } });

/** A crafting config with every craft's count and window set to `count`. */
function each(count: number): ModuleOptions {
  const feed = { per_day: count, from_newest: count };
  return { rotation_interval_seconds: 11, knitting: feed, sewing: feed, quilting: feed };
}

function json(status: number, data: unknown): Response {
  return new Response(JSON.stringify(data), { status, headers: { 'content-type': 'application/json' } });
}

let replies: Partial<Record<CraftingCraft, Staged[]>>;
let asked: { craft: CraftingCraft; slot: number }[];
let inFlight: number;
let mostInFlight: number;

/**
 * The stand-in for `fetch`: craft c, slot k answers the k-th of c's staged replies, and `{}` past them.
 * As the browser's does, it makes no request under a signal already aborted.
 */
function fetchStaged(_input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  const signal = init?.signal;
  if (signal?.aborted) return Promise.reject(signal.reason);
  const { craft, slot } = JSON.parse(String(init?.body)) as { craft: CraftingCraft; slot: number };
  asked.push({ craft, slot });
  inFlight += 1;
  mostInFlight = Math.max(mostInFlight, inFlight);
  const staged = replies[craft]?.[slot];
  return new Promise<Response>((resolve, reject) => {
    const settle = (answer: () => void) => {
      inFlight -= 1;
      answer();
    };
    if (staged === 'held') {
      signal?.addEventListener('abort', () => settle(() => reject(signal.reason)));
      return;
    }
    setTimeout(() => {
      if (staged === 'throws') return settle(() => reject(new TypeError('connection refused')));
      if (staged === undefined) return settle(() => resolve(json(200, {})));
      if ('status' in staged) return settle(() => resolve(json(staged.status, staged.data)));
      settle(() => resolve(json(200, { entry: staged })));
    }, 0);
  });
}

beforeEach(() => {
  replies = {};
  asked = [];
  inFlight = 0;
  mostInFlight = 0;
  vi.stubGlobal('fetch', fetchStaged);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** What a 200 reading shows, in turn order: a project's title, or a failure's message. */
async function shown(read: ReturnType<typeof readCrafting>): Promise<string[]> {
  const answer = await read;
  if (answer.status !== 200) throw new Error(`the read answered ${answer.status}, want 200`);
  return answer.data.map((entry) => (entry.available ? entry.title! : `failure: ${entry.message}`));
}

describe('the crafting read', () => {
  it('TST102: interleaves the crafts by position, a failure counting as one entry', async () => {
    replies = {
      knitting: [picture('k1'), picture('k2'), picture('k3')],
      sewing: [craftFailure('Sewing feed unavailable')],
      quilting: [picture('q1'), picture('q2')],
    };

    expect(await shown(readCrafting(each(3)))).toEqual(['k1', 'failure: Sewing feed unavailable', 'q1', 'k2', 'q2', 'k3']);
  });

  it.each([
    { stops: 'stops at its first reply with no entry', count: 4, staged: 2, slots: [0, 1, 2] },
    { stops: 'never asks past its count', count: 3, staged: 5, slots: [0, 1, 2] },
  ])("asks a craft's slots from 0 in turn and $stops", async (row) => {
    replies = { knitting: Array.from({ length: row.staged }, (_, k) => picture(`k${k}`)) };

    await readCrafting(each(row.count));

    expect(asked.filter((a) => a.craft === 'knitting').map((a) => a.slot)).toEqual(row.slots);
  });

  it.each([
    { ending: 'a failing status', staged: failing('stopped') as Staged },
    { ending: 'a request that throws', staged: 'throws' as Staged },
  ])('a craft ended by $ending keeps its entries, and the other crafts keep theirs', async (row) => {
    replies = {
      knitting: [picture('k1'), row.staged],
      sewing: [picture('s1'), picture('s2')],
      quilting: [picture('q1')],
    };

    expect(await shown(readCrafting(each(2)))).toEqual(['k1', 's1', 'q1', 's2']);
  });

  it('with no entry at all, hands on the first failing answer in craft order', async () => {
    replies = { knitting: ['throws'], sewing: [failing('sewing stopped')], quilting: [failing('quilting stopped')] };

    expect(await readCrafting(each(1))).toMatchObject(failing('sewing stopped'));
  });

  it('with no entry and no failing answer, fails the read', async () => {
    replies = { knitting: ['throws'], sewing: ['throws'], quilting: ['throws'] };

    await expect(readCrafting(each(1))).rejects.toThrow();
  });

  it('asks the slots one at a time in display order, each after the previous one answers', async () => {
    replies = { knitting: [picture('k1'), picture('k2')], sewing: [picture('s1')], quilting: [picture('q1'), picture('q2')] };

    await readCrafting(each(2));

    expect(asked).toEqual([
      { craft: 'knitting', slot: 0 },
      { craft: 'sewing', slot: 0 },
      { craft: 'quilting', slot: 0 },
      { craft: 'knitting', slot: 1 },
      { craft: 'sewing', slot: 1 },
      { craft: 'quilting', slot: 1 },
    ]);
    expect(mostInFlight).toBe(1);
  });

  it("TST104: gives each request the page's read deadline of its own, one running out ending only its craft", async () => {
    replies = { knitting: [picture('k1'), 'held'], sewing: [picture('s1'), picture('s2')], quilting: [picture('q1')] };
    const deadlines: { ms: number; expire: AbortController }[] = [];
    vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) => {
      const expire = new AbortController();
      deadlines.push({ ms, expire });
      return expire.signal;
    });
    const read = readCrafting(each(2));
    await vi.waitFor(() => expect(asked).toHaveLength(4));

    deadlines[3].expire.abort(new DOMException('timed out', 'TimeoutError'));

    expect(await shown(read)).toEqual(['k1', 's1', 'q1', 's2']);
    expect(deadlines.map((d) => d.ms)).toEqual(Array(asked.length).fill(REQUEST_TIMEOUT_MS));
  });

  it('a read arriving while one runs for the same config joins it, and another config reads its own', async () => {
    replies = { knitting: [picture('k1')], sewing: [picture('s1')], quilting: [picture('q1')] };
    const placement = each(1);

    const first = readCrafting(placement);
    const joining = readCrafting(placement);
    const other = readCrafting(each(1));

    expect(joining).toBe(first);
    await Promise.all([first, other]);
    expect(asked).toHaveLength(6);
  });
});
