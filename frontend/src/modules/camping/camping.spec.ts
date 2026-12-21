import type { Locator } from '@playwright/test';

import { LIVENESS_TIMEOUT_MS, REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { expect } from '../../../tests/render/harness';
import { boxesAsked, failed, MoodBoardPage, NONE } from '../../../tests/render/moodboard-page';
import { camping, named, test } from './camping.board';

const { ALMOST } = MoodBoardPage;
const READ_INTERVAL_MS = camping.readIntervalMs;
const FAILED = failed('camping');

/** The shortest interval the configuration admits at `photos` photos a campground: the longer of 12.21 s and 6 s a photo. */
const shortestIntervalS = (photos: number) => Math.max(12.21, 6 * photos);

test('draws a campground’s name, its park with its state or alone, and its descriptions', async ({ board }) => {
  const answered = 'Split Mountain Group Campground (Reservations Required) - Loop A, Milepost 4';
  await board.open([named(answered, { park: 'Dinosaur National Monument', state: 'UT' }), named('Lone', { park: 'Yellowstone National Park', state: '', parkDescription: '' })], { intervalS: 20 });

  const [photoTurn, paired, , lone] = await board.turnsAt([5_000, 25_000, 45_000, 65_000]);
  const body = (await board.part('text').boundingBox())!;

  expect([photoTurn.kind, paired.kind, lone.kind], 'the turns are photo, then text, then the lone campground’s text').toEqual(['photo', 'text', 'text']);
  expect(photoTurn.title, 'the photo turn’s first line is the name exactly as answered').toBe(answered);
  expect(paired.title, 'and so is the text turn’s').toBe(answered);
  expect(photoTurn.park, 'the park’s full name then the state').toBe('Dinosaur National Monument · UT');
  expect(lone.park, 'the park alone where the answer carries no state').toBe('Yellowstone National Park');
  expect(paired.parkDescription.visible, 'the park’s paragraph is drawn').toBe(true);
  expect(paired.divider.visible, 'and its divider').toBe(true);
  expect(paired.parkDescription.bottom, 'the park’s description sits above the campground’s').toBeLessThanOrEqual(paired.description.top);
  expect(lone.parkDescription.text, 'the empty paragraph is still in the document').toBe('');
  expect(lone.parkDescription.visible, 'but not drawn').toBe(false);
  expect(lone.divider.present, 'its divider is hidden, not removed').toBe(1);
  expect(lone.divider.visible, 'and not drawn').toBe(false);
  expect(lone.description.visible, 'the campground’s own paragraph is drawn alone').toBe(true);
  expect((lone.description.top + lone.description.bottom) / 2, 'the lone paragraph is centred in the body').toBeCloseTo(body.y + body.height / 2, 0);
});

/** Every text the module carries, trimmed, and how many links. */
const carriedBy = (root: Locator) =>
  root.evaluate((module) => {
    const walker = document.createTreeWalker(module, NodeFilter.SHOW_TEXT);
    const texts: string[] = [];
    for (let node = walker.nextNode(); node; node = walker.nextNode()) if (node.textContent?.trim()) texts.push(node.textContent.trim());
    return { texts, links: module.querySelectorAll('a').length };
  });

test('carries no text, image or link but its campground’s own', async ({ board }) => {
  await board.open([named('Split Mountain', { park: 'Dinosaur National Monument' })], { intervalS: 20 });

  const turns = [];
  for (const ms of [5_000, 25_000]) turns.push({ ...(await board.at(ms)), ...(await carriedBy(board.root)) });

  for (const turn of turns) {
    expect(turn.texts, `the ${turn.kind} turn carries these texts and no other`).toEqual(['Split Mountain', 'Dinosaur National Monument · UT', 'About the park of Split Mountain.', 'About Split Mountain.']);
    expect(turn.images, `exactly one image element on the ${turn.kind} turn`).toBe(1);
    expect(turn.links, `no link on the ${turn.kind} turn`).toBe(0);
  }
});

/** A name and a park line each wider than the card at every viewport, the name the widest the module's record measures. */
const WIDE = named('McBride Canyon and Mullinaw Creek Campgrounds', { park: 'Lake Meredith National Recreation Area and Several Adjoining Preserves' });

test('brings a name and a park line each wider than the card wholly into view within the shortest interval', async ({ board }) => {
  const interval = shortestIntervalS(1);
  await board.open([WIDE], { intervalS: interval });
  await board.advanceTo(100);
  const columns = [board.part('title').locator('..'), board.part('park').locator('..')];
  const hidden = await Promise.all(columns.map((column) => column.evaluate((el) => el.scrollWidth - el.clientWidth)));

  // Each turn restarts the reveal, so the farthest each line has been carried is read per turn.
  const farthest = { photo: columns.map(() => 0), text: columns.map(() => 0) };
  for (const [turn, endMs] of [['photo', interval * 1000], ['text', 2 * interval * 1000]] as const) {
    for (let at = board.now; at < endMs - 250; at = board.now) {
      await board.advanceTo(at + 250);
      (await Promise.all(columns.map((column) => column.evaluate((el) => el.scrollLeft)))).forEach((left, line) => (farthest[turn][line] = Math.max(farthest[turn][line], left)));
    }
  }

  hidden.forEach((width, line) => expect(width, `line ${line + 1} is wider than the card`).toBeGreaterThan(0));
  for (const turn of ['photo', 'text'] as const) {
    farthest[turn].forEach((carried, line) => expect(carried, `line ${line + 1}’s hidden end is brought into view within the ${turn} turn`).toBeGreaterThanOrEqual(hidden[line] - 1));
  }
});

/** Literals on purpose: the unit test states the wordings, and a spec that derived this one from the code would pass on any wording. */
const WORDING = { none: 'No campgrounds right now', failed: 'The campground source did not answer.' } as const;

/** The progress bar's segments drawn, the one lit, and whether the bar is drawn. */
const barOf = (root: Locator) =>
  root.evaluate((module) => {
    const segments = [...module.querySelectorAll('[data-progress-segment]')].filter((segment) => getComputedStyle(segment).display !== 'none');
    const bar = module.querySelector('[data-progress]');
    return { segments: segments.length, lit: segments.findIndex((segment) => segment.classList.contains('filled')), drawn: bar !== null && getComputedStyle(bar).visibility === 'visible' && bar.getBoundingClientRect().height > 0 };
  });

for (const [cause, place, says] of [
  ['a place having none to show', NONE, WORDING.none],
  ['the source failing', failed('camping', 503, WORDING.failed, 'upstream_unavailable'), WORDING.failed],
] as const) {
  test(`says why on the card when no campground comes back: ${cause}`, async ({ board }) => {
    await board.stage([place, place]);
    await board.render([place, place]);

    const turns = [];
    for (const ms of [1_000, 150_000]) turns.push({ ...(await board.at(ms)), bar: await barOf(board.root) });
    const loading = await board.root.locator('[data-module-loading]').count();
    const unavailable = await board.page.locator('[data-module-unavailable]').count();

    for (const turn of turns) {
      expect(turn.kind, 'the card is closed').toBe('closed');
      expect(turn.status, 'the closed card says why').toBe(says);
      expect(turn.bar.segments, 'the bar is one segment').toBe(1);
      expect(turn.bar.lit, 'and it is lit').toBe(0);
      expect(turn.bar.drawn, 'and drawn').toBe(true);
    }
    expect(loading, 'it is never the loading line').toBe(0);
    expect(unavailable, 'nor a line of its own').toBe(0);
  });
}

test('shows a place drawn afresh on the next read without a reload', async ({ board }) => {
  await board.open([named('old-0'), named('old-1')], { intervalS: 20 });
  const before = await board.turn();

  const read = await board.nextRead([named('new-0'), named('new-1')]);

  expect(before.title, 'the first read’s campground is shown').toMatch(/^old-/);
  expect(read.askedEarly, 'it had not asked again before its interval was up').toBe(0);
  expect(read.turn.title, 'the changed answer is shown once the read lands').toMatch(/^new-/);
  expect(read.reloaded, 'the page never reloaded').toBe(false);
});

test('shows one campground at a time, photo turn then text turn, in order, at a non-default interval', async ({ board }) => {
  await board.open(['Alpine', 'Bog', 'Creek'].map((name) => named(name)), { intervalS: 30 });

  const shown = await board.turnsAt([0.5, 1.5, 2.5, 3.5, 4.5, 5.5, 6.5].map((turn) => turn * 30_000));

  expect(shown.map(camping.label), 'each campground’s photo turn then its text turn, then the first again').toEqual(['Alpine/photo0', 'Alpine/text', 'Bog/photo0', 'Bog/text', 'Creek/photo0', 'Creek/text', 'Alpine/photo0']);
});

test('a read landing mid-turn moves on to the next turn, not the first', async ({ board }) => {
  // Three photos of 40 s each over a 120 s photo turn, so the read at 300 s lands 60 s into a photo turn, in its second photo.
  const places = [named('Alpine', { photos: 3 })];
  await board.open(places, { intervalS: 120 });

  const before = camping.label(await board.at(READ_INTERVAL_MS - ALMOST));
  const afterTheLanding = camping.label((await board.nextRead(places)).turn);
  const later = camping.label(await board.at(READ_INTERVAL_MS + 30_000));

  expect(before, 'the read lands while the second photo is shown').toBe('Alpine/photo1');
  expect(afterTheLanding, 'the second photo is still the one shown, not the first again').toBe('Alpine/photo1');
  expect(later, 'and the next photo step is the third').toBe('Alpine/photo2');
});

test('a read left outstanding does not hold the rotation', async ({ board }) => {
  const cycle = ['Alpine/photo0', 'Alpine/text', 'Bog/photo0', 'Bog/text'];

  // The turns are 12.5 s and every measure falls inside the 35 s the framework gives the held ask.
  const [first, ...next] = await board.turnsWhileAReadIsOutstanding([named('Alpine'), named('Bog')], 12.5);

  const at = cycle.indexOf(first);
  expect(at, `the turn shown after the read began, ${first}, is one of the rotation`).toBeGreaterThanOrEqual(0);
  expect(next, 'with the read still outstanding, each interval moves one turn on').toEqual([cycle[(at + 1) % 4], cycle[(at + 2) % 4]]);
});

for (const photos of [1, 2, 3]) {
  test(`shows each of ${photos} photos and each description within the shortest interval`, async ({ board }) => {
    const interval = shortestIntervalS(photos);
    await board.open([named('Alpine', { photos })], { intervalS: interval });
    const share = (interval * 1000) / photos;

    const steps = [];
    for (let photo = 0; photo < photos; photo += 1) steps.push(await board.turnsAt([photo * share + 1_000, (photo + 1) * share - 1_000]));
    const text = await board.at(interval * 1000 + 1_000);

    steps.forEach(([early, late], photo) => {
      expect(early.photo, `photo ${photo} is shown just after its step begins`).toBe(photo);
      expect(late.photo, `photo ${photo} is shown until just before the next`).toBe(photo);
      expect(late.images, `photo ${photo}’s step is a cut: one image element`).toBe(1);
      expect(late.kind, `photo ${photo}’s step is the photo turn`).toBe('photo');
    });
    expect(text.kind, 'the text turn follows the last photo').toBe('text');
    expect(text.parkDescription.text, 'the park’s description is the one answered').toBe('About the park of Alpine.');
    expect(text.parkDescription.visible, 'and is drawn').toBe(true);
    expect(text.description.text, 'the campground’s own description is the one answered').toBe('About Alpine.');
    expect(text.description.visible, 'and is drawn').toBe(true);
  });
}

test('shows loading, then each campground as its place answers just inside the read time, and never unavailable', async ({ board }) => {
  const shown = await board.stagger([named('A'), FAILED, NONE, named('B'), named('C')], 20, { second: 'B', last: 'C' });

  expect(shown.loadingAtFirst, 'loading while no place has come back').toBe(true);
  expect(shown.secondShownAfterMs, 'B is shown inside the read timeout of C’s ask').toBeLessThan(REQUEST_TIMEOUT_MS);
  expect(shown.loadingWithSecond, 'and the loading marker is gone').toBe(0);
  expect(shown.lastShownAfterMs, 'C is shown within a rotation of answering: five campgrounds of two 20 s turns').toBeLessThanOrEqual(5 * 2 * 20_000);
  expect(shown.unavailable, 'and the module is never unavailable').toBe(0);
});

test('reopens on a campground’s photo turn after a failed read recovers', async ({ board }) => {
  // The first place answers only after the page has been idle, so the first reading lands late.
  const places = [named('Alpine'), named('Bog')];
  const release = (await board.stage(places)).hold(0);
  await board.render(places, { intervalS: 110 });
  await board.advanceTo(REQUEST_TIMEOUT_MS / 2);
  release();
  const firstShown = await board.turn();

  const outage = (await board.nextRead([FAILED, FAILED])).turn;
  const recovered = (await board.nextRead(places)).turn;

  expect(`${firstShown.title}/${firstShown.kind}`, 'the first reading opens on a campground’s photo turn').toBe('Alpine/photo');
  expect(outage.kind, 'the failed read is the closed card').toBe('closed');
  expect(`${recovered.title}/${recovered.kind}`, 'the recovery opens on a campground’s photo turn, never mid-description').toBe('Alpine/photo');
});

test('a turn change, a photo step and a landed read relabel in place', async ({ board }) => {
  await board.open([named('Alpine', { photos: 3 }), named('Bog', { photos: 2 })], { intervalS: 30 });

  const turns = [];
  for (let turn = 0; turn < 5; turn += 1) turns.push({ ...(await board.at(turn * 30_000 + 5_000)), bodies: [await board.part('photos').count(), await board.part('text').count()] });
  const landed = (await board.nextRead([named('Cedar', { photos: 1, parkDescription: '' }), named('Dune', { photos: 1 })])).turn;

  expect(turns.map((turn) => turn.bodies), 'both bodies are in the document on every turn').toEqual(Array(5).fill([1, 1]));
  expect(turns.slice(0, 4).map((turn) => `${turn.title}/${turn.kind}`), 'the turns drew in order').toEqual(['Alpine/photo', 'Alpine/text', 'Bog/photo', 'Bog/text']);
  expect(landed.title, 'the landed read relabelled the card in place').toMatch(/^(Cedar|Dune)$/);
  expect(landed.divider.present, 'the park’s divider is still in the document').toBe(1);
});

test.describe('the box asked, in device pixels', () => {
  test.use({ deviceScaleFactor: 2 });

  for (const { region, fractional } of [
    { region: 'upper_third', fractional: true },
    { region: 'top_left', fractional: false },
  ]) {
    test(`asks for the box it draws each photo in, in device pixels, in ${region}`, async ({ board }) => {
      const places = [named('Alpine'), named('Bog')];
      const first = await board.open(places, { intervalS: 200, region, edgeBand: 24, lateFont: true });
      const photo = await board.photoBox();
      // TST147 needs one region whose box is a fraction of a pixel on a side; this row is it.
      if (fractional) expect(!Number.isInteger(photo.width) || !Number.isInteger(photo.height), `the ${region} photo box ${photo.width} × ${photo.height} has a side that is a fraction of a pixel`).toBe(true);

      const outage = await board.nextRead([FAILED, FAILED]);
      const onTheClosedCard = await board.nextRead(places);

      expect(outage.turn.kind, 'the failed read is the closed card').toBe('closed');
      expect(boxesAsked([...first.bodies, ...onTheClosedCard.bodies]), 'every read, the one begun on the closed card too, asked for the drawn box in device pixels, rounded down').toEqual([`${Math.floor(photo.width * 2)}×${Math.floor(photo.height * 2)}`]);
    });
  }
});

test('answers the display’s liveness while camping’s reads are held open at its largest configuration', async ({ board }) => {
  const liveness = await board.livenessWhileReadsAreHeld({ count: 24, photos_per_campground: 14 });

  expect(liveness.answeredInMs.length, 'liveness asks were made across three intervals while the module’s are held').toBeGreaterThanOrEqual(2);
  expect(Math.max(...liveness.answeredInMs), 'each was answered within its deadline').toBeLessThan(LIVENESS_TIMEOUT_MS);
  expect(liveness.unreachable, 'the display judged the backend there throughout').toBe(0);
});
