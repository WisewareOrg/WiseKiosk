# Crafting — UI design spec

How the crafting module composes its content on the display. This is the visual half of the module's
specification — the composition the module's component is built to and reviewed against. It states
composition — where each element sits, at what step, and how the groups are set apart — and traces
each choice to the obligation it realises.

![Reference render of the crafting module in the bottom row of the display: at the left a closed theme-park card, a park icon and park name with hours above a dim divider and the word CLOSED under a park icon; in the middle column a crafting card with an empty header band over its divider, the words SEWING FEED UNAVAILABLE centred in a black body and a nine-segment bar at its foot with the second segment lit; at the right a crafting card whose header reads MAGICAL QUILT: ENGLISH PAPER PIECING, cut off at the card's edge, over a square full-colour photograph of a red and white quilt, with the same nine-segment bar and the third segment lit.](./crafting-composition.png)

*Rendered at the kiosk viewport (1920×1080) with the bundled Inter face and the live configuration's
`edge_band` of 3, which makes a column 618.4 px wide. The closed park card is the real
[park wait-times](../park_wait_times/README.md) component drawn from a stubbed reply in which every
ride of one park is closed, so the park's name, hours and rides are not live data. The two crafting
cards are one card drawn in two states, side by side so they can be read against each other, which is
why they touch where one placed module's card never would. Their placement is illustrative, as park's
is — where the module goes is the configuration's, not this spec's — and so is their rotation: nine
turns, which is four items from each of two feeds and one failed-feed card, with the failed card in
its feed's place, as the turns interleave (*The failed-feed card*, below). The live
card is held at the start of its title's scroll. The failed card's bar is drawn by the render's mock;
in the module the shared card's footer, which its status does not hide, draws it (*The failed-feed
card*, below). The title is a real feed title; the photograph is a stand-in, the Wikimedia Commons
file "Mary Harris quilt Crystal Bridges Art Museum.jpg" by MauraWen, released under CC0 1.0. The PNG
is reduced to 256 colours to stay under the repository's file-size limit.*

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

## The decisions this composition rests on

Stated here so the spec reads whole.

- **One card, in the wait-times card language**. The module is a single card that
  changes what it shows in place, one project at a time, drawn with the shared card's outline,
  header divider and footer bar.
- **The header is the project's title**, scrolling above the divider. It carries no
  craft icon, craft name or category, and nowhere on the card is there a source name, a QR code or a
  link.
- **The photo is shown in full colour, as published, not dimmed**. Imagery presented as
  content is admitted above the emission ceiling by SRS030<!-- Only content is rendered above the emission ceiling -->;
  how bright a photograph is on the glass is a property of the photograph and of the region the
  operator gives it, not a limit this spec sets.
- **A failed feed borrows the closed park card's look**, carrying a short
  plain-language reason as its text, in place of that feed's turns; it takes one turn and one
  progress segment.
- **The progress bar is the shared bar as it is**: the current segment lit, one pixel
  thick.
- **The failed card keeps its header band and divider, empty, holding the title line's height; the
  reason is the card's only text; the rotation bar stays drawn on the failed turn and steps onto its
  segment**.
- **In a third the card takes the height the frame gives it, and the photo fills what the header and
  bar leave; in every other region the card keeps its own height**, whatever the other modules in the
  frame leave.
- **The module composes inside whatever region it is handed** and does not choose or
  size its place on the display; a sensible configuration is the operator's responsibility.

## The reading — one card, cycling in place

One project is on the display at a time, as one **card**: a header, a photograph and a rotation bar,
stacked in the shared card's chrome. After the configured interval the card shows the next project in
the rotation, which interleaves the feeds (knitting, sewing, quilting, knitting, and so on);
nothing moves except what is in the card.

| Zone | What it holds |
|---|---|
| header | the project's title, one line, left-aligned, over the shared card's dim divider |
| body | the project's photograph, full colour, filling the card's width |
| foot | the rotation bar: one segment per item in the rotation, the current one lit |

The card is the display's bordered, rounded treatment for one self-contained reading, as the wait-times
card is: `--emission-stroke` at `--divider-stroke-width × 2` with a `--space-sm` radius, the
shared `.card` chrome in [`app.css`](../../app.css). The card is **not** a separate chrome of the
module's: it differs from park's only in what fills it.

## Placement and shape

One card per module is supported, so a display places this module at most once.

The module composes the same card in every region; the region decides how much of it there is room
for. The roster has three shapes of region
([ADR 0025 rev 4](../../../../docs/decisions/0025-display-region-roster.md); the frame's tracks are
in [`regions.ts`](../../lib/regions.ts)), and the figures below are measured from a render at the
kiosk viewport and the live `edge_band` of 3 (a 32.4 px band, so the frame's inner width is 1855.2 px
and a column is 618.4 px).

**The card is one frame column wide** — 618.4 px outer, 582.0 px inside the shared card's padding and
border — **in every region**. A column region is exactly that wide, so the card fills it. A
full-width region does not stretch the card: it stays a column wide and sits at the region's centre
anchor, as every full-width region is anchored.

- **Column** — `top_left`, `top_center`, `top_right`, `bottom_left`, `bottom_center`, `bottom_right`.
  The height is the card's own: the body is **square**, 582.0 × 582.0 px, so the card is 665.6 px
  tall and keeps that one size for every item whatever the photograph's shape. The sum is the card's
  border (2 × 2 px), padding (2 × `--space-sm`), the header band (35.4 px), two `--space-sm` gaps, the
  body and the 1 px bar.
- **Bar** — `top_bar`, `bottom_bar`. A bar grows to its content, so the card is the same as in a
  column — 618.4 × 665.6 px — centred.
- **Third** — `upper_third`, `middle_center`, `lower_third`. The frame sets the height, and the card
  takes it: at the tallest a third gets, 338.4 px, the card is 618.4 × 338.4 px and the photograph
  fills what the header and bar leave, **582.0 × 254.8 px**. The card is the same width as in a
  column; only the body gives height up. A third shorter than that gives a shorter body at the same
  width. Below what the card's chrome needs (83.6 px: border, padding, header band, two gaps and the bar)
  the frame decides: content larger than its band overflows the frame rather than being clipped.
- **A third** — the card takes the height the frame gives it, and the photograph fills what the
  header and bar leave of it. In every other region the card keeps its own height, whatever the
  other modules in the frame leave.

The photograph is **cropped to fill**, never letterboxed or squeezed: `object-fit: cover`, anchored at
the centre. A square, a 3:4 portrait and a 3:2 landscape product shot, all of which the feeds carry
in one feed, are cropped by the same rule. In a column or bar a portrait loses its top and bottom; in a third's
wide 2.28:1 body a square shot shows a centre strip, a little under half of its height. This is the
composition, not a fault to correct per item. The photograph sits inside the card's padding and does
not bleed to the border.

## The card, top to bottom

### Header — the project's title

One line, left-aligned whatever the region's anchor (the card fills its own width, so the anchor only
moves the card). The title is set at the `body` step, **uppercase and tracked** through the shared
`section-label` idiom and bold, as a park's name is, and **never wraps**. It sits above the shared
card's divider, `--space-xs` over a `--divider-stroke-width` dim rule — the label-over-rule idiom the
whole display shares. The header carries nothing else: no icon, no craft or category, no source.

**A title wider than the card scrolls to reveal itself**, as a ride name does in the wait-times card
(*The grid* in [its spec](../park_wait_times/README.md)): held at home, scrolled left to its end,
held there, returned home; a title that already fits is left static. It is clipped by the header
column, with no ellipsis. The scroll moves the column's own `scrollLeft` on the shared
[marquee clock](../../lib/marquee/marquee-clock.ts): `HOLD_HOME_S` held at home (2 s), a move at
`MARQUEE_PX_PER_S` (30 px/s), `HOLD_END_S` held at the end (2 s), then home until the next turn.

The scroll runs **once per turn**, on the same tick that changes the card's content: a new title
starts at home, so a turn and a title restarting are one event on one clock. A title is therefore
read at rest at its end only if it gets there with the end hold to spare. The reach is
`(interval − HOLD_HOME_S − HOLD_END_S) × MARQUEE_PX_PER_S`, and the smallest interval that reveals a
title of overflow *d* px is `HOLD_HOME_S + HOLD_END_S + d / MARQUEE_PX_PER_S`. In the render's column
the title's room is 582.0 px; the long title shown is 729.5 px wide, so it overflows by 147.5 px and
needs 8.9 s. A title longer than the interval's reach is cut short by the turn and read in part rather
than in full, as a wait-times ride name is. The rotation interval is a configuration key with a floor,
as weather's and park's are, and the floor is measured against the longest title the module is meant
to reveal at the deployed viewport. **The floor is 11 s and the default equals it.** The basis is
the longest recent real project title across the three live feeds, measured at the kiosk viewport at
this header's step: 791.3 px wide in the 582.0 px
title room, an overflow of 209.3 px, so the floor is `4 s + 209.3 / 30` = 11.0 s. At 11 s every title
among the newest 12 of each feed is revealed in full; a longer title is read in part. The floor was
measured against the feeds as they stood when it was set, and nothing re-checks it.

### Body — the photograph

The project's photograph, full colour and not dimmed, filling the card's body as above. Nothing is drawn
over it: the card's own text is the title and, in the failed state, the reason. A product shot on white
lights a patch of glass as large as the body it fills; imagery as content is allowed to (see
*The decisions this composition rests on*, above), and how large that patch is, is the placement's.

### Foot — the rotation bar

The shared progress bar, as it is: one `flex: 1` segment per item in the rotation, separated by
`--space-xs`, the current segment lit at `--emission-content` and the rest at `--emission-stroke`,
`--divider-stroke-width` thick. It is the card's chrome rather than a datum — it tells a viewer how far
through the projects the rotation has come, and that more are coming, without a number. At 582 px
inside the card a segment is 59.9 px wide at 9 items, 43.5 px at 12, 19.1 px at 24 and 6.8 px at 48.
A rotation larger than about 48 items reads as dots rather than segments. This spec draws no second
form for a longer rotation; what holds the rotation inside that is
SRS074<!-- The crafting module admits per craft a count of 1 to 16 and a recent window of 1 to 50 no smaller than the count -->'s.

## Type and spacing

Every element takes a named step from the styling contract's type scale; none is a one-off size. Steps
are provisional against the deployed panel and confirmed in situ, not on a monitor (the contract's
calibrated bounds).

| Element | Step |
|---|---|
| project title | `body` (uppercase, tracked), at `--type-section-header-weight` |
| failed-feed reason | `body` (uppercase, tracked), at `--type-section-header-weight` |
| loading line | `body` |
| unavailable message | `body` |

Within a card, the header, the body and the bar are set apart by `sm`, the shared card's own gap; the
title sits `xs` above its divider; the card's padding is `sm` above and below and `md` at the sides.
The card's outer width is one frame column (*Placement and shape*).

## Grouping, and coherence with the rest of the display

Hierarchy is carried by size, weight and position only — never by dimming or colour (the contract's
emission rule). The title and the reason are drawn at `--emission-content`; the only dim marks are the
header divider, the card outline and the bar's unlit segments, all `--emission-stroke` below the
emission ceiling. The photograph is the one thing on the card whose colours are its own.

**This is a stated exception to the styling contract's grouping rule.** The contract's decision rule
reserves a stroke or outline for a region that stacks two or more independently-labelled items, and
says a single module's content "does not earn one on density alone". Crafting is one reading with one
card and earns its outline by a decision instead — one card in the wait-times card language —
not on the rule.

The coherence device is the same as park's: the shared card, the shared dim-stroke divider weight, the
uppercase-tracked label idiom for a name, and the shared marquee and bar.

## States

The module is upstream-backed, so it draws each state its payload can be in, in the viewer's language,
never a blank region (the styling contract; the
[module contract](../../../../docs/contracts/module-contract.md)):

- **A project** — the composition above.
- **None of a craft's places comes back with a project** — the **failed-feed card**, below, once, in
  the craft's first place, worded by cause. A craft any of whose places comes back shows those projects alone, even
  while its feed fails, because a held project outlives its feed. A project whose photo does not come
  back is left out of the rotation, which moves on to the next turn; no card is drawn without its
  photo.
- **Loading** — a plain line (*Reading projects…*) at the `body` step, left-aligned whatever the
  region's anchor, as the card title is. A module asked for but
  unanswered is neither a reading nor a failure.
  The region holds the card's footprint, unseen, so the photograph's box is known before a
  reading exists; the line sits at the footprint's top.
- **Unavailable** — the failure's own plain-language message at the `body` step, left-aligned whatever
  the region's anchor, in the module's own place, affecting no other module. This is the whole module having no reading:
  no place the read asked for came back, with a project or as having none, and the message is the
  first failure's reason. A single feed failing is the failed-feed card, not this.
  The line sits at the top of the card's footprint, as in loading.
- **Backend unreachable** — the module stands down and renders nothing; the page reports the one
  outage for the whole display (the module contract, *an unavailable module and an unreachable
  backend are different states*). This is not the module's own state to draw.

### The failed-feed card

A failed feed shows the **closed park card's look** — the shared card's `status` form, which draws the
card at the footprint of a live one with its content hidden and the status over it — because it reads
better than a park's failure screen. What differs from a live card:

- **The header band and divider are kept, empty**, holding the title line's height, so the card is the
  size of a live card on every turn and its divider does not move. A failed feed has no project title,
  and nothing is drawn in the band.
- **The reason is the card's only text**, in the status's label slot where park shows `Closed`, by cause: *Knitting
  feed unavailable* (or the sewing or quilting one) where the feed, or the photo drawn for the craft's first place, did not answer or answered with a photo the module does not
  admit, *No knitting project to show* where the craft's first place came back with none, and
  *Knitting not loaded* where its place has no answer the page could draw, centred over the body at
  the `body` step, uppercase and tracked as the shared card sets its status. It names the craft, so a
  viewer can tell which feed it is, and never the source; the ban on a craft name is the header's alone.
- **No icon.** Park's closed card carries the park's own glyph; crafting has no identity glyph and no
  craft icon, and park draws its closed look without one where a park has no glyph.
- **One turn, one segment.** The card takes the feed's place in the rotation, one turn and one bar
  segment, in the feed's place. How the crafts' turns interleave is
  SRS079<!-- The crafting module shows the crafts interleaved by position -->'s;
  within a round the order is knitting, sewing, quilting.
- **The rotation bar stays drawn** and steps onto the failed card's segment, as it does on every
  turn. The shared `Card` hides every child under its `status` — a bar placed in its body disappears —
  so the bar is the card's `footer`, which its status does not hide.

Even when all three crafts have none the region shows three of them rather than nothing.

## What each choice realises

The composition choices this spec makes, each traced to the obligation the requirements tree writes
for it. Where a choice realises a framework obligation rather than one of this module's own, the
column cites the framework item.

| Composition choice | Realises |
|---|---|
| one card, cycling through its projects in place | SRS086<!-- The crafting module shows its projects one at a time, advancing at the interval its configuration sets whether or not a read arrives --> |
| a title too wide for the card scrolls to reveal itself, once per turn | SRS087<!-- The crafting module brings the hidden part of a project's title into view --> |
| the photograph in full colour filling the body, cropped to fill | SRS076<!-- The crafting module shows each craft a settled sample of different projects from its window's newest, each with its own title and photo, until its box changes or its reselection at twenty-four hours --> / SRS030<!-- Only content is rendered above the emission ceiling --> |
| a rotation bar of one segment per item, the current one lit | SRS086<!-- The crafting module shows its projects one at a time, advancing at the interval its configuration sets whether or not a read arrives --> |
| a failed feed shows one closed-look card with a plain-language reason, in place of its turns | SRS088<!-- The crafting module shows a craft as its failure, in one turn saying why, exactly when none of its places comes back with a project --> / SRS081<!-- The crafting module shows every place whose project the backend answers within the time the framework gives one read, whatever happens to its other places --> |
| the card is one column wide, filling a column region and centred in a full-width one | SRS017<!-- Full-screen assembly at kiosk; reflow, no horizontal scroll, at narrower widths --> |
| in a third or a shared region the card takes the height it is given and the photograph fills the rest | SRS017<!-- Full-screen assembly at kiosk; reflow, no horizontal scroll, at narrower widths --> |
| the loading line, the unavailable message and standing down when the backend is unreachable | SRS001<!-- A failed module shows why, and only that module --> / SRS026<!-- The display says when the backend is gone --> |
| full-white text, dim strokes only, hierarchy by size and weight | SRS032<!-- Readable text is carried at full emission --> / SRS030<!-- Only content is rendered above the emission ceiling --> |
| every type step at or above the type-size floor | SRS033<!-- Text holds a minimum size against the display, at every resolution --> |

## To confirm in situ

Confirmed against a photograph of the deployed display, not a monitor (the design study):

- a **bright product photograph** on the glass: how large a patch of light a body that fills a column
  throws on the mirror, and whether the shop's chosen region keeps it in proportion — the size is the
  placement's, the check is that it is livable;
- the **photograph's encoding**: the photograph is served lossily, at the size it is drawn,
  and the check is that it shows no visible loss on the glass (banding in a sky or a fabric,
  blocking or ringing at a stitch edge, a colour shift), judged against a photograph of the
  panel and not a monitor;
- the **rotation bar** and the **card outline** are thin marks, and the study is explicit that thin
  strokes are the first thing a bright reflection dissolves; the bar is the one to check, since it is
  one pixel thick and its lit segment is the only sign of progress;
- the **bar on the failed turn**, where it sits beneath a black body rather than a photograph, and
  whether the single lit segment reads against it;
- the **title's scroll**: its speed and holds read comfortably at the deployed viewing distance, and
  whether a title long enough to be cut short by the interval is a real loss in the shop;
- the **cover crop in a third**, where a square or portrait product shot shows a centre strip of
  itself, against the shop's actual photographs;
- the type steps against the type-size floor at the deployed viewing distance.
