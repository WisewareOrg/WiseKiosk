import { crc32, deflateSync } from 'node:zlib';

import type { Page } from '@playwright/test';

import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import { LIVENESS_INTERVAL_MS } from '../../lib/liveness';
import { HOLD_HOME_S } from '../../lib/marquee/marquee-clock';
import type { ModuleAnswer } from '../../lib/payload';
import {
  advanceHostClock,
  asksBeyondTheShell,
  channelsBeyondTheTier,
  expect,
  holdHostClock,
  regionBoxes,
  render,
  test,
  watchTraffic,
  type Fixture,
} from '../../../tests/render/harness';

const MODULE = '[data-crafting]';
const CARD = `${MODULE} [data-card]`;
const TITLE = '[data-crafting-title]';
const LOADING = '[data-module-loading]';
const MODULE_UNAVAILABLE = '[data-module-unavailable]';
const UNREACHABLE = '[data-backend-unreachable]';

/** The page's read cadence for this module, as a literal (SRS082<!-- Each project the crafting module shows was chosen from its source no more than twenty-four hours and five minutes before -->). */
const READ_INTERVAL_MS = 5 * 60 * 1000;
const ALMOST = 10_000;
const HOST_TIME = new Date('2026-08-31T14:00:00Z');
const MEASURE_FRAME_MS = 100;

/** The photo host the publisher serves its images from; the page must never reach it (SRS073<!-- The crafting module takes its projects from one external craft-project source, and their photos only from its image host, for projects its feeds name -->). */
const IMAGE_HOST = 'irepo.primecp.com';

function chunk(type: string, data: Buffer): Buffer {
  const [length, check] = [Buffer.alloc(4), Buffer.alloc(4)];
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  length.writeUInt32BE(data.length);
  check.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, check]);
}

/** The pixel a photo's bytes carry, told apart by position. */
function pixelAt(position: number): [number, number, number] {
  return [(position * 53) % 256, (position * 97 + 40) % 256, (position * 31 + 90) % 256];
}

/** A 1×1 PNG whose one pixel is `pixelAt(position)`. */
function pngAt(position: number): Buffer {
  const header = Buffer.from([0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0]);
  const pixel = Buffer.from([0, ...pixelAt(position)]);
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(pixel)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** The marker for a turn that is its craft's failure: every place of that craft answers `failedReply`. */
const failed = Symbol('failed');

/** One turn of the rotation: the title of a project, or `failed`. */
type Staged = string | typeof failed;

/** A place answered as having no project. */
const NO_PROJECT: ModuleAnswer = { status: 204, data: undefined };

/** The rotation as the page draws it, and what the page asked to draw it. */
interface Rotation {
  /** The placement's options: each craft's count and window, and the interval. */
  readonly options: Record<string, unknown>;
  /** The requests the page sent. */
  readonly bodies: CraftingRequest[];
  /** Holds the next request until `release` answers it as staged. */
  heldReply(): { release: () => void };
  turnShown(): Promise<Turn>;
  turnsShown(n: number, intervalMs: number): Promise<Turn[]>;
}

/**
 * Stages the card route. `turns` is the rotation in display order: turn *i* is craft `i % 3`'s place
 * `⌊i/3⌋ + 1`, which is the order the page asks in, so a `failed` turn's craft is its index's.
 * Each place answers a card titled by its turn, with photo `pngAt(i)`, or `failedReply`.
 */
async function staging(
  page: Page,
  turns: readonly Staged[],
  { intervalS = 11, failedReply = NO_PROJECT }: { intervalS?: number; failedReply?: ModuleAnswer } = {},
): Promise<Rotation> {
  const options = {
    rotation_interval_seconds: intervalS,
    ...Object.fromEntries(
      CRAFTS.map((craft, index) => [
        craft,
        { count: turns.filter((_turn, at) => at % 3 === index).length, from_newest: 10 },
      ]),
    ),
  };
  const bodies: CraftingRequest[] = [];
  let held: Promise<void> | undefined;
  await page.route('**/api/crafting', async (route) => {
    const body = route.request().postDataJSON() as CraftingRequest;
    bodies.push(body);
    const waiting = held;
    held = undefined;
    await waiting;
    const at = (body.position - 1) * 3 + CRAFTS.indexOf(body.craft);
    const title = turns[at];
    const answer: ModuleAnswer =
      title === failed
        ? failedReply
        : {
            status: 200,
            data: { title, mediaType: 'image/png', photo: pngAt(at).toString('base64') } satisfies CraftingPayload,
          };
    await route.fulfill({
      status: answer.status,
      contentType: 'application/json',
      body: answer.data === undefined ? undefined : JSON.stringify(answer.data),
    });
  });
  return {
    options,
    bodies,
    heldReply() {
      let release!: () => void;
      held = new Promise<void>((resolve) => {
        release = resolve;
      });
      return { release };
    },
    turnShown: () => turnShown(page),
    turnsShown: (n, intervalMs) => turnsShown(page, n, intervalMs),
  };
}

function placed(options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: 'crafting', options }] };
}

interface Turn {
  title: string;
  status: string;
  srcs: string[];
  /** The one pixel of the photo drawn, or null where none is. */
  pixel: number[] | null;
  segments: number;
  lit: number;
  barVisible: boolean;
  titleBottom: number;
  photoTop: number | null;
}

async function turnShown(page: Page): Promise<Turn> {
  // A project's photo is drawn from its card after the turn changes; a failed turn has none.
  await page.waitForFunction(
    () =>
      document.querySelector('[data-crafting] [data-card-status-label]') !== null ||
      document.querySelector('[data-crafting-photo]')?.getAttribute('src')?.startsWith('blob:'),
  );
  return page.evaluate(async () => {
    const card = document.querySelector<HTMLElement>('[data-crafting] [data-card]')!;
    const title = card.querySelector('[data-crafting-title]')!;
    const photo = card.querySelector('[data-crafting-photo]');
    const bar = card.querySelector('[data-progress]');
    const segments = [...card.querySelectorAll('[data-progress-segment]')].filter(
      (segment) => getComputedStyle(segment).display !== 'none',
    );
    let pixel: number[] | null = null;
    if (photo instanceof HTMLImageElement && photo.getAttribute('src')) {
      await photo.decode();
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = 1;
      const context = canvas.getContext('2d')!;
      context.drawImage(photo, 0, 0, 1, 1);
      pixel = [...context.getImageData(0, 0, 1, 1).data.slice(0, 3)];
    }
    return {
      pixel,
      title: title.textContent ?? '',
      status: card.querySelector('[data-card-status-label]')?.textContent ?? '',
      srcs: [...document.querySelectorAll('[data-crafting] img')].flatMap((img) => img.getAttribute('src') ?? []),
      segments: segments.length,
      lit: segments.findIndex((segment) => segment.classList.contains('filled')),
      barVisible:
        bar !== null && getComputedStyle(bar).visibility === 'visible' && bar.getBoundingClientRect().height > 0,
      titleBottom: title.getBoundingClientRect().bottom,
      photoTop: photo?.getBoundingClientRect().top ?? null,
    };
  });
}

/** The index in a `prefix-N` title: where the rotation stands. */
async function turnIndex(rotation: Rotation): Promise<number> {
  return Number((await rotation.turnShown()).title.split('-')[1]);
}

/**
 * The turn shown at `n` points in the rotation: half an interval in, then a whole interval apart, so
 * every sample sits mid-interval and none depends on a timer firing at or just after a boundary.
 */
async function turnsShown(page: Page, n: number, intervalMs: number): Promise<Turn[]> {
  await page.locator(`${MODULE} ${TITLE}`).first().waitFor({ state: 'attached' });
  const turns: Turn[] = [];
  await advanceHostClock(page, intervalMs / 2);
  turns.push(await turnShown(page));
  for (let sampled = 1; sampled < n; sampled += 1) {
    await advanceHostClock(page, intervalMs);
    turns.push(await turnShown(page));
  }
  return turns;
}

/** The selector of a project's title within the module. */
const FIRST_TITLE = `${MODULE} ${TITLE}`;

test('TST092: draws the titles and photos its own route answered, and asks nothing else of anyone', async ({
  page,
  baseURL,
}) => {
  const traffic = watchTraffic(page);
  const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch']);
  await render(page, placed(rotation.options));

  await expect(page.locator(FIRST_TITLE)).toHaveText('Cabled hat');
  const first = await rotation.turnShown();
  expect(first.srcs[0], 'the photo is drawn from the bytes its own route answered').toMatch(/^blob:/);
  expect(first.pixel, 'and they are the photo the card carries').toEqual(pixelAt(0));

  expect([...new Set(asksBeyondTheShell(traffic))].sort(), 'the asks beyond the shell are the one route of the module').toEqual(['/api/crafting']);
  const reached = traffic.requests
    .map((request) => new URL(request.url))
    .filter((url) => url.protocol === 'http:' || url.protocol === 'https:');
  expect(
    reached.filter((url) => url.origin !== new URL(baseURL!).origin).map((url) => url.href),
    'no request of any type goes to another origin',
  ).toEqual([]);
  expect(
    reached.filter((url) => url.hostname === IMAGE_HOST).map((url) => url.href),
    'none to the photo host',
  ).toEqual([]);
  expect(channelsBeyondTheTier(traffic, baseURL), 'no channel opens').toEqual([]);
});

test('TST107: shows a changed answer within one read interval, without a reload', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const before = await staging(page, ['old-0', 'old-1', 'old-2']);
  await render(page, placed(before.options));
  await expect(page.locator(FIRST_TITLE)).toHaveText(/^old-/);

  await page.evaluate(() => {
    (window as unknown as { standing?: boolean }).standing = true;
  });
  const afterTheChange = await staging(page, ['new-0', 'new-1', 'new-2']);

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  expect(afterTheChange.bodies, 'it had not asked again before its interval was up').toEqual([]);
  await advanceHostClock(page, ALMOST);

  await expect(page.locator(FIRST_TITLE), 'the changed answer is shown').toHaveText(/^new-/);
  expect(afterTheChange.bodies, 'one read asked each place once').toHaveLength(3);
  expect(
    await page.evaluate(() => (window as unknown as { standing?: boolean }).standing),
    'the page never reloaded',
  ).toBe(true);
});

/** A rotation interval other than the schema's default. */
const NON_DEFAULT_INTERVAL_S = 17;

test('TST112: shows one project at a time, in the order handed, at a non-default interval, its title over its own photo', async ({
  page,
}) => {
  const titles = ['Cabled hat', 'Linen apron', 'Nine patch'];
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, titles, { intervalS: NON_DEFAULT_INTERVAL_S });
  await render(page, placed(rotation.options));

  const turns = await rotation.turnsShown(titles.length, NON_DEFAULT_INTERVAL_S * 1000);

  titles.forEach((title, index) => {
    const turn = turns[index];
    expect(turn.title, `turn ${index} is the card handed at ${index}`).toBe(title);
    expect(turn.srcs, `turn ${index} draws one image`).toHaveLength(1);
    expect(turn.pixel, `turn ${index} draws its own photo`).toEqual(pixelAt(index));
    expect(turn.titleBottom, `turn ${index}'s title sits over its photo`).toBeLessThanOrEqual(turn.photoTop!);
  });
});

/** Five turns, which the three crafts hold as counts 2, 2 and 1. */
const titled = (prefix: string) => [0, 1, 2, 3, 4].map((index) => `${prefix}-${index}`);

test('TST112: a reply landing mid-rotation does not restart it', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const old = await staging(page, titled('old'));
  await render(page, placed(old.options));
  await page.locator(FIRST_TITLE).first().waitFor({ state: 'attached' });

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  const before = await turnIndex(old);
  expect((before + 1) % 5, 'the turn after the reply is not the first, so a restart tells').not.toBe(0);
  await staging(page, titled('new'));
  await advanceHostClock(page, ALMOST);

  await expect(
    page.locator(FIRST_TITLE),
    'the reply landed on the clock’s next turn, not on entry 0',
  ).toHaveText(`new-${(before + 1) % 5}`);
  await advanceHostClock(page, 11_000);
  await expect(page.locator(FIRST_TITLE), 'and the turn after it is the one after that').toHaveText(
    `new-${(before + 2) % 5}`,
  );
});

test('TST112: a reply outstanding does not hold the rotation', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, titled('turn'));
  await render(page, placed(rotation.options));
  await page.locator(FIRST_TITLE).first().waitFor({ state: 'attached' });

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  rotation.heldReply();
  await advanceHostClock(page, ALMOST + 1500);
  const first = await turnIndex(rotation);
  await advanceHostClock(page, 11_000);
  const second = await turnIndex(rotation);
  await advanceHostClock(page, 11_000);
  const third = await turnIndex(rotation);

  expect([second, third], 'with the reply still outstanding, each interval moves one turn on').toEqual([
    (first + 1) % 5,
    (first + 2) % 5,
  ]);
});

const OVERFLOWING =
  'A very long heirloom double wedding ring quilt with hand appliqued borders in faded heritage florals and pieced sashing';

test('TST114: hands an overflowing title to the marquee, which moves it off its start', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, [OVERFLOWING, 'Cabled hat', 'Nine patch'], { intervalS: 120 });
  await render(page, placed(rotation.options));
  await page.locator(FIRST_TITLE).first().waitFor({ state: 'attached' });
  await page.clock.runFor(MEASURE_FRAME_MS);
  const title = page.locator(FIRST_TITLE);
  const column = title.locator('..');

  await expect(title, 'the title is registered with the marquee').toHaveAttribute('data-marquee');
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);

  expect(await column.evaluate((el) => el.scrollLeft), 'the title column has moved off its start').toBeGreaterThan(0);
});

test('TST114: leaves a title its header already holds where it is', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch'], { intervalS: 120 });
  await render(page, placed(rotation.options));
  await page.locator(FIRST_TITLE).first().waitFor({ state: 'attached' });
  await page.clock.runFor(MEASURE_FRAME_MS);
  const column = page.locator(FIRST_TITLE).locator('..');
  expect(
    await column.evaluate((el) => el.scrollWidth <= el.clientWidth),
    'the title fits its column, so the case is the one that must not move',
  ).toBe(true);

  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);

  expect(await column.evaluate((el) => el.scrollLeft), 'the title column is still at its start').toBe(0);
});

/** The wordings are literals on purpose: deriving them from the module's own constants would pass on any wording. */
const WORDING = {
  knitting: 'Knitting feed unavailable',
  sewing: 'Sewing feed unavailable',
  quilting: 'Quilting feed unavailable',
} as const;

for (const [name, turns] of [
  ['a failure between two projects is its own turn, in its place, its reason verbatim', ['Cabled hat', failed, 'Nine patch']],
  ['three failures draw three turns', [failed, failed, failed]],
] as const satisfies readonly (readonly [string, readonly Staged[]])[]) {
  test(`TST115: ${name}`, async ({ page }) => {
    await holdHostClock(page, HOST_TIME);
    const rotation = await staging(page, turns);
    await render(page, placed(rotation.options));

    const shown = await rotation.turnsShown(turns.length + 1, 11_000);

    turns.forEach((turn, index) => {
      if (turn === failed) {
        expect(shown[index].status, `turn ${index} is its craft's failure, verbatim`).toBe(WORDING[CRAFTS[index % 3]]);
      } else {
        expect(shown[index].title, `turn ${index} is the card handed`).toBe(turn);
        expect(shown[index].status, `turn ${index} shows no failure`).toBe('');
      }
    });
    expect(shown[turns.length].title, 'the turns are the ones handed, and no more').toBe(shown[0].title);
    expect(shown[turns.length].status, 'and none is invented').toBe(shown[0].status);
  });
}

/** Lays the page out so its crafting placement measures zero wide, as a read finds no place to size for. */
async function leaveUnmeasurable(page: Page): Promise<void> {
  await page.addInitScript(() => {
    document.addEventListener('DOMContentLoaded', () => {
      const style = document.createElement('style');
      style.textContent = '[data-crafting]{width:0 !important}';
      document.head.append(style);
    });
  });
}

test('TST115: a read that cannot measure its placement draws each craft\'s failure turn', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await leaveUnmeasurable(page);
  const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch']);
  await render(page, placed(rotation.options));

  const shown = await rotation.turnsShown(3, 11_000);

  CRAFTS.forEach((craft, index) => {
    expect(shown[index].status, `turn ${index} is ${craft}'s failure, in its wording`).toBe(WORDING[craft]);
    expect(shown[index].srcs, `turn ${index} draws no photo`).toEqual([]);
  });
  expect(rotation.bodies, 'nothing was asked of the route').toHaveLength(0);
});

test('wires its card to the frame column and its bar to the turn shown, the bar drawn on a failed turn', async ({
  page,
}) => {
  const turns = ['Cabled hat', failed, 'Nine patch'] as const;
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, turns);
  await render(page, {
    modules: [
      { region: 'top_left', module: 'fits' },
      { region: 'top_bar', module: 'crafting', options: rotation.options },
    ],
  });

  const column = (await regionBoxes(page)).get('top_left')!;
  const shown = await rotation.turnsShown(turns.length, 11_000);
  const card = (await page.locator(CARD).boundingBox())!;

  expect(card.width, 'the card is one frame column wide').toBeCloseTo(column.right - column.left, 0);
  for (const [index, turn] of shown.entries()) {
    expect(turn.segments, `turn ${index} draws one segment per entry`).toBe(turns.length);
    expect(turn.lit, `turn ${index} lights its own segment`).toBe(index);
  }
  expect(shown[1].barVisible, 'the bar stays drawn on the failed turn').toBe(true);
});

test('shows that it is reading until its route answers, then why its route failed', async ({ page }) => {
  const REASON = 'The projects source did not answer.';
  const rotation = await staging(page, [failed, failed, failed], {
    failedReply: { status: 503, data: { module: 'crafting', cause: 'upstream_unavailable', message: REASON } },
  });
  const held = rotation.heldReply();
  await render(page, placed(rotation.options));

  const loading = page.locator(`[data-region="middle_center"] ${LOADING}`);
  await expect(loading, 'the loading marker is drawn while the reply is held').toBeVisible();
  await expect(loading).not.toBeEmpty();

  held.release();

  await expect(page.locator(`[data-region="middle_center"] ${MODULE_UNAVAILABLE}`)).toContainText(REASON);
  await expect(page.locator(LOADING), 'and the loading marker is gone').toHaveCount(0);
});

test('stands down to nothing while the backend is unreachable, and stops asking it', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const turns = ['Cabled hat', 'Linen apron', 'Nine patch'];
  const whileServing = await staging(page, turns);
  await render(page, placed(whileServing.options));
  await expect(page.locator(MODULE)).toBeVisible();
  expect(whileServing.bodies.length, 'it asked while the backend was serving').toBeGreaterThan(0);

  const whileGone = await staging(page, turns);
  await render(page, placed(whileGone.options), 'frame', { healthz: 'abort' });

  await expect(page.locator(UNREACHABLE)).toBeVisible({ timeout: 2 * LIVENESS_INTERVAL_MS });
  await expect(page.locator(MODULE)).toHaveCount(0);

  const askedBeforeTheOutageWasKnown = whileGone.bodies.length;
  await advanceHostClock(page, READ_INTERVAL_MS * 2);
  expect(whileGone.bodies.length, 'it asked nothing further once the backend was gone').toBe(
    askedBeforeTheOutageWasKnown,
  );
});

test('fits its card inside a third-height region, the photo shrinking rather than overflowing', async ({ page }) => {
  const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch']);
  await render(page, placed(rotation.options, 'upper_third'));
  await expect(page.locator(CARD)).toBeVisible();

  const region = (await regionBoxes(page)).get('upper_third')!;
  const within = async (selector: string) => {
    const box = (await page.locator(selector).boundingBox())!;
    return { top: box.y, bottom: box.y + box.height, right: box.x + box.width, height: box.height, width: box.width };
  };
  const photo = await within(`${MODULE} [data-crafting-photo]`);
  // The frame stretches the card to the region, so each part is held to the region's box.
  for (const [name, selector] of [
    ['card', CARD],
    ['photo', `${MODULE} [data-crafting-photo]`],
    ['bar', `${MODULE} [data-progress]`],
  ] as const) {
    const box = await within(selector);
    expect(box.top, `the ${name} starts inside the region`).toBeGreaterThanOrEqual(region.top - 0.5);
    expect(
      box.bottom,
      `the ${name} ends inside the region, ${region.bottom - region.top} px high`,
    ).toBeLessThanOrEqual(region.bottom + 0.5);
    expect(box.right, `the ${name} ends inside the region’s width`).toBeLessThanOrEqual(region.right + 0.5);
  }
  expect(photo.height, 'the photo gave height up rather than staying square').toBeLessThan(photo.width);
});

test.describe('the size asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  for (const region of ['top_left', 'upper_third'] as const) {
    test(`TST119: asks for a photo no smaller than the box it is drawn in and no larger than the region, in ${region}`, async ({
      page,
    }) => {
      const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch']);
      await render(page, { edge_band: 24, modules: [{ region, module: 'crafting', options: rotation.options }] });
      await expect(page.locator(`${MODULE} [data-crafting-photo]`)).toHaveAttribute('src', /^blob:/);

      const photo = (await page.locator(`${MODULE} [data-crafting-photo]`).boundingBox())!;
      const box = (await regionBoxes(page)).get(region)!;

      expect(rotation.bodies.length, 'the page asked').toBeGreaterThan(0);
      for (const body of rotation.bodies) {
        expect(body.size, 'at least the photo’s width in device pixels').toBeGreaterThanOrEqual(photo.width * 2);
        expect(body.size, 'and its height').toBeGreaterThanOrEqual(photo.height * 2);
        expect(body.size, 'and no more than the region’s width').toBeLessThanOrEqual(Math.ceil((box.right - box.left) * 2));
      }
    });
  }
});
