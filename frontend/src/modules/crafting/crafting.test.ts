import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingProject } from '../../lib/boundary/client';
import { readCrafting } from './crafting';

/** What the read is asked, as the backend reads it. */
interface Asked {
  craft: CraftingCraft;
  slot: number;
}

type Failing = { status: number; data: unknown };

/** One staged answer: a picture, a failing answer, a request that throws, or one held until its signal aborts. */
type Staged = CraftingProject | Failing | 'throws' | 'held';

type Replies = Partial<Record<CraftingCraft, Staged[]>>;

const rejection = (message: string): Failing => ({ status: 429, data: { cause: 'rate-limited', message } });
const failure = (message: string): Failing => ({
  status: 503,
  data: { module: 'crafting', cause: 'shutting-down', message },
});

/** A project told apart by its title. */
const picture = (title: string): CraftingProject => ({ title, photo: `data:image/png;base64,${title}` });

/** A crafting config with each craft's count, its window the same. */
function config(counts: Record<CraftingCraft, number>): ModuleOptions {
  return {
    rotation_interval_seconds: 11,
    knitting: { per_day: counts.knitting, from_newest: counts.knitting },
    sewing: { per_day: counts.sewing, from_newest: counts.sewing },
    quilting: { per_day: counts.quilting, from_newest: counts.quilting },
  };
}

const each = (count: number) => config({ knitting: count, sewing: count, quilting: count });

/** The stand-in for the browser's `fetch`, staged by craft and slot, and the reads started against it. */
class StagedBackend {
  asked: Asked[] = [];
  mostInFlight = 0;
  pending = 0;

  private replies: Replies = {};
  private reads: { settled: boolean; abort: () => void; done: Promise<unknown> }[] = [];
  private held: Asked[] = [];
  private waiting: ((held: Asked) => void)[] = [];

  /** Sets what each craft answers by slot; a slot past a list, or a craft not given, answers `{}`. */
  stage(replies: Replies): void {
    this.replies = replies;
  }

  readonly fetch = (_input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const body = JSON.parse(String(init?.body)) as Asked;
    const asked = { craft: body.craft, slot: body.slot };
    this.asked.push(asked);
    this.pending += 1;
    this.mostInFlight = Math.max(this.mostInFlight, this.pending);
    const staged = this.replies[asked.craft]?.[asked.slot];
    const signal = init?.signal ?? undefined;

    return new Promise<Response>((resolve, reject) => {
      const waiting: { timer?: ReturnType<typeof setTimeout> } = {};
      const end = (settle: () => void) => {
        clearTimeout(waiting.timer);
        signal?.removeEventListener('abort', onAbort);
        this.pending -= 1;
        settle();
      };
      const onAbort = () => end(() => reject(signal!.reason ?? new Error('aborted')));
      if (signal?.aborted) {
        onAbort();
        return;
      }
      signal?.addEventListener('abort', onAbort);

      if (staged === 'held') {
        const next = this.waiting.shift();
        if (next) next(asked);
        else this.held.push(asked);
        return;
      }
      waiting.timer = setTimeout(() => {
        if (staged === 'throws') return end(() => reject(new TypeError('connection refused')));
        if (staged === undefined) return end(() => resolve(json(200, {})));
        if ('status' in staged) return end(() => resolve(json(staged.status, staged.data)));
        end(() => resolve(json(200, { project: staged })));
      }, 0);
    });
  };

  /** Resolves when the next held request reaches `fetch`, in arrival order. */
  nextHeld(): Promise<Asked> {
    const arrived = this.held.shift();
    if (arrived) return Promise.resolve(arrived);
    return new Promise((resolve) => this.waiting.push(resolve));
  }

  /** Starts a read under an `AbortController` this owns, so the teardown can end whatever a case leaves. */
  read(options: ModuleOptions): { answer: ReturnType<typeof readCrafting>; abort: () => void } {
    const controller = new AbortController();
    const answer = readCrafting(options, { signal: controller.signal });
    const entry = {
      settled: false,
      abort: () => controller.abort(),
      done: answer.then(
        () => {
          entry.settled = true;
        },
        () => {
          entry.settled = true;
        },
      ),
    };
    this.reads.push(entry);
    return { answer, abort: entry.abort };
  }

  /** What the case left behind: the reads not settled and the requests outstanding, with the chain drained. */
  async drain(): Promise<{ unsettled: number; outstanding: number }> {
    const unsettled = this.reads.filter((read) => !read.settled).length;
    const outstanding = this.pending;
    for (const read of this.reads) if (!read.settled) read.abort();
    await Promise.all(this.reads.map((read) => read.done));
    return { unsettled, outstanding };
  }
}

function json(status: number, data: unknown): Response {
  return new Response(JSON.stringify(data), { status, headers: { 'content-type': 'application/json' } });
}

let backend: StagedBackend;

beforeEach(() => {
  backend = new StagedBackend();
  vi.stubGlobal('fetch', backend.fetch);
});

afterEach(async () => {
  let left: { unsettled: number; outstanding: number };
  try {
    left = await backend.drain();
  } finally {
    vi.unstubAllGlobals();
  }
  expect(left.unsettled, `${left.unsettled} reads were left unsettled by the case`).toBe(0);
  expect(left.outstanding, `${left.outstanding} requests were left outstanding by the case`).toBe(0);
});

/** The titles of a 200 answer's reading, in order; fails the test on any other status. */
async function assertTitlesOf(answer: ReturnType<typeof readCrafting>): Promise<string[]> {
  const read = await answer;
  if (read.status !== 200) throw new Error(`the read answered ${read.status}, want 200`);
  return read.data.map((project) => project.title);
}

describe('the crafting read', () => {
  const stopRows = [
    {
      stops: 'stops at its first answer without a picture',
      count: 4,
      replies: [picture('k0'), picture('k1')],
      slots: [0, 1, 2],
    },
    {
      stops: 'never asks its count',
      count: 3,
      replies: [picture('k0'), picture('k1'), picture('k2'), picture('k3'), picture('k4')],
      slots: [0, 1, 2],
    },
  ] as const;

  it.each(stopRows)("asks knitting's slots from 0 in turn and $stops", async (row) => {
    backend.stage({ knitting: [...row.replies] });

    await backend.read(each(row.count)).answer;

    expect(backend.asked.filter((asked) => asked.craft === 'knitting').map((asked) => asked.slot)).toEqual([
      ...row.slots,
    ]);
  });

  it('TST112: interleaves the crafts by position, a craft with fewer dropping out', async () => {
    backend.stage({
      knitting: [picture('k0'), picture('k1'), picture('k2')],
      quilting: [picture('q0'), picture('q1')],
    });

    const titles = await assertTitlesOf(backend.read(each(3)).answer);

    expect(titles).toEqual(['k0', 'q0', 'k1', 'q1', 'k2']);
  });

  const endings: { rule: string; cite: string; ending: Staged }[] = [
    { cite: 'TST105', rule: 'a rejecting status', ending: rejection('too fast') },
    { cite: 'TST105', rule: 'a failing status', ending: failure('stopped') },
    { cite: 'TST105', rule: 'a request that throws', ending: 'throws' },
    { cite: 'TST103', rule: 'an abort mid-read', ending: 'held' },
  ];

  it.each(endings)('$cite: a craft ended by $rule keeps its pictures, and the other crafts keep theirs', async (row) => {
    backend.stage({
      knitting: [picture('k0'), picture('k1'), row.ending],
      sewing: [picture('s0'), picture('s1')],
      quilting: [picture('q0'), picture('q1')],
    });
    const { answer, abort } = backend.read(each(3));
    if (row.ending === 'held') {
      await backend.nextHeld();
      abort();
    }

    expect(await assertTitlesOf(answer)).toEqual(['k0', 's0', 'q0', 'k1', 's1', 'q1']);
  });

  it('TST103: asks every craft’s slot before any craft’s next', async () => {
    backend.stage({
      knitting: [picture('k0'), picture('k1')],
      sewing: [picture('s0'), picture('s1')],
      quilting: [picture('q0'), picture('q1')],
    });

    await backend.read(each(2)).answer;

    expect(backend.asked).toEqual([
      { craft: 'knitting', slot: 0 },
      { craft: 'sewing', slot: 0 },
      { craft: 'quilting', slot: 0 },
      { craft: 'knitting', slot: 1 },
      { craft: 'sewing', slot: 1 },
      { craft: 'quilting', slot: 1 },
    ]);
  });

  it('keeps one request in flight across two reads at once', async () => {
    backend.stage({
      knitting: [picture('k0'), picture('k1')],
      sewing: [picture('s0'), picture('s1')],
      quilting: [picture('q0'), picture('q1')],
    });

    await Promise.all([backend.read(each(2)).answer, backend.read(each(2)).answer]);

    expect(backend.mostInFlight).toBe(1);
  });

  const nothingLoads: {
    rule: string;
    replies: Replies;
    want: { status: number; data: unknown } | 'rejects';
  }[] = [
    { rule: 'every craft answering no picture is an empty reading', replies: {}, want: { status: 200, data: [] } },
    {
      rule: 'a failing status is handed on, the first in craft order',
      replies: { sewing: [rejection('sewing too fast')], quilting: [failure('quilting stopped')] },
      want: rejection('sewing too fast'),
    },
    {
      rule: 'a failing status wins over an unanswered craft',
      replies: { knitting: ['throws'], quilting: [failure('quilting stopped')] },
      want: failure('quilting stopped'),
    },
    { rule: 'an unanswered craft fails the read', replies: { knitting: ['throws'] }, want: 'rejects' },
  ];

  it.each(nothingLoads)('when nothing loads, $rule', async (row) => {
    backend.stage(row.replies);
    const { answer } = backend.read(each(1));

    if (row.want === 'rejects') {
      await expect(answer).rejects.toThrow();
    } else {
      expect(await answer).toMatchObject(row.want);
    }
  });

  it('a request that throws leaves the queue serving the next read', async () => {
    backend.stage({ knitting: ['throws'] });
    await expect(backend.read(each(1)).answer).rejects.toThrow();

    backend.stage({ knitting: [picture('k0')], sewing: [picture('s0')], quilting: [picture('q0')] });
    const titles = await assertTitlesOf(backend.read(each(1)).answer);

    expect(titles).toEqual(['k0', 's0', 'q0']);
  });

  it('a read whose signal aborts while its request waits behind another read’s settles unanswered at once, asking nothing', async () => {
    backend.stage({ knitting: ['held'] });
    const holding = backend.read(each(1));
    await backend.nextHeld();
    const waiting = backend.read(each(1));
    const outcome = waiting.answer.then(
      () => 'answered',
      () => 'unanswered',
    );
    let giveUp: ReturnType<typeof setTimeout> | undefined;
    const stillWaiting = new Promise<string>((resolve) => {
      giveUp = setTimeout(() => resolve('still waiting'), 50);
    });

    waiting.abort();
    const settled = await Promise.race([outcome, stillWaiting]);
    clearTimeout(giveUp);
    const asked = [...backend.asked];
    holding.abort();
    await holding.answer.catch(() => undefined);

    expect(settled).toBe('unanswered');
    expect(asked).toEqual([{ craft: 'knitting', slot: 0 }]);
  });
});
