import { beforeEach, describe, expect, it, vi } from 'vitest';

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
  read: modules.camping.read!,
  selector: '[data-camping-photo]',
  keyOf: (body: CampingRequest) => String(body.position),
  defaultReply: (key: string, pass: number, body: CampingRequest) =>
    campground(`camping-${key}`, body.photos, {
      photos: Array.from({ length: body.photos }, (_, at) => encoded(`camping-${key}/${pass}/${at}`)),
    }).reply!(),
};

let stand: Stand<CampingRequest>;

beforeEach(() => {
  stand = new Stand(standOptions);
  stand.install();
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
const read = (count: number, photos: number) => stand.pass(configuration(count, photos));

describe('the camping reading', () => {
  it.each([
    { count: 3, photos: 2 },
    { count: 5, photos: 4 },
  ])('TST123: asks for the configured $count places, each with the configured $photos photos, and no other', async ({ count, photos }) => {
    await read(count, photos);

    expect(stand.asked).toEqual(Array.from({ length: count }, (_, at) => ({ position: at + 1, photos, width: 300, height: 200 })));
  });

  it('TST124: asks every place on every read, whatever one place’s answer does, leaving out the place that never answers', async () => {
    stand.answer('2', never);
    const config = configuration(3, 1);

    const first = await stand.pass(config);
    await stand.pass(config);

    expect(stand.asked.map((asked) => asked.position), 'all three asked on each of two reads').toEqual([1, 2, 3, 1, 2, 3]);
    expect(first).toEqual(reading(shown(0, [expect.any(String)]), shown(2, [expect.any(String)])));
  });

  it('TST124: hands on only the place answered with a campground, as its name, park, state, descriptions and photos', async () => {
    stand.answer('1', campground('first', 3, { state: '', parkDescription: '' }));
    stand.answer('2', failing());
    stand.answer('3', none);
    stand.answer('4', never);

    const answer = await stand.pass(configuration(4, 3));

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
    { name: 'failed', first: failing(), second: none, why: 'failed' as const },
    { name: 'none', first: none, second: none, why: 'none' as const },
    { name: 'unread', first: rejected(network), second: none, why: 'unread' as const },
    { name: 'none, though a later place failed', first: none, second: failing(), why: 'none' as const },
    { name: 'failed, for a status the schema does not list', first: { reply: () => Response.json({ unexpected: true }, { status: 418 }) }, second: none, why: 'failed' as const },
  ])('TST133: words a read none of whose places returns a campground by why its first place has none: $name', async ({ first, second, why }) => {
    stand.answer('1', first);
    stand.answer('2', second);

    const answer = await read(2, 1);

    expect(answer).toEqual(reading(failure(why)));
  });

  it('TST133: a read one of whose places returns a campground shows its campgrounds alone', async () => {
    stand.answer('1', failing());
    stand.answer('3', none);

    const answer = await read(3, 1);

    expect(answer).toEqual(reading(shown(1, [stand.created[0]])));
  });

  it('TST135: hands on every place of a cold read at the largest count, each answered just inside the time the framework gives one read', async () => {
    stand.afterMs = REQUEST_TIMEOUT_MS - 1;

    const answer = await read(24, 2);

    const everyPlace = Array.from({ length: 24 }, (_, place) => shown(place, [stand.created[place * 2], stand.created[place * 2 + 1]]));
    expect(stand.created, 'a photo made for each of the 24 places’ two').toHaveLength(48);
    expect(answer).toEqual(reading(...everyPlace));
  });

  it('TST150: holds no more photos after many reads at the largest count than after the first', async () => {
    const config = configuration(24, 14);
    await stand.pass(config);
    const afterTheFirst = stand.live();
    expect(afterTheFirst, 'the first read holds a photo for each of the 24 places’ 14').toBe(336);

    for (let pass = 2; pass <= 5; pass++) await stand.pass(config);

    expect(stand.live(), 'photos held after the fifth read, each read bringing every place new ones').toBeLessThanOrEqual(afterTheFirst);
  });
});

