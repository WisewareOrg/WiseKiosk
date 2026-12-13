import { readFileSync } from 'node:fs';
import { crc32, deflateSync } from 'node:zlib';

import type { Page } from '@playwright/test';

import type { CraftingEntry, CraftingRequest } from '../../lib/boundary/client';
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

/** The photo host the publisher serves its images from; the page must never reach it (SRS073<!-- The crafting module takes its projects from one external craft-project source, and their photos only from that source's image host -->). */
const IMAGE_HOST = 'irepo.primecp.com';

const SELECTION = JSON.parse(
  readFileSync(new URL('../../../../backend/internal/modules/crafting/testdata/selection.json', import.meta.url), 'utf8'),
) as { rows: { perDay: number; fromNewest: number; titles: string[] }[] };

function chunk(type: string, data: Buffer): Buffer {
  const [length, check] = [Buffer.alloc(4), Buffer.alloc(4)];
  const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
  length.writeUInt32BE(data.length);
  check.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, check]);
}

/** A 1×1 PNG `data:` URI told apart by position. */
function photoAt(position: number): string {
  const header = Buffer.from([0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0]);
  const pixel = Buffer.from([0, (position * 53) % 256, (position * 97 + 40) % 256, (position * 31 + 90) % 256]);
  const png = Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(pixel)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
  return `data:image/png;base64,${png.toString('base64')}`;
}

function project(title: string, position: number): CraftingEntry {
  return { available: true, title, photo: photoAt(position) };
}

function failure(message: string): CraftingEntry {
  return { available: false, message };
}

function placed(options: Record<string, unknown> = {}, region = 'middle_center'): Fixture {
  return { modules: [{ region, module: 'crafting', options }] };
}

type Staged = Partial<Record<CraftingRequest['craft'], readonly CraftingEntry[]>>;

/**
 * Stages the route: craft c, slot k answers the k-th entry of c's list while k is inside it, and
 * no entry past it or for a craft not given. A function answers for the stages that compute theirs.
 */
async function answering(page: Page, staged: Staged | ((body: CraftingRequest) => ModuleAnswer)) {
  return serveModuleData(page, (_asked, body) => {
    const asked = body as CraftingRequest;
    if (typeof staged === 'function') return staged(asked);
    const chosen = staged[asked.craft]?.[asked.slot];
    return { status: 200, data: chosen === undefined ? {} : { entry: chosen } };
  });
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
  links: number;
  segments: number;
  lit: number;
  barVisible: boolean;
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
      titleBottom: title.getBoundingClientRect().bottom,
      photoTop: photo?.getBoundingClientRect().top ?? null,
    };
  });
}

/** The largest count and window the schema admits, so a list staged on a craft is asked in full. */
const LARGEST = { per_day: 16, from_newest: 16 };

/** Holds the host clock, stages each craft's entries, renders the module at `intervalS`, awaits its first title. */
async function rotating(page: Page, staged: Staged, intervalS: number) {
  await holdHostClock(page, HOST_TIME);
  await answering(page, staged);
  await render(
    page,
    placed({ rotation_interval_seconds: intervalS, knitting: LARGEST, sewing: LARGEST, quilting: LARGEST }),
  );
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
  await answering(page, { knitting: entries });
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
    reached.filter((url) => url.hostname === IMAGE_HOST).map((url) => url.href),
    'none to the photo host',
  ).toEqual([]);
  expect(channelsBeyondTheTier(traffic, baseURL), 'no channel opens').toEqual([]);
});

type Pair = { perDay: number; fromNewest: number };

/** The config options that place each craft's own count and window. */
function perCraft(pairs: Record<'knitting' | 'sewing' | 'quilting', Pair>) {
  return Object.fromEntries(
    Object.entries(pairs).map(([craft, pair]) => [craft, { per_day: pair.perDay, from_newest: pair.fromNewest }]),
  );
}

const sameForEveryCraft = (pair: Pair) => ({ knitting: pair, sewing: pair, quilting: pair });

for (const row of SELECTION.rows) {
  test(`TST096: posts ${row.perDay} of the newest ${row.fromNewest} for every craft and draws what the stage selects for that pair`, async ({
    page,
  }) => {
    const served = await answering(page, (body) => {
      const staged = SELECTION.rows.find(
        (known) => known.perDay === body.perDay && known.fromNewest === body.fromNewest,
      );
      if (staged === undefined) {
        return { status: 500, data: { module: 'crafting', cause: 'unstaged', message: 'no staged answer for this pair' } };
      }
      const chosen = body.craft === 'knitting' ? staged.titles[body.slot] : undefined;
      return {
        status: 200,
        data: chosen === undefined ? {} : { entry: project(chosen, body.slot) },
      };
    });
    await holdHostClock(page, HOST_TIME);
    await render(page, placed(perCraft(sameForEveryCraft(row))));

    const turns = await turnsShown(page, row.titles.length, 11_000);

    expect(
      new Set((served.bodies as CraftingRequest[]).map(({ perDay, fromNewest }) => `${perDay}/${fromNewest}`)),
      'every posted body carries the configured pair',
    ).toEqual(new Set([`${row.perDay}/${row.fromNewest}`]));
    expect(
      turns.map((turn) => turn.title),
      'the titles drawn over a full rotation are the stage’s for that pair',
    ).toEqual(row.titles);
  });
}

test('TST107: shows a changed answer within one read interval, without a reload', async ({ page }) => {
  await rotating(page, { knitting: [project('old-0', 0), project('old-1', 1)] }, 11);
  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText(/^old-/);

  await page.evaluate(() => {
    (window as unknown as { standing?: boolean }).standing = true;
  });
  const afterTheChange = await answering(page, {
    knitting: [project('new-0', 0), project('new-1', 1), project('new-2', 2)],
  });

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  expect(afterTheChange.urls, 'it had not asked again before its interval was up').toEqual([]);
  await advanceHostClock(page, ALMOST);

  await expect(page.locator(`${MODULE} ${TITLE}`), 'the changed answer is shown').toHaveText(/^new-/);
  expect((await turnShown(page)).segments, 'the bar counts the grown reply').toBe(3);
  expect(
    afterTheChange.bodies.filter((body) => (body as CraftingRequest).slot === 0),
    'one read asked each of the three crafts for slot 0 once',
  ).toHaveLength(3);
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
    await rotating(page, { knitting: entries }, intervalS);

    const turns = await turnsShown(page, entries.length, intervalS * 1000);

    entries.forEach((entry, index) => {
      const turn = turns[index];
      expect(turn.title, `turn ${index} is the entry handed at ${index}`).toBe(entry.title);
      expect(turn.srcs, `turn ${index} draws no image but its own photo`).toEqual([entry.photo]);
      // The section label's text-transform uppercases what `innerText` reads.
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
  await rotating(page, { knitting: titled('old') }, 11);

  await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
  const before = await turnIndex(page);
  expect((before + 1) % 5, 'the turn after the reply is not the first, so a restart tells').not.toBe(0);
  await answering(page, { knitting: titled('new') });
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
  await rotating(page, { knitting: entries }, 11);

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
  await rotating(page, { knitting: [project(OVERFLOWING, 0)] }, 120);
  await page.clock.runFor(MEASURE_FRAME_MS);
  const title = page.locator(`${MODULE} ${TITLE}`);
  const column = title.locator('..');

  await expect(title, 'the title is registered with the marquee').toHaveAttribute('data-marquee');
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);

  expect(await column.evaluate((el) => el.scrollLeft), 'the title column has moved off its start').toBeGreaterThan(0);
});

const SEWING_FAILED = failure('Sewing has nothing to show today.');

for (const [name, staged, entries] of [
  [
    'a failure between two projects is its own turn, in its place, its reason verbatim',
    { knitting: [project('Cabled hat', 0)], sewing: [SEWING_FAILED], quilting: [project('Nine patch', 2)] },
    [project('Cabled hat', 0), SEWING_FAILED, project('Nine patch', 2)],
  ],
  [
    'three failures draw three turns',
    {
      knitting: [failure('Knitting is unavailable.')],
      sewing: [failure('Sewing is unavailable.')],
      quilting: [failure('Quilting is unavailable.')],
    },
    [failure('Knitting is unavailable.'), failure('Sewing is unavailable.'), failure('Quilting is unavailable.')],
  ],
  [
    'a craft with no entry draws no turn',
    { knitting: [project('Cabled hat', 0)], quilting: [project('Nine patch', 1)] },
    [project('Cabled hat', 0), project('Nine patch', 1)],
  ],
] as const) {
  test(`TST115: ${name}`, async ({ page }) => {
    await rotating(page, staged, 11);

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
  await answering(page, { knitting: [entries[0]], sewing: [entries[1]], quilting: [entries[2]] });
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
  const whileServing = await answering(page, { knitting: entries });
  await render(page, placed());
  await expect(page.locator(MODULE)).toBeVisible();
  expect(whileServing.urls.length, 'it asked while the backend was serving').toBeGreaterThan(0);

  const whileGone = await answering(page, { knitting: entries });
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
  await answering(page, { knitting: [project('Cabled hat', 0)] });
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
