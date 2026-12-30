<!-- @component The crafting module: the projects of each craft, one photo and title to a turn. -->
<script lang="ts">
  import { fromAction } from 'svelte/attachments';
  import type { CraftingOptions } from '../../config/types';
  import Card from '../../lib/card/Card.svelte';
  import { createMarqueeClock } from '../../lib/marquee/marquee-clock';
  import Carousel from '../../lib/moodboard/Carousel.svelte';
  import { currentTurn, turnIndex } from '../../lib/moodboard/carousel';
  import MoodBoard from '../../lib/moodboard/MoodBoard.svelte';
  import type { CommonProps } from '../../lib/modules';
  import type { Payload } from '../../lib/payload';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';
  import { photoBox, type CraftingEntry, type CraftingEntries } from './crafting';

  /** docs/contracts/module-contract.md § The six parts (part 1); § An unavailable module and an
      unreachable backend are different states. */
  const { reachable, config, payload }: CommonProps = $props();

  const cfg = $derived(config as Required<CraftingOptions>);
  const reading = $derived(payload as Payload<CraftingEntries>);

  /** Schema default filled by ajv's `useDefaults` (vite-plugin-config-validator.ts). */
  const rotationSeconds = $derived(cfg.rotation_interval_seconds);

  /** The most turns the three crafts can add up to; the bar draws this many slots. */
  const capacity = $derived(cfg.knitting.count! + cfg.sewing.count! + cfg.quilting.count!);

  const clock = createMarqueeClock();

  const entries = $derived(reading.state === 'ok' ? reading.data.entries : []);
  const place = (e: CraftingEntry): number => e.place;
  let position = $state(0);
  const entry: CraftingEntry | undefined = $derived(currentTurn(entries, place, position));
  const index = $derived(turnIndex(entries, place, position));
  const title = $derived(entry?.available ? entry.title : '\u00a0');
</script>

<Carousel
  turns={entries}
  key={place}
  seconds={rotationSeconds}
  onTurn={clock.start}
  {position}
  onAdvance={(next: number) => {
    position = next;
  }}
/>

{#if reachable}
  <MoodBoard
    unseen={entry === undefined}
    loading={reading.state === 'loading' ? 'Reading projects…' : undefined}
    unavailable={reading.state === 'unavailable' ? reading.failure.message : undefined}
    module="crafting"
  >
    <Card status={entry?.available === false ? entry.message : undefined}>
      {#snippet header()}
        <span class="title-column">
          <span class="title section-label" data-crafting-title {@attach fromAction(clock.marquee, () => title)}>
            {title}
          </span>
        </span>
      {/snippet}
      <img
        class="photo"
        data-crafting-photo
        {@attach fromAction(photoBox, () => config)}
        src={entry?.available ? entry.photo : undefined}
        alt=""
      />
      {#snippet footer()}
        <ProgressBar count={Math.max(entries.length, 1)} current={index} {capacity} />
      {/snippet}
    </Card>
  </MoodBoard>
{/if}

<style>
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
