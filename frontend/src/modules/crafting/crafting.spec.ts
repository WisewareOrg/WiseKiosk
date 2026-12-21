import { LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { HOLD_HOME_S } from '../../lib/marquee/marquee-clock';
import { asksBeyondTheShell, channelsBeyondTheTier, expect, watchTraffic } from '../../../tests/render/harness';
import { boxesAsked, failed, MoodBoardPage, NONE } from '../../../tests/render/moodboard-page';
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

test('shows loading, then each project as its place answers just inside the read time, and never unavailable', async ({ board }) => {
  const shown = await board.stagger(['k1', FAILED, NONE, 'k2', 's2'], 11, { second: 'k2', last: 's2' });

  expect(shown.loadingAtFirst, 'loading while no place has come back').toBe(true);
  expect(shown.secondShownAfterMs, 'k2 is shown inside the read timeout of s2’s ask').toBeLessThan(REQUEST_TIMEOUT_MS);
  expect(shown.loadingWithSecond, 'and the loading marker is gone').toBe(0);
  expect(shown.lastShownAfterMs, 's2 is shown within a rotation of answering: five places of one 11 s turn').toBeLessThanOrEqual(5 * 11_000);
  expect(shown.unavailable, 'and the module is never unavailable').toBe(0);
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

test.describe('the box asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  for (const { region, fractional } of [
    { region: 'upper_third', fractional: true },
    { region: 'top_left', fractional: false },
  ]) {
    test(`asks for the box it draws each photo in, in device pixels, in ${region}`, async ({ board }) => {
      const places = ['Cabled hat', FAILED, 'Nine patch'];
      const first = await board.open(places, { intervalS: 200, region, edgeBand: 24, lateFont: true });
      const photo = await board.photoBox();
      // TST154 needs one region whose box is a fraction of a pixel on a side; this row is it.
      if (fractional) expect(!Number.isInteger(photo.width) || !Number.isInteger(photo.height), `the ${region} photo box ${photo.width} × ${photo.height} has a side that is a fraction of a pixel`).toBe(true);

      const onTheFailedTurn = await board.at(250_000);
      const next = await board.nextRead(places);

      expect(onTheFailedTurn.status, 'sewing’s failed feed is the turn shown when the next read begins').not.toBe('');
      expect(boxesAsked([...first.bodies, ...next.bodies]), 'every read, the one begun on the failed feed’s turn too, asked for the drawn box in device pixels, rounded down').toEqual([`${Math.floor(photo.width * 2)}×${Math.floor(photo.height * 2)}`]);
    });
  }
});
