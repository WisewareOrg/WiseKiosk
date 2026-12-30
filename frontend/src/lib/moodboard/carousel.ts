/** The first turn whose key is at least `position`, else the first: a landing read neither restarts nor holds. */
export function currentTurn<T>(turns: readonly T[], key: (turn: T) => number, position: number): T | undefined {
  return turns.find((turn) => key(turn) >= position) ?? turns[0];
}

/** `currentTurn`'s index in `turns`, 0 when there is none. */
export function turnIndex<T>(turns: readonly T[], key: (turn: T) => number, position: number): number {
  const current = currentTurn(turns, key, position);
  return current === undefined ? 0 : turns.indexOf(current);
}

/** The key of the first turn after the current one (wrapping to the first); `position` itself when there are no turns. */
export function advance<T>(turns: readonly T[], key: (turn: T) => number, position: number): number {
  const current = currentTurn(turns, key, position);
  if (current === undefined) return position;
  const keys = turns.map((turn) => key(turn));
  return keys.find((at) => at > key(current)) ?? Math.min(...keys);
}
