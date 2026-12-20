<!--
  Mocks the shared carousel for `src/lib/moodboard/carousel.spec.ts`: turns are the keys the placement's
  `turns` option lists, rotating every `seconds`. The `land` button replaces them with `turnsAfter`, as a
  read landing does, and `restart` calls the carousel's `restart()`. It shows the turn on screen, its
  index, and how many times `onTurn` has run. Its `onTurn` reads and writes state, as a consumer's may.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import { createCarousel } from './carousel.svelte.ts';

  let { config }: CommonProps = $props();
  const options = $derived(config as { turns: number[]; turnsAfter?: number[]; seconds: number });

  let landed = $state(false);
  let ticks = $state(0);
  const turns = $derived(landed && options.turnsAfter ? options.turnsAfter : options.turns);

  const carousel = createCarousel({
    turns: () => turns,
    key: (turn: number) => turn,
    seconds: () => options.seconds,
    onTurn: () => (ticks += 1),
  });
</script>

<p data-host-turn>{carousel.current ?? ''}</p>
<p data-host-index>{carousel.index}</p>
<p data-host-ticks>{ticks}</p>
<button data-host-land onclick={() => (landed = true)}>land</button>
<button data-host-restart onclick={() => carousel.restart()}>restart</button>
