import type { Page } from '@playwright/test';

import type { CampingPayload, CampingRequest } from '../../lib/boundary/client';
import type { ModuleAnswer } from '../../lib/payload';
import { boardTest, photoAt, type BoardModule, type Turn } from '../../../tests/render/moodboard-page';

/** A campground as one place answers it; the photos are the number it carries. */
type Campground = Omit<CampingPayload, 'mediaType' | 'photos'> & { photos?: number };

export type Place = Campground | ModuleAnswer;

const isAnswer = (place: Place): place is ModuleAnswer => 'status' in place;

/** Photos a place may carry at most: the configuration's ceiling, 14, rounded up, so `photoAt` never repeats one. */
const PHOTOS_A_PLACE = 16;

/** A campground with the fields a default card needs. */
export const named = (name: string, fields: Partial<Campground> = {}): Campground => ({
  name,
  park: `${name} Park`,
  state: 'UT',
  parkDescription: `About the park of ${name}.`,
  description: `About ${name}.`,
  ...fields,
});

/** Camping's page: place `at` answers its campground, photo `j` drawn as `photoAt(at * 16 + j)`. */
export const camping: BoardModule<Place, Fields> = {
  module: 'camping',
  readIntervalMs: 5 * 60 * 1000,
  options: (places, intervalS = 45) => ({
    count: places.length,
    photos_per_campground: Math.max(1, ...places.map((place) => (isAnswer(place) ? 1 : (place.photos ?? 1)))),
    rotation_interval_seconds: intervalS,
  }),
  placeOf: (body) => (body as CampingRequest).position - 1,
  answer: (place, at, body) =>
    isAnswer(place)
      ? place
      : {
          status: 200,
          data: {
            ...place,
            mediaType: 'image/jpeg',
            photos: Array.from({ length: Math.min(place.photos ?? 1, (body as CampingRequest).photos) }, (_, photo) => photoAt(at * PHOTOS_A_PLACE + photo)),
          } satisfies CampingPayload,
        },
  fields,
};

type Fields = Awaited<ReturnType<typeof fields>>;

/** A turn labelled `name/kind`, a photo turn by its step. */
export const labelOf = (turn: Turn<Fields>) => `${turn.title}/${turn.kind}${turn.kind === 'photo' && turn.photo !== null ? turn.photo % PHOTOS_A_PLACE : ''}`;

/** Camping's own fields of the turn shown: which body is drawn, its park line and its paragraphs. */
function fields(page: Page) {
  return page.evaluate(() => {
    const module = document.querySelector<HTMLElement>('[data-module="camping"]')!;
    const drawn = (selector: string) => module.querySelector<HTMLElement>(selector)?.checkVisibility({ visibilityProperty: true }) ?? false;
    const paragraph = (selector: string) => {
      const box = module.querySelector(selector)!.getBoundingClientRect();
      return { text: module.querySelector(selector)!.textContent ?? '', visible: drawn(selector), top: box.top, bottom: box.bottom };
    };
    return {
      kind: module.querySelector('[data-card-status-label]')?.textContent ? ('closed' as const) : drawn('[data-camping-photos]') ? ('photo' as const) : ('text' as const),
      park: module.querySelector('[data-camping-park]')?.textContent ?? '',
      parkDescription: paragraph('[data-camping-park-description]'),
      description: paragraph('[data-camping-description]'),
      divider: { present: module.querySelectorAll('[data-camping-divider]').length, visible: drawn('[data-camping-divider]') },
    };
  });
}

export const test = boardTest(camping);
