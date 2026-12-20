import { advanceHostClock, expect, holdHostClock, render, test } from '../../../tests/render/harness';
import { HOST_TIME } from '../../../tests/render/moodboard-rig';

/** The shared carousel against itself, over a mock that rotates fixture turns on the host clock. */

const TURN = '[data-host-turn]';
const INDEX = '[data-host-index]';
const TICKS = '[data-host-ticks]';
const SECONDS = 10;

async function carousel(page: Parameters<typeof render>[0], options: { turns: number[]; turnsAfter?: number[]; seconds?: number; secondsAfter?: number }) {
  await holdHostClock(page, HOST_TIME);
  await render(page, { modules: [{ region: 'middle_center', module: 'lib-carousel', options: { seconds: SECONDS, ...options } }] });
  await expect(page.locator(TURN)).toHaveText(String(options.turns[0] ?? ''));
}

for (const row of [
  { turns: [] as number[], intervals: 1, turn: '', index: '0', ticks: '2' },
  { turns: [1, 2, 3], intervals: 0, turn: '1', index: '0', ticks: '1' },
  { turns: [1, 2, 3], intervals: 1, turn: '2', index: '1', ticks: '2' },
  { turns: [1, 2, 3], intervals: 2, turn: '3', index: '2', ticks: '3' },
  { turns: [1, 2, 3], intervals: 3, turn: '1', index: '0', ticks: '4' },
]) {
  test(`after ${row.intervals} intervals shows turn '${row.turn}' at index ${row.index}, having run onTurn ${row.ticks} times, of turns ${JSON.stringify(row.turns)}`, async ({ page }) => {
    await carousel(page, { turns: row.turns });

    await advanceHostClock(page, row.intervals * SECONDS * 1000);

    await expect(page.locator(TURN)).toHaveText(row.turn);
    await expect(page.locator(INDEX)).toHaveText(row.index);
    await expect(page.locator(TICKS)).toHaveText(row.ticks);
  });
}

for (const row of [
  {
    name: 'a landing change of the turns neither restarts the rotation nor holds it',
    turns: [1, 2, 3, 4, 5],
    turnsAfter: [1, 2, 4, 5],
    advancedBefore: 2,
    shownBefore: '3',
    shown: [
      ['4', 'the first turn at or after where it stood, not the first turn'],
      ['5', 'the interval after the landing moves on, not holds'],
      ['1', 'and wraps'],
    ],
  },
  {
    name: 'a turn keyed before the one shown neither moves the turn shown nor is shown until the rotation wraps to it',
    turns: [2, 3, 4],
    turnsAfter: [1, 2, 3, 4],
    advancedBefore: 1,
    shownBefore: '3',
    shown: [
      ['3', 'the turn shown stays'],
      ['4', 'the next interval moves on to the last'],
      ['1', 'and the one after wraps to the turn keyed before'],
    ],
  },
]) {
  test(`TST112: ${row.name}`, async ({ page }) => {
    await carousel(page, { turns: row.turns, turnsAfter: row.turnsAfter });
    await advanceHostClock(page, row.advancedBefore * SECONDS * 1000);
    await expect(page.locator(TURN), 'before the landing').toHaveText(row.shownBefore);

    await page.locator('[data-host-land]').click();

    const [first, ...later] = row.shown;
    await expect(page.locator(TURN), first[1]).toHaveText(first[0]);
    for (const [turn, why] of later) {
      await advanceHostClock(page, SECONDS * 1000);
      await expect(page.locator(TURN), why).toHaveText(turn);
    }
  });
}

test('restart() returns the rotation to its first turn', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });
  await advanceHostClock(page, 2 * SECONDS * 1000);
  await expect(page.locator(TURN)).toHaveText('3');

  await page.locator('[data-host-restart]').click();

  await expect(page.locator(TURN)).toHaveText('1');
  await expect(page.locator(INDEX)).toHaveText('0');
});

test('an onTurn that reads and writes state neither re-arms the rotation nor runs twice for one advance', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3] });
  await expect(page.locator(TICKS), 'once on mount').toHaveText('1');

  await advanceHostClock(page, SECONDS * 600);
  await advanceHostClock(page, SECONDS * 600);

  await expect(page.locator(TURN), 'advanced once, on the interval from mount').toHaveText('2');
  await expect(page.locator(TICKS), 'onTurn ran once for the advance').toHaveText('2');
});

test('a change of seconds mid-rotation leaves the new period alone', async ({ page }) => {
  await carousel(page, { turns: [1, 2, 3, 4, 5], seconds: 10, secondsAfter: 4 });
  await advanceHostClock(page, 5_000);

  await page.locator('[data-host-faster]').click();
  await advanceHostClock(page, 4_000);
  await expect(page.locator(TURN), 'one new period after the change').toHaveText('2');
  await advanceHostClock(page, 1_000);
  await expect(page.locator(TURN), 'the period the change replaced fires no turn of its own').toHaveText('2');
  await advanceHostClock(page, 3_000);

  await expect(page.locator(TURN), 'a second new period on').toHaveText('3');
});
