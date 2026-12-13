# 0030 — The crafting photo travels one project per request, inside the module route's JSON reply

**Status:** accepted
**Decided:** 2026-12-13 (#693 crafting photo path)
**Rev:** 1

## Revisions

- **rev 1** — 2026-12-13 — first written (#693 crafting photo path).

## Context

The page may reach no origin but its own backend (SRS010), so the backend must deliver the photo
bytes. What is open is the granularity: how many photos one boundary exchange carries.

The previous design carried every photo of the day in one reply. That design is what this record
replaces.

## Decision

Each `POST /api/crafting` asks for one slot of one craft and returns that project with its photo as a
`data:` URI in the JSON body. The page assembles a read from several such requests.

## Alternatives considered

1. **Every photo of the day in one reply** (the previous design).
   - A reply had to finish inside the page's one deadline, which forced a fill budget.
   - What a read could not fill had to be found again, which needed a midnight-aware store of when
     each photo was held.
   - It needed a burst sized to a photo count.
   - The transient reply term was about 64 MiB per concurrent read.
   - It went through four redesigns without settling.
2. **An image route**, where `<img>` loads the photo from a backend URL.
   - The element would fetch outside the host's read, abort and stand-down, so the component would
     be fetching data, against part 1 of the [module contract](../contracts/module-contract.md).
   - It is a second registration for one module, against part 5 of the same contract.
   - It is a non-JSON response outside the generated client
     ([ADR 0008 rev 8](0008-boundary-contract-openapi-codegen.md)).
3. **One request per card turn.**
   - The card or the host would have to run the card's clock, which is a change to the module
     contract.
   - It moves about 2.3 times the bytes.

## Consequences

- A read is up to the sum of the three crafts' daily counts in requests, and the module owns the whole read.
- A reply holds one photo.
- A cold read is serial under the one-request rule, which [`ARCHITECTURE.md`](../ARCHITECTURE.md)
  records.
- Slot identity is stable only while the upstream cache state is.
