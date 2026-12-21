import { afterEach, describe, expect, it, vi } from 'vitest';

import Camping from '../modules/camping/Camping.svelte';
import Clock from '../modules/clock/Clock.svelte';
import Crafting from '../modules/crafting/Crafting.svelte';
import ParkWaitTimes from '../modules/park_wait_times/ParkWaitTimes.svelte';
import Weather from '../modules/weather/Weather.svelte';
import { modules } from './modules';

/** The JSON body `read` posts, with the fetch mocked to answer `{}`. */
async function postedBody(read: () => Promise<unknown>): Promise<unknown> {
  let body: unknown;
  vi.stubGlobal('fetch', (_input: RequestInfo | URL, init?: RequestInit) => {
    body = init?.body ? JSON.parse(String(init.body)) : undefined;
    return Promise.resolve(new Response('{}', { status: 200 }));
  });
  await read().catch(() => undefined);
  return body;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the module registry', () => {
  it('registers the clock with no reading of its own', () => {
    expect(modules.clock.component).toBe(Clock);
    expect(modules.clock.read).toBeUndefined();
  });

  it('registers weather, read on the cadence its requirements set', () => {
    expect(modules.weather.component).toBe(Weather);
    expect(modules.weather.readIntervalMs).toBe(5 * 60 * 1000);
  });

  it('reads weather by the point its placement names, and nothing else of it', async () => {
    const body = await postedBody(() => modules.weather.read!({ location: { lat: 42.36, lon: -71.06 } }));

    expect(body).toEqual({ lat: 42.36, lon: -71.06 });
  });

  it('registers camping, read every five minutes', () => {
    expect(modules.camping.component, 'camping draws with its own component').toBe(Camping);
    expect(modules.camping.readIntervalMs, 'camping is read every five minutes').toBe(5 * 60 * 1000);
  });

  it('registers crafting, read every five minutes', () => {
    expect(modules.crafting.component, 'crafting draws with its own component').toBe(Crafting);
    expect(modules.crafting.readIntervalMs, 'crafting is read every five minutes').toBe(5 * 60 * 1000);
  });

  it('registers park-wait-times, read on the cadence its requirements set', () => {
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
});
