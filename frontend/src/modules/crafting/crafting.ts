import type { CraftingOptions, ModuleOptions } from "../../config/types";
import {
    postApiCrafting,
    type CraftingCraft,
    type CraftingPayload,
    type postApiCraftingResponseError,
} from "../../lib/boundary/client";

/** One turn of the rotation: a card with its photo as an object URL, or a craft's failure. */
export type CraftingEntry =
    | {
          readonly available: true;
          readonly craft: CraftingCraft;
          readonly title: CraftingPayload["title"];
          readonly photo: string;
      }
    | {
          readonly available: false;
          readonly craft: CraftingCraft;
          readonly message: string;
      };

/** The reading the component draws: the entries in rotation order. */
export type CraftingEntries = readonly CraftingEntry[];

/** What the read hands the host: the reading the component draws, or the route's failure. */
export type CraftingReading =
    | { readonly status: 200; readonly data: CraftingEntries }
    | postApiCraftingResponseError;

/** Why a craft has no card: its feed failed, it has no project to show, or its place was never answered. */
type Cause = "failed" | "none" | "unread";

/** Each craft's failure wording by cause; its keys are the crafts in the order the rotation takes them. */
const WORDING = {
    knitting: {
        failed: "Knitting feed unavailable",
        none: "No knitting project to show",
        unread: "Knitting not loaded",
    },
    sewing: {
        failed: "Sewing feed unavailable",
        none: "No sewing project to show",
        unread: "Sewing not loaded",
    },
    quilting: {
        failed: "Quilting feed unavailable",
        none: "No quilting project to show",
        unread: "Quilting not loaded",
    },
} as const satisfies Record<CraftingCraft, Record<Cause, string>>;

const CRAFTS = Object.keys(WORDING) as CraftingCraft[];

/** Each placement's settled readings' object URLs, each revoked by a read that started after it settled. */
const held = new WeakMap<ModuleOptions, Set<string[]>>();

/** The read each placement is running, so a read begun meanwhile joins it. */
const running = new WeakMap<ModuleOptions, Promise<CraftingReading>>();

/** The size to ask for: the wrapper's width in device pixels, or undefined where it cannot be measured. */
function measuredSize(): number | undefined {
    const width = document
        .querySelector("[data-crafting]")
        ?.getBoundingClientRect().width;
    return width !== undefined && Number.isFinite(width) && width > 0
        ? Math.ceil(width * devicePixelRatio)
        : undefined;
}

/**
 * The crafting reading: each card asked for in turn, one request at a time, at the size the page
 * draws its photo, with the photo as an object URL the component draws. A card that does not come
 * back is left out, and a craft left with none is its failure in its first card's place. One read
 * runs at a time per placement; a read begun while it runs joins it. The read is held to the
 * deadline its host gives it.
 */
export function readCrafting(
    config: ModuleOptions,
    options?: RequestInit,
): Promise<CraftingReading> {
    const joined = running.get(config);
    if (joined) return joined;
    const read = readOnce(config, options).finally(() =>
        running.delete(config),
    );
    running.set(config, read);
    return read;
}

async function readOnce(
    config: ModuleOptions,
    options?: RequestInit,
): Promise<CraftingReading> {
    const crafts = config as Required<CraftingOptions>;
    const older = [...(held.get(config) ?? [])];
    const size = measuredSize();

    const asks: { craft: CraftingCraft; position: number }[] = [];
    const most = Math.max(
        ...CRAFTS.map((craft) => crafts[craft].count as number),
    );
    for (let position = 1; position <= most; position++) {
        for (const craft of CRAFTS) {
            if ((crafts[craft].count as number) >= position)
                asks.push({ craft, position });
        }
    }

    const made: string[] = [];
    const cards = new Map<number, CraftingEntry>();
    const causes = new Map<number, Cause>();
    let came = false;
    let firstFailure: postApiCraftingResponseError | undefined;
    if (size !== undefined) {
        for (const [at, { craft, position }] of asks.entries()) {
            try {
                const answer = await postApiCrafting(
                    {
                        craft,
                        position,
                        fromNewest: crafts[craft].from_newest as number,
                        size,
                    },
                    options,
                );
                if (answer.status === 200) {
                    came = true;
                    const bytes = Uint8Array.fromBase64(answer.data.photo);
                    const url = URL.createObjectURL(
                        new Blob([bytes], { type: answer.data.mediaType }),
                    );
                    made.push(url);
                    cards.set(at, {
                        available: true,
                        craft,
                        title: answer.data.title,
                        photo: url,
                    });
                } else if (answer.status === 204) {
                    came = true;
                    causes.set(at, "none");
                } else {
                    causes.set(at, "failed");
                    firstFailure ??= answer;
                }
            } catch {
                // A card that does not come back is left out.
            }
        }

        if (!came) {
            if (firstFailure) return firstFailure;
            throw new Error("no card request was answered");
        }
    }

    const readings = held.get(config) ?? new Set();
    older.forEach((urls) => {
        urls.forEach((url) => URL.revokeObjectURL(url));
        readings.delete(urls);
    });
    held.set(config, readings.add(made));

    const shown = new Set([...cards.values()].map((entry) => entry.craft));
    const asked = new Set<CraftingCraft>();
    const entries = asks.flatMap(({ craft }, at): CraftingEntry[] => {
        const card = cards.get(at);
        const first = !asked.has(craft);
        asked.add(craft);
        if (card) return [card];
        return first && !shown.has(craft)
            ? [
                  {
                      available: false,
                      craft,
                      message: WORDING[craft][causes.get(at) ?? "unread"],
                  },
              ]
            : [];
    });
    return { status: 200, data: entries };
}
