import js from '@eslint/js';
import { defineConfig } from 'eslint/config';
import svelte from 'eslint-plugin-svelte';
import globals from 'globals';
import tseslint from 'typescript-eslint';

const HARNESS_TEST = {
  name: '@playwright/test',
  importNames: ['test'],
  message: 'Take `test` from tests/render/harness.ts, so the render tier’s suite-wide fixtures run.',
};
const MOOD_BOARD_CLOCK = {
  regex: '/tests/render/harness(\\.ts)?$',
  importNames: ['advanceHostClock', 'holdHostClock'],
  message: 'Move the clock through the board’s `advanceTo`, so `board.now` is the time since it rendered.',
};

export default defineConfig(
  {
    // The shared checks run stricter rules than this file; a directive written for them is not unused.
    linterOptions: { reportUnusedDisableDirectives: 'off' },
  },
  {
    ignores: ['dist/**', '.svelte-check/**', 'src/lib/boundary/client.ts', 'coverage/**'],
  },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  ...svelte.configs.recommended,
  {
    languageOptions: {
      globals: { ...globals.browser, ...globals.node },
    },
  },
  {
    files: ['**/*.svelte', '**/*.svelte.ts'],
    languageOptions: {
      parserOptions: {
        parser: tseslint.parser,
        extraFileExtensions: ['.svelte'],
      },
    },
  },
  {
    files: ['**/*.spec.ts'],
    rules: { 'no-restricted-imports': ['error', { paths: [HARNESS_TEST] }] },
  },
  {
    // A mood-board module's page object owns the held clock, so its `now` is always true.
    files: ['src/modules/*/*.spec.ts', 'src/modules/*/*.board.ts'],
    ignores: ['src/modules/{clock,weather,park_wait_times}/**'],
    rules: {
      'no-restricted-imports': ['error', { paths: [HARNESS_TEST], patterns: [MOOD_BOARD_CLOCK] }],
      'no-restricted-syntax': [
        'error',
        { selector: "MemberExpression[property.name='clock']", message: MOOD_BOARD_CLOCK.message },
      ],
    },
  },
);
