import {
  advanceHostClock,
  expect,
  holdHostClock,
  render,
  takeChurnRecord,
  test,
  unmountApp,
  type Fixture,
} from './harness';

/**
 * The element-churn check, proven in both directions: it passes an update made in place, reports one
 * made by rebuilding, and excuses a rebuild that changes state. Each stub ticks once a second on the
 * held host clock, so a case drives the same `advanceHostClock` path every consumer does.
 */

const TICK_MS = 1000;
const HOST_TIME = new Date('2026-08-30T12:00:00Z');

const placing = (module: string): Fixture => ({
  modules: [{ region: 'middle_center', module }],
});
const RELABEL = placing('churn-relabel');
const REBUILD = placing('churn-rebuild');
const REBUILD_MARKED = placing('churn-rebuild-marked');

test('passes a change made in place', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, RELABEL);
  await expect(page.locator('[data-churn-relabel]')).toHaveText('Tick 0');

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-relabel]'), 'the update happened').toHaveText('Tick 1');
  expect(await takeChurnRecord(page), 'a relabel adds and removes no element').toEqual([]);
});

test('reports a rebuild, naming the element removed and the element added', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();
  const record = await takeChurnRecord(page);
  expect([...record].sort(), JSON.stringify(record)).toEqual([
    '+aside[data-churn-after]',
    '-p[data-churn-before]',
  ]);
});

test('excuses the same rebuild once its swapped-in branch contains a state marker', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD_MARKED);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();
  expect(await takeChurnRecord(page), 'a swap that adds a state marker below its root').toEqual([]);
});

test('does not excuse an unmarked batch after an excused one', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD_MARKED);
  await advanceHostClock(page, TICK_MS);
  await expect(page.locator('[data-churn-after]')).toBeVisible();

  await page.evaluate(() => {
    const plain = document.createElement('div');
    plain.dataset.churnPlain = '';
    document.querySelector('#app')?.append(plain);
  });
  await expect(page.locator('[data-churn-plain]')).toBeAttached();

  expect(await takeChurnRecord(page), 'only the unmarked batch is reported').toEqual([
    '+div[data-churn-plain]',
  ]);
});

const PRIOR_DOCUMENT_ENDS: { name: string; end: (page: Parameters<typeof render>[0]) => Promise<void> }[] = [
  {
    name: 'a second render',
    end: async (page) => {
      await render(page, REBUILD);
      await expect(page.locator('[data-churn-before]')).toBeVisible();
    },
  },
  {
    name: 'an unmount',
    end: async (page) => {
      await unmountApp(page);
    },
  },
];

for (const row of PRIOR_DOCUMENT_ENDS) {
  test(`still reports churn from before ${row.name}`, async ({ page }) => {
    await holdHostClock(page, HOST_TIME);
    await render(page, REBUILD);
    await advanceHostClock(page, TICK_MS);
    await expect(page.locator('[data-churn-after]')).toBeVisible();

    await row.end(page);

    const record = await takeChurnRecord(page);
    expect([...record].sort(), JSON.stringify(record)).toEqual([
      '+aside[data-churn-after]',
      '-p[data-churn-before]',
    ]);
  });
}

test.fail('fails the test that drove a rebuild', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-after]')).toBeVisible();
});
