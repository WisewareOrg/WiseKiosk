import { afterEach, describe, expect, it, vi } from 'vitest';

import Camping from '../modules/camping/Camping.svelte';
import Clock from '../modules/clock/Clock.svelte';
import Crafting from '../modules/crafting/Crafting.svelte';
import ParkWaitTimes from '../modules/park_wait_times/ParkWaitTimes.svelte';
import Weather from '../modules/weather/Weather.svelte';
import { modules, type ModuleEntry } from './modules';

/** The JSON body `read` posts, with the fetch mocked to answer `{}`. */
async function postedBody(read: () => Promise<unknown>): Promise<unknown> {
  let body: unknown;
  vi.stubGlobal('fetch', (_input: RequestInfo | URL, init?: RequestInit) => {
    body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined;
    return Promise.resolve(new Response('{}', { status: 200 }));
  });
  await read().catch(() => undefined);
  return body;
}

/** The registered module `name`; a name nothing registers fails the test. */
function registered(name: string): ModuleEntry {
  const entry = modules[name];
  if (!entry) throw new Error(`no module is registered as ${name}`);
  return entry;
}

/** The reading of the registered module `name`; a module with none fails the test. */
function readingOf(name: string): NonNullable<ModuleEntry['read']> {
  const read = registered(name).read;
  if (!read) throw new Error(`module ${name} has no reading`);
  return read;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('the module registry', () => {
  it('registers the clock with no reading of its own', () => {
    expect(registered('clock').component).toBe(Clock);
    expect(registered('clock').read).toBeUndefined();
  });

  it('registers weather, read on the cadence its requirements set', () => {
    expect(registered('weather').component).toBe(Weather);
    expect(registered('weather').readIntervalMs).toBe(5 * 60 * 1000);
  });

  it('reads weather by the point its placement names, and nothing else of it', async () => {
    const body = await postedBody(() => readingOf('weather')({ location: { lat: 42.36, lon: -71.06 } }));

    expect(body).toEqual({ lat: 42.36, lon: -71.06 });
  });

  it('registers camping, read every five minutes', () => {
    expect(registered('camping').component, 'camping draws with its own component').toBe(Camping);
    expect(registered('camping').readIntervalMs, 'camping is read every five minutes').toBe(5 * 60 * 1000);
  });

  it('registers crafting, read every five minutes', () => {
    expect(registered('crafting').component, 'crafting draws with its own component').toBe(Crafting);
    expect(registered('crafting').readIntervalMs, 'crafting is read every five minutes').toBe(5 * 60 * 1000);
  });

  it('registers park-wait-times, read on the cadence its requirements set', () => {
    expect(registered('park_wait_times').component).toBe(ParkWaitTimes);
    expect(registered('park_wait_times').readIntervalMs).toBe(5 * 60 * 1000);
  });

  // `read`'s own two fields under this module's control — `useDefaultBlacklist`, renamed from
  // the config's own `use_default_blacklist` (config/schema.json's own spelling), and `blacklist`,
  // forwarded unrenamed — are otherwise untested: `parks` and `blacklist` are both `string[]`, so a
  // swap between them compiles clean, and either field silently failing to forward would still
  // leave the backend's own default (`useDefaultBlacklist` nil-as-true, route.go's own
  // `blacklistToggle`) reading as correct while an operator's `use_default_blacklist: false` and
  // their own blacklist entries were dropped without an error anywhere.
  it(
    'reads park-wait-times by the parks, blacklist toggle and blacklist ' +
      'its placement names, correctly renamed and not swapped',
    async () => {
      const body = await postedBody(() =>
        readingOf('park_wait_times')({
          parks: ['Magic Kingdom', 'Epcot'],
          columns: 2,
          rows: 1,
          use_default_blacklist: false,
          blacklist: ['Cinderella Castle'],
        }),
      );

      expect(body).toEqual({
        parks: ['Magic Kingdom', 'Epcot'],
        useDefaultBlacklist: false,
        blacklist: ['Cinderella Castle'],
      });
    },
  );

  it(
    'reads park-wait-times by the parks alone when its placement names no ' +
      'toggle or blacklist, leaving the backend its defaults',
    async () => {
      const body = await postedBody(() => readingOf('park_wait_times')({ parks: ['Epcot'], columns: 1, rows: 1 }));

      expect(body).toEqual({ parks: ['Epcot'] });
    },
  );
});
