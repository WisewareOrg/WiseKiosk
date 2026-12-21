import { REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';
import { advanceHostClock, expect, holdHostClock, render, serveModuleData, test } from './harness';

/** The host's read loop, read against `mocks/Read.svelte`: what a module is handed while a later read is out. */
const READ = '[data-mock="read"]';
/** The mock's read interval in the registry; a drift leaves the next read unasked, which the first assert reports. */
const READ_INTERVAL_MS = 60_000;

test('keeps handing a module its last reading while its next read is outstanding', async ({ page }) => {
  await serveModuleData(page, () => ({ status: 200, data: { shown: 'first' } }));
  await holdHostClock(page, new Date('2026-08-31T14:00:00Z'));
  await render(page, { modules: [{ region: 'middle_center', module: 'read' }] });
  await expect(page.locator(READ), 'the first reading is handed on').toHaveText('first');
  const next = await serveModuleData(page, () => new Promise(() => {}));

  await advanceHostClock(page, READ_INTERVAL_MS + REQUEST_TIMEOUT_MS / 2);

  expect(next.urls, 'the next read was asked and is still outstanding').toHaveLength(1);
  await expect(page.locator(READ), 'the module is still handed the first reading').toHaveText('first');
});
