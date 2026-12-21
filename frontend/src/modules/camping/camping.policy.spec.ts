import { expect } from '../../../tests/render/harness';
import { named, test } from './camping.board';

test('displays each photo the answer carried under the shipped policy', async ({ board }) => {
  await board.open([named('Split Mountain Group Campground', { photos: 2 })], { intervalS: 20 });

  const turns = await board.turnsAt([1_000, 11_000]);

  expect(turns.map((turn) => turn.photo), 'each photo the answer carried decodes and is drawn, in turn').toEqual([0, 1]);
});
