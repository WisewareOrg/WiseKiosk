import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';

import type { ViteDevServer } from 'vite';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { docsSite } from './vite-plugin-docs-site.ts';

type Handler = (req: { url?: string }, res: Response, next: () => void) => void;

interface Response {
  headers: Record<string, string>;
  body: Buffer | undefined;
  setHeader(name: string, value: string): void;
  end(body: Buffer): void;
}

/** A temporary directory holding the served `html/` directory, so a file beside it lies outside the served root. */
let scratch: string;
let root: string;

async function handlerOf(): Promise<Handler> {
  const configure = docsSite(root).configureServer;
  const hook = typeof configure === 'function' ? configure : configure?.handler;
  const use = vi.fn<(handler: Handler) => void>();
  const context: unknown = {};
  const server: unknown = { middlewares: { use } };
  await hook?.call(context as ThisParameterType<typeof hook>, server as ViteDevServer);
  const handler = use.mock.calls[0]?.[0];
  if (handler === undefined) {
    throw new Error('the plugin registered no middleware');
  }
  return handler;
}

/** Sends one request through the middleware and reports the response and whether the request fell through. */
async function request(url: string | undefined): Promise<{ res: Response; fellThrough: boolean }> {
  const res: Response = {
    headers: {},
    body: undefined,
    setHeader(name, value) {
      this.headers[name] = value;
    },
    end(body) {
      this.body = body;
    },
  };
  let fellThrough = false;
  const settled = new Promise<void>((resolve) => {
    const next = (): void => {
      fellThrough = true;
      resolve();
    };
    const end = res.end.bind(res);
    res.end = (body) => {
      end(body);
      resolve();
    };
    void handlerOf().then((handler) => {
      handler(url === undefined ? {} : { url }, res, next);
    });
  });
  await settled;
  return { res, fellThrough };
}

/** Builds `file` under the served root, or beside it when `outside`. */
async function build(file: string, body: string, outside = false): Promise<void> {
  const path = join(outside ? scratch : root, file);
  await mkdir(dirname(path), { recursive: true });
  await writeFile(path, body);
}

beforeEach(async () => {
  scratch = await mkdtemp(join(tmpdir(), 'docs-site-'));
  root = join(scratch, 'html');
});

afterEach(async () => {
  await rm(scratch, { recursive: true, force: true });
});

describe('the docs-site dev server', () => {
  it.each([
    [
      'a built file, with the content type of its extension',
      'site/page.html',
      '/site/page.html?query=1',
      'text/html; charset=utf-8',
    ],
    ['a directory path as its index.html', 'site/index.html', '/site/', 'text/html; charset=utf-8'],
    [
      'the root as the root index.html when the request names no url',
      'index.html',
      undefined,
      'text/html; charset=utf-8',
    ],
    ['the root when the url is only a query', 'index.html', '?only=query', 'text/html; charset=utf-8'],
    ['a file of no known extension as binary', 'data.unknown', '/data.unknown', 'application/octet-stream'],
  ])('serves %s', async (_case, file, url, contentType) => {
    await build(file, 'built');

    const { res, fellThrough } = await request(url);

    expect(fellThrough).toBe(false);
    expect(res.body?.toString()).toBe('built');
    expect(res.headers['Content-Type']).toBe(contentType);
  });

  it('falls through when the file is not built', async () => {
    const { res, fellThrough } = await request('/missing.html');

    expect(fellThrough).toBe(true);
    expect(res.body).toBeUndefined();
  });

  it('falls through for a path that climbs out of the build, though the file it names exists', async () => {
    await build('outside.html', 'not the build’s', true);

    const { res, fellThrough } = await request('a/../../outside.html');

    expect(fellThrough).toBe(true);
    expect(res.body).toBeUndefined();
  });
});
