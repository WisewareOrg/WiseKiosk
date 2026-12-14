import { afterEach, describe, expect, it, vi } from 'vitest';

import type { ModuleOptions } from '../../config/types';
import { readCrafting } from './crafting';

const PAIR = { count: 1, from_newest: 1 };
const configuration = () => ({ knitting: PAIR, sewing: PAIR, quilting: PAIR }) as unknown as ModuleOptions;

const LIST = '/api/crafting';
const PHOTO = '/api/crafting/photo';

/** Stages the two routes: `list` for the list and, for the photo route, the answer for each path. */
function staged(list: unknown, photos: Record<string, Response | Error>) {
  vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input) === LIST) return Promise.resolve(Response.json(list));
    const { path } = JSON.parse(String(init?.body)) as { path: string };
    const answer = photos[path];
    return answer instanceof Error ? Promise.reject(answer) : Promise.resolve(answer.clone());
  });
}

const image = () => new Response(new Blob(['x'], { type: 'image/png' }), { status: 200, headers: { 'Content-Type': 'image/png' } });
const failing = () => Response.json({ module: 'crafting', cause: 'upstream_unavailable', message: 'down' }, { status: 502 });
const entries = (...paths: string[]) => ({
  entries: paths.map((path) => ({ available: true, title: path, photo: path })),
});

let counter = 0;
const created: string[] = [];
const revoked: string[] = [];

function stubObjectUrls() {
  vi.stubGlobal('URL', Object.assign(URL, {
    createObjectURL: () => {
      const url = `blob:test/${counter++}`;
      created.push(url);
      return url;
    },
    revokeObjectURL: (url: string) => revoked.push(url),
  }));
}

afterEach(() => {
  vi.unstubAllGlobals();
  created.length = 0;
  revoked.length = 0;
});

describe('the crafting reading', () => {
  it('hands on each entry with its photo as the object URL made from the photo route’s bytes', async () => {
    stubObjectUrls();
    staged(entries('/a.png', '/b.png'), { '/a.png': image(), '/b.png': image() });

    const answer = await readCrafting(configuration());

    expect(answer.status).toBe(200);
    expect((answer.data as { entries: { photo: string }[] }).entries.map((e) => e.photo)).toEqual(created);
  });

  it('passes a failure entry through and drops a project whose photo does not come back', async () => {
    stubObjectUrls();
    staged(
      { entries: [{ available: false, message: 'Sewing feed unavailable' }, ...entries('/a.png', '/b.png', '/c.png').entries] },
      { '/a.png': image(), '/b.png': failing(), '/c.png': new Error('network') },
    );

    const answer = await readCrafting(configuration());

    const shown = (answer.data as { entries: { title?: string; message?: string }[] }).entries;
    expect(shown.map((e) => e.title ?? e.message)).toEqual(['Sewing feed unavailable', '/a.png']);
  });

  it('returns the first photo failure when no entry’s photo comes back', async () => {
    stubObjectUrls();
    staged(entries('/a.png'), { '/a.png': failing() });

    const answer = await readCrafting(configuration());

    expect(answer.status).toBe(502);
    expect(answer.data).toMatchObject({ message: 'down' });
  });

  it('throws what the photo route threw when no entry’s photo comes back', async () => {
    stubObjectUrls();
    staged(entries('/a.png'), { '/a.png': new Error('network') });

    await expect(readCrafting(configuration())).rejects.toThrow('network');
  });

  it('returns the list’s own failure unchanged', async () => {
    stubObjectUrls();
    vi.stubGlobal('fetch', () => Promise.resolve(Response.json({ module: 'crafting', message: 'no' }, { status: 429 })));

    expect((await readCrafting(configuration())).status).toBe(429);
  });

  it('revokes the previous reading’s object URLs when the next reading replaces it, and no others', async () => {
    stubObjectUrls();
    staged(entries('/a.png'), { '/a.png': image() });
    const config = configuration();

    await readCrafting(config);
    expect(revoked).toEqual([]);
    await readCrafting(config);

    expect(revoked).toEqual([created[0]]);
  });

  it('keeps each placement’s object URLs apart', async () => {
    stubObjectUrls();
    staged(entries('/a.png'), { '/a.png': image() });

    await readCrafting(configuration());
    await readCrafting(configuration());

    expect(revoked).toEqual([]);
  });

  it('revokes the object URLs of a read that is abandoned, and rejects', async () => {
    stubObjectUrls();
    const abandoned = new AbortController();
    staged(entries('/a.png'), { '/a.png': image() });
    const original = globalThis.fetch;
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      const answer = await original(input, init);
      if (String(input) === PHOTO) abandoned.abort(new Error('abandoned'));
      return answer;
    });

    await expect(readCrafting(configuration(), { signal: abandoned.signal })).rejects.toThrow('abandoned');

    expect(revoked).toEqual(created);
  });
});
