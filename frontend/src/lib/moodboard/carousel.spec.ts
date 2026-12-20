import { advanceHostClock, expect, holdHostClock, render, test } from '../../../tests/render/harness';
import { HOST_TIME } from '../../../tests/render/moodboard-rig';

/** The shared carousel against itself, over a mock that rotates fixture turns on the host clock. */

const TURN = '[data-host-turn]';
const INDEX = '[data-host-index]';
const TICKS = '[data-host-ticks]';
const SECONDS = 10;

async function carousel(page: Parameters<typeof render>[0], options: { turns: number[]; turnsAfter?: number[] }) {
  await holdHostClock(page, HOST_TIME);
  await render(page, { modules: [{ region: 'middle_center', module: 'lib-carousel', options: { seconds: SECONDS, ...options } }] });
  await expect(page.locator(TURN)).toHaveText(String(options.turns[0]));
}

test('advances to the next turn each interval', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });

  await advanceHostClock(page, SECONDS * 1000);
  await expect(page.locator(TURN), 'one interval on').toHaveText('2');
  await advanceHostClock(page, SECONDS * 1000);

  await expect(page.locator(TURN), 'two intervals on').toHaveText('3');
  await expect(page.locator(INDEX), 'the index follows the turn').toHaveText('2');
});

test('wraps from the last turn to the first', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });

  await advanceHostClock(page, 3 * SECONDS * 1000);

  await expect(page.locator(TURN)).toHaveText('1');
  await expect(page.locator(INDEX)).toHaveText('0');
});

test('TST112: a landing change of the turns neither restarts the rotation nor holds it', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3, 4, 5], turnsAfter: [1, 2, 4, 5] });
  await advanceHostClock(page, 2 * SECONDS * 1000);
  await expect(page.locator(TURN), 'on the third turn before the landing').toHaveText('3');

  await page.locator('[data-host-land]').click();

  await expect(page.locator(TURN), 'the first turn at or after where it stood, not the first turn').toHaveText('4');
  await advanceHostClock(page, SECONDS * 1000);
  await expect(page.locator(TURN), 'the interval after the landing moves on, not holds').toHaveText('5');
  await advanceHostClock(page, SECONDS * 1000);
  await expect(page.locator(TURN), 'and wraps').toHaveText('1');
});

test('restart() returns the rotation to its first turn', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });
  await advanceHostClock(page, 2 * SECONDS * 1000);
  await expect(page.locator(TURN)).toHaveText('3');

  await page.locator('[data-host-restart]').click();

  await expect(page.locator(TURN)).toHaveText('1');
  await expect(page.locator(INDEX)).toHaveText('0');
});

test('runs onTurn on mount and on each advance', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });
  await expect(page.locator(TICKS), 'once on mount').toHaveText('1');

  await advanceHostClock(page, SECONDS * 1000);
  await expect(page.locator(TICKS), 'again on the first advance').toHaveText('2');
  await advanceHostClock(page, SECONDS * 1000);

  await expect(page.locator(TICKS), 'and on the second').toHaveText('3');
});

test('an onTurn that reads and writes state neither re-arms the rotation nor runs twice for one advance', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });
  await expect(page.locator(TICKS), 'once on mount').toHaveText('1');

  await advanceHostClock(page, SECONDS * 600);
  await advanceHostClock(page, SECONDS * 600);

  await expect(page.locator(TURN), 'advanced once, on the interval from mount').toHaveText('2');
  await expect(page.locator(TICKS), 'onTurn ran once for the advance').toHaveText('2');
});
