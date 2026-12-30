import type { Component } from 'svelte';

import type { ModuleOptions, ParkWaitTimesOptions, WeatherOptions } from '../config/types';
import Camping from '../modules/camping/Camping.svelte';
import { readCamping } from '../modules/camping/camping';
import Clock from '../modules/clock/Clock.svelte';
import Crafting from '../modules/crafting/Crafting.svelte';
import { readCrafting } from '../modules/crafting/crafting';
import ParkWaitTimes from '../modules/park_wait_times/ParkWaitTimes.svelte';
import Weather from '../modules/weather/Weather.svelte';
import { postApiParkWaitTimes, postApiWeather } from './boundary/client';
import type { ModuleAnswer, Payload } from './payload';

/**
 * What every module's component is handed
 * (docs/contracts/module-contract.md § The six parts, part 1), held to one type across the whole
 * registry (`Record<string, ModuleEntry>`) rather than each module's own prop type. A module
 * narrows `config` (and `payload`, where it has one) to its own type via a cast — safe because
 * config validation already ran by the time this does (ADR 0007 rev 2).
 */
export interface CommonProps {
  reachable: boolean;
  config: ModuleOptions;
  payload?: Payload<unknown>;
}

/**
 * One registered module: what draws it, and — where it is fed by the backend — how its payload is
 * read and how often. A module with no `read` is a local one: it renders from something already
 * present, needs no cadence, and the shell fetches nothing for it.
 */
export interface ModuleEntry {
  readonly component: Component<CommonProps>;
  readonly read?: (config: ModuleOptions, options?: RequestInit) => Promise<ModuleAnswer>;
  readonly readIntervalMs?: number;
}

/**
 * Every module the page can render, by the name a configuration places into a region. An entry here
 * is what registers one for rendering; a configuration naming no entry renders that region's own
 * unknown-module state rather than nothing. A module's configuration section is named separately, in
 * the schema, so removing a module means removing both.
 *
 * This is the one file in the shared frontend that names a module
 * (docs/contracts/module-contract.md § Dependency direction). The reading is bound here rather than
 * in the module so that the component stays fed by its props alone (part 1); what does the reading
 * is the client generated from the boundary schema, so no request is written by hand
 * (ADR 0008 rev 9).
 */
export const modules: Record<string, ModuleEntry> = {
  clock: { component: Clock },
  weather: {
    component: Weather,
    /**
     * The narrowing is what validation already guarantees rather than an assumption: the schema
     * requires a weather placement to carry its location, and the configuration has been through
     * that schema before any of this runs. The two names are taken off it and handed over one at a
     * time, so the request body carries the point and nothing else the placement holds.
     */
    read: (config, options) => {
      const { lat, lon } = (config as WeatherOptions).location;
      return postApiWeather({ lat, lon }, options);
    },
    // How often the module is re-read, which is where
    // SRS046<!-- The weather a viewer sees is no more than fifteen minutes behind its source -->'s and
    // SRS047<!-- The weather module asks an answering source at most four times an hour for a location -->'s
    // figures are met.
    readIntervalMs: 5 * 60 * 1000,
  },
  park_wait_times: {
    component: ParkWaitTimes,
    /**
     * The narrowing is what validation already guarantees: the schema requires a placement to
     * name its parks, so the whole list is handed over in one request body rather than one call
     * per park (the module reads several parks per answer, unlike weather's one point).
     */
    read: (config, options) => {
      const { parks, use_default_blacklist, blacklist } = config as ParkWaitTimesOptions;
      return postApiParkWaitTimes(
        {
          parks,
          ...(use_default_blacklist === undefined ? {} : { useDefaultBlacklist: use_default_blacklist }),
          ...(blacklist === undefined ? {} : { blacklist }),
        },
        options,
      );
    },
    // How often the module is re-read, which is where
    // SRS062<!-- The wait a viewer sees is no more than five minutes behind its source -->'s and
    // SRS063<!-- The park-wait-times module asks an answering source at most once every five
    // minutes for a park -->'s figures are met.
    readIntervalMs: 5 * 60 * 1000,
  },
  crafting: {
    component: Crafting,
    // The reading is each of its cards in turn, in modules/crafting/crafting.ts.
    read: readCrafting,
    // How often the module is re-read; the backend holds each card for
    // SRS076<!-- The crafting module shows each craft a settled sample of different projects from its window's newest,
    // each with its own title and photo, until its box changes or its reselection at twenty-four hours -->'s
    // hold (docs/contracts/module-contract.md § Cadence and TTL are chosen together).
    readIntervalMs: 5 * 60 * 1000,
  },
  camping: {
    component: Camping,
    // The reading is each of its campgrounds in turn, in modules/camping/camping.ts.
    read: readCamping,
    // How often the module is re-read (docs/contracts/module-contract.md § Cadence and TTL are chosen together).
    readIntervalMs: 5 * 60 * 1000,
  },
};
