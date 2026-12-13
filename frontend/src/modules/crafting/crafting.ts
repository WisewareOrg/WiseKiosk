/**
 * The crafting module's read: its requests, its page-wide turn and how a read's answers become one
 * reading.
 */

import type { ModuleOptions } from '../../config/types';
import type { CraftingProject, postApiCraftingResponseError } from '../../lib/boundary/client';

export async function readCrafting(
  _config: ModuleOptions,
  _options?: RequestInit,
): Promise<{ status: 200; data: CraftingProject[] } | postApiCraftingResponseError> {
  return {
    status: 503,
    data: {
      module: 'crafting',
      cause: 'upstream-failure',
      message: 'unimplemented',
    },
    headers: new Headers(),
  };
}
