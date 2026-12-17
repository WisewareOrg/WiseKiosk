import type { Page } from '@playwright/test';

import { advanceHostClock, expect, holdHostClock, render, takeChurnRecord, test } from './harness';

/** The element-churn check's self-test. The stub updates once a second on the held host clock. */

const HOST_TIME = new Date('2026-08-30T12:00:00Z');

async function renderAndTick(page: Page, update: string): Promise<void> {
  await holdHostClock(page, HOST_TIME);
  await render(page, { modules: [{ region: 'middle_center', module: 'churn', options: { update } }] });
  await advanceHostClock(page, 1000);
}

test('passes a change made in place', async ({ page }) => {
  await renderAndTick(page, 'relabel');
  await expect(page.locator('[data-churn]'), 'the update happened').toHaveText('Tick 1');

  expect(await takeChurnRecord(page), 'a relabel adds and removes no element').toEqual([]);
});

test('reports a rebuild, naming the element removed and the element added', async ({ page }) => {
  await renderAndTick(page, 'rebuild');
  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();

  expect((await takeChurnRecord(page)).sort(), 'the rebuild is recorded as one removal and one addition').toEqual([
    '+aside[data-churn-after]',
    '-p[data-churn-before]',
  ]);
});

test('excuses a rebuild whose swapped-in element contains a state marker', async ({ page }) => {
  await renderAndTick(page, 'marked');
  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();

  expect(await takeChurnRecord(page), 'a swap bringing in a state marker is excused whole').toEqual([]);
});

test('does not excuse an unmarked batch after an excused one', async ({ page }) => {
  await renderAndTick(page, 'marked-then-plain');
  await expect(page.locator('[data-churn-after]'), 'the marked swap happened').toBeVisible();
  await advanceHostClock(page, 1000);
  await expect(page.locator('[data-churn-plain]'), 'the unmarked addition happened').toBeAttached();

  expect(await takeChurnRecord(page), 'only the unmarked batch is reported').toEqual(['+div[data-churn-plain]']);
});

test.fail('fails the test that drove a rebuild', async ({ page }) => {
  await renderAndTick(page, 'rebuild');
  await expect(page.locator('[data-churn-after]')).toBeVisible();
});
