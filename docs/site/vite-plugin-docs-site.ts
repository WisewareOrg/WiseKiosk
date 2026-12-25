import { readFile } from 'node:fs/promises';
import { extname, join, normalize, sep } from 'node:path';

import type { Plugin } from 'vite';

const CONTENT_TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.yaml': 'text/plain; charset=utf-8',
  '.yml': 'text/plain; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.woff2': 'font/woff2',
  '.map': 'application/json; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
};

/**
 * Serves the already-built docs site (`_build/html`, `just check-site`'s output) whole, at this
 * server's root — every page, `_static` asset and the search index, not the explorer alone. A path
 * ending in `/` serves that directory's `index.html`, mirroring `staticserve.Handler`'s own rule
 * (`backend/internal/staticserve`) — the built site's own `index.html` is a redirect stub to
 * `site/`, so `/` behaves the same way opening the file directly would.
 *
 * Falls through to Vite's own 404 when the docs build hasn't been run yet (ADR 0029 rev 2).
 *
 * @param root - The built site's directory, which a request can never climb out of.
 */
export function docsSite(root: string): Plugin {
  const base = join(root, sep);
  return {
    name: 'wisekiosk:docs-site-server',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const path = (req.url ?? '/').split('?')[0]!;
        const requestPath = path === '' ? '/' : path;
        const relative = normalize(requestPath.endsWith('/') ? `${requestPath}index.html` : requestPath);
        const filePath = join(base, relative);
        if (!filePath.startsWith(base)) {
          next();
          return;
        }
        readFile(filePath)
          .then((body) => {
            res.setHeader('Content-Type', CONTENT_TYPES[extname(filePath)] ?? 'application/octet-stream');
            res.end(body);
          })
          .catch(() => {
            next();
          });
      });
    },
  };
}
