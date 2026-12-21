# Camping — UI design spec

How the camping module composes its content on the display. This is the visual half of the module's
specification — the composition the module's component is built to and reviewed against. It states
composition — where each element sits, at what step, and how the groups are set apart — and traces
each choice to the obligation it realises.

![Three camping cards in the bottom row of the display: the Split Mountain Group Campground photo turn, its text turn with two paragraphs split by a divider, and a closed card reading NO CAMPGROUNDS RIGHT NOW.](./camping-composition.png)

*Rendered at the kiosk viewport (1920×1080) with the bundled Inter face and an `edge_band` of 3, the
kiosk's configured depth on 2026-12-10, which makes the band 32.4 px. The placement is
illustrative: where the module goes is the configuration's, not this spec's. The left and middle cards
are one campground's two consecutive turns, segments 1 and 2 of a 16-segment bar (twice the default
count of 8). The right card is a separate reading, drawn beside them so the three can be read
against each other, which is why they touch where one placed module's card never would. The cards are
drawn by the render's own mock in the shared card's form that _What this spec needs of the shared
card_ names.
The campground and park names and both paragraphs are the National Park Service records' published
text, authored by the NPS and so a public-domain US federal work; they are not live data. The
photograph is a stand-in of the place rather than the campground: the Wikimedia Commons file "Close
view of Split Mountain, Dinosaur National Monument, 2009.jpg" by DimiTalen, released under CC0 1.0. The
closed card carries this spec's proposed nothing-to-show sentence (_States_, below). The PNG is reduced
to 256 colours to stay under the repository's file-size limit.*

It is **not** a requirement. Composition is deliberately outside the requirements tree (the
[display design study](../../../../docs/design/display-design-study.md), *What belongs in the
specification*); what the tree owns is the behaviour, which the *Realises* column in *What each
choice realises* below traces each composition choice to. Where this spec and the
[display styling contract](../../../../docs/contracts/display-styling-contract.md) meet, the contract
owns the shared design language (the type and spacing scales, the emission rule, the card and
grouping vocabulary) and this spec owns only how this module reaches for it. Its card, marquee and
progress bar are the shared ones — [`Card`](../../lib/card/Card.svelte),
[`marquee-clock`](../../lib/marquee/marquee-clock.ts) and
[`ProgressBar`](../../lib/progress-bar/ProgressBar.svelte) — not restyled here.

**What this spec needs of the shared card.** The card needs a foot slot that
sits outside what its `status` hides, so the rotation bar stays drawn on the closed card. The bar needs
to draw a `capacity` of segments and hide those past the count, so a reply carrying fewer campgrounds
adds no element. And the card needs to take the height its region gives it, the body giving height up.
These are `Card`'s `footer` and fill-the-height form and `ProgressBar`'s `capacity`, added by ticket
628 "Crafting module, phase 3: implementation"; every figure below is measured against that form.

## The rulings this composition rests on

Stated here so the spec reads whole.

- **A mood board, not a planner**. Travel-trailer and RV campgrounds from across the
  country, for inspiration only. Nowhere on the card is anything
  SYS013<!-- A viewer can see a sample of trailer and RV campgrounds, drawn afresh on an interval, without looking elsewhere -->'s
  rationale rules out.
- **Two turns per campground**: its photos, then one card carrying the park's
  description above the campground's own.
- **The viewer can tell the campground, the park and the state**, on both turns, none of
  them cut off: a two-line header, the campground over the park and state.
- **Campground names lose the National Park Service's administrative tails**: a trailing
  parenthetical such as "(Reservations Required)", a " - …" suffix, and ", Milepost …".
- **The photo turn cycles the campground's photos**, a new one about every 7 seconds, up
  to 6 by default, in the order the source's list names them; a campground with fewer shows what it
  has, each held longer.
- **The turn interval is a setting with a floor**: the longer of the time the widest header line
  takes to scroll and the photo count times a comfortable hold (*The turn floor*). What a deployer
  may set, and what an omitted interval becomes, is
  SRS092's<!-- A deployer sets how many campgrounds the camping module shows, how many photos each and how long each is shown, no shorter than its turns need, and no other value -->.
- **One card, in the shared card language**, at the crafting card's footprint.
- **A failed module, or a read with no campground to show, borrows the closed park card's look**,
  carrying the message it is handed.
- **The text turn sets its paragraphs at the section-header size, mixed case, normal weight**,
  the styling contract's `prose` step.
- **The module is placed in any region**. Content grows, and content that overflows its
  region overflows rather than being clipped; a placement that leaves it room is the configuration
  author's.

## The reading — one card, two turns per campground

One campground is on the display at a time, as one **card**: a two-line header, a body and a rotation
bar, stacked in the shared card's chrome. Each campground takes two turns, its **photo turn** then its
**text turn**, and after the configured interval the card moves to the next turn in the
rotation; nothing moves except what is in the card.

| Zone | What it holds |
|---|---|
| header | the campground, then the park and state, each on its own line, over the shared card's dim divider |
| body | on the photo turn, the campground's photographs one at a time; on the text turn, the park's paragraph and the campground's paragraph, split by a dim divider |
| foot | the rotation bar: one segment per turn in the rotation, the current one lit |

The card is the display's bordered, rounded treatment for one self-contained reading:
`--emission-stroke` at `--divider-stroke-width × 2` with a `--space-sm` radius, the shared `.card`
chrome in [`app.css`](../../app.css). Both bodies are drawn on every turn and occupy one box; the one
not current is hidden, so a turn changing neither adds nor removes an element.

After the first reading, and after the backend comes back from an outage, the rotation starts at its
first turn, so the card opens on a campground's photo and never mid-way on a description.

## Placement and shape

One card per module is supported, so a display places this module at most once.

The module composes the same card in every region; the region decides how much of it there is room
for. The roster has three shapes of region
([ADR 0025 rev 4](../../../../docs/decisions/0025-display-region-roster.md); the frame's tracks are
in [`regions.ts`](../../lib/regions.ts)). The figures below are measured from a render at the kiosk
viewport and an `edge_band` of 3. **Every campground count, text width and text height in this spec
comes from one read of the National Park Service's campgrounds and parks APIs on 2026-12-10**: the 326
campgrounds whose `accessibility` allows trailers or RVs and that carry a photo and their own
description, set in a real card. Nothing re-checks them; a later read re-derives them by the same
filter.

**The card is one frame column wide** — 618.4 px outer, 582.0 px inside the shared card's padding and
border — **in every region**. A column region is exactly that wide, so the card fills it. A full-width
region does not stretch the card: it stays a column wide and sits at the region's anchor.
A column is a third of the viewport's width less the edge band on each side, and the card's padding
and border are the same at any band, so the widest card is at the kiosk viewport with no edge band:
a 640.0 px column, 603.6 px inside, and a column body of 603.6 × 578.6. That is the largest photo
body the card draws at the supported viewports, the two desktop viewports giving narrower columns;
it is derived from the frame's column width rather than rendered.

**The card keeps a one-line-header card's footprint.** The header's second line takes its height from
the body rather than adding to the card: in a column the body is as tall as the card's inner width,
less the second line's own height. That keeps a camping card and a crafting card the same size beside
each other.

| Shape | Regions | Card (outer) | Header band | Body | Worst text turn |
|---|---|---|---|---|---|
| Column | `top_left`, `top_center`, `top_right`, `bottom_left`, `bottom_center`, `bottom_right` | 618.4 × 665.6 | 60.4 | **582.0 × 557.0** | fits, 25.2 px spare |
| Bar | `top_bar`, `bottom_bar` | 618.4 × 665.6, at the region's anchor | 60.4 | **582.0 × 557.0** | fits, 25.2 px spare |
| Third, at its tallest (338.4) | `upper_third`, `middle_center`, `lower_third` | 618.4 × 338.4 | 60.4 | **582.0 × 229.8** | **overflows, 302.0 px** |

- **Column.** The height is the card's own, the same for every campground and on both turns: the
  card's border (2 × 2 px), padding (2 × `--space-sm`), the two-line header band (line 1 29.0 px, line
  2 25.0 px, `--space-xs` and the divider), two `--space-sm` gaps, the body and the 1 px bar.
- **Bar.** A bar grows to its content, so the card is the same as in a column.
- **Third.** The frame sets the height, and the card takes it; only the body gives height up. Below
  what the card's chrome needs (108.6 px) the frame decides.
  - The photo turn fills the 582.0 × 229.8 body by the same crop as everywhere.
  - **The text turn overflows its body in a third for 317 of the 326 campgrounds**: only 9 fit the
    229.8 px. The Split Mountain pairing in the render needs 504.1 px, 274.3 px past the body, and the
    tallest record needs 531.8 px, 302.0 px past it.
  - The text **overflows rather than being clipped**, out of the card and across whatever the frame
    lays out below it, as
    SRS031<!-- Content too large for its region overflows --> has content do. No overflow mechanism
    is drawn and no region is ruled out: a placement that leaves the text turn room is the
    configuration's (*The rulings this composition rests on*).
- **Elsewhere than a third**, the card keeps its own height, whatever the other modules in the frame
  leave.

### The worst text turn

The fit verdicts above rest on the **tallest text turn in the dataset**, McBride Canyon and Mullinaw
Creek Campgrounds (Lake Meredith National Recreation Area): its two paragraphs set as 8 + 10 lines and
need 531.8 px. The render shows Split Mountain Group Campground (Dinosaur National Monument), the
longest pairing by characters at 909, which sets as 7 + 10 lines in 504.1 px — 17 lines is where about
twenty records land, and 18 is McBride Canyon's alone. In a column or bar Split Mountain has 52.9 px
to spare, against the tallest's 25.2 px in the table above, a little under one 27.7 px line.

## The card, top to bottom

### Header — the campground, then the park

Two lines, left-aligned whatever the region's anchor (the card fills its own width, so the anchor only
moves the card), both above the shared card's divider, `--space-xs` over a `--divider-stroke-width`
dim rule — the label-over-rule idiom the whole display shares. The header is the same on both of a
campground's turns, so the divider never moves.

- **Line 1, the campground** — at the `body` step, **uppercase and tracked** through the shared
  `section-label` idiom, at `--type-section-header-weight`, as a park card's name and a crafting card's
  title are. It shows the name with its administrative tail trimmed (the ruling above), as
  SRS097<!-- Each campground the camping module shows is shown as the place it is, and nothing else -->
  asks; the backend trims it and the frontend trims nothing. **The rule**: surrounding whitespace
  is removed, then, in turn until none remains, a final parenthetical, a dash with whitespace on each
  side and all that follows it, and a comma followed by "Milepost" in any letter case and all that
  follows it; a name the removals would leave empty is shown as published.
- **Line 2, the park and state** — `Dinosaur National Monument · UT`: the park's full name as the
  National Park Service writes it, then ` · ` and the state's two-letter code where the reading
  carries one. **The state** is that of the campground's own physical address where it has one,
  else its park's where the park lies in exactly one state, else none; a mailing address is never
  read for it. Where there is none (one campground in the records measured, in a park spanning two
  states), the line is the park alone. It is set in a park card's hours style — the section-header
  size (1.9vh), **mixed case**, at `--type-body-weight` — the quieter peer under the title, as the
  hours line is beside a park's name. Park names are written out in full, never abbreviated: "NRA" or
  "NHP" mean nothing to a general viewer.

**A line wider than the card scrolls to reveal itself**, each in its own clipping column, held at
home, scrolled left to its end, held there and returned home, with no ellipsis — the shared
[marquee clock](../../lib/marquee/marquee-clock.ts), one clock for the module, restarted on the tick
that changes the turn. A line that fits is left static. In the 582.0 px room:

- **Line 1** is static for 317. Nine scroll, the widest **McBride Canyon and Mullinaw Creek
  Campgrounds** at 828.3 px, an overflow of 246.3 px; the next is Black Canyon Group and Equestrian
  Campground, 226.5 px.
- **Line 2** is static for all 326. The widest is **Craters Of The Moon National Monument & Preserve ·
  ID** at 556.0 px, 26.0 px to spare.

### Body, photo turn — the campground's photographs

The campground's photographs, one at a time, in full colour and not dimmed, filling the body: **cropped
to fill**, never letterboxed or squeezed (`object-fit: cover`, anchored at the centre). In a column a
landscape shot loses its sides; in a third's wide body it shows a centre strip. The photograph sits
inside the card's padding and does not bleed to the border, and nothing is drawn over it.

**Photo steps.** A campground carrying *k* photos — never more than the configured photo count *p*,
and fewer where it has fewer — shows each once, in the order handed, for the interval ÷ *k*; one photo
holds the whole turn. Since *k* ≤ *p*, each photo is held at least the interval ÷ *p*. A step moves
neither the bar, which counts turns, nor the header, which names the same campground all turn.

**A step is a cut.** The new photograph replaces the old one on one frame, as a crafting card's turn
and a park card's rotation change. The change from the photo turn to the text turn has to be a cut,
because a fade would dim the text, which SRS032<!-- Readable text is carried at full emission -->
keeps at full emission; a crossfade on the photo steps alone would give the card two ways of changing.
A cut also keeps the body to one image element on every turn and every step, whatever the photo count.

**The comfortable hold, H = 6 s** — the shortest time one photograph is held. It is a design figure,
not a measurement: no geometry measures comfort.

- The ruled "a new one about every 7 seconds" is the **default** pace — 45 s over 6 photos is 7.5 s.
  H is the **shortest** pace the configuration may reach, so it sits a little under that, and the
  default stays visibly above the floor it sets.
- **5 s was set aside**: a picture changing every 5 s on a calm wall reads as a slideshow ticking
  over, and a viewer glancing up mid-hold gets a couple of seconds before it changes.
- **7 s and 7.5 s were set aside**: that is the default pace rather than a minimum. At 7.5 s the 45 s
  default sits exactly on its own floor; at 7 s it clears it by 3 s.
- H must not exceed 7.5 s, or the default interval and the default photo count refuse each other.

### Body, text turn — the two descriptions

The park's paragraph, a dim divider, then the campground's paragraph: running text at the contract's
**`prose` step** — `--type-prose`, `--type-prose-weight` and `--type-prose-line-height`. The divider
is `--divider-stroke-width` at `--emission-stroke`, `--space-md` from the paragraph on each side. The
text is left-aligned and ragged right whatever the region's anchor, and the block of paragraphs is
**centred vertically** in the body.

**Why 1.35.** Line-heights from 1.30 to 1.50 were set against the 326 in a column's 557.0 px body; the
line breaks do not change with line-height, since the width is fixed. 1.35 is the most open leading at
which every record fits with margin, close to a line for the tallest (*Placement and shape*). At 1.40
the tallest fits by 6.7 px, so one word wrapping differently in a revised paragraph would overflow it;
at 1.45 and above it overflows. At 1.30 the text is tighter than the fit needs, and leading is what
helps a paragraph read across a room.

**A park with no description.** Where the park's paragraph is empty (Yellowstone, twelve campgrounds),
the campground's paragraph is drawn alone: the park paragraph and its divider are hidden, not removed,
and nothing stands in their place. The lone paragraph is **centred** in the body by the same rule as
the pair — the block is centred whatever it holds — rather than pinned to the top, which would leave
some 300 px of empty card under it reading as something missing. The tallest lone paragraph is
249.2 px. The campground keeps both its turns.

### Foot — the rotation bar

The shared progress bar, as it is: one `flex: 1` segment per turn in the rotation — two per
campground — separated by `--space-xs`, the current segment lit at `--emission-content` and the rest at
`--emission-stroke`, `--divider-stroke-width` thick. It draws a capacity of twice the configured
count and hides the segments past the reading's own turns, so a reading that carries fewer campgrounds
than configured shows only theirs, with no placeholder. At the default count of 8 the bar is 16
segments of 31.3 px each in 582.0 px, and at 48 a segment is 6.8 px: a rotation larger than about 48
turns reads as dots rather than segments, which is what holds the count of places at 24
(SRS092<!-- A deployer sets how many campgrounds the camping module shows, how many photos each and how long each is shown, no shorter than its turns need, and no other value -->).

## The turn floor

The rotation interval is a configuration key with a floor, the longer of two times:

- **M, the marquee reveal** — the time the widest header line needs to scroll to its end with both
  holds: `HOLD_HOME_S + HOLD_END_S + overflow ÷ MARQUEE_PX_PER_S` (2 s, 2 s and 30 px/s in
  [`marquee-clock.ts`](../../lib/marquee/marquee-clock.ts)), over line 1 and line 2 alike. Line 1 sets
  it in the records measured, **McBride Canyon and Mullinaw Creek Campgrounds**: 2 + 2 + 246.3 ÷ 30
  = **12.21 s**. Line 2 scrolls for no campground and adds nothing.
- **p × H, the photo holds** — the configured photo count *p* (default 6) times the comfortable hold H
  (*Body, photo turn*).

`floor(p) = max(M, p × H)`. The photos take over from the marquee above *p* = M ÷ H = 2.04:

| photos *p* | 1 | 2 | 3 | 4 | 5 | 6 (default) |
|---|---|---|---|---|---|---|
| floor | 12.21 s (M) | 12.21 s (M) | 18 s | 24 s | 30 s | **36 s** |

The rule holds for every photo count the configuration admits; the photo count's ceiling is
SRS092's<!-- A deployer sets how many campgrounds the camping module shows, how many photos each and how long each is shown, no shorter than its turns need, and no other value -->. At the defaults — 6 photos and a 45 s interval — the floor is 36 s, 9 s under the default.

M is measured over the names as trimmed by the rule under *Header*, which shortens 18 of the 326
names and leaves the widest whole, so M is 12.21 s under it. That there is a floor, the time a
campground's turns need, is
SRS092<!-- A deployer sets how many campgrounds the camping module shows, how many photos each and how long each is shown, no shorter than its turns need, and no other value -->'s;
its two figures are this spec's, M from this section and H from *Body, photo turn*.

## Type and spacing

Every element takes a named step from the styling contract's type scale; none is a one-off size. Steps
are provisional against the deployed panel and confirmed in situ, not on a monitor (the contract's
calibrated bounds).

| Element | Step |
|---|---|
| campground (header line 1) | `body` (uppercase, tracked), at `--type-section-header-weight` |
| park and state (header line 2) | `section-header` size, mixed case, at `--type-body-weight` — a park card's hours style |
| the two descriptions | `prose` |
| closed-card message | `body` (uppercase, tracked), at `--type-section-header-weight` — the shared card's status |
| loading line | `body` |

Within a card, the header, the body and the bar are set apart by `sm`, the shared card's own gap; the
header's second line sits directly under its first and `xs` above the divider; the two paragraphs are
`md` from their divider; the card's padding is `sm` above and below and `md` at the sides. The card's
outer width is one frame column (*Placement and shape*).

## Grouping, and coherence with the rest of the display

Hierarchy is carried by size, weight and position only — never by dimming or colour (the contract's
emission rule). Every word on the card is drawn at `--emission-content`; the only dim marks are the
header divider, the divider between the paragraphs, the card outline and the bar's unlit segments, all
`--emission-stroke` below the emission ceiling. The photograph is the one thing on the card whose
colours are its own.

**The card's outline is a stated exception to the styling contract's grouping rule.** The rule
reserves an outline for a region that stacks two or more independently-labelled items, and says a
single module's content "does not earn one on density alone". Camping is one card, one reading, and
earns its outline on a ruling instead — one card in the display's shared card language — not
on the rule. Inside the card, the divider between the park's paragraph and the campground's is the
lighter device the rule prefers.

The coherence device is the shared one: the shared card, the shared dim-stroke divider weight, the
uppercase-tracked label idiom for a name, a park card's hours style for the quieter line, and the shared
marquee and bar.

## States

The module is upstream-backed, so it draws each state its reading can be in, in the viewer's language,
never a blank region (the styling contract; the
[module contract](../../../../docs/contracts/module-contract.md)):

- **Campgrounds** — the composition above.
- **Not yet read** — a plain line, *Reading campgrounds…*, at the `body` step, left-aligned whatever
  the region's anchor, with no card. A module asked for but unanswered is neither a reading nor a
  failure.
- **Some place answered, none with a campground** — the **closed card**, below, as the rotation's
  only turn. This is not *Unavailable*, below: there no place the read asked for answered at all,
  while here at least one place answered, as having none or with a failure, and none with a
  campground. The card is worded by the cause the first place asked met, this spec's choice of which
  cause speaks for the read: *Campgrounds unavailable* where the source or that campground's photos
  did not answer; *No campgrounds right now* where it came back with none, no eligible campground
  being left to draw; and *Campgrounds not loaded* where it was not answered, as on a cold start
  while the backend is still filling. When a read is this failure, and its drawing as the only turn,
  are
  SRS102<!-- A failure costs the camping card only what failed, and in a read in which any place comes back the card says why if and only if none has a campground -->'s.
  Set as the status, *No campgrounds right now* is one line, 449.4 px of the 582.0 px room. The other
  two are not measured in this spec; the closed card wraps a long message within the card, so no
  width is obliged of them.
- **Unavailable** — no place the read asked for came back, with a campground or as having none. The
  same **closed card**, with the first failure's message exactly as the module is handed it. Its
  wording is the framework's, the same for every module, which ticket 674 "Plain-language failure
  messages for every module" rewords; the card carries whatever it is handed.
- **Backend unreachable** — the module stands down and renders nothing; the page reports the one
  outage for the whole display (the module contract, *an unavailable module and an unreachable backend
  are different states*). This is not the module's own state to draw.

### The closed card

The **closed park card's look** — the shared card's `status` form, which draws the card at the
footprint of a live one with its content hidden and the status over it. What differs from a live card:

- **The header band and divider are kept, empty**, holding both lines' height, so the card is the size
  of a live card and its divider does not move.
- **The message is the card's only text**, in the status's label slot where a park card shows
  `Closed`, centred over the body at the `body` step, uppercase and tracked as the shared card sets its
  status. A long message wraps within the card. There is no module label beside it.
- **No icon.** Camping has no identity glyph.
- **One turn, one segment.** The closed card is the rotation's only turn, and the bar stays drawn with
  its one segment lit, in the foot slot outside what the status hides.

## What each choice realises

The composition choices this spec makes, each traced to the obligation the requirements tree writes
for it, whether one of the module's own requirements or a framework obligation.

| Composition choice | Realises |
|---|---|
| the card carries a campground's name, park and state, photos and descriptions, and nothing else | SRS097<!-- Each campground the camping module shows is shown as the place it is, and nothing else --> |
| one card, two turns per campground, cycling through its campgrounds in place | SRS107<!-- The camping module shows its campgrounds one at a time at the configured interval, each with its photos and descriptions shown and its whole name brought into view within it, a read neither restarting nor holding the rotation --> |
| a two-line header naming the campground, then the park and state, on both turns | SRS097<!-- Each campground the camping module shows is shown as the place it is, and nothing else --> |
| a header line too wide for the card scrolls to reveal itself, once per turn | SRS107<!-- The camping module shows its campgrounds one at a time at the configured interval, each with its photos and descriptions shown and its whole name brought into view within it, a read neither restarting nor holding the rotation --> |
| the interval has a floor, the longer of the marquee reveal and the photo holds (*The turn floor*) | SRS092<!-- A deployer sets how many campgrounds the camping module shows, how many photos each and how long each is shown, no shorter than its turns need, and no other value --> |
| the photographs in full colour filling the body, cropped to fill, one at a time by a cut | SRS107<!-- The camping module shows its campgrounds one at a time at the configured interval, each with its photos and descriptions shown and its whole name brought into view within it, a read neither restarting nor holding the rotation --> / SRS030<!-- Only content is rendered above the emission ceiling --> |
| the two descriptions on the text turn, split by a divider; a lone paragraph where the park has none | SRS097<!-- Each campground the camping module shows is shown as the place it is, and nothing else --> |
| a rotation bar of one segment per turn, the current one lit | SRS107<!-- The camping module shows its campgrounds one at a time at the configured interval, each with its photos and descriptions shown and its whole name brought into view within it, a read neither restarting nor holding the rotation --> |
| a read with no campground shows the closed card, worded by cause, as the only turn | SRS102<!-- A failure costs the camping card only what failed, and in a read in which any place comes back the card says why if and only if none has a campground --> |
| the card is one column wide, filling a column region and at the anchor of a full-width one | SRS017<!-- Full-screen assembly at kiosk; reflow, no horizontal scroll, at narrower widths --> |
| in a third or a shared region the card takes the height it is given, and text past the body overflows | SRS017<!-- Full-screen assembly at kiosk; reflow, no horizontal scroll, at narrower widths --> / SRS031<!-- Content too large for its region overflows --> |
| the loading line, the closed card for Unavailable, and standing down when the backend is unreachable | SRS001<!-- A failed module shows why, and only that module --> / SRS026<!-- The display says when the backend is gone --> |
| full-white text, dim strokes only, hierarchy by size and weight | SRS032<!-- Readable text is carried at full emission --> / SRS030<!-- Only content is rendered above the emission ceiling --> |
| every type step at or above the type-size floor | SRS033<!-- Text holds a minimum size against the display, at every resolution --> |

## To confirm in situ

Confirmed against a photograph of the deployed display, not a monitor (the design study):

- the **comfortable hold** and the **cut** between photographs: whether a photograph changing at
  that pace reads as calm across the room, or as a slideshow ticking over;
- the **running prose** at the `prose` step — sustained reading at the lightest weight on the glass
  and at the section-header size;
- the **park line** at the section-header size and weight 600, under a bolder, larger title;
- the **rotation bar**, the **card outline** and the **paragraph divider** — thin marks, the first thing
  a bright reflection dissolves; the bar's lit segment is the only sign of progress;
- a **bright photograph**: how large a patch of light a body that fills a column throws on the mirror;
- the **header scroll** of the nine names that need it, at the deployed viewing distance;
- the type steps against the type-size floor at the deployed viewing distance.
