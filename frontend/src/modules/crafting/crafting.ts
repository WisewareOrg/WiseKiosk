/** The crafting module's read: one request per slot, and how a read's answers become one reading. */

import type { CraftingOptions, ModuleOptions } from '../../config/types';
import {
  CraftingCraft,
  postApiCrafting,
  type CraftingEntry,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';

const CRAFTS = Object.values(CraftingCraft);

/**
 * Asks the crafts' slots one at a time in display order, each request after the previous one answers:
 * every craft's slot 0, then every craft's slot 1, and so on. A craft drops out at its count, at a
 * reply with no entry, at a failing answer, or at a request that throws. The reading is the entries in
 * the order asked, which interleaves the crafts by position
 * (SRS079<!-- The crafting module puts each craft's chosen projects, or that craft's failure, across
 * the boundary -->); where none came back, it is the first failing answer, or else a throw.
 */
export async function readCrafting(
  config: ModuleOptions,
  options?: RequestInit,
): Promise<{ status: 200; data: CraftingEntry[] } | postApiCraftingResponseError> {
  // Validation has already filled each craft's count and window, so the narrowing holds.
  const configured = config as Required<CraftingOptions>;
  const open = new Set(CRAFTS);
  const entries: CraftingEntry[] = [];
  let failed: postApiCraftingResponseError | undefined;

  for (let slot = 0; open.size > 0; slot++) {
    for (const craft of CRAFTS) {
      if (!open.has(craft)) continue;
      const perDay = configured[craft].per_day as number;
      const fromNewest = configured[craft].from_newest as number;
      if (slot >= perDay) {
        open.delete(craft);
        continue;
      }
      let answer;
      try {
        answer = await postApiCrafting({ craft, slot, perDay, fromNewest }, options);
      } catch {
        open.delete(craft);
        continue;
      }
      if (answer.status !== 200) failed ??= answer;
      if (answer.status !== 200 || !answer.data.entry) {
        open.delete(craft);
        continue;
      }
      entries.push(answer.data.entry);
    }
  }

  if (entries.length > 0) return { status: 200, data: entries };
  if (failed) return failed;
  throw new Error('no craft answered');
}
