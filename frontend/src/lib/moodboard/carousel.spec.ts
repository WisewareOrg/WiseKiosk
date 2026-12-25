import { advanceHostClock, expect, holdHostClock, render, test } from '../../../tests/render/harness';
import { HOST_TIME } from '../../../tests/render/moodboard-page';

/** The shared carousel against itself, over a mock that rotates fixture turns on the host clock. */

const TURN = '[data-host-turn]';
const INDEX = '[data-host-index]';
const SECONDS = 10;

async function carousel(page: Parameters<typeof render>[0], options: { turns: number[]; turnsAfter?: number[] }) {
  await holdHostClock(page, HOST_TIME);
  await render(page, {
    modules: [{ region: 'middle_center', module: 'lib-carousel', options: { seconds: SECONDS, ...options } }],
  });
  await expect(page.locator(TURN), 'the rotation opens on its first turn').toHaveText(String(options.turns[0] ?? ''));
}

test('moves to the next turn by key when the turn it holds leaves the rotation', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3, 4, 5], turnsAfter: [1, 2, 4, 5] });
  await advanceHostClock(page, 2 * SECONDS * 1000);
  await expect(page.locator(TURN), 'before the landing').toHaveText('3');

  await page.locator('[data-host-land]').click();

  await expect(page.locator(TURN), 'the first turn at or after where it stood, not the first turn').toHaveText('4');
});

test('restart returns the rotation to its first turn', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });
  await advanceHostClock(page, 2 * SECONDS * 1000);
  await expect(page.locator(TURN), 'before the restart').toHaveText('3');

  await page.locator('[data-host-restart]').click();

  await expect(page.locator(TURN), 'the first turn is shown').toHaveText('1');
  await expect(page.locator(INDEX), 'at index 0').toHaveText('0');
});

test('advances nothing while it has no turns', async ({ page }) => {
  await carousel(page, { turns: [] });

  await advanceHostClock(page, 2 * SECONDS * 1000);

  await expect(page.locator(TURN), 'no turn is shown').toHaveText('');
  await expect(page.locator(INDEX), 'at index 0').toHaveText('0');
});

test('stops rotating once it is unmounted', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3, 4, 5] });
  await advanceHostClock(page, SECONDS * 1000);
  await expect(page.locator(TURN), 'the rotation runs while mounted').toHaveText('2');

  await page.locator('[data-host-unmount]').click();
  await advanceHostClock(page, 2 * SECONDS * 1000);

  await expect(page.locator(TURN), 'no turn follows the unmount').toHaveText('2');
});
