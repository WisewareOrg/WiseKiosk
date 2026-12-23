# WiseKiosk architecture model (LikeC4)

The checkable, versioned model of WiseKiosk's architecture. It is the **single source of truth** for
the diagrams in [`../ARCHITECTURE.md`](../ARCHITECTURE.md) and for the full interactive rendering
embedded in [`explorer.md`](explorer.md) — both are generated from this
model, never drawn by hand. Why LikeC4 and not D2/Mermaid/Structurizr/PlantUML: see
[ADR 0003 rev 5](../decisions/0003-architecture-as-code-likec4.md).

This tooling is **dev-only and kept here**: its `package.json`, lockfile, and `node_modules/` live
in this directory; nothing depends on it at app build or runtime.

## Layout

```
docs/architecture/
  package.json          pins `likec4`; dev-only
  package-lock.json     committed lockfile — `npm ci` installs exactly this
  model/
    wisekiosk.likec4    specification for both models + the logical one (elements, relationships)
    deployment.likec4   the deployment model (nodes, instances, artifacts)
    views.likec4        the views rendered to diagrams
  generated/            regenerated artifacts — DO NOT hand-edit (staleness-gated)
    index.mmd                 System Context view (Mermaid)
    containers.mmd            Container view (Mermaid)
    backendComponents.mmd     Backend Component view (Mermaid)
    frontendComponents.mmd    Frontend Component view (Mermaid)
    deployment.mmd            Deployment view (Mermaid)
  embed/                the interactive webcomponent bundle `likec4 codegen webcomponent`
                        produces — gitignored, rebuilt every `arch-export`; copied into the
                        docs site, embedded there, never committed
```

`generated/` is cleared before codegen and the staleness diff is taken after
`git add --intent-to-add`, for the reasons [`../CI.md`](../CI.md) § Documentation integrity gives.
**Commit `model/`, `generated/` and `../ARCHITECTURE.md` in one change**; either half alone fails.

## Editing the model

1. `just arch-install` the first time (runs `npm ci` here, installing the locked `likec4`).
2. Edit `model/*.likec4`.
3. From the repo root, run `just arch-export` — this **validates** the model, **regenerates** the
   artifacts in `generated/`, and rebuilds `embed/`, the interactive webcomponent
   bundle — gitignored, embedded in the docs site ([`explorer.md`](explorer.md)). Then run
   `just check`: its `arch` row regenerates the same artifacts, splices the diagrams into
   [`../ARCHITECTURE.md`](../ARCHITECTURE.md) and fails on any difference from `HEAD`; commit what it wrote.
4. Commit `model/`, `generated/`, and `../ARCHITECTURE.md` together. Never `embed/` — it is
   regenerated, never committed.

`just arch-dev` opens LikeC4's live preview (a local dev server, needs a browser, and reads `model/`
directly rather than `arch-export`'s output) — handy while authoring, and the most current view there
is, but it is **not** a gate.

## Validation and the staleness gate

Two properties are enforced, both browser-free and both run in CI:

- **The model is valid**, per [`CI.md`](../CI.md)'s documentation-integrity gate. It runs
  *first* in `arch-export` because `codegen` alone does **not** fail on a broken model — validation
  is the real gate.
- **The generated outputs are not stale**, per the same gate. the `arch` check of `wise-ci` (`just check`, part of `just verify`) regenerates
  everything, splices the diagrams into `ARCHITECTURE.md` and compares it with `HEAD`.

## Rendering (browser-free)

Diagrams are produced by `likec4 codegen mermaid`, browser-free
([ADR 0003 rev 5](../decisions/0003-architecture-as-code-likec4.md)). No JSON model snapshot is
committed ([ADR 0003 rev 5](../decisions/0003-architecture-as-code-likec4.md)); `likec4 export json` is
read on demand by the trace stage of the `arch` check of [`wise-ci`](https://github.com/WisewareOrg/wise-ci/tree/4bfd7577007fb574cfb88a498186b89bee06c7b8/wise_ci/arch). A second consumer follows
that shape, and validates the model first: `export json` exits zero on a model that does not parse
and emits a degraded document, so a consumer that skips validation reads a broken model as an empty
one.

GitHub cannot transclude an external `.mmd` file into Markdown, so [`../ARCHITECTURE.md`](../ARCHITECTURE.md)
carries an inline `mermaid` fence per diagram — **generated, not hand-maintained**: the `arch` check of [`wise-ci`](https://github.com/WisewareOrg/wise-ci/tree/4bfd7577007fb574cfb88a498186b89bee06c7b8/wise_ci/arch)
rewrites the region between each `arch-export:begin/end <file>` marker pair from the named artifact
in `generated/`. A hand edit inside a marker region is overwritten by the next export, and the
staleness gate reports it ([`../CI.md`](../CI.md#documentation-integrity) § Documentation integrity); the prose around the markers is
yours to edit.

## What the model holds, and when an element earns a place

The model holds the System Context, Container and Component levels — `component` children nest inside
a container, and each container has a `view of` it in `views.likec4` — and, separately from all three,
a deployment model of the hosts that run them, the processes on those hosts and the files placed
beside them ([ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md)). A
deployment node holds an `instanceOf` a container rather than a copy of it, so the two models name one
set of containers; a `deployment view` renders them.

**A relationship is declared once, at its true endpoints** ([ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md)).

**Two relationships sharing endpoints** merge in the computed view ([ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md)); a view asks for them separately:

```
include frontend -> backend with {
  multiple true
}
```

A coarse view asks the same way, naming the ancestor it already draws rather than a nested element,
which would gain it a box: the Context level splits the operator's supplies with
`include operator -> wisekiosk with { multiple true }`. **No view here gives a relationship a `title`
of its own** — the `title` at the head of each view names the diagram and is a different thing. Why
is [ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md)'s.

**Element and relationship bodies parse a tag only as their first entry**, before `technology`,
`icon` or `description`.

**What earns an element a place** — a context element, an upstream, a component, a module's half of a
container — is [ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md)'s.

**Source `link`s** wire the model to real code ([ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md); where the source sits is
[ADR 0021 rev 6](../decisions/0021-repository-layout.md)).

## Traceability: architecture → requirements

A LikeC4 **tag** is the architecture → requirements link; its tier and where it sits are
[ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md) § Where a tag sits's.

**A tag is applied where an accepted item obliges the thing it sits on** — so an element or edge no
accepted item obliges carries none, and one carrying coupled obligations carries all of them. What is
barred is stamping an element with everything it owes, which distinguishes nothing. An item obliging
every exchange an element has goes on the element rather than one of its edges.

**The binding rule** — every accepted, active `SYS` or `SRS` item binds somewhere, with no exemption
record — **and the premise that would reopen it are [ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md)'s.**

The `TST` tier is outside the rule ([ADR 0019 rev 8](../decisions/0019-boundary-at-what-deploys-and-tag-tier.md) § Every accepted item binds).

**The trace stage of `just check` resolves the two against each other in both directions** — every tag to an
accepted item, and every accepted, active obliging item to a tag. What each direction asserts, and
what it leaves to review, is [`../CI.md`](../CI.md) § Documentation integrity's.
