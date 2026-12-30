import type { CampingOptions } from '../../config/types';
import { postApiCamping, type CampingPayload, type postApiCampingResponseError } from '../../lib/boundary/client';
import { createPlaceReader, objectUrls, type Cause, type Entries } from '../../lib/moodboard/read';

/**
 * One turn of the rotation: a campground with its photos as object URLs, or the failure of the read
 * as a whole, always place 0; each carries the place it is, by ask index.
 */
export type CampingEntry =
  | {
      readonly available: true;
      readonly place: number;
      readonly name: CampingPayload['name'];
      readonly park: CampingPayload['park'];
      readonly state: CampingPayload['state'];
      readonly parkDescription: CampingPayload['parkDescription'];
      readonly description: CampingPayload['description'];
      readonly photos: readonly string[];
    }
  | { readonly available: false; readonly place: number; readonly message: string };

/** The reading the component draws: the entries in rotation order, computed on each access. */
export type CampingEntries = Entries<CampingEntry>;

/** The failure wording by why the first place has no campground. */
const WORDING = {
  failed: 'Campgrounds unavailable',
  none: 'No campgrounds right now',
  unread: 'Campgrounds not loaded',
} as const satisfies Record<Cause, string>;

interface Ask {
  position: number;
  photos: number;
}
type AvailableCard = Omit<Extract<CampingEntry, { available: true }>, 'place'>;

/** The reader `createPlaceReader` builds for camping. */
export type CampingReader = ReturnType<
  typeof createPlaceReader<Ask, AvailableCard, CampingEntry, postApiCampingResponseError>
>;

const reader = createPlaceReader<Ask, AvailableCard, CampingEntry, postApiCampingResponseError>({
  asks: (config) => {
    const { count, photos_per_campground: photos } = config as Required<CampingOptions>;
    return Array.from({ length: count }, (_, at) => ({ position: at + 1, photos }));
  },
  async fetch({ position, photos }, { width, height }, signal) {
    const answer = await postApiCamping({ position, photos, width, height }, { signal });
    if (answer.status === 200) {
      const { name, park, state, parkDescription, description, mediaType } = answer.data;
      const urls = objectUrls(answer.data.photos, mediaType);
      return { kind: 'card', card: { available: true, name, park, state, parkDescription, description, photos: urls } };
    }
    return answer.status === 204 ? { kind: 'none' } : { kind: 'failed', failure: answer };
  },
  release: (card) => {
    card.photos.forEach((photo) => {
      URL.revokeObjectURL(photo);
    });
  },
  entries: (places, asks) => {
    const cards = asks.flatMap((_, place): CampingEntry[] => {
      const answer = places.get(place);
      return answer?.kind === 'card' ? [{ ...answer.card, place }] : [];
    });
    if (cards.length > 0) return cards;
    const first = places.get(0);
    return places.size === asks.length && first && first.kind !== 'card'
      ? [{ available: false, place: 0, message: WORDING[first.kind] }]
      : [];
  },
});

/**
 * The camping reading, over `createPlaceReader`, with each photo an object URL the component draws.
 * A read none of whose places returns a campground, and every place answered, is one failure entry
 * worded by the cause the first place met.
 */
export const readCamping: CampingReader['read'] = reader.read;

/** The element action that gives the reader the box its photo is drawn in. */
export const photoBox: CampingReader['photoBox'] = reader.photoBox;
