import type { CraftingOptions, ModuleOptions } from '../../config/types';
import {
  postApiCrafting,
  postApiCraftingPhoto,
  type CraftingEntries,
  type CraftingEntry,
  type postApiCraftingPhotoResponseError,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';

/** What the read hands the host: the reading the component draws, or a failure of either route. */
export type CraftingReading =
  | { readonly status: 200; readonly data: CraftingEntries }
  | postApiCraftingResponseError
  | Pick<postApiCraftingPhotoResponseError, 'status' | 'data'>;

/** Each placement's last reading's object URLs, revoked once its next reading replaces them. */
const held = new WeakMap<ModuleOptions, string[]>();

/** The one pair a craft is asked for, renamed from the configuration's own spelling. */
function pair(feed: Required<CraftingOptions>['knitting']) {
  return { count: feed.count as number, fromNewest: feed.from_newest as number };
}

/**
 * The crafting reading: the list, then each listed photo as an object URL the component draws. A
 * project whose photo does not come back is left out; where that leaves nothing, the reading is the
 * first photo failure.
 */
export async function readCrafting(config: ModuleOptions, options?: RequestInit): Promise<CraftingReading> {
  const { knitting, sewing, quilting } = config as Required<CraftingOptions>;
  const listed = await postApiCrafting(
    { knitting: pair(knitting), sewing: pair(sewing), quilting: pair(quilting) },
    options,
  );
  if (listed.status !== 200) return listed;

  const made: string[] = [];
  let failed: postApiCraftingPhotoResponseError | undefined;
  const withPhoto = async (entry: CraftingEntry): Promise<CraftingEntry | undefined> => {
    if (!entry.available) return entry;
    const answer = await postApiCraftingPhoto({ path: entry.photo as string }, options).catch(() => undefined);
    if (answer?.status !== 200) {
      failed ??= answer;
      return undefined;
    }
    const url = URL.createObjectURL(answer.data);
    made.push(url);
    return { ...entry, photo: url };
  };
  const entries = (await Promise.all(listed.data.entries.map(withPhoto))).filter((entry) => entry !== undefined);
  if (options?.signal?.aborted) {
    made.forEach((url) => URL.revokeObjectURL(url));
    throw options.signal.reason;
  }

  held.get(config)?.forEach((url) => URL.revokeObjectURL(url));
  held.set(config, made);
  if (entries.length > 0) return { status: 200, data: { entries } };
  if (failed === undefined) throw new Error('No photo came back.');
  // The client reads every photo answer as bytes, so a failure's body arrives as a Blob.
  return { status: failed.status, data: JSON.parse(await (failed.data as unknown as Blob).text()) };
}
