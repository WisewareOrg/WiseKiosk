import { SvelteMap } from 'svelte/reactivity';

import type { ModuleOptions } from '../../config/types';
import { REQUEST_TIMEOUT_MS } from '../liveness';

/** The box a photo is drawn in, in device pixels. */
export interface Box {
  readonly width: number;
  readonly height: number;
}

/** What one ask came to, as the module's `fetch` reports it, or 'unread' (a throw: not answered). */
export type Place<Card, Failure> =
  | { readonly kind: 'card'; readonly card: Card }
  | { readonly kind: 'none' }
  | { readonly kind: 'failed'; readonly failure: Failure }
  | { readonly kind: 'unread' };

/** A place with no card: the cause that wording is keyed by. */
export type Cause = Exclude<Place<never, never>['kind'], 'card'>;

/** What a reading draws from: its entries, in rotation order. */
export interface Entries<Entry> {
  readonly entries: readonly Entry[];
}

/** What the read hands the host: the reading the component draws, or the route's failure. */
export type Reading<Entry, Failure> = { readonly status: 200; readonly data: Entries<Entry> } | Failure;

/** What a module gives the place reader: its asks, its request, and how a card is released and its entries made. */
export interface PlaceSpec<Ask, Card, Entry, Failure> {
  /** Each ask carries what its request needs. */
  asks(config: ModuleOptions): readonly Ask[];
  /** One request; a throw is the place's 'unread'. Must release anything it made if it throws. */
  fetch(ask: Ask, box: Box, signal: AbortSignal): Promise<Exclude<Place<Card, Failure>, { kind: 'unread' }>>;
  release(card: Card): void;
  /** The entries in rotation order over what each place has answered. Owns the failure wording, keyed by Cause. */
  entries(places: ReadonlyMap<number, Place<Card, Failure>>, asks: readonly Ask[]): readonly Entry[];
}

/**
 * The place reader a mood board reads through: each place asked for in turn, one request at a time,
 * each with the framework's read time to itself, at the box the page draws its photo in. The reading
 * handed over is one object whose entries follow the places as they answer, so a card is drawn the
 * moment it arrives. A read begun while a pass runs joins it.
 */
export function createPlaceReader<Ask, Card, Entry, Failure>(
  spec: PlaceSpec<Ask, Card, Entry, Failure>,
): {
  read: (config: ModuleOptions) => Promise<Reading<Entry, Failure>>;
  photoBox: (node: HTMLElement, config: ModuleOptions) => { destroy: () => void };
} {
  interface Placement {
    asks: readonly Ask[];
    latest: SvelteMap<number, Place<Card, Failure>>;
    reading: { readonly status: 200; readonly data: Entries<Entry> };
    running?: Promise<Reading<Entry, Failure>> | undefined;
    abort?: AbortController | undefined;
    element?: HTMLElement | undefined;
  }
  const placements = new WeakMap<ModuleOptions, Placement>();

  const placementOf = (config: ModuleOptions): Placement => {
    let placement = placements.get(config);
    if (!placement) {
      const asks = spec.asks(config);
      const latest = new SvelteMap<number, Place<Card, Failure>>();
      const data: Entries<Entry> = {
        get entries() {
          return spec.entries(latest, asks);
        },
      };
      Object.setPrototypeOf(data, null); // not a plain object, so the host's $state keeps it unproxied
      placement = { asks, latest, reading: { status: 200, data } };
      placements.set(config, placement);
    }
    return placement;
  };

  /** The box the placement's photo element is drawn in, once the fonts are in. */
  const measure = async (placement: Placement, pass: AbortController): Promise<Box> => {
    await document.fonts.ready;
    if (pass.signal.aborted) throw new Error('the placement stood down');
    if (!placement.element) throw new Error('no element is registered to measure');
    const rect = placement.element.getBoundingClientRect();
    return {
      width: Math.floor(rect.width * devicePixelRatio),
      height: Math.floor(rect.height * devicePixelRatio),
    };
  };

  /** What one ask came to; a card that lands once the pass has stood down is released, and the pass ends. */
  const answerOf = async (ask: Ask, box: Box, pass: AbortController): Promise<Place<Card, Failure>> => {
    let answered: Place<Card, Failure>;
    try {
      answered = await spec.fetch(ask, box, AbortSignal.any([pass.signal, AbortSignal.timeout(REQUEST_TIMEOUT_MS)]));
    } catch {
      answered = { kind: 'unread' };
    }
    if (pass.signal.aborted) {
      if (answered.kind === 'card') spec.release(answered.card);
      throw new Error('the placement stood down');
    }
    return answered;
  };

  const read = (config: ModuleOptions): Promise<Reading<Entry, Failure>> => {
    const placement = placementOf(config);
    if (placement.running) return placement.running;

    const { asks, latest, reading } = placement;
    const { promise, resolve, reject } = Promise.withResolvers<Reading<Entry, Failure>>();
    const pass = new AbortController();
    placement.running = promise;
    placement.abort = pass;
    const thisPlacement = placement;
    void (async () => {
      const box = await measure(thisPlacement, pass);

      let firstFailed: Extract<Place<Card, Failure>, { kind: 'failed' }> | undefined;
      let cameBack = false;
      for (const [place, ask] of asks.entries()) {
        const answered = await answerOf(ask, box, pass);
        if (answered.kind === 'failed') firstFailed ??= answered;
        if (answered.kind === 'card' || answered.kind === 'none') cameBack = true;
        const replaced = latest.get(place);
        latest.set(place, answered);
        if (replaced?.kind === 'card') spec.release(replaced.card);
        if (reading.data.entries.length > 0 && cameBack) resolve(reading);
      }

      if (cameBack) resolve(reading);
      else if (firstFailed) resolve(firstFailed.failure);
      else reject(new Error('no card request was answered'));
    })()
      .catch(reject)
      .finally(() => {
        if (thisPlacement.running === promise) {
          thisPlacement.running = undefined;
          thisPlacement.abort = undefined;
        }
      });
    return promise;
  };

  /**
   * Gives the reader the box its photo is drawn in, and takes it back with the element: when the
   * element goes, the pass stops, and the photos the reader holds are released and dropped.
   */
  const photoBox = (node: HTMLElement, config: ModuleOptions): { destroy: () => void } => {
    const placement = placementOf(config);
    placement.element = node;
    return {
      destroy() {
        placement.abort?.abort();
        placement.running = undefined;
        placement.abort = undefined;
        for (const held of placement.latest.values()) if (held.kind === 'card') spec.release(held.card);
        placement.latest.clear();
        placement.element = undefined;
      },
    };
  };

  return { read, photoBox };
}

/** A payload's photos as object URLs; if one cannot be made, the ones already made are revoked and the error rethrown. */
export function objectUrls(photos: readonly string[], mediaType: string): string[] {
  const urls: string[] = [];
  try {
    for (const photo of photos) {
      urls.push(
        URL.createObjectURL(
          new Blob([Uint8Array.from(atob(photo), (character) => character.charCodeAt(0))], {
            type: mediaType,
          }),
        ),
      );
    }
  } catch (error) {
    for (const url of urls) URL.revokeObjectURL(url);
    throw error;
  }
  return urls;
}
