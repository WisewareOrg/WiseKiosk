---
name: arch-model
description: >-
  Change the WiseKiosk LikeC4 architecture model — add an element, apply or move a requirement tag —
  and land it with its generated artifacts. Carries where a tag is declared and applied, which level
  it answers to, the regenerate-and-commit-together rule, and why one gate reads HEAD rather than the
  working tree. Invoke when drawing something new in the model, when an accepted requirement needs a
  subject, or when the `arch` check of `wise-ci` fails.
---

# Change the architecture model

Sources: [`docs/architecture/model/`](../../../docs/architecture/model/) — `wisekiosk.likec4` (logical),
`deployment.likec4`, `views.likec4`. The boundary, what earns an element a place, and where a tag sits
are [ADR 0019 rev 8](../../../docs/decisions/0019-boundary-at-what-deploys-and-tag-tier.md)'s;
[`docs/architecture/README.md`](../../../docs/architecture/README.md) holds the declaring and editing
rules.

## Tags: two halves, both checked

**Declare** in the `specification { … }` block — every tag, or LikeC4 will not parse it, and a tag
declared and applied to nothing fails the gate.

**Apply** as the first entry of an element or relationship body
([`docs/architecture/README.md`](../../../docs/architecture/README.md) § What the model holds, and when
an element earns a place):

```likec4
    frontend = container 'Frontend' {
      #SYS002
      #SRS017
      technology 'Svelte 5, static single-page bundle'
```

A tag on a view is not read ([`docs/CI.md`](../../../docs/CI.md#documentation-integrity) § Documentation
integrity).

## Which subject

The tier a level answers to, and the coarser item an element may also carry, are in
[ADR 0019 rev 8](../../../docs/decisions/0019-boundary-at-what-deploys-and-tag-tier.md) § Where a tag sits.

Two rules do the real work, and neither gate can check either:

- **A tag sits where the item obliges the thing it sits on**; that both gates read green either way,
  and the review obligation that follows, are in
  [ADR 0019 rev 8](../../../docs/decisions/0019-boundary-at-what-deploys-and-tag-tier.md) § What no check sees.
- **Depth does not make the finer placement the right one**
  ([ADR 0019 rev 8](../../../docs/decisions/0019-boundary-at-what-deploys-and-tag-tier.md) § Where a tag sits).

Tags discriminate rather than inventory (same section).

## The `arch` check's trace stage reads both directions

What it asserts in each direction is in [`docs/CI.md`](../../../docs/CI.md#documentation-integrity) § Documentation integrity. The rule it enforces, including that the model grows rather than keeping
an exemption record, is in
[ADR 0019 rev 8](../../../docs/decisions/0019-boundary-at-what-deploys-and-tag-tier.md) § Every accepted item binds.

The consequence for sequencing: **the model lands in the same change as the status flip**, never
before or after. An accepted item nothing carries fails one direction; a tag on a `proposed` item
fails the other.

## Regenerate, and commit together

```sh
just check          # the `arch` row regenerates docs/architecture/generated/*.mmd and splices ARCHITECTURE.md
just arch-export     # regenerates generated/*.mmd and the embed bundle only
```

**The `arch` check diffs the regenerated artifacts against `HEAD`, not the working tree.** So the model,
the generated `.mmd` files and `docs/ARCHITECTURE.md` are committed **together**; a model edit sitting
uncommitted reads as stale however many times it is regenerated.

**Adding an element moves a diagram; adding or moving a tag moves nothing** — no tag renders. If a tag
change produced a diff, something else changed too.

Sweep the hand-written `ARCHITECTURE.md` prose the drawing falsifies, in the same change. That prose is
outside every gate, so nothing will tell you. A responsibility statement is the
model's, not `ARCHITECTURE.md`'s ([documentation index](../../../docs/README.md)).

An element gains a `link` to its source when that source exists — not before.

`just arch-install` if `docs/architecture/node_modules` is missing, for `just arch-export`; the `arch` row of
`just check` installs its own LikeC4 on first use and shells out to `likec4 validate` and `likec4 export json`.
