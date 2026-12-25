<!--
  @component
  Mocks the shared carousel for `src/lib/moodboard/carousel.spec.ts`: turns are the keys the placement's
  `turns` option lists, rotating every `seconds`. The `land` button replaces them with `turnsAfter`, as a
  read landing does, `restart` sets the position to 0, and `unmount` removes the carousel. It shows the turn on
  screen and its index.
-->
<script lang="ts">
  import type { CommonProps } from '../modules';
  import Carousel from './Carousel.svelte';
  import { currentTurn, turnIndex } from './carousel';

  const { config }: CommonProps = $props();
  const options = $derived(config as { turns: number[]; turnsAfter?: number[]; seconds: number });

  let landed = $state(false);
  const turns = $derived((landed && options.turnsAfter ? options.turnsAfter : options.turns).map((at) => ({ at })));

  const key = (turn: { at: number }): number => turn.at;
  let position = $state(0);
  let mounted = $state(true);
  const current = $derived(currentTurn(turns, key, position));
  const index = $derived(turnIndex(turns, key, position));
</script>

{#if mounted}
  <Carousel
    {turns}
    {key}
    seconds={options.seconds}
    onTurn={() => undefined}
    {position}
    onAdvance={(next: number) => {
      position = next;
    }}
  />
{/if}
<p data-host-turn>{current?.at ?? ''}</p>
<p data-host-index>{index}</p>
<button
  data-host-land
  onclick={() => {
    landed = true;
  }}
>
  land
</button>
<button
  data-host-restart
  onclick={() => {
    position = 0;
  }}
>
  restart
</button>
<button
  data-host-unmount
  onclick={() => {
    mounted = false;
  }}
>
  unmount
</button>
