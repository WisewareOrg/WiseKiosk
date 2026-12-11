import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { deflateSync } from 'node:zlib';

import type { Locator, Page } from '@playwright/test';

import type { CraftingEntry, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import { LIVENESS_INTERVAL_MS } from '../../lib/liveness';
import { HOLD_END_S, HOLD_HOME_S, MARQUEE_PX_PER_S } from '../../lib/marquee/marquee-clock';
import type { ModuleAnswer } from '../../lib/payload';
import {
  advanceHostClock,
  asksBeyondTheShell,
  expect,
  holdHostClock,
  regionBoxes,
  render,
  serveLiveness,
  serveModuleData,
  test,
  watchTraffic,
  type Box,
  type Fixture,
} from '../../../tests/render/harness';

/**
 * Every case answers the module's route from the test, never a real source. The stage answers the
 * posted count and window from the one payload fixture the backend's shaping test also reads
 * (`backend/internal/modules/crafting/testdata/shared-payload.json`), so the page is driven by what
 * the real shaping selects rather than by a second implementation of selection.
 */

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const;
type Craft = (typeof CRAFTS)[number];

interface SharedRow {
  perDay: number;
  fromNewest: number;
  date: string;
  titles: Record<Craft, string[]>;
}

const SHARED_ROWS = (
  JSON.parse(
    readFileSync(
      fileURLToPath(new URL('../../../../backend/internal/modules/crafting/testdata/shared-payload.json', import.meta.url)),
      'utf8',
    ),
  ) as { rows: SharedRow[] }
).rows;

const DAY = '2026-12-10';

const READ_INTERVAL_MS = 5 * 60 * 1000;

const HOST_TIME = new Date(`${DAY}T12:00:00Z`);

/** Driven time for the marquee's measurement frame, which `page.clock` holds queued. */
const MEASURE_FRAME_MS = 100;

/** A rotation interval no read lands inside, so a test of the turn alone is not also one of a read. */
const LONG_INTERVAL_S = 3600;

const CARD = '[data-card]';
const HEADER = '[data-card-header]';
const STATUS = '[data-card-status]';
const STATUS_LABEL = '[data-card-status-label]';
const PHOTO = `${CARD} img`;
const SEGMENT = '[data-progress-segment]';
const MODULE_UNAVAILABLE = '[data-module-unavailable]';
const BACKEND_UNREACHABLE = '[data-backend-unreachable]';

/** A solid-colour PNG a browser decodes, its colour taken from `seed`, so each project has its own photo. */
function pngOf(seed: string): string {
  let hash = 2166136261;
  for (const char of seed) {
    hash = Math.imul(hash ^ char.charCodeAt(0), 16777619) >>> 0;
  }
  const crcTable = Array.from({ length: 256 }, (_unused, n) => {
    let c = n;
    for (let k = 0; k < 8; k += 1) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    return c >>> 0;
  });
  const crc32 = (bytes: Buffer): number => {
    let c = 0xffffffff;
    for (const byte of bytes) c = crcTable[(c ^ byte) & 0xff]! ^ (c >>> 8);
    return (c ^ 0xffffffff) >>> 0;
  };
  const chunk = (type: string, data: Buffer): Buffer => {
    const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
    const length = Buffer.alloc(4);
    length.writeUInt32BE(data.length);
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(body));
    return Buffer.concat([length, body, crc]);
  };
  const size = 8;
  const header = Buffer.alloc(13);
  header.writeUInt32BE(size, 0);
  header.writeUInt32BE(size, 4);
  header.set([8, 2, 0, 0, 0], 8);
  const pixel = [hash & 0xff, (hash >>> 8) & 0xff, (hash >>> 16) & 0xff];
  const row = Buffer.from([0, ...Array.from({ length: size }, () => pixel).flat()]);
  const raw = Buffer.concat(Array.from({ length: size }, () => row));
  const file = Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', header),
    chunk('IDAT', deflateSync(raw)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
  return `data:image/png;base64,${file.toString('base64')}`;
}

function project(title: string): CraftingEntry {
  return { available: true, title, photo: pngOf(title) };
}

function failure(message: string): CraftingEntry {
  return { available: false, message };
}

function reply(entries: CraftingEntry[]): ModuleAnswer {
  return { status: 200, data: { entries } satisfies CraftingPayload };
}

/**
 * What the stage answers a posted count and window with: each craft's selected titles from the shared
 * fixture's row for that craft's (count, window) on `DAY`, interleaved by position, knitting then
 * sewing then quilting within each round.
 */
function stagedEntries(asked: CraftingRequest): CraftingEntry[] {
  const chosen = CRAFTS.map((craft) => {
    const row = SHARED_ROWS.find(
      (candidate) =>
        candidate.date === DAY &&
        candidate.perDay === asked[craft].perDay &&
        candidate.fromNewest === asked[craft].fromNewest,
    );
    if (row === undefined) {
      throw new Error(`no staged row for ${craft} at ${JSON.stringify(asked[craft])}`);
    }
    return row.titles[craft];
  });
  const rounds = Math.max(...chosen.map((titles) => titles.length));
  const entries: CraftingEntry[] = [];
  for (let round = 0; round < rounds; round += 1) {
    for (const titles of chosen) {
      const title = titles[round];
      if (title !== undefined) entries.push(project(title));
    }
  }
  return entries;
}

function stage(): (asked: URL, body: unknown) => ModuleAnswer {
  return (_asked, body) => reply(stagedEntries(body as CraftingRequest));
}

interface Feed {
  perDay: number;
  fromNewest: number;
}

/** A placement of the module; a key left undefined is left out, so the configuration's default applies. */
function placed(
  {
    interval,
    knitting,
    sewing,
    quilting,
  }: { interval?: number; knitting?: Feed; sewing?: Feed; quilting?: Feed } = {},
  region = 'top_center',
): Fixture {
  const feed = (value: Feed) => ({ per_day: value.perDay, from_newest: value.fromNewest });
  return {
    modules: [
      {
        region,
        module: 'crafting',
        options: {
          ...(interval === undefined ? {} : { rotation_interval_seconds: interval }),
          ...(knitting === undefined ? {} : { knitting: feed(knitting) }),
          ...(sewing === undefined ? {} : { sewing: feed(sewing) }),
          ...(quilting === undefined ? {} : { quilting: feed(quilting) }),
        },
      },
    ],
  };
}

const EVERY: (feed: Feed) => { knitting: Feed; sewing: Feed; quilting: Feed } = (feed) => ({
  knitting: feed,
  sewing: feed,
  quilting: feed,
});

const ONE_EACH: Feed = { perDay: 1, fromNewest: 1 };
const TWO_OF_SIX: Feed = { perDay: 2, fromNewest: 6 };
const THREE_OF_EIGHT: Feed = { perDay: 3, fromNewest: 8 };

/** The titles the shared fixture selects at (1, 1) on `DAY`, in the order the stage interleaves them. */
const ONE_EACH_TITLES = ['Hourglass Cable Stitch', 'Wrap Skirt in One Hour', 'Winter Star Block'];

const title = (page: Page): Locator => page.locator(`${CARD} ${HEADER}`);
const photo = (page: Page): Locator => page.locator(PHOTO);

async function bar(page: Page): Promise<{ total: number; visible: number; lit: number[] }> {
  return page.locator(`${CARD} ${SEGMENT}`).evaluateAll((segments) => {
    const shown = segments.filter((segment) => getComputedStyle(segment).display !== 'none');
    return {
      total: segments.length,
      visible: shown.length,
      lit: shown.flatMap((segment, index) => (segment.className.includes('filled') ? [index] : [])),
    };
  });
}

/** Waits for the card's photos to be decoded, so a layout read is not of a frame still waiting on one. */
async function photosDrawn(page: Page): Promise<void> {
  await expect
    .poll(() => page.locator(PHOTO).evaluateAll((images) => images.every((image) => (image as HTMLImageElement).naturalWidth > 0)))
    .toBe(true);
}

/** One turn shown: the header's title over the reply's own photo for it. */
async function expectTurn(page: Page, entry: CraftingEntry, label: string): Promise<void> {
  await expect(title(page), `${label}: the title`).toHaveText(entry.title ?? '');
  await expect(photo(page), `${label}: the photo from the reply`).toHaveAttribute('src', entry.photo ?? '');
}

test('TST096: posts the count and window each craft is configured with, whatever they are', async ({ page }) => {
  const served = await serveModuleData(page, stage());
  await render(
    page,
    placed({ interval: 12, knitting: THREE_OF_EIGHT, sewing: TWO_OF_SIX, quilting: ONE_EACH }),
  );
  await expect(title(page)).toHaveText(/\S/);

  expect(served.bodies[0], 'each craft carries its own count and window, under the boundary schema’s names').toEqual({
    knitting: { perDay: 3, fromNewest: 8 },
    sewing: { perDay: 2, fromNewest: 6 },
    quilting: { perDay: 1, fromNewest: 1 },
  } satisfies CraftingRequest);
});

test('TST096: posts the schema’s default count and window when the placement configures none', async ({ page }) => {
  const served = await serveModuleData(page, () => reply([project('Any Project')]));
  await render(page, placed());
  await expect(title(page)).toHaveText('Any Project');

  expect(served.bodies[0]).toEqual({
    knitting: { perDay: 4, fromNewest: 30 },
    sewing: { perDay: 4, fromNewest: 30 },
    quilting: { perDay: 4, fromNewest: 30 },
  } satisfies CraftingRequest);
});

for (const [name, feed] of [
  ['two a day from the six newest', TWO_OF_SIX],
  ['three a day from the eight newest', THREE_OF_EIGHT],
  ['one a day from the newest', ONE_EACH],
] as const) {
  test(`TST096: draws the projects the stage selects for ${name}`, async ({ page }) => {
    await holdHostClock(page, HOST_TIME);
    const served = await serveModuleData(page, stage());
    await render(page, placed({ interval: 12, ...EVERY(feed) }));
    await expect(title(page)).toHaveText(/\S/);

    expect(served.bodies[0]).toEqual({
      knitting: feed,
      sewing: feed,
      quilting: feed,
    } satisfies CraftingRequest);

    const expected = stagedEntries(served.bodies[0] as CraftingRequest);
    expect(expected.length, 'the stage selected the count asked of each craft').toBe(3 * feed.perDay);
    for (const [index, entry] of expected.entries()) {
      await expectTurn(page, entry, `turn ${index}`);
      await advanceHostClock(page, 12_000);
    }
  });
}

test('TST096: draws the titles the shared fixture selects at one a day from the newest, in the interleave order', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, stage());
  await render(page, placed({ interval: 12, ...EVERY(ONE_EACH) }));

  const drawn: string[] = [];
  for (let turn = 0; turn < ONE_EACH_TITLES.length; turn += 1) {
    await expect(title(page)).toHaveText(/\S/);
    drawn.push((await title(page).textContent())?.trim() ?? '');
    await advanceHostClock(page, 12_000);
  }
  expect(drawn).toEqual(ONE_EACH_TITLES);
});

for (const interval of [12, 20]) {
  test(`TST112: shows one project at a time in the order handed, advancing every ${interval} s`, async ({ page }) => {
    const handed = [project('First Project'), project('Second Project'), project('Third Project')];
    await holdHostClock(page, HOST_TIME);
    await serveModuleData(page, () => reply(handed));
    await render(page, placed({ interval, ...EVERY(ONE_EACH) }));

    await expectTurn(page, handed[0]!, 'the first turn');

    await advanceHostClock(page, interval * 1000 - 1000);
    await expectTurn(page, handed[0]!, 'a second before the interval, the turn has not moved');

    await advanceHostClock(page, 2000);
    await expectTurn(page, handed[1]!, 'a second after it, the next one in the order handed');

    await advanceHostClock(page, interval * 1000);
    await expectTurn(page, handed[2]!, 'then the third');

    await advanceHostClock(page, interval * 1000);
    await expectTurn(page, handed[0]!, 'then the first again, the rotation going round');
  });
}

test('TST112: a project’s turn renders its title as its only text, holds no link, and holds no image but the reply’s photo', async ({
  page,
}) => {
  const handed = [project('Quilted Table Runner'), project('Cabled Hat')];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(handed));
  await render(page, placed({ interval: 12, ...EVERY(ONE_EACH) }));

  for (const [index, entry] of handed.entries()) {
    await expectTurn(page, entry, `turn ${index}`);
    const card = page.locator(CARD);
    expect((await card.textContent())?.trim(), 'the title is the only text on the card').toBe(entry.title);
    await expect(card.locator('a, [href]'), 'no link').toHaveCount(0);
    await expect(card.locator('img'), 'one image, the photo').toHaveCount(1);
    await expect(page.locator('[data-region] img'), 'and no image anywhere else in the region').toHaveCount(1);
    await expect(card.locator('img'), 'whose alternative text is empty, adding no second text channel').toHaveAttribute(
      'alt',
      '',
    );
    await advanceHostClock(page, 12_000);
  }
});

test('TST112: a new reply landing mid-rotation does not restart it', async ({ page }) => {
  test.setTimeout(3 * 60 * 1000);
  const firstReply = stagedEntries(EVERY(TWO_OF_SIX));
  const changedReply = firstReply.map((entry) => project(`${entry.title} (updated)`));
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(firstReply));
  await render(page, placed({ interval: 11, ...EVERY(TWO_OF_SIX) }));

  // 27 turns have gone by at 297 s, a read is due at 300 s and the next turn at 308 s.
  await advanceHostClock(page, 297_500);
  const turnBefore = 27 % firstReply.length;
  await expectTurn(page, firstReply[turnBefore]!, 'the turn the rotation has reached');

  await serveModuleData(page, () => reply(changedReply));
  await advanceHostClock(page, 4_000);
  await expectTurn(page, changedReply[turnBefore]!, 'the changed reply is shown at the same turn, not the first entry');

  await advanceHostClock(page, 8_000);
  await expectTurn(page, changedReply[(turnBefore + 1) % changedReply.length]!, 'and the next turn is the clock’s next');
});

test('TST112: the rotation keeps advancing at its interval while a reply is outstanding', async ({ page }) => {
  test.setTimeout(3 * 60 * 1000);
  const handed = stagedEntries(EVERY(TWO_OF_SIX));
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(handed));
  await render(page, placed({ interval: 11, ...EVERY(TWO_OF_SIX) }));

  await advanceHostClock(page, 297_500);
  await expectTurn(page, handed[27 % handed.length]!, 'the turn the rotation has reached');

  // The read due at 300 s is taken and never answered, well inside the module's own read timeout.
  let outstanding = 0;
  await page.route('**/api/*', () => {
    outstanding += 1;
  });
  await advanceHostClock(page, 2_600);
  await expect.poll(() => outstanding, 'the read is in flight').toBeGreaterThan(0);

  await advanceHostClock(page, 8_000);
  await expectTurn(page, handed[28 % handed.length]!, 'the turn advanced on its own clock while the read waited');
});

test('draws the rotation bar on every turn: one segment per entry handed, the shown turn lit', async ({ page }) => {
  const handed = [project('First Project'), failure('Sewing feed unavailable'), project('Third Project'), project('Fourth Project')];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(handed));
  await render(page, placed({ interval: 12, ...EVERY({ perDay: 2, fromNewest: 6 }) }));
  await expect(title(page)).toHaveText(handed[0]!.title!);

  for (const index of handed.keys()) {
    expect(await bar(page), `turn ${index}`).toEqual({ total: 6, visible: handed.length, lit: [index] });
    await advanceHostClock(page, 12_000);
  }
});

test('TST117: a reply with more entries than the last draws the added segments in place, the bar’s element set unchanged', async ({
  page,
}) => {
  test.setTimeout(3 * 60 * 1000);
  const cold = [project('Only Knitting Project'), failure('Sewing feed unavailable'), failure('Quilting feed unavailable')];
  const filled = [...cold, project('Another Knitting Project'), project('Another Sewing Project'), project('Another Quilting Project')];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(cold));
  await render(page, placed({ interval: LONG_INTERVAL_S, ...EVERY({ perDay: 2, fromNewest: 6 }) }));
  await expect(title(page)).toHaveText(cold[0]!.title!);
  expect(await bar(page), 'a cold morning’s three entries, in a bar drawn for every place the day can fill').toEqual({
    total: 6,
    visible: 3,
    lit: [0],
  });

  await serveModuleData(page, () => reply(filled));
  await advanceHostClock(page, READ_INTERVAL_MS);
  await expect.poll(async () => (await bar(page)).visible, 'the next read fills the rest of the day').toBe(6);
  expect(await bar(page)).toEqual({ total: 6, visible: 6, lit: [0] });
});

test('TST115: draws a handed failure as a turn of its own in its place, its reason as handed, and the other crafts keep theirs', async ({
  page,
}) => {
  const REASON = 'Sewing feed unavailable (as handed, not as the module words it)';
  const handed = [project('Cabled Mittens'), failure(REASON), project('Flying Geese Runner'), project('Lacy Shawl')];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(handed));
  await render(page, placed({ interval: 12, ...EVERY({ perDay: 2, fromNewest: 6 }) }));

  const card = page.locator(CARD);
  await expectTurn(page, handed[0]!, 'the project before the failure');
  await expect(card.locator(STATUS), 'a project’s turn shows no status').toHaveCount(0);
  const liveHeight = (await card.boundingBox())!.height;

  await advanceHostClock(page, 12_000);
  const status = card.locator(STATUS);
  await expect(status, 'the failure is a turn of its own, in its place').toBeVisible();
  await expect(status.locator(STATUS_LABEL), 'its reason, as the reply hands it').toHaveText(REASON);
  await expect(status.locator('svg'), 'with no icon').toHaveCount(0);
  await expect(title(page), 'the header band is kept, empty').toHaveText('');
  expect((await card.boundingBox())!.height, 'the card holds the footprint of a live turn').toBeCloseTo(liveHeight, 0);
  expect(await bar(page), 'the bar stays drawn and steps onto the failure’s segment').toMatchObject({
    visible: handed.length,
    lit: [1],
  });
  await expect(photo(page), 'the failed turn draws no photo, not the last turn’s').not.toHaveAttribute('src');

  await advanceHostClock(page, 12_000);
  await expectTurn(page, handed[2]!, 'the next craft keeps its turn');
  await expect(card.locator(STATUS)).toHaveCount(0);
  expect((await card.boundingBox())!.height).toBeCloseTo(liveHeight, 0);

  await advanceHostClock(page, 12_000);
  await expectTurn(page, handed[3]!, 'and so does the one after');
});

test('TST115: a reply of three failure entries draws three turns, each with its own reason', async ({ page }) => {
  const reasons = ['Knitting feed unavailable', 'Sewing feed unavailable', 'Quilting feed unavailable'];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(reasons.map(failure)));
  await render(page, placed({ interval: 12 }));

  const card = page.locator(CARD);
  for (const [index, reason] of reasons.entries()) {
    await expect(card.locator(STATUS_LABEL), `turn ${index}`).toHaveText(reason);
    expect(await bar(page), `turn ${index}`).toMatchObject({ visible: 3, lit: [index] });
    await advanceHostClock(page, 12_000);
  }
  await expect(card.locator(STATUS_LABEL), 'and the rotation goes round').toHaveText(reasons[0]!);
});

test('TST115: a reply carrying no entry for a craft draws no turn for it, inventing no empty or failure turn', async ({
  page,
}) => {
  const handed = [project('Cabled Mittens'), project('Flying Geese Runner'), project('Lacy Shawl'), project('Log Cabin')];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(handed));
  await render(page, placed({ interval: 12, ...EVERY({ perDay: 2, fromNewest: 6 }) }));

  const card = page.locator(CARD);
  for (const [index, entry] of handed.entries()) {
    await expectTurn(page, entry, `turn ${index}`);
    await expect(card.locator(STATUS), `turn ${index} shows no failure`).toHaveCount(0);
    expect((await bar(page)).visible, 'one turn for each entry handed and none besides').toBe(handed.length);
    await advanceHostClock(page, 12_000);
  }
});

/** Wider than the header at every viewport the tier renders at. */
const OVERFLOWING_TITLE =
  'A Very Long Hand Pieced Heirloom Quilt With Appliqued Borders And A Lengthy Descriptive Subtitle That Never Fits A Header';

/** The element the header's title scrolls in: the parent of the text the marquee registered. */
function titleColumn(page: Page): Locator {
  return page.locator(`${CARD} ${HEADER} [data-marquee]`).locator('..');
}

test('TST114: an overflowing title is revealed, leaving its start, reaching its end and returning, and a title that fits never moves', async ({
  page,
}) => {
  test.setTimeout(3 * 60 * 1000);
  const FITS = 'Short Title';
  const INTERVAL_S = 120;
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply([project(OVERFLOWING_TITLE), project(FITS)]));
  await render(page, placed({ interval: INTERVAL_S, ...EVERY(ONE_EACH) }));
  await expect(title(page)).toHaveText(OVERFLOWING_TITLE);
  await page.clock.runFor(MEASURE_FRAME_MS);

  const column = titleColumn(page);
  await expect(column, 'the overflowing title is registered with the marquee').toHaveCount(1);
  const distance = await column.evaluate((el) => el.scrollWidth - el.clientWidth);
  expect(distance, 'the fixture’s title really does overflow its header').toBeGreaterThan(0);
  expect(
    HOLD_HOME_S + distance / MARQUEE_PX_PER_S + HOLD_END_S,
    'the whole pass finishes before the turn',
  ).toBeLessThan(INTERVAL_S);

  let drivenMs = MEASURE_FRAME_MS;
  const scrolledAt = async (seconds: number): Promise<number> => {
    const target = Math.round(seconds * 1000);
    await page.clock.runFor(target - drivenMs);
    drivenMs = target;
    return column.evaluate((el) => el.scrollLeft);
  };

  expect(await scrolledAt(HOLD_HOME_S / 2), 'it holds at its start first').toBe(0);
  expect(await scrolledAt(HOLD_HOME_S + 1), 'it leaves its start').toBeGreaterThan(0);
  expect(
    await scrolledAt(HOLD_HOME_S + distance / MARQUEE_PX_PER_S + HOLD_END_S / 2),
    'it reaches the end of what the header does not show',
  ).toBe(distance);
  expect(
    await scrolledAt(HOLD_HOME_S + distance / MARQUEE_PX_PER_S + HOLD_END_S + 6),
    'and returns',
  ).toBe(0);

  await advanceHostClock(page, INTERVAL_S * 1000 - drivenMs + 500);
  await expect(title(page), 'the turn to the title that fits').toHaveText(FITS);
  await page.clock.runFor(MEASURE_FRAME_MS);
  await expect(page.locator(`${CARD} ${HEADER} [data-marquee]`), 'it is not registered with the marquee').toHaveCount(0);
  const fitsOverflow = await title(page).evaluate((header) =>
    Math.max(...[header, ...header.querySelectorAll('*')].map((el) => el.scrollWidth - el.clientWidth)),
  );
  expect(fitsOverflow, 'the title genuinely fits').toBeLessThanOrEqual(1);
  for (const seconds of [1, 3, 6, 12]) {
    await page.clock.runFor(seconds * 1000);
    const moved = await title(page).evaluate((header) =>
      Math.max(...[header, ...header.querySelectorAll('*')].map((el) => el.scrollLeft)),
    );
    expect(moved, `${seconds} s into the title that fits, nothing in its header has moved`).toBe(0);
  }
});

test('TST107: a changed answer is shown within one read interval, without the page being reloaded', async ({ page }) => {
  test.setTimeout(3 * 60 * 1000);
  const before = [project('Title Before The Change')];
  const after = [project('Title After The Change')];
  await holdHostClock(page, HOST_TIME);
  await serveModuleData(page, () => reply(before));
  await render(page, placed({ interval: LONG_INTERVAL_S, ...EVERY(ONE_EACH) }));
  await expectTurn(page, before[0]!, 'the answer first staged');
  await page.evaluate(() => {
    (window as unknown as { notReloaded?: boolean }).notReloaded = true;
  });

  await serveModuleData(page, () => reply(after));
  await advanceHostClock(page, READ_INTERVAL_MS);
  await expectTurn(page, after[0]!, 'the changed answer, one five-minute read later');
  expect(
    await page.evaluate(() => (window as unknown as { notReloaded?: boolean }).notReloaded),
    'the same document, not a reload',
  ).toBe(true);
});

test('TST092: draws only its own route’s answer and asks no other origin, the photo included', async ({ page }) => {
  const handed = [project('Quilted Table Runner'), project('Cabled Hat')];
  const traffic = watchTraffic(page);
  const served = await serveModuleData(page, () => reply(handed));
  await render(page, placed({ ...EVERY(ONE_EACH) }));
  await expectTurn(page, handed[0]!, 'the photo it draws is the one the route carried');
  await photosDrawn(page);

  expect(served.urls.length, 'the module did ask its route').toBeGreaterThan(0);
  expect(new Set(asksBeyondTheShell(traffic)), 'the one ask beyond the shell is the module’s own route').toEqual(
    new Set(['/api/crafting']),
  );
  const origin = new URL(page.url()).origin;
  const foreign = traffic.requests.filter(
    (request) => !request.url.startsWith('data:') && new URL(request.url).origin !== origin,
  );
  expect(foreign, 'no request leaves the page for any other origin, the source’s image host included').toEqual([]);
  expect(
    traffic.requests.filter((request) => request.resourceType === 'image' && !request.url.startsWith('data:')),
    'and no request for a photo is made at all',
  ).toEqual([]);
});

test('stands down to nothing while the backend is unreachable, and stops asking it', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  const whileServing = await serveModuleData(page, () => reply([project('Cabled Hat')]));
  await render(page, placed());
  await expect(page.locator(CARD)).toHaveCount(1);
  expect(whileServing.urls.length, 'it asked while the backend was serving').toBeGreaterThan(0);

  const whileGone = await serveModuleData(page, () => reply([project('Cabled Hat')]));
  await render(page, placed(), 'frame', { healthz: 'abort' });

  await expect(page.locator(BACKEND_UNREACHABLE)).toBeVisible();
  await expect(page.locator(CARD)).toHaveCount(0);
  await expect(page.locator(MODULE_UNAVAILABLE)).toHaveCount(0);
  await expect(page.locator('[data-module-loading]')).toHaveCount(0);

  const askedBeforeTheOutageWasKnown = whileGone.urls.length;
  await advanceHostClock(page, READ_INTERVAL_MS * 2);
  expect(whileGone.urls.length, 'it asked nothing further once the backend was gone').toBe(askedBeforeTheOutageWasKnown);
});

test('stands a module that reports its own failure down rather than restating the outage as its own', async ({ page }) => {
  const REASON = 'The crafting feeds did not answer.';
  await serveModuleData(page, () => ({
    status: 502,
    data: { module: 'crafting', cause: 'upstream_unavailable', message: REASON },
  }));
  await render(page, placed());
  await expect(page.locator(MODULE_UNAVAILABLE), 'while the backend answers it reports its own failure').toContainText(REASON);

  await serveLiveness(page, 'abort');
  await expect(page.locator(BACKEND_UNREACHABLE)).toHaveCount(1, { timeout: 2 * LIVENESS_INTERVAL_MS });
  await expect(page.locator(MODULE_UNAVAILABLE)).toHaveCount(0);
});

test('is drawn again once the backend answers, the outage having left the page live', async ({ page }) => {
  const thrown: string[] = [];
  page.on('pageerror', (error) => thrown.push(String(error)));
  await serveModuleData(page, () => reply([project('Cabled Hat')]));
  await render(page, placed());
  await expect(page.locator(CARD)).toHaveCount(1);

  await serveLiveness(page, 'abort');
  await expect(page.locator(BACKEND_UNREACHABLE)).toBeVisible({ timeout: 2 * LIVENESS_INTERVAL_MS });
  await expect(page.locator(CARD)).toHaveCount(0);

  await serveLiveness(page, 'ok');
  await expect(page.locator(CARD)).toHaveCount(1, { timeout: 2 * LIVENESS_INTERVAL_MS });
  await expect(title(page)).toHaveText('Cabled Hat');
  expect(thrown, 'the outage raised no uncaught error').toEqual([]);
});

/** Two lengths agree to within a pixel, the sub-pixel geometry of a fractional viewport. */
const PX = 1;

interface Shape {
  region: Box;
  card: Box;
  photo: Box;
}

const wide = (box: Box): number => box.right - box.left;
const tall = (box: Box): number => box.bottom - box.top;

async function boxOf(locator: Locator): Promise<Box> {
  const box = await locator.boundingBox();
  expect(box, 'laid out').not.toBeNull();
  return { left: box!.x, top: box!.y, right: box!.x + box!.width, bottom: box!.y + box!.height };
}

/** Renders the module alone in `region` and reads the region, the card and the photo's boxes. */
async function shapeIn(page: Page, region: string, others: Fixture['modules'] = []): Promise<Shape> {
  await serveModuleData(page, () => reply([project('Quilted Table Runner')]));
  await render(page, { modules: [...placed({}, region).modules, ...others] });
  await expect(page.locator(CARD)).toHaveCount(1);
  await photosDrawn(page);
  const regions = await regionBoxes(page);
  return {
    region: regions.get(region)!,
    card: await boxOf(page.locator(`[data-region="${region}"] ${CARD}`)),
    photo: await boxOf(page.locator(`[data-region="${region}"] ${PHOTO}`)),
  };
}

test('F6: in a column region the card fills the column and its photo is square', async ({ page }) => {
  const column = await shapeIn(page, 'top_center');

  expect(Math.abs(wide(column.card) - wide(column.region)), 'the card is the column’s width').toBeLessThanOrEqual(PX);
  expect(Math.abs(wide(column.photo) - tall(column.photo)), 'the photo’s body is square').toBeLessThanOrEqual(PX);
  expect(tall(column.card), 'the card is taller than its square body by the chrome').toBeGreaterThan(tall(column.photo));
});

test('F6: in a bar region the card is one column wide and the column’s height, centred', async ({ page }) => {
  const column = await shapeIn(page, 'top_center');
  const bar = await shapeIn(page, 'top_bar');

  expect(Math.abs(wide(bar.card) - wide(column.card)), 'a column wide, not stretched').toBeLessThanOrEqual(PX);
  expect(Math.abs(tall(bar.card) - tall(column.card)), 'the same height as in a column').toBeLessThanOrEqual(PX);
  expect(Math.abs(wide(bar.photo) - tall(bar.photo)), 'its photo’s body square').toBeLessThanOrEqual(PX);
  const centre = (box: Box): number => (box.left + box.right) / 2;
  expect(Math.abs(centre(bar.card) - centre(bar.region)), 'centred in the full-width region').toBeLessThanOrEqual(PX);
});

test('F6: in a third the card takes the region’s height and the photo’s body gives up the height', async ({ page }) => {
  const column = await shapeIn(page, 'top_center');
  const third = await shapeIn(page, 'middle_center');
  const chrome = tall(column.card) - tall(column.photo);

  expect(Math.abs(tall(third.card) - tall(third.region)), 'the card is the region’s height').toBeLessThanOrEqual(PX);
  expect(Math.abs(wide(third.card) - wide(column.card)), 'one column wide, as everywhere').toBeLessThanOrEqual(PX);
  expect(Math.abs(wide(third.photo) - wide(column.photo)), 'the body keeps its width').toBeLessThanOrEqual(PX);
  expect(tall(third.photo), 'and gives up height').toBeLessThan(wide(third.photo));
  expect(
    Math.abs(tall(third.photo) - (tall(third.card) - chrome)),
    'the body is what the card’s height leaves after the same chrome',
  ).toBeLessThanOrEqual(PX);
});

test('F6: in a region shared with another module the card takes the height the other leaves', async ({ page }) => {
  const shared = await shapeIn(page, 'upper_third', [{ region: 'upper_third', module: 'fits' }]);
  const other = await boxOf(page.locator('[data-region="upper_third"] [data-stub="fits"]'));
  const gap = other.top - shared.card.bottom;

  expect(gap, 'the other module sits below the card, not over it').toBeGreaterThanOrEqual(0);
  expect(shared.card.bottom, 'the card is within the region').toBeLessThanOrEqual(shared.region.bottom + PX);
  expect(other.bottom, 'so is the other module').toBeLessThanOrEqual(shared.region.bottom + PX);
  expect(
    Math.abs(tall(shared.card) + gap + tall(other) - tall(shared.region)),
    'the card and the other module together fill the region: the card took what was left',
  ).toBeLessThanOrEqual(PX);
  expect(tall(shared.photo), 'the photo’s body absorbed the shrink').toBeLessThan(wide(shared.photo));
});
