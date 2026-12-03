import { expect, render, test, type Fixture } from '../../tests/render/harness';

/** The shared closed card against itself: its label and icon, and the footprint it keeps. */

const HOST_CLOSED = '[data-host-closed]';
const HOST_REFERENCE = '[data-host-reference]';
const CLOSED = '[data-closed]';
const LABEL = '[data-closed-label]';
const ICON = '[data-host-icon]';
const SKELETON_LINE = `${HOST_CLOSED} [data-host-line]`;

function closedCard(options: { icon?: boolean; override?: boolean } = {}): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-card-closed', options }] };
}

test('draws its label centred on the card, though the surroundings read left', async ({ page }) => {
  await render(page, closedCard());

  const closed = page.locator(CLOSED);
  await expect(closed).toHaveCount(1);
  await expect(closed.locator(LABEL)).toHaveText('Shut for the night');

  const offsets = await closed.evaluate((el, labelSelector) => {
    const box = el.getBoundingClientRect();
    const label = el.querySelector(labelSelector)!.getBoundingClientRect();
    return {
      x: label.left + label.width / 2 - (box.left + box.width / 2),
      y: label.top + label.height / 2 - (box.top + box.height / 2),
    };
  }, LABEL);
  expect(Math.abs(offsets.x), 'the label is on the card’s horizontal middle').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.y), 'and on its vertical middle').toBeLessThanOrEqual(1);
});

test('draws its icon and label as one group centred on the card', async ({ page }) => {
  await render(page, closedCard({ icon: true }));

  const closed = page.locator(CLOSED);
  await expect(closed.locator(ICON), 'the icon is drawn inside the closed card').toBeVisible();

  const offsets = await closed.evaluate(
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
    [LABEL, ICON],
  );
  expect(Math.abs(offsets.iconX), 'the icon is on the horizontal middle').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.labelX), 'so is the label').toBeLessThanOrEqual(1);
  expect(Math.abs(offsets.groupY), 'the two together sit on the vertical middle').toBeLessThanOrEqual(1.5);
  expect(offsets.iconAboveLabel, 'the icon sits above the label').toBe(true);
});

test('hides its skeleton while keeping the room it takes', async ({ page }) => {
  await render(page, closedCard());

  await expect(page.locator(SKELETON_LINE)).toHaveCount(3);
  const visibilities = await page.locator(SKELETON_LINE).evaluateAll((lines) =>
    lines.map((line) => getComputedStyle(line).visibility),
  );
  expect(visibilities, 'every skeleton line is hidden').toEqual(['hidden', 'hidden', 'hidden']);
  await expect(page.locator(CLOSED).locator(LABEL), 'the label is not').toBeVisible();
});

for (const [name, override] of [
  ['at the default gap', false],
  ['at a gap the consumer overrides', true],
] as const) {
  test(`stands exactly as tall as a card holding the same content live, ${name}`, async ({ page }) => {
    await render(page, closedCard({ override }));

    await expect(page.locator(`${HOST_REFERENCE} [data-card]`), 'the reference card is drawn').toHaveCount(1);
    await expect(page.locator(`${HOST_CLOSED} [data-card]`), 'the closed card is drawn').toHaveCount(1);
    const reference = await page.locator(`${HOST_REFERENCE} [data-card]`).boundingBox();
    const closed = await page.locator(`${HOST_CLOSED} [data-card]`).boundingBox();
    expect(reference).not.toBeNull();
    expect(closed).not.toBeNull();
    expect(
      Math.abs(closed!.height - reference!.height),
      'the closed card keeps the reference card’s height, the skeleton reading the card’s own gap',
    ).toBeLessThan(1);
  });
}
