import { describe, expect, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CampingPayload, CampingRequest } from '../../lib/boundary/client';
import { modules } from '../../lib/modules';
import { photoBox } from './camping';
import {
  base64,
  failing as sharedFailing,
  network,
  never,
  none,
  reading,
  rejected,
  readMockTest,
  type Answer,
} from '../../../tests/unit/read-mock';

/** The configuration a placement carries once the validator has filled it. */
const configuration = (count: number, photos: number) =>
  ({ count, photos_per_campground: photos, rotation_interval_seconds: 45 }) as unknown as ModuleOptions;

/**
 * A 200 for a campground named by `name`, carrying `photos` photos, each its own bytes, or those of `pass` where given.
 */
const campground = (name: string, photos = 1, fields: Partial<CampingPayload> = {}, pass?: number): Answer => ({
  reply: () =>
    Response.json({
      name,
      park: `${name} park`,
      state: 'UT',
      parkDescription: `${name} park words`,
      description: `${name} words`,
      mediaType: 'image/jpeg',
      photos: Array.from({ length: photos }, (_, at) =>
        base64(pass === undefined ? `${name}/${String(at)}` : `${name}/${String(pass)}/${String(at)}`),
      ),
      ...fields,
    } satisfies CampingPayload),
});
const failing = (status = 502, message = 'down') => sharedFailing('camping', status, message);

/**
 * A camping place is named by its position; a place with no staged answer is a campground named for it, its photos new
 * on each pass.
 */
const it = readMockTest({
  read: modules['camping']!.read!,
  photoBox,
  keyOf: (body: CampingRequest) => String(body.position),
  defaultReply: (key: string, pass: number, body: CampingRequest) =>
    campground(`camping-${key}`, body.photos, {}, pass).reply!(),
});

/**
 * The wordings, by why the first place has no campground, are literals on purpose: a test that derived them from the
 * code would pass on any wording.
 */
const WORDING = {
  failed: 'Campgrounds unavailable',
  none: 'No campgrounds right now',
  unread: 'Campgrounds not loaded',
} as const;
const failure = (why: keyof typeof WORDING) => ({ available: false, place: 0, message: WORDING[why] });

describe('the camping reading', () => {
  it.for([
    { count: 3, photos: 2 },
    { count: 5, photos: 4 },
    { count: 24, photos: 14 },
  ])(
    'asks for the configured $count places, each with the configured $photos photos, and no other',
    async ({ count, photos }, { mock }) => {
      await mock.pass(configuration(count, photos));

      expect(mock.asked, 'each place asked once, in order, at the box drawn').toEqual(
        Array.from({ length: count }, (_, at) => ({ position: at + 1, photos, width: 300, height: 200 })),
      );
    },
  );

  it(
    'hands on only the place answered with a campground, as its name, ' +
      'park, state, descriptions and photos, with no reason',
    async ({ mock }) => {
      mock.answer('1', campground('first', 3, { state: '', parkDescription: '' }));
      mock.answer('2', failing());
      mock.answer('3', none);
      mock.answer('4', never);

      const answer = await mock.pass(configuration(4, 3));
      const made = vi.mocked(URL).createObjectURL.mock.calls.map(([blob]) => (blob as Blob).type);
      const [first, second, third] = mock.created;

      expect(answer, 'only the first place is handed on, as its campground and its photos’ object URLs').toEqual(
        reading({
          available: true,
          place: 0,
          name: 'first',
          park: 'first park',
          state: '',
          parkDescription: '',
          description: 'first words',
          photos: [first, second, third],
        }),
      );
      expect(made, 'each photo an object URL of the media type the answer names').toEqual([
        'image/jpeg',
        'image/jpeg',
        'image/jpeg',
      ]);
    },
  );

  it.for([
    { name: 'failed', first: failing(), second: none, why: 'failed' as const },
    { name: 'none', first: none, second: none, why: 'none' as const },
    { name: 'unread', first: rejected(network), second: none, why: 'unread' as const },
    { name: 'none, though a later place failed', first: none, second: failing(), why: 'none' as const },
    {
      name: 'failed, for a status the schema does not list',
      first: { reply: () => Response.json({ unexpected: true }, { status: 418 }) },
      second: none,
      why: 'failed' as const,
    },
  ])(
    'words a read with no campground by the cause its first place met: $name',
    async ({ first, second, why }, { mock }) => {
      mock.answer('1', first);
      mock.answer('2', second);

      const answer = await mock.pass(configuration(2, 1));

      expect(answer, 'the one failure, saying why').toEqual(reading(failure(why)));
    },
  );

  it('holds no more photos after many reads than after the first', async ({ mock }) => {
    const config = configuration(2, 3);
    await mock.pass(config);
    const afterFirst = mock.created.length - mock.revoked.length;

    for (let reads = 1; reads < 6; reads++) await mock.pass(config);

    expect(afterFirst, 'the photos of each place').toBe(6);
    expect(mock.created.length - mock.revoked.length, 'after six reads').toBe(afterFirst);
  });
});
