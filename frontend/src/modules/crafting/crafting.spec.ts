import { readFileSync } from 'node:fs';
import { deflateSync } from 'node:zlib';

import type { Page } from '@playwright/test';

import type { CraftingEntry, CraftingRequest } from '../../lib/boundary/client';
import { LIVENESS_INTERVAL_MS } from '../../lib/liveness';
import { HOLD_END_S, HOLD_HOME_S, MARQUEE_PX_PER_S } from '../../lib/marquee/marquee-clock';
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

/** Every case answers the module's route from the test, never a real source. */

const MODULE = '[data-crafting]';
const CARD = `${MODULE} [data-card]`;
const TITLE = '[data-crafting-title]';
const LOADING = '[data-module-loading]';
const MODULE_UNAVAILABLE = '[data-module-unavailable]';
const UNREACHABLE = '[data-backend-unreachable]';

/** The page's read cadence for this module, as a literal (SRS082<!-- The projects the crafting module chooses from are no more than twenty-four hours and five minutes behind its source -->; the page's request timeout and read cadence are framework behaviour, not crafting's). */
const READ_INTERVAL_MS = 5 * 60 * 1000;
const ALMOST = 10_000;
const HOST_TIME = new Date('2026-08-31T14:00:00Z');
const MEASURE_FRAME_MS = 100;

/** The photo host the publisher serves its images from; the page must never reach it (SRS073<!-- The crafting module takes its projects from one external craft-project source, and their photos only from that source's image host -->). */
const IMAGE_HOST = 'irepo.primecp.com';

const SELECTION = JSON.parse(
  readFileSync(new URL('../../../../backend/internal/modules/crafting/testdata/selection.json', import.meta.url), 'utf8'),
) as { rows: { perDay: number; fromNewest: number; titles: string[] }[] };

function crc32(bytes: Buffer): number {
  let crc = 0xffffffff;
  for (const byte of bytes) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit += 1) {
      crc = crc & 1 ? (crc >>> 1) ^ 0xedb88320 : crc >>> 1;
    }
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function chunk(type: string, data: Buffer): Buffer {
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length);
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  const check = Buffer.alloc(4);
  check.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, check]);
}

/** A 1×1 PNG `data:` URI whose colour is told apart by position. */
function photoAt(position: number): string {
  const header = Buffer.alloc(13);
  header.writeUInt32BE(1, 0);
  header.writeUInt32BE(1, 4);
  header.set([8, 2, 0, 0, 0], 8);
  const pixel = Buffer.from([0, (position * 53) % 256, (position * 97 + 40) % 256, (position * 31 + 90) % 256]);
  const png = Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(pixel)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
  return `data:image/png;base64,${png.toString('base64')}`;
}

/** A project at `position` in the test's payload, its photo told apart from every other by `src`. */
function project(title: string, position: number): CraftingEntry {
  return { available: true, title, photo: photoAt(position) };
}

function failure(message: string): CraftingEntry {
  return { available: false, message };
}

function placed(options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: 'crafting', options }] };
}

/** Answers the route with `entries`, or with whatever the function makes of the request it was posted. */
async function answering(page: Page, entries: CraftingEntry[] | ((body: CraftingRequest) => ModuleAnswer)) {
  return serveModuleData(page, (_asked, body) =>
    typeof entries === 'function' ? entries(body as CraftingRequest) : { status: 200, data: { entries } },
  );
}

/** A route that answers only once the returned `release` is called. */
async function heldReply(page: Page) {
  let release!: (answer: ModuleAnswer) => void;
  const answer = new Promise<ModuleAnswer>((resolve) => {
    release = resolve;
  });
  await page.route('**/api/crafting', async (route) => {
    const answered = await answer;
    await route.fulfill({
      status: answered.status,
      contentType: 'application/json',
      body: JSON.stringify(answered.data),
    });
  });
  return { release };
}

interface Turn {
  title: string;
  status: string;
  cardText: string;
  srcs: string[];
  links: number;
  segments: number;
  lit: number;
  barVisible: boolean;
  card: { width: number; height: number };
  titleBottom: number;
  photoTop: number | null;
}

async function turnShown(page: Page): Promise<Turn> {
  return page.evaluate(() => {
    const card = document.querySelector<HTMLElement>('[data-crafting] [data-card]')!;
    const title = card.querySelector('[data-crafting-title]')!;
    const photo = card.querySelector('[data-crafting-photo]');
    const bar = card.querySelector('[data-progress]');
    const segments = [...card.querySelectorAll('[data-progress-segment]')].filter(
      (segment) => getComputedStyle(segment).display !== 'none',
    );
    const box = card.getBoundingClientRect();
    return {
      title: title.textContent ?? '',
      status: card.querySelector('[data-card-status-label]')?.textContent ?? '',
      cardText: card.innerText,
      srcs: [...document.querySelectorAll('[data-crafting] img')].flatMap((img) => img.getAttribute('src') ?? []),
      links: card.querySelectorAll('a').length,
      segments: segments.length,
      lit: segments.findIndex((segment) => segment.classList.contains('filled')),
      barVisible:
        bar !== null && getComputedStyle(bar).visibility === 'visible' && bar.getBoundingClientRect().height > 0,
      card: { width: box.width, height: box.height },
      titleBottom: title.getBoundingClientRect().bottom,
      photoTop: photo?.getBoundingClientRect().top ?? null,
    };
  });
}

/** Holds the host clock, answers the route with `entries`, renders the module at `intervalS`, awaits its first title. */
async function rotating(page: Page, entries: CraftingEntry[], intervalS: number) {
  await holdHostClock(page, HOST_TIME);
  await answering(page, entries);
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

/** The title column's `scrollLeft` sampled across one marquee cycle, on the held clock. */
async function titleOffsets(page: Page) {
  const column = page.locator(`${MODULE} ${TITLE}`).locator('..');
  await page.clock.runFor(MEASURE_FRAME_MS);
  const overflow = await column.evaluate((el) => el.scrollWidth - el.clientWidth);
  const cycleMs = (HOLD_HOME_S + Math.max(overflow, 0) / MARQUEE_PX_PER_S + HOLD_END_S) * 1000;
  let max = 0;
  let last = 0;
  for (let driven = 0; driven < cycleMs + 1000; driven += 250) {
    await page.clock.runFor(250);
    last = await column.evaluate((el) => el.scrollLeft);
    max = Math.max(max, last);
  }
  return { max, last, overflow };
}

const POSTED = (perDay: number, fromNewest: number) => ({
  knitting: { perDay, fromNewest },
  sewing: { perDay, fromNewest },
  quilting: { perDay, fromNewest },
});

test('TST092: draws the titles and photos its own route answered, and asks nothing else of anyone', async ({
  page,
  baseURL,
}) => {
  const entries = [project('Cabled hat', 0), project('Linen apron', 1), project('Nine patch', 2)];
  const traffic = watchTraffic(page);
  await answering(page, entries);
  await render(page, placed());

  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText('Cabled hat');
  await expect(page.locator(`${MODULE} [data-crafting-photo]`)).toHaveAttribute('src', entries[0].photo!);

  expect([...new Set(asksBeyondTheShell(traffic))], 'the one ask beyond the shell').toEqual(['/api/crafting']);
  const reached = traffic.requests
    .map((request) => new URL(request.url))
    .filter((url) => url.protocol === 'http:' || url.protocol === 'https:');
  expect(
    reached.filter((url) => url.origin !== new URL(baseURL!).origin).map((url) => url.href),
    'no request of any type goes to another origin',
  ).toEqual([]);
  expect(
    reached.filter((url) => url.host.includes(IMAGE_HOST)).map((url) => url.href),
    'none to the photo host',
  ).toEqual([]);
  expect(channelsBeyondTheTier(traffic, baseURL), 'no channel opens').toEqual([]);
});

for (const row of SELECTION.rows) {
  test(`TST096: posts ${row.perDay} of the newest ${row.fromNewest} for every craft and draws what the stage selects for that pair`, async ({
    page,
  }) => {
    const served = await answering(page, (body) => {
      const staged = SELECTION.rows.find(
        (known) => known.perDay === body.knitting.perDay && known.fromNewest === body.knitting.fromNewest,
      );
      return staged === undefined
        ? { status: 500, data: { module: 'crafting', cause: 'unstaged', message: 'no staged answer for this pair' } }
        : { status: 200, data: { entries: staged.titles.map((title, position) => project(title, position)) } };
    });
    await holdHostClock(page, HOST_TIME);
    await render(
      page,
      placed({
        knitting: { per_day: row.perDay, from_newest: row.fromNewest },
        sewing: { per_day: row.perDay, from_newest: row.fromNewest },
        quilting: { per_day: row.perDay, from_newest: row.fromNewest },
      }),
    );

    const turns = await turnsShown(page, row.titles.length, 11_000);

    expect(served.bodies[0], 'the posted body carries the configured pair for each craft').toEqual(
      POSTED(row.perDay, row.fromNewest),
    );
    expect(
      turns.map((turn) => turn.title),
      'the titles drawn over a full rotation are the stage’s for that pair',
    ).toEqual(row.titles);
  });
}

const PER_CRAFT = {
  knitting: { perDay: 2, fromNewest: 3 },
  sewing: { perDay: 3, fromNewest: 5 },
  quilting: { perDay: 4, fromNewest: 6 },
};

test('TST096 each craft: posts each craft its own count and window', async ({ page }) => {
  const served = await answering(page, [project('Cabled hat', 0)]);
  await holdHostClock(page, HOST_TIME);
  await render(
    page,
    placed(
      Object.fromEntries(
        Object.entries(PER_CRAFT).map(([craft, pair]) => [craft, { per_day: pair.perDay, from_newest: pair.fromNewest }]),
      ),
    ),
  );

  await expect.poll(() => served.bodies.length, { message: 'the page posted its first read' }).toBeGreaterThan(0);
  expect(served.bodies[0], 'the posted body carries each craft’s own count and window').toEqual(PER_CRAFT);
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
  expect(afterTheChange.urls, 'the reading was asked for again').toHaveLength(1);
  expect(
    await page.evaluate(() => (window as unknown as { standing?: boolean }).standing),
    'the page never reloaded',
  ).toBe(true);
});

for (const intervalS of [11, 17]) {
  test(`TST112: shows one project at a time, in the order handed, each ${intervalS} s, its title over its own photo`, async ({
    page,
  }) => {
    const entries = [project('Cabled hat', 0), project('Linen apron', 1), project('Nine patch', 2)];
    await rotating(page, entries, intervalS);

    const turns = await turnsShown(page, entries.length, intervalS * 1000);

    entries.forEach((entry, index) => {
      const turn = turns[index];
      expect(turn.title, `turn ${index} is the entry handed at ${index}`).toBe(entry.title);
      expect(turn.srcs, `turn ${index} draws no image but its own photo`).toEqual([entry.photo]);
      // The section label's text-transform uppercases what `innerText` reads, so the text is compared folded.
      expect(turn.cardText.trim().toLowerCase(), `turn ${index} says nothing but its title`).toBe(
        entry.title!.toLowerCase(),
      );
      expect(turn.links, `turn ${index} holds no link`).toBe(0);
      expect(turn.titleBottom, `turn ${index}'s title sits over its photo`).toBeLessThanOrEqual(turn.photoTop!);
    });
  });
}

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

const FITS = 'Hat';
const OVERFLOWING =
  'A very long heirloom double wedding ring quilt with hand appliqued borders in faded heritage florals and pieced sashing';

for (const [name, title, overflows] of [
  ['an overflowing title is revealed to its end and returns', OVERFLOWING, true],
  ['a title that fits never moves', FITS, false],
] as const) {
  test(`TST114: ${name}`, async ({ page }) => {
    await rotating(page, [project(title, 0)], 120);

    const offsets = await titleOffsets(page);

    expect(offsets.overflow > 0, 'the fixture title overflows exactly when the row says it should').toBe(overflows);
    expect(offsets.max, `the furthest the title scrolled, against the ${offsets.overflow} px it does not show`).toBe(
      offsets.overflow,
    );
    expect(offsets.last, 'the title is home again at the cycle’s end').toBe(0);
  });
}

for (const [name, entries] of [
  [
    'a failure between two projects is its own turn, in its place, its reason verbatim',
    [project('Cabled hat', 0), failure('Sewing has nothing to show today.'), project('Nine patch', 2)],
  ],
  [
    'three failures draw three turns',
    [failure('Knitting is unavailable.'), failure('Sewing is unavailable.'), failure('Quilting is unavailable.')],
  ],
  [
    'a craft with no entry draws no turn',
    [project('Cabled hat', 0), project('Nine patch', 1)],
  ],
] as const) {
  test(`TST115: ${name}`, async ({ page }) => {
    await rotating(page, [...entries], 11);

    const turns = await turnsShown(page, entries.length + 1, 11_000);

    entries.forEach((entry, index) => {
      const turn = turns[index];
      if (entry.available) {
        expect(turn.title, `turn ${index} is the project handed`).toBe(entry.title);
        expect(turn.status, `turn ${index} shows no failure`).toBe('');
      } else {
        expect(turn.status, `turn ${index} is the failure handed, verbatim`).toBe(entry.message);
        expect(turn.cardText.toLowerCase(), `turn ${index} draws that reason`).toContain(entry.message!.toLowerCase());
      }
    });
    expect(turns[entries.length].title, 'the turns are the entries handed, and no more').toBe(turns[0].title);
    expect(turns[entries.length].status, 'and none is invented').toBe(turns[0].status);
  });
}

test('holds its card one frame column wide and one size on every turn, its bar drawn and lit at the turn shown, a failed turn included', async ({
  page,
}) => {
  const entries = [project('Cabled hat', 0), failure('Sewing has nothing to show today.'), project('Nine patch', 2)];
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

  expect(turns[0].card.width, 'the card is one frame column wide').toBeCloseTo(column.right - column.left, 0);
  for (const [index, turn] of turns.entries()) {
    expect(turn.card, `turn ${index} holds the first turn's box`).toEqual({
      width: expect.closeTo(turns[0].card.width, 0),
      height: expect.closeTo(turns[0].card.height, 0),
    });
    expect(turn.segments, `turn ${index} draws one segment per entry, under a larger capacity`).toBe(entries.length);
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
  await expect(page.locator(MODULE_UNAVAILABLE)).toHaveCount(0);
  await expect(page.locator(LOADING)).toHaveCount(0);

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

  // The card's own box is stretched to the region by the frame; what overflows it, were its body not
  // allowed to give height up, is its content, so each part is held to the region's box.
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
