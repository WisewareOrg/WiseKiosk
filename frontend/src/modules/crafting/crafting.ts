import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, postApiCraftingResponseError } from '../../lib/boundary/client';

/** One turn of the rotation: a card with its photo as an object URL, or a craft's failure. */
export type CraftingEntry =
  | { readonly available: true; readonly craft: CraftingCraft; readonly title: CraftingPayload['title']; readonly photo: string }
  | { readonly available: false; readonly craft: CraftingCraft; readonly message: string };

/** The reading the component draws: the entries in rotation order. */
export type CraftingEntries = readonly CraftingEntry[];

/** What the read hands the host: the reading the component draws, or the route's failure. */
export type CraftingReading = { readonly status: 200; readonly data: CraftingEntries } | postApiCraftingResponseError;

/** The crafting reading. */
export async function readCrafting(_config: ModuleOptions, _options?: RequestInit): Promise<CraftingReading> {
  return { status: 200, data: [] };
}
