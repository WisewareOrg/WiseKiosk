/**
 * Pins the component's props to the boundary; `.svelte` props are opaque to `tsc`, so pinned here.
 * the shared `typescript` check (`just check`) compiles this against a freshly regenerated client.
 */

import type { CraftingOptions } from '../../src/config/types';
import type { postApiCraftingResponseError } from '../../src/lib/boundary/client';
import type { Payload } from '../../src/lib/payload';
import type { CraftingEntries } from '../../src/modules/crafting/crafting';

/** What the host hands this module: whether the backend is there, the placement's configuration, and its payload. */
interface CraftingProps {
  reachable: boolean;
  config: CraftingOptions;
  payload: Payload<CraftingEntries>;
}

/**
 * The failure arm, both ways round: what the component renders is projected off the bodies the
 * route answers with at every failing status.
 */
declare const drawnFailure: Extract<CraftingProps['payload'], { state: 'unavailable' }>['failure'];
declare const servedFailure: Pick<postApiCraftingResponseError['data'], 'message'>;

drawnFailure satisfies Pick<postApiCraftingResponseError['data'], 'message'>;
servedFailure satisfies Extract<CraftingProps['payload'], { state: 'unavailable' }>['failure'];
