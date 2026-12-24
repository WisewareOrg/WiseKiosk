import { untrack } from 'svelte';

/** The rotation a mood board shows: the turn on screen and where it sits in the cycle. */
export interface Carousel<T> {
  /** The first turn whose key is at least the position held, else the first: a landing read neither restarts nor holds. */
  readonly current: T | undefined;
  /** `current`'s index in `turns()`, 0 when none. */
  readonly index: number;
  /** Returns the position to the first turn. */
  restart(): void;
}

/**
 * The rotation a mood board shows: the position held, advanced to the first turn with a greater key
 * (wrapping) every `seconds`. `onTurn` is called on mount and on every advance. Call during component
 * initialisation.
 */
export function createCarousel<T>(options: {
  turns: () => readonly T[];
  /** Strictly increasing along the rotation. */
  key: (turn: T) => number;
  seconds: () => number;
  onTurn: () => void;
}): Carousel<T> {
  let at = $state(0);
  const turns = $derived(options.turns());
  const current = $derived(turns.find((turn) => options.key(turn) >= at) ?? turns[0]);

  $effect(() => {
    untrack(options.onTurn);
    const advance = globalThis.setInterval(() => {
      if (current !== undefined) {
        const next = turns.find((turn) => options.key(turn) > options.key(current)) ?? turns[0];
        if (next !== undefined) at = options.key(next);
      }
      untrack(options.onTurn);
    }, options.seconds() * 1000);
    return () => {
      globalThis.clearInterval(advance);
    };
  });

  return {
    get current() {
      return current;
    },
    get index() {
      return current === undefined ? 0 : turns.indexOf(current);
    },
    restart() {
      at = 0;
    },
  };
}
