/**
 * Pins the component's props to the boundary; `.svelte` props are opaque to `tsc`, so pinned here.
 * `just check-typecheck-frontend` compiles this against a freshly regenerated client.
 */

import type { CraftingOptions } from "../../config/types";
import type {
    postApiCraftingResponseError,
    postApiCraftingResponseSuccess,
    CraftingPayload,
} from "../../lib/boundary/client";
import type { Payload } from "../../lib/payload";

/** What the host hands this module: whether the backend is there, the placement's configuration, and its payload. */
export interface CraftingProps {
    reachable: boolean;
    config: CraftingOptions;
    payload: Payload<CraftingPayload>;
}

/** The read arm as the component receives it, and as the route answers it at its one success status. */
declare const drawnReading: Extract<
    CraftingProps["payload"],
    { state: "ok" }
>["data"];
declare const servedReading: postApiCraftingResponseSuccess["data"];

/**
 * The failure arm, both ways round: what the component renders is projected off the bodies the
 * route answers with at every failing status.
 */
declare const drawnFailure: Extract<
    CraftingProps["payload"],
    { state: "unavailable" }
>["failure"];
declare const servedFailure: Pick<
    postApiCraftingResponseError["data"],
    "message"
>;

/** Both arms, pinned in both directions. */
drawnReading satisfies postApiCraftingResponseSuccess["data"];
servedReading satisfies Extract<
    CraftingProps["payload"],
    { state: "ok" }
>["data"];
drawnFailure satisfies Pick<postApiCraftingResponseError["data"], "message">;
servedFailure satisfies Extract<
    CraftingProps["payload"],
    { state: "unavailable" }
>["failure"];
