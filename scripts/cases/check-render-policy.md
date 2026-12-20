# `check-render-policy`

The inputs this check has been run against, in both directions. What it *asserts*, and why, is
[`docs/CI.md`](../../docs/CI.md)'s; how to run a case is [`../README.md`](../README.md)'s.

The recipe builds the render tier's production configuration
(`frontend/vite.config.render.ts`) and previews it under `preview.headers` — the backend's tracked
`csp.txt` and `permissions-policy.txt`, read by `frontend/vite.config.ts` — then runs the
example-configuration and emission specs and each mood-board module's policy spec (crafting's TST113<!-- A project's photo decodes and displays on the served page under its shipped policy -->,
camping's TST142<!-- A photo carried in the camping answer decodes and displays on the served page under its shipped policy -->) at each of the
three supported viewports.
`frontend/tests/render/harness.ts`'s `render()` collects every console message under this project
and asserts none matches `Content Security Policy`, `Permissions-Policy` or `Unrecognized feature`.

Each row below but the CSP one was seeded into the working tree at the kiosk viewport
(`--project=kiosk`) and reverted; `git diff --quiet` confirmed both the seed landing and the
revert leaving no residue. The population is the example-configuration and emission specs (WI3, #266 security response
headers) and the crafting module's TST113<!-- A project's photo decodes and displays on the served page under its shipped policy -->.

| Direction | Case | Input | Result |
|---|---|---|---|
| Must pass | The tree as it stands | — | all pass |
| Must pass | A legal Permissions-Policy addition | `backend/internal/headers/permissions-policy.txt`'s `screen-wake-lock=()` changed to `screen-wake-lock=(self)` | all pass — granting a real feature raises no console message, so the regex is not tripped merely by the header naming one |
| Must fail | A CSP violation | TST113<!-- A project's photo decodes and displays on the served page under its shipped policy --> (`crafting.policy.spec.ts`) against a `csp.txt` reading `img-src 'self'`: `cd frontend && npx playwright test -c playwright.policy.config.ts src/modules/crafting` | fails at each viewport — `the photo decodes: its natural width is above zero`, received 0 |
| Must fail | An unrecognised Permissions-Policy feature | `permissions-policy.txt`'s `screen-wake-lock=()` changed to `screen-wake-lock=(), frobulate=()` | all fail — console: `Error with Permissions-Policy header: Origin trial controlled feature not enabled: 'frobulate'.` |

**The CSP row is a recorded run, not a seeded defect.** TST113<!-- A project's photo decodes and displays on the served page under its shipped policy --> renders a photo the backend serves
as an object URL, which `img-src 'self'` blocks. The failing run above is that spec, a card answer served through the module's route, against a
`csp.txt` reading `img-src 'self'`; against `img-src 'self' blob:` it passes. The run is the
evidence that the check fails on a rejected image source. It is not re-seeded.
`headers_test.go`'s `img-src` test is a separate guard that the directive does not widen beyond
`'self' blob:` (SRS010<!-- The display page reaches no origin but the backend's -->).

**The unrecognised-feature row uses a name this repository already knows is invalid.**
`frobulate` was in `permissions_policy.go`'s universe before the #266 security response headers
Chromium-151 resync dropped it for logging exactly this message under a stock launch — the same
name, reused here rather than invented, so the two records agree on what "unrecognised" means.

**What it does not catch.** A console message that does not contain any of the three matched
substrings — a warning from an unrelated header, or a Permissions-Policy failure Chromium phrases
without the string `Permissions-Policy` — passes unseen. The check also cannot fail a directive that
Chromium silently narrows rather than rejects outright, since nothing is printed for that either.
