import type { CraftingOptions } from '../../config/types';
import type { Payload } from '../../lib/payload';
import type { CraftingEntries } from './crafting';

/** What the host hands this module: whether the backend is there, the placement's configuration, and its payload. */
export interface CraftingProps {
  reachable: boolean;
  config: CraftingOptions;
  payload: Payload<CraftingEntries>;
}
