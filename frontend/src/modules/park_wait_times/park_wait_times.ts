import type { Component } from 'svelte';

import { ParkWaitTimesState, type ParkWaitTimesRide } from '../../lib/boundary/client';

import castle from './icons/castle.svelte';
import clapperboard from './icons/clapperboard.svelte';
import coaster from './icons/coaster.svelte';
import globe from './icons/globe.svelte';
import sorcererHat from './icons/sorcerer-hat.svelte';
import tree from './icons/tree.svelte';

/** The park's numeric-wait rides worst first, longest wait leading
    (SRS058<!-- The park-wait-times module keeps each park's longest current waits in view -->). The
    one source `heldRides` and `noOpenRides` both derive from, so they cannot disagree. */
export function ranked(rides: ParkWaitTimesRide[]): ParkWaitTimesRide[] {
  return rides
    .filter(
      (ride): ride is ParkWaitTimesRide & { waitMinutes: number } =>
        ride.state === ParkWaitTimesState.Operating && ride.waitMinutes !== null,
    )
    .sort((a, b) => b.waitMinutes - a.waitMinutes);
}

/** The leaderboard: the `count` longest numeric waits
    (SRS058<!-- The park-wait-times module keeps each park's longest current waits in view -->). */
export function heldRides(rides: ParkWaitTimesRide[], count: number): ParkWaitTimesRide[] {
  return ranked(rides).slice(0, count);
}

/** No ride reporting a length of time draws the park as Closed; distinct from an unavailable park,
    a failed reading — this is a successful one that found nothing open. */
export function noOpenRides(rides: ParkWaitTimesRide[]): boolean {
  return ranked(rides).length === 0;
}

/** Everything the leaderboard does not hold, in the source's own order — the tour reaches all of it
    rather than reordering it around the leaderboard's ranking
    (SRS059<!-- The park-wait-times module tours the remaining rides on an interval its configuration
    sets -->). */
export function remainingRides(rides: ParkWaitTimesRide[], held: ParkWaitTimesRide[]): ParkWaitTimesRide[] {
  const heldSet = new Set(held);
  return rides.filter((ride) => !heldSet.has(ride));
}

/** How many tour pages the remainder fills, at `tourSize` per page — never fewer than one, so an
    empty remainder still reads modulo a page count rather than dividing by zero. */
export function pageCount(remainingLength: number, tourSize: number): number {
  return Math.max(1, Math.ceil(remainingLength / tourSize));
}

/** The remainder rides one tour page shows: `tourSize` of them from `page`'s offset. */
export function pageSlice(remaining: ParkWaitTimesRide[], page: number, tourSize: number): ParkWaitTimesRide[] {
  return remaining.slice(page * tourSize, page * tourSize + tourSize);
}

/** A page's rides in `tourSize` fixed slots, `null` for each a short last page is missing, so the
    footer beneath does not move up. */
export function tourSlots(shown: ParkWaitTimesRide[], tourSize: number): Array<ParkWaitTimesRide | null> {
  return Array.from({ length: tourSize }, (_unused, index) => shown[index] ?? null);
}

/** The kind and text of a ride's wait slot: minutes while the ride operates, its state otherwise,
    nothing for a blank slot. */
export function waitSlot(ride: ParkWaitTimesRide | null): { kind: 'minutes' | 'state' | undefined; text: string } {
  if (ride === null) return { kind: undefined, text: '' };
  if (ride.state === ParkWaitTimesState.Operating) return { kind: 'minutes', text: ride.waitMinutes?.toString() ?? '' };
  return { kind: 'state', text: ride.state };
}

/** The `HH:MM` a header draws off a timestamp's own local clock, dropped straight from the string
    rather than re-read against the host's zone; an unparseable value is shown whole. */
export function clockTime(iso: string): string {
  const match = /T(\d{2}):(\d{2})/.exec(iso);
  return match ? match.slice(1, 3).join(':') : iso;
}

/** The hours line's text a header draws: each park's open–close on its own local clock. */
export function hoursText(hours: { open: string; close: string }): string {
  return `${clockTime(hours.open)}–${clockTime(hours.close)}`;
}

/** One card's header measured off the rendered page, in px: its identity block, its hours (null
    where the park draws none), the gap between them, and the card's own horizontal padding and
    border. The reading is the browser's; the width arithmetic below is pure. */
export interface CardHeaderMeasure {
  identityWidth: number;
  hoursWidth: number | null;
  gap: number;
  chrome: number;
}

/** One card's own border-box width from its measured header: the identity, plus the gap and hours
    where it has them, plus the card's padding and border. */
function cardWidth({ identityWidth, hoursWidth, gap, chrome }: CardHeaderMeasure): number {
  return identityWidth + (hoursWidth === null ? 0 : gap + hoursWidth) + chrome;
}

/** The one width every card and grid column takes: the widest card across the roster, rounded up so
    a fractional measurement never clips the header it was taken from (SRS058<!-- The park-wait-times
    module keeps each park's longest current waits in view -->). Zero for an empty roster — there is
    then no card to size. */
export function uniformCardWidth(measures: CardHeaderMeasure[]): number {
  if (measures.length === 0) return 0;
  return Math.ceil(Math.max(...measures.map((measure) => cardWidth(measure))));
}

/** This module's icon set — the six parks it ships an icon for, keyed by each park's own pretty name
    — the one identity the boundary carries (boundary/openapi.yaml's ParkWaitTimesPark.name) — so a
    known park resolves to one of these keys regardless of the upstream identifier behind it (the
    park-wait-times UI design spec § The park icon set). Best-effort: this set is the
    frontend's own, with no shared source to gate it against the backend, so a park the module has no
    key for simply gets the name-only fallback. */
const ICONS = new Map<string, Component>([
  ['Magic Kingdom', castle],
  ['Epcot', globe],
  ['Hollywood Studios', sorcererHat],
  ['Animal Kingdom', tree],
  ['Universal Studios', clapperboard],
  ['Islands of Adventure', coaster],
]);

/** The park's glyph, or undefined for a park the module has none for — the spec's name-only
    fallback (the park-wait-times UI design spec § The park icon set). */
export function iconFor(name: string): Component | undefined {
  return ICONS.get(name);
}
