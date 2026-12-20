import type { Page } from '@playwright/test';

import type { CampingPayload, CampingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { HOLD_HOME_S } from '../../lib/marquee/marquee-clock';
import type { ModuleAnswer } from '../../lib/payload';
import {
  advanceHostClock,
  expect,
  holdHostClock,
  regionBoxes,
  render,
  serveModuleData,
  test,
  watchTraffic,
} from '../../../tests/render/harness';
import { bmpAt, heldReplies, HOST_TIME, MoodBoardRig, pixelAt, placed, rotating, pixelShown } from '../../../tests/render/moodboard-rig';

const SURFACE = { module: 'camping' };
const MODULE = '[data-camping]';
const CARD = `${MODULE} [data-card]`;
const TITLE = '[data-camping-title]';
const PARK = '[data-camping-park]';
const PHOTOS = '[data-camping-photos]';
const TEXT = '[data-camping-text]';
const PHOTO = '[data-camping-photo]';
const LOADING = '[data-module-loading]';
const MODULE_UNAVAILABLE = '[data-module-unavailable]';

/** The page's read cadence for this module, as a literal (docs/contracts/module-contract.md § Cadence and TTL are chosen together). */
const READ_INTERVAL_MS = 5 * 60 * 1000;
const ALMOST = 10_000;
const MEASURE_FRAME_MS = 100;

/** The hosts the source serves its records and photos from; the page must never reach either. */
const SOURCE_HOSTS = ['developer.nps.gov', 'www.nps.gov'];

/** A campground as one place answers it; the photos are the number it carries. */
interface Campground {
  name: string;
  park?: string;
  state?: string;
  parkDescription?: string;
  description?: string;
  photos?: number;
}

/** One place's reply: a campground, or the answer verbatim. */
type Staged = Campground | ModuleAnswer;

const isAnswer = (staged: Staged): staged is ModuleAnswer => 'status' in staged;

/** A place answered as having no campground. */
const NO_CAMPGROUND: ModuleAnswer = { status: 204, data: undefined };
/** A place answered with its source's failure. */
const FAILED_SOURCE: ModuleAnswer = { status: 502, data: { module: 'camping', cause: 'upstream-status', message: 'down' } satisfies UpstreamFailure };

/** A campground with the fields a default card needs. */
const named = (name: string, fields: Partial<Campground> = {}): Campground => ({
  name,
  park: `${name} Park`,
  state: 'UT',
  parkDescription: `About the park of ${name}.`,
  description: `About ${name}.`,
  ...fields,
});

/** The pixel of photo `photo` of the campground at place `at`. */
const pixelOf = (at: number, photo: number) => pixelAt(at * 8 + photo);

/**
 * Stages the camping route. `places` is the places in the order the page asks; each answers its
 * campground, its photo `j` the bytes `bmpAt(at * 8 + j)`, or its answer verbatim.
 */
async function staging(page: Page, places: readonly Staged[], { intervalS = 45 }: { intervalS?: number } = {}) {
  const photos = Math.max(1, ...places.map((place) => (isAnswer(place) ? 1 : (place.photos ?? 1))));
  const options = { count: places.length, photos_per_campground: photos, rotation_interval_seconds: intervalS };
  const holds = heldReplies();
  const served = await serveModuleData(page, async (_asked, body) => {
    const { position, photos: asked } = body as CampingRequest;
    const at = position - 1;
    await holds.wait(at);
    const place = places[at];
    if (isAnswer(place)) return place;
    const carried = Math.min(place.photos ?? 1, asked);
    return {
      status: 200,
      data: {
        name: place.name,
        park: place.park ?? `${place.name} Park`,
        state: place.state ?? '',
        parkDescription: place.parkDescription ?? '',
        description: place.description ?? `About ${place.name}.`,
        mediaType: 'image/jpeg',
        photos: Array.from({ length: carried }, (_, photo) => bmpAt(at * 8 + photo).toString('base64')),
      } satisfies CampingPayload,
    };
  });
  return {
    options,
    bodies: served.bodies as CampingRequest[],
    /** Holds the next reply to place `at`, the read's last ask unless named, until the returned release is called. */
    heldReply: (at = places.length - 1) => holds.hold(at),
  };
}

/** The turn the card shows: its header lines, which body is drawn, its photo, its paragraphs and its bar. */
async function turnDrawn(page: Page) {
  // A campground's photo is drawn from its card after the turn changes; a closed card has none.
  await page.waitForFunction(
    () =>
      document.querySelector('[data-camping] [data-card-status-label]') !== null ||
      document.querySelector('[data-camping-photo]')?.getAttribute('src')?.startsWith('blob:'),
  );
  return page.evaluate(async () => {
    const module = document.querySelector<HTMLElement>('[data-camping]')!;
    const card = module.querySelector<HTMLElement>('[data-card]')!;
    const drawn = (selector: string) => {
      const element = module.querySelector<HTMLElement>(selector);
      return element !== null && getComputedStyle(element).visibility === 'visible';
    };
    const paragraph = (selector: string) => {
      const element = module.querySelector<HTMLElement>(selector);
      const box = element?.getBoundingClientRect();
      return {
        text: element?.textContent ?? '',
        visible: drawn(selector),
        top: box?.top ?? 0,
        bottom: box?.bottom ?? 0,
      };
    };
    const bar = card.querySelector('[data-progress]');
    const segments = [...card.querySelectorAll('[data-progress-segment]')].filter(
      (segment) => getComputedStyle(segment).display !== 'none',
    );
    const status = card.querySelector('[data-card-status-label]')?.textContent ?? '';
    const texts: string[] = [];
    const walker = document.createTreeWalker(module, NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const text = node.textContent?.trim();
      if (text) texts.push(text);
    }
    const cardBox = card.getBoundingClientRect();
    return {
      kind: status !== '' ? ('closed' as const) : drawn('[data-camping-photos]') ? ('photo' as const) : ('text' as const),
      name: module.querySelector('[data-camping-title]')?.textContent ?? '',
      park: module.querySelector('[data-camping-park]')?.textContent ?? '',
      status,
      parkDescription: paragraph('[data-camping-park-description]'),
      description: paragraph('[data-camping-description]'),
      divider: { present: module.querySelectorAll('[data-camping-divider]').length, visible: drawn('[data-camping-divider]') },
      images: module.querySelectorAll('img').length,
      srcs: [...module.querySelectorAll('img')].flatMap((img) => img.getAttribute('src') ?? []),
      links: module.querySelectorAll('a').length,
      texts,
      segments: segments.length,
      lit: segments.findIndex((segment) => segment.classList.contains('filled')),
      barVisible: bar !== null && getComputedStyle(bar).visibility === 'visible' && bar.getBoundingClientRect().height > 0,
      cardSize: { width: cardBox.width, height: cardBox.height },
    };
  });
}

/** The turn the card shows, and the pixel of the photo it draws. */
async function turnShown(page: Page) {
  const turn = await turnDrawn(page);
  return { ...turn, pixel: await pixelShown(page, SURFACE) };
}

type Turn = Awaited<ReturnType<typeof turnShown>>;

/** The rig of the shapes every mood board shows, run on camping's page: the turn is its name and kind, the title its name. */
const rigOf = (page: Page) =>
  new MoodBoardRig(page, SURFACE, {
    readIntervalMs: READ_INTERVAL_MS,
    turn: async () => standing(await turnShown(page)),
    title: async () => (await turnShown(page)).name,
  });

/** The rotation's clock: `to(ms)` advances the held host clock to `ms` since the page rendered (the card first drew at `elapsedMs`), and reads the turn shown. */
function timeline(page: Page, elapsedMs = 0) {
  let now = elapsedMs;
  return {
    async to(ms: number): Promise<Turn> {
      await advanceHostClock(page, ms - now);
      now = ms;
      return turnShown(page);
    },
    get now() {
      return now;
    },
  };
}

/** Where the rotation stands, as a turn and the photo it shows: `name/photo`, `name/text` or `name/closed`. */
const standing = (turn: Turn, at?: number, photos?: number) => {
  if (turn.kind !== 'photo' || at === undefined) return `${turn.name}/${turn.kind}`;
  const step = Array.from({ length: photos ?? 1 }, (_, photo) => photo).find(
    (photo) => JSON.stringify(pixelOf(at, photo)) === JSON.stringify(turn.pixel),
  );
  return `${turn.name}/photo${step ?? '?'}`;
};

test('TST120: draws what its own route answered, and asks nothing else of anyone', async ({ page, baseURL }) => {
  const traffic = watchTraffic(page);
  const rotation = await rotating(page, SURFACE, () =>
    staging(page, [named('Split Mountain', { photos: 2 }), named('Green River', { photos: 2 })], { intervalS: 20 }),
  );
  const clock = timeline(page);

  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText('Split Mountain');
  const first = await turnShown(page);
  expect(first.srcs[0], 'the photo is drawn from the bytes its own route answered').toMatch(/^blob:/);
  expect(first.pixel, 'and they are the photo the answer carries').toEqual(pixelOf(0, 0));
  const secondPhoto = await clock.to(12_000);
  expect(secondPhoto.pixel, 'the photo step reaches the second photo of the answer').toEqual(pixelOf(0, 1));
  expect((await clock.to(25_000)).kind, 'the turn changes to the text turn').toBe('text');
  await clock.to(READ_INTERVAL_MS + 1_500);
  expect(rotation.bodies.length, 'a second read has asked every place again').toBeGreaterThanOrEqual(4);

  rigOf(page).assertOwnRoute(traffic, baseURL, SOURCE_HOSTS);
});

test('TST129: draws the campground’s name as the answer carries it, on both turns', async ({ page }) => {
  const answered = 'Split Mountain Group Campground (Reservations Required) - Loop A, Milepost 4';
  await rotating(page, SURFACE, () => staging(page, [named(answered)], { intervalS: 20 }));

  const clock = timeline(page);
  const photoTurn = await clock.to(5_000);
  const textTurn = await clock.to(25_000);

  expect([photoTurn.kind, textTurn.kind]).toEqual(['photo', 'text']);
  expect(photoTurn.name, 'the photo turn’s first line is the name exactly as answered').toBe(answered);
  expect(textTurn.name, 'and so is the text turn’s').toBe(answered);
});

test('TST129: draws the park’s full name then the state, or the park alone', async ({ page }) => {
  await rotating(page, SURFACE, () =>
    staging(page, [named('First', { park: 'Dinosaur National Monument', state: 'UT' }), named('Second', { park: 'Yellowstone National Park', state: '' })], { intervalS: 20 }),
  );

  const clock = timeline(page);
  const withState = await clock.to(5_000);
  await clock.to(25_000);
  const withoutState = await clock.to(45_000);

  expect(withState.park).toBe('Dinosaur National Monument · UT');
  expect(withoutState.park, 'the park alone where the answer carries no state').toBe('Yellowstone National Park');
});

test('TST129: draws the park’s description above the campground’s own, and the campground’s alone, the park’s hidden not removed, where the park has none', async ({ page }) => {
  await rotating(page, SURFACE, () =>
    staging(page, [named('Paired'), named('Lone', { parkDescription: '' })], { intervalS: 20 }),
  );

  const clock = timeline(page);
  await clock.to(5_000);
  const paired = await clock.to(25_000);
  await clock.to(45_000);
  const lone = await clock.to(65_000);

  expect([paired.kind, lone.kind]).toEqual(['text', 'text']);
  expect(paired.parkDescription.visible, 'the park’s paragraph is drawn').toBe(true);
  expect(paired.divider.visible, 'and its divider').toBe(true);
  expect(paired.parkDescription.bottom, 'the park’s description sits above the campground’s').toBeLessThanOrEqual(paired.description.top);
  expect(lone.parkDescription.text, 'the empty paragraph is still in the document').toBe('');
  expect(lone.parkDescription.visible, 'but not drawn').toBe(false);
  expect(lone.divider.present, 'its divider is hidden, not removed').toBe(1);
  expect(lone.divider.visible).toBe(false);
  expect(lone.description.visible, 'the campground’s own paragraph is drawn alone').toBe(true);
  const body = (await page.locator(`${MODULE} ${TEXT}`).boundingBox())!;
  const middle = (lone.description.top + lone.description.bottom) / 2;
  expect(middle, 'the lone paragraph is centred in the body').toBeCloseTo(body.y + body.height / 2, 0);
});

test('TST129: carries no text but the name, park and state and two descriptions, no image but its photos, and no link', async ({ page }) => {
  await rotating(page, SURFACE, () => staging(page, [named('Split Mountain', { park: 'Dinosaur National Monument' })], { intervalS: 20 }));

  const clock = timeline(page);
  const turns = [await clock.to(5_000), await clock.to(25_000)];

  for (const turn of turns) {
    expect(turn.texts, `the ${turn.kind} turn carries these texts and no other`).toEqual([
      'Split Mountain',
      'Dinosaur National Monument · UT',
      'About the park of Split Mountain.',
      'About Split Mountain.',
    ]);
    expect(turn.images, `exactly one image element on the ${turn.kind} turn`).toBe(1);
    expect(turn.links, `no link on the ${turn.kind} turn`).toBe(0);
  }
});

/** A rotation interval other than the schema's default. */
const NON_DEFAULT_INTERVAL_S = 30;

test('TST140: shows one campground at a time, its photo turn then its text turn, in the order handed, at a non-default interval', async ({ page }) => {
  const names = ['Alpine', 'Bog', 'Creek'];
  await rotating(page, SURFACE, () => staging(page, names.map((name) => named(name)), { intervalS: NON_DEFAULT_INTERVAL_S }));

  const clock = timeline(page);
  const shown: string[] = [];
  for (let turn = 0; turn <= names.length * 2; turn += 1) {
    shown.push(standing(await clock.to((turn + 0.5) * NON_DEFAULT_INTERVAL_S * 1000), turn >> 1 < names.length ? turn >> 1 : 0, 1));
  }

  expect(shown).toEqual(['Alpine/photo0', 'Alpine/text', 'Bog/photo0', 'Bog/text', 'Creek/photo0', 'Creek/text', 'Alpine/photo0']);
});

test('TST140: a read landing mid-rotation neither restarts the rotation nor its photo steps', async ({ page }) => {
  // One campground of three photos of 40 s each over a 120 s photo turn and a 120 s text turn, so the read at 300 s lands 60 s into a photo turn, in its second photo.
  const places = [named('Alpine', { photos: 3 })];
  await rotating(page, SURFACE, () => staging(page, places, { intervalS: 120 }));
  const clock = timeline(page);

  const before = standing(await clock.to(READ_INTERVAL_MS - ALMOST), 0, 3);
  await staging(page, places, { intervalS: 120 });
  const afterTheLanding = standing(await clock.to(READ_INTERVAL_MS + 1_500), 0, 3);
  const later = standing(await clock.to(READ_INTERVAL_MS + 30_000), 0, 3);

  expect(before, 'the read lands while the second photo is shown').toBe('Alpine/photo1');
  expect(afterTheLanding, 'the second photo is still the one shown, not the first again').toBe('Alpine/photo1');
  expect(later, 'and the next photo step is the third').toBe('Alpine/photo2');
});

test('TST140: a read left outstanding does not hold the rotation', async ({ page }) => {
  // The turns are 12.5 s and every measure falls inside the 35 s the framework gives the held ask.
  const rotation = await rotating(page, SURFACE, () => staging(page, [named('Alpine'), named('Bog')], { intervalS: 12.5 }));

  await rigOf(page).assertOutstandingRead(rotation, { intervalMs: 12_500, cycle: ['Alpine/photo', 'Alpine/text', 'Bog/photo', 'Bog/text'] });
});

test('TST140: a place answering before the turn shown neither moves that turn nor is shown again after it', async ({ page }) => {
  const places = (second: Staged) => [named('A'), second, named('C'), named('D')];
  await rigOf(page).assertEarlierPlace({
    cold: () => staging(page, places(FAILED_SOURCE), { intervalS: 120 }),
    warm: () => staging(page, places(named('B')), { intervalS: 120 }),
    asks: 4,
    before: [READ_INTERVAL_MS - ALMOST, 'C/photo', 'the third turn, C’s photo, with B’s place failed'],
    landed: [READ_INTERVAL_MS + 1_500, 'C/photo'],
    later: [
      [READ_INTERVAL_MS + 121_500, 'C/text'],
      [READ_INTERVAL_MS + 241_500, 'D/photo'],
    ],
  });
});

for (const photos of [1, 2, 3]) {
  test(`TST140: shows each of ${photos} photo(s) once, in order, for the interval over their number, one image element whose source changes`, async ({ page }) => {
    const interval = NON_DEFAULT_INTERVAL_S;
    await rotating(page, SURFACE, () => staging(page, [named('Alpine', { photos })], { intervalS: interval }));
    const clock = timeline(page);
    const share = (interval * 1000) / photos;

    for (let photo = 0; photo < photos; photo += 1) {
      const early = await clock.to(photo * share + 1_000);
      const late = await clock.to((photo + 1) * share - 1_000);
      expect(early.pixel, `photo ${photo} is shown just after its step begins`).toEqual(pixelOf(0, photo));
      expect(late.pixel, `and until just before the next`).toEqual(pixelOf(0, photo));
      expect(late.images, 'a step is a cut: one image element').toBe(1);
      expect(late.kind).toBe('photo');
    }
    const text = await clock.to(interval * 1000 + 1_000);
    expect(text.kind, 'the text turn follows the last photo').toBe('text');
  });
}

const OVERFLOWING = 'A very long campground name set among the pines beside the river and the old wagon road and the meadow past the ranger station';
const OVERFLOWING_PARK = 'A very long national recreation area and wildlife preserve straddling several counties and two states and a river';

test('TST144: hands a campground name and a park line each wider than the card to the marquee, which moves each off its start, restarts them when the turn changes, and leaves a line that fits where it is', async ({ page }) => {
  await rotating(page, SURFACE, () =>
    staging(page, [named(OVERFLOWING, { park: OVERFLOWING_PARK }), named('Short', { park: 'Small Park' })], { intervalS: 20 }),
  );
  await page.clock.runFor(MEASURE_FRAME_MS);
  const columns = [page.locator(`${MODULE} ${TITLE}`).locator('..'), page.locator(`${MODULE} ${PARK}`).locator('..')];

  await expect(page.locator(`${MODULE} ${TITLE}`), 'the name is registered with the marquee').toHaveAttribute('data-marquee');
  await expect(page.locator(`${MODULE} ${PARK}`), 'and so is the park line').toHaveAttribute('data-marquee');
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);
  for (const column of columns) expect(await column.evaluate((el) => el.scrollLeft), 'each line has moved off its start').toBeGreaterThan(0);

  await page.clock.runFor(20_000 - (HOLD_HOME_S + 1) * 1000 - MEASURE_FRAME_MS + 200);
  for (const column of columns) expect(await column.evaluate((el) => el.scrollLeft), 'the turn change restarts each line at its start').toBe(0);
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);
  for (const column of columns) expect(await column.evaluate((el) => el.scrollLeft), 'and each moves off it again').toBeGreaterThan(0);

  await page.clock.runFor(40_000);
  await page.clock.runFor(MEASURE_FRAME_MS);
  for (const column of columns) expect(await column.evaluate((el) => el.scrollWidth <= el.clientWidth), 'the next campground’s lines fit their columns').toBe(true);
  await page.clock.runFor((HOLD_HOME_S + 1) * 1000);
  for (const column of columns) expect(await column.evaluate((el) => el.scrollLeft), 'and stay at their start').toBe(0);
});

/** A literal on purpose: the unit test states the wordings, and a spec that derived this one from the code would pass on any wording. */
const WORDING = { none: 'No campgrounds right now' } as const;

test('TST133: draws a read with no campground as one closed turn', async ({ page }) => {
  const rotation = await staging(page, [NO_CAMPGROUND, NO_CAMPGROUND]);
  await holdHostClock(page, HOST_TIME);
  await render(page, placed(SURFACE, rotation.options));

  const clock = timeline(page);
  const first = await clock.to(1_000);
  const later = await clock.to(150_000);

  for (const turn of [first, later]) {
    expect(turn.kind).toBe('closed');
    expect(turn.status, 'the message the entry carries').toBe(WORDING.none);
    expect(turn.segments, 'the bar is one segment').toBe(1);
    expect(turn.lit, 'and it is lit').toBe(0);
    expect(turn.barVisible, 'and drawn').toBe(true);
  }
});

test('TST133: draws a read no place answered as the closed card carrying the framework’s message verbatim', async ({ page }) => {
  const REASON = 'The campground source did not answer.';
  const failing: ModuleAnswer = { status: 503, data: { module: 'camping', cause: 'upstream_unavailable', message: REASON } satisfies UpstreamFailure };
  const rotation = await staging(page, [failing, failing]);
  await render(page, placed(SURFACE, rotation.options));

  await expect(page.locator(`${MODULE} [data-card-status-label]`), 'the closed card says why').toHaveText(REASON);
  const turn = await turnShown(page);
  expect(turn.kind).toBe('closed');
  expect(turn.segments, 'one turn').toBe(1);
  await expect(page.locator(LOADING), 'it is never the loading line').toHaveCount(0);
  await expect(page.locator(MODULE_UNAVAILABLE), 'nor a line of its own').toHaveCount(0);
});

test('TST137: shows a changed answer within one read interval, without a reload', async ({ page }) => {
  await rigOf(page).assertChangedAnswer({
    before: () => staging(page, [named('old-0'), named('old-1')], { intervalS: 20 }),
    after: () => staging(page, [named('new-0'), named('new-1')], { intervalS: 20 }),
    was: /^old-/,
    becomes: /^new-/,
    asks: 2,
  });
});

test('TST135: shows each campground as its place answers, while the first place never answers and others fail or have none', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await rigOf(page).assertStaggered({
    stage: () => staging(page, [named('A'), FAILED_SOURCE, NO_CAMPGROUND, named('B'), named('C')], { intervalS: 20 }),
    places: 5,
    intervalMs: 20_000,
    second: 'B',
    last: 'C',
  });
});

test('reopens on a campground’s photo turn after the first reading, and after a failed read recovers', async ({ page }) => {
  // The first place answers only after the page has been idle, so the first reading lands late.
  await holdHostClock(page, HOST_TIME);
  const first = await staging(page, [named('Alpine'), named('Bog')], { intervalS: 110 });
  const release = first.heldReply(0);
  await render(page, placed(SURFACE, first.options));
  await advanceHostClock(page, REQUEST_TIMEOUT_MS / 2);
  release();
  await expect(page.locator(`${MODULE} ${TITLE}`)).toBeAttached();
  const firstShown = await turnShown(page);

  const clock = timeline(page, REQUEST_TIMEOUT_MS / 2);
  await clock.to(READ_INTERVAL_MS - ALMOST);
  await staging(page, [FAILED_SOURCE, FAILED_SOURCE], { intervalS: 110 });
  const outage = await clock.to(READ_INTERVAL_MS + 1_500);
  await staging(page, [named('Alpine'), named('Bog')], { intervalS: 110 });
  const recovered = await clock.to(2 * READ_INTERVAL_MS + 1_500);

  expect(`${firstShown.name}/${firstShown.kind}`, 'the first reading opens on a campground’s photo turn').toBe('Alpine/photo');
  expect(outage.kind, 'the failed read is the closed card').toBe('closed');
  expect(`${recovered.name}/${recovered.kind}`, 'the recovery opens on a campground’s photo turn, never mid-description').toBe('Alpine/photo');
});

test('TST117: a turn change, a photo step and a landed read relabel in place', async ({ page }) => {
  await rotating(page, SURFACE, () => staging(page, [named('Alpine', { photos: 3 }), named('Bog', { photos: 2 })], { intervalS: 30 }));
  const clock = timeline(page);

  const names: string[] = [];
  for (let turn = 0; turn < 5; turn += 1) {
    const shown = await clock.to(turn * 30_000 + 5_000);
    names.push(`${shown.name}/${shown.kind}`);
    expect([await page.locator(`${MODULE} ${PHOTOS}`).count(), await page.locator(`${MODULE} ${TEXT}`).count()], 'both bodies are in the document on every turn').toEqual([1, 1]);
  }
  await advanceHostClock(page, 15_000);
  await staging(page, [named('Cedar', { photos: 1, parkDescription: '' }), named('Dune', { photos: 1 })], { intervalS: 30 });
  await clock.to(READ_INTERVAL_MS + 5_000);
  const landed = await turnShown(page);

  expect(names.slice(0, 4), 'the turns drew in order').toEqual(['Alpine/photo', 'Alpine/text', 'Bog/photo', 'Bog/text']);
  expect(landed.name, 'the landed read relabelled the card in place').toMatch(/^(Cedar|Dune)$/);
  expect(landed.divider.present, 'the park’s divider is still in the document').toBe(1);
});

test('stands down to nothing while the backend is unreachable', async ({ page }) => {
  const places = [named('Alpine'), named('Bog')];

  await rigOf(page).assertStandsDown({ serving: () => staging(page, places), gone: () => staging(page, places) });
});

test.describe('the box asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  const region = 'upper_third';
  test(`TST147: asks for the box it draws each photo in, in device pixels, in ${region}, on a campground's turn and a failed read's`, async ({ page }) => {
    await holdHostClock(page, HOST_TIME);
    const rotation = await staging(page, [named('Alpine'), named('Bog')], { intervalS: 200 });
    const photo = await rigOf(page).renderedWithALateFont(rotation.options, region);

    await advanceHostClock(page, READ_INTERVAL_MS - ALMOST);
    await staging(page, [FAILED_SOURCE, FAILED_SOURCE], { intervalS: 200 });
    await advanceHostClock(page, ALMOST + 1_500);
    await expect(page.locator(`${MODULE} [data-card-status-label]`), 'the failed read is the closed card').toBeVisible();
    const closed = await staging(page, [named('Alpine'), named('Bog')], { intervalS: 200 });
    await advanceHostClock(page, READ_INTERVAL_MS - 1_500);
    await expect.poll(() => closed.bodies.length, 'a read begun on the closed card asked').toBe(2);

    MoodBoardRig.assertBoxes([...rotation.bodies, ...closed.bodies], photo);
  });
});

test('TST150: answers the display’s liveness asks in time while camping’s asks are held open at the largest count and photo number', async ({ page }) => {
  await rigOf(page).assertLiveness({ count: 24, photos_per_campground: 14 });
});

test('fits the card to the frame column in a column, a bar and a third', async ({ page }) => {
  const long = 'Words of a long campground description set at the prose step. '.repeat(14);
  const places = [named('Alpine', { description: long, parkDescription: long })];
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, places, { intervalS: 20 });
  await render(page, {
    modules: [
      { region: 'top_left', module: 'fits' },
      { region: 'top_bar', module: 'camping', options: rotation.options },
    ],
  });

  const column = (await regionBoxes(page)).get('top_left')!;
  const clock = timeline(page);
  const photoTurn = await clock.to(5_000);
  const textTurn = await clock.to(25_000);
  const card = (await page.locator(CARD).boundingBox())!;

  expect(card.width, 'the card is one frame column wide').toBeCloseTo(column.right - column.left, 0);
  expect(textTurn.cardSize, 'the card is the same size on both turns').toEqual(photoTurn.cardSize);
});

test('fits the card to a third-height region, the photo giving height up and the text turn overflowing its body rather than being clipped', async ({ page }) => {
  const long = 'Words of a long campground description set at the prose step. '.repeat(14);
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, [named('Alpine', { description: long, parkDescription: long })], { intervalS: 20 });
  await render(page, placed(SURFACE, rotation.options, 'upper_third'));
  const clock = timeline(page);
  await clock.to(5_000);

  const region = (await regionBoxes(page)).get('upper_third')!;
  const card = (await page.locator(CARD).boundingBox())!;
  const photo = (await page.locator(`${MODULE} ${PHOTO}`).boundingBox())!;
  expect(card.y + card.height, 'the card ends inside the region').toBeLessThanOrEqual(region.bottom + 0.5);
  expect(photo.height, 'the photo gave height up rather than staying square').toBeLessThan(photo.width);

  await clock.to(25_000);
  const body = await page.locator(`${MODULE} ${TEXT}`).evaluate((el) => {
    const box = el.getBoundingClientRect();
    const last = el.querySelector('[data-camping-description]')!.getBoundingClientRect();
    return { overflow: getComputedStyle(el).overflow, bottom: box.bottom, textBottom: last.bottom };
  });
  expect(body.textBottom, 'the text runs past the bottom of its body').toBeGreaterThan(body.bottom);
  expect(body.overflow, 'and is not clipped by it').toBe('visible');
});

test('keeps the card its own column height under a taller module in the row above, its text turn inside the body above the bar', async ({ page }) => {
  // The longest record the module's README measures.
  const park =
    'Set within the wide\u2011open Texas Plains, Lake Meredith National Recreation Area offers a peaceful retreat in the heart of rugged grasslands. Over thousands of years, the Canadian River carved dramatic 200\u2011foot canyons\u2014known as breaks\u2014that now frame the lake in striking layers of color and texture. These quiet coves sustain an unexpectedly rich array of life, providing seven distinct habitats.';
  const description =
    'These areas are located south of the lake off of State Highway 136. There are large cottonwood trees that provide shade. The Mullinaw Creek area features the expanded Mullinaw Trails System . This trail system is open to hiking, biking, and horseback riding. NO OFF ROAD VEHICLES ALLOWED. No drinking water or flush toilets; vault-evaporator toilets only. Picnic tables, shade shelters, and grills. Horse corrals are located at Mullinaw Campground. The dirt roads can become impassable after rain.';
  const places = [
    named('McBride Canyon and Mullinaw Creek Campgrounds', {
      park: 'Lake Meredith National Recreation Area',
      parkDescription: park,
      description,
    }),
  ];
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, places, { intervalS: 20 });
  const measure = async () => {
    await timeline(page).to(25_000);
    return page.evaluate(() => {
      const module = document.querySelector('[data-camping]')!;
      const body = module.querySelector('[data-camping-text]')!.getBoundingClientRect();
      const text = module.querySelector('[data-camping-description]')!.getBoundingClientRect();
      const bar = module.querySelector('[data-progress]')!.getBoundingClientRect();
      return { bodyHeight: body.height, bodyBottom: body.bottom, textBottom: text.bottom, barTop: bar.top };
    });
  };

  await render(page, { edge_band: 3, modules: [{ region: 'bottom_left', module: 'camping', options: rotation.options }] });
  const alone = await measure();
  await render(page, {
    edge_band: 3,
    modules: [
      { region: 'top_right', module: 'tall' },
      { region: 'bottom_left', module: 'camping', options: rotation.options },
    ],
  });
  const underTall = await measure();

  expect(underTall.textBottom, 'the text ends inside the body rather than past it').toBeLessThanOrEqual(underTall.bodyBottom + 0.5);
  expect(underTall.textBottom, "the text ends above the rotation bar's top").toBeLessThanOrEqual(underTall.barTop);
  expect(underTall.bodyHeight, "the body is the height it has with no module above it, not the row's squeezed share").toBeCloseTo(alone.bodyHeight, 0);
});

test('draws the column card the size of a crafting card, 618.4 by 665.6 px, under a taller module at the kiosk viewport', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'kiosk', 'the figure is the kiosk viewport’s');
  const long = 'Words of a long campground description set at the prose step. '.repeat(14);
  await holdHostClock(page, HOST_TIME);
  const rotation = await staging(page, [named('Alpine', { description: long, parkDescription: long })], { intervalS: 20 });
  await render(page, {
    edge_band: 3,
    modules: [
      { region: 'top_right', module: 'tall' },
      { region: 'bottom_left', module: 'camping', options: rotation.options },
    ],
  });
  await expect(page.locator(CARD)).toBeVisible();
  const card = (await page.locator(CARD).boundingBox())!;

  expect(card.width, 'one frame column wide').toBeCloseTo(618.4, 0);
  expect(card.height, 'the height the header’s second line takes from the body, as a crafting card has').toBeCloseTo(665.6, 0);
});

test('shows that it is reading until its route answers', async ({ page }) => {
  const rotation = await staging(page, [named('Alpine')]);

  await rigOf(page).assertLoadingUntilAnswered(rotation, {
    holding: 0,
    text: 'Reading campgrounds…',
    then: async () => {
      await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText('Alpine');
    },
  });
});
