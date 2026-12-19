import type { CampingOptions, ModuleOptions } from '../../config/types';
import { postApiCamping, type postApiCampingResponseError } from '../../lib/boundary/client';
import { createPlaceReader, objectUrls, type Cause, type Entries, type Reading } from '../../lib/moodboard/read';

/**
 * One turn of the rotation: a campground with its photos as object URLs, or the failure of the read
 * as a whole, always place 0; each carries the place it is, by ask index.
 */
export type CampingEntry =
  | {
      readonly available: true;
      readonly place: number;
      readonly name: string;
      readonly park: string;
      readonly state: string;
      readonly parkDescription: string;
      readonly description: string;
      readonly photos: readonly string[];
    }
  | { readonly available: false; readonly place: number; readonly message: string };

/** The reading the component draws: the entries in rotation order, computed on each access. */
export type CampingEntries = Entries<CampingEntry>;

/** What the read hands the host: the reading the component draws, or the route's failure. */
export type CampingReading = Reading<CampingEntry, postApiCampingResponseError>;

/** The failure wording by why the first place has no campground. */
const WORDING = {
  failed: 'Campgrounds unavailable',
  none: 'No campgrounds right now',
  unread: 'Campgrounds not loaded',
} as const satisfies Record<Cause, string>;

type Ask = { position: number; photos: number };
type Available = Omit<Extract<CampingEntry, { available: true }>, 'place'>;

/**
 * The camping reading: each place asked for in turn, one request at a time, each with the
 * framework's read time to itself, at the box the page draws its photos in, with each photo as an
 * object URL the component draws. The reading handed over is one object whose entries follow the
 * places as they answer, so a campground is drawn the moment it arrives. A read none of whose
 * places returns a campground, and every place answered, is one failure entry worded by the cause
 * the first place met. A read begun while a pass runs joins it.
 */
export const readCamping: (config: ModuleOptions) => Promise<CampingReading> = createPlaceReader<
  Ask,
  Available,
  CampingEntry,
  postApiCampingResponseError
>({
  asks: (config) => {
    const { count, photos_per_campground: photos } = config as Required<CampingOptions>;
    return Array.from({ length: count as number }, (_, at) => ({ position: at + 1, photos: photos as number }));
  },
  boxSelector: '[data-camping-photo]',
  async fetch({ position, photos }, { width, height }, signal) {
    const answer = await postApiCamping({ position, photos, width, height }, { signal });
    if (answer.status === 200) {
      const { name, park, state, parkDescription, description, mediaType } = answer.data;
      const urls = objectUrls(answer.data.photos, mediaType);
      return { kind: 'card', card: { available: true, name, park, state, parkDescription, description, photos: urls } };
    }
    return answer.status === 204 ? { kind: 'none' } : { kind: 'failed', failure: answer };
  },
  release: (card) => card.photos.forEach((photo) => URL.revokeObjectURL(photo)),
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
