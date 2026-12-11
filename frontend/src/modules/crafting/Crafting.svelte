<script lang="ts" module>
  import { createMarqueeClock } from '../../lib/marquee/marquee-clock';

  /** One clock for every placement of the module. */
  const clock = createMarqueeClock();

  const CRAFTS = ['knitting', 'sewing', 'quilting'] as const;
</script>

<script lang="ts">
  import type { CraftingOptions } from '../../config/types';
  import type { CraftingEntry, CraftingPayload } from '../../lib/boundary/client';
  import Card from '../../lib/card/Card.svelte';
  import type { CommonProps } from '../../lib/modules';
  import type { Payload } from '../../lib/payload';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';

  /** docs/contracts/module-contract.md § The six parts (part 1); § An unavailable module and an
      unreachable backend are different states. */
  const { reachable, config, payload }: CommonProps = $props();

  const craftingConfig = $derived(config as Required<CraftingOptions>);
  const craftingPayload = $derived(payload as Payload<CraftingPayload>);

  /** Schema default filled by ajv's `useDefaults` (vite-plugin-config-validator.ts). */
  const rotationSeconds = $derived(craftingConfig.rotation_interval_seconds as number);

  /** Entries never outnumber the day's places, since a failure takes one place and `per_day` is at
      least 1; the bar draws that many segments, so a count that grows adds no element. */
  const capacity = $derived(
    CRAFTS.reduce((sum, craft) => sum + (craftingConfig[craft].per_day as number), 0),
  );

  /** SRS086<!-- The crafting module shows the day's projects one at a time, advancing on its own clock at the interval its configuration sets --> */
  let tick = $state(0);
  $effect(() => {
    clock.start();
    const turn = setInterval(() => {
      tick++;
      clock.start();
    }, rotationSeconds * 1000);
    return () => clearInterval(turn);
  });

  /** An empty `entries` is a reply that
      SRS079<!-- The crafting module puts each craft's chosen projects, or that craft's failure, across the boundary -->
      excludes; it faults through the host's `svelte:boundary`. */
  const entries = $derived(craftingPayload.state === 'ok' ? craftingPayload.data.entries : []);
  const index = $derived(tick % entries.length);
  const entry = $derived(entries[index] as CraftingEntry);
</script>

{#if reachable}
  {#if craftingPayload.state === 'loading'}
    <p class="waiting" data-module-loading>Reading projects…</p>
  {:else if craftingPayload.state === 'unavailable'}
    <p class="waiting" data-module-unavailable>{craftingPayload.failure.message}</p>
  {:else}
    <div class="crafting" data-crafting>
      <Card status={entry.available ? undefined : entry.message}>
        {#snippet header()}
          <span class="title">
            <span class="title-text section-label" use:clock.marquee={entry.title ?? ''}
              >{entry.title ?? '\u00a0'}</span
            >
          </span>
        {/snippet}

        <div class="photo">
          <img alt="" src={entry.available ? entry.photo : undefined} />
        </div>

        {#snippet footer()}
          <ProgressBar count={entries.length} current={index} {capacity} />
        {/snippet}
      </Card>
    </div>
  {/if}
{/if}

<style>
  .waiting {
    margin: 0;
    font-size: var(--type-body);
    font-weight: var(--type-body-weight);
    text-align: left;
  }

  /* One frame column wide in every region: a column region is that wide, and a full-width one is
     three columns of the frame's inner width (regions.ts FRAME_COLUMNS). */
  .crafting {
    display: flex;
    flex-direction: column;
    width: min(100%, calc((100vw - 2 * var(--edge-band)) / 3));
    min-height: 0;
    text-align: left;
  }

  .crafting :global([data-card]),
  .crafting :global(.frame),
  .crafting :global(.body) {
    min-height: 0;
  }

  .crafting :global(.frame),
  .crafting :global(.body) {
    flex: 1 1 auto;
  }

  .title {
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
  }

  .title-text {
    display: inline-block;
    font-size: var(--type-body);
    font-weight: var(--type-section-header-weight);
    white-space: nowrap;
  }

  .photo {
    position: relative;
    flex: 1 1 auto;
    min-height: 0;
    aspect-ratio: 1;
  }

  img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: center;
  }
</style>
