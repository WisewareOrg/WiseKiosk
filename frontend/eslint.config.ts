import { defineConfig } from 'eslint/config';
import tseslint from 'typescript-eslint';

// Only what the shared checks' ESLint configuration lacks: the render tier's two import conventions. Run as
// `eslint --no-inline-config .`, since every `eslint-disable` in the tree names a rule the shared checks run.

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
    files: ['**/*.ts'],
    languageOptions: { parser: tseslint.parser },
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
