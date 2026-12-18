import { SvelteMap } from 'svelte/reactivity';

import type { CraftingOptions, ModuleOptions } from '../../config/types';
import {
  postApiCrafting,
  type CraftingCraft,
  type CraftingPayload,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';

/** One turn of the rotation: a card with its photo as an object URL, or a craft's failure; each carries the place it is, by ask index. */
export type CraftingEntry =
  | {
      readonly available: true;
      readonly place: number;
      readonly craft: CraftingCraft;
      readonly title: CraftingPayload['title'];
      readonly photo: string;
    }
  | { readonly available: false; readonly place: number; readonly craft: CraftingCraft; readonly message: string };

/** The reading the component draws: the entries in rotation order, computed on each access. */
export type CraftingEntries = { readonly entries: readonly CraftingEntry[] };

/** What the read hands the host: the reading the component draws, or the route's failure. */
export type CraftingReading = { readonly status: 200; readonly data: CraftingEntries } | postApiCraftingResponseError;

/** Why a craft has no card: its feed failed, it has no project to show, or its place was never answered. */
type Cause = 'failed' | 'none' | 'unread';

/** Each craft's failure wording by cause; its keys are the crafts in the order the rotation takes them. */
const WORDING = {
  knitting: { failed: 'Knitting feed unavailable', none: 'No knitting project to show', unread: 'Knitting not loaded' },
  sewing: { failed: 'Sewing feed unavailable', none: 'No sewing project to show', unread: 'Sewing not loaded' },
  quilting: { failed: 'Quilting feed unavailable', none: 'No quilting project to show', unread: 'Quilting not loaded' },
} as const satisfies Record<CraftingCraft, Record<Cause, string>>;

const CRAFTS = Object.keys(WORDING) as CraftingCraft[];

/** Each placement's asks, its latest answer for each place by ask index, the reading over them, and the pass running. */
const placements = new WeakMap<
  ModuleOptions,
  {
    asks: readonly { craft: CraftingCraft; position: number }[];
    latest: SvelteMap<number, Extract<CraftingEntry, { available: true }> | Cause>;
    reading: { readonly status: 200; readonly data: CraftingEntries };
    running?: Promise<CraftingReading>;
  }
>();

/** The placement's asks: position by position, the crafts interleaved, each craft down to its count. */
function asksOf(crafts: Required<CraftingOptions>) {
  const asks: { craft: CraftingCraft; position: number }[] = [];
  const most = Math.max(...CRAFTS.map((craft) => crafts[craft].count as number));
  for (let position = 1; position <= most; position++) {
    for (const craft of CRAFTS) {
      if ((crafts[craft].count as number) >= position) asks.push({ craft, position });
    }
  }
  return asks;
}

/**
 * The crafting reading: each card asked for in turn, one request at a time, each with the
 * framework's read time to itself, at the box the page draws its photo in, with the photo as an
 * object URL the component draws. The reading handed over is one object whose entries follow the
 * places as they answer, so a card is drawn the moment it arrives. A craft none of whose places
 * comes back is its failure in its first place. A read begun while a pass runs joins it.
 */
export function readCrafting(config: ModuleOptions): Promise<CraftingReading> {
  const crafts = config as Required<CraftingOptions>;
  let placement = placements.get(config);
  if (!placement) {
    const asks = asksOf(crafts);
    const latest = new SvelteMap<number, Extract<CraftingEntry, { available: true }> | Cause>();
    const data: CraftingEntries = {
      get entries() {
        return asks.flatMap(({ craft, position }, place): CraftingEntry[] => {
          const answer = latest.get(place);
          if (typeof answer === 'object') return [answer];
          const craftPlaces = asks.map((ask, at) => (ask.craft === craft ? at : -1)).filter((at) => at >= 0);
          const failed = craftPlaces.every((at) => latest.has(at) && typeof latest.get(at) === 'string');
          return position === 1 && failed ? [{ available: false, place, craft, message: WORDING[craft][answer as Cause] }] : [];
        });
      },
    };
    Object.setPrototypeOf(data, null); // not a plain object, so the host's $state keeps it unproxied
    placement = { asks, latest, reading: { status: 200, data } };
    placements.set(config, placement);
  }
  if (placement.running) return placement.running;

  const { asks, latest, reading } = placement;
  const { promise, resolve, reject } = Promise.withResolvers<CraftingReading>();
  placement.running = promise;
  const running = placement;
  void (async () => {
    const photo = document.querySelector('[data-crafting-photo]')!;
    photo.getBoundingClientRect(); // lays the module's text out, so a font it needs is loading before the wait
    await document.fonts.ready;
    const box = photo.getBoundingClientRect();
    const width = Math.floor(box.width * devicePixelRatio);
    const height = Math.floor(box.height * devicePixelRatio);

    let firstFailure: postApiCraftingResponseError | undefined;
    for (const [place, { craft, position }] of asks.entries()) {
      let answered: Extract<CraftingEntry, { available: true }> | Cause;
      try {
        const answer = await postApiCrafting(
          { craft, position, fromNewest: crafts[craft].from_newest as number, width, height },
          { signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS) },
        );
        if (answer.status === 200) {
          const bytes = Uint8Array.fromBase64(answer.data.photo);
          const url = URL.createObjectURL(new Blob([bytes], { type: answer.data.mediaType }));
          answered = { available: true, place, craft, title: answer.data.title, photo: url };
        } else if (answer.status === 204) {
          answered = 'none';
        } else {
          answered = 'failed';
          firstFailure ??= answer;
        }
      } catch {
        answered = 'unread';
      }
      const replaced = latest.get(place);
      latest.set(place, answered);
      if (typeof replaced === 'object') URL.revokeObjectURL(replaced.photo);
      // Handed over once there is something to draw and some place has come back; a card kept
      // from an earlier pass counts until its own place answers again.
      if (reading.data.entries.length > 0 && [...latest.values()].some((o) => o !== 'failed' && o !== 'unread')) {
        resolve(reading);
      }
    }

    if (firstFailure) resolve(firstFailure);
    else reject(new Error('no card request was answered'));
  })()
    .catch(reject)
    .finally(() => {
      running.running = undefined;
    });
  return promise;
}
