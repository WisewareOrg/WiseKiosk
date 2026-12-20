import { createServer, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

import type { Page, Request } from '@playwright/test';

import { LIVENESS_INTERVAL_MS, LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';
import {
  advanceHostClock,
  asksBeyondTheShell,
  channelsBeyondTheTier,
  expect,
  holdHostClock,
  render,
  type Fixture,
  type Traffic,
} from './harness';

/** The module a rig function addresses: its root and its title carry `data-<module>` attributes. */
export type Surface = { module: string };

/** The host time the rotation specs hold the clock at. */
export const HOST_TIME = new Date('2026-08-31T14:00:00Z');

/** The pixel a photo's bytes carry, told apart by position. */
export function pixelAt(position: number): [number, number, number] {
  return [(position * 53) % 256, (position * 97 + 40) % 256, (position * 31 + 90) % 256];
}

/** A 1×1 BMP whose one pixel is `pixelAt(position)`: the page types it by the card's media type, and the browser decodes it by its bytes. */
export function bmpAt(position: number): Buffer {
  const [red, green, blue] = pixelAt(position);
  const file = Buffer.alloc(58);
  file.write('BM');
  [[2, 58], [10, 54], [14, 40], [18, 1], [22, 1]].forEach(([at, value]) => file.writeUInt32LE(value, at));
  [[26, 1], [28, 24]].forEach(([at, value]) => file.writeUInt16LE(value, at));
  file.set([blue, green, red], 54);
  return file;
}

/** The fixture placing the module in a region with its options. */
export function placed(surface: Surface, options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: surface.module, options }] };
}

/** The replies a spec holds back: `hold(at)` holds the next reply to place `at` until the returned release is called, and `wait(at)` is what the route awaits before it answers. */
export function heldReplies() {
  const held = new Map<number, Promise<void>>();
  return {
    hold(at: number) {
      let release!: () => void;
      held.set(at, new Promise<void>((resolve) => (release = resolve)));
      return release;
    },
    async wait(at: number) {
      const waiting = held.get(at);
      held.delete(at);
      await waiting;
    },
  };
}

/** Holds the host clock, stages the module's route, renders the module and awaits its first title. */
export async function rotating<Rotation extends { options: Record<string, unknown> }>(
  page: Page,
  surface: Surface,
  stage: () => Promise<Rotation>,
): Promise<Rotation> {
  await holdHostClock(page, HOST_TIME);
  const rotation = await stage();
  await render(page, placed(surface, rotation.options));
  await page.locator(`[data-${surface.module}] [data-${surface.module}-title]`).first().waitFor({ state: 'attached' });
  return rotation;
}

/**
 * The one pixel the module's photo draws, or null where it has no source. A landed read replaces the
 * photo's object URL and revokes the old one, so a decode of a source that changed is repeated, at
 * most three times in all.
 */
export async function pixelShown(page: Page, surface: Surface): Promise<number[] | null> {
  return page.evaluate(async (module) => {
    const photo = document.querySelector(`[data-${module}] [data-${module}-photo]`);
    if (!(photo instanceof HTMLImageElement) || !photo.getAttribute('src')) return null;
    for (let decodes = 0; decodes < 3; decodes += 1) {
      const source = photo.getAttribute('src');
      const failure = await photo.decode().then(
        () => null,
        (error: unknown) => error,
      );
      if (photo.getAttribute('src') !== source) continue;
      if (failure) throw failure;
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = 1;
      const context = canvas.getContext('2d')!;
      context.drawImage(photo, 0, 0, 1, 1);
      return [...context.getImageData(0, 0, 1, 1).data.slice(0, 3)];
    }
    throw new Error('the photo’s source changed on each of 3 decodes');
  }, surface.module);
}

/**
 * Renders the module at `options` against a backend that answers the liveness ask and holds every
 * other ask open, lets three liveness intervals pass, and reports how the liveness asks that had
 * their whole deadline went and whether the unreachable state was ever drawn.
 */
export async function livenessWhileAsksAreHeld(page: Page, surface: Surface, options: Record<string, unknown>) {
  const held: ServerResponse[] = [];
  const asks = new Map<Request, { started: number; ended?: number; failure?: string | null }>();
  const isLiveness = (request: Request) => new URL(request.url()).pathname === '/healthz';
  page.on('request', (request) => isLiveness(request) && asks.set(request, { started: Date.now() }));
  page.on('requestfinished', (request) => {
    const ask = asks.get(request);
    if (ask) ask.ended = Date.now();
  });
  page.on('requestfailed', (request) => {
    const ask = asks.get(request);
    if (ask) ask.failure = request.failure()?.errorText ?? 'failed';
  });
  const backend = createServer((request, response) => {
    if (request.url !== '/healthz') return void held.push(response);
    response.end();
  });
  await new Promise<void>((listening) => backend.listen(0, '127.0.0.1', listening));
  page.once('close', () => {
    backend.closeAllConnections();
    backend.close();
  });
  const origin = `http://127.0.0.1:${(backend.address() as AddressInfo).port}`;
  await page.route(new RegExp(`/(healthz|api/${surface.module})$`), (route) => route.continue({ url: origin + new URL(route.request().url()).pathname }));
  await render(page, placed(surface, options), 'frame', { healthz: 'network' });
  await expect.poll(() => held.length, `${surface.module}’s asks reach the backend and are held open`).toBeGreaterThan(0);
  const watchedFrom = Date.now();

  await page.waitForTimeout(3 * LIVENESS_INTERVAL_MS);
  const watched = [...asks.values()].filter((ask) => ask.started >= watchedFrom);
  const settled = watched.filter((ask) => ask.started + LIVENESS_TIMEOUT_MS <= Date.now());
  return {
    settled: settled.map((ask) => ({ failure: ask.failure ?? null, answered: ask.ended !== undefined, took: ask.ended === undefined ? Infinity : ask.ended - ask.started })),
    unreachableDrawn: await page.locator('[data-backend-unreachable]').count(),
  };
}

/** What a module's staging hands a spec: the placement options, the requests the route has been asked, and a way to hold one place's reply. */
export interface Rotation {
  options: Record<string, unknown>;
  bodies: { width: number; height: number }[];
  /** Holds the next reply to place `at`, the read's last ask unless named, until the returned release is called. */
  heldReply(at?: number): () => void;
}

/** The framework's own markers, drawn by the host rather than the module. */
const LOADING = '[data-module-loading]';
const UNAVAILABLE = '[data-module-unavailable]';
const UNREACHABLE = '[data-backend-unreachable]';

/** The late font, so a first pass that does not wait for it measures another box. */
const LATE_FONT = /inter-latin-wght-normal.*\.woff2$/;

/**
 * The shapes every mood board's page must show, run against one module's own page: each method takes
 * the module's own staging and values, so each spec still observes its own rendering.
 */
export class MoodBoardRig {
  private now = 0;

  constructor(
    readonly page: Page,
    readonly surface: Surface,
    private readonly module: {
      /** The page's read cadence for this module, as a literal. */
      readIntervalMs: number;
      /** The turn the card shows, as a string a rotation of the module's turns can be told apart by. */
      turn(): Promise<string>;
      /** The title of the place the card shows, whichever of its turns. */
      title(): Promise<string>;
    },
  ) {}

  /** A held clock's distance from a read landing that is still wholly before it. */
  static readonly ALMOST = 10_000;
  private static readonly PAST = 1_500;

  private get root() {
    return `[data-${this.surface.module}]`;
  }

  /** Advances the held host clock to `ms` since the page rendered. */
  async advanceTo(ms: number) {
    await advanceHostClock(this.page, ms - this.now);
    this.now = ms;
  }

  /** Observes the turn shown becoming `turn`, and `why`. */
  async assertShows(turn: string, why: string) {
    await expect.poll(() => this.module.turn(), why).toBe(turn);
  }

  /** The asks beyond the shell are the module's one route, no request goes to another origin or to `offHosts`, and no channel opens. */
  assertOwnRoute(traffic: Traffic, baseURL: string | undefined, offHosts: readonly string[]) {
    expect([...new Set(asksBeyondTheShell(traffic))].sort(), 'the asks beyond the shell are the one route of the module').toEqual([`/api/${this.surface.module}`]);
    const reached = traffic.requests.map((request) => new URL(request.url)).filter((url) => url.protocol === 'http:' || url.protocol === 'https:');
    expect(reached.filter((url) => url.origin !== new URL(baseURL!).origin).map((url) => url.href), 'no request of any type goes to another origin').toEqual([]);
    expect(reached.filter((url) => offHosts.includes(url.hostname)).map((url) => url.href), 'none to the source’s hosts').toEqual([]);
    expect(channelsBeyondTheTier(traffic, baseURL), 'no channel opens').toEqual([]);
  }

  /** A changed answer is shown within one read interval, the read at the interval sends `asks` requests, and the page never reloads. */
  async assertChangedAnswer(options: { before: () => Promise<Rotation>; after: () => Promise<Rotation>; was: RegExp; becomes: RegExp; asks: number }) {
    const title = this.page.locator(`${this.root} [data-${this.surface.module}-title]`).first();
    await rotating(this.page, this.surface, options.before);
    await expect(title).toHaveText(options.was);
    await this.page.evaluate(() => {
      (window as unknown as { standing?: boolean }).standing = true;
    });
    const afterTheChange = await options.after();

    await advanceHostClock(this.page, this.module.readIntervalMs - MoodBoardRig.ALMOST);
    expect(afterTheChange.bodies, 'it had not asked again before its interval was up').toEqual([]);
    await advanceHostClock(this.page, MoodBoardRig.ALMOST);

    await expect(title, 'the changed answer is shown').toHaveText(options.becomes);
    await expect.poll(() => afterTheChange.bodies.length, `the read at the interval sends its ${options.asks} asks`).toBe(options.asks);
    expect(await this.page.evaluate(() => (window as unknown as { standing?: boolean }).standing), 'the page never reloaded').toBe(true);
  }

  /** A read left outstanding does not hold the rotation: each interval moves one turn on through `cycle`, the turns in order. */
  async assertOutstandingRead(rotation: Rotation, options: { intervalMs: number; cycle: readonly string[] }) {
    await this.advanceTo(this.module.readIntervalMs - MoodBoardRig.ALMOST);
    rotation.heldReply();
    await this.advanceTo(this.module.readIntervalMs + MoodBoardRig.PAST);
    const first = await this.module.turn();
    await this.advanceTo(this.now + options.intervalMs);
    const second = await this.module.turn();
    await this.advanceTo(this.now + options.intervalMs);
    const third = await this.module.turn();

    const at = options.cycle.indexOf(first);
    expect(at, `the turn shown after the read began, ${first}, is one of the rotation`).toBeGreaterThanOrEqual(0);
    expect([second, third], 'with the read still outstanding, each interval moves one turn on').toEqual([
      options.cycle[(at + 1) % options.cycle.length],
      options.cycle[(at + 2) % options.cycle.length],
    ]);
  }

  /**
   * A place answering before the turn shown neither moves that turn nor is shown again after it: the
   * cold rotation is at `before` showing its turn, the warm answers land at the next read, `landed`
   * shows the same turn, and the turns after it are `later`. Times are since the page rendered.
   */
  async assertEarlierPlace(options: {
    cold: () => Promise<Rotation>;
    warm: () => Promise<Rotation>;
    asks: number;
    before: [at: number, turn: string, why: string];
    landed: [at: number, turn: string];
    later: [at: number, turn: string][];
  }) {
    const cold = await rotating(this.page, this.surface, options.cold);
    await expect.poll(() => cold.bodies.length, 'the first read asked every place').toBe(options.asks);
    await this.advanceTo(options.before[0]);
    await this.assertShows(options.before[1], options.before[2]);

    const warm = await options.warm();
    await this.advanceTo(options.landed[0]);
    await expect.poll(() => warm.bodies.length, 'the next read asked every place').toBe(options.asks);

    await this.assertShows(options.landed[1], 'the place that came back before the turn shown leaves that turn as it was');
    for (const [at, turn] of options.later) {
      await this.advanceTo(at);
      await this.assertShows(turn, 'and the turns after it are the next places, not one shown again');
    }
  }

  /**
   * Each place is shown as it answers: the first never answers while others fail or have none, the
   * loading marker holds until one has come back, `second` is shown while `last` is still to answer,
   * and `last` once it does. Every place but the first and the last answers together after the first's deadline.
   */
  async assertStaggered(options: {
    stage: () => Promise<Rotation>;
    places: number;
    intervalMs: number;
    second: string;
    last: string;
  }) {
    await holdHostClock(this.page, HOST_TIME);
    const rotation = await options.stage();
    const release = Array.from({ length: options.places }, (_, at) => rotation.heldReply(at));
    await render(this.page, placed(this.surface, rotation.options));
    const loading = this.page.locator(`${this.root} ${LOADING}`);
    await expect(loading, 'loading while no place has come back').toBeVisible();

    await advanceHostClock(this.page, REQUEST_TIMEOUT_MS);
    release.slice(1, options.places - 1).forEach((released) => released());
    const seen = async (title: string) => {
      await advanceHostClock(this.page, options.intervalMs);
      return (await this.module.title()) === title;
    };

    await expect.poll(() => seen(options.second), `${options.second} is shown while ${options.last} is still to answer`).toBe(true);
    await expect(loading, 'and the loading marker is gone').toHaveCount(0);
    release[options.places - 1]();
    await expect.poll(() => seen(options.last), `${options.last} is shown once it answers`).toBe(true);
    await expect(this.page.locator(UNAVAILABLE), 'and the module is never unavailable').toHaveCount(0);
  }

  /** The loading marker is drawn, with `text` where given, while the reply to the place `holding` is held, then `then` observes what the answer drew, and the marker is gone. */
  async assertLoadingUntilAnswered(rotation: Rotation, options: { holding?: number; text?: string; then: () => Promise<void> }) {
    const release = rotation.heldReply(options.holding);
    await render(this.page, placed(this.surface, rotation.options));
    const marker = this.page.locator(`[data-region="middle_center"] ${LOADING}`);
    await expect(marker, 'the loading marker is drawn while the reply is held').toBeVisible();
    if (options.text === undefined) await expect(marker).not.toBeEmpty();
    else await expect(marker).toHaveText(options.text);

    release();

    await options.then();
    await expect(this.page.locator(LOADING), 'and the loading marker is gone').toHaveCount(0);
  }

  /** The module draws nothing while the backend is unreachable, after asking while it served. */
  async assertStandsDown(options: { serving: () => Promise<Rotation>; gone: () => Promise<Rotation> }) {
    const whileServing = await rotating(this.page, this.surface, options.serving);
    await expect(this.page.locator(this.root)).toBeVisible();
    expect(whileServing.bodies.length, 'it asked while the backend was serving').toBeGreaterThan(0);

    const whileGone = await options.gone();
    await render(this.page, placed(this.surface, whileGone.options), 'frame', { healthz: 'abort' });

    await expect(this.page.locator(UNREACHABLE)).toBeVisible({ timeout: 2 * LIVENESS_INTERVAL_MS });
    await expect(this.page.locator(this.root)).toHaveCount(0);
  }

  /** The display's liveness asks are answered in time while the module's asks, at `options`, are held open. */
  async assertLiveness(options: Record<string, unknown>) {
    const watched = await livenessWhileAsksAreHeld(this.page, this.surface, options);

    expect(watched.settled.length, 'liveness asks were made across three intervals while the module’s are held').toBeGreaterThanOrEqual(2);
    for (const ask of watched.settled) {
      expect(ask.failure, 'the ask was not cut off or refused').toBeNull();
      expect(ask.answered, 'the ask was answered').toBe(true);
      expect(ask.took, 'the ask was answered within its deadline').toBeLessThan(LIVENESS_TIMEOUT_MS);
    }
    expect(watched.unreachableDrawn, 'the display judged the backend there throughout').toBe(0);
  }

  /** Renders the module at `options` in `region` of a device-pixel-ratio-2 page whose font answers late, and returns the box its photo is drawn in. */
  async renderedWithALateFont(options: Record<string, unknown>, region: string) {
    const photo = `[data-${this.surface.module}-photo]`;
    await this.page.route(LATE_FONT, async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 1000));
      await route.continue();
    });
    await render(this.page, { edge_band: 24, modules: [{ region, module: this.surface.module, options }] });
    await expect(this.page.locator(`${this.root} ${photo}`)).toHaveAttribute('src', /^blob:/);
    return (await this.page.locator(`${this.root} ${photo}`).boundingBox())!;
  }

  /** Every request asked for the box the photo is drawn in, in device pixels of a ratio of 2, each side rounded down. */
  static assertBoxes(bodies: readonly { width: number; height: number }[], photo: { width: number; height: number }) {
    for (const body of bodies) {
      expect(body.width, `width ${body.width} against the drawn ${photo.width * 2}, rounded down to a whole pixel`).toBe(Math.floor(photo.width * 2));
      expect(body.height, `height ${body.height} against the drawn ${photo.height * 2}, rounded down to a whole pixel`).toBe(Math.floor(photo.height * 2));
    }
  }
}
