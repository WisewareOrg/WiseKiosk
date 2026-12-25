/**
 * Pins the component's props to the boundary; `.svelte` props are opaque to `tsc`, so pinned here.
 * the shared `typescript` check (`just check`) compiles this against a freshly regenerated client.
 */

import type { CampingOptions } from '../../src/config/types';
import type { postApiCampingResponseError } from '../../src/lib/boundary/client';
import type { Payload } from '../../src/lib/payload';
import type { CampingEntries } from '../../src/modules/camping/camping';

/** What the host hands this module: whether the backend is there, the placement's configuration, and its payload. */
interface CampingProps {
  reachable: boolean;
  config: CampingOptions;
  payload: Payload<CampingEntries>;
}

/**
 * The failure arm, both ways round: what the component renders is projected off the bodies the
 * route answers with at every failing status.
 */
declare const drawnFailure: Extract<CampingProps['payload'], { state: 'unavailable' }>['failure'];
declare const servedFailure: Pick<postApiCampingResponseError['data'], 'message'>;

drawnFailure satisfies Pick<postApiCampingResponseError['data'], 'message'>;
servedFailure satisfies Extract<CampingProps['payload'], { state: 'unavailable' }>['failure'];
