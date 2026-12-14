/** The crafting module's read: one request per slot, and how a read's answers become one reading. */

import type { CraftingOptions, ModuleOptions } from '../../config/types';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import {
  CraftingCraft,
  postApiCrafting,
  type CraftingEntry,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';

const CRAFTS = Object.values(CraftingCraft);

type Reading = { status: 200; data: CraftingEntry[] } | postApiCraftingResponseError;

/** The read in flight for each placement's config, which a caller arriving while it runs joins. */
const inFlight = new WeakMap<ModuleOptions, Promise<Reading>>();

/**
 * Asks the crafts' slots one at a time in display order, each request after the previous one answers:
 * every craft's slot 0, then every craft's slot 1, and so on. Each request has the page's read deadline
 * to itself, so one that runs out costs only its own craft
 * (SRS080<!-- The crafting module answers each request in the page's time, spread across the crafts, and
 * later reads fill the rest -->), and a read arriving while one runs for the same config joins it. A
 * craft drops out at its count, at a reply with no entry or with its failure entry, at a failing
 * answer, or at a request that throws. The reading is the entries in the order asked, which
 * interleaves the crafts by position
 * (SRS079<!-- The crafting module puts each craft's chosen projects, or that craft's failure, across
 * the boundary -->); where none came back, it is the first failing answer, or else a throw.
 */
export function readCrafting(config: ModuleOptions): Promise<Reading> {
  const joined = inFlight.get(config);
  if (joined) return joined;
  const read = ask(config).finally(() => inFlight.delete(config));
  inFlight.set(config, read);
  return read;
}

async function ask(config: ModuleOptions): Promise<Reading> {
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
        answer = await postApiCrafting(
          { craft, slot, perDay, fromNewest },
          { signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS) },
        );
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
      if (!answer.data.entry.available) open.delete(craft);
    }
  }

  if (entries.length > 0) return { status: 200, data: entries };
  if (failed) return failed;
  throw new Error('no craft answered');
}
