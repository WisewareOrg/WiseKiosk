# 0012 — A module is a need: module requirements live in the same tree, one `SYS` per module

**Status:** accepted
**Decided:** 2026-12-17 (rev 3: the module's requirements carry its upstream, configuration bounds,
cadence, what it shows and its host-cost limits, not its request pattern or payload shape; #709
Crafting's photo swap stalls the Pi Zero W panel, PR #713). First decided 2026-07-26 (`SRS` pass of
the tree rebuild #69).
**Rev:** 4

## Revisions

- **rev 4** — 2026-12-20 — the no-restated-universal rule is carried by the module contract a review
  reads, rather than by the deleted repository review checklist; what was chosen is unchanged, so
  the `Decided` date does not move (#751 delete this repository's CONTRIBUTING.md).
- **rev 3** — 2026-12-17 — a module's `SRS` items carry its upstream, its configuration bounds, its
  cadence, what it shows, and the limits on what it may cost the hosts it runs on; a host-cost item
  links `SYS007`<!-- The declared minimum host, and staying within it -->; the pattern its request parameters must match and its payload shape leave module
  requirements for framework `SRS012`<!-- Request parameters validated against known-good per-source constraints -->, the boundary schema and the module contract; crafting conforms
  in this change, the other modules on their own ticket; confinement inside one module's reply stays
  per module, recorded here (#709 Crafting's photo swap stalls the Pi Zero W panel).
- **rev 2** — 2026-08-13 — the Context opened on a count of the need tier that the tree contradicted,
  and on which the framework-shaped observation rested. Replaced by the observation itself, which is
  what the decision argues from; nothing else changes (#145 prose pass).
- **rev 1** — 2026-08-05 — revision tracking begins; text as merged (#118 ADR revisions).

## Context

The need tier was **framework-shaped throughout** — failure legibility, the published artifact, the
gate regime, the internal contract — and nothing in it said what the kiosk is *for*. The product's
value reached the tree only as the framework that carries it.

That left module-specific obligations with no home. The `SRS` pass repeatedly routed content "to that
module's work" — the triage rule for an item whose content is one instance — against a destination
that does not exist. [`../contracts/module-contract.md`](../contracts/module-contract.md) defines what
a module must *supply* to plug in: six parts, a dependency direction, eight steps to add one. Nothing
states what a module must *do*.

The absence also distorted the framework tree. Items stating one module's upstream behaviour sat
among items obliging every module, and the pass could not distinguish a universal from an instance by
position.

The crafting module's rework (#709) showed two more things rev 2 got wrong.
- Rev 2 named, among what a module's `SRS` items carry, "the pattern its parameters must match" and
  "its payload shape". The items stating them were rewritten each time the interface changed, from one
  list request to one request per card and from a size to a width and a height, and none of those
  rewrites changed what a viewer or a deployer needs. An item that changes whenever the design does
  records the design; ISO/IEC/IEEE 29148:2018 § 5.2.5 asks a requirement to be *implementation free*.
- Rev 2 named nothing about what a module may cost its host. Crafting's photos reached the Pi Zero W
  display at up to ten times the pixels drawn and as a megabyte of lossless image, and the panel
  stalled on every photo turn. Every check in the tree passed on the head that stalled: the framework's
  host item obliges only the frontend's own updates, and the rest was left to the appliance's device
  gate in another repository. A bound read by the device gate alone fails after the code has merged.

## Decision

**A module is a need.** Each module gets one `SYS` item stating its user-facing want, decomposed by
`SRS` items carrying only what is specific to that module — its upstream, its configuration bounds,
its cadence, what it shows, and the limits on what it may cost the hosts it runs on. It lives in the
same tree as the framework needs, under the same prefixes and the same gate.

**A module's host-cost limits are module requirements.** What a module may cost the hosts it runs on,
in pixels, bytes, time, memory or requests, is derived from the minimum hosts the system declares
(`SYS007`<!-- The declared minimum host, and staying within it -->; the README's minimum specs) and
carried down to the module that must meet it, so the module's own checks fail before the device does.
- The item states the limit, not a figure the design picks to meet it. An encoding quality, one
  request at a time, a deadline per request: each is the design's, recorded in the module contract's
  record for that module, because another design meets the same limit with another figure and nobody's
  need goes unmet.
- The figures a check reads against (a byte ceiling, a tolerance) are the check's.
- Where a limit can be read only on the device, such as frame time on a Pi Zero-class host, the item's
  verification justification says so, and the tree checks each cause the limit depends on instead (the
  size and bytes a display host is brought, the display's own requests while the module's are out, the
  module's memory across reads).

**Where a module's items link.** Every item discharges a clause of its parent that one can quote.
- A module's upstream, cadence, configuration and what-it-shows items link its module need, whose text
  names its source and its interval. Upstream items there serve `SYS004`<!-- Upstream data reaches the display only through the backend -->'s
  "shall bound how many it makes" for that module; this ADR is where that is recorded, so they carry no
  second link.
- A module's host-cost item links `SYS007`<!-- The declared minimum host, and staying within it -->, whose first clause ("shall run on the hosts it declares as
  its minimum") `SRS021`<!-- Frontend runs on a Pi Zero-class browser host --> reads as time on the
  host, and whose second ("shall go on running there without degrading")
  `SRS022`<!-- A bounded running footprint --> reads as growth. No module need names a host or a cost:
  a display is capable of showing a module whether or not that module stalls it.
- A host-cost item that also states what the viewer is shown, such as a photo brought at its box's
  size with no visible loss, links its module need as well, each clause traced by hand as
  [`../requirements/README.md`](../requirements/README.md) asks of an item spanning parents.
- A host-cost item names its module, so its subject is plain under a framework need.

**A module's request pattern and payload shape are not module requirements.** They are the interface
between a module's page and its route.
- Another design meets the same need with other parameters or another payload, and nobody's need goes
  unmet.
- Validating a request against the pattern its source declares is
  `SRS012`<!-- Request parameters validated against known-good per-source constraints -->'s, for every
  module.
- The pattern is declared in the module's boundary-schema fragment and applied by its route (the
  module contract, parts 5 and 6). Its reason is recorded in the module contract's record for that
  module.
- A module's check that its route applies its pattern is a `TST` under `SRS012`<!-- Request parameters validated against known-good per-source constraints -->.
- What a viewer must be shown stays a module requirement, stated as shown, not as carried across the
  boundary.

**A module's configuration bounds are module requirements.** What a deployer may set, and within what
bounds, is product-facing: it is what a deployment may ask of the display. A request bound that
follows from a configuration bound is the pattern's, not the requirement's.

**Framework universals are not restated per module.** Secret delivery, caching, request rejection
and failure rendering are already obliged for every module by framework items. A module need
decomposes into what is true of that module and nothing else. The decomposition list above is
bounded by this: an earlier draft named *parameters* and *failure states*, which are
`SRS012`<!-- Request parameters validated against known-good per-source constraints --> and
`SRS001`<!-- A failed module shows why, and only that module --> — a module author following it
literally would have written both twice. A host-cost limit true of one module only is that module's;
the module contract's promotion rule lifts it to a framework item under `SYS007`<!-- The declared minimum host, and staying within it --> when a second module
needs the same sentence.

No gate can decide this. Doorstop cannot see that a module need restates
`SYS001`<!-- Failure is legible and proportionate -->, so the rule is carried where every other
unmachineable obligation in this project is carried: in the document owning its topic, the
[module contract](../contracts/module-contract.md), which a review of a module requirement reads.
An authoring rule with no activation path is the dead letter
[ADR 0011 rev 3](0011-requirement-or-convention.md) deletes items for being.

**There is no generic module need.** *"The system shall provide a set of configurable, enablable
modules"* would be a hat over its own children — the enumerates-its-own-children tell. Its
configurability half is already carried: a deployment is parameterised from outside the image, and
every configured module renders whole.

## Alternatives considered

**A separate Doorstop document per module, or one shared `MOD` document.** Rejected: it buys churn
isolation and costs a second document configuration, a second place the gate must reach, and a seam
between two trees that must then be kept consistent by hand. Owner: *"adding more doorstop artifacts
to me just feels cluttered because then you have to add more tooling."*

**One generic module need, with each module as a single `SRS` beneath it.** Rejected twice over. The
generic need is a hat, and a module is not one obligation — upstream, configuration, cadence, what it
shows and failure states compressed into one item is a list wearing a `shall`, which is the defect
this pass spent its length removing.

**Modules outside the requirements tree entirely, specified by the module contract and per-module
prose.** Rejected: a module's obligations are obligations on the running software — what it fetches,
what it renders, how it fails — which is exactly what
[ADR 0011 rev 3](0011-requirement-or-convention.md) puts in the tree. Leaving them to prose would place
product behaviour outside the traceability claim [ADR 0005 rev 6](0005-traceability-gating.md) makes over
the product. Repository conventions leave the tree under that same rule; module behaviour is not one
of them.

**Keep rev 2: the request pattern and the payload shape as module `SRS` items** (rev 3). Rejected.
They are the interface the design chose. Their items churned with every interface change and obliged
nothing a viewer or deployer needs that a want-level item does not. The `SRS012`<!-- Request parameters validated against known-good per-source constraints --> overlap rev 2 called
legitimate is the framework's obligation, restated per module.

**Take configuration bounds out as well** (rev 3). Rejected: configuration bounds are product-facing
needs. A deployer sets them, and they bound what a deployment may ask of the display.

**State each module's pattern as a clause of `SRS012`<!-- Request parameters validated against known-good per-source constraints -->** (rev 3). Rejected: a framework item naming
modules is the universal-beside-instance defect this ADR exists to end.

**Leave a module's host cost to the framework's host items and the appliance's device gate** (rev 3).
Rejected: a performance need is still a need, and leaving one unstated lets a defect reach the device
unchecked. The framework's host item obliges the frontend's own updates and
nothing a module's backend does; the device gate runs in another repository after merge; and the
crafting head that stalled the panel passed every check in this tree.

**State a module's host-cost rules as items: one request at a time, a fixed encoding** (rev 3).
Rejected: each such rule is a mechanism of one need, the host's hardware limit. An
item stating a rule is rewritten whenever the design meets the limit another way; the limit is the
want.

**One framework host-cost item under `SYS007`<!-- The declared minimum host, and staying within it --> for every module** (rev 3). Rejected until a second module needs it: only
crafting does work heavy enough to state such a limit, and a framework item with one subject is a
module item in the wrong place. The promotion rule lifts it when a second module needs it.

**Promote confinement of a failure inside one module's reply to a framework item under
`SYS001`<!-- Failure is legible and proportionate -->** (rev 3), once park-wait-times
(`SRS067`<!-- The park-wait-times module confines a failure to the part of its own response the failure touches -->)
and crafting
(`SRS081`<!-- The crafting module shows every place whose project the backend answers within the time the framework gives one read, whatever happens to its other places -->)
both needed it. Rejected: each module defines its own unit of acceptable failure, a part of the park
response or a crafting place, so the sentence is stated where that unit is.

**Host-cost items under the module need alone** (rev 3). Rejected: the module need holds no clause
they discharge, so the link would be a trace the gate cannot see is false.

**A second link from every upstream item to `SYS004`<!-- Upstream data reaches the display only through the backend -->** (rev 3). Rejected: the module need already
names its source and interval, so those items decompose from it; a second link on every module's
upstream items changes the whole tree to record what one sentence here records.

**Bring every module into line in the change that revises this ADR** (rev 3). Rejected for scope:
crafting conforms in this change, and the other modules' items are named below and go to their own
ticket.

## Consequences

**The tree grows with content, bounded by the module roster.** Adding a module adds a need and its
decomposition. That is the work, recorded where work is recorded — [ADR 0005 rev 6](0005-traceability-gating.md)
already treats the tree as the backlog, so a module's unwritten items are its scope rather than an
omission. The count is not open-ended: the roster is a product decision stated in
[`../../README.md`](../../README.md), so the need tier is the framework needs plus one per module on
it, and a need for a module nobody decided to ship has nothing authorising it.

**The first needs that state product value.** A module need is the first item in the tree a
non-technical reader can validate the product against, which is what the need tier is for.

**Until one lands, nothing in the tree says the display shows anything.** The framework needs are
satisfied by a build that fetches correctly, proxies correctly, fails legibly and renders empty
regions — `SYS002`'s<!-- The display's rendering keeps nothing from a viewer --> obligation is on what the
rendering does to the content it is given, and a page given none keeps none from anybody. That is
scope rather than omission, and the shape
is deliberate: what a module shows differs per module, so it is stated per module, while a module's
*failure* state looks the same whatever module owns it and is therefore a framework universal
(`SRS001`<!-- A failed module shows why, and only that module -->). Adding a framework requirement
that modules display their data would be the generic hat rejected above.

**A module's host-cost items sit under a need that is not yet baselined** (rev 3). `SYS007`<!-- The declared minimum host, and staying within it --> is
`status: proposed`, as it is above `SRS021`<!-- Frontend runs on a Pi Zero-class browser host --> and `SRS022`<!-- A bounded running footprint -->. Baselining it is its own decision.

**Frame time on the declared display host is read on the device** (rev 3): an emulated or
throttled clock is not the device's. A module's host-cost item states the limit, its in-tree checks read its causes, and its
justification names the device as the only reader of the time itself. No throttled render harness is
built for it.

**A module's request validation is checked under `SRS012`<!-- Request parameters validated against known-good per-source constraints -->** (rev 3).
- `SRS012`'s<!-- Request parameters validated against known-good per-source constraints --> own verification item,
  `TST026`<!-- Pending: parameter-validation rejection test -->, is a pending sweep over every
  registered source and has never been activated.
- Until it is, each module's check of its route's pattern is a `TST` under `SRS012`<!-- Request parameters validated against known-good per-source constraints -->, as the crafting
  module's is.
- Activating the sweep may subsume them. That is its own ticket.

**The pattern, the payload and the design's figures are recorded where the interface is.** Their
shape is the boundary schema's ([ADR 0008 rev 9](0008-boundary-contract-openapi-codegen.md)). Their
reasons, such as why a bound has no upper limit or why a photo is encoded at a given quality, go in the
module contract's record for that module. A request bound that follows a configuration bound says so
there.

**Only the crafting module conforms at rev 3.** Weather's location constraint and its payload, and
park-wait-times' payload, are still stated as module `SRS` items. Their ticket removes them, moves
their request-validation checks under `SRS012`<!-- Request parameters validated against known-good per-source constraints -->, re-homes each payload check on the item stating what
the viewer is shown or keeps it as a design test, and judges whether each module has a host-cost limit
to state.

**The extensibility need stays dissolved.** *"A display module shall be addable and removable as a
self-contained unit, without change to shared framework code"* was dissolved by this pass because its
children were architecture. Module needs do not revive it: each states its own want rather than a
claim about how modules attach.

**The authoring process is not defined here.** What a module need must state, how its decomposition
is bounded, and which parts of the test architecture guide it are a procedure, filed separately.

**It reverses an answer given a day earlier.** Module-specific content was previously routed to the
module's own implementation ticket, on the stated ground that module design decisions belong there.
That ruling and this one answer the same question, and this one governs: a decision recorded only in
an implementation ticket is not in the specification, which is the condition this ADR exists to end.

**Reopen premise.** Revisit if module needs begin restating each other — three modules producing three
near-identical decompositions means the shared part is a framework obligation that was missed, not a
module one, and the repair is to lift it rather than to re-tier. Revisit rev 3's exclusion if a
module's request pattern turns out to be something a deployer or viewer needs, not a choice of the
interface; the repair then is a want-level item stating that need, not the pattern. Revisit rev 3's
host-cost placement when a second module needs the same host-cost sentence (it becomes a framework
item under `SYS007`<!-- The declared minimum host, and staying within it -->), or if a module need comes to state a host its module runs on. Revisit rev 3's confinement placement
when a third module needs the confinement sentence.
