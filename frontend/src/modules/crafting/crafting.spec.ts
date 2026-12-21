import { LIVENESS_TIMEOUT_MS } from '../../lib/liveness';
import { HOLD_HOME_S } from '../../lib/marquee/marquee-clock';
import { asksBeyondTheShell, channelsBeyondTheTier, expect, watchTraffic } from '../../../tests/render/harness';
import { failed, MoodBoardPage, NONE } from '../../../tests/render/moodboard-page';
import { test, type Place } from './crafting.board';

const { ALMOST } = MoodBoardPage;
const FAILED = failed('crafting');

/** The photo host the publisher serves its images from; the page must never reach it. */
const IMAGE_HOST = 'irepo.primecp.com';

test('draws only what its own route answered and asks no other origin', async ({ board, baseURL }) => {
  const traffic = watchTraffic(board.page);
  const staged = await board.open(['Cabled hat', 'Linen apron', 'Nine patch']);

  const first = await board.turn();
  const next = await board.nextRead(['Cabled hat', 'Linen apron', 'Nine patch']);
  const reached = traffic.requests.map((request) => new URL(request.url)).filter((url) => url.protocol.startsWith('http'));

  expect(first.title, 'the first place’s card is shown').toBe('Cabled hat');
  expect(first.srcs[0], 'the photo is drawn from the bytes its own route answered').toMatch(/^blob:/);
  expect(first.photo, 'and they are the photo the card carries').toBe(0);
  expect(staged.bodies.length + next.bodies.length, 'two reads asked three places each').toBe(6);
  expect([...new Set(asksBeyondTheShell(traffic))], 'the asks beyond the shell are the one route of the module').toEqual(['/api/crafting']);
  expect(reached.filter((url) => url.origin !== new URL(baseURL!).origin).map((url) => url.href), 'no request of any type goes to another origin').toEqual([]);
  expect(reached.filter((url) => url.hostname === IMAGE_HOST).map((url) => url.href), 'none to the image host').toEqual([]);
  expect(channelsBeyondTheTier(traffic, baseURL), 'no channel opens').toEqual([]);
});

test('shows a changed answer on the next read without a reload', async ({ board }) => {
  await board.open(['old-0', 'old-1', 'old-2']);
  const before = await board.turn();

  const read = await board.nextRead(['new-0', 'new-1', 'new-2']);

  expect(before.title, 'the first read’s project is shown').toMatch(/^old-/);
  expect(read.askedEarly, 'it had not asked again before its interval was up').toBe(0);
  expect(read.turn.title, 'the changed answer is shown once the read lands').toMatch(/^new-/);
  expect(read.reloaded, 'the page never reloaded').toBe(false);
});

test('shows one project at a time, in order, at a non-default interval', async ({ board }) => {
  const titles = ['Cabled hat', 'Linen apron', 'Nine patch'];
  await board.open(titles, { intervalS: 17 });

  const turns = await board.turnsAt([8_500, 25_500, 42_500]);

  titles.forEach((title, index) => {
    expect(turns[index].title, `turn ${index} is the card handed at ${index}`).toBe(title);
    expect(turns[index].srcs, `turn ${index} draws one image`).toHaveLength(1);
    expect(turns[index].photo, `turn ${index} draws its own photo`).toBe(index);
    expect(turns[index].titleBottom, `turn ${index}'s title sits over its photo`).toBeLessThanOrEqual(turns[index].photoTop!);
  });
});

test('a reply outstanding does not hold the rotation', async ({ board }) => {
  const cycle = [0, 1, 2, 3, 4].map((index) => `turn-${index}`);

  const [first, ...next] = await board.turnsWhileAReadIsOutstanding(cycle, 11);

  const at = cycle.indexOf(first);
  expect(at, `the turn shown after the read began, ${first}, is one of the rotation`).toBeGreaterThanOrEqual(0);
  expect(next, 'with the read still outstanding, each interval moves one turn on').toEqual([cycle[(at + 1) % 5], cycle[(at + 2) % 5]]);
});

test('a place answering before the turn shown neither moves that turn nor is shown again after it', async ({ board }) => {
  const places = (second: Place) => ['k1', second, 'q1', 'k2', 's2', 'q2'];
  const cold = await board.open(places(FAILED), { intervalS: 120 });
  await expect.poll(() => cold.bodies.length, 'the first read asked every place').toBe(6);

  const before = await board.at(240_000 + ALMOST);
  const landed = (await board.nextRead(places('s1'))).turn;
  const later = await board.at(board.now + 120_000);

  expect(before.title, 'the third turn, s1 left out while sewing has s2').toBe('k2');
  expect(landed.title, 'the place that came back before the turn shown leaves that turn as it was').toBe('k2');
  expect(later.title, 'and the turn after it is the next place, not one shown again').toBe('s2');
});

test('moves a title wider than the card off its start within its turn', async ({ board }) => {
  await board.open(['A very long heirloom double wedding ring quilt with hand appliqued borders in faded heritage florals and pieced sashing', 'Cabled hat', 'Nine patch'], { intervalS: 120 });
  await board.advanceTo(100);
  await expect(board.part('title'), 'the title is registered with the marquee').toHaveAttribute('data-marquee');

  await board.advanceTo(100 + (HOLD_HOME_S + 1) * 1000);
  const scrolled = await board.part('title').locator('..').evaluate((el) => el.scrollLeft);

  expect(scrolled, 'the title column has moved off its start').toBeGreaterThan(0);
});

/** Each turn as a card's title or a failure's wording; the wordings are literals on purpose: deriving them from the module's own constants would pass on any wording. */
for (const [name, places, expected] of [
  [
    'a failure between two projects is its own turn, in its place',
    ['Cabled hat', NONE, 'Nine patch'],
    ['Cabled hat', 'No sewing project to show', 'Nine patch'],
  ],
  [
    'one craft with none and two failed feeds draw three turns',
    [NONE, FAILED, FAILED],
    ['No knitting project to show', 'Sewing feed unavailable', 'Quilting feed unavailable'],
  ],
] as const satisfies readonly (readonly [string, readonly Place[], readonly string[]])[]) {
  test(`draws a craft with no project as a failure turn of its own: ${name}`, async ({ board }) => {
    const staged = await board.open(places);

    const shown = await board.turnsAt([0.5, 1.5, 2.5, 3.5].map((turn) => turn * 11_000));

    expect(staged.bodies, 'the page asked each place').toHaveLength(places.length);
    expect(shown.map((turn) => turn.status || turn.title), 'each place is its own turn, a card by its title or a failure saying why, and no more').toEqual([...expected, expected[0]]);
  });
}

test('shows loading, then a project as soon as its place answers, and never unavailable', async ({ board }) => {
  const places = ['k1', 's1', 'q1'];
  const staged = await board.stage(places);
  const releaseFirst = staged.hold(0);
  staged.hold(1);
  await board.render(places);
  const loadingWhileNoneCameBack = await board.root.locator('[data-module-loading]').isVisible();

  releaseFirst();
  const shown = await board.turn();
  const loading = await board.root.locator('[data-module-loading]').count();
  const unavailable = await board.page.locator('[data-module-unavailable]').count();

  expect(loadingWhileNoneCameBack, 'loading while no place has come back').toBe(true);
  expect(shown.title, 'k1 is shown while s1 is still to answer').toBe('k1');
  expect(loading, 'and the loading marker is gone').toBe(0);
  expect(unavailable, 'and the module is never unavailable').toBe(0);
});

test('answers the display’s liveness while crafting’s reads are held open at its largest count', async ({ board }) => {
  const sixteen = { count: 16, from_newest: 16 };

  const liveness = await board.livenessWhileReadsAreHeld({ knitting: sixteen, sewing: sixteen, quilting: sixteen });

  expect(liveness.answeredInMs.length, 'liveness asks were made across three intervals while the module’s are held').toBeGreaterThanOrEqual(2);
  expect(Math.max(...liveness.answeredInMs), 'each was answered within its deadline').toBeLessThan(LIVENESS_TIMEOUT_MS);
  expect(liveness.unreachable, 'the display judged the backend there throughout').toBe(0);
});

test('shows why its route failed when no place answers', async ({ board }) => {
  const reason = 'The projects source did not answer.';
  const places = Array(3).fill(failed('crafting', 503, reason, 'upstream_unavailable'));
  const release = (await board.stage(places)).hold();
  await board.render(places);
  await expect(board.root.locator('[data-module-loading]'), 'the loading marker is drawn while the reply is held').not.toBeEmpty();

  release();

  await expect(board.root.locator('[data-module-unavailable]'), 'the route’s failure is the line drawn').toContainText(reason);
  await expect(board.root.locator('[data-module-loading]'), 'and the loading marker is gone').toHaveCount(0);
});

test.describe('at a device pixel ratio of 2', () => {
  test.use({ deviceScaleFactor: 2 });

  test('asks for the box its photo element is drawn in, in device pixels, a read begun on a failed feed’s turn too', async ({ board }) => {
    const places = ['Cabled hat', FAILED, 'Nine patch'];
    const first = await board.open(places, { intervalS: 200 });
    const photo = (await board.part('photo').boundingBox())!;

    const onTheFailedTurn = await board.at(250_000);
    const next = await board.nextRead(places);
    const asked = new Set(([...first.bodies, ...next.bodies] as { width: number; height: number }[]).map(({ width, height }) => `${width}×${height}`));

    expect(onTheFailedTurn.status, 'sewing’s failed feed is the turn shown when the next read begins').not.toBe('');
    expect([...asked], 'every read, a read begun on a failed feed’s turn too, asked for the box the photo element is drawn in, in device pixels').toEqual([`${Math.floor(photo.width * 2)}×${Math.floor(photo.height * 2)}`]);
  });
});
