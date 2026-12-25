<!-- @component The camping module: each campground's photo turn then its text turn, or the message of a closed card. -->
<script lang="ts">
  import { untrack } from 'svelte';
  import { fromAction } from 'svelte/attachments';

  import type { CampingOptions } from '../../config/types';
  import Card from '../../lib/card/Card.svelte';
  import { createMarqueeClock } from '../../lib/marquee/marquee-clock';
  import Carousel from '../../lib/moodboard/Carousel.svelte';
  import { currentTurn, turnIndex } from '../../lib/moodboard/carousel';
  import MoodBoard from '../../lib/moodboard/MoodBoard.svelte';
  import type { CommonProps } from '../../lib/modules';
  import type { Payload } from '../../lib/payload';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';
  import { photoBox, type CampingEntry, type CampingEntries } from './camping';

  /** docs/contracts/module-contract.md § The six parts (part 1); § An unavailable module and an
      unreachable backend are different states. */
  const { reachable, config, payload }: CommonProps = $props();

  type Available = Extract<CampingEntry, { available: true }>;
  /** A campground takes two turns, its photos then its text; the closed turn carries the message it draws. */
  type Turn =
    | { readonly key: number; readonly kind: 'photo' | 'text'; readonly entry: Available }
    | { readonly key: 0; readonly kind: 'closed'; readonly message: string };

  const cfg = $derived(config as Required<CampingOptions>);
  const reading = $derived(payload as Payload<CampingEntries>);

  /** The interval's default is filled by the camping rows of config/schema.json, since it depends on the photo count. */
  const rotationSeconds = $derived(cfg.rotation_interval_seconds);

  const turns: Turn[] = $derived.by(() => {
    if (reading.state === 'unavailable') return [{ key: 0, kind: 'closed', message: reading.failure.message }];
    if (reading.state !== 'ok') return [];
    return reading.data.entries.flatMap((entry): Turn[] =>
      entry.available
        ? [
            { key: entry.place * 2, kind: 'photo', entry },
            { key: entry.place * 2 + 1, kind: 'text', entry },
          ]
        : [{ key: 0, kind: 'closed', message: entry.message }],
    );
  });

  const clock = createMarqueeClock();
  const turnKey = (turn: Turn): number => turn.key;
  let position = $state(0);

  const current = $derived(currentTurn(turns, turnKey, position));
  const index = $derived(turnIndex(turns, turnKey, position));
  const campground = $derived(current?.kind === 'closed' ? undefined : current?.entry);
  const closed = $derived(current?.kind === 'closed' ? current.message : undefined);
  const name = $derived(campground?.name ?? '\u00a0');
  const parkLine = $derived(
    campground === undefined
      ? '\u00a0'
      : campground.state === ''
        ? campground.park
        : `${campground.park} · ${campground.state}`,
  );

  /** Which of the current campground's photos the photo turn shows; one image element whatever their number. */
  let photo = $state(0);
  const photos = $derived(campground?.photos ?? []);
  const shown = $derived(photos.length > 0 ? photos[photo % photos.length] : undefined);

  /** The photo turn on screen, by its key and not its entries, so a landing read neither restarts nor holds it. */
  const photoTurnKey = $derived(current?.kind === 'photo' ? current.key : undefined);
  $effect(() => {
    photo = 0;
    if (photoTurnKey === undefined) return;
    const count = untrack(() => (current?.kind === 'photo' ? current.entry.photos.length : 0));
    if (count <= 1) return;
    const step = globalThis.setInterval(() => (photo += 1), (untrack(() => rotationSeconds) * 1000) / count);
    return () => {
      globalThis.clearInterval(step);
    };
  });

  /** The rotation opens on a campground's photo turn: after the first reading, and after loading or a failed read. */
  const hasCampground = $derived(turns.some((turn) => turn.kind !== 'closed'));
  $effect(() => {
    if (!hasCampground) {
      position = 0;
    }
  });
</script>

<Carousel
  {turns}
  key={turnKey}
  seconds={rotationSeconds}
  onTurn={clock.start}
  {position}
  onAdvance={(next: number) => {
    position = next;
  }}
/>

{#if reachable}
  <MoodBoard
    unseen={current === undefined}
    loading={reading.state === 'loading' ? 'Reading campgrounds…' : undefined}
    unavailable={undefined}
    module="camping"
  >
    <Card status={closed}>
      {#snippet header()}
        <span class="lines">
          <span class="column">
            <span class="name section-label" data-camping-title {@attach fromAction(clock.marquee, () => name)}>
              {name}
            </span>
          </span>
          <span class="column second-line">
            <span class="park" data-camping-park {@attach fromAction(clock.marquee, () => parkLine)}>{parkLine}</span>
          </span>
        </span>
      {/snippet}
      <div class="bodies">
        <div class={['photos', { hidden: current?.kind !== 'photo' }]} data-camping-photos>
          <img class="photo" data-camping-photo {@attach fromAction(photoBox, () => config)} src={shown} alt="" />
        </div>
        <div class={['text', { hidden: current?.kind !== 'text' }]} data-camping-text>
          <div class="prose">
            <p class={{ none: campground?.parkDescription === '' }} data-camping-park-description>
              {campground?.parkDescription ?? ''}
            </p>
            <span class={['rule', { none: campground?.parkDescription === '' }]} data-camping-divider></span>
            <p data-camping-description>{campground?.description ?? ''}</p>
          </div>
        </div>
      </div>
      {#snippet footer()}
        <ProgressBar count={Math.max(turns.length, 1)} current={index} capacity={cfg.count * 2} />
      {/snippet}
    </Card>
  </MoodBoard>
{/if}

<style>
  .lines {
    display: flex;
    flex: 1 1 auto;
    flex-direction: column;
    min-width: 0;
  }

  .column {
    min-width: 0;
    overflow: hidden;
  }

  /* The line box's height comes from this font, which the photo's `1lh` subtracts. */
  .second-line {
    font-size: var(--type-section-header);
  }

  .name,
  .park {
    display: inline-block;
    white-space: nowrap;
  }

  .name {
    font-size: var(--type-body);
    font-weight: var(--type-section-header-weight);
  }

  .park {
    font-weight: var(--type-body-weight);
  }

  /* Both bodies share one cell, so a turn changing adds and removes nothing. The photo box is the
     card's inner width less the header's second line, which keeps the card the crafting card's size. */
  .bodies {
    display: grid;
    flex: 1 1 auto;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    min-height: 0;
    container-type: inline-size;
  }

  .photos,
  .text {
    display: flex;
    flex-direction: column;
    grid-area: 1 / 1;
    min-height: 0;
  }

  .hidden {
    visibility: hidden;
  }

  .photos {
    font-size: var(--type-section-header);
    line-height: normal;
  }

  .photo {
    display: block;
    flex: 1 1 auto;
    width: 100%;
    height: calc(100cqw - 1lh);
    min-height: 0;
    object-fit: cover;
  }

  .prose {
    margin-block: auto;
    font-size: var(--type-prose);
    font-weight: var(--type-prose-weight);
    line-height: var(--type-prose-line-height);
  }

  .prose p {
    margin: 0;
  }

  .rule {
    display: block;
    margin-block: var(--space-md);
    border-top: var(--divider-stroke-width) solid var(--emission-stroke);
  }

  .none {
    display: none;
  }
</style>
