import type { CraftingOptions, ModuleOptions } from '../../config/types';
import {
  postApiCrafting,
  postApiCraftingPhoto,
  type ClientRejection,
  type CraftingEntries,
  type CraftingEntry,
  type postApiCraftingResponseError,
  type UpstreamFailure,
} from '../../lib/boundary/client';

/** A photo route failure with its body read as the JSON the route wrote. */
interface PhotoFailure {
  readonly status: number;
  readonly data: ClientRejection | UpstreamFailure;
}

/** What the read hands the host: the reading the component draws, or a failure of either route. */
export type CraftingReading =
  | { readonly status: 200; readonly data: CraftingEntries }
  | postApiCraftingResponseError
  | PhotoFailure;

/**
 * The object URLs each placement's last reading holds, by the placement's configuration. A reading
 * revokes the previous one's once it settles, so a display that runs for weeks holds only the
 * photos in view.
 */
const held = new WeakMap<ModuleOptions, string[]>();

/** The one pair a craft is asked for, renamed from the configuration's own spelling. */
function pair(feed: Required<CraftingOptions>['knitting']) {
  return { count: feed.count as number, fromNewest: feed.from_newest as number };
}

/**
 * A failing photo answer with its body read as the JSON the route wrote. The generated client reads
 * every photo answer as bytes, so a failure's structured body arrives as a Blob.
 */
async function asFailure(answer: { status: number; data: unknown }): Promise<PhotoFailure> {
  const data = answer.data instanceof Blob ? await answer.data.text().then(parsed, () => answer.data) : answer.data;
  return { status: answer.status, data: data as PhotoFailure['data'] };
}

function parsed(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

/** Why an entry's photo did not come back: the answer the photo route gave, or what was thrown. */
type Missing = { answer: PhotoFailure } | { thrown: unknown };

/**
 * An entry with its photo drawn from the bytes the photo route answers, as an object URL; an entry
 * whose photo does not come back is dropped, and why is recorded in `missing`. A failure entry has
 * no photo and passes unchanged.
 */
async function withPhoto(
  entry: CraftingEntry,
  made: string[],
  missing: Missing[],
  options?: RequestInit,
): Promise<CraftingEntry | undefined> {
  if (!entry.available) return entry;
  try {
    const answer = await postApiCraftingPhoto({ path: entry.photo as string }, options);
    if (answer.status !== 200) {
      missing.push({ answer: await asFailure(answer) });
      return undefined;
    }
    const url = URL.createObjectURL(answer.data);
    made.push(url);
    return { ...entry, photo: url };
  } catch (thrown) {
    missing.push({ thrown });
    return undefined;
  }
}

/**
 * The crafting reading: the list, then each listed photo's bytes in parallel, handed on as entries
 * whose `photo` is an object URL the component draws as it is. Where no entry's photo comes back, the
 * reading is the first photo failure.
 */
export async function readCrafting(config: ModuleOptions, options?: RequestInit): Promise<CraftingReading> {
  const { knitting, sewing, quilting } = config as Required<CraftingOptions>;
  const listed = await postApiCrafting(
    { knitting: pair(knitting), sewing: pair(sewing), quilting: pair(quilting) },
    options,
  );
  if (listed.status !== 200) return listed;

  const made: string[] = [];
  const missing: Missing[] = [];
  const settled = await Promise.all(listed.data.entries.map((entry) => withPhoto(entry, made, missing, options)));
  const entries = settled.filter((entry) => entry !== undefined);
  if (options?.signal?.aborted) {
    made.forEach((url) => URL.revokeObjectURL(url));
    throw options.signal.reason;
  }

  held.get(config)?.forEach((url) => URL.revokeObjectURL(url));
  held.set(config, made);
  if (entries.length === 0 && missing.length > 0) {
    const [first] = missing;
    if ('answer' in first) return first.answer;
    throw first.thrown;
  }
  return { status: 200, data: { entries } };
}
