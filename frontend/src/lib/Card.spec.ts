import {
    expect,
    render,
    test,
    tokenPx,
    type Fixture,
} from "../../tests/render/harness";

/** The shared card against itself: its frame, its optional header band and the spacing between its
    children, with fixture content and no module's data. */

const CARD = "[data-card]";
const HEADER = "[data-card-header]";
const LINE = "[data-host-line]";

function cardWith(header: boolean): Fixture {
    return {
        modules: [
            {
                region: "middle_center",
                module: "lib-card",
                options: { header },
            },
        ],
    };
}

test("draws the frame and the header band at the values the shared card is ruled to have", async ({
    page,
}) => {
    await render(page, cardWith(true));
    const [xs, sm, md, stroke] = await Promise.all([
        tokenPx(page, "--space-xs"),
        tokenPx(page, "--space-sm"),
        tokenPx(page, "--space-md"),
        tokenPx(page, "--divider-stroke-width"),
    ]);

    const card = page.locator(CARD);
    await expect(card).toHaveCount(1);
    const frame = await card.evaluate((el) => {
        const style = getComputedStyle(el);
        return {
            boxSizing: style.boxSizing,
            paddingTop: parseFloat(style.paddingTop),
            paddingBottom: parseFloat(style.paddingBottom),
            paddingLeft: parseFloat(style.paddingLeft),
            paddingRight: parseFloat(style.paddingRight),
            borders: [
                style.borderTopWidth,
                style.borderRightWidth,
                style.borderBottomWidth,
                style.borderLeftWidth,
            ].map(parseFloat),
            radii: [
                style.borderTopLeftRadius,
                style.borderTopRightRadius,
                style.borderBottomRightRadius,
                style.borderBottomLeftRadius,
            ].map(parseFloat),
        };
    });

    const band = await page.locator(HEADER).evaluate((el) => {
        const style = getComputedStyle(el);
        return {
            columnGap: parseFloat(style.columnGap),
            paddingBottom: parseFloat(style.paddingBottom),
            dividerWidth: parseFloat(style.borderBottomWidth),
            dividerStyle: style.borderBottomStyle,
            margins: [
                style.marginTop,
                style.marginRight,
                style.marginBottom,
                style.marginLeft,
            ].map(parseFloat),
        };
    });

    const gaps = await card.evaluate((el) => {
        const boxes = [...el.children].map((child) =>
            child.getBoundingClientRect(),
        );
        return boxes
            .slice(1)
            .map((box, index) => box.top - boxes[index].bottom);
    });

    expect(frame.boxSizing, "content-box, the ruled value").toBe("content-box");
    expect(
        [frame.paddingTop, frame.paddingBottom],
        "padding above and below is sm",
    ).toEqual([expect.closeTo(sm, 0), expect.closeTo(sm, 0)]);
    expect(
        [frame.paddingLeft, frame.paddingRight],
        "padding to either side is md",
    ).toEqual([expect.closeTo(md, 0), expect.closeTo(md, 0)]);
    expect(
        frame.borders,
        "the border is twice the divider stroke on every side",
    ).toEqual(Array(4).fill(expect.closeTo(2 * stroke, 0)));
    expect(frame.radii, "the corners are radius sm").toEqual(
        Array(4).fill(expect.closeTo(sm, 0)),
    );

    expect(band.columnGap, "the band’s items are one sm apart").toBeCloseTo(
        sm,
        0,
    );
    expect(band.paddingBottom, "the band’s padding below is xs").toBeCloseTo(
        xs,
        0,
    );
    expect(
        band.dividerWidth,
        "the band’s divider is one divider stroke",
    ).toBeCloseTo(stroke, 0);
    expect(band.dividerStyle, "and it is drawn").not.toBe("none");
    expect(band.margins, "the band has no margin").toEqual([0, 0, 0, 0]);

    expect(
        gaps,
        "the band and the three lines are stacked, each one sm from the last",
    ).toEqual(Array(3).fill(expect.closeTo(sm, 0)));
});

test("draws no header band without a header, the body starting at the frame inset", async ({
    page,
}) => {
    await render(page, cardWith(false));
    const [sm, stroke] = await Promise.all([
        tokenPx(page, "--space-sm"),
        tokenPx(page, "--divider-stroke-width"),
    ]);

    await expect(page.locator(CARD)).toHaveCount(1);
    await expect(page.locator(HEADER), "no band is drawn").toHaveCount(0);
    await expect(page.locator(LINE), "the body is still drawn").toHaveCount(3);

    const inset = await page.locator(CARD).evaluate((el) => {
        const first = el.children[0].getBoundingClientRect();
        return first.top - el.getBoundingClientRect().top;
    });
    expect(
        inset,
        "the first line sits at the border and the top padding, with nothing above it",
    ).toBeCloseTo(2 * stroke + sm, 0);
});
