import { describe, expect, test } from 'vitest';

import { advance, currentTurn, turnIndex } from './carousel';

/** The rotation's choices of turn, over turns keyed by a number that increases along the rotation. */

const key = (turn: { at: number }): number => turn.at;
const turns = [{ at: 1 }, { at: 2 }, { at: 4 }];

describe('currentTurn', () => {
  test('is the turn whose key equals the position', () => {
    expect(currentTurn(turns, key, 2)).toBe(turns[1]);
  });

  test('is the first turn after the position when none holds its key', () => {
    expect(currentTurn(turns, key, 3)).toBe(turns[2]);
  });

  test('is the first turn when the position is past every key', () => {
    expect(currentTurn(turns, key, 5)).toBe(turns[0]);
  });

  test('is none when there are no turns', () => {
    expect(currentTurn([], key, 0)).toBeUndefined();
  });
});

describe('turnIndex', () => {
  test('is the index of the current turn', () => {
    expect(turnIndex(turns, key, 3)).toBe(2);
  });

  test('is 0 when there are no turns', () => {
    expect(turnIndex([], key, 3)).toBe(0);
  });
});

describe('advance', () => {
  test('is the key of the turn after the current one', () => {
    expect(advance(turns, key, 1)).toBe(2);
  });

  test('moves on from a position that holds no key, to the turn after the one it landed on, wrapping', () => {
    expect(advance(turns, key, 3)).toBe(1);
  });

  test('wraps from the last turn to the first', () => {
    expect(advance(turns, key, 4)).toBe(1);
  });

  test('holds the position when there are no turns', () => {
    expect(advance([], key, 7)).toBe(7);
  });
});
