# `check-repo-shape.py`

The inputs this check has been run against, in both directions. What it *asserts*, and why, is
[`docs/CI.md`](../../docs/CI.md)'s; how to run a case is [`../README.md`](../README.md)'s.

Covers two assertions: the shebang-recipe ban, and the root `renovate.json` resolving to the pinned
`WisewareOrg/wise-renovate` preset.

Re-exercised under #54 container image and publish, script md5
`71b6118115840c94d5d4aa3a5ce1c850`, when the `docker` ecosystem gained a manifest mapping and the
one exception to the non-root rule — [ADR 0021 rev 5](../../docs/decisions/0021-repository-layout.md)
puts the `Dockerfile` at the repository root. Every must-fail row below was re-run against the
changed check; the root-listing row, which #613 root Python tooling project retired, was run once
per language ecosystem, so the exception was shown not to reach them, and the two `docker` rows it
added belonged to the per-ecosystem check the Renovate cutover retired. A passing run over this branch's head reports
`renovate.json` resolving the pinned `WisewareOrg/wise-renovate` preset.

Re-exercised under #260 Exclude the project's own image from Renovate digest pinning, when
`renovate.json` gained a `packageRules` key beside the pinned `extends`. The script inspects
`extends` alone, so the added key passes unread — a passing run over this branch's head reports the
same message as above, `renovate.json` resolving the pinned `WisewareOrg/wise-renovate` preset.

Re-exercised under PR 409 Move the wise-renovate preset to WisewareOrg, script md5
`65bb296f311f74ee8c549bb28db58297`, when the runner repository moved to the `WisewareOrg` organization and
`RUNNER_PRESET_PREFIX` followed it. Every `renovate.json` row below was re-run against the changed
check, and an `extends` naming the preset at its pre-move owner now fails as the runner preset
missing.

Re-exercised under #613 Consolidate repo Python tooling into one uv-locked root project, script md5
`8561f3ca14adf1be847bf44596aafefb`, when the check was renamed from `check-repo-silo.py` and its
root-listing assertion was removed. Every row below was re-run against the changed check. The
root manifest, lockfile and environment row fails against the pre-rename script (md5
`65bb296f311f74ee8c549bb28db58297`) and passes against this one.

| Direction | Case | Input |
|---|---|---|
| Must fail | Recipe carries a shebang | a `probe-recipe` opening `#!/usr/bin/env bash`, grouped under `docs` and reachable from no gate — the assertion is over every recipe, not the ones `verify` runs |
| Must fail | The dump names no recipe | `just --dump` returning an empty recipe set, so the loop cannot judge anything |
| Must fail | A module hides a script recipe | `mod deploy` beside a `deploy.just` whose `push` recipe opens `#!` — the dump lists it under `modules`, not `recipes` |
| Must fail | renovate.json missing | `renovate.json` deleted from the repository root |
| Must fail | extends lacks the runner preset | `extends` holds entries, none starting `github>WisewareOrg/wise-renovate` |
| Must fail | extends preset unpinned (no `#`) | `extends: ["github>WisewareOrg/wise-renovate"]`, no `#tag` |
| Must fail | extends a same-prefix repo, not the preset | `extends: ["github>WisewareOrg/wise-renovate-fork#v1"]` — shares the prefix but names a different repository |
| Must fail | file is not JSON | `renovate.json` edited to invalid JSON |
| Must pass | The real `renovate.json` | the tree as it stands, `extends: ["github>WisewareOrg/wise-renovate#v1.5.0"]` |
| Must pass | `renovate.json` carries a `packageRules` key beside the pinned `extends` | the tree as it stands, `packageRules` disabling the `docker` datasource for `ghcr.io/wisewareorg/wisekiosk` beside `extends: ["github>WisewareOrg/wise-renovate#v1.5.0"]` |
| Must pass | Root manifest, lockfile and environment | `pyproject.toml`, `uv.lock` and `.venv/` together at the repository root |
