import type { Page } from '@playwright/test';

import type { CraftingCraft, CraftingPayload, CraftingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { HOLD_HOME_S } from '../../lib/marquee/marquee-clock';
import type { ModuleAnswer } from '../../lib/payload';
import {
  advanceHostClock,
  asksBeyondTheShell,
  channelsBeyondTheTier,
  expect,
  holdHostClock,
  render,
  serveModuleData,
  test,
  watchTraffic,
  type Traffic,
} from '../../../tests/render/harness';
import { bmpAt, heldReplies, HOST_TIME, MoodBoardRig, pixelAt, placed, rotating, pixelShown, type Rotation } from '../../../tests/render/moodboard-rig';

const SURFACE = { module: 'crafting' };
const MODULE = '[data-module="crafting"]';
const TITLE = '[data-crafting-title]';
const MODULE_UNAVAILABLE = '[data-module-unavailable]';

/** The page's read cadence for this module, as a literal (docs/contracts/module-contract.md § Cadence and TTL are chosen together). */
const READ_INTERVAL_MS = 5 * 60 * 1000;
const MEASURE_FRAME_MS = 100;

/** The photo host the publisher serves its images from; the page must never reach it (SRS073<!-- The crafting module fetches a photo only for a post in its craft's window, at an https address on its source's image host -->). */
const IMAGE_HOST = 'irepo.primecp.com';

/** The asks beyond the shell are the module's one route, no request of any type goes to another origin or to the image host, and no channel opens. */
function assertOwnRoute(traffic: Traffic, baseURL: string | undefined) {
  expect([...new Set(asksBeyondTheShell(traffic))].sort(), 'the asks beyond the shell are the one route of the module').toEqual(['/api/crafting']);
  const reached = traffic.requests.map((request) => new URL(request.url)).filter((url) => url.protocol === 'http:' || url.protocol === 'https:');
  expect(reached.filter((url) => url.origin !== new URL(baseURL!).origin).map((url) => url.href), 'no request of any type goes to another origin').toEqual([]);
  expect(reached.filter((url) => url.hostname === IMAGE_HOST).map((url) => url.href), 'none to the image host').toEqual([]);
  expect(channelsBeyondTheTier(traffic, baseURL), 'no channel opens').toEqual([]);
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
  const holds = heldReplies();
  const served = await serveModuleData(page, async (_asked, body) => {
    const { craft, position } = body as CraftingRequest;
    const at = (position - 1) * 3 + CRAFTS.indexOf(craft);
    await holds.wait(at);
    const title = turns[at];
    return typeof title !== 'string'
      ? title
      : { status: 200, data: { title, mediaType: 'image/jpeg', photo: bmpAt(at).toString('base64') } satisfies CraftingPayload };
  });
  return {
    options,
    bodies: served.bodies as CraftingRequest[],
    /** Holds the next reply to the place of turn `at`, the read's last ask unless named, until the returned release is called. */
    heldReply: (at = turns.length - 1) => holds.hold(at),
  };
}

/** The turn the card shows: its title, failure status, photo and bar, and where the title and photo sit. */
async function turnDrawn(page: Page) {
  // A project's photo is drawn from its card after the turn changes; a failed turn has none.
  await page.waitForFunction(
    () =>
      document.querySelector('[data-module="crafting"] [data-card-status-label]') !== null ||
      document.querySelector('[data-crafting-photo]')?.getAttribute('src')?.startsWith('blob:'),
  );
  return page.evaluate(async () => {
    const card = document.querySelector<HTMLElement>('[data-module="crafting"] [data-card]')!;
    const title = card.querySelector('[data-crafting-title]')!;
    const photo = card.querySelector('[data-crafting-photo]');
    const bar = card.querySelector('[data-progress]');
    const segments = [...card.querySelectorAll('[data-progress-segment]')].filter(
      (segment) => getComputedStyle(segment).display !== 'none',
    );
    return {
      title: title.textContent ?? '',
      status: card.querySelector('[data-card-status-label]')?.textContent ?? '',
      srcs: [...document.querySelectorAll('[data-module="crafting"] img')].flatMap((img) => img.getAttribute('src') ?? []),
      segments: segments.length,
      lit: segments.findIndex((segment) => segment.classList.contains('filled')),
      barVisible:
        bar !== null && getComputedStyle(bar).visibility === 'visible' && bar.getBoundingClientRect().height > 0,
      titleBottom: title.getBoundingClientRect().bottom,
      photoTop: photo?.getBoundingClientRect().top ?? null,
    };
  });
}

/** The rig of the shapes every mood board shows, run on crafting's page: the turn is its title. */
const rigOf = (page: Page) =>
  new MoodBoardRig(page, SURFACE, {
    readIntervalMs: READ_INTERVAL_MS,
    turn: async () => (await turnDrawn(page)).title,
    title: async () => (await turnDrawn(page)).title,
  });

/** The turn the card shows, and the pixel of the photo it draws. */
async function turnShown(page: Page) {
  const turn = await turnDrawn(page);
  return { ...turn, pixel: await pixelShown(page, SURFACE) };
}

type Turn = Awaited<ReturnType<typeof turnShown>>;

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

test('draws only what its own route answered and asks no other origin', async ({
  page,
  baseURL,
}) => {
  await holdHostClock(page, HOST_TIME);
  const traffic = watchTraffic(page);
  const rotation = await staging(page, ['Cabled hat', 'Linen apron', 'Nine patch']);
  await render(page, placed(SURFACE, rotation.options));

  await expect(page.locator(`${MODULE} ${TITLE}`)).toHaveText('Cabled hat');
  const first = await turnShown(page);
  expect(first.srcs[0], 'the photo is drawn from the bytes its own route answered').toMatch(/^blob:/);
  expect(first.pixel, 'and they are the photo the card carries').toEqual(pixelAt(0));

  await advanceHostClock(page, READ_INTERVAL_MS + 1_000);
  await expect.poll(() => rotation.bodies.length, 'the next read asked its three places').toBe(6);
  assertOwnRoute(traffic, baseURL);
});

/**
 * A place answering before the turn shown neither moves that turn nor is shown again after it: the
 * cold rotation is at `before` showing its turn, the warm answers land at the next read, `landed`
 * shows the same turn, and the turns after it are `later`. Times are since the page rendered.
 */
async function assertEarlierPlace(
  rig: MoodBoardRig,
  options: {
    cold: () => Promise<Rotation>;
    warm: () => Promise<Rotation>;
    asks: number;
    before: [at: number, turn: string, why: string];
    landed: [at: number, turn: string];
    later: [at: number, turn: string][];
  },
) {
  const { page } = rig;
  const shows = (turn: string, why: string) => expect.poll(async () => (await turnDrawn(page)).title, why).toBe(turn);
  const cold = await rotating(page, SURFACE, options.cold);
  await expect.poll(() => cold.bodies.length, 'the first read asked every place').toBe(options.asks);
  await rig.advanceTo(options.before[0]);
  await shows(options.before[1], options.before[2]);

  const warm = await options.warm();
  await rig.advanceTo(options.landed[0]);
  await expect.poll(() => warm.bodies.length, 'the next read asked every place').toBe(options.asks);

  await shows(options.landed[1], 'the place that came back before the turn shown leaves that turn as it was');
  for (const [at, turn] of options.later) {
    await rig.advanceTo(at);
    await shows(turn, 'and the turns after it are the next places, not one shown again');
  }
}

test('shows a changed answer on the next read without a reload', async ({ page }) => {
  await rigOf(page).assertChangedAnswer({
    before: () => staging(page, ['old-0', 'old-1', 'old-2']),
    after: () => staging(page, ['new-0', 'new-1', 'new-2']),
    was: /^old-/,
    becomes: /^new-/,
    asks: 3,
  });
});

/** A rotation interval other than the schema's default. */
const NON_DEFAULT_INTERVAL_S = 17;

test('shows one project at a time, in order, at a non-default interval', async ({
  page,
}) => {
  const titles = ['Cabled hat', 'Linen apron', 'Nine patch'];
  await rotating(page, SURFACE, () => staging(page, titles, { intervalS: NON_DEFAULT_INTERVAL_S }));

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

test('a reply outstanding does not hold the rotation', async ({ page }) => {
  const rotation = await rotating(page, SURFACE, () => staging(page, titled('turn')));

  await rigOf(page).assertOutstandingRead(rotation, { intervalMs: 11_000, cycle: titled('turn') });
});

test('a place answering before the turn shown neither moves that turn nor is shown again after it', async ({ page }) => {
  const places = (second: Staged) => ['k1', second, 'q1', 'k2', 's2', 'q2'];
  await assertEarlierPlace(rigOf(page), {
    cold: () => staging(page, places(FAILED_FEED), { intervalS: 120 }),
    warm: () => staging(page, places('s1'), { intervalS: 120 }),
    asks: 6,
    before: [240_000 + MoodBoardRig.ALMOST, 'k2', 'the third turn, s1 left out while sewing has s2'],
    landed: [READ_INTERVAL_MS + MoodBoardRig.ALMOST, 'k2'],
    later: [[READ_INTERVAL_MS + MoodBoardRig.ALMOST + 120_000, 's2']],
  });
});

const OVERFLOWING =
  'A very long heirloom double wedding ring quilt with hand appliqued borders in faded heritage florals and pieced sashing';

test('moves a title wider than the card off its start within its turn', async ({ page }) => {
  await rotating(page, SURFACE, () => staging(page, [OVERFLOWING, 'Cabled hat', 'Nine patch'], { intervalS: 120 }));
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
  test(`draws a craft with no project as a failure turn of its own: ${name}`, async ({ page }) => {
    const rotation = await rotating(page, SURFACE, () => staging(page, turns));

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

test('shows loading, then each project as its place answers just inside the read time, and never unavailable', async ({ page }) => {
  await holdHostClock(page, HOST_TIME);
  await rigOf(page).assertStaggered({
    stage: () => staging(page, ['k1', FAILED_FEED, NO_PROJECT, 'k2', 's2']),
    places: 5,
    intervalMs: 11_000,
    second: 'k2',
    last: 's2',
  });
});

test('answers the display’s liveness while crafting’s reads are held open at its largest count', async ({ page }) => {
  const sixteen = { count: 16, from_newest: 16 };
  await rigOf(page).assertLiveness({ knitting: sixteen, sewing: sixteen, quilting: sixteen });
});

test('shows why its route failed when no place answers', async ({ page }) => {
  const REASON = 'The projects source did not answer.';
  const failing: ModuleAnswer = { status: 503, data: { module: 'crafting', cause: 'upstream_unavailable', message: REASON } satisfies UpstreamFailure };
  const rotation = await staging(page, [failing, failing, failing]);

  await rigOf(page).assertLoadingUntilAnswered(rotation, {
    then: async () => {
      await expect(page.locator(`[data-region="middle_center"] ${MODULE_UNAVAILABLE}`)).toContainText(REASON);
    },
  });
});

test.describe('the box asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  for (const { region, fractional } of [
    { region: 'upper_third', fractional: true },
    { region: 'top_left', fractional: false },
  ]) {
    test(`asks for the box it draws each photo in, in device pixels, in ${region}`, async ({ page }) => {
      await holdHostClock(page, HOST_TIME);
      const rotation = await staging(page, ['Cabled hat', FAILED_FEED, 'Nine patch'], { intervalS: 200 });
      const photo = await rigOf(page).renderedWithALateFont(rotation.options, region);
      await advanceHostClock(page, 250_000);
      await expect(page.locator(`${MODULE} [data-card-status-label]`), 'sewing’s failed feed is the turn shown').toBeVisible();

      await advanceHostClock(page, READ_INTERVAL_MS - 250_000);
      await expect.poll(() => rotation.bodies.length, 'a second read, begun on the failed feed’s turn, asked').toBe(6);

      if (fractional) expect(!Number.isInteger(photo.width) || !Number.isInteger(photo.height), `the ${region} photo box ${photo.width} × ${photo.height} has a side that is not a whole pixel`).toBe(true);
      MoodBoardRig.assertBoxes(rotation.bodies, photo);
    });
  }
});
