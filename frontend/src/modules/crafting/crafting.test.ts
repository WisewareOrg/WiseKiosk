import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import { CraftingFailureMessage, type CraftingCraft } from '../../lib/boundary/client';
import { REQUEST_TIMEOUT_MS } from '../../lib/liveness';
import { readCrafting } from './crafting';

const PAIR = { count: 1, from_newest: 1 };
const configuration = () => ({ knitting: PAIR, sewing: PAIR, quilting: PAIR }) as unknown as ModuleOptions;

type PhotoAnswer = (signal?: AbortSignal | null) => Response | Error | Promise<Response>;

type PhotoAsked = { craft: string; fromNewest: number; path: string };

/** Stages the list route's answer and, for the photo route, each path's answer; `onPhoto` receives each photo's request body as it is asked. */
function staged(list: unknown, photos: Record<string, PhotoAnswer>, onPhoto: (asked: PhotoAsked) => void = () => {}) {
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input) === '/api/crafting') return Promise.resolve(Response.json(list));
    const asked = JSON.parse(String(init?.body)) as PhotoAsked;
    onPhoto(asked);
    const answer = photos[asked.path](init?.signal);
    return answer instanceof Error ? Promise.reject(answer) : Promise.resolve(answer);
  });
}

const image = () => new Response(new Blob(['x'], { type: 'image/png' }), { headers: { 'Content-Type': 'image/png' } });
const failing = () => Response.json({ module: 'crafting', cause: 'upstream_unavailable', message: 'down' }, { status: 502 });
const thrown = () => new Error('network');
const project = (path: string, craft: CraftingCraft = 'knitting') => ({ available: true, craft, title: path, photo: path });
const entries = (...paths: string[]) => ({ entries: paths.map((path) => project(path)) });

let created: string[];
let revoked: string[];

beforeEach(() => {
  created = [];
  revoked = [];
  vi.spyOn(URL, 'createObjectURL').mockImplementation(() => created[created.push(`blob:test/${created.length}`) - 1]);
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation((url) => void revoked.push(url));
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('the crafting reading', () => {
  it('TST099: hands on each project with its photo as an object URL and a failure entry unchanged, leaving out a project whose photo does not come back', async () => {
    const sewing = { available: false, craft: 'sewing', message: CraftingFailureMessage.Sewing_feed_unavailable };
    staged(
      { entries: [project('/a.png'), sewing, project('/b.png'), project('/c.png')] },
      { '/a.png': image, '/b.png': failing, '/c.png': thrown },
    );

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({ status: 200, data: { entries: [{ ...project('/a.png'), photo: created[0] }, sewing] } });
  });

  it('TST116: shows a craft none of whose photos comes back as that craft’s failure, in its first entry’s place', async () => {
    staged(
      { entries: [project('/k.png'), project('/s1.png', 'sewing'), project('/q.png', 'quilting'), project('/s2.png', 'sewing')] },
      { '/k.png': image, '/s1.png': failing, '/q.png': image, '/s2.png': thrown },
    );

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({
      status: 200,
      data: {
        entries: [
          { ...project('/k.png'), photo: created[0] },
          { available: false, craft: 'sewing', message: CraftingFailureMessage.Sewing_feed_unavailable },
          { ...project('/q.png', 'quilting'), photo: created[1] },
        ],
      },
    });
  });

  it('TST116: shows a craft whose first photo fails and a later one loads as its projects, not its failure', async () => {
    staged(
      { entries: [project('/s1.png', 'sewing'), project('/s2.png', 'sewing')] },
      { '/s1.png': failing, '/s2.png': image },
    );

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({ status: 200, data: { entries: [{ ...project('/s2.png', 'sewing'), photo: created[0] }] } });
  });

  it.each([
    ['knitting', CraftingFailureMessage.Knitting_feed_unavailable],
    ['sewing', CraftingFailureMessage.Sewing_feed_unavailable],
    ['quilting', CraftingFailureMessage.Quilting_feed_unavailable],
  ] as const)('TST116: words %s’s failure as the list words it', async (craft, wording) => {
    staged({ entries: [project('/a.png', craft)] }, { '/a.png': failing });

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({ status: 200, data: { entries: [{ available: false, craft, message: wording }] } });
  });

  it('TST110: asks the photo route once for each project the list carries, under its craft’s window, and for nothing else', async () => {
    const asked: PhotoAsked[] = [];
    staged(
      {
        entries: [project('/a.png'), { available: false, craft: 'sewing', message: 'Sewing feed unavailable' }, project('/b.png', 'quilting')],
      },
      { '/a.png': image, '/b.png': image },
      (body) => asked.push(body),
    );
    const config = { knitting: { count: 1, from_newest: 7 }, sewing: PAIR, quilting: { count: 2, from_newest: 9 } };

    await readCrafting(config as unknown as ModuleOptions);

    expect(asked).toEqual([
      { craft: 'knitting', fromNewest: 7, path: '/a.png' },
      { craft: 'quilting', fromNewest: 9, path: '/b.png' },
    ]);
  });

  it('TST118: asks for one photo at a time, never a second while one is outstanding', async () => {
    const paths = ['/a.png', '/b.png', '/c.png'];
    const outstanding: (() => void)[] = [];
    let inFlight = 0;
    let most = 0;
    const slow = () => {
      inFlight++;
      most = Math.max(most, inFlight);
      return new Promise<Response>((resolve) =>
        outstanding.push(() => {
          inFlight--;
          resolve(image());
        }),
      );
    };
    staged(entries(...paths), Object.fromEntries(paths.map((path) => [path, slow])));

    const read = readCrafting(configuration());
    for (const [index] of paths.entries()) {
      await vi.waitFor(() => expect(outstanding).toHaveLength(index + 1));
      expect(inFlight, `photo ${index} is the only one outstanding`).toBe(1);
      outstanding[index]();
    }
    await read;

    expect(most).toBe(1);
  });

  /** An answer that stays out until its request's signal aborts, which rejects it as a fetch does. */
  const outUntilAborted = (signal?: AbortSignal | null) =>
    new Promise<Response>((_resolve, reject) => signal?.addEventListener('abort', () => reject(signal.reason)));

  it('gives each photo request its own deadline, so photo requests that outlast the list request’s still show the photos that came back', async () => {
    const timeouts = vi.spyOn(AbortSignal, 'timeout');
    const listDeadline = new AbortController();
    let releaseFirst = () => {};
    const first = new Promise<void>((resolve) => (releaseFirst = resolve));
    staged(entries('/a.png', '/b.png'), { '/a.png': () => first.then(image), '/b.png': image });

    const read = readCrafting(configuration(), { signal: listDeadline.signal });
    await vi.waitFor(() => expect(created).toEqual([]));
    listDeadline.abort(new DOMException('the list request’s deadline', 'TimeoutError'));
    releaseFirst();
    const answer = await read;

    expect(answer.status).toBe(200);
    expect((answer.data as { entries: { photo: string }[] }).entries.map((entry) => entry.photo)).toEqual(created);
    expect(created, 'both photos came back').toHaveLength(2);
    expect(timeouts.mock.calls, 'each photo request has its own full deadline').toEqual([
      [REQUEST_TIMEOUT_MS],
      [REQUEST_TIMEOUT_MS],
    ]);
  });

  it('leaves out a photo whose own request runs out its deadline, and shows the others', async () => {
    const deadlines: AbortController[] = [];
    vi.spyOn(AbortSignal, 'timeout').mockImplementation(() => {
      deadlines.push(new AbortController());
      return deadlines[deadlines.length - 1].signal;
    });
    staged(entries('/a.png', '/b.png', '/c.png'), { '/a.png': image, '/b.png': outUntilAborted, '/c.png': image });

    const read = readCrafting(configuration());
    await vi.waitFor(() => expect(deadlines).toHaveLength(2));
    deadlines[1].abort(new DOMException('the photo request’s deadline', 'TimeoutError'));
    const answer = await read;

    expect(answer.status).toBe(200);
    expect((answer.data as { entries: { title: string }[] }).entries.map((entry) => entry.title)).toEqual(['/a.png', '/c.png']);
  });

  it('returns the list’s own failure unchanged', async () => {
    const body = { module: 'crafting', cause: 'rate-limited', message: 'no' };
    vi.stubGlobal('fetch', () => Promise.resolve(Response.json(body, { status: 429 })));

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({ status: 429, data: body, headers: expect.any(Headers) });
  });

  it('revokes a placement’s previous object URLs when its next reading replaces them, and no other placement’s', async () => {
    staged(entries('/a.png'), { '/a.png': image });
    const [one, other] = [configuration(), configuration()];

    await readCrafting(one);
    await readCrafting(other);
    expect(revoked).toEqual([]);
    await readCrafting(one);

    expect(revoked).toEqual([created[0]]);
  });

  it('never revokes the object URLs of a newer reading that settled while an older read was still out', async () => {
    let release = () => {};
    const outstanding = new Promise<void>((resolve) => (release = resolve));
    let asked = 0;
    staged(entries('/a.png'), { '/a.png': () => (asked++ === 0 ? outstanding.then(image) : image()) });
    const config = configuration();

    const older = readCrafting(config);
    await vi.waitFor(() => expect(asked).toBe(1));
    await readCrafting(config);
    release();
    await older;

    expect(created).toHaveLength(2);
    expect(revoked).toEqual([]);
  });

  it('revokes the object URLs of a read that is abandoned, and rejects', async () => {
    const abandoned = new AbortController();
    staged(entries('/a.png'), { '/a.png': image }, () => abandoned.abort(new Error('abandoned')));

    await expect(readCrafting(configuration(), { signal: abandoned.signal })).rejects.toThrow('abandoned');

    expect(revoked).toEqual(created);
  });
});
