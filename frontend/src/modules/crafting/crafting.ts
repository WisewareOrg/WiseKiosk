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

/**
 * Allows one crafting request in flight page-wide, across every placement (docs/ARCHITECTURE.md
 * § Frontend). A request that throws does not stop the ones queued behind it.
 */
let turn: Promise<unknown> = Promise.resolve();

function inTurn<T>(ask: () => Promise<T>): Promise<T> {
  const mine = turn.then(ask);
  turn = mine.catch(() => undefined);
  return mine;
}

interface Craft {
  pictures: CraftingProject[];
  failed?: postApiCraftingResponseError;
  unanswered: boolean;
}

/** Asks one craft's slots in order until one gives no picture, a failing answer, or nothing at all. */
async function picturesOf(
  craft: CraftingCraft,
  feed: { perDay: number; fromNewest: number },
  options?: RequestInit,
): Promise<Craft> {
  const pictures: CraftingProject[] = [];
  for (let slot = 0; slot < feed.perDay; slot++) {
    let answer;
    try {
      answer = await inTurn(() => postApiCrafting({ craft, slot, ...feed }, options));
    } catch {
      return { pictures, unanswered: true };
    }
    if (answer.status !== 200) return { pictures, failed: answer, unanswered: false };
    if (!answer.data.project) break;
    pictures.push(answer.data.project);
  }
  return { pictures, unanswered: false };
}

/** The pictures round by round, in craft order, a craft that has run out dropping out. */
function interleaved(lists: CraftingProject[][]): CraftingProject[] {
  const out: CraftingProject[] = [];
  for (let round = 0; lists.some((list) => round < list.length); round++) {
    for (const list of lists) if (round < list.length) out.push(list[round]);
  }
  return out;
}

export async function readCrafting(
  config: ModuleOptions,
  options?: RequestInit,
): Promise<{ status: 200; data: CraftingProject[] } | postApiCraftingResponseError> {
  // Validation has already filled each craft's count and window, so the narrowing holds.
  const configured = config as Required<CraftingOptions>;
  const crafts = await Promise.all(
    CRAFTS.map((craft) => {
      const { per_day, from_newest } = configured[craft];
      return picturesOf(
        craft,
        { perDay: per_day as number, fromNewest: from_newest as number },
        options,
      );
    }),
  );

  const pictures = interleaved(crafts.map((craft) => craft.pictures));
  if (pictures.length > 0) return { status: 200, data: pictures };
  const failed = crafts.find((craft) => craft.failed)?.failed;
  if (failed) return failed;
  if (crafts.some((craft) => craft.unanswered)) throw new Error('The reading did not come back.');
  return { status: 200, data: [] };
}
