import { expect, render, test } from '../../../tests/render/harness';

/** The shared mood-board shell against itself, over a mock that hands it each state. */

const SHELL = '[data-module="host-shell"]';
const TURN = `${SHELL} [data-host-turn]`;

for (const row of [
  {
    state: 'loading',
    options: { loading: 'Reading things…' },
    drawn: `${SHELL} [data-module-loading]`,
    text: 'Reading things…',
  },
  {
    state: 'unavailable',
    options: { unavailable: 'The things did not answer.' },
    drawn: `${SHELL} [data-module-unavailable]`,
    text: 'The things did not answer.',
  },
] as const) {
  test(`draws ${row.state}`, async ({ page }) => {
    await render(page, { modules: [{ region: 'middle_center', module: 'lib-mood-board', options: row.options }] });

    await expect(page.locator(row.drawn), `the ${row.state} line is drawn with its text`).toHaveText(row.text);
  });
}

test('draws unseen', async ({ page }) => {
  await render(page, { modules: [{ region: 'middle_center', module: 'lib-mood-board', options: { unseen: true } }] });

  await expect(page.locator(TURN), 'the turn is in the document').toHaveCount(1);
  await expect(page.locator(TURN), 'and not seen').toBeHidden();
});
