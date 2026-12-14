import { afterEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import { readCrafting } from './crafting';

const PAIR = { count: 1, from_newest: 1 };
const configuration = () => ({ knitting: PAIR, sewing: PAIR, quilting: PAIR }) as unknown as ModuleOptions;

/** Stages the list route's answer and, for the photo route, each path's answer; `onPhoto` runs as each photo is asked. */
function staged(list: unknown, photos: Record<string, () => Response | Error>, onPhoto = () => {}) {
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input) === '/api/crafting') return Promise.resolve(Response.json(list));
    onPhoto();
    const answer = photos[(JSON.parse(String(init?.body)) as { path: string }).path]();
    return answer instanceof Error ? Promise.reject(answer) : Promise.resolve(answer);
  });
}

const image = () => new Response(new Blob(['x'], { type: 'image/png' }), { headers: { 'Content-Type': 'image/png' } });
const failing = () => Response.json({ module: 'crafting', cause: 'upstream_unavailable', message: 'down' }, { status: 502 });
const thrown = () => new Error('network');
const project = (path: string) => ({ available: true, title: path, photo: path });
const entries = (...paths: string[]) => ({ entries: paths.map(project) });

const created: string[] = [];
const revoked: string[] = [];

function stubObjectUrls() {
  vi.stubGlobal('URL', Object.assign(URL, {
    createObjectURL: () => created[created.push(`blob:test/${created.length}`) - 1],
    revokeObjectURL: (url: string) => revoked.push(url),
  }));
}

afterEach(() => {
  vi.unstubAllGlobals();
  created.length = 0;
  revoked.length = 0;
});

describe('the crafting reading', () => {
  it('TST099: hands on each project with its photo as an object URL and a failure entry unchanged, leaving out a project whose photo does not come back', async () => {
    stubObjectUrls();
    const sewing = { available: false, message: 'Sewing feed unavailable' };
    staged(
      { entries: [project('/a.png'), sewing, project('/b.png'), project('/c.png')] },
      { '/a.png': image, '/b.png': failing, '/c.png': thrown },
    );

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({ status: 200, data: { entries: [{ ...project('/a.png'), photo: created[0] }, sewing] } });
  });

  it('TST099: is the first photo failure, its body read, when no project’s photo comes back', async () => {
    stubObjectUrls();
    staged(entries('/a.png', '/b.png'), { '/a.png': thrown, '/b.png': failing });

    const answer = await readCrafting(configuration());

    expect(answer).toEqual({ status: 502, data: { module: 'crafting', cause: 'upstream_unavailable', message: 'down' } });
  });

  it('TST099: rejects when no project’s photo comes back and no photo answered', async () => {
    stubObjectUrls();
    staged(entries('/a.png'), { '/a.png': thrown });

    await expect(readCrafting(configuration())).rejects.toThrow();
  });

  it('TST110: asks the photo route once for each project the list carries, and for nothing else', async () => {
    stubObjectUrls();
    const asked: string[] = [];
    staged({ entries: [project('/a.png'), { available: false, message: 'Sewing feed unavailable' }, project('/b.png')] }, {
      '/a.png': () => (asked.push('/a.png'), image()),
      '/b.png': () => (asked.push('/b.png'), image()),
    });

    await readCrafting(configuration());

    expect(asked).toEqual(['/a.png', '/b.png']);
  });

  it('returns the list’s own failure unchanged', async () => {
    vi.stubGlobal('fetch', () => Promise.resolve(Response.json({ module: 'crafting', message: 'no' }, { status: 429 })));

    expect((await readCrafting(configuration())).status).toBe(429);
  });

  it('revokes a placement’s previous object URLs when its next reading replaces them, and no other placement’s', async () => {
    stubObjectUrls();
    staged(entries('/a.png'), { '/a.png': image });
    const [one, other] = [configuration(), configuration()];

    await readCrafting(one);
    await readCrafting(other);
    expect(revoked).toEqual([]);
    await readCrafting(one);

    expect(revoked).toEqual([created[0]]);
  });

  it('revokes the object URLs of a read that is abandoned, and rejects', async () => {
    stubObjectUrls();
    const abandoned = new AbortController();
    staged(entries('/a.png'), { '/a.png': image }, () => abandoned.abort(new Error('abandoned')));

    await expect(readCrafting(configuration(), { signal: abandoned.signal })).rejects.toThrow('abandoned');

    expect(revoked).toEqual(created);
  });
});
