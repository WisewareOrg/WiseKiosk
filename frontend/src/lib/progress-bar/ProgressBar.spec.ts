import { advanceHostClock, expect, holdHostClock, render, takeChurnRecord, test, tokenPx, type Fixture } from '../../../tests/render/harness';

/** The segmented progress bar against itself: its fixture props, not any module's data. */

const BAR = '[data-progress]';
const SEGMENT = '[data-progress-segment]';

function barOf(count: number, current: number, extra: { capacity?: number; step?: number } = {}): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-progress-bar', options: { count, current, ...extra } }] };
}

async function filledIndexes(page: import('@playwright/test').Page): Promise<number[]> {
  return page
    .locator(BAR)
    .locator(SEGMENT)
    .evaluateAll((segments) =>
      segments.flatMap((segment, index) => (segment.classList.contains('filled') ? [index] : [])),
    );
}

for (const [count, current] of [
  [1, 0],
  [4, 2],
  [5, 4],
] as const) {
  test(`draws ${count} segment${count === 1 ? '' : 's'} with only segment ${current} filled`, async ({ page }) => {
    await render(page, barOf(count, current));

    await expect(page.locator(BAR), 'one bar').toHaveCount(1);
    await expect(page.locator(BAR).locator(SEGMENT), 'one segment per count').toHaveCount(count);
    expect(await filledIndexes(page), 'only the current segment is filled').toEqual([current]);
  });
}

/** The bar draws the larger of `capacity` and `count`, and shows the segments below `count`. */
for (const [count, capacity, drawn] of [
  [3, 6, 6],
  [6, 6, 6],
  [5, 3, 5],
] as const) {
  test(`draws ${drawn} segments and hides those at or past the count, for a count of ${count} in a capacity of ${capacity}`, async ({
    page,
  }) => {
    await render(page, barOf(count, 1, { capacity }));

    const segments = page.locator(BAR).locator(SEGMENT);
    await expect(segments, 'the larger of the capacity and the count').toHaveCount(drawn);
    const displays = await segments.evaluateAll((all) => all.map((segment) => getComputedStyle(segment).display));
    expect(
      displays.map((display) => display !== 'none'),
      'those at or past the count are not displayed',
    ).toEqual(Array.from({ length: drawn }, (_unused, index) => index < count));
    expect(await filledIndexes(page), 'the current segment is still the one filled').toEqual([1]);
  });
}

test('lets hidden segments take no width, the shown ones filling the bar as they would without capacity', async ({
  page,
}) => {
  await render(page, barOf(3, 0, { capacity: 6 }));
  await expect(page.locator(BAR).locator(SEGMENT), 'the unused segments are drawn, hidden').toHaveCount(6);
  const gap = await tokenPx(page, '--space-xs');

  const bar = await page.locator(BAR).boundingBox();
  const widths = await page
    .locator(BAR)
    .locator(SEGMENT)
    .evaluateAll((all) =>
      all.filter((segment) => getComputedStyle(segment).display !== 'none').map((s) => s.getBoundingClientRect().width),
    );
  if (bar === null) throw new Error('the bar is not laid out');
  expect(widths, 'only the counted segments are measured').toHaveLength(3);
  const expected = (bar.width - 2 * gap) / 3;
  for (const width of widths) {
    expect(width, 'each shown segment is a third of the bar less the two gaps').toBeCloseTo(expected, 0);
  }
});

for (const [name, start, step, shownAfter] of [
  ['grows', 2, 1, 4],
  ['falls, as at a day’s rollover,', 5, -1, 3],
] as const) {
  test(`adds and removes no element as the count ${name} within its capacity`, async ({ page }) => {
    await holdHostClock(page, new Date('2026-08-30T12:00:00Z'));
    await render(page, barOf(start, 0, { capacity: 6, step }));
    const segments = page.locator(BAR).locator(SEGMENT);
    await expect(segments, 'capacity segments to begin with').toHaveCount(6);

    await advanceHostClock(page, 2000);
    await expect(segments, 'still capacity segments after the count moved').toHaveCount(6);
    const shown = await segments.evaluateAll(
      (all) => all.filter((segment) => getComputedStyle(segment).display !== 'none').length,
    );
    expect(shown, 'the count moved on the display').toBe(shownAfter);
    expect(await takeChurnRecord(page), 'a count change adds and removes no element').toEqual([]);
  });
}
