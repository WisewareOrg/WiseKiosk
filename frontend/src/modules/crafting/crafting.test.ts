import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import type { CraftingCraft, CraftingPayload, CraftingRequest, UpstreamFailure } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { modules } from '../../lib/modules';
import { Stand, type Answer } from '../../../tests/unit/read-stand';
import { readCrafting } from './crafting';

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
const none: Answer = { reply: () => new Response(null, { status: 204 }) };
const failureBody = (message: string) => ({ module: 'crafting', cause: 'upstream-status', message }) satisfies UpstreamFailure;
const failing = (status = 502, message = 'down'): Answer => ({ reply: () => Response.json(failureBody(message), { status }) });
const rejected = (reason: () => unknown): Answer => ({
  reply: () => {
    throw reason();
  },
});
const never: Answer = {};
/** A 200 whose photo is not base64, so the page cannot decode it: an unanswered place. */
const undecodable: Answer = { reply: () => Response.json({ title: 't', mediaType: 'image/jpeg', photo: '!' }) };

const network = () => new TypeError('network');

/** The crafting route's place is named by its craft and position; a place with no staged answer is a card titled by them. */
const standOptions = {
  read: modules.crafting.read!,
  selector: '[data-crafting-photo]',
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
  it('TST116: shows a craft none of whose places comes back as its failure in its first place, and the crafts interleaved by position', async () => {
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

  it('TST116: a read in which one place answers as having none and every other fails shows each craft as its failure', async () => {
    stand.answer('knitting/1', none);
    stand.answer('sewing/1', failing(502, 'A'));
    stand.answer('quilting/1', failing(502, 'B'));

    const answer = await stand.pass(configuration(one));

    expect(answer).toEqual(reading(failure(0, 'knitting', 'none'), failure(1, 'sewing', 'failed'), failure(2, 'quilting', 'failed')));
  });

  // Each craft's count and window are the places asked of it, and three crafts hold the same two
  // numeric fields: a swap between them compiles clean, so each takes a distinct value. The Stand's
  // box is 300.5 × 200.5, so each side asked is floored on its own.
  it('TST096: asks for each craft’s places by its own count and window, and for no other', async () => {
    await stand.pass({
      rotation_interval_seconds: 11,
      knitting: { count: 1, from_newest: 2 },
      sewing: { count: 3, from_newest: 4 },
      quilting: { count: 5, from_newest: 6 },
    });

    expect(stand.asked).toEqual([
      { craft: 'knitting', position: 1, fromNewest: 2, width: 300, height: 200 },
      { craft: 'sewing', position: 1, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 1, fromNewest: 6, width: 300, height: 200 },
      { craft: 'sewing', position: 2, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 2, fromNewest: 6, width: 300, height: 200 },
      { craft: 'sewing', position: 3, fromNewest: 4, width: 300, height: 200 },
      { craft: 'quilting', position: 3, fromNewest: 6, width: 300, height: 200 },
      { craft: 'quilting', position: 4, fromNewest: 6, width: 300, height: 200 },
      { craft: 'quilting', position: 5, fromNewest: 6, width: 300, height: 200 },
    ]);
  });

  it('shows a craft’s failure only once every place of the craft has answered', async () => {
    stand.answer('sewing/1', failing());
    stand.answer('sewing/2', never);
    const read = readCrafting(configuration({ knitting: 1, sewing: 2, quilting: 1 }));
    const entries = async () => ((await read) as ReturnType<typeof reading>).data.entries;

    await vi.advanceTimersByTimeAsync(REQUEST_TIMEOUT_MS - 1);
    const whileItsSecondIsAsked = await entries();
    await vi.runAllTimersAsync();

    const [k1, q1] = stand.created;
    expect(whileItsSecondIsAsked, 'no sewing turn while its second place is asked').toEqual([shown(0, 'knitting', 1, k1), shown(2, 'quilting', 1, q1)]);
    expect(await entries(), 'sewing’s failure once its second place went unanswered').toEqual([shown(0, 'knitting', 1, k1), failure(1, 'sewing', 'failed'), shown(2, 'quilting', 1, q1)]);
  });

  it('TST118: revokes a place’s object URL once its next answer replaces it, a failure included', async () => {
    const config = configuration(one);
    await stand.pass(config);
    for (const craft of CRAFTS) stand.answer(`${craft}/1`, failing());

    await stand.pass(config);

    expect(stand.revoked, 'the first pass’s URLs, each replaced by a failure').toEqual(stand.created.slice(0, 3));
  });

  it('TST105: hands on every place of a cold read at the largest count, each answered just inside the time one read is given', async () => {
    stand.afterMs = REQUEST_TIMEOUT_MS - 1;

    const answer = (await stand.pass(configuration({ knitting: 16, sewing: 16, quilting: 16 }))) as ReturnType<typeof reading>;

    const entries = answer.data.entries as { available: boolean; title: string }[];
    expect(entries.map((entry) => entry.available)).toEqual(Array(48).fill(true));
    expect(entries.map((entry) => entry.title).sort()).toEqual(
      CRAFTS.flatMap((craft) => Array.from({ length: 16 }, (_, at) => `${craft}-${at + 1}`)).sort(),
    );
  });

  it('TST118: holds no more photos after the last of many reads of every place at the largest count than after the first', async () => {
    const config = configuration({ knitting: 16, sewing: 16, quilting: 16 });
    await stand.pass(config);
    const afterFirst = stand.created.length - stand.revoked.length;

    for (let reads = 1; reads < 6; reads++) await stand.pass(config);

    expect(afterFirst, 'a photo held for each of the 48 places').toBe(48);
    expect(stand.created.length - stand.revoked.length, 'after six reads, each answered with new photos').toBe(afterFirst);
  });
});
