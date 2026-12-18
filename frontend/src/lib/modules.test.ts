import { afterEach, describe, expect, it, vi } from 'vitest';

import Clock from '../modules/clock/Clock.svelte';
import ParkWaitTimes from '../modules/park_wait_times/ParkWaitTimes.svelte';
import Weather from '../modules/weather/Weather.svelte';
import { modules } from './modules';

/** Every JSON body `read` posts, in order, with the fetch stubbed to answer `{}`. */
async function postedBodies(read: () => Promise<unknown>): Promise<unknown[]> {
  const bodies: unknown[] = [];
  vi.stubGlobal('fetch', (_input: RequestInfo | URL, init?: RequestInit) => {
    bodies.push(init?.body ? JSON.parse(String(init.body)) : undefined);
    return Promise.resolve(new Response('{}', { status: 200 }));
  });
  await read().catch(() => undefined);
  return bodies;
}

/** The last JSON body `read` posts. */
async function postedBody(read: () => Promise<unknown>): Promise<unknown> {
  return (await postedBodies(read)).at(-1);
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the module registry', () => {
  it('registers the clock with no reading of its own', () => {
    expect(modules.clock.component).toBe(Clock);
    expect(modules.clock.read).toBeUndefined();
  });

  it('registers weather, read on the cadence SRS046/SRS047 set', () => {
    expect(modules.weather.component).toBe(Weather);
    expect(modules.weather.readIntervalMs).toBe(5 * 60 * 1000);
  });

  it('reads weather by the point its placement names, and nothing else of it', async () => {
    const body = await postedBody(() => modules.weather.read!({ location: { lat: 42.36, lon: -71.06 } }));

    expect(body).toEqual({ lat: 42.36, lon: -71.06 });
  });

  it('registers park-wait-times, read on the cadence SRS062/SRS063 set', () => {
    expect(modules.park_wait_times.component).toBe(ParkWaitTimes);
    expect(modules.park_wait_times.readIntervalMs).toBe(5 * 60 * 1000);
  });

  // `read`'s own two fields under this module's control — `useDefaultBlacklist`, renamed from
  // the config's own `use_default_blacklist` (config/schema.json's own spelling), and `blacklist`,
  // forwarded unrenamed — are otherwise untested: `parks` and `blacklist` are both `string[]`, so a
  // swap between them compiles clean, and either field silently failing to forward would still
  // leave the backend's own default (`useDefaultBlacklist` nil-as-true, route.go's own
  // `blacklistToggle`) reading as correct while an operator's `use_default_blacklist: false` and
  // their own blacklist entries were dropped without an error anywhere.
  it('reads park-wait-times by the parks, blacklist toggle and blacklist its placement names, correctly renamed and not swapped', async () => {
    const body = await postedBody(() => modules.park_wait_times.read!({
      parks: ['Magic Kingdom', 'Epcot'],
      columns: 2,
      rows: 1,
      use_default_blacklist: false,
      blacklist: ['Cinderella Castle'],
    }));

    expect(body).toEqual({
      parks: ['Magic Kingdom', 'Epcot'],
      useDefaultBlacklist: false,
      blacklist: ['Cinderella Castle'],
    });
  });

  // Each craft's count and window are the places asked of it, and three crafts hold the same two
  // numeric fields: a swap between them compiles clean, so each takes a distinct value.
  it('TST096: asks for each craft’s places by its own count and window, and for no other', async () => {
    vi.stubGlobal('document', {
      fonts: { ready: Promise.resolve() },
      querySelector: () => ({ getBoundingClientRect: () => ({ width: 300.5, height: 200.5 }) }),
    });
    vi.stubGlobal('devicePixelRatio', 1);

    const bodies = await postedBodies(() => modules.crafting.read!({
      rotation_interval_seconds: 11,
      knitting: { count: 1, from_newest: 2 },
      sewing: { count: 3, from_newest: 4 },
      quilting: { count: 5, from_newest: 6 },
    }));

    expect(bodies).toEqual([
      { craft: 'knitting', position: 1, fromNewest: 2, width: 300, height: 200 },
      { craft: 'sewing', position: 1, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 1, fromNewest: 6, width: 300, height: 200 },
      { craft: 'sewing', position: 2, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 2, fromNewest: 6, width: 300, height: 200 },
      { craft: 'sewing', position: 3, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 3, fromNewest: 6, width: 300, height: 200 },
      { craft: 'quilting', position: 4, fromNewest: 6, width: 300, height: 200 },
      { craft: 'quilting', position: 5, fromNewest: 6, width: 300, height: 200 },
    ]);
  });
});
