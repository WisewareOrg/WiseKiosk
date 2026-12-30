import { describe, expect, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { modules } from '../../lib/modules';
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
import { photoBox, readCrafting } from './crafting';

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** The configuration a placement carries: each craft's count, with a window no smaller than it. */
const configuration = (counts: Record<CraftingCraft, number>) =>
  Object.fromEntries(
    CRAFTS.map((craft) => [craft, { count: counts[craft], from_newest: counts[craft] + 4 }]),
  ) as unknown as ModuleOptions;
const one = { knitting: 1, sewing: 1, quilting: 1 };

/** A 200 carrying a card titled `title`, its photo the platform's own base64 of `photo`'s bytes. */
const card = (title: string, photo = title): Answer => ({
  reply: () => Response.json({ title, mediaType: 'image/jpeg', photo: base64(photo) } satisfies CraftingPayload),
});
const failing = (status = 502, message = 'down') => sharedFailing('crafting', status, message);
/** A 200 whose photo is not base64, so the page cannot decode it: an unanswered place. */
const undecodable: Answer = { reply: () => Response.json({ title: 't', mediaType: 'image/jpeg', photo: '!' }) };

/**
 * The crafting route's place is named by its craft and position; a place with no staged answer is a card titled by them.
 */
const it = readMockTest({
  read: modules['crafting']!.read!,
  photoBox,
  keyOf: (body: CraftingRequest) => `${body.craft}/${String(body.position)}`,
  defaultReply: (key: string, pass: number) =>
    card(key.replace('/', '-'), `${key.replace('/', '-')}/${String(pass)}`).reply!(),
});

/**
 * The wordings, by why the craft's first place has no project, are literals on purpose: a test that derived them from
 * the code would pass on any wording.
 */
const WORDING = {
  knitting: { failed: 'Knitting feed unavailable', none: 'No knitting project to show', unread: 'Knitting not loaded' },
  sewing: { failed: 'Sewing feed unavailable', none: 'No sewing project to show', unread: 'Sewing not loaded' },
  quilting: { failed: 'Quilting feed unavailable', none: 'No quilting project to show', unread: 'Quilting not loaded' },
} as const;
/** Each entry carries its place, its index in the ask order. */
const failure = (place: number, craft: CraftingCraft, why: keyof (typeof WORDING)[CraftingCraft]) => ({
  available: false,
  place,
  craft,
  message: WORDING[craft][why],
});
const shown = (place: number, craft: CraftingCraft, position: number, url: string) => ({
  available: true,
  place,
  craft,
  title: `${craft}-${String(position)}`,
  photo: url,
});

describe('the crafting reading', () => {
  it('takes each craft’s first entry, then each second, a craft’s failure counting as its first', async ({ mock }) => {
    mock.answer('knitting/1', rejected(network));
    mock.answer('sewing/1', undecodable);
    mock.answer('sewing/2', none);
    mock.answer('sewing/3', failing());
    mock.answer('quilting/2', failing());
    mock.answer('quilting/3', none);

    const answer = await mock.pass(configuration({ knitting: 4, sewing: 3, quilting: 3 }));

    const [q1, k2, k3, k4] = mock.created as [string, string, string, string];
    expect(answer, 'each craft’s first entries, then each second, in craft order').toEqual(
      reading(
        failure(1, 'sewing', 'unread'),
        shown(2, 'quilting', 1, q1),
        shown(3, 'knitting', 2, k2),
        shown(6, 'knitting', 3, k3),
        shown(9, 'knitting', 4, k4),
      ),
    );
  });

  it('takes each craft’s later entries in order too, while more than one craft has them', async ({ mock }) => {
    const answer = await mock.pass(configuration({ knitting: 3, sewing: 3, quilting: 2 }));

    const [k1, s1, q1, k2, s2, q2, k3, s3] = mock.created as [
      string,
      string,
      string,
      string,
      string,
      string,
      string,
      string,
    ];
    expect(
      answer,
      'every craft’s first, then every craft’s second, then the third of the crafts that have one',
    ).toEqual(
      reading(
        shown(0, 'knitting', 1, k1),
        shown(1, 'sewing', 1, s1),
        shown(2, 'quilting', 1, q1),
        shown(3, 'knitting', 2, k2),
        shown(4, 'sewing', 2, s2),
        shown(5, 'quilting', 2, q2),
        shown(6, 'knitting', 3, k3),
        shown(7, 'sewing', 3, s3),
      ),
    );
  });

  // Each craft's count and window are the places asked of it, and three crafts hold the same two
  // numeric fields: a swap between them compiles clean, so each takes a distinct value. The ReadMock's
  // box is 300.5 × 200.5, so each side asked is floored on its own.
  const ask = (craft: CraftingCraft, position: number, fromNewest: number) => ({
    craft,
    position,
    fromNewest,
    width: 300,
    height: 200,
  });
  it.for([
    {
      name: 'distinct counts and windows',
      config: {
        rotation_interval_seconds: 11,
        knitting: { count: 1, from_newest: 2 },
        sewing: { count: 3, from_newest: 4 },
        quilting: { count: 5, from_newest: 6 },
      },
      asked: [
        ask('knitting', 1, 2),
        ask('sewing', 1, 4),
        ask('quilting', 1, 6),
        ask('sewing', 2, 4),
        ask('quilting', 2, 6),
        ask('sewing', 3, 4),
        ask('quilting', 3, 6),
        ask('quilting', 4, 6),
        ask('quilting', 5, 6),
      ],
    },
    {
      name: 'the largest count of every craft',
      config: configuration({ knitting: 16, sewing: 16, quilting: 16 }),
      asked: Array.from({ length: 16 }, (_, at) => CRAFTS.map((craft) => ask(craft, at + 1, 20))).flat(),
    },
  ])(
    'asks for each craft’s places by its own count and window, and for no other: $name',
    async ({ config, asked }, { mock }) => {
      await mock.pass(config);

      expect(mock.asked, 'the places asked, in order').toEqual(asked);
    },
  );

  describe(
    'hands on only the places that came back with a project, and shows a ' +
      'craft with none as its failure by cause in its first place',
    () => {
      it('when one place answers none, one fails and one is not answered', async ({ mock }) => {
        mock.answer('knitting/1', none);
        mock.answer('sewing/1', failing(502, 'A'));
        mock.answer('quilting/1', rejected(network));

        const answer = await mock.pass(configuration(one));

        expect(answer, 'each craft’s first place is its failure by cause').toEqual(
          reading(failure(0, 'knitting', 'none'), failure(1, 'sewing', 'failed'), failure(2, 'quilting', 'unread')),
        );
      });

      it('a craft’s failure only once every place of the craft has answered', async ({ mock }) => {
        mock.answer('knitting/2', none);
        mock.answer('sewing/1', failing());
        mock.answer('sewing/2', never);
        const config = configuration({ knitting: 2, sewing: 2, quilting: 1 });
        mock.mount(config);
        const read = readCrafting(config);
        const entries = async () => ((await read) as ReturnType<typeof reading>).data.entries;

        await vi.advanceTimersByTimeAsync(REQUEST_TIMEOUT_MS - 1);
        const whileItsSecondIsAsked = await entries();
        await vi.runAllTimersAsync();
        const settled = await entries();

        const [k1, q1] = mock.created as [string, string];
        expect(whileItsSecondIsAsked, 'no sewing turn while its second place is asked').toEqual([
          shown(0, 'knitting', 1, k1),
          shown(2, 'quilting', 1, q1),
        ]);
        expect(settled, 'sewing’s failure once its second place has answered').toEqual([
          shown(0, 'knitting', 1, k1),
          failure(1, 'sewing', 'failed'),
          shown(2, 'quilting', 1, q1),
        ]);
      });
    },
  );

  it('holds no more photos after many reads than after the first', async ({ mock }) => {
    const config = configuration(one);
    await mock.pass(config);
    const afterFirst = mock.created.length - mock.revoked.length;

    for (let reads = 1; reads < 6; reads++) await mock.pass(config);

    expect(afterFirst, 'a photo for each of the three places').toBe(3);
    expect(mock.created.length - mock.revoked.length, 'after six reads').toBe(afterFirst);
  });
});
