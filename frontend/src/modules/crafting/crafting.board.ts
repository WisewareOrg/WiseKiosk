import type { Page } from '@playwright/test';

import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import type { ModuleAnswer } from '../../lib/payload';
import { boardTest, photoAt, type BoardModule } from '../../../tests/render/moodboard-page';

/** The crafts a place answers, in the order a place's three rows take. */
const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** One place's reply: a project by its title, or the answer verbatim. */
export type Place = string | ModuleAnswer;

/** Crafting's own fields of the turn shown. */
export interface Fields {
  srcs: string[];
  titleBottom: number;
  photoTop: number | null;
}

/**
 * Crafting's page: `places` is the rotation in display order, place *i* being craft `i % 3`'s place `⌊i/3⌋ + 1`, the
 * order the page asks in; each answers a card titled by it with photo `photoAt(i)`.
 */
const crafting: BoardModule<Place, Fields> = {
  module: 'crafting',
  readIntervalMs: 5 * 60 * 1000,
  /** The module's configuration for these places and a rotation interval in seconds. */
  options: (places, intervalS = 11) => ({
    rotation_interval_seconds: intervalS,
    ...Object.fromEntries(
      CRAFTS.map((craft, index) => [
        craft,
        { count: places.filter((_, at) => at % 3 === index).length, from_newest: 10 },
      ]),
    ),
  }),
  /** The index of the place and craft a request asks for. */
  placeOf: (body) => ((body as CraftingRequest).position - 1) * 3 + CRAFTS.indexOf((body as CraftingRequest).craft),
  /** The response a place gives to a request. */
  answer: (place, at) =>
    typeof place !== 'string'
      ? place
      : { status: 200, data: { title: place, mediaType: 'image/jpeg', photo: photoAt(at) } satisfies CraftingPayload },
  fields,
};

/** Crafting's own fields of the turn shown: its image sources, and where its title and photo sit. */
function fields(page: Page): Promise<Fields> {
  return page.evaluate(() => {
    const card = document.querySelector<HTMLElement>('[data-module="crafting"] [data-card]')!;
    return {
      srcs: [...card.querySelectorAll('img')].flatMap((img) => img.getAttribute('src') ?? []),
      titleBottom: card.querySelector('[data-crafting-title]')!.getBoundingClientRect().bottom,
      photoTop: card.querySelector('[data-crafting-photo]')?.getBoundingClientRect().top ?? null,
    };
  });
}

/** The Playwright test whose page serves crafting's places. */
export const test: ReturnType<typeof boardTest<Place, Fields>> = boardTest(crafting);
