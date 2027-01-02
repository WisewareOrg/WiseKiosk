import type { Page, Route } from '@playwright/test';

import { LIVENESS_INTERVAL_MS, REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';
import { advanceHostClock, expect, holdHostClock, render, serveLiveness, test, type Fixture } from './harness';

/**
 * A module that stops drawing says so in its own place, and the display comes back on its own when
 * the backend does, read against `mocks/Throws.svelte`; and a module whose read brought back nothing it can use
 * says so in its own place. Locale and zone pinned for the reason ../../src/modules/clock/clock.spec.ts
 * states.
 */
test.use({ locale: 'en-US', timezoneId: 'UTC' });

const HOST_TIME = new Date('2026-08-30T15:04:05Z');
/** Once the outage is detected, two liveness intervals in. */
const AT_OUTAGE = /03:04\D*15/;
/** A minute on: a reading a stopped page cannot produce. */
const PAST_THE_MINUTE = /03:05\D*20/;
/** Two liveness intervals after the backend answers again. */
const AT_RECOVERY = /03:05\D*30/;

const FAULTING_REGION = 'top_left';
const SURVIVING_REGION = 'middle_center';

/** A sibling sharing the faulting region, and a clock elsewhere whose reading moves on its own. */
const FIXTURE: Fixture = {
  modules: [
    { region: FAULTING_REGION, module: 'throws' },
    { region: FAULTING_REGION, module: 'fits' },
    { region: SURVIVING_REGION, module: 'clock', options: {} },
  ],
};

/** The framework's marker (ModuleHost.svelte), not a module's own `[data-module-unavailable]`. */
const FAULTED = '[data-module-faulted]';

const THROWS = '[data-mock="throws"]';
const SIBLING = '[data-mock="fits"]';
const CLOCK = '[data-clock]';

const OUTAGE = '[data-backend-unreachable]';

/** A live page first: the throw comes from the outage's teardown, which a page loaded unreachable
    never does. */
async function raiseTheFault(page: Page): Promise<void> {
  await holdHostClock(page, HOST_TIME);
  await render(page, FIXTURE);

  await expect(page.locator(THROWS)).toBeVisible();
  await expect(page.locator(SIBLING)).toBeVisible();
  await expect(page.locator(CLOCK)).toBeVisible();
  await expect(page.locator(FAULTED)).toHaveCount(0);
  await expect(page.locator(OUTAGE)).toHaveCount(0);

  await serveLiveness(page, 'abort');
  await advanceHostClock(page, 2 * LIVENESS_INTERVAL_MS);
}

test('says so where a module that threw stood, and nowhere else', async ({ page }) => {
  const escaped: string[] = [];
  page.on('pageerror', (error) => escaped.push(String(error)));

  await raiseTheFault(page);

  // The whole-page count catches a marker drawn over every placement.
  await expect(page.locator(`[data-region="${FAULTING_REGION}"] ${FAULTED}`)).toBeVisible();
  await expect(page.locator(FAULTED)).toHaveCount(1);

  expect((await page.locator(FAULTED).innerText()).trim()).not.toBe('');

  await expect(page.locator(THROWS)).toHaveCount(0);

  // Read after the marker: a mock that never threw also raises nothing.
  expect(escaped, 'the fault was contained rather than raised at the page').toEqual([]);
});

test('leaves every other module rendering, including one sharing the faulting region', async ({ page }) => {
  await raiseTheFault(page);

  await expect(page.locator(`[data-region="${FAULTING_REGION}"] ${SIBLING}`)).toBeVisible();

  const clock = page.locator(`[data-region="${SURVIVING_REGION}"] ${CLOCK}`);
  await expect(clock).toContainText(AT_OUTAGE);
  await advanceHostClock(page, 65_000);

  await expect(clock).toContainText(PAST_THE_MINUTE);

  await expect(page.locator(`[data-region="${SURVIVING_REGION}"] ${FAULTED}`)).toHaveCount(0);
});

test('goes on reporting the outage it is in, and stops reporting it on recovery', async ({ page }) => {
  await raiseTheFault(page);

  await expect(page.locator(OUTAGE)).toBeVisible();

  await serveLiveness(page, 'ok');
  await advanceHostClock(page, 2 * LIVENESS_INTERVAL_MS);

  await expect(page.locator(OUTAGE)).toHaveCount(0);
});

test('draws the module again once the fault clears, and takes the marker away with it', async ({ page }) => {
  await raiseTheFault(page);

  await expect(page.locator(FAULTED)).toHaveCount(1);
  await expect(page.locator(THROWS)).toHaveCount(0);

  await advanceHostClock(page, 65_000);

  await serveLiveness(page, 'ok');
  await advanceHostClock(page, 2 * LIVENESS_INTERVAL_MS);

  await expect(page.locator(THROWS)).toBeVisible();
  await expect(page.locator(FAULTED)).toHaveCount(0);

  await expect(page.locator(`[data-region="${SURVIVING_REGION}"] ${CLOCK}`)).toContainText(AT_RECOVERY);
});

/** A module the backend feeds, read through the generated client, beside a sibling in its region. */
const FED: Fixture = {
  modules: [
    { region: FAULTING_REGION, module: 'weather', options: { location: { lat: 42.36, lon: -71.06 } } },
    { region: FAULTING_REGION, module: 'fits' },
  ],
};

/** The two ways a read ends with nothing the module can take a reading or a reason from, and the sentence each is reported in. */
const UNREADABLE: Array<{
  name: string;
  answer: (route: Route) => Promise<void> | undefined;
  waitMs: number;
  sentence: string;
}> = [
  {
    name: 'a body that is not JSON',
    answer: (route) => route.fulfill({ status: 200, contentType: 'text/html', body: '<title>Sign in</title>' }),
    waitMs: 0,
    sentence: 'The reading came back but could not be read.',
  },
  {
    name: 'nothing within the read’s deadline',
    answer: () => undefined,
    waitMs: REQUEST_TIMEOUT_MS,
    sentence: 'The reading did not come back in time.',
  },
];

for (const { name, answer, waitMs, sentence } of UNREADABLE) {
  test(`says so in the module’s own place when its read is answered with ${name}`, async ({ page }) => {
    await holdHostClock(page, HOST_TIME);
    await page.route('**/api/*', answer);
    await render(page, FED);

    await advanceHostClock(page, waitMs);

    const report = page.locator(`[data-region="${FAULTING_REGION}"] [data-module-unavailable]`);
    await expect(report, 'the module reports that it has no reading').toBeVisible();
    await expect(report, 'in the sentence for that cause').toHaveText(sentence);
    await expect(page.locator(SIBLING), 'the module sharing its region is still drawn').toBeVisible();
    await expect(page.locator(OUTAGE), 'the backend is not reported as gone').toHaveCount(0);
  });
}
