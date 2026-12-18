import { createServer, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

import type { Page, Request } from '@playwright/test';

import type { CraftingCraft, CraftingPayload, CraftingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { LIVENESS_INTERVAL_MS, LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../lib/liveness';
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

/** The page's read cadence for this module, as a literal (docs/contracts/module-contract.md § Cadence and TTL are chosen together). */
const READ_INTERVAL_MS = 5 * 60 * 1000;
const ALMOST = 10_000;
const HOST_TIME = new Date('2026-08-31T14:00:00Z');
const MEASURE_FRAME_MS = 100;

/** The photo host the publisher serves its images from; the page must never reach it (SRS073<!-- The crafting module fetches a photo only for a post in its craft's window, at an https address on its source's image host -->). */
const IMAGE_HOST = 'irepo.primecp.com';

/** The pixel a photo's bytes carry, told apart by position. */
function pixelAt(position: number): [number, number, number] {
  return [(position * 53) % 256, (position * 97 + 40) % 256, (position * 31 + 90) % 256];
}

/** A 1×1 BMP whose one pixel is `pixelAt(position)`: the page types it by the card's media type, and the browser decodes it by its bytes. */
function bmpAt(position: number): Buffer {
  const [red, green, blue] = pixelAt(position);
  const file = Buffer.alloc(58);
  file.write('BM');
  [[2, 58], [10, 54], [14, 40], [18, 1], [22, 1]].forEach(([at, value]) => file.writeUInt32LE(value, at));
  [[26, 1], [28, 24]].forEach(([at, value]) => file.writeUInt16LE(value, at));
  file.set([blue, green, red], 54);
  return file;
}

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** One place's reply: a project by its title, or the answer verbatim. */
type Staged = string | ModuleAnswer;

/** A place answered as having no project. */
const NO_PROJECT: ModuleAnswer = { status: 204, data: undefined };
/** A place answered with its feed's failure. */
const FAILED_FEED: ModuleAnswer = { status: 502, data: { module: 'crafting', cause: 'upstream-status', message: 'down' } satisfies UpstreamFailure };

/**
 * Stages the card route. `turns` is the rotation in display order: turn *i* is craft `i % 3`'s place
 * `⌊i/3⌋ + 1`, which is the order the page asks in. Each place answers a card titled by its turn,
 * with photo `bmpAt(i)`, or its answer verbatim.
 */
async function staging(page: Page, turns: readonly Staged[], { intervalS = 11 }: { intervalS?: number } = {}) {
  const options = {
    rotation_interval_seconds: intervalS,
    ...Object.fromEntries(
      CRAFTS.map((craft, index) => [
        craft,
        { count: turns.filter((_turn, at) => at % 3 === index).length, from_newest: 10 },
      ]),
    ),
  };
  const held = new Map<number, Promise<void>>();
  const served = await serveModuleData(page, async (_asked, body) => {
    const { craft, position } = body as CraftingRequest;
    const at = (position - 1) * 3 + CRAFTS.indexOf(craft);
    const waiting = held.get(at);
    held.delete(at);
    await waiting;
    const title = turns[at];
    return typeof title !== 'string'
      ? title
      : { status: 200, data: { title, mediaType: 'image/jpeg', photo: bmpAt(at).toString('base64') } satisfies CraftingPayload };
  });
  return {
    options,
    bodies: served.bodies as CraftingRequest[],
    /** Holds the next reply to the place of turn `at`, the read's last ask unless named, until the returned release is called. */
    heldReply(at = turns.length - 1) {
      let release!: () => void;
      held.set(at, new Promise<void>((resolve) => (release = resolve)));
      return release;
    },
  };
}

/** Holds the host clock, stages the turns, renders the module and awaits its first title. */
async function rotating(page: Page, turns: readonly Staged[], staged?: Parameters<typeof staging>[2]) {
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, turns, staged);
  await render(page, placed(rotation.options));
  await page.locator(`${MODULE} ${TITLE}`).first().waitFor({ state: 'attached' });
  return rotation;
}

function placed(options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: 'crafting', options }] };
}

/** The turn the card shows: its title, failure status, photo and bar, and where the title and photo sit. */
async function turnShown(page: Page) {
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
    // The one pixel of the photo drawn, or null where none is.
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

type Turn = Awaited<ReturnType<typeof turnShown>>;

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

/** The title of the next turn, the rotation advanced to it. */
async function nextTitle(page: Page): Promise<string> {
  await advanceHostClock(page, 11_000);
  return (await turnShown(page)).title;
}

test('TST092: draws the titles and photos its own route answered, and asks nothing else of anyone', async ({
  page,
  baseURL,
}) => {
  const traffic = watchTraffic(page);
  const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch']);
  await render(page, placed(rotation.options));

  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText('Cabled hat');
  const first = await turnShown(page);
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
  await rotating(page, ['old-0', 'old-1', 'old-2']);
  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText(/^old-/);

  await page.evaluate(() => {
    (window as unknown as { standing?: boolean }).standing = true;
  });
  const afterTheChange = await staging(page, ['new-0', 'new-1', 'new-2']);

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  expect(afterTheChange.bodies, 'it had not asked again before its interval was up').toEqual([]);
  await advanceHostClock(page, ALMOST);

  await expect(page.locator(`${MODULE} ${TITLE}`), 'the changed answer is shown').toHaveText(/^new-/);
  await expect.poll(() => afterTheChange.bodies.length, 'the read at the interval sends its three asks').toBe(3);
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
  await rotating(page, titles, { intervalS: NON_DEFAULT_INTERVAL_S });

  const turns = await turnsShown(page, titles.length, NON_DEFAULT_INTERVAL_S * 1000);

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
  await rotating(page, titled('old'));

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  const before = await turnIndex(page);
  expect((before + 1) % 5, 'the turn after the reply is not the first, so a restart tells').not.toBe(0);
  await staging(page, titled('new'));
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
  const rotation = await rotating(page, titled('turn'));

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  rotation.heldReply();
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

test('TST112: a place answering before the turn shown neither moves that turn nor is shown again after it', async ({ page }) => {
  const cold = await rotating(page, ['k1', FAILED_FEED, 'q1', 'k2', 's2', 'q2'], { intervalS: 120 });
  await expect.poll(() => cold.bodies.length, 'the first read asked every place').toBe(6);
  await advanceHostClock(page, 240_000 + ALMOST);
  const title = page.locator(`${MODULE} ${TITLE}`);
  await expect(title, 'the third turn, s1 left out while sewing has s2').toHaveText('k2');

  const warm = await staging(page, ['k1', 's1', 'q1', 'k2', 's2', 'q2'], { intervalS: 120 });
  await advanceHostClock(page, READ_INTERVAL_MS - 240_000);
  await expect.poll(() => warm.bodies.length, 'the next read asked every place, s1 answered').toBe(6);

  await expect(title, 's1 came back before the turn shown, which stays').toHaveText('k2');
  await advanceHostClock(page, 120_000);
  await expect(title, 'and the turn after it is the next place, not one shown again').toHaveText('s2');
});

const OVERFLOWING =
  'A very long heirloom double wedding ring quilt with hand appliqued borders in faded heritage florals and pieced sashing';

test('TST114: hands an overflowing title to the marquee, which moves it off its start, and leaves the next title, which its header holds, where it is', async ({ page }) => {
  await rotating(page, [OVERFLOWING, 'Cabled hat', 'Nine patch'], { intervalS: 120 });
  await page.clock.runFor(MEASURE_FRAME_MS);
  const title = page.locator(`${MODULE} ${TITLE}`);
  const column = title.locator('..');

  await expect(title, 'the title is registered with the marquee').toHaveAttribute('data-marquee');
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);
  expect(await column.evaluate((el) => el.scrollLeft), 'the title column has moved off its start').toBeGreaterThan(0);

  await page.clock.runFor(120_000);
  await page.clock.runFor(MEASURE_FRAME_MS);
  expect(await column.evaluate((el) => el.scrollWidth <= el.clientWidth), 'the next title fits its column').toBe(true);
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);
  expect(await column.evaluate((el) => el.scrollLeft), 'the title column is still at its start').toBe(0);
});

/** The wordings, by why a craft's first place has no project, are literals on purpose: deriving them from the module's own constants would pass on any wording. */
const WORDING = {
  none: { knitting: 'No knitting project to show', sewing: 'No sewing project to show', quilting: 'No quilting project to show' },
  failed: { knitting: 'Knitting feed unavailable', sewing: 'Sewing feed unavailable', quilting: 'Quilting feed unavailable' },
} as const;

for (const [name, turns] of [
  ['a failure between two projects is its own turn, in its place', ['Cabled hat', NO_PROJECT, 'Nine patch']],
  ['one craft with none and two failed feeds draw three turns', [NO_PROJECT, FAILED_FEED, FAILED_FEED]],
] as const satisfies readonly (readonly [string, readonly Staged[]])[]) {
  test(`TST115: ${name}`, async ({ page }) => {
    const rotation = await rotating(page, turns);

    const shown = await turnsShown(page, turns.length + 1, 11_000);

    expect(rotation.bodies, 'the page asked each place').toHaveLength(turns.length);
    turns.forEach((turn, index) => {
      if (typeof turn !== 'string') {
        expect(shown[index].status, `turn ${index} is its craft's failure, saying why`).toBe(WORDING[turn === NO_PROJECT ? 'none' : 'failed'][CRAFTS[index % 3]]);
      } else {
        expect(shown[index].title, `turn ${index} is the card handed`).toBe(turn);
        expect(shown[index].status, `turn ${index} shows no failure`).toBe('');
      }
    });
    expect(shown[turns.length].title, 'the turns are the ones handed, and no more').toBe(shown[0].title);
    expect(shown[turns.length].status, 'and none is invented').toBe(shown[0].status);
  });
}

test('wires its card to the frame column and its bar to the turn shown, the bar drawn on a failed turn', async ({
  page,
}) => {
  const turns = ['Cabled hat', NO_PROJECT, 'Nine patch'];
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, turns);
  await render(page, {
    modules: [
      { region: 'top_left', module: 'fits' },
      { region: 'top_bar', module: 'crafting', options: rotation.options },
    ],
  });

  const column = (await regionBoxes(page)).get('top_left')!;
  const shown = await turnsShown(page, turns.length, 11_000);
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
  const failing: ModuleAnswer = { status: 503, data: { module: 'crafting', cause: 'upstream_unavailable', message: REASON } satisfies UpstreamFailure };
  const rotation = await staging(page, [failing, failing, failing]);
  const release = rotation.heldReply();
  await render(page, placed(rotation.options));

  const loading = page.locator(`[data-region="middle_center"] ${LOADING}`);
  await expect(loading, 'the loading marker is drawn while the reply is held').toBeVisible();
  await expect(loading).not.toBeEmpty();

  release();

  await expect(page.locator(`[data-region="middle_center"] ${MODULE_UNAVAILABLE}`)).toContainText(REASON);
  await expect(page.locator(LOADING), 'and the loading marker is gone').toHaveCount(0);
});

test('stands down to nothing while the backend is unreachable, and stops asking it', async ({ page }) => {
  const turns = ['Cabled hat', 'Linen apron', 'Nine patch'];
  const whileServing = await rotating(page, turns);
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

test.describe('the box asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  for (const region of ['top_left', 'upper_third'] as const) {
    test(`TST154: asks for the box it draws each photo in, in device pixels, in ${region}, on a project's turn and a failed feed's`, async ({ page }) => {
      await holdHostClock(page, HOST_TIME);
      const rotation = await staging(page, ['Cabled hat', FAILED_FEED, 'Nine patch'], { intervalS: 200 });
      // The title's font answers late, so a first pass that does not wait for it measures another box.
      await page.route(/inter-latin-wght-normal.*\.woff2$/, async (route) => {
        await new Promise((resolve) => setTimeout(resolve, 1000));
        await route.continue();
      });
      await render(page, { edge_band: 24, modules: [{ region, module: 'crafting', options: rotation.options }] });
      await expect(page.locator(`${MODULE} [data-crafting-photo]`)).toHaveAttribute('src', /^blob:/);
      const photo = (await page.locator(`${MODULE} [data-crafting-photo]`).boundingBox())!;
      await advanceHostClock(page, 250_000);
      await expect(page.locator(`${MODULE} [data-card-status-label]`), 'sewing’s failed feed is the turn shown').toBeVisible();

      await advanceHostClock(page, READ_INTERVAL_MS - 250_000);
      await expect.poll(() => rotation.bodies.length, 'a second read, begun on the failed feed’s turn, asked').toBe(6);

      for (const body of rotation.bodies) {
        expect(body.width, `width ${body.width} against the drawn ${photo.width * 2}, rounded down to a whole pixel`).toBe(Math.floor(photo.width * 2));
        expect(body.height, `height ${body.height} against the drawn ${photo.height * 2}, rounded down to a whole pixel`).toBe(Math.floor(photo.height * 2));
      }
    });
  }
});

test('TST105: shows each project as its place answers, while the first place never answers and others fail or have none', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, ['k1', FAILED_FEED, NO_PROJECT, 'k2', 's2']);
  const release = [0, 1, 2, 3, 4].map((at) => rotation.heldReply(at));
  await render(page, placed(rotation.options));
  const loading = page.locator(`${MODULE} ${LOADING}`);
  await expect(loading, 'loading while no place has come back').toBeVisible();

  await advanceHostClock(page, REQUEST_TIMEOUT_MS);
  release.slice(1, 4).forEach((released) => released());

  await expect.poll(() => nextTitle(page), 'k2 is shown while s2 is still to answer').toBe('k2');
  await expect(loading, 'and the loading marker is gone').toHaveCount(0);
  release[4]();
  await expect.poll(() => nextTitle(page), 's2 is shown once it answers').toBe('s2');
  await expect(page.locator(MODULE_UNAVAILABLE), 'and the module is never unavailable').toHaveCount(0);
});

test('TST118: answers the display’s liveness asks in time while crafting’s asks are held open at the largest count', async ({ page }) => {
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
  await page.route(/\/(healthz|api\/crafting)$/, (route) => route.continue({ url: origin + new URL(route.request().url()).pathname }));
  const sixteen = { count: 16, from_newest: 16 };
  await render(page, placed({ knitting: sixteen, sewing: sixteen, quilting: sixteen }), 'frame', { healthz: 'network' });
  await expect.poll(() => held.length, 'crafting’s asks reach the backend and are held open').toBeGreaterThan(0);
  const watchedFrom = Date.now();

  await page.waitForTimeout(3 * LIVENESS_INTERVAL_MS);
  const watched = [...asks.values()].filter((ask) => ask.started >= watchedFrom);
  const settled = watched.filter((ask) => ask.started + LIVENESS_TIMEOUT_MS <= Date.now());
  expect(settled.length, 'liveness asks were made across three intervals while crafting’s are held').toBeGreaterThanOrEqual(2);
  for (const ask of settled) {
    expect(ask.failure ?? null, 'the ask was not cut off or refused').toBeNull();
    expect(ask.ended, 'the ask was answered').toBeDefined();
    expect(ask.ended! - ask.started, 'the ask was answered within its deadline').toBeLessThan(LIVENESS_TIMEOUT_MS);
  }
  await expect(page.locator(UNREACHABLE), 'the display judged the backend there throughout').toHaveCount(0);
});
