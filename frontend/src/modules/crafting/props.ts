/**
 * Pins the component's props to what the module's read hands it, which is built from the boundary's
 * generated types; `.svelte` props are opaque to `tsc`, so pinned here.
 * `just check-typecheck-frontend` compiles this against a freshly regenerated client.
 */

import type { CraftingOptions } from '../../config/types';
import type { CraftingProject } from '../../lib/boundary/client';
import type { Payload } from '../../lib/payload';
import type { readCrafting } from './crafting';

/** What the host hands this module: whether the backend is there, the placement's configuration, and its payload. */
export interface CraftingProps {
  reachable: boolean;
  config: CraftingOptions;
  payload: Payload<CraftingProject[]>;
}

/** What the read hands back: its reading at 200, or a failing answer as the route gave it. */
type Read = Awaited<ReturnType<typeof readCrafting>>;

declare const drawnReading: Extract<CraftingProps['payload'], { state: 'ok' }>['data'];
declare const readReading: Extract<Read, { status: 200 }>['data'];
declare const drawnFailure: Extract<CraftingProps['payload'], { state: 'unavailable' }>['failure'];
declare const readFailure: Pick<Exclude<Read, { status: 200 }>['data'], 'message'>;

drawnReading satisfies Extract<Read, { status: 200 }>['data'];
readReading satisfies Extract<CraftingProps['payload'], { state: 'ok' }>['data'];
drawnFailure satisfies Pick<Exclude<Read, { status: 200 }>['data'], 'message'>;
readFailure satisfies Extract<CraftingProps['payload'], { state: 'unavailable' }>['failure'];
