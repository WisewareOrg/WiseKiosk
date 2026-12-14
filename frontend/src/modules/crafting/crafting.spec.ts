import { crc32, deflateSync } from 'node:zlib';

import type { Page } from '@playwright/test';

import {
  CraftingFailureMessage,
  type CraftingCraft,
  type CraftingEntry,
  type CraftingRequest,
} from '../../lib/boundary/client';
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
  serveModuleData,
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

/** The page's read cadence for this module, as a literal (SRS082<!-- The projects the crafting module chooses from are no more than twenty-four hours and five minutes behind its source -->). */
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

/** The path on the image host a photo at `position` is named by. */
function pathAt(position: number): string {
  return `/photo-${position}.png`;
}

const PHOTO_ROUTE = '/api/crafting/photo';

/** Serves the photo route: the bytes of the photo whose path the request names. */
async function servePhotos(page: Page) {
  const asked: string[] = [];
  await page.route(`**${PHOTO_ROUTE}`, async (route) => {
    const { path } = route.request().postDataJSON() as { path: string };
    asked.push(path);
    await route.fulfill({ status: 200, contentType: 'image/png', body: pngAt(Number(/(\d+)\.png$/.exec(path)![1])) });
  });
  return { asked };
}

function project(title: string, position: number, craft: CraftingCraft = 'knitting'): CraftingEntry {
  return { available: true, craft, title, photo: pathAt(position) };
}

function failure(craft: CraftingCraft, message: CraftingFailureMessage): CraftingEntry {
  return { available: false, craft, message };
}

function placed(options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: 'crafting', options }] };
}

/** The list the route answers: the entries as the page is to rotate through them. */
type Staged = readonly CraftingEntry[];

/**
 * Stages the routes: the list route answers the entries, and the photo route answers each photo's
 * bytes. A function answers for the stages that compute the list.
 */
async function answering(page: Page, staged: Staged | ((body: CraftingRequest) => ModuleAnswer)) {
  await servePhotos(page);
  return serveModuleData(page, (_asked, body) =>
    typeof staged === 'function'
      ? staged(body as CraftingRequest)
      : { status: 200, data: { entries: staged } },
  );
}

/** A route that answers only once the returned `release` is called. */
async function heldReply(page: Page) {
  let release!: (answer: ModuleAnswer) => void;
  const answer = new Promise<ModuleAnswer>((resolve) => {
    release = resolve;
  });
  await page.route('**/api/crafting', async (route) => {
    const { status, data } = await answer;
    await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(data) });
  });
  return { release };
}

interface Turn {
  title: string;
  status: string;
  cardText: string;
  srcs: string[];
  /** The one pixel of the photo drawn, or null where none is. */
  pixel: number[] | null;
  links: number;
  segments: number;
  lit: number;
  barVisible: boolean;
  titleBottom: number;
  photoTop: number | null;
}

async function turnShown(page: Page): Promise<Turn> {
  // A project's photo arrives from its own route after the turn changes; a failed turn has none.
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
      cardText: card.innerText,
      srcs: [...document.querySelectorAll('[data-crafting] img')].flatMap((img) => img.getAttribute('src') ?? []),
      links: card.querySelectorAll('a').length,
      segments: segments.length,
      lit: segments.findIndex((segment) => segment.classList.contains('filled')),
      barVisible:
        bar !== null && getComputedStyle(bar).visibility === 'visible' && bar.getBoundingClientRect().height > 0,
      titleBottom: title.getBoundingClientRect().bottom,
      photoTop: photo?.getBoundingClientRect().top ?? null,
    };
  });
}

/** Holds the host clock, stages each craft's entries, renders the module at `intervalS`, awaits its first title. */
async function rotating(page: Page, staged: Staged, intervalS: number) {
  await holdHostClock(page, HOST_TIME);
  await answering(page, staged);
  await render(page, placed({ rotation_interval_seconds: intervalS }));
  await page.locator(`${MODULE} ${TITLE}`).first().waitFor({ state: 'attached' });
}

/** The index in a `prefix-N` title: where the rotation stands. */
async function turnIndex(page: Page): Promise<number> {
  return Number((await turnShown(page)).title.split('-')[1]);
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

test('TST092: draws the titles and photos its own route answered, and asks nothing else of anyone', async ({
  page,
  baseURL,
}) => {
  const entries = [project('Cabled hat', 0), project('Linen apron', 1), project('Nine patch', 2)];
  const traffic = watchTraffic(page);
  await answering(page, entries);
  await render(page, placed());

  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText('Cabled hat');
  const first = await turnShown(page);
  expect(first.srcs[0], 'the photo is drawn from the bytes its own route answered').toMatch(/^blob:/);
  expect(first.pixel, 'and they are the photo the entry names').toEqual(pixelAt(0));

  expect([...new Set(asksBeyondTheShell(traffic))].sort(), 'the asks beyond the shell are the two routes of the module').toEqual(['/api/crafting', PHOTO_ROUTE]);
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
  await rotating(page, [project('old-0', 0), project('old-1', 1)], 11);
  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText(/^old-/);

  await page.evaluate(() => {
    (window as unknown as { standing?: boolean }).standing = true;
  });
  const afterTheChange = await answering(page, [project('new-0', 0), project('new-1', 1), project('new-2', 2)]);

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  expect(afterTheChange.urls, 'it had not asked again before its interval was up').toEqual([]);
  await advanceHostClock(page, ALMOST);

  await expect(page.locator(`${MODULE} ${TITLE}`), 'the changed answer is shown').toHaveText(/^new-/);
  expect((await turnShown(page)).segments, 'the bar counts the grown reply').toBe(3);
  expect(afterTheChange.bodies, 'one read asked the one list').toHaveLength(1);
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
  const entries = [project('Cabled hat', 0), project('Linen apron', 1), project('Nine patch', 2)];
  await rotating(page, entries, NON_DEFAULT_INTERVAL_S);

  const turns = await turnsShown(page, entries.length, NON_DEFAULT_INTERVAL_S * 1000);

  entries.forEach((entry, index) => {
    const turn = turns[index];
    expect(turn.title, `turn ${index} is the entry handed at ${index}`).toBe(entry.title);
    expect(turn.srcs, `turn ${index} draws one image`).toHaveLength(1);
    expect(turn.pixel, `turn ${index} draws its own photo`).toEqual(pixelAt(index));
    // The section label's text-transform uppercases what `innerText` reads.
    expect(turn.cardText.trim().toLowerCase(), `turn ${index} says nothing but its title`).toBe(
      entry.title!.toLowerCase(),
    );
    expect(turn.links, `turn ${index} holds no link`).toBe(0);
    expect(turn.titleBottom, `turn ${index}'s title sits over its photo`).toBeLessThanOrEqual(turn.photoTop!);
  });
});

test('TST112: a reply landing mid-rotation does not restart it', async ({ page }) => {
  const titled = (prefix: string) => [0, 1, 2, 3, 4].map((index) => project(`${prefix}-${index}`, index));
  await rotating(page, titled('old'), 11);

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  const before = await turnIndex(page);
  expect((before + 1) % 5, 'the turn after the reply is not the first, so a restart tells').not.toBe(0);
  await answering(page, titled('new'));
  await advanceHostClock(page, ALMOST);

  await expect(
    page.locator(`${MODULE} ${TITLE}`),
    'the reply landed on the clock’s next turn, not on entry 0',
  ).toHaveText(`new-${(before + 1) % 5}`);
  await advanceHostClock(page, 11_000);
  await expect(page.locator(`${MODULE} ${TITLE}`), 'and the turn after it is the one after that').toHaveText(
    `new-${(before + 2) % 5}`,
  );
});

test('TST112: a reply outstanding does not hold the rotation', async ({ page }) => {
  const entries = [0, 1, 2, 3, 4].map((index) => project(`turn-${index}`, index));
  await rotating(page, entries, 11);

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  await heldReply(page);
  await advanceHostClock(page, ALMOST + 1500);
  const first = await turnIndex(page);
  await advanceHostClock(page, 11_000);
  const second = await turnIndex(page);
  await advanceHostClock(page, 11_000);
  const third = await turnIndex(page);

  expect([second, third], 'with the reply still outstanding, each interval moves one turn on').toEqual([
    (first + 1) % 5,
    (first + 2) % 5,
  ]);
});

const OVERFLOWING =
  'A very long heirloom double wedding ring quilt with hand appliqued borders in faded heritage florals and pieced sashing';

test('TST114: hands an overflowing title to the marquee, which moves it off its start', async ({ page }) => {
  await rotating(page, [project(OVERFLOWING, 0)], 120);
  await page.clock.runFor(MEASURE_FRAME_MS);
  const title = page.locator(`${MODULE} ${TITLE}`);
  const column = title.locator('..');

  await expect(title, 'the title is registered with the marquee').toHaveAttribute('data-marquee');
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);

  expect(await column.evaluate((el) => el.scrollLeft), 'the title column has moved off its start').toBeGreaterThan(0);
});

test('TST114: leaves a title its header already holds where it is', async ({ page }) => {
  await rotating(page, [project('Cabled hat', 0)], 120);
  await page.clock.runFor(MEASURE_FRAME_MS);
  const column = page.locator(`${MODULE} ${TITLE}`).locator('..');
  expect(
    await column.evaluate((el) => el.scrollWidth <= el.clientWidth),
    'the title fits its column, so the case is the one that must not move',
  ).toBe(true);

  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);

  expect(await column.evaluate((el) => el.scrollLeft), 'the title column is still at its start').toBe(0);
});

const KNITTING_FAILED = failure('knitting', CraftingFailureMessage.Knitting_feed_unavailable);
const SEWING_FAILED = failure('sewing', CraftingFailureMessage.Sewing_feed_unavailable);
const QUILTING_FAILED = failure('quilting', CraftingFailureMessage.Quilting_feed_unavailable);

for (const [name, entries] of [
  [
    'a failure between two projects is its own turn, in its place, its reason verbatim',
    [project('Cabled hat', 0), SEWING_FAILED, project('Nine patch', 2)],
  ],
  [
    'three failures draw three turns',
    [KNITTING_FAILED, SEWING_FAILED, QUILTING_FAILED],
  ],
  [
    'a craft with no entry draws no turn',
    [project('Cabled hat', 0), project('Nine patch', 1)],
  ],
] as const) {
  test(`TST115: ${name}`, async ({ page }) => {
    await rotating(page, entries, 11);

    const turns = await turnsShown(page, entries.length + 1, 11_000);

    entries.forEach((entry, index) => {
      const turn = turns[index];
      if (entry.available) {
        expect(turn.title, `turn ${index} is the project handed`).toBe(entry.title);
        expect(turn.status, `turn ${index} shows no failure`).toBe('');
      } else {
        expect(turn.status, `turn ${index} is the failure handed, verbatim`).toBe(entry.message);
      }
    });
    expect(turns[entries.length].title, 'the turns are the entries handed, and no more').toBe(turns[0].title);
    expect(turns[entries.length].status, 'and none is invented').toBe(turns[0].status);
  });
}

test('wires its card to the frame column and its bar to the turn shown, the bar drawn on a failed turn', async ({
  page,
}) => {
  const entries = [project('Cabled hat', 0), SEWING_FAILED, project('Nine patch', 2)];
  await holdHostClock(page, HOST_TIME);
  await answering(page, entries);
  await render(page, {
    modules: [
      { region: 'top_left', module: 'fits' },
      { region: 'top_bar', module: 'crafting', options: { rotation_interval_seconds: 11 } },
    ],
  });

  const column = (await regionBoxes(page)).get('top_left')!;
  const turns = await turnsShown(page, entries.length, 11_000);
  const card = (await page.locator(CARD).boundingBox())!;

  expect(card.width, 'the card is one frame column wide').toBeCloseTo(column.right - column.left, 0);
  for (const [index, turn] of turns.entries()) {
    expect(turn.segments, `turn ${index} draws one segment per entry`).toBe(entries.length);
    expect(turn.lit, `turn ${index} lights its own segment`).toBe(index);
  }
  expect(turns[1].barVisible, 'the bar stays drawn on the failed turn').toBe(true);
});

test('shows that it is reading until its route answers, then why its route failed', async ({ page }) => {
  const REASON = 'The projects source did not answer.';
  const held = await heldReply(page);
  await render(page, placed());

  const loading = page.locator(`[data-region="middle_center"] ${LOADING}`);
  await expect(loading, 'the loading marker is drawn while the reply is held').toBeVisible();
  await expect(loading).not.toBeEmpty();

  held.release({ status: 503, data: { module: 'crafting', cause: 'upstream_unavailable', message: REASON } });

  await expect(page.locator(`[data-region="middle_center"] ${MODULE_UNAVAILABLE}`)).toContainText(REASON);
  await expect(page.locator(LOADING), 'and the loading marker is gone').toHaveCount(0);
});

test('stands down to nothing while the backend is unreachable, and stops asking it', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const entries = [project('Cabled hat', 0)];
  const whileServing = await answering(page, entries);
  await render(page, placed());
  await expect(page.locator(MODULE)).toBeVisible();
  expect(whileServing.urls.length, 'it asked while the backend was serving').toBeGreaterThan(0);

  const whileGone = await answering(page, entries);
  await render(page, placed(), 'frame', { healthz: 'abort' });

  await expect(page.locator(UNREACHABLE)).toBeVisible({ timeout: 2 * LIVENESS_INTERVAL_MS });
  await expect(page.locator(MODULE)).toHaveCount(0);

  const askedBeforeTheOutageWasKnown = whileGone.urls.length;
  await advanceHostClock(page, READ_INTERVAL_MS * 2);
  expect(whileGone.urls.length, 'it asked nothing further once the backend was gone').toBe(
    askedBeforeTheOutageWasKnown,
  );
});

test('fits its card inside a third-height region, the photo shrinking rather than overflowing', async ({ page }) => {
  await answering(page, [project('Cabled hat', 0)]);
  await render(page, placed({}, 'upper_third'));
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
