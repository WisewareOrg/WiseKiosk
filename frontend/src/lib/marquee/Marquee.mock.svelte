<!--
  @component
  Mocks the shared marquee action for `src/lib/marquee/marquee.spec.ts`. One column per entry of the
  placement's `names` option, each a fixed width, so a name overflows or fits by its length alone.
  The swap button reverses the names in place, so a column's text changes without its node being
  replaced.
-->
<script module lang="ts">
  import { fromAction } from 'svelte/attachments';

  import { createMarqueeClock } from './marquee-clock';

  const clock = createMarqueeClock();
</script>

<script lang="ts">
  import type { CommonProps } from '../modules';

  const { config }: CommonProps = $props();
  let swapped = $state(false);
  const configured = $derived((config as { names?: string[] }).names ?? []);
  const names = $derived(swapped ? [...configured].reverse() : configured);
</script>

<button type="button" data-swap onclick={() => (swapped = !swapped)}>Swap</button>
<div class="host" data-lib-marquee-host>
  {#each names as name, index (index)}
    <span class="column" data-column>
      <span class="text" {@attach fromAction(clock.marquee, () => name)}>{name}</span>
    </span>
  {/each}
</div>

<style>
  .host {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
  }

  .column {
    display: block;
    width: 10em;
    overflow: hidden;
    white-space: nowrap;
  }
</style>
