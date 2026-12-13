/**
 * The crafting module's read: its requests, its page-wide turn and how a read's answers become one
 * reading.
 */

import type { CraftingOptions, ModuleOptions } from '../../config/types';
import {
  CraftingCraft,
  postApiCrafting,
  type CraftingProject,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';

const CRAFTS = Object.values(CraftingCraft);

let queue: Promise<unknown> = Promise.resolve();

/**
 * Runs `ask` after every earlier one has settled, so one crafting request is in flight page-wide,
 * across every placement (docs/ARCHITECTURE.md § Frontend). A request that throws does not stop
 * the ones queued behind it. A caller whose `signal` aborts is answered with its reason at once,
 * and its request, if it has not started, is never made.
 */
function inTurn<T>(ask: () => Promise<T>, signal?: AbortSignal | null): Promise<T> {
  const run = queue.then(() => {
    signal?.throwIfAborted();
    return ask();
  });
  queue = run.catch(() => undefined);
  if (!signal) return run;
  return new Promise<T>((resolve, reject) => {
    const abandon = () => reject(signal.reason);
    if (signal.aborted) return abandon();
    signal.addEventListener('abort', abandon, { once: true });
    run.then(resolve, reject).finally(() => signal.removeEventListener('abort', abandon));
  });
}

interface CraftRead {
  projects: CraftingProject[];
  failed?: postApiCraftingResponseError;
  unanswered: boolean;
}

/** Asks one craft's slots in order until one gives no project, a failing answer, or nothing at all. */
async function projectsOf(
  craft: CraftingCraft,
  feed: { perDay: number; fromNewest: number },
  options?: RequestInit,
): Promise<CraftRead> {
  const projects: CraftingProject[] = [];
  for (let slot = 0; slot < feed.perDay; slot++) {
    let answer;
    try {
      answer = await inTurn(
        () => postApiCrafting({ craft, slot, ...feed }, options),
        options?.signal,
      );
    } catch {
      return { projects, unanswered: true };
    }
    if (answer.status !== 200) return { projects, failed: answer, unanswered: false };
    if (!answer.data.project) break;
    projects.push(answer.data.project);
  }
  return { projects, unanswered: false };
}

/** The projects round by round, in craft order, a craft that has run out dropping out. */
function interleaved(lists: CraftingProject[][]): CraftingProject[] {
  const out: CraftingProject[] = [];
  for (let round = 0; lists.some((list) => round < list.length); round++) {
    for (const list of lists) if (round < list.length) out.push(list[round]);
  }
  return out;
}

/**
 * One reading from a read's requests: the projects if any loaded, else the first failing answer in
 * craft order, else a throw if a craft went unanswered, else an empty reading
 * (SRS112<!-- The crafting module says it has nothing to show only when every request was answered and none brought a project -->).
 */
export async function readCrafting(
  config: ModuleOptions,
  options?: RequestInit,
): Promise<{ status: 200; data: CraftingProject[] } | postApiCraftingResponseError> {
  // Validation has already filled each craft's count and window, so the narrowing holds.
  const configured = config as Required<CraftingOptions>;
  const reads = await Promise.all(
    CRAFTS.map((craft) => {
      const { per_day, from_newest } = configured[craft];
      return projectsOf(
        craft,
        { perDay: per_day as number, fromNewest: from_newest as number },
        options,
      );
    }),
  );

  const projects = interleaved(reads.map((read) => read.projects));
  if (projects.length > 0) return { status: 200, data: projects };
  const failed = reads.find((read) => read.failed)?.failed;
  if (failed) return failed;
  if (reads.some((read) => read.unanswered)) throw new Error('a craft went unanswered');
  return { status: 200, data: [] };
}
