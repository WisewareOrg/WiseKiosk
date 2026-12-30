<!--
  @component
  The rotation a mood board shows, headless: every `seconds`, `onAdvance` is called with the key of the next turn
  (wrapping) after `position`, and `onTurn` is called on mount and on every advance. A consumer holds `position`,
  reads the turn on screen with `currentTurn(turns, key, position)` and restarts the rotation by setting it to 0.
-->
<script lang="ts" generics="T">
  import { untrack } from 'svelte';

  import { advance } from './carousel';

  interface Props {
    turns: readonly T[];
    /** Strictly increasing along the rotation. */
    key: (turn: T) => number;
    seconds: number;
    onTurn: () => void;
    /** The key the rotation stands at; the consumer holds it. */
    position: number;
    onAdvance: (position: number) => void;
  }

  const { turns, key, seconds, onTurn, position, onAdvance }: Props = $props();

  $effect(() => {
    untrack(() => {
      onTurn();
    });
    const timer = globalThis.setInterval(() => {
      onAdvance(advance(turns, key, position));
      untrack(() => {
        onTurn();
      });
    }, seconds * 1000);
    return () => {
      globalThis.clearInterval(timer);
    };
  });
</script>
