import { join } from 'node:path';

import type { ViteDevServer } from 'vite';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const files = vi.hoisted(() => new Map<string, string>());
const reads = vi.hoisted(() => [] as string[]);

vi.mock('node:fs/promises', () => ({
  readFile: (path: string) => {
    reads.push(path);
    const body = files.get(path);
    return body === undefined ? Promise.reject(new Error('ENOENT')) : Promise.resolve(body);
  },
}));

const { DOCS_BUILD_ROOT: ROOT, docsSite } = await import('./vite-plugin-docs-site.ts');

type Handler = (req: { url?: string }, res: Response, next: () => void) => void;

interface Response {
  headers: Record<string, string>;
  body: string | undefined;
  setHeader(name: string, value: string): void;
  end(body: string): void;
}

async function handlerOf(): Promise<Handler> {
  const configure = docsSite().configureServer;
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

beforeEach(() => {
  files.clear();
  reads.length = 0;
});

describe('the docs-site dev server', () => {
  it('serves a built file with the content type of its extension', async () => {
    files.set(join(ROOT, 'site/page.html'), '<p>page</p>');

    const { res, fellThrough } = await request('/site/page.html?query=1');

    expect(fellThrough).toBe(false);
    expect(res.body).toBe('<p>page</p>');
    expect(res.headers['Content-Type']).toBe('text/html; charset=utf-8');
  });

  it('serves a directory path as its index.html', async () => {
    files.set(join(ROOT, 'site/index.html'), 'index');

    const { res } = await request('/site/');

    expect(res.body).toBe('index');
  });

  it('serves the root as the root index.html when the request names no url', async () => {
    files.set(join(ROOT, 'index.html'), 'root');

    const { res } = await request(undefined);

    expect(res.body).toBe('root');
  });

  it('serves the root when the url is only a query', async () => {
    files.set(join(ROOT, 'index.html'), 'root');

    const { res } = await request('?only=query');

    expect(res.body).toBe('root');
  });

  it('serves a file of no known extension as binary', async () => {
    files.set(join(ROOT, 'data.unknown'), 'bytes');

    const { res } = await request('/data.unknown');

    expect(res.headers['Content-Type']).toBe('application/octet-stream');
  });

  it('falls through when the file is not built', async () => {
    const { res, fellThrough } = await request('/missing.html');

    expect(fellThrough).toBe(true);
    expect(res.body).toBeUndefined();
  });

  it('falls through, reading nothing, for a path that climbs out of the build', async () => {
    const { fellThrough } = await request('a/../../outside.html');

    expect(fellThrough).toBe(true);
    expect(reads).toEqual([]);
  });
});
