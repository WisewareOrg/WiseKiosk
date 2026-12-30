import { describe, expect, it } from 'vitest';

import { advance, currentTurn, turnIndex } from './carousel';

/** The rotation's choices of turn, over turns keyed by a number that increases along the rotation. */
const key = (turn: { at: number }): number => turn.at;
const turns = [{ at: 1 }, { at: 2 }, { at: 4 }];

describe('currentTurn', () => {
  it.each([
    ['the turn whose key equals the position', 2, turns[1]],
    ['the first turn after the position when none holds its key', 3, turns[2]],
    ['the first turn when the position is past every key', 5, turns[0]],
  ])('is %s', (_case, position, expected) => {
    expect(currentTurn(turns, key, position)).toBe(expected);
  });

  it('is none when there are no turns', () => {
    expect(currentTurn([], key, 0)).toBeUndefined();
  });
});

describe('turnIndex', () => {
  it.each([
    ['the index of the current turn', turns, 2],
    ['0 when there are no turns', [], 0],
  ])('is %s', (_case, rotation, expected) => {
    expect(turnIndex(rotation, key, 3)).toBe(expected);
  });
});

describe('advance', () => {
  it.each([
    ['the key of the turn after the current one', turns, 1, 2],
    ['the key of the turn after the one a keyless position landed on, wrapping', turns, 3, 1],
    ['the first key, from the last turn', turns, 4, 1],
    ['the position itself when there are no turns', [], 7, 7],
  ])('is %s', (_case, rotation, position, expected) => {
    expect(advance(rotation, key, position)).toBe(expected);
  });
});
