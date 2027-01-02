<!-- @component One park's card: its name, hours and the rides with the longest current waits. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { fromAction } from 'svelte/attachments';
  import type { ParkWaitTimesPark, ParkWaitTimesRide } from '../../lib/boundary/client';
  import {
    heldRides,
    hoursText,
    noOpenRides as ridesAreClosed,
    pageCount as pageCountOf,
    pageSlice,
    remainingRides,
    tourSlots as tourSlotsOf,
    waitSlot,
  } from './park_wait_times';
  import Card from '../../lib/card/Card.svelte';
  import ProgressBar from '../../lib/progress-bar/ProgressBar.svelte';
  import type { MarqueeClock } from '../../lib/marquee/marquee-clock';

  /**
   * One park's card (./README.md § The card), advancing on the placement's shared `tick`
   * (SRS072<!-- The park-wait-times module advances every card's tour together -->).
   */
  const {
    park,
    icon,
    tick,
    clock,
  }: { park: ParkWaitTimesPark; icon: string | undefined; tick: number; clock: MarqueeClock } = $props();

  /** Composition, not configuration (./README.md § The card, top to bottom). */
  const HELD_COUNT = 3;
  const TOUR_SIZE = 2;

  /** A full card's rows, not this park's. */
  const SKELETON_LEADERBOARD_ROWS = Array.from({ length: HELD_COUNT }, (_unused, index) => index);
  const SKELETON_TOUR_ROWS = Array.from({ length: TOUR_SIZE }, (_unused, index) => index);

  const rides = $derived(park.rides ?? []);
  const held = $derived(heldRides(rides, HELD_COUNT));
  const noOpenRides = $derived(ridesAreClosed(rides));
  const closed = $derived(park.available && noOpenRides);
  const remaining = $derived(remainingRides(rides, held));
  const pageCount = $derived(pageCountOf(remaining.length, TOUR_SIZE));

  /** Modulo `pageCount`, so a payload that shrinks the pool between ticks cannot point past its
      end. */
  const page = $derived(tick % pageCount);
  const shown = $derived(pageSlice(remaining, page, TOUR_SIZE));
  const tourSlots = $derived(tourSlotsOf(shown, TOUR_SIZE));
</script>

<!-- Destructured: a plain snippet parameter compiles to a default the coverage check counts and nothing reaches. -->
{#snippet rideRow({ ride }: { ride: ParkWaitTimesRide | null })}
  <span class="ride-name" data-pwt-ride-name>
    <span
      class="ride-name-text"
      /* SRS071<!-- The park-wait-times module brings the hidden part of a ride name into view --> */
      {@attach fromAction(clock.marquee, () => ride?.name ?? '')}
    >
      {ride?.name ?? '\u00a0'}
    </span>
  </span>
  {const wait = $derived(waitSlot(ride))}
  <span
    class={['wait', { 'tabular-figures': wait.kind === 'minutes', state: wait.kind === 'state' }]}
    data-pwt-wait
    data-pwt-wait-kind={wait.kind}
  >
    {wait.text}
  </span>
{/snippet}

{#snippet fullCardSkeleton()}
  <ol class="leaderboard skeleton" aria-hidden="true">
    {#each SKELETON_LEADERBOARD_ROWS as index (index)}
      <li class="row"><span class="ride-name">&nbsp;</span></li>
    {/each}
  </ol>
  <div class="more skeleton" aria-hidden="true">
    <div class="more-divider"></div>
    <ol class="tour">
      {#each SKELETON_TOUR_ROWS as index (index)}
        <li class="row"><span class="ride-name">&nbsp;</span></li>
      {/each}
    </ol>
    <ProgressBar count={1} current={0} />
  </div>
{/snippet}

{#snippet closedIcon()}
  <!-- eslint-disable-next-line svelte/no-at-html-tags -- a bundled .svg imported as a raw string, not input -->
  <span data-pwt-icon>{@html icon}</span>
{/snippet}

<!-- The cast: svelte-check types a snippet declared here from its own copy of `Snippet`, as in Card.mock.svelte. -->
<li data-pwt-card data-pwt-park={park.name}>
  <Card status={closed ? 'Closed' : undefined} icon={(icon ? closedIcon : undefined) as Snippet | undefined}>
    {#snippet header()}
      <div class="identity">
        {#if icon}
          <!-- eslint-disable-next-line svelte/no-at-html-tags -- a bundled .svg imported as a raw string, not input -->
          <span class="icon" data-pwt-icon aria-hidden="true">{@html icon}</span>
        {/if}
        <span class="name section-label">{park.name}</span>
      </div>
      {#if park.hours}
        <span class="hours" data-pwt-hours>{hoursText(park.hours)}</span>
      {/if}
    {/snippet}

    {#if !park.available}
      <div class="full-frame">
        {@render fullCardSkeleton()}
        <p class="unavailable" data-pwt-unavailable>{park.message}</p>
      </div>
    {:else if noOpenRides}
      {@render fullCardSkeleton()}
    {:else}
      <ol class="leaderboard" data-pwt-leaderboard>
        {#each held as ride, index (index)}
          <li class="row" data-pwt-leaderboard-row>
            {@render rideRow({ ride })}
          </li>
        {/each}
      </ol>

      {#if remaining.length > 0}
        <div class="more" data-pwt-more-waits>
          <div class="more-divider" data-pwt-more-divider aria-hidden="true"></div>
          <ol class="tour">
            {#each tourSlots as ride, index (index)}
              <li class="row" data-pwt-tour-row aria-hidden={ride ? undefined : 'true'}>
                {@render rideRow({ ride })}
              </li>
            {/each}
          </ol>
          <ProgressBar count={pageCount} current={page} />
        </div>
      {/if}
    {/if}
  </Card>
</li>

<style>
  .unavailable {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    margin: 0;
    font-size: var(--type-section-header);
    font-weight: var(--type-section-header-weight);
  }

  .full-frame {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: inherit;
  }

  .skeleton {
    visibility: hidden;
  }

  .identity {
    display: flex;
    align-items: baseline;
    gap: var(--space-xs);
  }

  .icon {
    display: inline-flex;
    align-items: center;
    width: var(--type-body);
    height: var(--type-body);
    color: var(--emission-content);
  }

  .icon :global(svg) {
    width: 100%;
    height: 100%;
  }

  .name {
    font-size: var(--type-body);
    /* ./README.md § Type and spacing */
    font-weight: var(--type-section-header-weight);
    white-space: nowrap;
  }

  .hours {
    font-size: var(--type-section-header);
    /* ./README.md § Header — icon, park, hours */
    font-weight: var(--type-body-weight);
    white-space: nowrap;
  }

  .leaderboard,
  .tour {
    display: flex;
    flex-direction: column;
    gap: var(--space-sm);
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .tour {
    gap: var(--space-sm);
  }

  .row {
    display: flex;
    align-items: baseline;
    gap: var(--space-sm);
    font-size: var(--type-section-header);
    /* ./README.md § Type and spacing */
    font-weight: var(--type-body-weight);
  }

  .ride-name {
    /* Clips the name and is the scroll container the marquee clock moves; `.wait` opts back to
       `right`. */
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
  }

  .ride-name-text {
    display: inline-block;
    white-space: nowrap;
  }

  .wait {
    /* Wide enough for a caption-step "REFURB"; sized off the caption token so a figure and a state
       share one width (SRS058<!-- The park-wait-times module keeps each park's longest current waits
       in view -->, SRS061<!-- The park-wait-times module draws a wait as the time or the
       not-operating state it is handed -->). */
    flex: 0 0 auto;
    min-width: calc(var(--type-caption) * 4.75);
    text-align: right;
    font-weight: 700;
    white-space: nowrap;
  }

  /* ./README.md § The wait slot — a number, or a state */
  .wait.state {
    font-size: var(--type-caption);
    font-weight: var(--type-caption-weight);
    text-transform: uppercase;
    letter-spacing: var(--type-section-header-tracking);
  }

  .more {
    display: flex;
    flex-direction: column;
    /* ./README.md § Type and spacing */
    gap: var(--space-sm);
  }

  .more-divider {
    /* ./README.md § More waits — the rotation */
    border-bottom: var(--divider-stroke-width) solid var(--emission-stroke);
  }
</style>
