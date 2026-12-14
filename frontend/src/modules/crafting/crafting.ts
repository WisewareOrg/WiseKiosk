import type { CraftingOptions, ModuleOptions } from '../../config/types';
import {
  CraftingFailureMessage,
  postApiCrafting,
  postApiCraftingPhoto,
  type CraftingCraft,
  type CraftingEntries,
  type CraftingEntry,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';

/** What the read hands the host: the reading the component draws, or the list's failure. */
export type CraftingReading = { readonly status: 200; readonly data: CraftingEntries } | postApiCraftingResponseError;

/** Each craft's failure, in the one wording the list carries for it. */
const failure = {
  knitting: CraftingFailureMessage.Knitting_feed_unavailable,
  sewing: CraftingFailureMessage.Sewing_feed_unavailable,
  quilting: CraftingFailureMessage.Quilting_feed_unavailable,
} as const satisfies Record<CraftingCraft, CraftingFailureMessage>;

/** Each placement's settled readings' object URLs, each revoked by a read that started after it settled. */
const held = new WeakMap<ModuleOptions, Set<string[]>>();

/** The one pair a craft is asked for, renamed from the configuration's own spelling. */
function pair(feed: Required<CraftingOptions>['knitting']) {
  return { count: feed.count as number, fromNewest: feed.from_newest as number };
}

/**
 * The crafting reading: the list, then each listed photo as an object URL the component draws. A
 * project whose photo does not come back is left out, and a craft left with no photo is its failure
 * in its first entry's place. The list request carries the signal it is given; each photo request
 * has its own deadline, so one that runs out is left out and the others are unaffected.
 */
export async function readCrafting(config: ModuleOptions, options?: RequestInit): Promise<CraftingReading> {
  const crafts = config as Required<CraftingOptions>;
  const older = [...(held.get(config) ?? [])];
  const listed = await postApiCrafting(
    { knitting: pair(crafts.knitting), sewing: pair(crafts.sewing), quilting: pair(crafts.quilting) },
    options,
  );
  if (listed.status !== 200) return listed;

  const made: string[] = [];
  const withPhoto = async (entry: CraftingEntry): Promise<CraftingEntry | undefined> => {
    if (!entry.available) return entry;
    const asked = { craft: entry.craft, fromNewest: pair(crafts[entry.craft]).fromNewest, path: entry.photo as string };
    const answer = await postApiCraftingPhoto(asked, { ...options, signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS) }).catch(
      () => undefined,
    );
    if (answer?.status !== 200) return undefined;
    const url = URL.createObjectURL(answer.data);
    made.push(url);
    return { ...entry, photo: url };
  };
  const loaded: (CraftingEntry | undefined)[] = [];
  for (const entry of listed.data.entries) {
    loaded.push(await withPhoto(entry));
  }

  const readings = held.get(config) ?? new Set();
  older.forEach((urls) => {
    urls.forEach((url) => URL.revokeObjectURL(url));
    readings.delete(urls);
  });
  held.set(config, readings.add(made));

  const shown = new Set(loaded.filter((entry) => entry?.available).map((entry) => entry?.craft));
  const entries = listed.data.entries.flatMap((entry, at): CraftingEntry[] => {
    const kept = loaded[at];
    if (kept !== undefined) return [kept];
    const first = listed.data.entries.findIndex((other) => other.craft === entry.craft) === at;
    return first && !shown.has(entry.craft) ? [{ available: false, craft: entry.craft, message: failure[entry.craft] }] : [];
  });
  return { status: 200, data: { entries } };
}
