import { expect } from '../../../tests/render/harness';
import { test } from './crafting.board';

test('displays a photo the card answer carried under the shipped policy', async ({ board }) => {
  await board.open(['Cabled hat', 'Linen apron', 'Nine patch']);

  const turn = await board.turn();

  expect(turn.photo, 'the photo the card carried decodes and is drawn').toBe(0);
});
