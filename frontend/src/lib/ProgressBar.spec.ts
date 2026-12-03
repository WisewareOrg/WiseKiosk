import { expect, render, test, type Fixture } from '../../tests/render/harness';

/** The segmented progress bar against itself: its fixture props, not any module's data. */

const BAR = '[data-progress]';
const SEGMENT = '[data-progress-segment]';

function barOf(count: number, current: number): Fixture {
  return { modules: [{ region: 'middle_center', module: 'lib-progress-bar', options: { count, current } }] };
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
  [4, 0],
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
