# Documentation index

Every fact about WiseKiosk has exactly one canonical home: a document that guarantees it. Every other
document may cite or summarize that fact, but never restates it as independent content. This table is
that referenceable definition, and [`CI.md`](CI.md)'s documentation-integrity gates hold it to that: every tracked document is claimed by a row unless it sits under a top-level
dot-directory ([ADR 0014 rev 4](decisions/0014-documentation-index-claims-documents.md)).

Three homes cannot be rows, because a row names a tracked Markdown document: the process rules every
WisewareOrg repository follows are
[`PROCESS.md`](https://github.com/WisewareOrg/.github/blob/main/PROCESS.md)'s, the boundary contract is
[`boundary/openapi.yaml`](../boundary/openapi.yaml), and the configuration interface and its reference is
[`frontend/src/config/schema.json`](../frontend/src/config/schema.json). The dot-directory exemption
decides only what the claim check reads: a file under `.claude/` or `.github/` still restates no fact
another home holds.

The scope is facts *about WiseKiosk*. How a particular piece of code works is a fact about that code,
not about the product — it has no home in this table and belongs beside the code it explains.
An agent's tooling is a fact about whoever holds the tools, so **no document here names one**: not a
skill, vendored or global, and not the command that invokes it. A document that reaches for one is
describing its own author rather than the product, and states the obligation the tool carries instead.
Rationale is the part that may not live in a source artifact, and review is where that is caught.

| Document | Guarantees | Excludes |
|---|---|---|
| [`../README.md`](../README.md) | The product definition and orientation: what WiseKiosk is, the module roster, who operates it and why that constraint outranks the others, the minimum specs, how to set up a clone and run the checks, and the entry point to every other document. Cites the SYS items that make each claim normative | A testable "shall" obligation (the requirements tree); a decision's rejected alternative (an ADR); as-built structure (`ARCHITECTURE.md`) |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | The as-built structural description of the system, and the diagrams generated from the architecture model | What a component must *do*, built or not (the requirements tree); decision rationale with a rejected alternative (an ADR); an element's own responsibility statement, which the prose here names a box without restating (the model source) |
| [`architecture/`](architecture/README.md) | The LikeC4 source model the `ARCHITECTURE.md` diagrams are generated from, and how its dev-only silo is laid out | The as-built prose description of the system (`ARCHITECTURE.md`); why LikeC4 rather than another notation (an ADR) |
| [`TESTING.md`](TESTING.md) | The test architecture — tiers, standing obligations, coverage stance, review cadence — written as a specification, and the rationale for those choices | Individual test implementations; per-requirement traceability (the requirements tree); a test-strategy decision with a rejected alternative (an ADR) |
| [`CI.md`](CI.md) | **Every check on the repository**: what CI provides, what blocks a merge, what each gate is allowed to let through, and the reasoning for each stance. The canonical home for a repository-facing check WiseKiosk authors — it constrains the repository, so no requirement states it; a wise-ci check's rules are its own documentation's, or the PROCESS.md requirement it names | An obligation on the running software (the requirements tree); an obligation a machine cannot decide (the document owning its topic); which tier a test belongs to (`TESTING.md`) |
| [`decisions/`](decisions/README.md) | A decision with a rejected alternative, carried as a versioned document: merged text is revisable, each correction is a rev, and every citation of one pins the rev it read | A decision with no real alternative considered (belongs in a commit message); an obligation on the running software (the requirements tree) |
| [`requirements/`](requirements/README.md) | **The specification.** Every testable "shall" obligation the system is built against; SYS→SRS→TST traceability; verification-reference gating (Doorstop); each item's own `rationale` for why that obligation exists | Product orientation and prose rationale *narrative* (the documents above); presentation or browsing (the docs site) |
| [`DEPLOYMENT.md`](DEPLOYMENT.md) | **What a deployment must do** to reach a running kiosk and to move between published digests: the obligations on the documented bring-up procedure, the defaults the shipped recipe carries, why the image declares a health signal and what reads it, and the position on configuration compatibility across an upgrade. The canonical home for an obligation on what ships beside the image rather than on the kiosk itself. What an operator receives is summarized here from the set `CI.md` states | An obligation on the running software (the requirements tree); the check that decides any of these, and the set a release publishes (`CI.md`); a decision with a rejected alternative (an ADR) |
| [`contracts/module-contract.md`](contracts/module-contract.md) | The canonical, self-contained statement of a contract an author follows by hand: what its parts are, how a module's need and its decomposition are authored, the module-side obligation on the architecture model, how a module is tracked as a three-phase epic, what adding one involves, and the shapes it does not fit — the six-part module contract | A testable "shall" obligation (the requirements tree); the per-module test obligations (`TESTING.md`); a decision with a rejected alternative (an ADR) |
| [`contracts/display-styling-contract.md`](contracts/display-styling-contract.md) | The display styling contract an author follows by hand: the region frame's usage, the grouping vocabulary, the type and spacing scales, the typeface, how shared tokens are delivered, and the two calibrated bounds the design is written against — the type-size floor and the emission ceiling | The configuration schema's region roster ([ADR 0025 rev 4](decisions/0025-display-region-roster.md)); a testable "shall" obligation (the requirements tree); the demonstrations, the calibration derivation, and the design viewing distance behind those bounds (`design/display-design-study.md`) |
| [`design/display-design-study.md`](design/display-design-study.md) | The visual design study behind the display's mirror and legibility properties: the in-situ demonstrations, the calibration derivation the two display bounds are chosen from, and the design viewing distance they were calibrated at. A study, not a specification — it cites the obligations it informs rather than restating them | A testable "shall" obligation (the requirements tree); the design language an author follows and the operative bound values (`contracts/display-styling-contract.md`); a decision's rejected alternative (an ADR) |
| [`../frontend/src/modules/clock/README.md`](../frontend/src/modules/clock/README.md) | The clock module's UI design spec: how the time and date compose on the display — the type step per element, the peer composition, the grouping, and the module's one look — with a reference render, each choice citing the requirement it realises | A testable "shall" obligation (the requirements tree); the shared design language (`contracts/display-styling-contract.md`); the component and its behaviour (the module source) |
| [`../frontend/src/modules/weather/README.md`](../frontend/src/modules/weather/README.md) | The weather module's UI design spec: how the present, hourly and daily readings compose on the display — the type steps, the toggling curve and card treatments, the grouping and states — with a reference render, each choice citing the requirement it realises | A testable "shall" obligation (the requirements tree); the shared design language (`contracts/display-styling-contract.md`); the component and its behaviour (the module source) |
| [`../frontend/src/modules/park_wait_times/README.md`](../frontend/src/modules/park_wait_times/README.md) | The theme-park wait-times module's UI design spec: how the per-park cards compose on the display — the icon-and-name header, the three-ride leaderboard, the rotating "more waits" pair and footer counter, the configured grid, and states — with a reference render, each choice citing the requirement it realises | A testable "shall" obligation (the requirements tree); the shared design language (`contracts/display-styling-contract.md`); the component and its behaviour (the module source) |
| [`../frontend/src/modules/crafting/README.md`](../frontend/src/modules/crafting/README.md) | The crafting module's UI design spec: how the one project card composes on the display — the scrolling title header, the full-colour photograph, the rotation bar, the card in each region shape, the failed-feed card, and states — with a reference render, each choice citing the requirement it realises | A testable "shall" obligation (the requirements tree); the shared design language (`contracts/display-styling-contract.md`); the component and its behaviour (the module source) |
| [`../frontend/src/modules/camping/README.md`](../frontend/src/modules/camping/README.md) | The camping module's UI design spec: how the one campground card composes on the display — the two-line header naming the campground and its park, the photo turn, the text turn carrying both descriptions, the rotation bar, the card in each region shape, the turn floor, the closed card, and states — with a reference render, each choice citing the requirement it realises | A testable "shall" obligation (the requirements tree); the shared design language (`contracts/display-styling-contract.md`); the component and its behaviour (the module source) |
| [`site/`](site/README.md) | A browsable, click-through presentation of the documents above, plus traceability views (needtables, matrices) | Being a source of truth — a generated view only, never original content |
| [`api-explorer.md`](api-explorer.md) | An interactive, browsable rendering (Swagger UI) of `boundary/openapi.yaml`'s routes, request and response shapes | The schema itself (`boundary/openapi.yaml`, [ADR 0008 rev 9](decisions/0008-boundary-contract-openapi-codegen.md)); a testable obligation (the requirements tree); the decision to use Swagger UI and its rejected alternatives (an ADR) |
| [`architecture/explorer.md`](architecture/explorer.md) | The full interactive rendering (`likec4 codegen webcomponent`) of the architecture model, embedded in this page | The model source and its `just arch-dev` live preview (`architecture/README.md`); the static diagrams (`ARCHITECTURE.md`); the decision to render it this way and its rejected alternatives (an ADR) |
| [`../scripts/`](../scripts/README.md) | The inputs the repository checks recorded there have been exercised against, in both directions — the defect each must catch, the legal input it must not reject, and the legal input it rejects anyway — and how to re-run a case, as one file per check under `cases/`. A check with no file has no record | What a check asserts, and why (`CI.md`); which tier a test belongs to (`TESTING.md`) |
| [`../SECURITY.md`](../SECURITY.md) | The threat model and how to report a vulnerability | Product or deployment truth (`../README.md`); the security obligations themselves (the requirements tree) |
| [`../CLAUDE.md`](../CLAUDE.md) | Working rules layered on top for an AI agent | Any fact about WiseKiosk (every document above); a testable obligation (the requirements tree) |

## Document set

[ISO/IEC/IEEE 15289:2019](https://www.iso.org/standard/74909.html) is cited as guidance only, as its
clause 4.1 d) allows for a single party's self-imposed tasks; no conformance is claimed. Its
information-item types sort the documents above, and where an item is held elsewhere a document includes
it in that standard's sense (3.1.11): the information, or a reference to it. The tailored-out list below
is this repository's own scoping, not a tailoring declaration under 15289 clause 5.2.

- **Description**: [`../README.md`](../README.md), [`ARCHITECTURE.md`](ARCHITECTURE.md),
  [`architecture/`](architecture/README.md), [`architecture/explorer.md`](architecture/explorer.md),
  [`api-explorer.md`](api-explorer.md), [`contracts/module-contract.md`](contracts/module-contract.md),
  [`contracts/display-styling-contract.md`](contracts/display-styling-contract.md), and the module READMEs
  ([`clock`](../frontend/src/modules/clock/README.md), [`weather`](../frontend/src/modules/weather/README.md),
  [`park_wait_times`](../frontend/src/modules/park_wait_times/README.md),
  [`crafting`](../frontend/src/modules/crafting/README.md), [`camping`](../frontend/src/modules/camping/README.md)).
- **Plan**: this index, [`TESTING.md`](TESTING.md), [`CI.md`](CI.md), [`DEPLOYMENT.md`](DEPLOYMENT.md),
  [`../SECURITY.md`](../SECURITY.md).
- **Specification**: [`requirements/`](requirements/README.md),
  [`boundary/openapi.yaml`](../boundary/openapi.yaml),
  [`frontend/src/config/schema.json`](../frontend/src/config/schema.json).
- **Procedure**: [`../README.md`](../README.md), [`DEPLOYMENT.md`](DEPLOYMENT.md),
  [`requirements/`](requirements/README.md), [`contracts/module-contract.md`](contracts/module-contract.md),
  [`../scripts/`](../scripts/README.md), and the tests each `TST` item references.
- **Report**: [`design/display-design-study.md`](design/display-design-study.md); on GitHub, the
  [workflow runs](https://github.com/WisewareOrg/WiseKiosk/actions) and the
  [releases](https://github.com/WisewareOrg/WiseKiosk/releases).
- **Request**: on GitHub, the [issues](https://github.com/WisewareOrg/WiseKiosk/issues) and
  [pull requests](https://github.com/WisewareOrg/WiseKiosk/pulls).
- **Record**: [`decisions/`](decisions/README.md), the case files under [`../scripts/`](../scripts/README.md),
  [`../.vulnerability-exceptions.json`](../.vulnerability-exceptions.json).
- **Policy**, and with it the process description, quality management and process improvement:
  [WisewareOrg/.github](https://github.com/WisewareOrg/.github)'s
  [`PROCESS.md`](https://github.com/WisewareOrg/.github/blob/main/PROCESS.md) and
  [`CONTRIBUTING.md`](https://github.com/WisewareOrg/.github/blob/main/CONTRIBUTING.md).

[`site/`](site/README.md) is a view of the documents above and [`../CLAUDE.md`](../CLAUDE.md) holds an
agent's working rules, so neither is typed.

Tailored out:

- **Validation**, including acceptance: acceptance is the developer's own in-situ use, and there is no
  separate customer.
- **Risk management beyond security**: security risk is held in [`../SECURITY.md`](../SECURITY.md) and
  the vulnerability exception register; other risks are handled through the failure states the
  requirements oblige, not a register.
- **A project or development plan**: work is planned as issues and milestones
  ([ADR 0013 rev 6](decisions/0013-work-tracking-invariants.md)).
- **Service management** (service catalog, service level agreement, service report, continuity and
  availability, incident management, complaints, customer satisfaction, supplier management): no
  service is delivered; a deployment is something an operator assembles from what the project
  publishes ([`DEPLOYMENT.md`](DEPLOYMENT.md)).
- **Installation report**: installing is the operator's ([`DEPLOYMENT.md`](DEPLOYMENT.md)).
- **Capacity plan**: capacity is a requirement
  (SYS007<!-- The declared minimum host, and staying within it -->,
  SRS022<!-- A bounded running footprint -->).
- **Database design**: the backend holds no stored state
  (SRS009<!-- Every source reachable through the backend, statelessly -->,
  SRS029<!-- One instance, one configuration, nothing shared with another -->).
- **Acquisition and supply** (contract, proposal, request for proposal, acquisition plan): no agreement
  binds two parties.
- **Measurement**: no measurement process runs; the coverage bar is a check
  ([`CI.md`](CI.md) § *Unit-test coverage*).
- **Disposal**: retiring a deployment is the operator's, as its host is
  ([`../README.md`](../README.md)).
- **Training documentation and plan**: the operator's documentation is the set above.
