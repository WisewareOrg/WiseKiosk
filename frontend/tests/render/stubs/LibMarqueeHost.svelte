<!--
  Hosts the shared marquee action for `src/lib/marquee.spec.ts`. One column per entry of the
  placement's `names` option, each a fixed width, so a name overflows or fits by its length alone.
-->
<script module lang="ts">
  import { createMarqueeClock } from '../../../src/lib/marquee-clock';

  const clock = createMarqueeClock();
</script>

<script lang="ts">
  import type { CommonProps } from '../../../src/lib/modules';

  let { config }: CommonProps = $props();
  const names = $derived((config as { names?: string[] }).names ?? []);
</script>

<div class="host" data-lib-marquee-host>
  {#each names as name, index (index)}
    <span class="column" data-column>
      <span class="text" use:clock.marquee={name}>{name}</span>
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
