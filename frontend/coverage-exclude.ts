/**
 * Files neither coverage tier instruments, and which `scripts/merge-coverage.ts`'s expected-file
 * glob does not require present: generated code, type-only declarations with no runtime statement to
 * instrument, test/spec files themselves, and the `*.mock.svelte` components a spec mounts. Shared by
 * `vite.render.config.ts`, `vitest.config.ts` and `scripts/merge-coverage.ts` so the three
 * populations can't drift apart.
 */
export const COVERAGE_EXCLUDE: string[] = [
  'src/lib/boundary/**',
  'src/config/types.ts',
  'src/modules/weather/props.ts',
  'src/modules/park_wait_times/props.ts',
  'src/modules/camping/props.ts',
  'src/modules/crafting/props.ts',
  'src/lib/payload.ts',
  '**/*.test.ts',
  '**/*.spec.ts',
  '**/*.board.ts',
  '**/*.mock.svelte',
  '**/*.d.ts',
];
