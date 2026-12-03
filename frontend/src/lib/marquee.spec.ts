import {
    expect,
    holdHostClock,
    render,
    test,
    type Fixture,
} from "../../tests/render/harness";
import { HOLD_HOME_S } from "./marquee-clock";

/** The marquee action's DOM contract, which needs layout. The cycle's timing is the clock's own and
    is pinned in `marquee-clock.test.ts`. */

const HOST_TIME = new Date("2026-08-31T14:00:00Z");

/** Driven time for the action's measurement frame, which `page.clock` holds queued. */
const MEASURE_FRAME_MS = 100;

const FITTING_NAME = "Short";
/** Wider than the host's column at every render viewport. */
const OVERFLOWING_NAME =
    "A name far wider than the ten em column it is drawn in, at any viewport the display supports";

const COLUMN = "[data-column]";

function hosting(names: string[]): Fixture {
    return {
        modules: [
            {
                region: "middle_center",
                module: "lib-marquee",
                options: { names },
            },
        ],
    };
}

test("marks and scrolls a column whose text overflows it, and leaves a column whose text fits unmarked and still", async ({
    page,
}) => {
    await holdHostClock(page, HOST_TIME);
    await render(page, hosting([FITTING_NAME, OVERFLOWING_NAME]));
    await page.clock.runFor(MEASURE_FRAME_MS);

    const fitting = page.locator(COLUMN).nth(0);
    const overflowing = page.locator(COLUMN).nth(1);
    await expect(
        overflowing.locator(".text"),
        "the overflowing text is marked",
    ).toHaveAttribute("data-marquee");
    await expect(
        fitting.locator(".text"),
        "the fitting text is not",
    ).not.toHaveAttribute("data-marquee");

    await page.clock.runFor((HOLD_HOME_S + 1) * 1000);

    expect(
        await overflowing.evaluate((el) => el.scrollLeft),
        "the overflowing column has moved",
    ).toBeGreaterThan(0);
    expect(
        await fitting.evaluate((el) => el.scrollLeft),
        "the fitting column has not",
    ).toBe(0);
});

test("unregisters its column on destroy, leaving no animation frame running", async ({
    page,
}) => {
    await holdHostClock(page, HOST_TIME);
    await render(page, hosting([OVERFLOWING_NAME]));
    await page.clock.runFor(MEASURE_FRAME_MS);
    await expect(
        page.locator(".text").first(),
        "the column is registered, so its loop is running",
    ).toHaveAttribute("data-marquee");

    // Counted from here, so what is measured is the frames asked for after the teardown.
    await page.evaluate(() => {
        const held = window as unknown as {
            __frames: number;
            requestAnimationFrame: typeof requestAnimationFrame;
        };
        held.__frames = 0;
        const asking = held.requestAnimationFrame.bind(window);
        held.requestAnimationFrame = (callback) => {
            held.__frames += 1;
            return asking(callback);
        };
    });

    await page.evaluate(
        "import('/src/main.ts').then((main) => main.unmount(main.default))",
    );
    await expect(page.locator(COLUMN), "the host is gone").toHaveCount(0);
    await page.clock.runFor(2000);

    expect(
        await page.evaluate(
            () => (window as unknown as { __frames: number }).__frames,
        ),
        "a destroyed column asks for no further animation frames — a loop left running asks for one per frame",
    ).toBe(0);
});

test("re-measures a column when its text changes, marking it once it overflows and unmarking it once it fits", async ({
    page,
}) => {
    await holdHostClock(page, HOST_TIME);
    await render(page, hosting([FITTING_NAME, OVERFLOWING_NAME]));
    await page.clock.runFor(MEASURE_FRAME_MS);
    const first = page.locator(COLUMN).nth(0);
    await expect(
        first.locator(".text"),
        "the first column starts out fitting",
    ).not.toHaveAttribute("data-marquee");

    await page.locator("[data-swap]").click();
    await page.clock.runFor(MEASURE_FRAME_MS);
    await expect(
        first.locator(".text"),
        "its new text overflows, so it is marked",
    ).toHaveAttribute("data-marquee");
    await page.clock.runFor((HOLD_HOME_S + 1) * 1000);
    expect(
        await first.evaluate((el) => el.scrollLeft),
        "and it scrolls",
    ).toBeGreaterThan(0);

    await page.locator("[data-swap]").click();
    await page.clock.runFor(MEASURE_FRAME_MS);
    await expect(
        first.locator(".text"),
        "its text fits again, so it is unmarked",
    ).not.toHaveAttribute("data-marquee");
    expect(
        await first.evaluate((el) => el.scrollLeft),
        "and it is back home",
    ).toBe(0);
});
