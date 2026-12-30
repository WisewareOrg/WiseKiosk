import { expect, render, test, tokenPx, type Fixture } from '../../../tests/render/harness';

/** The shared card against itself: its frame, its optional header band, its status state and the
    spacing between its children, with fixture content and no module's data. */

const CARD = '[data-card]';
const HEADER = '[data-card-header]';
const LINE = '[data-host-line]';
const HOST_STATUS = '[data-host-status]';
const HOST_REFERENCE = '[data-host-reference]';
const STATUS = '[data-card-status]';
const LABEL = '[data-card-status-label]';
const ICON = '[data-host-icon]';
const BODY_LINE = `${HOST_STATUS} [data-host-line]`;

function cardWith(header: boolean): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-card', options: { header } }] };
}

function statusCard(options: { icon?: boolean; override?: boolean; footer?: boolean } = {}): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-card', options: { status: true, ...options } }] };
}

test('draws the frame and the header band at the values the shared card is ruled to have', async ({ page }) => {
  await render(page, cardWith(true));
  const [xs, sm, md, stroke] = await Promise.all([
    tokenPx(page, '--space-xs'),
    tokenPx(page, '--space-sm'),
    tokenPx(page, '--space-md'),
    tokenPx(page, '--divider-stroke-width'),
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
      borders: [style.borderTopWidth, style.borderRightWidth, style.borderBottomWidth, style.borderLeftWidth].map(
        (length) => parseFloat(length),
      ),
      radii: [
        style.borderTopLeftRadius,
        style.borderTopRightRadius,
        style.borderBottomRightRadius,
        style.borderBottomLeftRadius,
      ].map((length) => parseFloat(length)),
    };
  });

  const band = await page.locator(HEADER).evaluate((el) => {
    const style = getComputedStyle(el);
    return {
      columnGap: parseFloat(style.columnGap),
      paddingBottom: parseFloat(style.paddingBottom),
      dividerWidth: parseFloat(style.borderBottomWidth),
      dividerStyle: style.borderBottomStyle,
      margins: [style.marginTop, style.marginRight, style.marginBottom, style.marginLeft].map((length) =>
        parseFloat(length),
      ),
    };
  });

  const gaps = await card.evaluate((el) => {
    const stacked = [el.querySelector('[data-card-header]')!, ...el.querySelectorAll('.frame > .body > *')];
    const boxes = stacked.map((child) => child.getBoundingClientRect());
    return boxes.slice(1).map((box, index) => box.top - (boxes[index]?.bottom ?? Number.NaN));
  });

  expect(frame.boxSizing, 'content-box, the ruled value').toBe('content-box');
  expect([frame.paddingTop, frame.paddingBottom], 'padding above and below is sm').toEqual([
    expect.closeTo(sm, 0),
    expect.closeTo(sm, 0),
  ]);
  expect([frame.paddingLeft, frame.paddingRight], 'padding to either side is md').toEqual([
    expect.closeTo(md, 0),
    expect.closeTo(md, 0),
  ]);
  expect(frame.borders, 'the border is twice the divider stroke on every side').toEqual(
    Array(4).fill(expect.closeTo(2 * stroke, 0)),
  );
  expect(frame.radii, 'the corners are radius sm').toEqual(Array(4).fill(expect.closeTo(sm, 0)));

  expect(band.columnGap, 'the band’s items are one sm apart').toBeCloseTo(sm, 0);
  expect(band.paddingBottom, 'the band’s padding below is xs').toBeCloseTo(xs, 0);
  expect(band.dividerWidth, 'the band’s divider is one divider stroke').toBeCloseTo(stroke, 0);
  expect(band.dividerStyle, 'and it is drawn').not.toBe('none');
  expect(band.margins, 'the band has no margin').toEqual([0, 0, 0, 0]);

  expect(gaps, 'the band and the three lines are stacked, each one sm from the last').toEqual(
    Array(3).fill(expect.closeTo(sm, 0)),
  );
});

test('draws no header band without a header, the body starting at the frame inset', async ({ page }) => {
  await render(page, cardWith(false));
  const [sm, stroke] = await Promise.all([tokenPx(page, '--space-sm'), tokenPx(page, '--divider-stroke-width')]);

  await expect(page.locator(CARD)).toHaveCount(1);
  await expect(page.locator(HEADER), 'no band is drawn').toHaveCount(0);
  await expect(page.locator(LINE), 'the body is still drawn').toHaveCount(3);
  await expect(page.locator(STATUS), 'no status is visible without one').not.toBeVisible();
  await expect(page.locator(LINE).first(), 'and the lines are visible').toBeVisible();

  const inset = await page.locator(CARD).evaluate((el) => {
    const first = el.children[0];
    if (!first) throw new Error('the card has no children');
    return first.getBoundingClientRect().top - el.getBoundingClientRect().top;
  });
  expect(inset, 'the first line sits at the border and the top padding, with nothing above it').toBeCloseTo(
    2 * stroke + sm,
    0,
  );
});

test('draws its icon and status as one group centred on the card', async ({ page }) => {
  await render(page, statusCard({ icon: true }));

  const status = page.locator(`${HOST_STATUS} ${STATUS}`);
  await expect(status.locator(ICON), 'the icon is drawn inside the status').toBeVisible();
  await expect(status.locator(LABEL), 'and so is the label').toHaveText('Shut for the night');

  const offsets = await status.evaluate(
    (el, [labelSelector, iconSelector]) => {
      const box = el.getBoundingClientRect();
      const label = el.querySelector(labelSelector)!.getBoundingClientRect();
      const icon = el.querySelector(iconSelector)!.getBoundingClientRect();
      return {
        iconX: icon.left + icon.width / 2 - (box.left + box.width / 2),
        labelX: label.left + label.width / 2 - (box.left + box.width / 2),
        groupY: (icon.top + label.bottom) / 2 - (box.top + box.height / 2),
        iconAboveLabel: icon.bottom <= label.top + 1,
      };
    },
    [LABEL, ICON] as [string, string],
  );
  expect(Math.abs(offsets.iconX), 'the icon is on the horizontal middle').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.labelX), 'so is the label').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.groupY), 'the two together sit on the vertical middle').toBeLessThanOrEqual(1.5);
  expect(offsets.iconAboveLabel, 'the icon sits above the label').toBe(true);
});

test('hides its body while keeping the room it takes', async ({ page }) => {
  await render(page, statusCard());

  await expect(page.locator(BODY_LINE)).toHaveCount(3);
  const visibilities = await page
    .locator(BODY_LINE)
    .evaluateAll((lines) => lines.map((line) => getComputedStyle(line).visibility));
  expect(visibilities, 'every body line is hidden').toEqual(['hidden', 'hidden', 'hidden']);
  await expect(page.locator(`${HOST_STATUS} ${STATUS}`).locator(LABEL), 'the label is not').toBeVisible();
});

for (const [name, override] of [
  ['at the default gap', false],
  ['at a gap the consumer overrides', true],
] as const) {
  test(`stands exactly as tall as a card holding the same content live, ${name}`, async ({ page }) => {
    await render(page, statusCard({ override }));

    const reference = await page.locator(`${HOST_REFERENCE} [data-card]`).boundingBox();
    const withStatus = await page.locator(`${HOST_STATUS} [data-card]`).boundingBox();
    if (reference === null || withStatus === null) throw new Error('a card is not laid out');
    expect(
      Math.abs(withStatus.height - reference.height),
      'the status card keeps the reference card’s height, the body reading the card’s own gap',
    ).toBeLessThan(1);
  });
}

test('draws the same elements with a status as without, its footer still shown', async ({ page }) => {
  await render(page, statusCard({ footer: true }));

  const structureOf = (selector: string) =>
    page.locator(`${selector} [data-card]`).evaluate((card) => {
      const shape = (el: Element): unknown => ({
        tag: el.tagName,
        data: el.getAttributeNames().filter((name) => name.startsWith('data-')),
        children: [...el.children].map((child) => shape(child)),
      });
      return shape(card);
    });

  expect(await structureOf(HOST_STATUS), 'the status card has the reference card’s element structure').toEqual(
    await structureOf(HOST_REFERENCE),
  );
  await expect(
    page.locator(`${HOST_STATUS} [data-host-footer]`),
    'the footer is visible under the status',
  ).toBeVisible();
});
