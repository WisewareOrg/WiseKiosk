import { expect, render, test, type Fixture } from '../../../tests/render/harness';

/** The segmented progress bar against itself: its fixture props, not any module's data. */

const BAR = '[data-progress]';
const SEGMENT = '[data-progress-segment]';

function barOf(count: number, current: number, capacity?: number): Fixture {
  return {
    modules: [{ region: 'middle_center', module: 'lib-progress-bar', options: { count, current, capacity } }],
  };
}

async function filledIndexes(page: import('@playwright/test').Page): Promise<number[]> {
  return page
    .locator(BAR)
    .locator(SEGMENT)
    .evaluateAll((segments) =>
      segments.flatMap((segment, index) => (segment.classList.contains('filled') ? [index] : [])),
    );
}

async function visibleSegments(page: import('@playwright/test').Page): Promise<number> {
  return page
    .locator(BAR)
    .locator(SEGMENT)
    .evaluateAll((segments) => segments.filter((segment) => getComputedStyle(segment).display !== 'none').length);
}

// [count, current, capacity, segments in the element tree]: a capacity above the count reserves
// the segments the count leaves unused, drawn nowhere; a count above the capacity draws the count.
for (const [count, current, capacity, drawn] of [
  [1, 0, undefined, 1],
  [4, 2, undefined, 4],
  [5, 4, undefined, 5],
  [3, 1, 8, 8],
  [6, 5, 4, 6],
] as const) {
  test(
    `draws ${String(count)} segment${count === 1 ? '' : 's'} with only segment ${String(current)} filled, ` +
      `under a capacity of ${String(capacity ?? 'none')}`,
    async ({ page }) => {
      await render(page, barOf(count, current, capacity));

      await expect(page.locator(BAR), 'one bar').toHaveCount(1);
      await expect(page.locator(BAR).locator(SEGMENT), 'the segments the bar reserves').toHaveCount(drawn);
      expect(await visibleSegments(page), 'one visible segment per count').toBe(count);
      expect(await filledIndexes(page), 'only the current segment is filled').toEqual([current]);
    },
  );
}
