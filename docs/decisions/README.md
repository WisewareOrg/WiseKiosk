# Architecture decision records

**Rev:** 2

An ADR captures a decision **with a rejected alternative** — the "why not the other way" is the whole
point of writing one down. A decision with no real alternative considered is a changelog entry and
belongs in a commit message, not here. New ADR: copy [`TEMPLATE.md`](TEMPLATE.md), take the lowest
free number, and add it to the table.

**An ADR is versioned, not frozen.** A rev records a change to what was decided or why, and is a new
rev rather than a block appended to the old text. Correcting a mechanism the decision does not rest
on — a path, a file or recipe name, an install step — changes no decision and is edited in place
without a rev. Where the rev lives on the ADR, and how its *Revisions*
section records one line per rev, are
[wise-ci's `check-adrs`](https://github.com/WisewareOrg/wise-ci/tree/main/check-adrs)'s own, not
restated here. Prior text is in git. Beyond that, when a rev is warranted is a judgement call.

**A rev that changes what was chosen moves the `Decided` date with it**, because that date is when
the choice was taken, not when the work merged. A rev that changes only how the decision is stated
leaves it.

**A citation pins a rev** — `ADR NNNN rev M`, never bare, and a link to an ADR is titled the same
way. Revving an ADR therefore reaches every document citing it, each of which is then updated or
re-decided rather than left to age silently; `check-adrs` is what makes that unavoidable. A
*Revisions* line pins the rev it names deliberately. Which lines
[wise-ci's `check-adrs`](https://github.com/WisewareOrg/wise-ci/tree/main/check-adrs) exempts from
holding the current rev is its own, not restated here. **An illustrative example uses `NNNN`, never
a live number** — [wise-ci's `check-adrs`](https://github.com/WisewareOrg/wise-ci/tree/main/check-adrs)'s
own rejection, not restated here.

**Supersession is expressed through revving.** The replacing ADR lands alongside, and the replaced
one takes a rev whose *Revisions* line records `superseded by ADR NNNN rev M`, with `Status:`
flipped. A decision simply gone is `deprecated`. **A decision that replaces part of an earlier one
is not a rev of it:** the new ADR names the passage it replaces, and that passage is corrected in
place.

**Numbers are contiguous** —
[wise-ci's `check-adrs`](https://github.com/WisewareOrg/wise-ci/tree/main/check-adrs)'s own rule,
not restated here — **and reusable.** Where documents merge, the freed numbers return to the pool.
A number identifies a document rather than a moment: a squash commit on `main` naming one cannot be
amended, so a number in git history need not mean what it means here.

| # | Rev | Decided | Decision |
|---|---|---|---|
| [0001](0001-backend-language-go.md) | 1 | 2026-07-21 | Backend in Go; the frontend/backend boundary contract is generated from one schema |
| [0002](0002-requirements-management-doorstop.md) | 4 | 2026-07-21 | Requirements tracked and V&V-gated with Doorstop (SYS→SRS→TST tree) |
| [0003](0003-architecture-as-code-likec4.md) | 4 | 2026-07-22 | Architecture modeled as code with LikeC4; browser-free Mermaid codegen, staleness-gated, plus an interactive rendering embedded in the docs site |
| [0004](0004-docs-site-sphinx-needs.md) | 2 | 2026-07-22 | Documentation site built with Sphinx + MyST + sphinx-needs; traceability rendered by sphinx-needs, deployed to GitHub Pages |
| [0005](0005-traceability-gating.md) | 5 | 2026-09-07 | All work traces to the requirements tree via in-repo gates; forward evidence and drift are Doorstop's own `references` + `keyword` and its sha hook, no gate over tests no item claims, derived verification status, tree as backlog; gate 3 is a tree-blind unit-test coverage bar, folded into `verify`, ratcheting to 100% |
| [0006](0006-process-gates.md) | 6 | 2026-07-22 | Process gates: branches named type_number-snake_name, typed by ticket template and linked to an open issue; Conventional-Commit PR titles |
| [0007](0007-config-validation-allocation.md) | 2 | 2026-08-07 | Config validation is frontend-owned: the schema's rules are enforced by exactly one implementation, which runs in the page; the backend is config-blind |
| [0008](0008-boundary-contract-openapi-codegen.md) | 8 | 2026-12-04 | Boundary contract: one OpenAPI schema (3.0.3 now, 3.1 later), the whole wire contract — routes, server and types in Go, with the client in TypeScript — generated from it on both sides at build, when missing, never committed, and compiled |
| [0009](0009-verification-justification-attribute.md) | 3 | 2026-07-24 | Every item stores a `verification-justification` naming what its verification settles and what it does not; fingerprint-fenced |
| [0010](0010-runtime-materialised-gate-fixtures.md) | 3 | 2026-09-05 | No vulnerable artifact is ever committed in resolvable form; a negative fixture is built in a throwaway copy and its finding recorded once, rather than re-tested by a standing meta-gate |
| [0011](0011-requirement-or-convention.md) | 2 | 2026-07-26 | A requirement obliges the running software; a repository convention is a check if a machine decides it and a review-checklist question if not; rules the pass establishes are recorded as ADRs |
| [0012](0012-module-requirements-in-tree.md) | 2 | 2026-07-26 | A module is a need: one `SYS` per module in the same tree, decomposed into what is specific to it; no generic module need, no separate Doorstop document |
| [0013](0013-work-tracking-invariants.md) | 5 | 2026-08-02 | Ticket metadata is gated at merge, read-only: a milestone and exactly one type label; a sub-issue means a shared merge target, not topical grouping |
| [0014](0014-documentation-index-claims-documents.md) | 4 | 2026-08-02 | A tracked document is claimed by a row in the documentation index, machinery under a top-level dot-directory aside; both sides of that are derived from `git ls-files`, never from a hand-maintained inventory or an exclusions list |
| [0015](0015-container-toolchain-and-image-annotations.md) | 4 | 2026-08-02 | Image built with Docker Buildx; nine OCI keys carried as config labels and manifest annotations, none hardcoded in the Dockerfile, `.revision` bound to the published commit |
| [0016](0016-maintained-tools-for-standard-artifacts.md) | 13 | 2026-08-03 | A check is authored where the obligation it asserts is this repository's own rule, and delegated to a maintained tool where it is a public convention; zizmor, actionlint, lychee, commitlint and pre-commit replace four authored checks, and three obligations are retired |
| [0017](0017-authored-language-set.md) | 11 | 2026-12-05 | Authored language follows the artifact's audience: Go, TypeScript and CSS for what ships, Python (the standard library and the root tooling environment's libraries) for what checks the repository; sh and JavaScript author nothing, and a toolchain's own configuration format is invoking rather than authoring |
| [0018](0018-frontend-svelte-vite-static-spa.md) | 1 | 2026-08-04 | Frontend is Svelte 5 + Vite, emitted as a static single-page bundle and served as files by the Go backend; no server-side rendering, no router, no meta-framework |
| [0019](0019-boundary-at-what-deploys-and-tag-tier.md) | 7 | 2026-08-04 | The architecture boundary is what deploys; an element earns a place where the system exchanges something with it, a component by its interface, and the Deployment level draws hosts, processes and the files beside them; every accepted requirement binds, tagged at the tier its level answers to |
| [0020](0020-release-artifact-set-and-operator-tooling.md) | 6 | 2026-12-03 | A release is the image and its provenance material in the registry plus a recipe and an example configuration on the tag, cut by pushing a tag and dispatching the workflow, which fills a draft release, verifies it read only from a read-back artifact, and publishes it once verification passes, moving `latest` in its own job afterward and only for a non-pre-release; the documentation site is not versioned, a release carries no operator tooling program, the image declares a healthcheck nothing acts on, and the operator interface is the binary's one flag on a fixed `:8080` |
| [0021](0021-repository-layout.md) | 5 | 2026-08-30 | The top level projects the containers: a Go module root, an npm package root, the boundary schema owned by neither, and the release material outside both; a module's files split across the packages that run them, under one name |
| [0022](0022-config-schema-format.md) | 3 | 2026-08-30 | Configuration schema authored as JSON Schema 2020-12: one hand-authored document carrying a named section per module, enforced by a single in-page validator, TypeScript types generated from it |
| [0023](0023-secret-output-containment.md) | 2 | 2026-08-19 | Secrets kept out of client output and logs by type confinement — a distinct secret type that cannot be formatted, serialised, or unwrapped without a single linted call site — proven at the edge by a canary; the secret type is specified in this ADR, not in the tree |
| [0024](0024-secret-file-delivery.md) | 1 | 2026-07-23 | Every secret delivered as the file named by `<NAME>_FILE` and by no other path — value trailing-whitespace-stripped, read per resolution not cached, a bare `<NAME>` env var ignored; the mechanism is specified in this ADR, not in the tree |
| [0025](0025-display-region-roster.md) | 3 | 2026-08-18 | Display region roster: a fixed named set of eleven regions the frame lays out beside one another, not an operator-configurable grid |
| [0026](0026-boundary-error-body-shape.md) | 2 | 2026-08-19 | Boundary error bodies are two compact custom components of required strings, `cause` left open; not RFC 7807 and not a closed enum; a request whose context ended mid-flight answers 503 under the cause `shutting-down`, in the module-carrying body |
| [0027](0027-frontend-test-runners.md) | 1 | 2026-08-18 | The frontend's two test tiers run on two runners: Vitest for units, Playwright for render, the render tier needing a browser that computes layout and paint |
| [0028](0028-bundled-config-validator.md) | 2 | 2026-08-18 | The configuration validator is ajv's 2020-12 build, compiled to a standalone function at build time; ajv is a devDependency and never reaches the bundle |
| [0029](0029-api-explorer-swagger-ui.md) | 2 | 2026-09-09 | The API explorer renders `boundary/openapi.yaml` with a build-fetched, never-committed Swagger UI; interactive locally via a self-contained dev server in `docs/site` (`just docs-serve`, :5174, no backend or frontend change), browsable-only on the published site |
| [0030](0030-python-tooling-at-the-root.md) | 1 | 2026-12-05 | The repository's Python tooling is one uv-locked virtual project at the root with one `dev` group, provisioned on use by `uv run --locked`; the layout is recorded and not gated |

## Revisions

- **rev 2** — 2026-12-16 — a rev records a change to what was decided or why; correcting a mechanism
  the decision does not rest on is edited in place, and a partial replacement is named by the new ADR
  and corrected in place rather than revved (#613 root Python tooling project).
- **rev 1** — 2026-08-05 — ADRs become versioned documents: merged text is revisable, corrections are
  revs, citations pin a rev, numbers are reusable, and supersession is expressed through revving
  (#118 ADR revisions).
