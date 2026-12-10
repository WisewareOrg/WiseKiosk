import {
  advanceHostClock,
  expect,
  holdHostClock,
  render,
  takeChurnRecord,
  test,
  type Fixture,
} from './harness';

/**
 * The element-churn check, proven in both directions: it passes an update made in place, reports one
 * made by rebuilding, excuses a rebuild that changes state, and refuses to answer where it cannot
 * watch. Each stub ticks once a second on the held host clock, so a case drives the same
 * `advanceHostClock` path every consumer does.
 */

const TICK_MS = 1000;
const HOST_TIME = new Date('2026-08-30T12:00:00Z');

const placing = (module: string): Fixture => ({
  modules: [{ region: 'middle_center', module }],
});
const RELABEL = placing('churn-relabel');
const REBUILD = placing('churn-rebuild');
const REBUILD_MARKED = placing('churn-rebuild-marked');

/** The element a rebuild stub swaps out, and the one it swaps in, as a record names them. */
const REMOVED = /^-p.*data-churn-before/;
const ADDED = /^\+aside.*data-churn-after/;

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
  expect(record, JSON.stringify(record)).toHaveLength(2);
  expect(
    record.filter((entry) => REMOVED.test(entry)),
    JSON.stringify(record),
  ).toHaveLength(1);
  expect(
    record.filter((entry) => ADDED.test(entry)),
    JSON.stringify(record),
  ).toHaveLength(1);
});

test('excuses the same rebuild once its swapped-in branch contains a state marker', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD_MARKED);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-after]'), 'the update happened').toBeVisible();
  expect(await takeChurnRecord(page), 'a swap that adds a state marker below its root').toEqual([]);
});

test('rejects when the watched root is lost', async ({ page }) => {
  await render(page, RELABEL);
  await expect(page.locator('[data-churn-relabel]')).toBeVisible();
  expect(await takeChurnRecord(page), 'a watch over a live root answers').toEqual([]);

  await page.evaluate(() => document.querySelector('#app')?.remove());

  const rejection = await takeChurnRecord(page).then(
    () => undefined,
    (error: unknown) => error,
  );
  expect(rejection, 'the read answered where it could not').toBeInstanceOf(Error);
  expect(
    (rejection as Error).message,
    'a lost root is not a page loaded or replaced outside render()',
  ).not.toMatch(/outside render\(\)/);
});

test('still reports churn from before a second render', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD);
  await advanceHostClock(page, TICK_MS);
  await expect(page.locator('[data-churn-after]')).toBeVisible();

  await render(page, REBUILD);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  const record = await takeChurnRecord(page);
  expect(record, JSON.stringify(record)).toHaveLength(2);
  expect(
    record.filter((entry) => REMOVED.test(entry)),
    JSON.stringify(record),
  ).toHaveLength(1);
  expect(
    record.filter((entry) => ADDED.test(entry)),
    JSON.stringify(record),
  ).toHaveLength(1);
});

/** One row each: a page the check was never armed over, and a document it was armed over, replaced. */
const REFUSALS: {
  name: string;
  load: (page: Parameters<typeof render>[0]) => Promise<void>;
  refusal: RegExp;
}[] = [
  {
    name: 'a page loaded without render()',
    load: async (page) => {
      await page.goto('/');
    },
    refusal: /loaded outside render\(\)/,
  },
  {
    name: 'a document replaced after render()',
    load: async (page) => {
      await render(page, RELABEL);
      await page.reload();
    },
    refusal: /replaced outside render\(\)/,
  },
];

for (const row of REFUSALS) {
  test(`rejects ${row.name}`, async ({ page }) => {
    await row.load(page);

    await expect(takeChurnRecord(page)).rejects.toThrow(row.refusal);
  });
}

test.fail('fails the test that drove a rebuild', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-after]')).toBeVisible();
});

const unattached = test.extend({
  churn: [
    // eslint-disable-next-line no-empty-pattern -- Playwright requires the destructuring form even when a fixture depends on none of the others
    async ({}, use) => {
      await use();
    },
    { auto: true },
  ],
});

unattached(
  'refuses to load a page under a test whose churn fixture was overridden away',
  async ({ page }) => {
    await expect(render(page, RELABEL)).rejects.toThrow(/not attached/);
  },
);
