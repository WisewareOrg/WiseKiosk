# `check-dead-test.py`

The inputs this check has been run against, in both directions. What it *asserts*, and why, is
[`docs/CI.md`](../../docs/CI.md) § *Gate wiring*'s; how to run a case is [`../README.md`](../README.md)'s.

Each case is a `git archive` of the commit landing the per-config change, `e12dfa1c`, with `git init` and
`git add -A` run in the copy (the population is `git ls-files`, so an unstaged seed is invisible to it and
would be reported by the untracked guard instead of by the diff), the generated boundary files and
`frontend/node_modules` supplied, and the seed staged. Each failing seed is then **un**-seeded in place and
the check re-run, which is what separates *the file is dead* from *the file is new*: every failing row below
has a passing row beside it differing only in the property the row is about. The fail-closed rows run in a
throwaway `git init` tree, per [`../README.md`](../README.md)'s recipe.

Pinned to `scripts/check-dead-test.py` at commit `e12dfa1c`, md5 `a916e3cd0f0d16f713eb705a6d20ea2e`, over a
tree whose clean baseline is **51 test file(s), all reached: 19 go, 11 vitest, 21 playwright.** The one row
that runs the previous script pins it at commit `97999d05`, md5 `6238069e019d3f72cb8af5bc104ec8bc`.
Toolchain as run: Go 1.27.5 on `linux/amd64`, Vitest 5.1.0 and Playwright 1.65.0 on Node 26.15.0.

| Direction | Case | Input |
|---|---|---|
| Must fail, then pass | A spec only the policy config reaches | `frontend/src/lib/a/b/only-policy.spec.ts` (two levels deep, outside the main config's `src/lib/*/*.spec.ts`), added to `playwright.policy.config.ts`'s `testMatch` only. The previous script: `reached by no configured runner`. The script: `52 test file(s), all reached: 19 go, 11 vitest, 22 playwright` |
| Must pass | A fourth config added with no script edit | `playwright.extra.config.ts` with its own `testMatch` reaching `extra-only.spec.ts`, which no other config reaches: `52 test file(s), all reached: 19 go, 11 vitest, 22 playwright`. Proves the glob, not a list |
| Must fail | A config that cannot be loaded | `playwright.broken.config.ts` throwing on load: one failure line, naming `--config frontend/playwright.broken.config.ts` and `exited 1`, and no dead-file line, since the difference is not computed |
| Must fail | No config at all | the three `playwright*.config.ts` removed: `no Playwright config found — this measured no reach`, nothing else measured |
| Must fail | Silenced by a config-level exclude | `frontend/src/dead.test.ts` beside `exclude: ['**/node_modules/**', 'src/dead.test.ts']` in `frontend/vitest.config.ts` — reported as reached by no runner |
| Must pass | The same file, the exclude removed | Vitest discovers it: `52 test file(s), all reached: 19 go, 12 vitest, 21 playwright` |
| Must fail | Excluded by a build tag | `backend/internal/health/dead_test.go` opening `//go:build never` — `go list` exits 0 and omits it from `TestGoFiles` |
| Must pass | The same file, the tag removed | `20 go` |
| Must fail | Outside every runner's glob | `frontend/src/dead.spec.ts`, where Vitest's `include` is `src/**/*.test.ts` and none of the three configs' `testMatch` names it — still dead with three configs |
| Must pass | The same file renamed `dead.test.ts` | `12 vitest` |
| Must fail | In a directory no module reaches | a repo-root `dead_test.go` — `go -C backend list ./...` never sees it |
| Must pass | The same file under `backend/internal/health/` | `20 go` |
| Must fail | A runner that cannot be run | a scratch tree holding `x_test.go`, one `frontend/playwright.x.config.ts` and no toolchain on `PATH` — three failure lines, one per runner, **and no dead-file finding**: the difference is not computed against a reach nobody measured |
| Must fail | One runner down, the others fine | `frontend/node_modules/.bin/vitest` absent — one failure line, and no Vitest file is reported dead |
| Must fail | A population that resolves to nothing | a scratch tree with no test file — refused before any runner is invoked |
| Must fail | An untracked test file | `frontend/src/untracked.test.ts` left unstaged — outside a `git ls-files` population, so reported rather than silently unjudged (`docs/CI.md` § *Repository shape*) |
| Must pass | The tree as it stands | the baseline line above. The coverage config re-lists the main config's set, so the playwright count is the union, each file once however many configs reach it; a report path shared by two configs would drop one config's files and show the main-only files dead here, so this row also proves each config keeps its own report |

**The un-seeded row is the case, not the seeded one.** A check that reported every newly added test
file as dead would pass all four failing rows and be worthless; each passing row differs from the
failing one above it by exactly the exclude, the tag, the extension or the directory, so what the row
measures is the property it names.

**Two runtime `t.Skip`s are reached, and that is the intended verdict.**
`backend/internal/secret/secret_test.go` and `backend/internal/router/router_test.go` each skip
conditionally at run time; both are in the 12 the baseline counts. `router_test.go` was deleted by #346 one web-API path, and the skipping test (`TestAnUnresolvableSecretFailsOnlyItsOwnSource`, with its `t.Skip`) moved to `backend/internal/upstream/get_test.go`, which this record's run predates. The gate reads *discovery*, so a
file that compiles and is enumerated is reached whatever it decides to do when executed. A
config-level exclude is the "skip" this gate is about, which is the first row.

**Known rejections.** `backend/cmd/footprint_linux_test.go` is reached because the host is Linux:
`go list` applies the `_GOOS` filename suffix, and the same command under `GOOS=darwin` returns 11
test files rather than 12, so the check would report that file dead on a macOS contributor machine —
measured, not inferred. That is the faithful reading of *what a runner would discover here*, and the
gating verdict is the `ubuntu-latest` job's; a contributor on another platform sees a false finding
locally.

**Known gaps.** The population is decided by filename, so a test in a file matching none of the five
patterns is outside it and can be dead unreported — the check's own blind spot, and the reason the
patterns are broader than any runner's configuration rather than copied from one. And discovery is
all this decides: a file a runner enumerates counts as reached whether or not it asserts anything,
which is [`docs/TESTING.md`](../../docs/TESTING.md)'s to hold.
