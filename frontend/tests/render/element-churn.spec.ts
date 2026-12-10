import { advanceHostClock, expect, holdHostClock, render, takeChurnRecord, test } from './harness';

/** The element-churn check's self-test. The stub updates once a second on the held host clock. */

const HOST_TIME = new Date('2026-08-30T12:00:00Z');

async function tickOnce(page: Parameters<typeof render>[0], update: string): Promise<void> {
  await holdHostClock(page, HOST_TIME);
  await render(page, { modules: [{ region: 'middle_center', module: 'churn', options: { update } }] });
  await advanceHostClock(page, 1000);
}

test('passes a change made in place', async ({ page }) => {
  await tickOnce(page, 'relabel');
  await expect(page.locator('[data-churn]'), 'the update happened').toHaveText('Tick 1');
  expect(await takeChurnRecord(page)).toEqual([]);
});

test('reports a rebuild, naming the element removed and the element added', async ({ page }) => {
  await tickOnce(page, 'rebuild');
  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();
  expect((await takeChurnRecord(page)).sort()).toEqual(['+aside[data-churn-after]', '-p[data-churn-before]']);
});

test('excuses a rebuild whose swapped-in element contains a state marker', async ({ page }) => {
  await tickOnce(page, 'marked');
  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();
  expect(await takeChurnRecord(page)).toEqual([]);
});

test.fail('fails the test that drove a rebuild', async ({ page }) => {
  await tickOnce(page, 'rebuild');
  await expect(page.locator('[data-churn-after]')).toBeVisible();
});
