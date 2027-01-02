import type { Page } from "@playwright/test";

import { LIVENESS_INTERVAL_MS } from "../../src/lib/liveness";
import {
    advanceHostClock,
    expect,
    holdHostClock,
    render,
    serveModuleData,
    test,
    unmountApp,
    type Fixture,
} from "./harness";

/**
 * The page's real teardown path: `main.ts`'s re-exported `unmount`, called on the instance its own
 * `mountApp()` produced — the same call an operator's own script would make, not a substitute for one.
 * Uncited: this covers behaviour the display's own lifecycle holds itself to, not an obligation the
 * tree states.
 */
const FIXTURE: Fixture = {
    modules: [{ region: "top_bar", module: "clock" }],
};

/** Wraps the page's current `fetch` to count calls asking `/healthz`, without changing its answer. */
async function countHealthzAsks(page: Page): Promise<() => Promise<number>> {
    await page.evaluate(() => {
        const answering = window.fetch.bind(window);
        (window as unknown as { healthzAsks: number }).healthzAsks = 0;
        window.fetch = (input, init) => {
            const url = new URL(
                input instanceof Request ? input.url : String(input),
                location.href,
            );
            if (url.pathname === "/healthz") {
                (window as unknown as { healthzAsks: number }).healthzAsks += 1;
            }
            return answering(input, init);
        };
    });
    return () =>
        page.evaluate(
            () => (window as unknown as { healthzAsks: number }).healthzAsks,
        );
}

test("stops polling the backend once unmounted", async ({ page }) => {
    await holdHostClock(page, new Date("2024-01-01T00:00:00.000Z"));
    const pageErrors: string[] = [];
    page.on("pageerror", (error) => pageErrors.push(error.message));

    await render(page, FIXTURE);
    const healthzAsks = await countHealthzAsks(page);
    await advanceHostClock(page, LIVENESS_INTERVAL_MS);
    const askedBeforeUnmount = await healthzAsks();
    expect(askedBeforeUnmount).toBeGreaterThan(0);

    await unmountApp(page);

    await advanceHostClock(page, LIVENESS_INTERVAL_MS * 3);
    const askedAfterUnmount = await healthzAsks();

    expect(askedAfterUnmount).toBe(askedBeforeUnmount);
    expect(pageErrors).toHaveLength(0);
});

/** Reads the delay of every interval the page has set and not cleared, watched from before its first script runs. */
async function watchIntervals(page: Page): Promise<() => Promise<number[]>> {
    await page.addInitScript(() => {
        const running = new Map<number, number>();
        (window as unknown as { intervals: Map<number, number> }).intervals =
            running;
        const set = window.setInterval.bind(window);
        const clear = window.clearInterval.bind(window);
        window.setInterval = ((handler: () => void, delay: number) => {
            const id = set(handler, delay);
            running.set(id, delay);
            return id;
        }) as typeof window.setInterval;
        window.clearInterval = (id) => {
            running.delete(id as number);
            clear(id);
        };
    });
    return () =>
        page.evaluate(() => [
            ...(
                window as unknown as { intervals: Map<number, number> }
            ).intervals.values(),
        ]);
}

/**
 * The modules that set an interval of their own whatever they are served, with the delay it is given. Camping
 * is not here: its photo step runs only while the campground on screen has two or more photos, which this
 * table's 502 answer never serves. A module is torn down on the display too, when it stops drawing and is
 * drawn again, and an interval left behind then runs for as long as the page is open.
 */
const TICKING = [
    { module: "clock", options: {}, ownIntervalMs: 1_000 },
    {
        module: "weather",
        options: {
            location: { lat: 42.36, lon: -71.06 },
            series_switch_seconds: 17,
        },
        ownIntervalMs: 17_000,
    },
    {
        module: "park_wait_times",
        options: {
            parks: ["Epcot"],
            columns: 1,
            rows: 1,
            rotation_interval_seconds: 17,
        },
        ownIntervalMs: 17_000,
    },
];

for (const { module, options, ownIntervalMs } of TICKING) {
    test(`stops the ${module} module’s own interval once unmounted`, async ({
        page,
    }) => {
        const intervals = await watchIntervals(page);
        await serveModuleData(page, () => ({
            status: 502,
            data: { message: "The source did not answer." },
        }));
        await render(page, {
            modules: [{ region: "middle_center", module, options }],
        });
        expect(
            await intervals(),
            "the module’s own interval is running",
        ).toContain(ownIntervalMs);

        await unmountApp(page);

        expect(
            await intervals(),
            "the module’s own interval is no longer running",
        ).not.toContain(ownIntervalMs);
    });
}
