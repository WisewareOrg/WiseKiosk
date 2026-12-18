<script lang="ts">
  import type { CraftingOptions } from '../../config/types';
  import Card from '../../lib/card/Card.svelte';
  import { createMarqueeClock } from '../../lib/marquee/marquee-clock';
  import type { CommonProps } from '../../lib/modules';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';
  import type { CraftingEntry } from './crafting';
  import type { CraftingProps } from './props';

  /** docs/contracts/module-contract.md § The six parts (part 1); § An unavailable module and an
      unreachable backend are different states. */
  const { reachable, config, payload }: CommonProps = $props();

  const cfg = $derived(config as Required<CraftingOptions>);
  const reading = $derived(payload as CraftingProps['payload']);

  /** Schema default filled by ajv's `useDefaults` (vite-plugin-config-validator.ts). */
  const rotationSeconds = $derived(cfg.rotation_interval_seconds as number);

  /** The most turns the three crafts can add up to; the bar draws this many slots. */
  const capacity = $derived(
    (cfg.knitting.count as number) + (cfg.sewing.count as number) + (cfg.quilting.count as number),
  );

  const clock = createMarqueeClock();

  /** The place on screen, by ask index. */
  let at = $state(0);

  const entries = $derived(reading.state === 'ok' ? reading.data.entries : []);
  const entry: CraftingEntry | undefined = $derived(entries.find((e) => e.place >= at) ?? entries[0]);
  const title = $derived(entry?.available ? entry.title : '\u00a0');

  $effect(() => {
    clock.start();
    const advance = setInterval(() => {
      if (entry) at = (entries.find((e) => e.place > entry.place) ?? entries[0]).place;
      clock.start();
    }, rotationSeconds * 1000);
    return () => clearInterval(advance);
  });
</script>

{#if reachable}
  <div class="crafting" data-crafting>
    {#if reading.state === 'loading'}
      <p class="waiting" data-module-loading>Reading projects…</p>
    {:else if reading.state === 'unavailable'}
      <p class="waiting" data-module-unavailable>{reading.failure.message}</p>
    {/if}
    <div class="turn" class:unseen={entry === undefined}>
      <Card status={entry?.available === false ? entry.message : undefined}>
        {#snippet header()}
          <span class="title-column">
            <span class="title section-label" data-crafting-title use:clock.marquee={title}
              >{title}</span
            >
          </span>
        {/snippet}
        <img class="photo" data-crafting-photo src={entry?.available ? entry.photo : undefined} alt="" />
        {#snippet footer()}
          <ProgressBar count={Math.max(entries.length, 1)} current={entry ? entries.indexOf(entry) : 0} {capacity} />
        {/snippet}
      </Card>
    </div>
  </div>
{/if}

<style>
  .crafting {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    width: var(--frame-column-width);
    min-height: 0;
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

  .title-column {
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
  }

  .title {
    display: inline-block;
    white-space: nowrap;
    font-size: var(--type-body);
    font-weight: var(--type-section-header-weight);
  }

  .photo {
    display: block;
    width: 100%;
    aspect-ratio: 1;
    min-height: 0;
    object-fit: cover;
  }
</style>
