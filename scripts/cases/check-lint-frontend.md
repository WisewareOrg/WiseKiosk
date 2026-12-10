# `check-lint-frontend`

The inputs this check has been run against, in both directions. What it *asserts* is
[`docs/CI.md`](../../docs/CI.md) § *Lint and type checks*'s; how to run a case is
[`../README.md`](../README.md)'s.

Each case is a `git archive` copy of the tracked tree at `28c5ca2`, with `frontend/node_modules`
symlinked in from the working tree and `just check-lint-frontend` (eslint, then svelte-check `--tsgo`,
both blocking) run inside the copy. eslint 10.10.0, typescript-eslint 8.69.0, eslint-plugin-svelte
3.23.0, svelte-check 4.7.6.

| Direction | Case | Input |
|---|---|---|
| Must fail | An unused variable | `regions.ts` gains `const __seedUnused = 1;`, never read — eslint's `@typescript-eslint/no-unused-vars` (recommended set) exits 1 naming the line, and `check-lint-frontend` exits 1 before svelte-check runs at all |
| Must pass | The same declaration, read | `__seedUnused` renamed `__seedUsed` and passed to `void __seedUsed;` — eslint exits 0 |
| Must fail | A prop-derived type mismatch in a `.svelte` file | `Clock.svelte` gains `const __seedMismatch: string = twentyFourHour;` (a `boolean`) beside a `void` read so eslint stays clean — `svelte-check --tsgo` exits 1 naming the line (plus a harmless `state_referenced_locally` warning from referencing a `$derived` value outside a closure, an artifact of the seed's own shape), and `check-lint-frontend` exits 1 too: svelte-check's line is unprefixed, so its exit code reaches the recipe's own. Plain `tsc` (`check-typecheck-frontend`) does not see this at all: a `.svelte` file's script block is not a source file bare `tsc` opens, which is why both gates exist rather than either alone |
| Must pass | The tree as it stands, a clean tree | `svelte-check --tsgo` reports zero findings against `ModuleEntry.component` and the whole tree, and `check-lint-frontend` exits 0 with both eslint and svelte-check blocking. [#275 resolve ModuleEntry.component prop-type variance so svelte-check blocks](https://github.com/WisewareOrg/WiseKiosk/issues/275) resolved the prop-type variance findings on `ModuleEntry.component` |
| Must fail | Playwright's `test`, named | a module spec gains `import { test } from '@playwright/test'`; `no-restricted-imports`, eslint exits 1 |
| Must fail | the same, as the default export | `import test from '@playwright/test'`; `no-restricted-imports` |
| Must fail | the same, from the underlying package | `import { test } from 'playwright/test'`; `no-restricted-imports` |
| Must fail | any value from it | `import { expect } from '@playwright/test'`; `no-restricted-imports` |
| Must fail | laundered through a helper | a non-spec `helpers.ts` gains `export * from '@playwright/test'`; `no-restricted-imports` |
| Must fail | reached dynamically | `await import('@playwright/test')` in a module spec; `no-restricted-syntax` |
| Must fail | the churn record, named | `import { takeChurnRecord } from '../../../tests/render/harness'` in a module spec; `no-restricted-imports` |
| Must fail | the harness as a namespace | `import * as h from '../../../tests/render/harness'`; `no-restricted-imports` |
| Must fail | the churn record, re-exported | a non-spec helper gains `export { takeChurnRecord } from '../../../tests/render/harness'`; `no-restricted-imports` |
| Must fail | the harness reached dynamically | `await import('../../../tests/render/harness')`; `no-restricted-syntax` |
| Must fail | the churn record under the `.js` spelling | a module spec gains `import { takeChurnRecord } from '../../../tests/render/harness.js'`; `no-restricted-imports` |
| Must fail | a page loaded through a computed call | a module spec gains `await page['goto']('/')`; `no-restricted-syntax` |
| Must fail | a restriction switched off inline | a module spec gains `// eslint-disable-next-line no-restricted-imports` above `import { test } from '@playwright/test'`; eslint exits 1 on `no-restricted-imports` and warns that the comment has no effect |
| Must fail | an import whose module is computed | `await import(name)`; `no-restricted-syntax` |
| Must fail | the self-test taking a Playwright value | `element-churn.spec.ts` gains `import { test } from '@playwright/test'`; `no-restricted-imports` |
| Must fail | a page loaded outside `render()` | a module spec gains `await page.goto('/')`; `no-restricted-syntax`, eslint exits 1 |
| Must pass | the tree as it stands | type imports (`import type { Page }`, `import { type Locator }`, `import('@playwright/test').Page`), the harness's and the configs' value imports, the self-test's `takeChurnRecord`, its `goto` and `reload`, and the unit tests' literal dynamic imports (for example in `src/main.test.ts`); eslint exits 0 |
