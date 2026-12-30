import { createServer, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

import type { Request } from '@playwright/test';

import { LIVENESS_INTERVAL_MS, LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';
import { advanceHostClock, expect, holdHostClock, render, serveModuleData, test } from './harness';

/**
 * The host's read loop, read against `mocks/Read.svelte`: what a module is handed, and what the page
 * does, across its reads.
 */
const READ = '[data-mock="read"]';
/**
 * The mock's read interval in the registry; a drift leaves the next read unasked, which each case's
 * first assert reports.
 */
const READ_INTERVAL_MS = 60_000;

test('keeps handing a module its last reading while its next read is outstanding', async ({ page }) => {
  await serveModuleData(page, () => ({ status: 200, data: { shown: 'first' } }));
  await holdHostClock(page, new Date('2026-08-31T14:00:00Z'));
  await render(page, { modules: [{ region: 'middle_center', module: 'read' }] });
  await expect(page.locator(READ), 'the first reading is handed on').toHaveText('first');
  const next = await serveModuleData(
    page,
    () =>
      new Promise(() => {
        // Never settles: the read stays in flight.
      }),
  );

  await advanceHostClock(page, READ_INTERVAL_MS + REQUEST_TIMEOUT_MS / 2);

  await expect.poll(() => next.urls.length, { message: 'the next read was asked and is still outstanding' }).toBe(1);
  await expect(page.locator(READ), 'the module is still handed the first reading').toHaveText('first');
});

test('hands a module its next reading on its interval without reloading the page', async ({ page }) => {
  await serveModuleData(page, () => ({ status: 200, data: { shown: 'first' } }));
  await holdHostClock(page, new Date('2026-08-31T14:00:00Z'));
  await render(page, { modules: [{ region: 'middle_center', module: 'read' }] });
  await expect(page.locator(READ), 'the first reading is handed on').toHaveText('first');
  await page.evaluate(() => ((window as unknown as { standing?: boolean }).standing = true));
  const next = await serveModuleData(page, () => ({ status: 200, data: { shown: 'second' } }));

  await advanceHostClock(page, READ_INTERVAL_MS + 1_000);

  await expect.poll(() => next.urls.length, { message: 'the next read was asked on the interval' }).toBe(1);
  await expect(page.locator(READ), 'its reading is handed on').toHaveText('second');
  expect(
    await page.evaluate(() => (window as unknown as { standing?: boolean }).standing),
    'the page never reloaded',
  ).toBe(true);
});

test('answers the display’s liveness while a module’s read is held open on its connection', async ({ page }) => {
  const held: ServerResponse[] = [];
  const asks = new Map<Request, { started: number; ended?: number; failed?: true }>();
  page.on(
    'request',
    (request) => new URL(request.url()).pathname === '/healthz' && asks.set(request, { started: Date.now() }),
  );
  page.on('requestfinished', (request) => asks.has(request) && (asks.get(request)!.ended = Date.now()));
  page.on('requestfailed', (request) => asks.has(request) && (asks.get(request)!.failed = true));
  const backend = createServer((request, response) =>
    request.url === '/healthz' ? response.end() : void held.push(response),
  );
  await new Promise<void>((listening) => backend.listen(0, '127.0.0.1', listening));
  page.once('close', () => {
    backend.closeAllConnections();
    backend.close();
  });
  const origin = `http://127.0.0.1:${String((backend.address() as AddressInfo).port)}`;
  await page.route(/\/(healthz|api\/read)$/, (route) =>
    route.continue({ url: origin + new URL(route.request().url()).pathname }),
  );
  await render(page, { modules: [{ region: 'middle_center', module: 'read' }] }, 'frame', { healthz: 'network' });
  await expect.poll(() => held.length, 'the module’s read reaches the backend and is held open').toBeGreaterThan(0);
  const watchedFrom = Date.now();

  const settledAsks = () =>
    [...asks.values()].filter((ask) => ask.started >= watchedFrom && ask.started + LIVENESS_TIMEOUT_MS <= Date.now());
  await expect
    .poll(() => settledAsks().length, {
      message: 'liveness asks were made across the intervals while the read is held',
      timeout: 6 * LIVENESS_INTERVAL_MS,
    })
    .toBeGreaterThanOrEqual(2);
  const answeredInMs = settledAsks().map((ask) =>
    ask.failed || ask.ended === undefined ? Infinity : ask.ended - ask.started,
  );

  expect(Math.max(...answeredInMs), 'each was answered within its deadline').toBeLessThan(LIVENESS_TIMEOUT_MS);
  await expect(
    page.locator('[data-backend-unreachable]'),
    'the display judged the backend there throughout',
  ).toHaveCount(0);
});
