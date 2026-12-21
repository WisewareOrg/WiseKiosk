<script lang="ts">
  import { untrack } from 'svelte';

  import type { CampingOptions } from '../../config/types';
  import Card from '../../lib/card/Card.svelte';
  import { createMarqueeClock } from '../../lib/marquee/marquee-clock';
  import { createCarousel } from '../../lib/moodboard/carousel.svelte.ts';
  import type { CommonProps } from '../../lib/modules';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';
  import { photoBox, type CampingEntry } from './camping';
  import type { CampingProps } from './props';

  /** docs/contracts/module-contract.md § The six parts (part 1); § An unavailable module and an
      unreachable backend are different states. */
  const { reachable, config, payload }: CommonProps = $props();

  type Available = Extract<CampingEntry, { available: true }>;
  /** A campground takes two turns, its photos then its text; the closed turn carries the message it draws. */
  type Turn =
    | { readonly key: number; readonly kind: 'photo' | 'text'; readonly entry: Available }
    | { readonly key: 0; readonly kind: 'closed'; readonly message: string };

  const cfg = $derived(config as Required<CampingOptions>);
  const reading = $derived(payload as CampingProps['payload']);

  /** The interval's default is filled by `checkCampingInterval` (config/validate.ts), since it depends on the photo count. */
  const rotationSeconds = $derived(cfg.rotation_interval_seconds as number);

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
  const carousel = createCarousel({
    turns: () => turns,
    key: (turn) => turn.key,
    seconds: () => rotationSeconds,
    onTurn: clock.start,
  });

  const current = $derived(carousel.current);
  const campground = $derived(current?.kind === 'closed' ? undefined : current?.entry);
  const closed = $derived(current?.kind === 'closed' ? current.message : undefined);
  const name = $derived(campground?.name ?? '\u00a0');
  const parkLine = $derived(
    campground === undefined ? '\u00a0' : campground.state === '' ? campground.park : `${campground.park} · ${campground.state}`,
  );

  /** Which of the current campground's photos the photo turn shows; one image element whatever their number. */
  let photo = $state(0);
  const photos = $derived(campground?.photos ?? []);
  const shown = $derived(photos.length > 0 ? photos[photo % photos.length] : undefined);

  /** Keyed on the turn alone, never on the entries, so a landing read neither restarts the steps nor holds them. */
  const turnId = $derived(current === undefined ? '' : `${current.kind}${current.key}`);
  $effect(() => {
    void turnId;
    photo = 0;
    const count = untrack(() => (current?.kind === 'photo' ? current.entry.photos.length : 0));
    if (count <= 1) return;
    const step = setInterval(() => (photo += 1), (untrack(() => rotationSeconds) * 1000) / count);
    return () => clearInterval(step);
  });

  /** The rotation opens on a campground's photo turn: after the first reading, and after loading or a failed read. */
  const hasCampground = $derived(turns.some((turn) => turn.kind !== 'closed'));
  $effect(() => {
    if (!hasCampground) {
      carousel.restart();
      photo = 0;
    }
  });
</script>

{#if reachable}
  <div class="camping" data-camping>
    {#if reading.state === 'loading'}
      <p class="waiting" data-module-loading>Reading campgrounds…</p>
    {/if}
    <div class="turn" class:unseen={current === undefined}>
      <Card status={closed}>
        {#snippet header()}
          <span class="lines">
            <span class="column">
              <span class="name section-label" data-camping-title use:clock.marquee={name}>{name}</span>
            </span>
            <span class="column second-line">
              <span class="park" data-camping-park use:clock.marquee={parkLine}>{parkLine}</span>
            </span>
          </span>
        {/snippet}
        <div class="bodies">
          <div class="photos" class:hidden={current?.kind !== 'photo'} data-camping-photos>
            <img class="photo" data-camping-photo use:photoBox={config} src={shown} alt="" />
          </div>
          <div class="text" class:hidden={current?.kind !== 'text'} data-camping-text>
            <div class="prose">
              <p class:none={campground?.parkDescription === ''} data-camping-park-description>
                {campground?.parkDescription ?? ''}
              </p>
              <span class="rule" class:none={campground?.parkDescription === ''} data-camping-divider></span>
              <p data-camping-description>{campground?.description ?? ''}</p>
            </div>
          </div>
        </div>
        {#snippet footer()}
          <ProgressBar count={Math.max(turns.length, 1)} current={carousel.index} capacity={(cfg.count as number) * 2} />
        {/snippet}
      </Card>
    </div>
  </div>
{/if}

<style>
  .camping {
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
    visibility: hidden;
  }
</style>
