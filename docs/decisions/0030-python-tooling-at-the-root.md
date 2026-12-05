# 0030 — Hold the repository's Python tooling in one uv-locked project at the root

**Status:** accepted
**Decided:** 2026-12-05 (owner rulings of 2026-12-02 at #613 root Python tooling project)
**Rev:** 1

## Revisions

- **rev 1** — 2026-12-05 — first written (#613 root Python tooling project).

## Context

The repository's Python tooling sat in three per-directory environments: `scripts/` held the
pre-commit pin in a requirements file, `docs/site/` held the Sphinx stack in another, and
`docs/requirements/` held check-reqs in a uv project. Two of the three had no lockfile, each had its
own installer and install step, and the walls between them did not hold: two scripts under
`scripts/` imported `doorstop` from the requirements environment.

The walls were written as a gate — a depth-1 listing of the repository root holds no manifest —
for a stated reason, that each tool could be removed as a unit. That reason does not hold, since
deleting the requirements environment breaks two scripts outside it. The organization's Python
standard, meanwhile, reads a `pyproject.toml` at the repository root, which the gate forbids. wise-ci
now carries the reusable checks as pinned dependencies, so the per-tool silos no longer serve reuse
either.

## Decision

**The repository's Python tooling is one uv-locked virtual project at the root**: a
`pyproject.toml` with `[tool.uv] package = false`, and its `uv.lock`. pre-commit, the Sphinx stack and
check-reqs from wise-ci are dependencies of it. `docs/site/` keeps its npm manifest for the API
explorer; this record decides the Python half only.

**The project has one `[dependency-groups] dev`.** That is the format wise-ci documents for
consuming its checks, and the one the organization's Python standard and the wise-ci migration add
to.

**The environment is provisioned on use.** A recipe runs a tool through `uv run --locked`, which
builds the root `.venv/` on first use and fails if the lock is out of date. CI syncs it explicitly
with `uv sync --locked`, once per job that runs Python tooling. No install recipe exists. mise
supplies Python and uv.

**The layout is recorded here and not gated.** The assertion that the repository root holds no
manifest is deleted, and nothing replaces it. A new manifest below the root shows up in review.

## Alternatives considered

- **Keep the per-tool silos.** Their stated reason, removal as a unit, does not hold today, and they
  cost three environments, three installers and two unlocked dependency sets. Rejected, and it would
  still leave the repository without the root `pyproject.toml` the organization's Python standard
  reads.
- **A root `pyproject.toml` for the standard only, keeping the three silos.** It meets the standard
  but leaves the unlocked environments and the cross-silo imports where they are, and leaves
  wise-ci's dependencies pinned in two locks. Rejected.
- **One dependency group per CI job.** Structure for an install-time saving nobody has measured, and
  a second place to decide where a new tool goes. Rejected.
- **An install recipe that wraps `uv sync`.** `uv run --locked` already provisions the environment on
  first use, so a recipe would wrap what the invocation does. Rejected.
- **A gate that allows only the root manifest.** A guard for a regression nobody has seen, which
  would have to be edited whenever a legitimate manifest arrives. Rejected.

## Consequences

- **A Python tool is added or removed in one place**, one line in the root `pyproject.toml`, and
  `uv.lock` records the resolution for every job.
- **A tool is run through `uv run --locked`.** Under bare `python3` a script that imports any
  non-standard-library package fails at once; under `uv run` it can also import a transitive
  dependency the root project does not declare, so review is the control for the library rule.
- **Not every dependency sits under a lockfile manager yet.** A tool pinned inline, outside the root
  project, is still outside this decision; moving it in is a later change.
- **Nothing gates the layout.** A manifest below the root, or a tool installed or run other
  than through the root project (`uv run --locked`, or `uv sync --locked` in CI), is caught by review: the checklist question *Tooling environment* in
  [`../../CONTRIBUTING.md`](../../CONTRIBUTING.md) carries it.
