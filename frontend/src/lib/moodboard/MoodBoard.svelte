<!-- @component The shell of a mood-board module: a waiting or failure line over the place of the card. -->

<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    /** The module drawing the shell; it marks the root as `data-module`. */
    module: string;
    /** No turn has been drawn yet, so the card holds its place without being seen. */
    unseen: boolean;
    /** The waiting line's text while the first reading is in flight. */
    loading: string | undefined;
    /** The failure the module reports in place of its card. */
    unavailable: string | undefined;
    children: Snippet;
  }

  /** The shared mood-board shell: a waiting or failure line over the card's place, which it keeps. */
  const { module, unseen, loading, unavailable, children }: Props = $props();
</script>

<div class="board" data-module={module}>
  {#if loading !== undefined}
    <p class="waiting" data-module-loading>{loading}</p>
  {:else if unavailable !== undefined}
    <p class="waiting" data-module-unavailable>{unavailable}</p>
  {/if}
  <div class={['turn', { unseen }]}>
    {@render children()}
  </div>
</div>

<style>
  .board {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    width: var(--frame-column-width);
    min-height: var(--content-min-height, auto);
    text-align: left;
  }

  .waiting,
  .turn {
    grid-area: 1 / 1;
  }

  .turn {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    min-height: 0;
  }

  .unseen {
    visibility: hidden;
  }

  .waiting {
    align-self: start;
    margin: 0;
    font-size: var(--type-body);
    font-weight: var(--type-body-weight);
  }
</style>
