import type { Locator, Page, TestType } from '@playwright/test';

import type { ModuleAnswer } from '../../src/lib/payload';
import {
  advanceHostClock,
  expect,
  holdHostClock,
  render,
  serveModuleData,
  test,
  type RenderTestArgs,
  type RenderWorkerArgs,
} from './harness';

/** The host time the rotation specs hold the clock at. */
export const HOST_TIME: Date = new Date('2026-08-31T14:00:00Z');

/**
 * A BMP one pixel high and `n + 1` wide, in base64 as a payload carries it: its width tells photo `n`
 * apart, and the browser decodes it by its bytes whatever media type the card names.
 */
export function photoAt(n: number): string {
  const row = Math.ceil((3 * (n + 1)) / 4) * 4;
  const file = Buffer.alloc(54 + row);
  file.write('BM');
  file.writeUInt32LE(54 + row, 2);
  file.writeUInt32LE(54, 10);
  file.writeUInt32LE(40, 14);
  file.writeUInt32LE(n + 1, 18);
  file.writeUInt32LE(1, 22);
  file.writeUInt16LE(1, 26);
  file.writeUInt16LE(24, 28);
  return file.toString('base64');
}

/** A place answered as having nothing to show. */
export const NONE: ModuleAnswer = { status: 204, data: undefined };

/** A place answered with `module`'s source failure at `status`, its cause and message as given. */
export const failed = (module: string, status = 502, message = 'down', cause = 'upstream-status'): ModuleAnswer => ({
  status,
  data: { module, cause, message },
});

/**
 * What a module tells its page: how a staged place answers, which place a request names, and the
 * fields its card shows beyond the shared ones.
 */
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
}

/**
 * The turn a card shows: its title, its closed status, its image elements and the photo it draws, by
 * `photoAt`'s `n`, and the module's own fields.
 */
export type Turn<Fields> = Fields & { title: string; status: string; images: number; photo: number | null };

/** One staging of the module's route: the bodies it has been asked, and a hold on one place's next reply. */
export interface Staged {
  bodies: unknown[];
  /** Holds the next reply to place `at`, the read's last place unless named, until the returned release is called. */
  hold(at?: number): () => void;
}

/** How a module is placed: its turn interval and its region. */
export interface Placement {
  intervalS?: number;
  region?: string;
}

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

  readonly page: Page;
  readonly module: BoardModule<Place, Fields>;

  constructor(page: Page, module: BoardModule<Place, Fields>) {
    this.page = page;
    this.module = module;
  }

  get root(): Locator {
    return this.page.locator(`[data-module="${this.module.module}"]`);
  }

  /** The module's element marked `data-<module>-<name>`. */
  part(name: string): Locator {
    return this.root.locator(`[data-${this.module.module}-${name}]`);
  }

  /** The time since the page rendered, on the held clock. */
  get now(): number {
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
      return this.module.answer(places[at] as Place, at, body);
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
  async render(places: readonly Place[], { intervalS, region = 'middle_center' }: Placement = {}): Promise<void> {
    await holdHostClock(this.page, HOST_TIME);
    await render(this.page, {
      modules: [{ region, module: this.module.module, options: this.module.options(places, intervalS) }],
    });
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
  async advanceTo(ms: number): Promise<void> {
    await advanceHostClock(this.page, ms - this.elapsed);
    this.elapsed = ms;
  }

  /** The turn shown at `ms` since the page rendered. */
  async at(ms: number): Promise<Turn<Fields>> {
    await this.advanceTo(ms);
    return this.turn();
  }

  /** The turns shown at each of `times` since the page rendered, in order. */
  async turnsAt(times: readonly number[]): Promise<Array<Turn<Fields>>> {
    const turns = [];
    for (const ms of times) turns.push(await this.at(ms));
    return turns;
  }

  /**
   * Renders the module for `places` with every reply held, then lets the first place answer: whether
   * the loading line was drawn while none had come back, the turn shown once the first has, and the
   * loading and unavailable lines still in the document then.
   */
  async firstToComeBack(
    places: readonly Place[],
    placement: Placement = {},
  ): Promise<{ loadingWhileNoneCameBack: boolean; turn: Turn<Fields>; loading: number; unavailable: number }> {
    const staged = await this.stage(places);
    const releaseFirst = staged.hold(0);
    staged.hold(1);
    await this.render(places, placement);
    const loadingWhileNoneCameBack = await this.root.locator('[data-module-loading]').isVisible();
    releaseFirst();
    const turn = await this.turn();
    return {
      loadingWhileNoneCameBack,
      turn,
      loading: await this.root.locator('[data-module-loading]').count(),
      unavailable: await this.page.locator('[data-module-unavailable]').count(),
    };
  }

  /**
   * The next read, answered from `places`: every body it asked once it had asked each place, and the
   * turn shown `PAST` after its landing.
   */
  async nextRead(places: readonly Place[]): Promise<{ bodies: unknown[]; turn: Turn<Fields> }> {
    const landing = (Math.floor(this.elapsed / this.module.readIntervalMs) + 1) * this.module.readIntervalMs;
    const staged = await this.stage(places);
    await this.advanceTo(landing + MoodBoardPage.PAST);
    await expect.poll(() => staged.bodies.length, 'the read asked every place').toBe(places.length);
    return { bodies: staged.bodies, turn: await this.turn() };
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
    return { ...(await this.module.fields(this.page)), ...card, photo: await this.photoShown() };
  }

  /**
   * The `n` of the photo drawn, or null where it has no source. A landed read replaces the photo's
   * object URL and revokes the old one, so a decode of a source that changed is repeated, at most
   * three times in all.
   */
  private photoShown(): Promise<number | null> {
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
        if (failure) throw new Error('the photo failed to decode', { cause: failure });
        return photo.naturalWidth - 1;
      }
      throw new Error('the photo’s source changed on each of 3 decodes');
    }, this.module.module);
  }
}

/** The render tier's `test`, with `board`: the module's mood-board page. */
export function boardTest<Place, Fields>(
  module: BoardModule<Place, Fields>,
): TestType<RenderTestArgs & { board: MoodBoardPage<Place, Fields> }, RenderWorkerArgs> {
  return test.extend<{ board: MoodBoardPage<Place, Fields> }>({
    board: async ({ page }, use) => use(new MoodBoardPage(page, module)),
  });
}
