# Architecture

The living structural description of WiseKiosk **as built**. It grows with the code.

> **Status: built as each part lands.** A narrative section carries _To be documented as it is built._
> until the code it describes lands. The diagrams are the exception: they are generated from the
> [architecture model](architecture/README.md), which is normative for structure
> ([ADR 0003 rev 4](decisions/0003-architecture-as-code-likec4.md)). What `codegen mermaid` drops —
> element descriptions, icons — is read in that model, and an element's responsibility statement stays
> there rather than being copied beside it. What a component must *do* is the
> [requirements tree](requirements/README.md) and the [ADRs](decisions/README.md). This document holds
> structural rationale too light for an ADR, and cites the rest.

## System shape

One published container image serving a full-screen, config-driven smart-mirror display: a Go backend
proxying public APIs and serving the built frontend, and a Svelte SPA rendering modules into regions of
the page ([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)). The product
definition is the [README](../README.md); the intended architecture until this section describes the
built one is SYS002<!-- The display's rendering keeps nothing from a viewer -->,
SYS004<!-- Upstream data reaches the display only through the backend --> and
SYS005<!-- Single-definition internal contract --> with their SRS children. The frontend's static-bundle
shape is a repository check, in [`CI.md`](CI.md), rather than a need.

Those two containers project onto two package roots — `backend/` and `frontend/` — with the one
boundary schema at `boundary/openapi.yaml` because it belongs to neither, and the release material in
`deploy/` because it is outside the boundary
([ADR 0021 rev 5](decisions/0021-repository-layout.md)).

Every diagram below is **generated from the validated [LikeC4 model](architecture/README.md)**, not
drawn by hand. Edit `docs/architecture/model/` and run `just arch-export`, which regenerates each
Mermaid artifact and splices it between its marker comments; a hand edit inside a marker region is
overwritten on the next export, and drift fails the staleness gate. The workflow is the
[architecture README](architecture/README.md)'s.

**System context (C4 L1)** — the Operator who deploys and configures WiseKiosk, the Viewer it renders
for, the boundary between them, which is what deploys — the published image and what it serves — and
the one upstream outside it. An upstream data source is drawn individually and only once the module
that reads it has a need in the tree
([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)), so the level carries one
box per such module and no aggregate standing in for the rest. The requirements name no supplier:
which service a box is, is an edit to this repository rather than something the tree obliges.

<!-- arch-export:begin generated/index.mmd -->

```mermaid
---
title: "WiseKiosk — System Context (C4 L1)"
---
graph TB
  Operator@{ icon: "fa:user", shape: rounded, label: "Operator" }
  Wisekiosk@{ shape: rectangle, label: "WiseKiosk" }
  Viewer@{ icon: "fa:user", shape: rounded, label: "Viewer" }
  OpenMeteo@{ shape: rectangle, label: "Open-Meteo" }
  ThemeParksWiki@{ shape: rectangle, label: "themeparks.wiki" }
  AllFree@{ shape: rectangle, label: "AllFree" }
  Nps@{ shape: rectangle, label: "National Park Service" }
  Operator -. "`Supplies the secret
for each source`" .-> Wisekiosk
  Operator -. "`Places the configuration
into the served tree`" .-> Wisekiosk
  Wisekiosk -. "`Renders the configured
modules, legibly says when
one failed, and mirrors the rest`" .-> Viewer
  Wisekiosk -. "`Fetches the weather for the
location a request names`" .-> OpenMeteo
  Wisekiosk -. "`Fetches the wait times for
the parks a request names`" .-> ThemeParksWiki
  Wisekiosk -. "`Fetches the craft feeds,
and the photos they name`" .-> AllFree
  Wisekiosk -. "`Fetches the campground and park
records, and the photos they name`" .-> Nps
  classDef primary fill:#3b82f6,stroke:#2563eb,color:#eff6ff
  class Wisekiosk,OpenMeteo,ThemeParksWiki,AllFree,Nps primary
  linkStyle 0,1,2,3,4,5,6 stroke:#8D8D8D,stroke-dasharray:8 4
```

<!-- arch-export:end generated/index.mmd -->
**Containers (C4 L2)** — what runs inside the boundary: the backend process, and the frontend bundle
executing in the browser on the display host. They share one origin, because the backend serves that
bundle and the configuration file as static content it never interprets
([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md),
[ADR 0007 rev 2](decisions/0007-config-validation-allocation.md)). What parameterises a deployment
(SYS003<!-- A deployment is parameterised from outside the image -->) reaches that filesystem as two
separate supplies: the secret for each source, resolved per request
(SRS006<!-- Unresolvable secret surfaces as that source's upstream failure -->), and the configuration,
which the image does not carry (SRS018<!-- One generic published image -->) and which reaches its
consumer on a second hop, when the page fetches it. The upstream drawn above appears here on the
backend, which is the container that reaches it — the frontend never does
(SYS004<!-- Upstream data reaches the display only through the backend -->).

<!-- arch-export:begin generated/containers.mmd -->

```mermaid
---
title: "WiseKiosk — Containers (C4 L2)"
---
graph TB
  Operator@{ icon: "fa:user", shape: rounded, label: "Operator" }
  subgraph Wisekiosk["`WiseKiosk`"]
    Wisekiosk.Backend@{ shape: rectangle, label: "Backend" }
    Wisekiosk.Frontend@{ shape: rectangle, label: "Frontend" }
  end
  OpenMeteo@{ shape: rectangle, label: "Open-Meteo" }
  ThemeParksWiki@{ shape: rectangle, label: "themeparks.wiki" }
  AllFree@{ shape: rectangle, label: "AllFree" }
  Nps@{ shape: rectangle, label: "National Park Service" }
  Viewer@{ icon: "fa:user", shape: rounded, label: "Viewer" }
  Operator -. "`Supplies the secret
for each source`" .-> Wisekiosk.Backend
  Operator -. "`Places the configuration
into the served tree`" .-> Wisekiosk.Backend
  Wisekiosk.Backend -. "`Serves the single-page bundle`" .-> Wisekiosk.Frontend
  Wisekiosk.Frontend -. "`Fetches the configuration,
served back unparsed`" .-> Wisekiosk.Backend
  Wisekiosk.Frontend -. "`Fetches the payload
for each module`" .-> Wisekiosk.Backend
  Wisekiosk.Backend -. "`Fetches the weather for the
location a request names`" .-> OpenMeteo
  Wisekiosk.Backend -. "`Fetches the wait times for
the parks a request names`" .-> ThemeParksWiki
  Wisekiosk.Backend -. "`Fetches the craft feeds,
and the photos they name`" .-> AllFree
  Wisekiosk.Backend -. "`Fetches the campground and park
records, and the photos they name`" .-> Nps
  Wisekiosk.Frontend -. "`Renders the configured
modules, legibly says when
one failed, and mirrors the rest`" .-> Viewer
  classDef primary fill:#3b82f6,stroke:#2563eb,color:#eff6ff
  class Wisekiosk.Backend,Wisekiosk.Frontend,OpenMeteo,ThemeParksWiki,AllFree,Nps primary
  linkStyle 0,1,2,3,4,5,6,7,8,9 stroke:#8D8D8D,stroke-dasharray:8 4
```

<!-- arch-export:end generated/containers.mmd -->
The Component level (C4 L3) is drawn per container, in the two sections below, and the Deployment level
in [§ Deployment](#deployment). The Backend container and each of its components carry a `link` to the
source implementing it; where that source sits is
[ADR 0021 rev 5](decisions/0021-repository-layout.md).

**Every accepted, active `SYS` or `SRS` item binds somewhere in this model, and where one cannot, the
model grows to draw what it obliges** — there is no exemption record, and which items are unbound is
`check-arch-trace`'s answer rather than this document's
([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)). The **kind** of absence is
what a reader needs, and there is one: an item whose subject the model does not draw at all. The worked
example is the published image — neither container nor component, so the obligations on it sit at the
Deployment level, which is the level drawn to carry them.

## Backend

Its source root is `backend/`, the Go module root, holding the shared framework under `internal/` and
each upstream-backed module's shaping library under `internal/modules/<name>/`
([ADR 0021 rev 5](decisions/0021-repository-layout.md)). Language and
boundary-contract decision: [ADR 0001 rev 1](decisions/0001-backend-language-go.md); config-blindness:
[ADR 0007 rev 2](decisions/0007-config-validation-allocation.md). What the backend must do is the
[requirements tree](requirements/README.md); which obligations bind this container is the
[architecture model](architecture/README.md), as each is modelled (#119 C4 model completion). Neither is
restated here.

**One process, one port, three path spaces.** `cmd/` is the whole of the bootstrap: it builds the
API handler from its `schemaRoutes` composite, each module's route built over the one outbound
transport it creates, and the served tree from the directory it is pointed
at, then mounts the two beside liveness on one multiplexer — `/healthz`, `/api/`, and every other
path served as a file from that tree. Nothing is read at start-up but its own flags, so there is no
configuration to parse, no state held between requests and nothing to reload
([ADR 0007 rev 2](decisions/0007-config-validation-allocation.md)); the port and that flag are
[ADR 0020 rev 6](decisions/0020-release-artifact-set-and-operator-tooling.md)'s, and the wiring
around them is [`DEPLOYMENT.md`](DEPLOYMENT.md)'s. A path the served tree does not hold answers 404
rather than the single-page bundle: the page is fetched once and navigates nowhere
([ADR 0018 rev 1](decisions/0018-frontend-svelte-vite-static-spa.md)), so an index fallback would
serve a route nothing requests, at the cost of rendering a missing bundle as a working one.

**Liveness answers for this process and for nothing behind it.** `/healthz` reports that the process is
serving, which is the one thing a single-host runtime can act on; it reaches no upstream, so a source
that is down is that module's failure on the display rather than an unhealthy container. The
image's `HEALTHCHECK` asks it with the image's own `wget`
([ADR 0020 rev 6](decisions/0020-release-artifact-set-and-operator-tooling.md)). It answers `GET`
and `HEAD` alone, because the schema declares a `get:` and the generated registration is method-scoped
([ADR 0008 rev 8](decisions/0008-boundary-contract-openapi-codegen.md)); another verb on that path
falls through to the served tree and gets its 404 rather than a 405, since the `/` seam matches the
path that the method-scoped pattern does not. A handler mounted on the bare multiplexer — which is
what a package's own test assembles — answers 405 there instead, so the two disagree by exactly the
catch-all that only the assembled server has. The display page is the second asker: it puts the same
question through the generated client, and reports an unanswered one once for the whole page,
standing its modules down rather than letting each report the outage as its own
(SRS026<!-- The display says when the backend is gone -->).

**Adding a route takes two lines, both in `cmd/main.go`.** The `schemaRoutes` composite embeds the
infrastructure routes' type and one field per module, each field naming that module's own route
type, and the composite is what the generated server interface is satisfied by. The composite's one
value is written unkeyed, so a field given no route is a compile error. A route the schema declares
and no module has taken up is therefore a compile error rather than a path answered from somewhere
else. The module's method for its path is one line handing the request to its
`upstream.Route`; a module may serve more than one path, each with its own method and route, and a
route's optional `Write` answers a successful `Fetch` in a form that is not JSON; everything that
route runs on — each supplier's policies, each supplier built from its policies over the transport
the route is given, the request type it decodes, the `Fetch` it calls — is in the module's own
package.

**Every upstream answer runs the same bounds in the same order: cache, flight, budget, call.** A
module's `Fetch` asks `upstream.Get` for each answer it needs, by URL, as often as it needs. `Get`
answers from the held response where there is one; where there is not, it joins the call already in
flight for that URL or starts one, and the flight spends one of the supplier's tokens before it makes
the outbound call under a deadline and a size ceiling
(SRS014<!-- No single upstream exchange can stall or exhaust the backend -->). An answer over the
ceiling is refused as its body is read, once its status is judged. A cache hit spends no
token and is never rejected, so the two bounds compose rather than compete
(SRS011<!-- Upstream request rate is bounded, and the bound is not operator-tunable -->), and each
supplier's bucket is its own, so one source's traffic never consumes another's budget. Concurrent
callers of one uncached URL share a single outbound call, its one token and its result, which is what
makes several clients missing cache together at start-up cost one upstream request rather than one
each; the call belongs to the supplier rather than to any caller, so a caller that goes away neither
cancels it nor denies its result to the rest. A rate-limited answer is not held, being a fact about
this moment's budget rather than about the source. The URL is the cache key, and what the module's
mapping makes of the body is never held.

**Every outcome leaves as one named cause.** The upstream client classifies what happened —
unreachable, timed out, a status outside 200–299, a body over the ceiling, no token, a body the
module's mapping could not read — and the route handler maps that through the one outcome table to
the boundary body the schema defines for it, under the status the frontend discriminates on
([ADR 0026 rev 2](decisions/0026-boundary-error-body-shape.md)). What was refused before any upstream
call — a body the route could not decode, parameters the module rejected, a source the backend does
not serve, a method that source does not answer — leaves as a client rejection, and so does no token. Everything else leaves as that module's upstream failure carrying the
module's name, the source's secret being unresolvable included: a fault in serving this source rather
than in the request that asked for it. A request whose context ended before an answer leaves that way
too, under a 503 and a cause naming the shutdown; a client disconnecting is the only thing that ends
one until the server gains a shutdown call to do it.
An outcome no case names is logged and answered under an undistinguished cause rather than quietly
rendered as one of the others.

**A secret is confined by the type holding it, not by a step that removes it.** A resolved secret is a
value whose every formatting and serialising path yields a fixed redaction, with one guarded unwrap
whose single call site is the outbound request
([ADR 0023 rev 2](decisions/0023-secret-output-containment.md)) — so reaching a response body, a header
or a log takes writing that unwrap, not forgetting an entry in a denylist. It is resolved per request
from the file named by `<NAME>_FILE` and held nowhere, so a rotated file takes effect on the next
request ([ADR 0024 rev 1](decisions/0024-secret-file-delivery.md)); one that cannot be resolved is that
source's upstream failure, naming the secret and neither its value nor the path tried
(SRS006<!-- Unresolvable secret surfaces as that source's upstream failure -->,
SRS008<!-- No secret value in any backend output -->).

**Components (C4 L3)**, diagrammed below; each box's responsibility is the model's, not restated here.
A module's own half of this container is its shaping library, drawn when that module's need lands
([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)); the route handler calls
that box's `Fetch`, and the box asks the upstream client for each answer it needs, mapped by its own
mapping — so neither half serves a payload without the other. The framework/module seam is drawn
rather than inferred: one shaping box appears per upstream-backed module and every other box on this
level is shared framework.
A module's policies on its upstream calls — both cache TTLs, rate limit and burst, outbound
timeout, maximum response size — are its supplier `Config`s, one for each kind of request its
source needs, written in that module's own package, and live nowhere else in code
([the module contract](contracts/module-contract.md)); those `Config`s are data these components
read rather than a component of their own. A bound on the module's own work across those calls,
such as a time budget for a walk over several of them, is the module's own constant and not a
`Config` field. What a request carries is not among them: the module reads it through the type the
boundary schema generates and judges it there.

**How much of a request the framework reads is the framework's figure, and it is a free choice.** No
obligation names a request size and nothing upstream constrains one, so the cap leaves the enumeration
every module author walks by the free-choice route rather than into a requirement
([the module contract](contracts/module-contract.md)). It is chosen against the shape of a module data
route's request — a small JSON object naming what the answer is to be about — and against the cost of
the alternative, which is an unauthenticated caller deciding how much this process buffers. A kilobyte
is far above every request the boundary schema declares and far below a size worth reading from a
caller that means nothing good by it. The value itself lives in the `upstream` package and nowhere else
in code; what is recorded here is the reasoning for it, which is what the constant's own comment
points at.

**How many connections the backend holds to one upstream host is the framework's figure, and it is a
free choice.** It is one, set on the transport `upstream.NewTransport` builds, which `cmd/` builds
once and gives every module's route; the value lives there and nowhere else in code. On the
single-core display host under start-up load, concurrent cold TLS handshakes each ran long enough to
exceed the outbound timeout (#402 park wait-time timeouts), where a single connection pays one
handshake and lets an HTTP/2 source carry the concurrent calls over it. The cost falls on an
HTTP/1.1 source: while one exchange to a host is stalled, other calls to that host wait for the slot
up to the stalled call's deadline, and fail only if their own deadline runs out first (SRS014<!-- No
single upstream exchange can stall or exhaust the backend -->). The limit also makes a call over
that transport that neither closes the response body nor cancels its context hold the host's only
connection for the life of the process. The limit relies on Go's transport releasing a host's
connection slot when a connection dies (idle close, GOAWAY, server close); a Go upgrade that broke
that would leave the host unreachable until restart, the failure that #402 park wait-time timeouts
fixed, made permanent. Revisit it if an HTTP/1.1 source is added that fans out several concurrent
calls per request, if the park source or the crafting image host stops negotiating HTTP/2, or if a Go
upgrade changes how the transport releases a dead connection's slot.

**How long a connection may take to send its request headers is the server's figure, and it is a
free choice.** No obligation names it. It is ten seconds, set where `cmd/` builds the server and
nowhere else in code. The API is reachable from the LAN, so a client that opens connections and
sends its headers slowly could hold them open without limit; the display's own headers arrive in
milliseconds. Ten seconds is Go's conventional figure, far above anything a genuine client needs,
and still stops slow-header connections piling up. It bounds the headers only: a slow body, an idle
keep-alive connection and the number of connections stay unbounded, which
[ADR 0008 rev 8](decisions/0008-boundary-contract-openapi-codegen.md) records as an exception for a
LAN with one display. Revisit it if the backend becomes reachable beyond the LAN.

<!-- arch-export:begin generated/backendComponents.mmd -->

```mermaid
---
title: "WiseKiosk Backend — Components (C4 L3)"
---
graph TB
  Operator@{ icon: "fa:user", shape: rounded, label: "Operator" }
  WisekioskFrontend@{ shape: rectangle, label: "Frontend" }
  subgraph WisekioskBackend["`Backend`"]
    WisekioskBackend.StaticServing@{ shape: rectangle, label: "Static serving" }
    WisekioskBackend.ApiRouting@{ shape: rectangle, label: "API routing" }
    WisekioskBackend.RouteHandler@{ shape: rectangle, label: "Route handler" }
    WisekioskBackend.WeatherShaping@{ shape: rectangle, label: "Weather shaping" }
    WisekioskBackend.WaitTimesShaping@{ shape: rectangle, label: "Wait-times shaping" }
    WisekioskBackend.CraftingShaping@{ shape: rectangle, label: "Crafting shaping" }
    WisekioskBackend.CampingShaping@{ shape: rectangle, label: "Camping shaping" }
    WisekioskBackend.UpstreamClient@{ shape: rectangle, label: "Upstream client" }
    WisekioskBackend.SecretResolution@{ shape: rectangle, label: "Secret resolution" }
  end
  OpenMeteo@{ shape: rectangle, label: "Open-Meteo" }
  ThemeParksWiki@{ shape: rectangle, label: "themeparks.wiki" }
  AllFree@{ shape: rectangle, label: "AllFree" }
  Nps@{ shape: rectangle, label: "National Park Service" }
  Operator -. "`Places the configuration
into the served tree`" .-> WisekioskBackend.StaticServing
  Operator -. "`Supplies the secret
for each source`" .-> WisekioskBackend.SecretResolution
  WisekioskFrontend -. "`Fetches the configuration,
served back unparsed`" .-> WisekioskBackend.StaticServing
  WisekioskFrontend -. "`Fetches the payload
for each module`" .-> WisekioskBackend.RouteHandler
  WisekioskBackend.ApiRouting -. "`Writes through the
shared rejection`" .-> WisekioskBackend.RouteHandler
  WisekioskBackend.RouteHandler -. "`Calls Fetch`" .-> WisekioskBackend.WeatherShaping
  WisekioskBackend.RouteHandler -. "`Calls Fetch`" .-> WisekioskBackend.WaitTimesShaping
  WisekioskBackend.RouteHandler -. "`Calls Fetch`" .-> WisekioskBackend.CraftingShaping
  WisekioskBackend.RouteHandler -. "`Calls Fetch`" .-> WisekioskBackend.CampingShaping
  WisekioskBackend.UpstreamClient -. "`Resolves the secret,
where one is named`" .-> WisekioskBackend.SecretResolution
  WisekioskBackend.WeatherShaping -. "`Gets the answer for
an address, mapped`" .-> WisekioskBackend.UpstreamClient
  WisekioskBackend.WaitTimesShaping -. "`Gets live and schedule
answers, per park, mapped`" .-> WisekioskBackend.UpstreamClient
  WisekioskBackend.CraftingShaping -. "`Gets each craft feed and the
photos it names, mapped`" .-> WisekioskBackend.UpstreamClient
  WisekioskBackend.CampingShaping -. "`Gets the count, each drawn
campground, its park and
its photos, mapped`" .-> WisekioskBackend.UpstreamClient
  WisekioskBackend.StaticServing -. "`Serves the single-page bundle`" .-> WisekioskFrontend
  WisekioskBackend.UpstreamClient -. "`Fetches the weather for the
location a request names`" .-> OpenMeteo
  WisekioskBackend.UpstreamClient -. "`Fetches the wait times for
the parks a request names`" .-> ThemeParksWiki
  WisekioskBackend.UpstreamClient -. "`Fetches the craft feeds,
and the photos they name`" .-> AllFree
  WisekioskBackend.UpstreamClient -. "`Fetches the campground and park
records, and the photos they name`" .-> Nps
  classDef primary fill:#3b82f6,stroke:#2563eb,color:#eff6ff
  class WisekioskFrontend,WisekioskBackend.StaticServing,WisekioskBackend.ApiRouting,WisekioskBackend.RouteHandler,WisekioskBackend.WeatherShaping,WisekioskBackend.WaitTimesShaping,WisekioskBackend.CraftingShaping,WisekioskBackend.CampingShaping,WisekioskBackend.UpstreamClient,WisekioskBackend.SecretResolution,OpenMeteo,ThemeParksWiki,AllFree,Nps primary
  linkStyle 0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18 stroke:#8D8D8D,stroke-dasharray:8 4
```

<!-- arch-export:end generated/backendComponents.mmd -->

**Outbound timeout default.** One policy, the outbound timeout, starts from a framework default,
`upstream.DefaultTimeout`. **The value lives there and only there;** what is here is what it is for,
so the figure and its reasoning are one thing described twice rather than two figures that must
agree. A module refines its policies against its source — the success-response TTL paired with that
module's poll cadence ([the module contract](contracts/module-contract.md)) — but they are code
constants, not configuration: the bound they hold is SRS011's<!-- Upstream request rate is bounded, and the bound is not operator-tunable -->, which forbids raising it from outside the image.

- **`DefaultTimeout` — the longest one outbound call is given, set for the host rather than for a
  source.** The display's single-core host, under the load of its browser starting, takes several
  seconds over a cold TLS handshake, so a figure chosen against either source's own latency abandons
  calls the host is merely slow to complete (#402 park wait-time timeouts). Every route uses it, so the
  figure is held once, and a route may refine it against its source provided its worst case, its
  sequential calls at that timeout or the budget the module sets on them, stays below the page's
  read deadline. The crafting list makes its three feed calls at once, so its worst case is one call
  at the timeout. Its photos are asked one at a time by the page, each request with a deadline of its own, and
  one that runs out is left out ([the module contract](contracts/module-contract.md), the free-choice
  record's outbound-timeout paragraph).

**Every policy but the outbound timeout has no framework default.**
Each supplier `Config` states its own, and nothing in the framework supplies one or checks
that a `Config` did. Each `Config` also names its outbound timeout, which starts from
`DefaultTimeout`; the timeout and the ceiling
SRS014<!-- No single upstream exchange can stall or exhaust the backend --> obliges rest on each
`Config` declaring them. Each module declares every one of them, in its own package.

**The supplier's figures multiply, which is the arithmetic a module author is choosing against.** The
cache sweeps expired entries on every write, and only a flight that spent a token writes, so what a
supplier can hold is what its tokens can write before the oldest entry expires: at most
`Burst + RequestsPerMinute × (max(SuccessTTL, NegativeTTL) + Timeout)` entries of up to `MaxBytes`
each. Failures are held too, so the longer TTL governs, and a flight can hold its token for up to
`Timeout` before it writes. That product is the supplier's worst-case resident bytes, and it is where
the two undefaulted figures land — a generous `MaxBytes` is multiplied by however many distinct URLs
the rate admits, not paid once. For a supplier whose module names few targets the product is a true
but loose bound: the operative one is the number of distinct targets the module can name within one
hold, times `MaxBytes`, because the cache keeps one entry per target. The crafting module's is
(3 + 2 × 3 × 50) × `MaxBytes`, however many placements there are: its three feed bodies, and the
photo bodies held as successes for 24 hours, a photo's failure not held. The photo route admits only
the photo of one of the newest posts of the craft a request names, within the largest window a
request may name, 50, so the photos it can hold are 3 crafts × 50 per feed version, and at most two
feed versions are alive within one hold. It excludes each reply,
built transiently, a photo's reply holding that photo's bytes and the list's none.
SRS022<!-- A bounded running footprint --> is met by the sweep whatever the values are; what the
values decide is whether the bound sits inside the host
SYS007<!-- The declared minimum host, and staying within it --> declares.

### The camping module's free choices

The camping module's figures that nothing in the specification could have produced leave the
module contract's enumeration by the free-choice route
([the module contract](contracts/module-contract.md) § Writing the module's requirements), and this
is their record. Each lives as a constant in the module's own package, whose comment cites this
section. The figures its requirements state and argue are not restated here: the count and photo
ceilings are
SRS092's<!-- The camping module admits a daily count of 1 to 24 and 1 to 14 photos per campground -->,
the turn floor is
SRS094's<!-- The camping module admits a turn interval no shorter than its header reveal and its photo holds -->,
the record and photo holds are
SRS103's<!-- The camping module asks for any one photo at most once a backend day, and for one photo at a time within a read -->
and SRS105's<!-- The camping module asks an answering source at most once in twenty-four hours for any one record -->
and SRS106's<!-- The camping module asks a failing source no more often than once every five minutes for any one record -->,
and the page's five-minute read cadence is
SRS104's<!-- What the camping module shows is no more than twenty-four hours and five minutes behind its source -->.
The module has two supplier `Config`s for its one source: the records (the list's count, a
campground at a position, a park), asked with the key, and the photos, asked without it. The data
behind every measured input is the source as read on 2026-12-10: 665 campgrounds, 326 of them
eligible. What each `Config` can come to hold in memory is recorded with the code that sets its
figures, #677 camping implementation.

**The draw ceiling, D = 88.** A day's walk examines at most D positions of the day's order. Each
draw is eligible with probability p = 326 / 665 ≈ 0.49, so a day falls short of its count c when
fewer than c of its D draws are eligible: P(short) = P(X < c) for X ~ Binomial(D, p).

| D | P(short) at c = the count ceiling (SRS092<!-- The camping module admits a daily count of 1 to 24 and 1 to 14 photos per campground -->) = 24 | about one short day in | P(short) at c = 8, the default |
|---|---|---|---|
| 80 | 1.8 × 10⁻⁴ | 5,571 (about 15 years) | 1 × 10⁻¹⁴ |
| **88** | **9.7 × 10⁻⁶** | **103,000 (about 280 years)** | 9 × 10⁻¹⁷ |
| 96 | 4.1 × 10⁻⁷ | 2.4 million | 8 × 10⁻¹⁹ |

88 is the smallest multiple of 8 at which a day at the count ceiling falls short less than once in
any display's life; more draws buy nothing a viewer would see. Rejected: 80, about one short day in
15 years at the ceiling, which a display left running for years could meet; 96 or more, eight more
held answers for no visible gain. No shortfall rate is a goal: the owner ruled that an unlucky day
returns fewer, and P(short) is what D comes to, not what chose it. The model counts no failed draw,
park or photo, each of which would lower the effective p. D bounds the positions examined, not the
requests made: at c = 24 a typical day reads about 49 positions, because the walk stops when the
count fills. D is a constant sized for the count ceiling, not a function of the request.

While the source answers, the records asked in one twenty-four-hour hold are at most 1 + 2D = 177:
the count, D positions and at most one park for each. Each draw added to D costs at most two
requests a day and two held answers: a campground of up to about 17 KB and a park of up to about 23
KB. That total is far inside the source's published allowance of 1,000 requests an hour per key,
which is the suitability check the figure is held against rather than its argument.

**The photo resize width, W = 740 px.** A photo is asked for resized to W pixels wide. The photo
turn crops a photo to fill a column body of 582.0 × 557.0 px at the kiosk viewport (the module's UI
design spec, Placement and shape); a 4:3 landscape at W = 740 is 555 px tall, so it fills the body at
under half a percent of upscale. The owner set W there, at the sharpness floor, and named a smaller W
as a lever if the board check fails. At W = 740, 24 photos sampled from the source were 142.5 KB on
average and 215.4 KB at most; those sizes feed the caps and the reply weights below.

**The fill budget, 20 s, and the reserve, 15 s.** The read-time item gives the module a time for
filling a read and holds back the rest of the page's 35 s read deadline as a reserve
(SRS102<!-- The camping module answers each read within the page's time for one read, however slowly its source answers -->).
Two inequalities bound them: the budget is no shorter than the outbound timeout, 20 ≥ 15, so one
slow answer cannot exhaust it; and budget plus reserve is no longer than the deadline, 20 + 15 ≤ 35.
The reserve covers the backend's encode of the reply, its transfer to the device and the browser's
parse, all inside the page's one deadline. The reserve is fixed first and the ceilings fitted to it.
Rejected: a 15 s budget with a 20 s reserve, which admits about a third more weight but stretches a
cold day's fill from two or three reads to three or four; the owner named the ceilings and W as the
weight levers, not the budget. The reserve is arithmetic: whether it covers a reply on the kiosk is
the board check at the recorded bring-up of #611 camping module epic, outside the requirements
tree.

**The count clamp, 10,000.** The day's order is built over every position up to the count the
source reports, so that count is clamped. 10,000 is about 15 times the 665 reported, a guard against
a malformed figure rather than a growth forecast; positions past it are never drawn. Building the
order over the whole clamp costs 4.3 ms and 0.5 MB per read on an amd64 laptop, estimated at 0.1 to
0.2 s on the armv6l host. Rejected: 100,000, about 2 s and 5 MB per read on that host to guard an
impossible count; 1,000 or 2,000, which a catalogue change could reach within a display's life,
silently never drawing the positions past it.

**The rate buckets.** Each `Config` has its own.

- **Records: 12 a minute, burst 128.** The burst covers a cold day at the ceilings, 1 + D + 24 = 113
  ≤ 128, which holds for any D ≤ 103. The hourly maximum is 128 + 60 × 12 = 848, below the source's
  published 1,000 an hour per key; that guard, burst + 60 × rate < 1,000, is what bounds a failure
  storm on every position at once, and a request the bucket refuses ends the read's filling. A
  re-walk at the count ceiling is about 1 + 24 / 0.49 + 24 ≈ 74 requests, which the rate refills
  within any success hold of 6.2 min or more; the hold is twenty-four hours.
- **Photos: 10 a minute, burst 336.** The burst is count ceiling × photo ceiling = 24 × 14,
  so a cold day's photos at the ceilings fit it. A worst day's photo requests, D × 14 = 1,232
  at one try each, drain at the rate in about two hours. The image host is asked without a key and
  states no quota.

**The caps and timeouts.**

- **Records: 128 KiB.** The largest single-record answers captured were 17.4 KB for a campground,
  23.1 KB for a park that has a campground, 29.7 KB for any park, and 72 bytes for the count alone:
  128 KiB is more than four times the largest and more than seven times a campground's. Rejected:
  64 KiB, about twice the largest park, thin for "several" on text that grows; the other modules'
  caps, which are other sources' captures.
- **Photos: 896 KiB**, four times the largest sampled photo at W rounded up to a 64 KiB step. It sits
  below the 1.92 MB unresized original sampled, so an answer the host failed to resize is refused,
  and that photo drops out of its set.
- **Both timeouts: `upstream.DefaultTimeout`, 15 s, not refined.** The measured answers took 0.5 to
  2 s, which gives no reason to refine it.

**What the read cadence costs.** At five minutes the page reads twelve times an hour, so the backend
encodes twelve replies an hour, and the device receives about 64 MB an hour at the defaults and about
208 MB at the ceilings, at the typical weights below. Nothing in the tree bounds that duty cycle, so
no figure moved the cadence; a longer cadence would slow a cold day's fill and a recovery, since
filling happens only when a read arrives.

**The reply's weight.** Each read carries every photo of every campground it carries, base64-encoded
inside the reply, a third larger than the photo. Typical uses the sample's mean and the mean
photos a campground carries (3.51 at 6, 3.80 at 14); data-worst takes the campgrounds with the most
photos, each at the sample's maximum; cap-worst takes every photo at the 896 KiB cap.

| Configuration | typical | data-worst | cap-worst |
|---|---|---|---|
| defaults: 8 campgrounds, 6 photos | 5.3 MB | 13.8 MB (48 photos) | 58.7 MB |
| ceilings: 24 campgrounds, 14 photos | 17.3 MB | 64.6 MB (225 photos) | 411 MB |

The cap-worst reply cannot be reached on the source's data as read, which has at most 14 photos for
one campground and photos of 215.4 KB or less; it is the bounds' unproven residual, stated as such
where the count and photo ceilings are verified. Fitting the data-worst reply at the ceilings, with
its parse, inside the 15 s reserve would need more than 34 Mbit/s (64.6 MB × 8 / 15 s ≈ 34.5) to a
Pi Zero-class device. That is what the board check at the bring-up of #611 camping module epic
measures, at the defaults and at the ceilings; it does not cover a photo's decode during the
rotation. If it fails, the levers are lower ceilings or a smaller W.

## Frontend

Its source root is `frontend/`, the npm package root, holding the
framework half under `src/lib/`, each module's component under `src/modules/<name>/`, and the one
configuration schema — carrying a named section per module, authored nowhere else — under
`src/config/` ([ADR 0021 rev 5](decisions/0021-repository-layout.md)). Svelte 5 + Vite, a static single-page bundle
served as static files ([ADR 0018 rev 1](decisions/0018-frontend-svelte-vite-static-spa.md)); each
module's poll cadence is that module's own need
([the module contract](contracts/module-contract.md)); configuration validation is frontend-owned
([ADR 0007 rev 2](decisions/0007-config-validation-allocation.md)). What the display page must do is the
[requirements tree](requirements/README.md); which obligations bind this container is the
[architecture model](architecture/README.md), as each is modelled (#119 C4 model completion). Neither is
restated here.

**Components (C4 L3)**, diagrammed below; each box's responsibility is the model's, not restated here.
A module's own half of this container is its Svelte component, drawn when that module's need lands
([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)). The framework/module seam
is drawn rather than inferred: one component box appears per module whatever its shape — a local
module has no other box anywhere in the model — and every other box on this level is shared
framework. The edge to the Viewer still leaves this container rather than any one of those boxes,
because what a viewer is shown is the assembled surface: the configured modules placed together, one
of them saying it failed, the rest of it mirrored — which no single component renders. Assembly's
discipline — placing what it is handed, fetching nothing — is the module contract's rule for a module
component, applied one level up. The bundle that becomes this container arrives on the one edge drawn
server-to-client, terminating on the container rather than on a child because no component exists to
fetch what has yet to run; `include *` does not reach it, so this view alone omits where the bundle
comes from, and the Backend's view above is where it is drawn.

<!-- arch-export:begin generated/frontendComponents.mmd -->

```mermaid
---
title: "WiseKiosk Frontend — Components (C4 L3)"
---
graph TB
  subgraph WisekioskFrontend["`Frontend`"]
    WisekioskFrontend.PageShell@{ shape: rectangle, label: "Page shell" }
    WisekioskFrontend.Clock@{ shape: rectangle, label: "Clock" }
    WisekioskFrontend.Weather@{ shape: rectangle, label: "Weather" }
    WisekioskFrontend.ParkWaitTimes@{ shape: rectangle, label: "Park wait times" }
    WisekioskFrontend.Crafting@{ shape: rectangle, label: "Crafting" }
    WisekioskFrontend.Camping@{ shape: rectangle, label: "Camping" }
    WisekioskFrontend.Configuration@{ shape: rectangle, label: "Configuration load and validation" }
    WisekioskFrontend.Layout@{ shape: rectangle, label: "Layout assembly" }
    WisekioskFrontend.ModuleHost@{ shape: rectangle, label: "Module host" }
  end
  Viewer@{ icon: "fa:user", shape: rounded, label: "Viewer" }
  WisekioskBackend@{ shape: rectangle, label: "Backend" }
  WisekioskFrontend.PageShell -. "`Asks for the configuration,
and applies it once it validates`" .-> WisekioskFrontend.Configuration
  WisekioskFrontend.PageShell -. "`Hands over the configured
modules and whether the
backend is serving`" .-> WisekioskFrontend.Layout
  WisekioskFrontend.Layout -. "`Mounts one host per
configured placement`" .-> WisekioskFrontend.ModuleHost
  WisekioskFrontend.Configuration -. "`Fetches the configuration,
served back unparsed`" .-> WisekioskBackend
  WisekioskFrontend.ModuleHost -. "`Fetches the payload
for each module`" .-> WisekioskBackend
  WisekioskFrontend -. "`Renders the configured
modules, legibly says when
one failed, and mirrors the rest`" .-> Viewer
  classDef primary fill:#3b82f6,stroke:#2563eb,color:#eff6ff
  class WisekioskFrontend.PageShell,WisekioskFrontend.Clock,WisekioskFrontend.Weather,WisekioskFrontend.ParkWaitTimes,WisekioskFrontend.Crafting,WisekioskFrontend.Camping,WisekioskFrontend.Configuration,WisekioskFrontend.Layout,WisekioskFrontend.ModuleHost,WisekioskBackend primary
  linkStyle 0,1,2,3,4,5 stroke:#8D8D8D,stroke-dasharray:8 4
```

<!-- arch-export:end generated/frontendComponents.mmd -->

**One load, then nothing.** The page mounts, fetches the configuration once, and renders. There is no
router, no navigation and no second load path: a configuration change applies at the next page load
and by no other route, which is what
SRS003<!-- A configuration change applies no later than the next page load --> asks for and what lets
the shell hold no lifecycle beyond that one fetch. The fetch bypasses every HTTP cache, because the
conventional server-side fix is a header on a configuration path and the backend has no such path
([ADR 0007 rev 2](decisions/0007-config-validation-allocation.md)).

**Every outcome of that load renders something.** The four failure classes
SRS004<!-- Page renders a legible error state for every configuration failure class --> names — the
file absent, unfetchable, unparsable, or rejected by the schema — each render their own plain-language
state, and the load itself renders as a load. A rejected configuration lists every fault the schema
found rather than the first, which is why the validator collects them all
([ADR 0028 rev 2](decisions/0028-bundled-config-validator.md)).

**The configuration schema is enforced once, by code the schema generates.** The schema is authored as
JSON Schema 2020-12 ([ADR 0022 rev 3](decisions/0022-config-schema-format.md)) and compiled at build
time to a standalone validation function, so the bundle carries a function specialised to it rather
than a schema evaluator ([ADR 0028 rev 2](decisions/0028-bundled-config-validator.md)). The
configuration-object TypeScript types are generated from the same file at build, when missing, so the
schema is the one statement of the configuration's shape and the region roster
([ADR 0025 rev 3](decisions/0025-display-region-roster.md)) has one machine-readable form that both
the validator and the layout read.

**The frame is a grid the region names anchor into, not a set of cells content fills.** Three columns
and seven rows: the two bars span the width at top and bottom, the corner rows anchor their three
columns, and the three centre bands span the full width, taking equal shares of what the bars and
corner rows leave. Every region
is laid out beside the others rather than over them
([ADR 0025 rev 3](decisions/0025-display-region-roster.md)), and a region the configuration names no
module for is not laid out at all. The bands are bounded rather than content-sized, so content too
large for one leaves it rather than growing it
(SRS031<!-- Content too large for its region overflows -->).

**Layout assembly places what it is handed and fetches nothing.** A configuration entry's module name
resolves through a registry in `src/lib/` that carries what draws a module and, where it is fed by the
backend, how its payload is read and how often. That second half is what makes a module
upstream-backed on this side, and it is bound in the registry rather than in the module so the
component stays fed by its props alone. A name the registry cannot resolve renders as that
region's own state rather than as an empty region. The render tier augments the registry with its own
stubs rather than replacing it, so a module's render test exercises the registration the display ships
with while the framework's obligations are still read against shapes no product module has to supply.

**Each placement gets a host of its own, and the host is where a module's reading lives.** Layout
assembly mounts one per configured placement rather than reading anything itself, so a module's
cadence, its abandoned reads and its stand-down are that placement's own. The read interval is the
module's own poll cadence, carried on its registry entry rather than one figure the host holds for
every module, chosen against the route's success TTL
([the module contract](contracts/module-contract.md)). The read deadline is a framework constant
instead, and a different question. It is far shorter than any module's cadence. Without it a
request that never settles leaves a region in its first-paint state for as long as the display runs,
and a waiting line that never resolves cannot be told from a module that is broken. It
sits above the park route's worst case, its two sequential outbound calls at the framework timeout,
so a slow source is reported by the backend as that module's failure rather than abandoned here as
an answer that never came. Each photo request of the crafting module has a deadline of its own (§ Backend), so
the photos asked one after another are not held to one between them; what a photo request the page
gives up on leaves behind is [the module contract](contracts/module-contract.md)'s, in the
free-choice record's outbound-timeout paragraph.

**Shared design tokens are delivered as `:root` custom properties** in `src/app.css`, whose values are
[the display styling contract](contracts/display-styling-contract.md)'s. The edge band is one of them:
the configuration's depth is a percentage of the display's height, joined to a CSS length in one
place, and absent means none is assumed
(SRS035<!-- The masked edge band is the deployment's to declare -->).

## The boundary contract

One schema definition, both sides generated from it — the load-bearing structural constraint of the
whole system (SYS005<!-- Single-definition internal contract -->,
SRS015<!-- One schema, all boundary value classes -->–SRS016<!-- Both sides consume the generated types -->,
[ADR 0001 rev 1](decisions/0001-backend-language-go.md)). The mechanism is
[ADR 0008 rev 8](decisions/0008-boundary-contract-openapi-codegen.md): one hand-authored OpenAPI
schema (3.0.3, with 3.1 the stated migration target), owned by neither package, the Go side
generated by `oapi-codegen` and the TypeScript side by `orval`, both at build, when missing, and
never committed. The schema owns every value crossing the boundary — the fields a request carries,
success payloads, the structured upstream-failure and client-error rejection bodies, and the status
codes the frontend discriminates on. A module data route carries its request as a JSON body rather
than as parameters, which is what keeps both sides' field names generated and keeps a parameter
binder that reflects on every request out of this backend
([ADR 0008 rev 8](decisions/0008-boundary-contract-openapi-codegen.md)).

The one schema is `boundary/openapi.yaml`, and what is generated from it lands inside the package
that compiles it ([ADR 0021 rev 5](decisions/0021-repository-layout.md)). What generation and
compilation between them assert, and what they leave unproven, is [`CI.md`](CI.md)
§ *Generated boundary contract*.

The generate step reads that one file twice. `oapi-codegen`, pinned by the Go module's `tool`
directive, emits `backend/internal/boundary/`; `orval`, pinned to an exact version in the frontend
package, emits `frontend/src/lib/boundary/`. Each emits its side of the wire contract — the Go side's
types and route table, the TypeScript side's types and client — so neither package registers or
calls a path it wrote itself, and a path that moves in the schema moves identically on both sides.
The image harnesses under `scripts/` and the Dockerfile's `HEALTHCHECK` name `/healthz` themselves,
deliberately: they probe a built container from outside both packages, so what they assert against
is a running server rather than a generated declaration, and a rename fails them loudly in
`check-image`. Neither generator knows about the other, and neither
package's build reaches across — what the two sides share is the schema and nothing else, which is
the whole of the arrangement. `just codegen` runs both unconditionally, as a manual escape hatch; the
private `_boundary-go-gen`/`_boundary-node-gen` recipes each run only when their target is absent, and
since neither is ever committed, a fresh checkout always regenerates both before compiling them.

Two kinds of path live in that schema. A **module data route** carries the full component set — its
success payload plus the two error bodies — and a module contributes its payload as a named component
of the same file; the error bodies are
[ADR 0026 rev 2](decisions/0026-boundary-error-body-shape.md)'s. An **infrastructure route** answers
about the process rather than about a source and declares its own response alone — `/healthz` is one,
and its 200 carries no body at all. Which paths of either kind exist is the schema's to say, and is
not counted here.

## Config and secrets

_To be documented as it is built._ The backend is config-blind and delivers the configuration
byte-for-byte to the page ([ADR 0007 rev 2](decisions/0007-config-validation-allocation.md)); the
configuration is a static file placed in the served tree from outside the image
(SRS018<!-- One generic published image -->), validated in the page and nowhere else at apply time,
where a module-scoped error is reported at that module
(SRS002<!-- A module-scoped configuration error is reported at that module -->). A secret reaches the
backend only as the file named by `<NAME>_FILE`, never through a bare `<NAME>` environment variable
([ADR 0024 rev 1](decisions/0024-secret-file-delivery.md)) — and never through the configuration, which
offers no secret-bearing key (SRS007<!-- Configuration schema offers no secret-bearing key -->).

## Deployment

**Deployment** — what the project publishes, the hosts that run it, and the files the operator places
beside them ([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)). It is not one
of C4's four core levels: C4's fourth is Code, and deployment is a supplementary diagram mapping
containers onto the infrastructure they run on.

<!-- arch-export:begin generated/deployment.mmd -->

```mermaid
---
title: "WiseKiosk — Deployment"
---
graph TB
  subgraph DisplayHost["`Display host`"]
    subgraph DisplayHost.DisplayBrowser["`Browser`"]
      DisplayHost.DisplayBrowser.Frontend@{ shape: rectangle, label: "Frontend" }
    end
  end
  PublishedImage@{ shape: rectangle, label: "Published image" }
  subgraph ContainerHost["`Container host`"]
    ContainerHost.ConfigurationFile@{ shape: rectangle, label: "Configuration file" }
    ContainerHost.SecretFiles@{ shape: rectangle, label: "Secret files" }
    subgraph ContainerHost.RunningContainer["`Running container`"]
      ContainerHost.RunningContainer.Backend@{ shape: rectangle, label: "Backend" }
    end
  end
  subgraph NativeHost["`Native host`"]
    NativeHost.NativeConfigurationFile@{ shape: rectangle, label: "Configuration file" }
    NativeHost.NativeSecretFiles@{ shape: rectangle, label: "Secret files" }
    subgraph NativeHost.NativeProcess["`Backend process`"]
      NativeHost.NativeProcess.Backend@{ shape: rectangle, label: "Backend" }
    end
  end
  DisplayHost.DisplayBrowser.Frontend -. "`Fetches the configuration,
served back unparsed`" .-> ContainerHost.RunningContainer.Backend
  DisplayHost.DisplayBrowser.Frontend -. "`Fetches the payload
for each module`" .-> ContainerHost.RunningContainer.Backend
  DisplayHost.DisplayBrowser.Frontend -. "`Fetches the configuration,
served back unparsed`" .-> NativeHost.NativeProcess.Backend
  DisplayHost.DisplayBrowser.Frontend -. "`Fetches the payload
for each module`" .-> NativeHost.NativeProcess.Backend
  ContainerHost.RunningContainer.Backend -. "`Serves the single-page bundle`" .-> DisplayHost.DisplayBrowser.Frontend
  NativeHost.NativeProcess.Backend -. "`Serves the single-page bundle`" .-> DisplayHost.DisplayBrowser.Frontend
  PublishedImage -. "`Runs as this container`" .-> ContainerHost.RunningContainer
  ContainerHost.ConfigurationFile -. "`Mounted in`" .-> ContainerHost.RunningContainer
  ContainerHost.SecretFiles -. "`Mounted in`" .-> ContainerHost.RunningContainer
  NativeHost.NativeConfigurationFile -. "`Read from the host`" .-> NativeHost.NativeProcess
  NativeHost.NativeSecretFiles -. "`Read from the host`" .-> NativeHost.NativeProcess
  classDef primary fill:#3b82f6,stroke:#2563eb,color:#eff6ff
  class PublishedImage,ContainerHost.ConfigurationFile,ContainerHost.SecretFiles,NativeHost.NativeConfigurationFile,NativeHost.NativeSecretFiles,DisplayHost.DisplayBrowser.Frontend,ContainerHost.RunningContainer.Backend,NativeHost.NativeProcess.Backend primary
  linkStyle 0,1,2,3,4,5,6,7,8,9,10 stroke:#8D8D8D,stroke-dasharray:8 4
```

<!-- arch-export:end generated/deployment.mmd -->
The published image is the one node here that exists before any deployment does, and it is drawn because
the obligations on it are obligations on the artifact rather than on the process it becomes.

**Two deployment models, one Backend.** The Backend appears twice at this level: as an instance of the
published image on the container host, and as a process of the host's own operating system on the
native host. Both are instances of the same Backend container, so what differs is the Deployment-level
subject rather than the software
([ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)).

The hosts here are **roles, not machines**. The container host and the display host have different
floors, and in the configuration this is built for they are necessarily separate machines. Why each of
those is so, and why a host carries a tag only where an item obliges the operator, is
[ADR 0019 rev 7](decisions/0019-boundary-at-what-deploys-and-tag-tier.md)'s.

**The image carries a CA trust store.** Every module's upstream is fetched by the backend rather than
by the browser (SYS004<!-- Upstream data reaches the display only through the backend -->), over
HTTPS, so the trust anchors those fetches verify against are part of the artifact. A base image
without them builds and starts perfectly well and fails certificate verification at the first upstream
request — a run-time failure on a configured deployment rather than a build-time one here.

The concrete wiring — the deployment recipe, the mount paths, the example configuration a release
carries — is [`DEPLOYMENT.md`](DEPLOYMENT.md)'s, and so are the health signal and the restart policy:
each is a property of what ships rather than of the running system.

## Security & hardening

Product-facing obligations are carried by the [requirements tree](requirements/README.md): the image
properties the product owes (SRS018<!-- One generic published image -->,
SRS025<!-- No secret material in the published image -->, SRS020<!-- Non-root container user -->) under
SYS003<!-- A deployment is parameterised from outside the image --> and
SYS006<!-- Neither grant privilege nor require it -->, and the served response's browser hardening
(SRS010<!-- The display page reaches no origin but the backend's -->,
SRS027<!-- The display page holds no device capability it does not use -->,
SRS028<!-- Served responses declare their type, and forbid the browser inferring one -->) under
SYS004<!-- Upstream data reaches the display only through the backend --> and
SYS006<!-- Neither grant privilege nor require it -->, each with TST verification items.

Everything else here is [`CI.md`](CI.md)'s and no requirement states it: published-artifact
supply-chain integrity, which is material CI produces; the repository-facing gates; the branch
protection that makes each gate job required, held there against the workflow rather than listed here;
and secret scanning with push protection, recorded there as configuration no workflow token can read.
