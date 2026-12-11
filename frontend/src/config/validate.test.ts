import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

import { validateConfiguration } from "./validate";

describe("the configuration validator", () => {
    it("accepts a configuration that names modules and a band depth", () => {
        const result = validateConfiguration({
            modules: [
                { region: "top_bar", module: "clock" },
                {
                    region: "middle_center",
                    module: "weather",
                    options: { location: { lat: 42.36, lon: -71.06 } },
                },
            ],
            edge_band: 3,
        });

        expect(result.valid).toBe(true);
    });

    it("accepts a configuration declaring no band depth", () => {
        expect(validateConfiguration({ modules: [] }).valid).toBe(true);
    });

    it("reports every fault in one pass rather than stopping at the first", () => {
        const result = validateConfiguration({
            colour: "red",
            modules: [{ region: "middle", spin: true }],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).toHaveLength(4);
        expect(result.faults.map((fault) => fault.where)).toEqual([
            "",
            "/modules/0",
            "/modules/0",
            "/modules/0/region",
        ]);
    });

    it("names the unknown key an operator has to find", () => {
        const result = validateConfiguration({ modules: [], nonsense: 1 });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults[0].what).toContain("nonsense");
    });

    it("lists the regions on offer when one is not in the roster", () => {
        const result = validateConfiguration({
            modules: [{ region: "centre", module: "clock" }],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults[0].what).toContain("top_bar");
        expect(result.faults[0].what).toContain("bottom_bar");
    });

    // The clock's section is a per-module one: its keys are asked only of a placement that names the
    // clock. Both directions are driven below: a section nothing narrows would admit a typo
    // on a clock placement, and a section applied to every placement would reject the keys of a module
    // it was never written for.
    it("accepts the keys the clock offers, at values that are not their defaults", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "top_bar",
                    module: "clock",
                    options: {
                        twenty_four_hour: false,
                        show_seconds: false,
                        show_date: false,
                    },
                },
            ],
        });

        expect(result.valid).toBe(true);
    });

    it("names the key an operator misspelled in a clock placement", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "top_bar",
                    module: "clock",
                    options: { twelve_hour: true },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults.map((fault) => fault.what).join(" ")).toContain(
            "twelve_hour",
        );
    });

    it("rejects a clock option carrying the wrong kind of value", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "top_bar",
                    module: "clock",
                    options: { show_date: "yes" },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        // The fault is read rather than the verdict: a schema that rejected every configuration would
        // satisfy the verdict alone, and would not name the key or say what was wrong with it.
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/show_date",
            what: "must be boolean",
        });
    });

    // The discriminating case for the scoping, and the one that says which direction it runs in: the
    // same key set that is a typo on a clock placement is not a typo on a module the schema declares
    // no section for, so it is admitted there. A schema applying the clock's section to every
    // placement rejects this, which is what makes the case worth driving.
    //
    // The module named has to be one the schema declares nothing about, so it moves as sections are
    // added.
    it("does not judge a module with no section of its own by the clock’s keys", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "top_bar",
                    module: "compliments",
                    options: { greeting: "hello" },
                },
            ],
        });

        expect(result.valid).toBe(true);
    });

    // The weather module's section, driven the same four ways the clock's is, plus the one thing that
    // tells the two sections apart: the clock's keys are all omissible and weather's location is not,
    // there being no point on the earth's surface that would do in the absence of a named one.
    it("accepts the keys the weather module offers", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "weather",
                    options: { location: { lat: 42.36, lon: -71.06 } },
                },
            ],
        });

        expect(result.valid).toBe(true);
    });

    it("names the key an operator misspelled in a weather placement", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "weather",
                    options: { location: { lat: 42.36, long: -71.06 } },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults.map((fault) => fault.what).join(" ")).toContain(
            "long",
        );
    });

    it("rejects a weather location carrying the wrong kind of value", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "weather",
                    options: { location: { lat: "north", lon: -71.06 } },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        // The fault rather than the verdict, for the reason the clock's own wrong-type case gives: a
        // schema rejecting every configuration satisfies the verdict and names nothing.
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/location/lat",
            what: "must be number",
        });
    });

    // Both spellings of leaving it out, because the two are caught by different halves of the schema
    // and each half passes the other's case. A placement carrying an empty options object is refused
    // by the section's own `required`; a placement carrying no options key at all never reaches the
    // section, so it is refused by the `then` branch instead. Written with only one of the two, a
    // weather placement missing its location validates clean and the component reads `lat` off
    // nothing.
    it("names what a weather placement left out rather than admitting it", () => {
        const withEmptyOptions = validateConfiguration({
            modules: [
                { region: "middle_center", module: "weather", options: {} },
            ],
        });

        expect(withEmptyOptions.valid).toBe(false);
        if (withEmptyOptions.valid) {
            return;
        }
        expect(
            withEmptyOptions.faults.map((fault) => fault.what).join(" "),
        ).toContain("location");

        const withNoOptions = validateConfiguration({
            modules: [{ region: "middle_center", module: "weather" }],
        });

        expect(withNoOptions.valid).toBe(false);
        if (withNoOptions.valid) {
            return;
        }
        expect(
            withNoOptions.faults.map((fault) => fault.what).join(" "),
        ).toContain("options");
    });

    it("does not judge a clock placement by the weather module’s keys", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "top_bar",
                    module: "clock",
                    options: { show_date: true },
                },
            ],
        });

        // The scoping's other direction, and the one the second section made assertable: weather's
        // location is required, so a schema asking every placement for it rejects this clock.
        expect(result.valid).toBe(true);
    });

    // The park-wait-times module's blacklist keys (#309): the toggle for its own prebuilt
    // exclusion list and the operator's own list of ride names to exclude besides it, each omissible
    // and each taking a default the schema states rather than the placement — driven the same four
    // ways the clock's and weather's own keys are above.
    it("accepts the blacklist keys the park-wait-times module offers, at values that are not their defaults", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: {
                        parks: ["Magic Kingdom"],
                        columns: 1,
                        rows: 1,
                        use_default_blacklist: false,
                        blacklist: ["Cinderella Castle"],
                    },
                },
            ],
        });

        expect(result.valid).toBe(true);
    });

    it("rejects a park-wait-times blacklist toggle carrying the wrong kind of value", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: {
                        parks: ["Magic Kingdom"],
                        columns: 1,
                        rows: 1,
                        use_default_blacklist: "yes",
                    },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        // The fault is read rather than the verdict, for the reason the clock's and weather's own
        // wrong-type cases give above: a schema that rejected every configuration would satisfy the
        // verdict alone, and would not name the key or say what was wrong with it.
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/use_default_blacklist",
            what: "must be boolean",
        });
    });

    it("rejects a park-wait-times blacklist carrying the wrong kind of value", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: {
                        parks: ["Magic Kingdom"],
                        columns: 1,
                        rows: 1,
                        blacklist: "Cinderella Castle",
                    },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/blacklist",
            what: "must be array",
        });
    });

    // The park-wait-times module's own required keys: which parks are shown
    // and how the grid is shaped carry no default, the same way weather's location does not above.
    it("names the missing key when a park-wait-times placement omits its own parks list", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: { columns: 1, rows: 1 },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).toContainEqual({
            where: "/modules/0/options",
            what: "must have required property 'parks': parks",
        });
    });

    it("rejects a park-wait-times parks list left empty", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: { parks: [], columns: 1, rows: 1 },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/parks",
            what: "must NOT have fewer than 1 items",
        });
    });

    it("rejects a park-wait-times grid shaped with fewer than one column or row", () => {
        const zeroColumns = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: { parks: ["Epcot"], columns: 0, rows: 1 },
                },
            ],
        });
        expect(zeroColumns.valid).toBe(false);
        if (zeroColumns.valid) {
            return;
        }
        expect(zeroColumns.faults).toContainEqual({
            where: "/modules/0/options/columns",
            what: "must be >= 1",
        });

        const zeroRows = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: { parks: ["Epcot"], columns: 1, rows: 0 },
                },
            ],
        });
        expect(zeroRows.valid).toBe(false);
        if (zeroRows.valid) {
            return;
        }
        expect(zeroRows.faults).toContainEqual({
            where: "/modules/0/options/rows",
            what: "must be >= 1",
        });
    });

    it("rejects a park-wait-times rotation interval below the eight-second floor", () => {
        const result = validateConfiguration({
            modules: [
                {
                    region: "middle_center",
                    module: "park_wait_times",
                    options: {
                        parks: ["Epcot"],
                        columns: 1,
                        rows: 1,
                        rotation_interval_seconds: 1,
                    },
                },
            ],
        });

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/rotation_interval_seconds",
            what: "must be >= 8",
        });
    });

    it("rejects a document that is not an object at all", () => {
        const result = validateConfiguration([]);

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).not.toHaveLength(0);
    });
});

/** The crafting module's three feeds, each configured apart under its own key. */
const CRAFTS = ["knitting", "sewing", "quilting"] as const;
type Craft = (typeof CRAFTS)[number];

interface FeedOptions {
    per_day?: number;
    from_newest?: number;
}

/** A crafting placement asking `craft` for `feed` and every other craft for an admitted count and window. */
function craftingPlacement(
    craft: Craft,
    feed: FeedOptions,
    options: Record<string, unknown> = {},
) {
    const admitted: FeedOptions = { per_day: 4, from_newest: 30 };
    return {
        modules: [
            {
                region: "middle_center",
                module: "crafting",
                options: {
                    knitting: admitted,
                    sewing: admitted,
                    quilting: admitted,
                    [craft]: feed,
                    ...options,
                },
            },
        ],
    };
}

/** The faults whose location is inside `craft`'s own options. */
function faultsAt(
    result: ReturnType<typeof validateConfiguration>,
    craft: Craft,
) {
    if (result.valid) {
        return [];
    }
    return result.faults.filter((fault) =>
        fault.where.startsWith(`/modules/0/options/${craft}`),
    );
}

describe("the crafting module’s configuration", () => {
    describe.each(CRAFTS)("for %s", (craft) => {
        it.each([
            ["a count of 1", { per_day: 1, from_newest: 1 }],
            ["a count of 16", { per_day: 16, from_newest: 16 }],
            ["a window of 1", { per_day: 1, from_newest: 1 }],
            ["a window of 50", { per_day: 4, from_newest: 50 }],
            ["a window equal to the count", { per_day: 7, from_newest: 7 }],
        ])("admits %s", (_name, feed) => {
            const result = validateConfiguration(
                craftingPlacement(craft, feed),
            );

            expect(result.valid).toBe(true);
        });

        it.each([
            ["a count of 17", { per_day: 17, from_newest: 50 }],
            ["a window of 51", { per_day: 4, from_newest: 51 }],
            ["a window below the count", { per_day: 5, from_newest: 4 }],
        ])("refuses %s, at that craft", (_name, feed) => {
            const result = validateConfiguration(
                craftingPlacement(craft, feed),
            );

            expect(result.valid).toBe(false);
            expect(faultsAt(result, craft)).not.toHaveLength(0);
        });
    });

    // The count's maximum is read from the schema, so a raised maximum without the window clause that
    // goes with it fails here rather than admitting a window below the count.
    it("refuses a window one below the count at every count the schema admits", () => {
        const schema = JSON.parse(
            readFileSync(new URL("./schema.json", import.meta.url), "utf8"),
        ) as {
            $defs?: Record<
                string,
                { properties?: Record<string, { maximum?: number }> }
            >;
        };
        const maximum =
            schema.$defs?.craftingFeedOptions?.properties?.per_day?.maximum;
        expect(
            maximum,
            "the schema states /$defs/craftingFeedOptions/properties/per_day/maximum",
        ).toBeTypeOf("number");

        const wrong: string[] = [];
        for (let count = 1; count <= (maximum ?? 0); count++) {
            if (
                !validateConfiguration(
                    craftingPlacement("knitting", {
                        per_day: count,
                        from_newest: count,
                    }),
                ).valid
            ) {
                wrong.push(`a window equal to the count ${count} was refused`);
            }
            if (
                validateConfiguration(
                    craftingPlacement("knitting", {
                        per_day: count,
                        from_newest: count - 1,
                    }),
                ).valid
            ) {
                wrong.push(
                    `a window of ${count - 1} was admitted for a count of ${count}`,
                );
            }
        }

        expect(wrong).toEqual([]);
    });

    it("fills a craft left unconfigured with a count of 4 from the newest 30", () => {
        const configuration = {
            modules: [
                {
                    region: "middle_center",
                    module: "crafting",
                    options: { sewing: { per_day: 2 } },
                },
            ],
        };

        const result = validateConfiguration(configuration);

        expect(result.valid).toBe(true);
        expect(configuration.modules[0].options).toMatchObject({
            knitting: { per_day: 4, from_newest: 30 },
            sewing: { per_day: 2, from_newest: 30 },
            quilting: { per_day: 4, from_newest: 30 },
        });
    });

    it("names the key an operator misspelled in a crafting feed", () => {
        const result = validateConfiguration(
            craftingPlacement("sewing", {
                per_day: 4,
                from_newset: 30,
            } as FeedOptions),
        );

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(
            faultsAt(result, "sewing")
                .map((fault) => fault.what)
                .join(" "),
        ).toContain("from_newset");
    });

    it("rejects a crafting rotation interval below the eleven-second floor", () => {
        const result = validateConfiguration(
            craftingPlacement(
                "knitting",
                {},
                { rotation_interval_seconds: 10 },
            ),
        );

        expect(result.valid).toBe(false);
        if (result.valid) {
            return;
        }
        expect(result.faults).toContainEqual({
            where: "/modules/0/options/rotation_interval_seconds",
            what: "must be >= 11",
        });
    });

    it("fills an unset crafting rotation interval with the eleven-second floor", () => {
        const configuration = craftingPlacement("knitting", {});

        const result = validateConfiguration(configuration);

        expect(result.valid).toBe(true);
        expect(configuration.modules[0].options).toMatchObject({
            rotation_interval_seconds: 11,
        });
    });
});
