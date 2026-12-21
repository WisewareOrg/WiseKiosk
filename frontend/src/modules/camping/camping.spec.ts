import type { Page } from '@playwright/test';

import type { CampingPayload, CampingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import type { ModuleAnswer } from '../../lib/payload';
import {
  advanceHostClock,
  expect,
  holdHostClock,
  render,
  serveModuleData,
  test,
} from '../../../tests/render/harness';
import { bmpAt, heldReplies, HOST_TIME, MoodBoardRig, pixelAt, placed, rotating, pixelShown } from '../../../tests/render/moodboard-rig';

const SURFACE = { module: 'camping' };
const MODULE = '[data-module="camping"]';
const TITLE = '[data-camping-title]';
const PARK = '[data-camping-park]';
const PHOTOS = '[data-camping-photos]';
const TEXT = '[data-camping-text]';
const LOADING = '[data-module-loading]';
const MODULE_UNAVAILABLE = '[data-module-unavailable]';

/** The page's read cadence for this module, as a literal (docs/contracts/module-contract.md § Cadence and TTL are chosen together). */
const READ_INTERVAL_MS = 5 * 60 * 1000;
const ALMOST = 10_000;
const MEASURE_FRAME_MS = 100;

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
      document.querySelector('[data-module="camping"] [data-card-status-label]') !== null ||
      document.querySelector('[data-camping-photo]')?.getAttribute('src')?.startsWith('blob:'),
  );
  return page.evaluate(async () => {
    const module = document.querySelector<HTMLElement>('[data-module="camping"]')!;
    const card = module.querySelector<HTMLElement>('[data-card]')!;
    const drawn = (selector: string) => {
      const element = module.querySelector<HTMLElement>(selector);
      return element !== null && element.checkVisibility({ visibilityProperty: true });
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


/** The shortest interval the configuration admits at `photos` photos a campground: the longer of 12.21 s and 6 s a photo. */
const shortestIntervalS = (photos: number) => Math.max(12.21, 6 * photos);

test('draws a campground’s name, its park with its state or alone, and its descriptions', async ({ page }) => {
  const answered = 'Split Mountain Group Campground (Reservations Required) - Loop A, Milepost 4';
  await rotating(page, SURFACE, () =>
    staging(
      page,
      [
        named(answered, { park: 'Dinosaur National Monument', state: 'UT' }),
        named('Lone', { park: 'Yellowstone National Park', state: '', parkDescription: '' }),
      ],
      { intervalS: 20 },
    ),
  );
  const clock = timeline(page);

  const photoTurn = await clock.to(5_000);
  const paired = await clock.to(25_000);
  await clock.to(45_000);
  const lone = await clock.to(65_000);

  expect([photoTurn.kind, paired.kind, lone.kind]).toEqual(['photo', 'text', 'text']);
  expect(photoTurn.name, 'the photo turn’s first line is the name exactly as answered').toBe(answered);
  expect(paired.name, 'and so is the text turn’s').toBe(answered);
  expect(photoTurn.park, 'the park’s full name then the state').toBe('Dinosaur National Monument · UT');
  expect(lone.park, 'the park alone where the answer carries no state').toBe('Yellowstone National Park');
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

test('carries no text, image or link but its campground’s own', async ({ page }) => {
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

/** A name and a park line each wider than the card at every viewport, the name the widest the module's record measures. */
const WIDE_NAME = 'McBride Canyon and Mullinaw Creek Campgrounds';
const WIDE_PARK = 'Lake Meredith National Recreation Area and Several Adjoining Preserves';

test('brings a name and a park line each wider than the card wholly into view within the shortest interval', async ({ page }) => {
  const interval = shortestIntervalS(1);
  await rotating(page, SURFACE, () => staging(page, [named(WIDE_NAME, { park: WIDE_PARK })], { intervalS: interval }));
  await page.clock.runFor(MEASURE_FRAME_MS);
  const columns = [page.locator(`${MODULE} ${TITLE}`).locator('..'), page.locator(`${MODULE} ${PARK}`).locator('..')];
  const SAMPLE_MS = 250;

  // Each turn restarts the reveal, so the farthest each line has been carried is read per turn.
  let elapsed = MEASURE_FRAME_MS;
  const distances = await Promise.all(columns.map((column) => column.evaluate((el) => el.scrollWidth - el.clientWidth)));
  for (const turn of ['photo', 'text']) {
    const turnEndMs = (turn === 'photo' ? interval : 2 * interval) * 1_000;
    const farthest = columns.map(() => 0);
    while (elapsed < turnEndMs - SAMPLE_MS) {
      await page.clock.runFor(SAMPLE_MS);
      elapsed += SAMPLE_MS;
      const at = await Promise.all(columns.map((column) => column.evaluate((el) => el.scrollLeft)));
      at.forEach((scrollLeft, index) => (farthest[index] = Math.max(farthest[index], scrollLeft)));
    }
    farthest.forEach((carried, index) => {
      expect(distances[index], `line ${index + 1} is wider than the card`).toBeGreaterThan(0);
      expect(carried, `line ${index + 1}’s hidden end is brought into view within the ${turn} turn`).toBeGreaterThanOrEqual(distances[index] - 1);
    });
  }
});

/** Literals on purpose: the unit test states the wordings, and a spec that derived this one from the code would pass on any wording. */
const WORDING = { none: 'No campgrounds right now', failed: 'The campground source did not answer.' } as const;
const FAILING_SOURCE: ModuleAnswer = { status: 503, data: { module: 'camping', cause: 'upstream_unavailable', message: WORDING.failed } satisfies UpstreamFailure };

for (const [cause, places, says] of [
  ['a place having none to show', [NO_CAMPGROUND, NO_CAMPGROUND], WORDING.none],
  ['the source failing', [FAILING_SOURCE, FAILING_SOURCE], WORDING.failed],
] as const satisfies readonly (readonly [string, readonly Staged[], string])[]) {
  test(`says why on the card when no campground comes back: ${cause}`, async ({ page }) => {
    const rotation = await staging(page, places);
    await holdHostClock(page, HOST_TIME);
    await render(page, placed(SURFACE, rotation.options));

    const clock = timeline(page);
    const first = await clock.to(1_000);
    const later = await clock.to(150_000);

    for (const turn of [first, later]) {
      expect(turn.kind).toBe('closed');
      expect(turn.status, 'the closed card says why').toBe(says);
      expect(turn.segments, 'the bar is one segment').toBe(1);
      expect(turn.lit, 'and it is lit').toBe(0);
      expect(turn.barVisible, 'and drawn').toBe(true);
    }
    await expect(page.locator(LOADING), 'it is never the loading line').toHaveCount(0);
    await expect(page.locator(MODULE_UNAVAILABLE), 'nor a line of its own').toHaveCount(0);
  });
}

test('shows a place drawn afresh on the next read without a reload', async ({ page }) => {
  await rigOf(page).assertChangedAnswer({
    before: () => staging(page, [named('old-0'), named('old-1')], { intervalS: 20 }),
    after: () => staging(page, [named('new-0'), named('new-1')], { intervalS: 20 }),
    was: /^old-/,
    becomes: /^new-/,
    asks: 2,
  });
});

/** A rotation interval other than the schema's default. */
const NON_DEFAULT_INTERVAL_S = 30;

test('shows one campground at a time, photo turn then text turn, in order, at a non-default interval', async ({ page }) => {
  const names = ['Alpine', 'Bog', 'Creek'];
  await rotating(page, SURFACE, () => staging(page, names.map((name) => named(name)), { intervalS: NON_DEFAULT_INTERVAL_S }));

  const clock = timeline(page);
  const shown: string[] = [];
  for (let turn = 0; turn <= names.length * 2; turn += 1) {
    shown.push(standing(await clock.to((turn + 0.5) * NON_DEFAULT_INTERVAL_S * 1000), turn >> 1 < names.length ? turn >> 1 : 0, 1));
  }

  expect(shown).toEqual(['Alpine/photo0', 'Alpine/text', 'Bog/photo0', 'Bog/text', 'Creek/photo0', 'Creek/text', 'Alpine/photo0']);
});

test('a read landing mid-turn moves on to the next turn, not the first', async ({ page }) => {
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

test('a read left outstanding does not hold the rotation', async ({ page }) => {
  // The turns are 12.5 s and every measure falls inside the 35 s the framework gives the held ask.
  const rotation = await rotating(page, SURFACE, () => staging(page, [named('Alpine'), named('Bog')], { intervalS: 12.5 }));

  await rigOf(page).assertOutstandingRead(rotation, { intervalMs: 12_500, cycle: ['Alpine/photo', 'Alpine/text', 'Bog/photo', 'Bog/text'] });
});

for (const photos of [1, 2, 3]) {
  test(`shows each of ${photos} photos and each description within the shortest interval`, async ({ page }) => {
    const interval = shortestIntervalS(photos);
    await rotating(page, SURFACE, () => staging(page, [named('Alpine', { photos })], { intervalS: interval }));
    const clock = timeline(page);
    const share = (interval * 1000) / photos;

    for (let photo = 0; photo < photos; photo += 1) {
      const early = await clock.to(photo * share + 1_000);
      const late = await clock.to((photo + 1) * share - 1_000);
      expect(early.pixel, `photo ${photo} is shown just after its step begins`).toEqual(pixelOf(0, photo));
      expect(late.pixel, 'and until just before the next').toEqual(pixelOf(0, photo));
      expect(late.images, 'a step is a cut: one image element').toBe(1);
      expect(late.kind).toBe('photo');
    }
    const text = await clock.to(interval * 1000 + 1_000);
    expect(text.kind, 'the text turn follows the last photo').toBe('text');
    expect([text.parkDescription.text, text.parkDescription.visible], 'the park’s description is drawn').toEqual(['About the park of Alpine.', true]);
    expect([text.description.text, text.description.visible], 'and the campground’s own').toEqual(['About Alpine.', true]);
  });
}

test('shows loading, then each campground as its place answers just inside the read time, and never unavailable', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await rigOf(page).assertStaggered({
    stage: () => staging(page, [named('A'), FAILED_SOURCE, NO_CAMPGROUND, named('B'), named('C')], { intervalS: 20 }),
    places: 5,
    intervalMs: 20_000,
    second: 'B',
    last: 'C',
  });
});

test('reopens on a campground’s photo turn after a failed read recovers', async ({ page }) => {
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

test('a turn change, a photo step and a landed read relabel in place', async ({ page }) => {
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

test.describe('the box asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  for (const { region, fractional } of [
    { region: 'upper_third', fractional: true },
    { region: 'top_left', fractional: false },
  ]) {
    test(`asks for the box it draws each photo in, in device pixels, in ${region}`, async ({ page }) => {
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

      if (fractional) expect(!Number.isInteger(photo.width) || !Number.isInteger(photo.height), `the ${region} photo box ${photo.width} × ${photo.height} has a side that is not a whole pixel`).toBe(true);
      MoodBoardRig.assertBoxes([...rotation.bodies, ...closed.bodies], photo);
    });
  }
});

test('answers the display’s liveness while camping’s reads are held open at its largest configuration', async ({ page }) => {
  await rigOf(page).assertLiveness({ count: 24, photos_per_campground: 14 });
});

