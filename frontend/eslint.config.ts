import js from '@eslint/js';
import svelte from 'eslint-plugin-svelte';
import globals from 'globals';
import tseslint from 'typescript-eslint';

const PLAYWRIGHT = {
  regex: '^(@playwright/test|playwright|playwright-core)(/.*)?$',
  allowTypeImports: true,
  message:
    'Take `test` and `expect` from tests/render/harness.ts: the harness’s suite-wide fixtures, the element-churn check among them, run only under its own `test`.',
};

const CHURN_RECORD = {
  regex: '(^|/)harness(\\.[cm]?[jt]s)?$',
  importNames: ['takeChurnRecord'],
  message:
    'takeChurnRecord hands the churn record to the test that takes it, which silences the gate for that test; only tests/render/element-churn.spec.ts may import it.',
};

const DYNAMIC_IMPORTS = [
  {
    selector: 'ImportExpression[source.value=/^(@playwright\\x2Ftest|playwright|playwright-core)(\\x2F.*)?$/]',
    message: PLAYWRIGHT.message,
  },
  { selector: 'ImportExpression[source.value=/(^|\\x2F)harness(\\.[cm]?[jt]s)?$/]', message: CHURN_RECORD.message },
  {
    selector: "ImportExpression[source.type!='Literal']",
    message: 'A dynamic import names its module literally, so the import restrictions above can read it.',
  },
];

const NAVIGATION = {
  selector:
    'CallExpression:matches([callee.property.name=/^(goto|reload|goBack|goForward|setContent)$/], [callee.property.value=/^(goto|reload|goBack|goForward|setContent)$/])',
  message: 'Load a page through the harness’s render(), which arms the element-churn check over it.',
};

export default tseslint.config(
  {
    ignores: ['dist/**', '.svelte-check/**', 'src/lib/boundary/client.ts', 'src/config/types.ts', 'coverage/**'],
  },
  {
    linterOptions: { noInlineConfig: true },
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
    files: ['**/*.svelte'],
    languageOptions: {
      parserOptions: {
        parser: tseslint.parser,
        extraFileExtensions: ['.svelte'],
      },
    },
  },
  {
    rules: { 'svelte/comment-directive': 'off' },
  },
  {
    files: ['src/modules/park_wait_times/ParkCard.svelte'],
    rules: { 'svelte/no-at-html-tags': 'off' },
  },
  {
    files: ['src/modules/clock/Clock.svelte'],
    rules: { 'svelte/no-dom-manipulating': 'off' },
  },
  {
    files: ['tests/render/harness.ts', 'tests/render/element-churn.spec.ts'],
    rules: { 'no-empty-pattern': ['error', { allowObjectPatternsAsParameters: true }] },
  },
  {
    files: ['**/*.ts', '**/*.svelte'],
    rules: {
      'no-restricted-imports': ['error', { patterns: [PLAYWRIGHT, CHURN_RECORD] }],
      'no-restricted-syntax': ['error', ...DYNAMIC_IMPORTS, NAVIGATION],
    },
  },
  {
    files: [
      'tests/render/harness.ts',
      'playwright.config.ts',
      'playwright.coverage.config.ts',
      'playwright.policy.config.ts',
    ],
    rules: {
      'no-restricted-imports': ['error', { patterns: [CHURN_RECORD] }],
      'no-restricted-syntax': ['error', ...DYNAMIC_IMPORTS],
    },
  },
  {
    files: ['tests/render/element-churn.spec.ts'],
    rules: {
      'no-restricted-imports': ['error', { patterns: [PLAYWRIGHT] }],
      'no-restricted-syntax': ['error', ...DYNAMIC_IMPORTS],
    },
  },
);
