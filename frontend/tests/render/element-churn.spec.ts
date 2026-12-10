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
 * made by rebuilding, excuses a rebuild that changes state, and refuses to answer where it cannot
 * watch. Each stub ticks once a second on the held host clock, so a case drives the same
 * `advanceHostClock` path every consumer does.
 */

const TICK_MS = 1000;
const HOST_TIME = new Date('2026-08-30T12:00:00Z');

const placing = (module: string): Fixture => ({
  modules: [{ region: 'middle_center', module }],
});
const LOST_ROOT =
  'the churn watch lost its root: #app is no longer in the document, so the check cannot answer';
const NOT_ATTACHED =
  "render() will not load a page the element-churn check is not attached to: the harness's churn fixture did not set up for this test (overridden or bypassed)";
const LOADED_OUTSIDE_RENDER = 'a page was loaded outside render(); the churn check could not watch it';
const REPLACED_OUTSIDE_RENDER =
  'the watched document was replaced outside render(); the churn check cannot answer for it';
const RENDER_FAILED_BEFORE_ARMING =
  'render() failed before arming the churn watch; the first error reported is the cause';
const PAGE_CLOSED =
  'the page was closed before the churn check read it; the churn check cannot answer for it';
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

test('rejects when the watched root is lost', async ({ page }) => {
  await render(page, RELABEL);
  await expect(page.locator('[data-churn-relabel]')).toBeVisible();
  expect(await takeChurnRecord(page), 'a watch over a live root answers').toEqual([]);

  await page.evaluate(() => document.querySelector('#app')?.remove());

  await expect(takeChurnRecord(page)).rejects.toThrow(LOST_ROOT);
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

type Loader = (page: Parameters<typeof render>[0]) => Promise<void>;

/** One row each: a page the check was never armed over, and a document it was armed over, replaced. */
const LOADS_OUTSIDE_RENDER: { name: string; load: Loader; refusal: string }[] = [
  {
    name: 'a page loaded without render()',
    load: async (page) => {
      await page.goto('/');
    },
    refusal: LOADED_OUTSIDE_RENDER,
  },
  {
    name: 'a document replaced after render()',
    load: async (page) => {
      await render(page, RELABEL);
      await page.reload();
    },
    refusal: REPLACED_OUTSIDE_RENDER,
  },
];

const REFUSALS: { name: string; load: Loader; refusal: string }[] = [
  ...LOADS_OUTSIDE_RENDER,
  {
    name: 'a render() that failed before arming',
    load: async (page) => {
      await expect(
        render(page, RELABEL, 'frame', { configResponse: { status: 500, body: '' } }),
      ).rejects.toThrow();
    },
    refusal: RENDER_FAILED_BEFORE_ARMING,
  },
];

for (const row of REFUSALS) {
  test(`rejects ${row.name}`, async ({ page }) => {
    await row.load(page);

    await expect(takeChurnRecord(page)).rejects.toThrow(row.refusal);
  });
}

test('does not hide an earlier document’s churn behind a refusal', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD);
  await expect(page.locator('[data-churn-before]')).toBeVisible();
  await advanceHostClock(page, TICK_MS);
  await expect(page.locator('[data-churn-after]')).toBeVisible();
  await render(page, RELABEL);
  await page.reload();

  await expect(takeChurnRecord(page)).rejects.toThrow(REPLACED_OUTSIDE_RENDER);

  const record = await takeChurnRecord(page);
  expect([...record].sort(), JSON.stringify(record)).toEqual([
    '+aside[data-churn-after]',
    '-p[data-churn-before]',
  ]);
});

for (const row of LOADS_OUTSIDE_RENDER) {
  test(`render() refuses to load over ${row.name}`, async ({ page }) => {
    await row.load(page);

    await expect(render(page, RELABEL)).rejects.toThrow(row.refusal);
  });
}

test('rejects a page closed before it was read', async ({ page }) => {
  await render(page, RELABEL);

  await page.close();

  await expect(takeChurnRecord(page)).rejects.toThrow(PAGE_CLOSED);
});

test.fail('fails the test that drove a rebuild', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await render(page, REBUILD);
  await expect(page.locator('[data-churn-before]')).toBeVisible();

  await advanceHostClock(page, TICK_MS);

  await expect(page.locator('[data-churn-after]')).toBeVisible();
});

const unattached = test.extend({
  // eslint-disable-next-line no-empty-pattern -- Playwright requires the destructuring form even when a fixture depends on none of the others
  churn: async ({}, use) => {
    await use();
  },
});

unattached(
  'refuses to load a page under a test whose churn fixture was overridden away',
  async ({ page }) => {
    await expect(render(page, RELABEL)).rejects.toThrow(NOT_ATTACHED);
  },
);
