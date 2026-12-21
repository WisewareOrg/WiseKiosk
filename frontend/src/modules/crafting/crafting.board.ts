import type { Page } from '@playwright/test';

import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import type { ModuleAnswer } from '../../lib/payload';
import { boardTest, photoAt, type BoardModule } from '../../../tests/render/moodboard-page';

export const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** One place's reply: a project by its title, or the answer verbatim. */
export type Place = string | ModuleAnswer;

/** Crafting's page: `places` is the rotation in display order, place *i* being craft `i % 3`'s place `⌊i/3⌋ + 1`, the order the page asks in; each answers a card titled by it with photo `photoAt(i)`. */
export const crafting: BoardModule<Place, Awaited<ReturnType<typeof fields>>> = {
  module: 'crafting',
  readIntervalMs: 5 * 60 * 1000,
  options: (places, intervalS = 11) => ({
    rotation_interval_seconds: intervalS,
    ...Object.fromEntries(CRAFTS.map((craft, index) => [craft, { count: places.filter((_, at) => at % 3 === index).length, from_newest: 10 }])),
  }),
  placeOf: (body) => ((body as CraftingRequest).position - 1) * 3 + CRAFTS.indexOf((body as CraftingRequest).craft),
  answer: (place, at) => (typeof place !== 'string' ? place : { status: 200, data: { title: place, mediaType: 'image/jpeg', photo: photoAt(at) } satisfies CraftingPayload }),
  fields,
  label: (turn) => turn.title,
};

/** Crafting's own fields of the turn shown: its image sources, and where its title and photo sit. */
function fields(page: Page) {
  return page.evaluate(() => {
    const card = document.querySelector<HTMLElement>('[data-module="crafting"] [data-card]')!;
    return {
      srcs: [...card.querySelectorAll('img')].flatMap((img) => img.getAttribute('src') ?? []),
      titleBottom: card.querySelector('[data-crafting-title]')!.getBoundingClientRect().bottom,
      photoTop: card.querySelector('[data-crafting-photo]')?.getBoundingClientRect().top ?? null,
    };
  });
}

export const test = boardTest(crafting);
