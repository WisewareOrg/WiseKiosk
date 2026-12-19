import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CampingPayload, CampingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { modules } from '../../lib/modules';
import { Stand, type Answer } from '../../../tests/unit/read-stand';

/** The configuration a placement carries once the validator has filled it. */
const configuration = (count: number, photos: number) =>
  ({ count, photos_per_campground: photos, rotation_interval_seconds: 45 }) as unknown as ModuleOptions;

/** The base64 the platform makes of `bytes`, as a payload carries a photo. */
const encoded = (bytes: string) => Buffer.from(bytes).toString('base64');

/** A 200 for a campground named by `name`, carrying `photos` photos, each its own bytes. */
const campground = (name: string, photos = 1, fields: Partial<CampingPayload> = {}, afterMs = 0): Answer => ({
  afterMs,
  reply: () =>
    Response.json({
      name,
      park: `${name} park`,
      state: 'UT',
      parkDescription: `${name} park words`,
      description: `${name} words`,
      mediaType: 'image/jpeg',
      photos: Array.from({ length: photos }, (_, at) => encoded(`${name}/${at}`)),
      ...fields,
    } satisfies CampingPayload),
});
const none: Answer = { reply: () => new Response(null, { status: 204 }) };
const failureBody = (message: string) => ({ module: 'camping', cause: 'upstream-status', message }) satisfies UpstreamFailure;
const failing = (status = 502, message = 'down'): Answer => ({ reply: () => Response.json(failureBody(message), { status }) });
const rejected = (reason: () => unknown): Answer => ({
  reply: () => {
    throw reason();
  },
});
const never: Answer = {};

const network = () => new TypeError('network');

/** A camping place is named by its position; a place with no staged answer is a campground named for it, its photos new on each pass. */
const standOptions = {
  selector: '[data-camping-photo]',
  keyOf: (body: CampingRequest) => String(body.position),
  defaultReply: (key: string, pass: number) => {
    const photos = lastPhotos;
    return campground(`camping-${key}`, photos, {
      photos: Array.from({ length: photos }, (_, at) => encoded(`camping-${key}/${pass}/${at}`)),
    }).reply!();
  },
};
/** How many photos the default reply carries: the number the case's placement asks for. */
let lastPhotos = 1;

let stand: Stand<CampingRequest>;

beforeEach(() => {
  lastPhotos = 1;
  stand = new Stand(standOptions);
  stand.install();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** The wordings, by why the first place has no campground, are literals on purpose: a test that derived them from the code would pass on any wording. */
const WORDING = { failed: 'Campgrounds unavailable', none: 'No campgrounds right now', unread: 'Campgrounds not loaded' } as const;
const failure = (why: keyof typeof WORDING) => ({ available: false, place: 0, message: WORDING[why] });
const shown = (place: number, photos: readonly string[], fields: Record<string, unknown> = {}) => ({
  available: true,
  place,
  name: `camping-${place + 1}`,
  park: `camping-${place + 1} park`,
  state: 'UT',
  parkDescription: `camping-${place + 1} park words`,
  description: `camping-${place + 1} words`,
  photos,
  ...fields,
});
const reading = (...entries: unknown[]) => ({ status: 200, data: { entries } });

/** Runs the camping read of `count` places and `photos` photos each. */
const read = (count: number, photos: number) => {
  lastPhotos = photos;
  return stand.pass(modules.camping.read!, configuration(count, photos));
};

describe('the camping reading', () => {
  it('TST123: asks for the configured number of places, each with the configured number of photos, and no other', async () => {
    await read(3, 2);
    const configured = stand.asked.slice();
    stand.asked.length = 0;
    await read(8, 6);

    expect(configured).toEqual([1, 2, 3].map((position) => ({ position, photos: 2, width: 300, height: 200 })));
    expect(stand.asked, 'the defaults ask eight places with six photos').toEqual(
      [1, 2, 3, 4, 5, 6, 7, 8].map((position) => ({ position, photos: 6, width: 300, height: 200 })),
    );
  });

  it('TST124: asks every place on every read, whatever one place’s answer does, leaving out the place that never answers', async () => {
    stand.answer('2', never);
    const config = configuration(3, 1);

    const first = await stand.pass(modules.camping.read!, config);
    await stand.pass(modules.camping.read!, config);

    expect(stand.asked.map((asked) => asked.position), 'all three asked on each of two reads').toEqual([1, 2, 3, 1, 2, 3]);
    expect(first).toEqual(reading(shown(0, [expect.any(String)]), shown(2, [expect.any(String)])));
  });

  it('TST124: hands on only the place answered with a campground, as its name, park, state, descriptions and photos', async () => {
    lastPhotos = 3;
    stand.answer('1', campground('first', 3, { state: '', parkDescription: '' }));
    stand.answer('2', failing());
    stand.answer('3', none);
    stand.answer('4', never);

    const answer = await stand.pass(modules.camping.read!, configuration(4, 3));

    const urls = stand.created;
    expect(answer).toEqual(
      reading({
        available: true,
        place: 0,
        name: 'first',
        park: 'first park',
        state: '',
        parkDescription: '',
        description: 'first words',
        photos: [urls[0], urls[1], urls[2]],
      }),
    );
    const made = vi.mocked(URL.createObjectURL).mock.calls.map(([blob]) => (blob as Blob).type);
    expect(made, 'each photo an object URL of the media type the answer names').toEqual(['image/jpeg', 'image/jpeg', 'image/jpeg']);
  });

  it.each([
    { why: 'failed' as const, first: failing(), expected: 'Campgrounds unavailable' },
    { why: 'none' as const, first: none, expected: 'No campgrounds right now' },
    { why: 'unread' as const, first: rejected(network), expected: 'Campgrounds not loaded' },
  ])('TST133: words a read none of whose places returns a campground by why its first place has none: $why', async ({ why, first }) => {
    stand.answer('1', first);
    stand.answer('2', none);

    const answer = await read(2, 1);

    expect(answer).toEqual(reading(failure(why)));
  });

  it('TST133: words a read by the cause its first place met, though a later place met another', async () => {
    stand.answer('1', none);
    stand.answer('2', failing());

    const answer = await read(2, 1);

    expect(answer).toEqual(reading(failure('none')));
  });

  it('TST133: a read one of whose places returns a campground shows its campgrounds alone', async () => {
    stand.answer('1', failing());
    stand.answer('3', none);

    const answer = await read(3, 1);

    expect(answer).toEqual(reading(shown(1, [stand.created[0]])));
  });

  it('TST135: shows a failure only once every place has answered', async () => {
    stand.answer('1', failing());
    stand.answer('2', { ...none, afterMs: 1000 });
    let settled = false;
    lastPhotos = 1;
    const pass = modules.camping.read!(configuration(2, 1));
    void pass.then(() => (settled = true));

    await vi.advanceTimersByTimeAsync(999);
    const whileTheSecondIsAsked = settled;
    await vi.runAllTimersAsync();

    expect(whileTheSecondIsAsked, 'still reading while a place is pending: no failure drawn').toBe(false);
    expect(await pass, 'the failure once the second place answered').toEqual(reading(failure('failed')));
  });

  it('TST135: hands on every place of a cold read at the largest count, each answered just inside the time the framework gives one read', async () => {
    stand.afterMs = REQUEST_TIMEOUT_MS - 1;

    const answer = await read(24, 2);

    const everyPlace = Array.from({ length: 24 }, (_, place) => shown(place, [stand.created[place * 2], stand.created[place * 2 + 1]]));
    expect(everyPlace, 'a campground for each of the 24 places').toHaveLength(24);
    expect(answer).toEqual(reading(...everyPlace));
  });

  it('a status the schema does not list is that place’s failure, and a payload whose later photo cannot be decoded is its unread, leaving no object URL live', async () => {
    stand.answer('1', { reply: () => Response.json({ unexpected: true }, { status: 418 }) });
    stand.answer('2', none);
    const unlisted = await read(2, 1);
    stand.answer('1', { reply: () => Response.json({ name: 'n', park: 'p', state: '', parkDescription: '', description: 'd', mediaType: 'image/jpeg', photos: [encoded('ok'), '!'] }) });
    const undecodable = await read(2, 2);

    expect(unlisted).toEqual(reading(failure('failed')));
    expect(undecodable).toEqual(reading(failure('unread')));
    expect(stand.live(), 'the photo made before the bad one was revoked').toBe(0);
  });

  it('TST150: holds no more photos after many reads at the largest count than after the first', async () => {
    const config = configuration(24, 14);
    lastPhotos = 14;
    await stand.pass(modules.camping.read!, config);
    const afterTheFirst = stand.live();
    expect(afterTheFirst, 'the first read holds a photo for each of the 24 places’ 14').toBe(336);

    for (let pass = 2; pass <= 5; pass++) await stand.pass(modules.camping.read!, config);

    expect(stand.live(), 'photos held after the fifth read, each read bringing every place new ones').toBeLessThanOrEqual(afterTheFirst);
  });
});

