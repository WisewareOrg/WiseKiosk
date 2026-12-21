import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, CraftingRequest } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { modules } from '../../lib/modules';
import { failing as sharedFailing, network, never, none, rejected, Stand, type Answer } from '../../../tests/unit/read-stand';
import { photoBox, readCrafting } from './crafting';

const CRAFTS = ['knitting', 'sewing', 'quilting'] as const satisfies readonly CraftingCraft[];

/** The configuration a placement carries: each craft's count, with a window no smaller than it. */
const configuration = (counts: Record<CraftingCraft, number>) =>
  Object.fromEntries(
    CRAFTS.map((craft) => [craft, { count: counts[craft], from_newest: counts[craft] + 4 }]),
  ) as unknown as ModuleOptions;
const one = { knitting: 1, sewing: 1, quilting: 1 };

/** A 200 carrying a card titled `title`, its photo the platform's own base64 of `photo`'s bytes. */
const card = (title: string, afterMs = 0, photo = title): Answer => ({
  afterMs,
  reply: () => Response.json({ title, mediaType: 'image/jpeg', photo: Buffer.from(photo).toString('base64') } satisfies CraftingPayload),
});
const failing = (status = 502, message = 'down') => sharedFailing('crafting', status, message);
/** A 200 whose photo is not base64, so the page cannot decode it: an unanswered place. */
const undecodable: Answer = { reply: () => Response.json({ title: 't', mediaType: 'image/jpeg', photo: '!' }) };

/** The crafting route's place is named by its craft and position; a place with no staged answer is a card titled by them. */
const standOptions = {
  read: modules.crafting.read!,
  photoBox,
  keyOf: (body: CraftingRequest) => `${body.craft}/${body.position}`,
  defaultReply: (key: string, pass: number) => {
    const name = key.replace('/', '-');
    return card(name, 0, `${name}/${pass}`).reply!();
  },
};

let stand: Stand<CraftingRequest>;

beforeEach(() => {
  stand = new Stand(standOptions);
  stand.install();
});

/** The wordings, by why the craft's first place has no project, are literals on purpose: a test that derived them from the code would pass on any wording. */
const WORDING = {
  knitting: { failed: 'Knitting feed unavailable', none: 'No knitting project to show', unread: 'Knitting not loaded' },
  sewing: { failed: 'Sewing feed unavailable', none: 'No sewing project to show', unread: 'Sewing not loaded' },
  quilting: { failed: 'Quilting feed unavailable', none: 'No quilting project to show', unread: 'Quilting not loaded' },
} as const;
/** Each entry carries its place, its index in the ask order. */
const failure = (place: number, craft: CraftingCraft, why: keyof (typeof WORDING)[CraftingCraft]) => ({ available: false, place, craft, message: WORDING[craft][why] });
const shown = (place: number, craft: CraftingCraft, position: number, url: string) => ({ available: true, place, craft, title: `${craft}-${position}`, photo: url });
const reading = (...entries: unknown[]) => ({ status: 200, data: { entries } });

describe('the crafting reading', () => {
  it('takes each craft’s first entry, then each second, a craft’s failure counting as its first', async () => {
    stand.answer('knitting/1', rejected(network));
    stand.answer('sewing/1', undecodable);
    stand.answer('sewing/2', none);
    stand.answer('sewing/3', failing());
    stand.answer('quilting/2', failing());
    stand.answer('quilting/3', none);

    const answer = await stand.pass(configuration({ knitting: 4, sewing: 3, quilting: 3 }));

    const [q1, k2, k3, k4] = stand.created;
    expect(answer).toEqual(reading(failure(1, 'sewing', 'unread'), shown(2, 'quilting', 1, q1), shown(3, 'knitting', 2, k2), shown(6, 'knitting', 3, k3), shown(9, 'knitting', 4, k4)));
  });

  // Each craft's count and window are the places asked of it, and three crafts hold the same two
  // numeric fields: a swap between them compiles clean, so each takes a distinct value. The Stand's
  // box is 300.5 × 200.5, so each side asked is floored on its own.
  const ask = (craft: CraftingCraft, position: number, fromNewest: number) => ({ craft, position, fromNewest, width: 300, height: 200 });
  it.each([
    {
      name: 'distinct counts and windows',
      config: {
        rotation_interval_seconds: 11,
        knitting: { count: 1, from_newest: 2 },
        sewing: { count: 3, from_newest: 4 },
        quilting: { count: 5, from_newest: 6 },
      } as unknown as ModuleOptions,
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
  ])('asks for each craft’s places by its own count and window, and for no other: $name', async ({ config, asked }) => {
    await stand.pass(config);

    expect(stand.asked).toEqual(asked);
  });

  it.each([
    {
      name: 'one place answers none while every other fails',
      act: async () => {
        stand.answer('knitting/1', none);
        stand.answer('sewing/1', failing(502, 'A'));
        stand.answer('quilting/1', failing(502, 'B'));
        return (await stand.pass(configuration(one))) as ReturnType<typeof reading>;
      },
      expected: () => reading(failure(0, 'knitting', 'none'), failure(1, 'sewing', 'failed'), failure(2, 'quilting', 'failed')),
    },
    {
      name: 'a craft’s failure only once every place of the craft has answered',
      act: async () => {
        stand.answer('sewing/1', failing());
        stand.answer('sewing/2', never);
        const config = configuration({ knitting: 1, sewing: 2, quilting: 1 });
        stand.mount(config);
        const read = readCrafting(config);
        const entries = async () => ((await read) as ReturnType<typeof reading>).data.entries;
        await vi.advanceTimersByTimeAsync(REQUEST_TIMEOUT_MS - 1);
        const whileItsSecondIsAsked = await entries();
        await vi.runAllTimersAsync();
        const [k1, q1] = stand.created;
        expect(whileItsSecondIsAsked, 'no sewing turn while its second place is asked').toEqual([shown(0, 'knitting', 1, k1), shown(2, 'quilting', 1, q1)]);
        return reading(...(await entries()));
      },
      expected: () => {
        const [k1, q1] = stand.created;
        return reading(shown(0, 'knitting', 1, k1), failure(1, 'sewing', 'failed'), shown(2, 'quilting', 1, q1));
      },
    },
  ])('hands on only the places that came back with a project, and shows a craft with none as its failure by cause in its first place: $name', async ({ act, expected }) => {
    expect(await act()).toEqual(expected());
  });

  it('holds no more photos after many reads than after the first', async () => {
    const config = configuration(one);
    await stand.pass(config);
    const afterFirst = stand.created.length - stand.revoked.length;

    for (let reads = 1; reads < 6; reads++) await stand.pass(config);

    expect(afterFirst, 'a photo for each of the three places').toBe(3);
    expect(stand.created.length - stand.revoked.length, 'after six reads').toBe(afterFirst);
  });
});
