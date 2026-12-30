# Documentation site (Sphinx + MyST + sphinx-needs)

Renders this repository's documentation: the prose files under `docs/` unchanged (no frontmatter, no
in-source directives — see [ADR 0004 rev 3](../decisions/0004-docs-site-sphinx-needs.md)), the repo-root
files (`README.md`, `SECURITY.md`) via thin include shims, and a
generated, click-through view of the Doorstop requirements tree
([`../requirements/`](../requirements/README.md),
[ADR 0002 rev 5](../decisions/0002-requirements-management-doorstop.md)).

**Dev-only**: its Python packages are pinned in the root `pyproject.toml`, and its npm packages in the
`package.json` in this directory; nothing depends on it at app build or runtime.
Doorstop is the canonical requirements source and gate — this silo only renders it.

## Layout

```
docs/site/
  conf.py                Sphinx configuration (srcdir is docs/, confdir is here)
  index.md               root toctree shim: an {include} of ../../README.md plus the site's toctrees
  security.md             {include} shim for ../../SECURITY.md
  traceability.md         hand-authored needtable / matrix views
  doorstop_to_needs.py    thin, presentation-free transform: Doorstop YAML -> sphinx-needs MyST
  _static/needs-furo.css  maps sphinx-needs' colors onto furo's light/dark theme variables
  generated/              build-time output — regenerated on every build, gitignored
    requirements/items/   one page per requirement item — the definition every id link resolves to
    requirements/{sys,srs,tst}.md  one sheet per document, pulling its items together via needextract
  tsconfig.json           the TypeScript options the dev server's files are checked under, those of the frontend's
  vite.config.ts          the dev server's configuration (`just docs-serve`)
  vite-plugin-docs-site.ts  the dev server's plugin serving the built site; its tests are `vite-plugin-docs-site.test.ts`, run by vitest from this directory
  _build/                 built HTML, gitignored
```

`index.md` and `security.md` are the only structural concession Sphinx demands
(ADR 0004 rev 3): each is a pure `{include}` of its repo-root counterpart, using MyST's `relative-docs`
option to rewrite that file's root-relative links (e.g. `docs/ARCHITECTURE.md`) to resolve from
inside the silo. The included file's own top heading becomes the page title — no hand-written prose
duplicates it.

The repo-root `CLAUDE.md` has no shim and is not part of the site: a link to it resolves in the
repository, not in the built site.

## Building

Requires the pinned Python packages ([`../../pyproject.toml`](../../pyproject.toml)), which
`uv run --locked` provisions on first use, and the npm packages, installed once from the repo root:

```sh
just site-install    # swagger-ui-dist, vite and vitest, locked
just site-build      # regenerate generated/, then build the site with -W
just check-site      # the CI gate: just site-build, part of `just verify`
```

`just check-site` runs `just site-build`, the recipe CI runs; what it asserts, and does not, is
[`../CI.md`](../CI.md) § Documentation integrity's.

## Adding a document to the nav

Because `-W` fails on an orphaned page, **a new doc file must be reachable from a toctree in
[`index.md`](index.md)**, or `check-site` fails. The `Project` toctree globs `../*`, which matches
only the **direct children** of `docs/` — a doc in a **new subdirectory** (as `docs/contracts/` was
in the #38 round) is not caught and needs its own toctree entry, mirroring the per-area blocks
already there (`Decisions`, `Architecture model`, `Requirements & traceability`). ADR pages are the
one exception: they nest automatically via the `conf.py` `source-read` hook (see below), so a new
ADR needs no nav edit.

## The Doorstop -> sphinx-needs transform

[`doorstop_to_needs.py`](doorstop_to_needs.py) reads the YAML items under
[`../requirements/{sys,srs,tst}/`](../requirements/README.md) with plain PyYAML, so it depends on
the item format rather than on Doorstop's API. For each item it writes one page
under `generated/requirements/items/` holding a single `{sys}`/`{srs}`/`{tst}` sphinx-needs directive: id and
title and text carried across verbatim, parent links from Doorstop's `links`, status from `active`.
That item page is the definition every `id` link in the site resolves to, so a link's target always
shows the requirement with both its parent and child links. Each document also gets one sheet page
(`sys.md`/`srs.md`/`tst.md`) that pulls its type's items together with a `needextract` filter and
reaches them via a glob toctree — structure, not presentation, so the ADR 0004 rev 3 thin-transform
boundary holds.

The transform is deliberately presentation-free otherwise — no styling, no reordering beyond a
stable sort by id. The traceability *views* — `needtable`s, the full matrix — are hand-authored in
[`traceability.md`](traceability.md), which is legitimate silo content distinct from the transform.

The ADR pages nest under [`../decisions/README.md`](../decisions/README.md) in the nav via a
`source-read` hook in [`conf.py`](conf.py) that appends a hidden glob toctree to that one document
in memory at build time — the canonical file stays byte-identical, and a new ADR appears in the nav
with no edit anywhere.

`generated/` is regenerated by every `site-build`/`check-site` run; it is gitignored and never
hand-edited.

## Deployment

A separate workflow, [`../../.github/workflows/pages.yml`](../../.github/workflows/pages.yml), builds
this site and deploys it to GitHub Pages on push to `main`. Its privilege is [ADR 0004 rev 3](../decisions/0004-docs-site-sphinx-needs.md)'s and
[`../CI.md`](../CI.md) § Action pins and workflow privilege's.

No document in this repository references the deployed site's URL.

## What this silo deliberately does not do

- **What is deliberately unbuilt** (versioned docs, PDF export, theming beyond a stock theme) is
  [ADR 0004 rev 3](../decisions/0004-docs-site-sphinx-needs.md)'s.
- **No `needflow` link graph** — see the note in [`traceability.md`](traceability.md).
