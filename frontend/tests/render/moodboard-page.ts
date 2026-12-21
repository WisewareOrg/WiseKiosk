import { createServer, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

import type { Page, Request } from '@playwright/test';

import { LIVENESS_INTERVAL_MS, LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../src/lib/liveness';
import type { ModuleAnswer } from '../../src/lib/payload';
import { advanceHostClock, expect, holdHostClock, render, serveModuleData, test } from './harness';

/** The host time the rotation specs hold the clock at. */
export const HOST_TIME = new Date('2026-08-31T14:00:00Z');

/** The pixel photo `n` carries; no two of the first 256 share one. */
export function pixelAt(n: number): [number, number, number] {
  return [(n * 53) % 256, (n * 97 + 40) % 256, (n * 31 + 90) % 256];
}

/** A 1×1 BMP whose one pixel is `pixelAt(n)`, in base64 as a payload carries it: the browser decodes it by its bytes whatever media type the card names. */
export function photoAt(n: number): string {
  const [red, green, blue] = pixelAt(n);
  const file = Buffer.alloc(58);
  file.write('BM');
  [[2, 58], [10, 54], [14, 40], [18, 1], [22, 1]].forEach(([at, value]) => file.writeUInt32LE(value, at));
  [[26, 1], [28, 24]].forEach(([at, value]) => file.writeUInt16LE(value, at));
  file.set([blue, green, red], 54);
  return file.toString('base64');
}

/** A place answered as having nothing to show. */
export const NONE: ModuleAnswer = { status: 204, data: undefined };

/** A place answered with `module`'s source failure at `status`, its cause and message as given. */
export const failed = (module: string, status = 502, message = 'down', cause = 'upstream-status'): ModuleAnswer => ({ status, data: { module, cause, message } });

/** What a module tells its page: how a staged place answers, which place a request names, and the fields its card shows beyond the shared ones. */
export interface BoardModule<Place, Fields> {
  module: string;
  /** The page's read cadence for this module, as a literal. */
  readIntervalMs: number;
  /** The placement options that ask for `places`, turning every `intervalS`. */
  options(places: readonly Place[], intervalS?: number): Record<string, unknown>;
  /** The index in `places` of the place `body` asks for. */
  placeOf(body: unknown): number;
  answer(place: Place, at: number, body: unknown): ModuleAnswer;
  /** The module's own fields of the turn shown, read in the page. */
  fields(page: Page): Promise<Fields>;
  /** The turn as a rotation is told apart by. */
  label(turn: Turn<Fields>): string;
}

/** The turn a card shows: its title, its closed status, its image elements and the photo it draws, by `pixelAt`'s `n`, and the module's own fields. */
export type Turn<Fields> = Fields & { title: string; status: string; images: number; photo: number | null };

/** One staging of the module's route: the bodies it has been asked, and a hold on one place's next reply. */
export interface Staged {
  bodies: unknown[];
  /** Holds the next reply to place `at`, the read's last place unless named, until the returned release is called. */
  hold(at?: number): () => void;
}

/** How a module is placed: its turn interval, its region, the page's edge band, and whether the page's font answers late. */
export interface Placement {
  intervalS?: number;
  region?: string;
  edgeBand?: number;
  lateFont?: boolean;
}

/** The late font, so a first pass that does not wait for it measures another box. */
const LATE_FONT = /inter-latin-wght-normal.*\.woff2$/;

/**
 * A module's mood-board page under the held host clock. The page object owns that clock: every
 * advance goes through `advanceTo`, so `now` is always the time since the page rendered. It stages
 * the module's route, reads its card, and measures the shapes every mood board shows; the test
 * that cites an item judges what it measured.
 */
export class MoodBoardPage<Place, Fields> {
  /** A held clock's distance from a read landing that is still wholly before it. */
  static readonly ALMOST = 10_000;
  /** A held clock's distance past a read landing that is wholly after it. */
  static readonly PAST = 1_500;
  private elapsed = 0;

  constructor(
    readonly page: Page,
    readonly module: BoardModule<Place, Fields>,
  ) {}

  get root() {
    return this.page.locator(`[data-module="${this.module.module}"]`);
  }

  /** The module's element marked `data-<module>-<name>`. */
  part(name: string) {
    return this.root.locator(`[data-${this.module.module}-${name}]`);
  }

  /** The time since the page rendered, on the held clock. */
  get now() {
    return this.elapsed;
  }

  /** Answers the route from `places` from now on. */
  async stage(places: readonly Place[]): Promise<Staged> {
    const held = new Map<number, Promise<void>>();
    const served = await serveModuleData(this.page, async (_asked, body) => {
      const at = this.module.placeOf(body);
      const waiting = held.get(at);
      held.delete(at);
      await waiting;
      return this.module.answer(places[at], at, body);
    });
    return {
      bodies: served.bodies,
      hold: (at = places.length - 1) => {
        let release!: () => void;
        held.set(at, new Promise<void>((resolve) => (release = resolve)));
        return release;
      },
    };
  }

  /** Renders the module placed for `places` under the held clock, whatever it has been staged to answer. */
  async render(places: readonly Place[], { intervalS, region = 'middle_center', edgeBand, lateFont = false }: Placement = {}) {
    if (lateFont) {
      await this.page.route(LATE_FONT, async (route) => {
        await new Promise((resolve) => setTimeout(resolve, 1000));
        await route.continue();
      });
    }
    await holdHostClock(this.page, HOST_TIME);
    await render(this.page, { edge_band: edgeBand, modules: [{ region, module: this.module.module, options: this.module.options(places, intervalS) }] });
    this.elapsed = 0;
  }

  /** Stages `places`, renders the module placed for them and waits for its first title. */
  async open(places: readonly Place[], placement: Placement = {}): Promise<Staged> {
    const staged = await this.stage(places);
    await this.render(places, placement);
    await this.part('title').first().waitFor({ state: 'attached' });
    return staged;
  }

  /** Advances the held clock to `ms` since the page rendered. */
  async advanceTo(ms: number) {
    await advanceHostClock(this.page, ms - this.elapsed);
    this.elapsed = ms;
  }

  /** The turn shown at `ms` since the page rendered. */
  async at(ms: number): Promise<Turn<Fields>> {
    await this.advanceTo(ms);
    return this.turn();
  }

  /** The turns shown at each of `times` since the page rendered, in order. */
  async turnsAt(times: readonly number[]): Promise<Turn<Fields>[]> {
    const turns = [];
    for (const ms of times) turns.push(await this.at(ms));
    return turns;
  }

  /**
   * The next read, answered from `places`: what it asked before its landing was due, every body it
   * asked once it had asked each place, whether the page reloaded across it, and the turn shown
   * `PAST` after its landing.
   */
  async nextRead(places: readonly Place[]) {
    const landing = (Math.floor(this.elapsed / this.module.readIntervalMs) + 1) * this.module.readIntervalMs;
    await this.page.evaluate(() => ((window as unknown as { standing?: boolean }).standing = true));
    const staged = await this.stage(places);
    await this.advanceTo(Math.max(this.elapsed, landing - MoodBoardPage.ALMOST));
    const askedEarly = staged.bodies.length;
    await this.advanceTo(landing + MoodBoardPage.PAST);
    await expect.poll(() => staged.bodies.length, 'the read asked every place').toBe(places.length);
    const reloaded = !(await this.page.evaluate(() => (window as unknown as { standing?: boolean }).standing));
    return { askedEarly, bodies: staged.bodies, reloaded, turn: await this.turn() };
  }

  /** The turn shown, once its photo is drawn or its card is closed. */
  async turn(): Promise<Turn<Fields>> {
    const module = this.module.module;
    await this.page.waitForFunction(
      (m) =>
        document.querySelector(`[data-module="${m}"] [data-card-status-label]`) !== null ||
        document.querySelector(`[data-${m}-photo]`)?.getAttribute('src')?.startsWith('blob:'),
      module,
    );
    const card = await this.page.evaluate((m) => {
      const root = document.querySelector(`[data-module="${m}"]`)!;
      return {
        title: root.querySelector(`[data-${m}-title]`)?.textContent ?? '',
        status: root.querySelector('[data-card-status-label]')?.textContent ?? '',
        images: root.querySelectorAll('img').length,
      };
    }, module);
    const pixel = await this.pixelShown();
    const photo = pixel === null ? null : Array.from({ length: 256 }, (_, n) => n).find((n) => `${pixelAt(n)}` === `${pixel}`) ?? -1;
    return { ...(await this.module.fields(this.page)), ...card, photo };
  }

  /** The box the photo is drawn in, once it is drawn. */
  async photoBox() {
    await expect(this.part('photo'), 'the photo is drawn from its blob').toHaveAttribute('src', /^blob:/);
    return (await this.part('photo').boundingBox())!;
  }

  /**
   * The one pixel the photo draws, or null where it has no source. A landed read replaces the photo's
   * object URL and revokes the old one, so a decode of a source that changed is repeated, at most
   * three times in all.
   */
  private pixelShown(): Promise<number[] | null> {
    return this.page.evaluate(async (module) => {
      const photo = document.querySelector(`[data-module="${module}"] [data-${module}-photo]`);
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
    }, this.module.module);
  }

  /** The labels of the turn shown after a read began and is held outstanding, and of the two after it, an interval apart. */
  async turnsWhileAReadIsOutstanding(places: readonly Place[], intervalS: number) {
    const staged = await this.open(places, { intervalS });
    await this.advanceTo(this.module.readIntervalMs - MoodBoardPage.ALMOST);
    staged.hold();
    const start = this.module.readIntervalMs + MoodBoardPage.PAST;
    return (await this.turnsAt([start, start + intervalS * 1000, start + 2 * intervalS * 1000])).map(this.module.label);
  }

  /**
   * A cold read in which the first place never answers, every place but the last answers after the
   * first's deadline, and the last answers just inside its own: whether loading was drawn while none
   * had come back, how long after the last place was asked `second` was first shown (Infinity if not
   * within that ask's deadline), whether loading was still drawn then, how long after it answered
   * `last` was first shown (Infinity if not within two turns a place), and how many unavailable
   * states were drawn.
   */
  async stagger(places: readonly Place[], intervalS: number, titles: { second: string; last: string }) {
    const staged = await this.stage(places);
    const release = places.map((_, at) => staged.hold(at));
    await this.render(places, { intervalS });
    const loadingAtFirst = await this.root.locator('[data-module-loading]').isVisible();
    await this.advanceTo(REQUEST_TIMEOUT_MS);
    release.slice(1, -1).forEach((released) => released());
    await expect.poll(() => staged.bodies.length, `${titles.last}'s place is asked`).toBe(places.length);
    const askedAt = this.now;

    const secondShownAfterMs = await this.stepUntilShown(titles.second, intervalS, REQUEST_TIMEOUT_MS);
    const loadingWithSecond = await this.root.locator('[data-module-loading]').count();
    await this.advanceTo(Math.max(this.now, askedAt + REQUEST_TIMEOUT_MS - 1));
    const lastAnswered = this.page.waitForResponse((response) => response.url().endsWith(`/api/${this.module.module}`) && this.module.placeOf(response.request().postDataJSON()) === places.length - 1);
    release.at(-1)!();
    await lastAnswered;
    const lastShownAfterMs = await this.stepUntilShown(titles.last, intervalS, places.length * 2 * intervalS * 1000);
    return { loadingAtFirst, secondShownAfterMs, loadingWithSecond, lastShownAfterMs, unavailable: await this.page.locator('[data-module-unavailable]').count() };
  }

  /** Moves the clock a turn at a time until `title` is shown, for less than `withinMs`: how long it took, or Infinity. */
  private async stepUntilShown(title: string, intervalS: number, withinMs: number) {
    const from = this.now;
    while (this.now - from < withinMs) {
      if ((await this.at(this.now + intervalS * 1000)).title === title) return this.now - from;
    }
    return Infinity;
  }

  /**
   * Renders the module at `options` against a backend that answers the liveness ask and holds every
   * other ask open, lets three liveness intervals of real time pass, and returns how long each
   * liveness ask that had its whole deadline took to be answered (Infinity where it was cut off or
   * never answered), and how many unreachable states were drawn.
   */
  async livenessWhileReadsAreHeld(options: Record<string, unknown>) {
    const held: ServerResponse[] = [];
    const asks = new Map<Request, { started: number; ended?: number; failed?: true }>();
    this.page.on('request', (request) => new URL(request.url()).pathname === '/healthz' && asks.set(request, { started: Date.now() }));
    this.page.on('requestfinished', (request) => asks.has(request) && (asks.get(request)!.ended = Date.now()));
    this.page.on('requestfailed', (request) => asks.has(request) && (asks.get(request)!.failed = true));
    const backend = createServer((request, response) => (request.url === '/healthz' ? response.end() : void held.push(response)));
    await new Promise<void>((listening) => backend.listen(0, '127.0.0.1', listening));
    this.page.once('close', () => {
      backend.closeAllConnections();
      backend.close();
    });
    const origin = `http://127.0.0.1:${(backend.address() as AddressInfo).port}`;
    await this.page.route(new RegExp(`/(healthz|api/${this.module.module})$`), (route) => route.continue({ url: origin + new URL(route.request().url()).pathname }));
    await render(this.page, { modules: [{ region: 'middle_center', module: this.module.module, options }] }, 'frame', { healthz: 'network' });
    await expect.poll(() => held.length, `${this.module.module}’s asks reach the backend and are held open`).toBeGreaterThan(0);
    const watchedFrom = Date.now();

    await this.page.waitForTimeout(3 * LIVENESS_INTERVAL_MS);
    const settled = [...asks.values()].filter((ask) => ask.started >= watchedFrom && ask.started + LIVENESS_TIMEOUT_MS <= Date.now());
    return {
      answeredInMs: settled.map((ask) => (ask.failed || ask.ended === undefined ? Infinity : ask.ended - ask.started)),
      unreachable: await this.page.locator('[data-backend-unreachable]').count(),
    };
  }
}

/** Each box `bodies` asked for, as `width×height`, once each. */
export const boxesAsked = (bodies: readonly unknown[]) => [...new Set((bodies as { width: number; height: number }[]).map((body) => `${body.width}×${body.height}`))];

/** The render tier's `test`, with `board`: the module's mood-board page. */
export function boardTest<Place, Fields>(module: BoardModule<Place, Fields>) {
  return test.extend<{ board: MoodBoardPage<Place, Fields> }>({
    board: async ({ page }, use) => use(new MoodBoardPage(page, module)),
  });
}
