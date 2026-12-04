# `check-render`

The inputs this check has been run against, in both directions. What the tier *guarantees* is
[`docs/TESTING.md`](../../docs/TESTING.md)'s and which runner executes it is
[ADR 0027 rev 1](../../docs/decisions/0027-frontend-test-runners.md)'s; how to run a case is
[`../README.md`](../README.md)'s.

The recipe runs Playwright over three populations — the framework's own render specs under
`frontend/tests/render/`, each module's render spec beside its component, and each shared
component's render spec beside it in its folder under `frontend/src/lib/`, mounted through a
`.mock.svelte` beside the component — at each of the three
supported viewports, against a dev server running the production Vite configuration with the module
registry augmented by the tier's stubs. Each fixture is a configuration the test fulfils on the
`config.json` route, so one server serves every case and each test states the configuration it
asserts against.

Each seed below is applied to the working tree, the recipe run at the kiosk viewport, and the seed
reverted. `passed`/`failed` are the counts the run reported, the seed rows taken at `b2ab5fc`, the
weather rows re-taken at `0ab1ec4` against a module population of fourteen, and the must-pass row at
the tier as it stands. A seed that trips more than one read reports more than one failure, which is
why several rows name the reads they moved — a count that drops when a read is deleted is the first
sign the seed stopped covering it. A seed row's counts are read against the must-pass total of its
own run rather than against the row below it.

| Direction | Case | Input | Result |
|---|---|---|---|
| Must fail | Every region resolves to one cell of the frame | `placementStyle` returns `middle_center`'s placement whatever it is asked for | 2 failed, 4 passed — the disjointness and anchoring reads |
| Must fail | Every module is assembled into one region | the frame groups every placement under `top_bar` | 4 failed, 2 passed — occupancy, containment, disjointness and anchoring |
| Must fail | A region clips what leaves it | `overflow: hidden` on `.region` | 1 failed, 2 passed |
| Must fail | A region scrolls what leaves it | `overflow: auto` on `.region` | 1 failed, 2 passed |
| Must fail | A region clips by a route that is not `overflow` | `clip-path: inset(0)` on `.region` | 1 failed, 2 passed |
| Must fail | Content anchored to the wrong side of its region | the two axis properties in `placementStyle` crossed | 1 failed, 5 passed — the anchoring read |
| Must fail | A surface above the ceiling spelled outside sRGB | a stub grounded in `oklch(0.95 0 0)`, against the sRGB-only token reader | 1 failed, 9 passed |
| Must fail | Content is carried below full emission | `--emission-content: #ccc` | 2 failed |
| Must fail | A type step is fixed in device pixels | `--type-caption: 12px` | 3 failed |
| Must fail | The declared band is ignored | `edgeBandLength` returns `0px` whatever it is given | 4 failed (clearance), 3 failed 1 passed (depth) |
| Must fail | A band is compiled in where none is declared | `edgeBandLength` returns `3vh` for an absent depth | 1 failed, 3 passed |
| Must fail | Any emitting surface clears the ceiling | eight stub modules, one per device the ceiling refuses — a lit panel, a card's border, a region fill, an outline, a shadow scrim, the fill and the scrim spelled as gradients, and a ground spelled outside sRGB | each is a standing test rather than a reverted seed |
| Must fail | The weather drawn is the one its route answered with | the present temperature drawn as a constant instead of from the payload prop | 5 failed, 9 passed — the reading, the two-point, the freshness, the stale-reading and the unrecognised-sky reads |
| Must fail | The configured point drives the request | the registry's fetcher asking a fixed latitude and longitude instead of the placement's | 1 failed, 13 passed |
| Must fail | The three parts are drawn separably | one element carrying all three parts' hooks | 5 failed, 9 passed — the separability read and the four day-and-night reads |
| Must fail | An upstream-backed module stands down while the backend is gone | `{#if reachable}` around the module's content replaced by `{#if true}` | 1 failed, 13 passed |
| Must fail | The read timer stops while the backend is gone | the host effect's `!reachable` early return removed | 2 failed, 12 passed — the stand-down read and the stale-reading read |
| Must fail | The host re-reads on its own interval | the interval's callback emptied, leaving the mount read alone | 2 failed, 12 passed — the freshness read and the polling control |
| Must fail | A module with no reading yet draws a visible waiting state | the waiting line emptied of its text | 2 failed, 12 passed — the waiting read and the stale-reading read |
| Must fail | A failed module renders its route's own words | the host composing a failure message of its own | 1 failed, 13 passed |
| Must fail | A new reading replaces the one on screen | the host keeping the first reading once it has one | 1 failed, 13 passed |
| Must fail | The read cadence is the one the module owes | the host's read interval halved | 1 failed, 13 passed |
| Must fail | The read cadence is the one the module owes | the host's read interval doubled | 2 failed, 12 passed — the freshness read and the polling control |
| Must fail | An answer carrying no reason it can read still says something | the host rendering the missing reason as an empty string | 1 failed, 13 passed |
| Must fail | The present reading is drawn on the payload's side of the day | `skyGlyph` returning the day form whatever side it is handed | 2 failed, 12 passed — the present-reading and the hourly day-and-night reads |
| Must fail | Each hour is drawn on its own side of the day | the hourly mark drawn from the present reading's flag instead of the hour's | 1 failed, 13 passed |
| Must fail | A code carrying one mark for both sides draws it on both | the overcast code's night form set to a different mark from its day one | 1 failed, 13 passed |
| Must fail | A code the module has no mark for draws the not-available one | `skyGlyph`'s unmapped branch returning the clear-day mark instead of the not-available one | 1 failed, 13 passed |
| Must fail | A sky whose code is not recognised is put into no words | `describeSky`'s membership guard removed, leaving the banded fall-through | 1 failed, 13 passed |
| Must pass | The committed example configuration | `deploy/config.example.json` as shipped | 210 passed |
| Must fail | A top-level key the schema does not offer | `"unknown_key": true` added alongside `edge_band` and `modules` | 3 failed, 207 passed — `[data-frame]` never appears, the page routing to the configuration-error report instead |
| Must fail | A key the schema marks required, removed | the top-level `modules` array deleted, leaving `{"edge_band": 4}` | 3 failed, 207 passed — the same `[data-frame]` failure |
| Must pass | The example with its top-level keys reordered | `modules` moved before `edge_band` | 210 passed |
| Must pass | A different legal value for the same key | the clock placement's `region` changed from `top_bar` to `top_center` | 210 passed |
| Must pass | The tree as it stands | — | 210 passed across the three viewports |

**The example-configuration rows (#139) seed the shipped configuration itself, not application
code, and each is run over the full `just check-render` — all three viewports — rather than the
kiosk-only convention above.** What they cover is docs/CI.md § Deployment and bring-up's obligation
that a configuration the schema accepts renders in the page and mounts the modules it names, which
is a property of the input file, not a fault the tier's assertions need to be shown capable of
catching in isolation. The check reads no module's own data (every module route answers 503) and
asserts only what the frame mounted, off `[data-region]`'s `[data-modules]` token list — which is
what makes the fifth row legal: a placement's `region` is the schema's only `enum`-keyword field,
and the check's own assertions are derived from the example's `modules` array rather than pinned to
a specific region, so moving a placement to a different legal region is exercised rather than
excluded. Each row edits `deploy/config.example.json` in place and reverts with
`git checkout -- deploy/config.example.json`; verified at 0b03740.

**The emission seeds are tests rather than seeds.** Each device
TST045<!-- Emitting-surface test --> names is a stub module the emission spec places and then asserts
the scan reports, so the check's own fallibility is re-run on every CI run instead of being a
procedure somebody remembers. The legal direction runs beside them: the grouping vocabulary at its
stated emission, and the two things the exemption exists for — text at full emission and imagery
brighter than the ceiling — are placed together and asserted to leave the scan empty.

**The imagery exemption is load-bearing, and was not.** As first written it was dead code: removing
the `img, svg, video, canvas` branch entirely changed no outcome, because the scan reads CSS surfaces
and an image's own painted pixels are not one, so the fixture's `<img>` had nothing measurable on it.
The claim in TST045's<!-- Emitting-surface test --> text — that the two must-pass cases are what a
scan dropping the exemption would fail — was therefore false for the imagery half. `BrightImage.svelte` now carries its bright
field as a `background-color` on the `img`, which is what the scan can read; removing the exemption
now turns the legal run red naming `bright-image`, seeded and confirmed. What stays unmeasured, and
is stated rather than implied: an image's own pixels. Imagery is exempt **by element type**, so a
dark `<img>` and a blinding one are treated alike.

**The weather rows are counted within that module's own fourteen at the kiosk viewport**, each seed
being applied to one file and the rest of the tier being unable to see it. Each was applied, run and
reverted, and the tier re-run clean afterwards — an earlier pass of these left one seed in place
across the runs that followed it and inflated their counts, which the revert check is there to catch.
The seeds sit in three places, because the work does: the module draws, the shell's per-placement host
reads, and the registry says what to read.

**What the tier does not reach here is the request deadline.** A read that never settles is bounded by
a real-time `AbortSignal.timeout`, which the driven clock does not advance, so the flip from waiting to
unavailable on a hung request costs real seconds the tier will not spend. The undeclared-status row
above exercises the same constant and the same branch by the other route into it; the deadline itself
is unmeasured and stated so rather than implied.

**A driven clock makes the page flap between reachable and gone, and one seed passed on it.** The
host-polling seed above — the read interval left in place and its callback emptied — passed the
whole tier as first written, and the freshness read went on going green with a read interval set sixty
times longer than the case advanced. Neither could have failed. Advancing the clock in one jump fires
every timer in the span before any ask those timers issued resolves, so each of the page shell's
liveness asks meets its own `AbortSignal.timeout` deadline unanswered; the shell reads the backend as
gone and then back, and a module fed by the backend stands down and re-reads across every one of
those. Measured: over five driven minutes a display with no working poll at all still refetched seven
times, and the value on screen changed each time — so the case was reading a remount and calling it a
poll.

**What takes the flap to nil is answering the liveness ask inside the page.** Stepping
`advanceHostClock` by less than that deadline was the first fix and it does not hold under
contention: an answer travelling out to a `page.route` handler and back travels in real time, while
the deadline it is measured against is read off the driven clock, so a loaded machine strands it
however short the step is. Measured under twelve busy loops on eight cores, the freshness case
(TST061<!-- The weather shown follows its source inside the freshness bound -->) run
`--repeat-each=10 --workers=8`: **22 failures of 60** with the route stub, **0 of 90** with
`serveLiveness` patching `window.fetch` in the page, where the answer settles in a microtask of the
clock the deadline is read from. The step stays short for the other half of the reason — a module's
own read *is* answered from a route, and is held to the deadline the shell gives one read. The
freshness case also asserts that the new reading was *asked for*, since a case reading only the value
on screen cannot tell the two mechanisms apart. This is a property of the page shell rather than of
any module, so the next upstream-backed module meets it too.

**Colour is resolved by painting, not by parsing.** Each computed value is filled into a 1×1 canvas
over black and the pixel read back. The first form of this scan matched `rgb()`/`rgba()` with a
regular expression, which silently skipped every colour space Chrome preserves in computed style —
measured: `oklch(0.95 0 0)`, `color-mix(…)` (serialised `color(srgb …)`), `color(display-p3 …)` and
`lab(…)` all pass through unmatched, so a surface at ≈89% relative luminance was not mis-measured but
**not measured at all**. Painting also composites alpha against the ground the page actually draws
on, for free. A token the canvas cannot resolve, and a drawn value yielding no colour token, are each
reported as `unreadable` and asserted empty — a failure, never a skip.

**Defects the seeds found in the page rather than in the tests**, each fixed before the tier went
green.

- **Every region anchored its content to the wrong axis.** `.region` is a column flex container, in
  which `justify-content` is the *vertical* axis and `align-items` the *horizontal* one — the
  opposite of what the placement fields were documented as, so `top_right` hugged the left of its
  column, `bottom_left` the right, and both bars and both thirds sat in a corner instead of centred.
  The containment read passed throughout, a left-aligned stub being inside its right-hand region.
  Fixed by naming the fields for the axes rather than for the properties, and the anchoring read
  above now asserts a *side* — derived from what each region's name means, not from the placement map,
  which would compare that map against itself.

- **A region grew to its content instead of holding its track**, so nothing ever overflowed and the
  band's own box ran 4826px down a 1080px display. Two causes: a grid item's automatic minimum is its
  content, and in an auto-height grid an `fr` track is sized to its content rather than to a share of
  the container. Fixed by `min-height: 0` on the region and a definite `height: 100vh` on the frame.
- **The type-size read counted text nobody sees.** `document.querySelectorAll('*')` reaches `head`,
  so the document title and every injected stylesheet's source were being measured — each at the
  16px UA default, which sits above the floor and so passed while measuring the wrong thing. Fixed by
  reading only elements the page renders.
- **Two of the three assertions carrying the clipping clause could not fail.** One compared the
  *document's* scroll height against a *region's* height (`1080 > 360` whatever the page did); the
  other compared a viewport-absolute `bottom` against a *height*, a frame-of-reference mismatch. With
  both inert, the clause rested on reading `overflow === 'visible'` — a *declared* value, which is
  the one thing ADR 0027 rev 1 says this tier exists not to depend on. Replaced by hit-testing below
  the region's own bottom edge: `document.elementFromPoint` returns the module's content when it
  overflows and the frame behind it when it is clipped or scrolled. That survives `overflow: hidden`,
  `overflow: auto` **and** `clip-path`, none of which the declared read caught, all three seeded above.
- **A fixture asserted the wrong obligation.**
  TST035's<!-- Viewport-driven layout render test --> fixture put the whole type scale in a third
  it does not fit, so the containment read failed on a page overflowing exactly as
  SRS031<!-- Content too large for its region overflows --> obliges. That item's own fixture is the
  one that overflows; this one fits, which is what its text asks for.

**A `background-image` carrying no colour is reported, and wants a person.** The scan reads colour
tokens, so a gradient is measured stop by stop while `url(...)` imagery yields none — that value is
returned as `unreadable` and fails, rather than passing as though it had been judged. This is
deliberate and it is where a module author under #12 first module end-to-end will meet the check: a
picture drawn behind a block of text is exactly the call
SRS030's<!-- Only content is rendered above the emission ceiling --> own
`verification-justification` says the check cannot make — above the ceiling it "must still decide
whether a surface is text or imagery rendered as content". The message names the element and the
value; deciding whether that image is content or decoration is the author's, and if it is content it
belongs in an element the imagery exemption reaches rather than behind one.

**What it does not catch.** The obligations quantify over every viewport and every resolution the
display supports while this renders three, so a layout that first overlaps, or a step that first
drops below the floor, at an unsampled size passes. Nothing here reaches what the panel emits or what
a viewer sees over the reflected room: backlight, gamma and the half-silvered surface all lie past
the value read. The scan reads only what the page renders — an element hidden by `display: none` or
`visibility: hidden` is skipped, so a surface above the ceiling that is revealed by a later state
change is unjudged until something renders it.
