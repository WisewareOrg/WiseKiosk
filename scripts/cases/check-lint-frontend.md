# `check-lint-frontend`

The inputs this check has been run against, in both directions. What it *asserts* is
[`docs/CI.md`](../../docs/CI.md) § *Lint and type checks*'s; how to run a case is
[`../README.md`](../README.md)'s.

The check runs `frontend/eslint.config.ts` alone, the repository's two render-tier import rules, as
`eslint --no-inline-config .` inside `frontend/`; the shared rules, svelte-check and tsc are the
`wise-ci` job's. Each case was run against the working tree of pull request 790's rework.

| Direction | Case | Input |
|---|---|---|
| Must fail | a spec taking Playwright's `test` | a module spec gains `import { test } from '@playwright/test'`; `no-restricted-imports`, eslint exits 1 |
| Must pass | a spec taking only types from it | the tree as it stands: specs carry `import type { Page } from '@playwright/test'` and take `test` from the harness; eslint exits 0 |
