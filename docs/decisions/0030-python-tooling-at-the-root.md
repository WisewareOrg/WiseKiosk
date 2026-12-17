# 0030 — Hold the repository's Python tooling in one uv-locked project at the root

**Status:** accepted
**Decided:** 2026-12-05 (the layout ruled 2026-12-02 at #613 root Python tooling project)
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
floor, wise-ci's `check-python-floor`, requires a `pyproject.toml` at the repository root where
Python is tracked, which the gate forbids.

## Decision

**The repository's Python tooling is one uv-locked virtual project at the root**: a
`pyproject.toml` with `[tool.uv] package = false`, and its `uv.lock`. pre-commit, the Sphinx stack,
check-reqs from wise-ci and doorstop are dependencies of it. doorstop is declared because repository
scripts import it directly; its version is the one check-reqs pins. `docs/site/` keeps its npm
manifest for the API explorer; this record decides the Python half only.

**The project has one `[dependency-groups] dev`.** That is the format wise-ci documents for
consuming its checks.

**The environment is provisioned on use.** A recipe runs a tool the project declares, or a script
that imports a declared library, through `uv run --locked`, which builds the root `.venv/` on first
use and fails if the lock is out of date. CI syncs it explicitly with `uv sync --locked`, once per
job that runs Python tooling. No install recipe exists. A script that imports only the standard
library runs under `python3`. mise supplies Python and uv.

**The layout is recorded here and not gated.** The assertion that the repository root holds no
manifest is deleted, and nothing replaces it. A new manifest below the root shows up in review.

## Alternatives considered

- **Keep the per-tool silos.** Their stated reason, removal as a unit, does not hold, and they
  cost three environments, three installers and two unlocked dependency sets. Rejected, and it would
  still leave the repository without the root `pyproject.toml` the organization's Python floor
  requires.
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

- **It replaces the passages that placed the tooling in per-directory environments**: where
  [ADR 0002 rev 4](0002-requirements-management-doorstop.md) pins Doorstop,
  [ADR 0004 rev 2](0004-docs-site-sphinx-needs.md)'s siloed site toolchain, and the install step
  [ADR 0006 rev 6](0006-process-gates.md) gave the local hooks, each corrected in place. The layout
  argued from the silo rule, so [ADR 0021 rev 5](0021-repository-layout.md) drops it as a premise.
- **A Python tool is added or removed in one place**, one line in the root `pyproject.toml`, and
  `uv.lock` records the resolution for every job.
- **A script that imports a declared library is run through `uv run --locked`.** Under bare
  `python3` it fails at once; under `uv run` it can also import a transitive
  dependency the root project does not declare, so review is the control for the library rule.
- **Not every dependency sits under a lockfile manager.** A tool pinned inline, outside the root
  project, is outside this decision.
- **Nothing gates the layout.** A departure from it is caught by review: the checklist question
  *Tooling environment* in [`../../CONTRIBUTING.md`](../../CONTRIBUTING.md) asks it.
