import type { CraftingOptions } from '../../config/types';
import {
  postApiCrafting,
  type CraftingCraft,
  type CraftingPayload,
  type postApiCraftingResponseError,
} from '../../lib/boundary/client';
import { createPlaceReader, objectUrls, type Cause, type Entries } from '../../lib/moodboard/read';

/**
 * One turn of the rotation: a card with its photo as an object URL, or a craft's failure; each carries the place it is,
 * by ask index.
 */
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
export type CraftingEntries = Entries<CraftingEntry>;

/** Each craft's failure wording by cause; its keys are the crafts in the order the rotation takes them. */
const WORDING = {
  knitting: { failed: 'Knitting feed unavailable', none: 'No knitting project to show', unread: 'Knitting not loaded' },
  sewing: { failed: 'Sewing feed unavailable', none: 'No sewing project to show', unread: 'Sewing not loaded' },
  quilting: { failed: 'Quilting feed unavailable', none: 'No quilting project to show', unread: 'Quilting not loaded' },
} as const satisfies Record<CraftingCraft, Record<Cause, string>>;

const CRAFTS = Object.keys(WORDING) as CraftingCraft[];

/** The placement's asks: position by position, the crafts interleaved, each craft down to its count. */
function asksOf(crafts: Required<CraftingOptions>) {
  const asks: Array<{ craft: CraftingCraft; position: number }> = [];
  const most = Math.max(...CRAFTS.map((craft) => crafts[craft].count!));
  for (let position = 1; position <= most; position++) {
    for (const craft of CRAFTS) {
      if (crafts[craft].count! >= position) asks.push({ craft, position });
    }
  }
  return asks;
}

interface Ask {
  craft: CraftingCraft;
  position: number;
  fromNewest: number;
}
type AvailableCard = Omit<Extract<CraftingEntry, { available: true }>, 'place'>;

/** The reader `createPlaceReader` builds for crafting. */
export type CraftingReader = ReturnType<
  typeof createPlaceReader<Ask, AvailableCard, CraftingEntry, postApiCraftingResponseError>
>;

const reader = createPlaceReader<Ask, AvailableCard, CraftingEntry, postApiCraftingResponseError>({
  asks: (config) => {
    const crafts = config as Required<CraftingOptions>;
    return asksOf(crafts).map(({ craft, position }) => ({
      craft,
      position,
      fromNewest: crafts[craft].from_newest!,
    }));
  },
  async fetch({ craft, position, fromNewest }, { width, height }, signal) {
    const answer = await postApiCrafting({ craft, position, fromNewest, width, height }, { signal });
    if (answer.status === 200) {
      const photo = objectUrls([answer.data.photo], answer.data.mediaType)[0]!;
      return { kind: 'card', card: { available: true, craft, title: answer.data.title, photo } };
    }
    return answer.status === 204 ? { kind: 'none' } : { kind: 'failed', failure: answer };
  },
  release: (card) => {
    URL.revokeObjectURL(card.photo);
  },
  entries: (places, asks) =>
    asks.flatMap(({ craft, position }, place): CraftingEntry[] => {
      const answer = places.get(place);
      if (answer?.kind === 'card') return [{ ...answer.card, place }];
      const craftPlaces = asks.map((ask, at) => (ask.craft === craft ? at : -1)).filter((at) => at >= 0);
      const noCard = craftPlaces.every((at) => places.has(at) && places.get(at)!.kind !== 'card');
      return answer && position === 1 && noCard
        ? [{ available: false, place, craft, message: WORDING[craft][answer.kind] }]
        : [];
    }),
});

/**
 * The crafting reading, over `createPlaceReader`, with the photo an object URL the component draws.
 * A craft none of whose places comes back is its failure in its first place.
 */
export const readCrafting: CraftingReader['read'] = reader.read;

/** The element action that gives the reader the box its photo is drawn in. */
export const photoBox: CraftingReader['photoBox'] = reader.photoBox;
