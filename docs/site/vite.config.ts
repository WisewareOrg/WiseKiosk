import { fileURLToPath } from 'node:url';

import { defineConfig } from 'vite';

import { docsSite } from './vite-plugin-docs-site.ts';

/**
 * The docs silo's own, self-contained dev server (ADR 0029 rev 2): serves the built docs site
 * and proxies `/api`,`/healthz` to the backend on its fixed port (ADR 0020 rev 7) — the same proxy
 * target `frontend/vite.config.ts` also hardcodes (ADR 0029 rev 2).
 */
export default defineConfig({
  plugins: [docsSite(fileURLToPath(new URL('./_build/html/', import.meta.url)))],
  server: {
    port: 5174,
    strictPort: true,
    proxy: {
      '/api': 'http://localhost:8080',
      '/healthz': 'http://localhost:8080',
    },
  },
});
