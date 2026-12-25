import { defineConfig, mergeConfig } from 'vitest/config';

import viteConfig from './vite.config.ts';

// The unit tier runs through the build's own pipeline, so a helper is exercised through the same
// resolution the bundle gets — the validator's virtual module among it
// ([ADR 0027 rev 1](../docs/decisions/0027-frontend-test-runners.md)). It runs without a DOM: the
// values that need one are the render tier's.
export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: 'node',
      include: ['src/**/*.test.ts'],
      coverage: {
        // `include` reports every matching file, so a file this tier never imports appears at 0%
        // rather than being silently absent. `.ts` only, not `src/**`: that also matches non-code
        // assets (`app.css`, licence and font files, `schema.json`), and a `.svelte` file is the
        // render tier's to cover.
        include: ['src/**/*.ts'],
        exclude: [
          // Generated at build and never committed (`.gitignore`).
          'src/lib/boundary/client.ts',
          'src/config/types.ts',
          // Test code the render tier runs: the specs, and the page objects they drive.
          '**/*.spec.ts',
          '**/*.board.ts',
          // Compile-time pinning of a module's props to the boundary: `declare const` and `satisfies`
          // statements `tsc` reads and no run executes.
          'src/modules/*/props.ts',
        ],
      },
    },
  }),
);
