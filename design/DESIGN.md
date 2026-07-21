# CLAUDE.md — LEDcast Dark Control-Plane (VS Code + Claude + Figma MCP)

This file is the working contract for Claude when building and refining this project inside
**VS Code**, using **Claude Code** and the **Figma MCP** integration.

It has two jobs:

1. **Agent workflow** — how you (Claude) pull design from Figma, keep it in sync with the code,
   and decide what to build. Read the top sections (`Golden Rule` → `Design Tokens`) before touching UI.
2. **UX & design target** — the *LEDcast Dark Control-Plane* rules for a calm, readable,
   high-contrast operator UI. Everything from `Overview` down is the agreed visual direction.
   It is a **target, not a description**: much of it is not yet true in `hub/admin`.
   `design/DEBTS.md` is the queue that says what is in force and what is still owed.

**Visual direction:** dark graphite surfaces, brutalist structure, one warm-red neon accent.
Derived from the reference boards in `design/refs/` (concrete + red light architecture, and the
near-black sidebar / acid-accent dashboard). The product paints light onto LED panels for a
living — the console it is driven from is dark on purpose, so screen content is what glows.

If a Figma design and this contract disagree on **visual style**, follow the contract and flag it.
If a Figma design and the **code's real capabilities** disagree, the code wins — see the Golden Rule.

---

## Golden Rule: design must match what the code can actually do

This project already has a **working codebase**. The current screens are functional test
visualizations, not finished design. Design work (in Figma) comes *after* and *on top of* the
existing functionality.

Therefore:

- **Never design or implement a feature the code cannot back.** No fake filters, fake charts,
  fake states, or controls that do nothing. Every visible control must map to real local state
  or a real data path that already exists (or that you are simultaneously implementing).
- **Figma reflects real capability.** When you generate or update Figma from code, the frames must
  represent flows, fields, columns, and states that exist in the codebase — not aspirational UI.
- **When implementing a Figma design into code**, first confirm the code can support each element.
  If a frame shows something the code can't do yet, do the smaller correct thing and tell the user
  what was dropped and why — do not fabricate behavior to match the picture.
- **Parity is the acceptance bar.** A screen is "done" when the Figma frame, the code, and this
  contract agree. If they can't all agree, stop and surface the mismatch.

When in doubt: **capability first, layout second, decoration last.**

### Which document wins, and about what

The two sources answer different questions. Neither wins outright.

| Question | Source of truth |
|---|---|
| What can this product **do**? Which fields, states, flows, endpoints exist? | **The code.** Always. Read it before drawing anything. |
| What should it **look like**? Colour, radius, type, spacing, structure. | **This document.** |
| Is a given rule here **already true** in the code? | **`DEBTS.md`.** Assume no until you check. |

Practical consequences, in order of how often they bite:

- **Never draw a capability the code lacks.** A sort arrow, a filter icon, a control that does
  nothing — these are forbidden even if this document asks for them. When a rule here needs a
  capability that does not exist, the rule waits and the gap goes in the queue.
- **A visual difference is not a bug in the code.** If the code renders `rounded` and `sky-600`
  while this document asks for square corners and one accent, the code is not wrong — it simply
  predates the direction. It is queued work, not a defect. Say it that way.
- **Do not treat this document as done.** Before claiming a screen matches the design, check the
  queue for what is still owed underneath it. A screen built on an open queue item looks finished
  and is not.
- **When the code turns out to be right and this document wrong** — the rule was impractical, or
  the reference was misread — fix this document and delete the queue entry. That has already
  happened more than once; it is the normal outcome, not a failure.

---

## Toolchain & workflow

### Environment

- Editor: **VS Code** with Claude Code.
- Design source: **Figma**, reached through the **Figma MCP** server (Dev Mode MCP).
- Stack: existing codebase — **React + TypeScript**, local state, static/mock data, plain CSS
  variables, inline SVG icons. No backend, no UI kit, no chart library by default (see
  `Implementation Guidance`).

### Figma MCP tools you have

Tool names vary slightly by Figma MCP version; use whichever your editor exposes:

- **Design context / code** (`get_design_context` / `get_code`) — the selected node's structure,
  layout, and any generated code. Your primary read when turning a frame into code.
- **Variable defs** (`get_variable_defs`) — the design tokens (colors, spacing, radii, type) defined
  in the Figma file. **This is the source of truth for tokens** (see `Design Tokens`).
- **Screenshot** (`get_screenshot` / `get_image`) — a raster of the selected node. Use it to
  visually verify your implementation matches the frame.
- **Metadata** (`get_metadata`) — node names, hierarchy, IDs. Use to navigate large frames.
- **Code Connect map** (`get_code_connect_map`, when present) — maps Figma components to real code
  components. If a mapping exists, **reuse the mapped component**; do not re-create it.

Skills available for deeper work: `figma-design-to-code` (implement a frame — load it *before*
`get_design_context`), `figma-use` (write/inspect via the plugin API — load before any `use_figma`
call), `figma-generate-design` (push a code screen into Figma), `figma-code-connect` (maintain
`.figma.ts` mappings). Load the matching skill first; it is mandatory before those tool calls.

### Plugin API traps that cost us time

Verified in this file, not folklore. Each one produced a visible defect before it was found.

- **`resize()` resets sizing modes.** It forces `primaryAxisSizingMode` / `counterAxisSizingMode`
  back to `FIXED`. Call `resize()` **before** setting the modes, never after. This bit three times:
  a foundations frame stuck at 100px, a `Field` collapsed to 10px and clipped its input, and all
  18 `Button` variants frozen at 80px so labels stopped fitting.
- **`INSTANCE_SWAP` defaults need an id, not a key.** An unpublished local component has an empty
  `key`, and `addComponentProperty(name, 'INSTANCE_SWAP', key)` throws on it. Pass `component.id`.
- **Vector paints ignore variable bindings when rendering.** On a `VECTOR` built with
  `createVector` + `vectorPaths`, `setBoundVariableForPaint` writes `boundVariables` correctly but
  the render uses the raw `color`, so the shape comes out black. `RECTANGLE` with the same binding
  is fine. Resolve the token through its alias chain at script time and write the literal, keeping
  the binding for Dev Mode. Such shapes will not follow a future re-theme — regenerate them.
- **`vectorPaths` coordinates are normalised into the node's own box.** After assigning them,
  the node sits at its path minimum, not at the origin you wrote. Set `x`/`y` to that minimum
  explicitly or the shape lands in the wrong place while its bounding box looks right.
- **Instance overrides survive `INSTANCE_SWAP`** as long as the swapped components have matching
  child structure. Verified: a glyph recoloured to `--danger` stays `--danger` across a swap and
  back. Do not assume it slips.
- **Components default to fixed width.** A component built at a sample label's width will clip any
  longer label pushed through a TEXT property. Set `primaryAxisSizingMode = 'AUTO'` on anything
  whose text is a property.
- **Screenshot on the real backdrop.** Kit pages are light (`#F5F5F5`); a component with a
  transparent container validates as correct there and is wrong on `--canvas`. Give such sets a
  canvas fill before judging them.

### Direction: Figma → code (implementing a design)

1. Ask for / confirm the Figma node URL or selection.
2. Load the `figma-design-to-code` skill, then read the node with the design-context tool.
3. Pull tokens with the variable-defs tool and **map them to this repo's CSS variables** — never
   hardcode a hex the design system already names.
4. Check the Code Connect map. Reuse mapped components; only build new ones when nothing maps.
5. **Verify against the Golden Rule** — can the code do everything the frame shows? Trim if not.
6. Implement using the UX contract below (tables, drawers, no global filters, etc.).
7. Pull a screenshot and compare. Fix visual drift.

### Direction: code → Figma (creating the design from existing screens)

Because design is being built *from* the working code:

1. Read the real component/screen in the repo — its actual columns, controls, and states.
2. Load `figma-generate-design` (and `figma-use`), discover existing Figma variables/components.
3. Build frames that represent **only real functionality**, using Figma variables for every token.
4. Assemble section-by-section (shell → primary table/panel → drawer → states), matching the
   patterns in this contract so the Figma file and the code speak the same language.

### When the design system changes (e.g. new colors — planned)

Colors and other tokens are expected to change later. Keep them swappable:

- Tokens live in **one place** in code (the `:root` CSS variable block) and **mirror the Figma
  variables**. To reskin, change the Figma variables and re-sync, or edit the `:root` block once.
- **Never scatter raw hex values through components.** Every color, radius, spacing, and font size
  a component uses must reference a variable, so a palette swap is a single edit, not a hunt.

---

## Design Tokens

The values below are the **current** LEDcast dark palette and scales. Treat them as *defaults that
mirror Figma variables*, not as constants baked into components. They mirror the Figma collection
**`Hub / Dark`** one-for-one — same names, same values.

Rules of engagement:

- The Figma file's variables are the **source of truth**. This block is their code mirror.
- Components reference tokens (`var(--primary)`), never literals.
- To change the theme, change these tokens (or the Figma variables and re-sync) — nothing else.
- Surfaces get *lighter* as they come forward. The shell (`--sidebar`, `--header`) is the darkest
  layer; the workspace sits above it; popovers and drawers sit above that.

```css
:root {
  /* surfaces — graphite, never pure black; shell is darker than workspace */
  --canvas: #141619;
  --surface: #1A1D21;
  --surface-soft: #202429;
  --surface-muted: #1E2126;
  --sidebar: #0D0E10;
  --header: #0D0E10;

  /* tables */
  --table-header: #1E2126;
  --row-zebra: #17191D;
  --row-hover: #202429;
  --row-selected: #241614;

  /* text */
  --text: #E8EAED;
  --text-muted: #8B9198;
  --text-soft: #666C73;
  --text-inverse: #0D0E10;

  /* lines */
  --line: #26292E;
  --line-soft: #1E2126;
  --line-strong: #3A3E45;

  /* accent — the only strong color */
  --primary: #FF3D24;
  --primary-hover: #FF5940;
  --primary-soft: #2A1512;
  --primary-border: #4A2018;
  --focus-ring: #FF7A66;

  /* neutral controls */
  --neutral-soft: #1E2126;
  --neutral-border: #3A3E45;

  /* status — only for real states */
  --success: #35D07F; --success-soft: #10251A; --success-border: #1D4433;
  --warning: #FFB020; --warning-soft: #2A1F0A; --warning-border: #4A3612;
  --danger:  #FF2D55; --danger-soft:  #2A1019; --danger-border:  #4A1B2C;
  --offline: #6B7178; --offline-soft: #1E2126; --offline-border: #3A3E45;

  --highlight: #3A3210;
  --tooltip-bg: #E8EAED; --tooltip-text: #0D0E10;

  /* chart */
  --chart-capacity: #2A1512;
  --chart-demand: #FF3D24;
  --chart-grid: #26292E;
  --chart-axis: #666C73;
  --chart-selected: #1E2126;

  /* radii — brutalism has no fillets; the scale survives as a single switch */
  --radius-xs: 0; --radius-sm: 0; --radius-md: 0; --radius-lg: 0;

  /* spacing */
  --sp-xxs: 4px; --sp-xs: 6px; --sp-sm: 8px; --sp-md: 12px;
  --sp-lg: 16px; --sp-xl: 20px; --sp-xxl: 24px; --sp-xxxl: 32px;

  /* elevation — on dark, depth comes from borders; shadow only separates layers */
  --shadow-soft: 0 8px 24px rgba(0, 0, 0, 0.45);
  --shadow-popover: 0 12px 28px rgba(0, 0, 0, 0.60);

  /* glow — the one decorative effect this system allows, see Elevation */
  --glow-accent: 0 0 12px rgba(255, 61, 36, 0.55);
  --glow-online: 0 0 8px rgba(53, 208, 127, 0.70);
}
```

### Red is the brand accent *and* red means trouble — how to keep them apart

This is the sharpest risk in a red-on-graphite system, and it must be handled by **treatment, not
hue**. `--primary` (`#FF3D24`, warm red-orange) marks *where you are and what to press*.
`--danger` (`#FF2D55`, pink-shifted red) marks *destructive or failed*. Side by side they read as
different; alone they do not. So:

- **Never put `--primary` and `--danger` in the same control group.** A destructive button never
  sits next to a primary button in the same accent weight — demote the primary one to neutral.
- **`--primary` is line-work:** active rails, focus rings, thin borders, icon and text color.
- **`--danger` is filled:** solid background or `--danger-soft` block with `--danger-border`,
  always paired with a word (`Ошибка`, `Удалить`) or an icon. Never a bare red dot.
- **Offline is not an error.** A dark screen is a state, not a failure — use `--offline` (grey).
  Reserve `--danger` for things that actually broke: failed sync, unreachable player, rejected plan.
- **`PlayerStatus` has three values, the palette has two.** `online` → `--success`,
  `offline` → `--offline`. `unknown` reuses `--offline` and is separated by *treatment* — hollow dot
  instead of filled, label `неизвестен`. Never invent a third grey; a colour the operator has to
  decode is worse than a word they can read.

### Typography

Manrope-first. Never fall back to Times/Arial styling.

Self-hosted, not from a CDN: a park can sit without outside internet, and a substituted system
font wrecks the dense tables. Shipped as variable fonts — one `wght` axis instead of eight
static files. See `hub/admin/src/index.css` for the `@font-face` block that is actually in force.

```css
:root {
  font-family: Manrope, "Manrope KK", ui-sans-serif, system-ui, -apple-system,
    BlinkMacSystemFont, "Segoe UI", sans-serif;
}
* { box-sizing: border-box; }
body {
  margin: 0; color: var(--text); background: var(--canvas);
  /* light-on-dark renders visually heavier — thin it back or the UI looks bold everywhere */
  -webkit-font-smoothing: antialiased;
  -moz-osx-font-smoothing: grayscale;
}
.num { font-variant-numeric: tabular-nums; }
```

**`Manrope KK` is not a second typeface — it is ten letters.** Manrope has no Kazakh
**Ғ ғ Қ қ Ң ң Ұ ұ Ә ә**; the city field is free text and the network is Kazakh, so those letters
will be typed. Without a declared stand-in the OS picks one, differently on every machine.
`Manrope KK` is Inter cut down to exactly those ten glyphs (2.4 KB), chosen on metrics — its
x-height sits 0.006 em from Manrope's, and inside a word the jump in lowercase height is the
seam the eye catches.

It has to be its own family. Declaring the same ten glyphs as another `Manrope` face with a
narrow `unicode-range` does not work — verified in headless Chrome, the file is never even
requested, because within one family the face is picked by weight and style before the range is
consulted. If you ever touch this, re-verify the same way: a screenshot proves nothing here,
since the OS substitute renders the word too. Check the server log for the request.

**Weight on dark.** Drop one step from the light-theme instinct: a 600 on white reads like a 700 on
graphite. Body stays 500, titles use 700 rather than 800, and `--text-muted` must never go below
`#8B9198` on `--canvas` — anything dimmer fails contrast on a projector or a sunlit office monitor.

Type scale (mirror Figma text styles): page-title 28/750, section-title 17/750, body 14/500,
small 13/500, label 12/750 (tracked +0.04em), table-header 12/760, table-cell 13/520,
metric-value 22/780 tabular. Rules: titles clear but not oversized; tables compact with strong
headers; metrics use tabular numbers; muted text stays readable.

### Two faces: Manrope speaks, Roboto Mono reports

**Manrope** carries anything a human wrote — titles, labels, prose, screen names, button words in
sentence case.

**Roboto Mono** carries anything a machine produced or a human must compare character by character:
ids (`p5`), URLs, tokens, revisions, timestamps, byte and slot counts, statuses (`ONLINE`),
section markers, table column headers. Mono is not decoration here — it is the signal that a value
is literal and copyable, and it makes `10.0.1.4` vs `10.0.1.6` a glance instead of a squint.

Load both; fall back to `ui-monospace, SFMono-Regular, Menlo, monospace`. Mono runs 9–12px in
labels and markers, 11–14px in data cells — never larger than the Manrope text beside it.

Radii: **zero, everywhere.** Inputs, selectors, buttons, cards, grids, panels, badges, chips,
checkboxes, popovers, drawers — all square. There is no "slightly rounded" tier to fall back on; a
6px fillet reads as a different product. Two exceptions, both shapes rather than softened
rectangles: a true circle (status dot, avatar), and the 6px radiused elbow where a connector route
changes direction (see Brutalist Vocabulary → Connections and routing).

---

# LEDcast Dark Control-Plane

Use the rest of this file as a strict UX and design contract when building or refining screens.

The goal is a calm, readable, client-demo-grade prototype that helps a user understand a workflow,
inspect evidence, and take the next action. It must not become a decorative dashboard or a static
report wall.

## Overview

### Product intent

Build simple enterprise software, not branded app concepts.

The UI should feel like:

```txt
fixed shell + readable workspace + one primary table/grid/panel + contextual details
```

It should not feel like:

```txt
global filters + metric wall + many equal mini tables + decorative dashboards
```

### UX priority

Optimize for, in order: (1) fast scan, (2) clear scope, (3) one main answer, (4) visible evidence,
(5) predictable drilldown, (6) working local interactions.

### Stable shell

The fixed app shell is good. Do not redesign the shell to solve content problems. Keep a fixed
global header, a fixed left sidebar, scrollable main content, a clear active sidebar state, and
enough left margin that the sidebar never clips content. Improve the **workspace UX**, not the chrome.

---

## Core UX Contract

### One-screen rule

Every screen must have exactly one domain, one primary object, one primary workflow, and one main
user question. Do not combine multiple products, domains, or unrelated workflows on one screen.

### UX sequence

Build main content in this order:

```txt
Context → Answer → Evidence → Details → Next action
```

Not: `Filters → Metrics → More Metrics → Small Tables → More Small Tables`.

### Report-wall prohibition

Do not generate a static report export. Avoid screens made of a large filter panel, six-plus
metrics, many equal table cards, no primary object, and no obvious next interaction. If the data
looks like a report, convert it into product UX:
`main question → primary evidence table → row details → screen-day evidence → next check`.

---

## Colors (usage)

Dark graphite palette with a single warm-red neon accent. `canvas` is the workspace background;
`surface` is for cards, tables, drawers, menus; `sidebar`/`header` are the darkest layer and frame
the app; `primary` is the only strong accent; `row-zebra`/`row-hover`/`row-selected` create table
readability; status colors appear only for real states.

**The accent budget applies to attention-red, not to state-red.** These are two different jobs and
only one of them is scarce.

**Attention-red — roughly one per screen region.** The primary button, or the active nav item, or
the selected chart series — not all three at once. This red says *look here first*, and it only
works while it is the loudest thing in the region. Spend it once and make everything else carry
meaning through `--text`/`--text-muted` hierarchy and `--line` structure.

**State-red — repeat it as often as the state occurs.** A checked checkbox, a chosen slot, a
selected row: these mark membership in a set. Eight checked boxes are not eight accents competing
for attention — they are one answer to one question, and thinning them out to protect a budget
would make the answer harder to read, not easier. Two rules keep this from becoming noise:

- **Uniform.** Every instance of the same state uses the identical red at the identical weight.
  The moment two checked things look slightly different, the eye starts hunting for a distinction
  that isn't there.
- **Small and regular.** State-red lives in glyph-sized marks on a grid or a list — a 16px box, a
  24px cell. It never fills a panel, a row background, or a card.

The failure this guards against is not *quantity* of red. It is a region where attention-red and
state-red are the same size and weight, so the operator cannot tell the one thing to act on from
the twelve things that merely have a state.

Do not let the product domain change the palette — every screen in this repo uses the same dark
language. Avoid rainbow palettes, light/white panels inside the shell, gradient chart fills,
colored KPI cards, and domain-themed color systems.

**Never pure black and never pure white.** `#000` kills the layer hierarchy — depth here comes from
graphite steps (`--sidebar` → `--canvas` → `--surface` → `--surface-soft`). `#FFF` text on graphite
glares; `--text` tops out at `#E8EAED`.

### The one exception: the identity palette

Partners get colour. Not because a partner has a status, but because an operator scanning a
slot-occupancy grid needs to see *whose* booking sits in each cell without reading eight labels.
This is the only place in the system where hue carries identity rather than meaning.

It survives the accent budget on one condition: **identity colours are desaturated to graphite
level and never compete with `--primary`.** They are the colour of a filing tab, not of a warning.
Eight positions, assigned by hash of the partner id, stable for the life of that partner:

```css
--partner-1: #3D6B85;  --partner-2: #8A4550;  --partner-3: #47755A;  --partner-4: #857445;
--partner-5: #63538A;  --partner-6: #8A6244;  --partner-7: #3E7570;  --partner-8: #85486B;
```

Where it may appear: the occupancy-grid cell fill, and a 8×8 square (never a circle — § Square
always) preceding a partner name. Nowhere else. A partner colour never fills a button, never
tints a row, never colours text, and never appears on a page that has no partner axis.

Where two partners must be told apart in text rather than in a grid, use the name, not the colour.
Colour here is a scanning aid, not a legend the operator is expected to memorise.

---

## Reference Boards — what each one contributes

Five boards live in `design/refs/`. They are not mood — each contributes specific, named decisions,
and each also contains things this product deliberately does **not** take. Read this before adding a
"reference-inspired" flourish: if it is not listed as adopted, it was probably rejected on purpose.

### `2a36edac…` — concrete tower, red neon (structure + accent placement)

**Adopted.** Red appears only in the *recesses between slabs* — vertical slots, horizontal
undersides, the recessed entrance — never on a face. It traces the building's structure, so the
light doubles as a diagram of how the mass is assembled. Every concrete face is subdivided by panel
joints into a hairline grid; no surface is a flat void. The deepest, most important opening is
*recessed* into the mass, lined with accent, not pushed forward. Light blooms softly onto the
concrete next to it.

**Rejected.** The offset, cantilevered volumes. Asymmetric stacking is the building's best feature
and would be a scanability disaster in a data console — our blocks stay on one grid, flush left.

### `a022e1f0…` — corridor, single light slot (space + restraint)

**Adopted.** One event in an enormous empty field. The composition is ~95% quiet grey plane and one
narrow vertical accent — proof that empty space is the setting, not a gap to fill. The accent
appears twice: the source strip, and a dimmer *echo* reflected on the floor. Compressed value range:
almost no true black, no true white. Regular small tie-hole marks give a huge surface texture at a
fixed interval.

**Rejected.** The tiny-human scale trick. It works in a photograph; a console has no camera and no
horizon.

### `b28cc8be…` — technical schematic (lines, joints, interweaving)

**Adopted.** The entire connection language: orthogonal routing that turns with a *radiused elbow*,
filled dots at junctions, three distinct line classes (solid / dashed / dotted), a weight hierarchy
from hairline to cable, lines passing *behind* modules so the drawing interweaves instead of
colliding, and small inline marks sitting on a line. Also: a radial burst at the live core of a
module, and one rare second accent (a single teal core among dozens of orange ones).

**Rejected.** The density and the ornament. That board is an illustration — dozens of dots, hexes
and stubs that encode nothing. We take the grammar, not the noise. No hexagons: our blocks are
rectangles.

### `f2e942a9…` — brutalist UI poster (the only real interface here)

**Adopted.** Solid square block bullets before labels; the recurring diagonal `↗` as the single
"open / go / more" glyph; huge uppercase display type with near-touching leading; hairline-outlined
square cards butted together; tiny caps column heads; progress drawn as solid square bars; square
icon tiles in lists (never circles); count badges on nav items; a segmented bottom status bar; a
corner `+` crosshair; and paper-grain texture on the background.

**Rejected.** The lime accent (we use red). The mixed light-and-dark panels — a white card beside
graphite is a flashbang on a console stared at for hours. The "UPGRADE TO PRO" card, which is
exactly the fake billing block this contract already bans.

### `da9ed50a…` — VISIOS site (section rhythm + fine detail)

**Adopted.** The label-above-rule pattern that became our section markers: a tiny wide-tracked caps
label at the left, a hairline running the full content width directly beneath. Hairline-outlined
buttons. Mono counters (`01 of 03` → our `01 / 12`). Editorial rows with the date/index pinned far
left. Generous vertical rhythm between sections.

**Rejected.** The volumetric purple glow behind the hero and footer — atmospheric light over large
areas destroys text contrast and buys nothing operational. Underline-only form inputs: elegant, but
a console needs an unambiguous hit target, so our inputs keep their box. The giant cropped wordmark
bleeding off the edge — allowed only in empty states (see Display type).

---

## Brutalist Vocabulary

The palette alone does not make this system. Dark colours on soft rounded enterprise cards is just a
dark theme. The form language below is what the reference boards actually carry, and it is as binding
as the colour rules.

The governing idea: **the interface is a technical drawing of a screen park, not a dashboard.**
Structure is drawn, not implied. Machine values look like machine values. Nothing is softened.

### Square, always

Radius 0 on every block (see Typography → Radii). Corners meet. Blocks butt against each other. The
only curves in the system are true circles and connector elbows — never a softened rectangle.

### Section markers

Every content block is announced by a marker line, never by a floating heading:

```txt
ПАРК ─────────────────────────────────────────────────────────────── 01
РЕЕСТР ЭКРАНОВ ─────────────────────────────────────── 02   [ + ЭКРАН ]
```

Mono, uppercase, 10px, letter-spacing +14%, `--text-soft`. A 1px `--line` rule fills the gap. The
section's ordinal (`01`, `02`) closes the line. The block's one primary action, if it has one, sits
inline at the right end of the same marker row — never on a line of its own.

Numbering is sequential per screen and starts at `01`. It is navigation, not decoration: an operator
on a call says "во втором блоке", and both people are looking at the same thing.

**Shell chrome carries markers but no ordinals.** The sidebar's `РАЗДЕЛЫ` and `ПАРК` markers get the
label and the rule, never a number — ordinals count the blocks of *this screen*, and the sidebar
persists across all of them. A number there would collide with the workspace's own `01`, `02`.

### The seam

The accent lives in gaps, not on surfaces — this is the single strongest move from the reference
architecture, where red light appears in the recess between two concrete slabs.

Under the page header runs a 3px rule: the first 96px is `--primary`, the rest is `--line-strong`.
That seam is the page's only large red element. Do not fill headers, cards, or rows with red to
"add energy" — put it in the joint and leave the surfaces alone.

### Registration marks

A 13px crosshair (`+`, 1px, `--line-strong`) sits at each of the four corners of the primary data
grid. Borrowed from the technical-schematic reference. Rules: only on the primary grid, only four,
never on cards, buttons, or decorative positions. They mark where the drawing's plate ends. If a
screen has no primary grid, it has no crosshairs.

### Grids, not lists

The primary table is drawn as a grid: 1px `--line-soft` vertical rules between every column, 1px
horizontal rule under every row, 1px `--line-strong` around the block and under the column header.
A borderless "clean list" is the wrong language here.

### Row enumeration

The primary grid carries a leading `№` column: `01`, `02`, `03`… mono, 11px, `--text-soft`, centred,
48px wide. It is an index for conversation and bug reports, not a database id — the real id lives in
the entity cell (`p5 · Астана`).

### Heavy numerals

Metric values are Manrope ExtraBold 34px, letter-spacing −3%, tabular. Their labels are markers
(mono caps 10px). The contrast between a tiny label and a heavy number is the point; a metric set in
body weight has been mis-specified.

Metrics sit in one horizontal strip separated by 1px `--line` dividers with 28px padding — never as
cards, never boxed.

### Outline over fill

Row-level and secondary actions are hairline-outlined boxes with no fill: 26px tall, square,
`--neutral-border`, `--text-muted`, **Manrope 12/500 in sentence case**. Destructive uses
`--danger-border` + `--danger`, still unfilled. **Exactly one filled button per screen region** —
the primary action, `--primary` fill with `--text-inverse` text. Eight filled buttons down a table
is a wall; eight outlined ones is a grid.

A button label is a human instruction, not a machine value, so it follows § Two faces and stays in
Manrope. (This line used to say *mono uppercase 10px* and contradicted § Two faces outright. The
mono rule is for things that are literal and copyable; `Автогенерация` is neither, and Cyrillic
uppercase at 10px with tracking is the least legible setting in the system.)

**Two sizes, from the kit's `Button` set (18 variants, axes Style × Size × State).** `Sm` — 26px
tall, 10px horizontal padding, label 10px: row actions, toolbar actions, and the block's one
primary action in the marker row. `Md` — 32px, 16px padding, label 11px: buttons standing in a
form. There is no third size.

*Known mismatch inside the kit:* `Md` is 32px while `Input` is 36px, so a `Сохранить` beside a
column of fields does not line up. Logged in `DEBTS.md`; the kit is the authority on appearance,
so the code follows 32 until the kit says otherwise.

States (all from the kit, not invented):

| | Default | Hover | Disabled |
|---|---|---|---|
| Primary | `--primary` fill, `--text-inverse` | `--primary-hover` | `--neutral-soft` fill, `--line-soft` border, `--text-soft` |
| Ghost | no fill, `--neutral-border`, `--text-muted` | `--surface-soft` fill, `--line-strong`, `--text` | no fill, `--line-soft`, `--text-soft` |
| Danger | no fill, `--danger-border`, `--danger` | `--danger-soft` fill, `--danger` | no fill, `--line-soft`, `--text-soft` |

Disabled additionally carries **0.6 opacity on top of the token change** — both, not either. The
filled primary needs the token change because opacity alone turns a saturated fill mutt-brown: it
stops reading as *unavailable*, starts reading as *a differently-coloured button*, and stays the
most saturated thing in the row — a disabled control spending the accent budget. The outlined ones
need the opacity because a token change alone barely moves them. Active presses inward per
§ Recess. Focus is `2px --focus-ring` outline, offset 1px.

### The line scale

Structure is drawn, so line weight is a system, not a guess. Four weights, no others:

| Weight | Token | Used for |
|---|---|---|
| 1px hairline | `--line-soft` | Column rules inside a grid, row rules, panel joints |
| 1px rule | `--line` | Section marker rules, metric dividers, drawer sections |
| 1px edge | `--line-strong` | Outer edge of a block, under a column header, crosshairs |
| 3px seam | `--primary` → `--line-strong` | The page seam under the header. Nothing else is 3px |

Two surfaces of similar value that meet must be separated by a line. Never rely on the tonal step
alone — the concrete refs draw a joint at every panel edge for exactly this reason.

### Connections and routing

When the UI shows a *relation* — parent to child rows, a campaign to its target screens, a plan to
the players it reaches — draw it. Indentation alone is not a relation.

- Route **orthogonally**: vertical, then horizontal. No diagonals.
- Turn with a **radiused elbow**, radius 6px. This is the one place a curve is allowed, and it is
  deliberate: *blocks* are square, *routing* is radiused, exactly as the schematic board does it.
- Put a **filled 5px junction dot** wherever a line meets another line or terminates on a block.
- Lines pass **behind** blocks, never across them. If a route would cross a card, it goes around or
  under. Interweaving is what makes the drawing read as depth.
- Line colour is `--line-strong`; a route that represents the *selected* path may use `--primary`,
  at most one per screen.

### Line semantics

Three classes, borrowed wholesale from the schematic, each carrying meaning:

- **Solid** — the real, current, applied relation. Plan is applied, screen is a target, sync landed.
- **Dashed** (4/4) — provisional: planned but not applied, scheduled but not started, `planStale`,
  a draft campaign. Dashed borders carry the same meaning on blocks, not just on routes.
- **Dotted** (1/3) — weak or inferred: a screen that has never reported, an assumed default, a
  fallback timezone. Anything the hub is guessing rather than knowing.

A user must be able to learn these three once and read every diagram in the product.

### Panels — no flat voids

Any surface larger than roughly 400×400 gets subdivided by `--line-soft` panel joints, on the same
8px grid as everything else. This is straight from the concrete: a large plane is always articulated.
It applies to empty workspace areas, empty states, and large drawers. It does **not** apply to
populated grids — a table already has its own rules and does not need a second grid behind it.

### Negative space is the setting

The corridor board is ~95% empty. A screen holding one grid and a large quiet area below it is
**finished**, not unfinished. Never stretch a block vertically to fill the viewport, never add a
second panel because the bottom looks bare, never grow row height to consume space. Content keeps
its natural height and sits at the top; the emptiness underneath is doing work.

### Recess, not elevation

Depth goes *inward*. Selected and focused states are set **into** the surface: fill drops one step
down the ramp (`--surface` → `--surface-muted`), and the accent lines the recess as a 3px left rail.
Nothing lifts, nothing floats, nothing gains a shadow to signal selection — the refs' most important
opening is the one carved deepest into the mass.

### The nested editor

When a control opens a sub-editor that belongs to one row — a widget attached to one creative
version, a region list belonging to one alpha layer — the sub-editor is **indented past the row's
first glyph and rides a left rail** in `--line-strong`, on `--surface-muted`. The indent says
*this hangs off the row above*; the rail draws the hanging. It never becomes a card, never gains
a shadow, never floats free of its parent row.

Do not tint the panel by what it edits. A time widget and a temperature widget get the same
chrome — their headers already name them, and a second hue would claim a distinction the operator
does not need to learn.

### The echo

The accent appears as a **source** and, at most, one dimmer **echo** — the corridor's light strip and
its reflection on the floor. On a page: the seam is the source; the active nav rail or a selected
row's rail is the echo. A third *attention*-red means one of them is not carrying meaning; remove it.
Repeated state marks — checked boxes, chosen slots — are not echoes and do not count here
(§ Colors: the accent budget applies to attention-red, not state-red).

### Bullets, tiles and the arrow

- List bullets are **4px solid squares**, never discs, never dashes.
- Icon tiles in lists are **square** — 28px, hairline border, no fill. Never circular avatars for
  non-human entities; a screen is not a person.
- `↗` is the product's single affordance glyph, meaning open / go to / see all. It sits at the right
  end of a link or the top-right corner of a metric. Do not mix it with `→`, `»`, or chevrons.

### Counters

Pagination and position are mono counters, not page-number strips: `01 / 12`, `03 из 08`. Padded to
two digits so the width never jumps. This matches the grid's row enumeration — the same reading
habit works everywhere.

### Progress

Progress is a **solid square bar**: 6px tall, `--primary` on `--neutral-soft`, no radius, no
gradient, no stripes, no animation. Media download, sync completion and slot occupancy all use it.
The numeric value sits beside it in mono — the bar is the glance, the number is the answer.

### Texture

A 2–3% monochrome grain sits on `--canvas` only. Both the concrete boards and the poster carry
material texture, and it keeps large dark areas from reading as dead flatness. Hard limits: canvas
only — never on `--surface`, never behind body text, never inside a grid, never above 3% opacity,
and it must survive being switched off without the layout changing.

### Display type

Page and section titles are Manrope ExtraBold, uppercase, letter-spacing −1 to −3%, with **tight
leading** (0.95–1.05) when they run to two lines — the poster's headline nearly touches itself, and
that compression is the effect. Reserved for the page title, empty-state headlines and metric values.
An empty state may run its headline oversized and **cropped off the content edge**, the way the
reference site bleeds its wordmark — once per screen, never with information inside the crop.

### Where it stops

This vocabulary is structural. It fails the moment it becomes ornament:

- **Every line, dot and mark must encode something.** Routes, junction dots, dashed and dotted
  classes are now part of the language — which makes decorative ones worse, not better. A dotted
  line that means nothing devalues every dotted line that means "the hub is guessing". The boards
  are illustrations; this is an operator console. No hexes, no stubs, no paths to nowhere.
- No marker on a block that does not need announcing. Two markers on a screen is normal; six is
  clutter wearing a uniform.
- No mono on human prose. `2 экрана офлайн, 1 не отвечает.` is a sentence, set it in Manrope.
- No uppercase on long Russian labels. Caps are for markers, statuses, and column heads — words up
  to roughly 15 characters. Nav labels and screen names stay sentence case and stay readable.
- Crosshairs, rules, and markers are all `--line-strong` / `--text-soft`. They are structure. The
  moment one turns red it has stopped being structure and started competing with the accent.

---

## Layout

### Fixed shell

```txt
┌──────────────────────────────── fixed header ───────────────────────────────┐
├────────────── fixed sidebar ───────────────┬──────── scrollable main ───────┤
│ navigation                                  │ workspace content              │
└─────────────────────────────────────────────┴────────────────────────────────┘
```

```css
.app-header {
  position: fixed; top: 0; left: 0; right: 0; height: 56px; z-index: 30;
  background: var(--header);
}
/* the seam — accent lives in the joint, not on the surface */
.app-header::after {
  content: ""; position: absolute; left: 0; right: 0; bottom: -3px; height: 3px;
  background: linear-gradient(to right, var(--primary) 0 96px, var(--line-strong) 96px);
}
.sidebar {
  position: fixed; top: 56px; left: 0; bottom: 0; width: 272px; z-index: 20;
  background: var(--sidebar); border-right: 1px solid var(--line);
}
.main { min-height: 100vh; padding-top: 56px; margin-left: 272px; }
.main-scroll { padding: 28px 32px 48px; max-width: 1180px; }
```

### Sidebar

Fixed and expanded by default. Width 272px; collapsed 80px only if implemented correctly (hide
labels completely, never clip text; main content margin updates with state). Keep sections short,
use 4–7 useful nav items, and do not add fake billing, upgrade, profile, sign-out, or notification
blocks unless requested — the reference dashboard has an "Upgrade to Pro" card; we do not.

Nav item spec: height 44px, square, icon 20px + 12px gap + label 14px, horizontal padding
16px/12px, 2px between items.

| State | Background | Icon + label | Extra |
|---|---|---|---|
| Default | none | `--text-muted` | — |
| Hover | `--surface-soft` | `--text` | — |
| Active | `--primary-soft` | icon `--primary`, label `--text`, weight 600 | 3×24px `--primary` rail, left edge, `--glow-accent` |
| Focus | unchanged | unchanged | 2px `--focus-ring` outline |

List sections carry a **mono count** right-aligned in the item (`12`, `07`), zero-padded to two
digits. Only sections that are genuinely a list of things get one — `Настройки` has no count, and
inventing one for symmetry is worse than the asymmetry.

The sidebar foot carries **read-only park health** — marker `ПАРК`, a status square, and the ratio as
a heavy numeral (`09 / 12  ОНЛАЙН`). Metadata, not a control. It must be backed by a real poll
(`api.players()`), never a decorative number.

**The shell and the workspace must not state the same fact.** The sidebar answers *is the park
healthy* and answers it on every screen; a page's metric strip answers *what is this page about*.
When the sidebar already shows `09 / 12 ОНЛАЙН`, the Экраны metric strip shows composition
(`ЭКРАНОВ · PUSH / PULL · СЛОТОВ`) instead of repeating the online count. Two places showing one
number is one place too many — and they will drift.

### Main content width

Default 960–1180px. Do not stretch every card to full browser width if it hurts readability.

### Section separation

Quiet separation: section title, thin border, table header band, compact spacing, occasional soft
background row. No heavy card stacks or large shadows.

---

## Absolute Ban: Global Filters

Global filters are prohibited by default. Do not create this pattern:

```txt
Page title
[ Период: Всё время ▾ ] [ Партнёр: Все ▾ ] [ Экран: Все ▾ ] [ Статус: Все ▾ ]
```

Do not create global filter bars/cards, "Refine Scope" panels, `Период / Партнёр / Экран`
selector cards under the title, global search fields, page-level scope walls, or selectors that
affect the whole page without local context.

### Use contextual controls instead

Controls live next to what they control:

```txt
Table column header → sort/filter icons
Table toolbar        → search only for that table
Panel header         → one selector only for that panel
Drawer               → tabs/filters only for drawer content
Chart panel          → one compact period selector only for that chart
```

If broad scope must be shown, show it as read-only metadata, not a control:
`Область: все партнёры · 12 экранов · срез 2026-06-18`.

**Allowed** selector locations: inside a specific analytics panel header; inside a column filter
popover; inside a drawer tab/toolbar; inside a form field. **Disallowed:** under the page title as
global controls; inside a standalone filter card; inside a wide card that exists only to hold
filters; in the app header unless explicitly requested.

---

## Page Patterns

Use exactly **one** primary pattern per screen. Do not combine patterns.

1. **Table-First Workspace** — operational products, evidence-heavy analytics.
   `Page header → compact answer strip → primary table with column controls → row detail drawer → optional drawer tabs`.
2. **Analytics-First Workspace** — one comparison/trend is the answer.
   `Page header → one grouped trend/chart panel → evidence table → row drawer`. One primary chart panel by default.
3. **Review / Approval Workspace** — a user must decide.
   `Queue table → selected item details → evidence/checks → approve / reject / request changes`.
4. **Parent-Child Workspace** — rows have short linked records.
   `Unified expandable grid → parent rows → continuation child rows → no nested table cards`.

---

## Answer Strip

Give the one useful conclusion before the user inspects evidence. Compact strip, not a giant card.

```txt
┌──────────────────────────────────────────────────────────────┐
│ 3 экрана не приняли план на сегодня.                          │
│ Проверьте раздачу: у двух не докачано медиа.                  │
└──────────────────────────────────────────────────────────────┘
```

No card, no fill, no border — a 3px `--primary` tick at the left, 14px gap, then the text. One short
conclusion in Manrope SemiBold 14, optional second sentence in `--text-muted` 13 naming the next
check. Not a filled red block, no huge bold paragraphs, no marketing copy, no repeat of the page
title. The tick is the second and last place `--primary` appears on a page that already spent it on
the seam — if the page also has a primary button, the strip uses `--line-strong` instead.

---

## Metric Strip

Metrics are supporting context, not the page. Use 2–3 by default, 4 absolute max, as one horizontal
strip with 1px dividers — never a grid of KPI cards, never 8–12 metric cards. Values are set as
heavy numerals (see Brutalist Vocabulary); "supporting" refers to how many there are and how much
space they take, not to their weight. If a metric does not change the user's decision, remove it.

```txt
┌────────────────────────────────────────────────────┐
│ Экранов онлайн     Медиа готово     Слотов занято  │
│ 9 из 12            94%              71.7%          │
└────────────────────────────────────────────────────┘
```

---

## Elevation, Shapes, Components

Prefer borders and surface steps over shadows. On graphite a drop shadow barely reads — separation
comes from `--line` and from moving one step up the surface ramp. Shadows (`--shadow-soft`,
`--shadow-popover`) only for popovers, drawers, and modal overlays, where they darken what is
*behind* the layer. Never to make every card float. Restrained radii (see Design Tokens).

### Glow — the one decorative effect allowed

The reference boards are lit architecture: light sources bleed. This system permits exactly two
glows, and they are **signal, not decoration**:

- `--glow-accent` on the active nav rail, on a focused primary control, and on a **focused input**.
  The third site was almost lost: it exists in the kit's `Input / State=Focus` (drop shadow, blur
  12) but not in this list, and an implementer reading only this section dropped it as a rule
  violation. It is not one — focus is singular, so the "never more than two visible at once" cap
  cannot be breached by it, and `--focus-ring` is the accent family.
- `--glow-online` on a live status dot.

Rules: glow only ever surrounds something already carrying `--primary` or `--success`; blur stays
≤ 12px (this is a shadow blur, not a corner radius — corners are square); never on text, never on a
card edge, never on a table row, never more than two visible at once. If a glow is doing the job a label should do, delete it and write the label.

### Cards

Use cards only for a meaningful unit: primary table, grouped trend panel, drawer section, form
section, error/empty state, answer strip. **Never** to wrap global filters, wrap a single selector,
make every metric a block, or nest a table inside a table row.

```css
.card { background: var(--surface); border: 1px solid var(--line-strong); border-radius: 0; padding: 18px; }
```

### Inputs

Height 36px, square, text 13–14px, value in mono when the field holds machine data (id, URL, token).
Placeholder names the target (`Поиск по экранам…`, not `Поиск…`). Helper text below the field; error text near the field.
Search inputs are **local** to their table/panel.

The box is a recess, per § Depth goes inward: `--surface-muted` fill, 1px `--neutral-border`, 12px
horizontal padding. It is not a raised control and never gains a shadow.

**Focus and error must not both read as "the border went red."** They did in an earlier draft of
the kit, and the two were indistinguishable at a glance — `--focus-ring` and `--danger` are both red
to peripheral vision. § Red is the brand accent gives the mechanism, so apply it literally:

- **Focus is line-work.** 2px `--focus-ring` outline, offset −1px, fill unchanged, plus
  `--glow-accent`. The glow is the kit's, and it is the third legal site for it — see § Glow.
- **Error is filled.** `--danger-soft` fill, 1px **`--danger`** (the full tone, not
  `--danger-border`: on a `--danger-soft` fill the border tone disappears), and **always a word
  beneath the field** in `--danger` 11px. A red box with no sentence is a defect, not a state — the
  operator has to be told what is wrong, not merely that something is.

Disabled swaps the fill to `--neutral-soft` and the border to `--line-soft`, plus 0.6 opacity.
Never signal disabled by dimming the border alone; on graphite that is invisible.

### Selectors

**Native `<select>` is prohibited.** Use a custom button + popover/listbox. Trigger `[ Model: All ▾ ]`,
height 36px, square, width 160–220px (260 max), menu opens directly below, selected item uses
`--primary-soft`, hover uses `--row-hover`, keyboard focus shows the focus ring, and selecting
updates visible state. No giant pill selectors; never place selectors globally under the page title.

### Segmented control

For two to four mutually exclusive choices that fit in a word each — `автоматически / вручную`,
`весь экран / по рекламе / область`, `файл / API-интеграция`. Above four, or where a choice needs
more than a word, use a selector instead.

One 32px box with a 1px `--neutral-border`, segments divided by 1px `--line` and butted with no
gap — it reads as one control, not as buttons that happen to be adjacent. Labels are Manrope 13/500
sentence case, `--text-muted`. The chosen segment is a recess: `--surface-muted` fill, `--text`,
and a 2px `--primary` rail on its bottom edge. Hover on an unchosen segment goes to `--row-hover`.

It exists because a round radio breaks § Square always and a square one is indistinguishable from a
checkbox — and because these choices are exclusive, which § Checkboxes forbids checkboxes from
expressing.

### Icon button

28px square (`Md`; the kit also carries `Sm` at 22px), same border and states as the outlined
button, holding a 16px icon and nothing else.
Only for actions whose glyph is unambiguous and repeated across rows — close, add, remove, expand.
**A tooltip is mandatory** (§ Tooltips); an icon-only control with no accessible name is a defect.
Never use one for an action that appears once, and never for a destructive action that isn't
`×`-shaped closing — those get a word.

### Multi-select filters

Only inside column filter popovers or local table/panel filters. Checkboxes inside the popover with
`Clear` / `Apply`; the trigger shows a count, not a long list; active filters may appear as chips in
the table toolbar.

### Checkboxes

16px, square, required clickable label. Row checkbox column exists only if bulk actions exist;
indeterminate state required for select-all. Do not use checkboxes for mutually exclusive choices.

### Badges & chips

Badges are read-only status/metadata: height 18–20px, square, max 2 per row, strong status colors
only for real states — never buttons, never filters. **No pills.** A status badge is an 8px solid
square plus a mono uppercase word (`■ ONLINE`); a metadata chip is a hairline-outlined box with mono
lowercase text (`push`), no fill. `unknown` uses a **hollow** square and the word `неизвестен` — not
an em dash. (This line used to say "an em dash", contradicting § Red two screens up, which spells out
why: a dash is punctuation, not a state, and the operator cannot tell "we don't know" from "not
applicable". § Red wins; it carries the reasoning.) Chips are interactive active
filters: max 3 inline then `+N`, used in local table toolbars, removal updates state.

### Tooltips

Short micro-help (~120 chars max), non-interactive, for icon-only controls, metric formulas, column
definitions, disabled controls. **Never** the only place a critical value or screen-day evidence lives.

### Icons

Inline SVG only, 16px, stroke 1.75–2px, muted by default and primary when active. Icon-only controls
need tooltips/labels. No emoji, no external icon libraries, no decorative pictograms or mascots.

### Menus & popovers

Custom, compact, calm. Sit on `--surface-soft` with a `--line` border and `--shadow-popover` so they
read above the workspace. Positioned under the trigger, width matches or slightly wider, max height
280px, item height 34px, selected uses `--primary-soft`, hover uses `--row-hover`, close on selection
for single-select, Apply/Clear for multi-select. No browser-default dropdowns.

---

## Tables

Tables are the primary enterprise UX primitive.

**What holds tables together is this contract, not a Figma component.** A Figma instance cannot
accept children, so a "row with a slot" does not exist — faking it means a bespoke component per
table shape, which is the disease, not the cure. So in Figma, tables are assembled from atoms on
the page and `Grid / Row` stays a template for the canonical five-column case. Consistency comes
from the numbers below being obeyed: row height, zebra, padding, column-head style, action column.
In code the reuse is real — there a generic table component is both possible and wanted.

```txt
РЕЕСТР ЭКРАНОВ ─────────────────────────────────────── 02   [ + ЭКРАН ]
+                                                                     +
┌────┬──────────────┬─────────────┬───────┬────────────┬─────────────┐
│ №  │ ЭКРАН    ↕ ⌯ │ АДРЕС   ↕ ⌯ │ СЛОТЫ │ СТАТУС ↕ ⌯ │             │
├────┼──────────────┼─────────────┼───────┼────────────┼─────────────┤
│ 01 │ Экран №1     │ push  10.0…│   4   │ ■ ONLINE   │ [ПИНГ][ИЗМ.]│
│    │ p1 · Алматы  │             │       │ 19.07 14:31│             │
├────┼──────────────┼─────────────┼───────┼────────────┼─────────────┤
│ 02 │ …            │             │       │            │             │
└────┴──────────────┴─────────────┴───────┴────────────┴─────────────┘
+                                                                     +
```

Column rules are drawn, rows are enumerated, the marker row carries the block's number and its one
primary action, and crosshairs mark the plate corners. Entity name in Manrope, everything machine-
generated in mono.

### Header controls

Sort and filter belong **inside column headers**, not in a separate toolbar dropdown. Every data
column has sort/filter slots; if a column can't support them, show no dead icon. Sort cycle
`none → asc → desc → none`; filter icon opens a compact column popover; active sort/filter icons use
`--primary`. Column filters replace global filters.

### Sticky header & zebra

```css
thead th { position: sticky; top: 0; z-index: 2; background: var(--table-header); }
tbody tr:nth-child(odd)  { background: var(--row-zebra); }
tbody tr:nth-child(even) { background: var(--surface); }
tbody tr:hover           { background: var(--row-hover); }
```

Sticky header only for the main table; nested/child rows get no sticky header.

### Toolbar & rows

Local toolbar only: table title, local search, active filter chips, reset (when filters active),
optional bulk action (when rows selected). Not allowed: global filters, separate sort dropdown, many
selectors, controls affecting unrelated sections. Row click opens a right drawer, expands the row, or
shows a detail panel. Do not make rows clickable if nothing happens.

---

## Screen-Day Evidence

The atomic record in this product is **one screen on one day** — that is what `SyncState`,
`RuntimeView` and `PlayerCalendar` describe, and it is the level at which an operator actually
debugs. Aggregates are not enough: if a screen says "кампания активна", the operator must be able to
reach *which plan revision that screen applied, which playlist it is playing right now, and how much
media it has downloaded*. The path is `парк → экран → его дни → день целиком`, never stopping at
`сводка + счётчики`.

Use one of: (1) a primary **Раздача** table (one row per screen-day); (2) screen table → drawer →
**Дни** tab; (3) expandable screen rows → per-day continuation rows; (4) campaign row → drawer →
target screens → days. At least one screen-day surface must exist.

Screen-day table — pick 6–9 visible columns from: Экран, Город, День, Статус раздачи, Причина,
Позиций, Плейлист, Ревизия плана / применённая, Медиа готово (файлы), Загрузка (байты),
Активных передач, Свободно на диске, Версия агента, Последний репорт, Возраст репорта. Keep it
readable; push the rest into the drawer.

Clicking a screen-day row opens a drawer with: сводка дня, что играет сейчас
(`playingPlaylist` / `playingItems` / `playingActive`), расхождение ревизий (`planStale`), прогресс
медиа, активные передачи, версия агента и время последнего репорта, следующая проверка. Search
covers screen id and name, city, campaign, partner, day, sync status and reason. Filters and sorts
live in the column headers / local toolbar only.

**Timezone is evidence, not decoration.** A screen has its own IANA `timezone`; a day boundary on
`p1 · Алматы` is not the same instant as on a screen in another zone. Always show which zone a day
is stated in — a screen-day row that omits it is ambiguous, and the operator will misread it.

**Acceptance:** a screen view is incomplete unless the operator can inspect every relevant
screen-day, rows are searchable and clickable, columns have contextual filter/sort, clicking reveals
plan/runtime/media detail, aggregates link back to screen-day evidence, and no screen-day evidence
hides only in a tooltip.

---

## Detail Drawers

Contextual details, not a second dashboard. Width 380–460px, opens from the right, header with title
and close button, sectioned content, tabs only when they cut clutter. Do not repeat all page metrics
or become a full report. Good tabs: `Обзор | Дни | Медиа | Лог`. The screen drawer includes a
**Дни** tab; the campaign drawer includes a **Экраны** tab.

---

## Unified Expandable Grid

For parent-child data where each parent has a few short child records. One grid, two row types;
parent and child share the column system. Do **not** render a mini table/card inside a parent row.

```txt
▸ | Кофейни Март | Кампания | Активна | 2026-03-01 | 4 слота | 6 экранов
▾ | Кофейни Март | Кампания | Активна | 2026-03-01 | 4 слота | 6 экранов
  ├ p1 · Алматы  | Экран    | Раздан  | 2026-03-01 | 4/4     | онлайн
  └ p5 · Астана  | Экран    | Ожидает | 2026-03-01 | 0/4     | офлайн
```

Dedicated expander column; expanded parent uses `--row-selected`; child rows ~38px with a subtle
branch line and no own header/card; parent rows ~52px. Row click toggles expansion; chevron does the
same and stops propagation. Search includes child data and keeps matching parents visible; sort
applies to parent rows only; filter preserves grouping. If children need their own search, filters,
actions, forms, comments, or long history, use a drawer/detail page instead.

---

## Grouped Trend Panel

Use when comparing two related values across discrete periods/categories (ёмкость слотов vs занято,
planned vs actual, open vs resolved). One focused section, not a widget grid. Parts: panel header,
readout row, grouped bar chart, selected-category details, interpretation row.

Header carries one compact local selector affecting only this panel — no global filters. Readout
states the result first (`Свободных слотов нет на 3 из 6 недель.`), max 3 supporting metrics.
Chart: 2 series default (3 max), 5–8 categories max, muted grid lines (`--chart-grid`), one
accent-red series (`--chart-demand`) + one dim comparison (`--chart-capacity`), no rainbow/gradient/
3D, no chart library by default. Clicking a category
updates a details row (`Неделя W6 · Ёмкость 168 слотов · Занято 154 · Свободно 14`) — tooltip is
never the only way to read values. End with one interpretation + one next check.

---

## Charts

Charts are optional; tables are the default for evidence. Use a chart only when it answers a question
better than a table; otherwise use a quiet skeleton (plain `--surface-muted` rectangle, no icon, no
fake chart decoration). Allowed: grouped bar (discrete comparison), line (continuous trend), simple bar (ranked
categories), donut (2–4 parts only), sparkline (inside a row/card with a clear value). Limits: one
primary chart per screen, 1–3 series, 5–8 categories, 3–5 axis ticks, one local selector max. Every
chart has a title, short subtitle/readout, visible values or selected details, and an interpretation
or next check when analytical.

---

## Interaction Requirements

Every visible control must work with local state. Required when visible: sidebar nav changes the
active view; selector opens and changes value; table search filters rows; column sort changes order;
column filter popover filters rows; reset clears active table filters; row click opens a drawer or
expands; drawer close works; tabs/segments switch content; chart category click updates selected
details. **Remove any control that does not work** — this is also the Golden Rule in miniature.

---

## Implementation Guidance

Default stack: React; TypeScript where appropriate; local state; static mock data arrays; plain CSS
variables; inline SVG icons; no backend; no auth; no routing unless already present; no external UI
kit; no chart library by default.

Avoid: Material UI, Bootstrap, shadcn/ui, heavy Tailwind-only styling, icon libraries, animation
libraries, chart libraries, external image URLs, stock avatars.

Token discipline (ties into `Design Tokens`): every component reads `var(--token)` — never a raw hex,
raw px radius, or raw font literal — so a palette/theme swap (planned) is a single edit or a Figma
re-sync, not a repo-wide find-and-replace.

---

## Do's and Don'ts

**Do:** preserve the fixed shell; one primary workspace pattern; one question per page; answer before
evidence when useful; one primary evidence table/grid; filters in column headers or local component
headers; zebra rows and sticky headers; expose screen-day evidence; use drawers or expandable rows
for details; keep every control working; keep design within real code capability.

**Don't:** global filters; filter card under the page title; global search; metrics competing with the
table; card grids for every number; many equal mini tables; native `<select>`; separate toolbar sort
dropdowns; critical values hidden in tooltips; static report walls; decorative charts, rainbow colors,
gradients, or heavy shadows; controls or frames the code can't back.

**Don't, dark-specific:** pure `#000` or pure `#FFF`; light/white panels inside the shell; red used
as decoration rather than signal; `--primary` and `--danger` in the same control group; glow on
anything that is not an active rail or a live status dot; more than two glows on screen; `--text`
below `#8B9198` for anything a user must read.

**Don't, form-specific:** any corner radius (routing elbows excepted); pill-shaped badges; a primary
action on its own line instead of inline with the section marker; more than one filled button per
screen region; a borderless "clean list" where the primary grid belongs; crosshairs anywhere but the
four corners of that grid; markers, rules, or crosshairs in `--primary`; mono on human prose;
uppercase on long Russian labels or nav items; decorative diagram lines, node dots, or hex frames
that encode nothing.

**Don't, drawing-specific:** diagonal routes; relation lines crossing over a block instead of behind
it; a fifth line weight; dashed or dotted used decoratively rather than for provisional/inferred;
circular tiles for non-human entities; mixing `↗` with other arrow glyphs; stretching a block to
fill empty vertical space; a flat undivided surface larger than 400×400; elevation or shadow used to
signal selection; grain on anything but `--canvas`; a third red element on one page.

---

## Acceptance Checklist

Before shipping a screen (or a Figma frame), verify:

```txt
Shell is fixed and clean.
Sidebar does not clip or overlap content.
There are no global filters.
The page answers one main question.
There is one primary evidence surface.
Metrics are limited to 2–3 supporting values.
Tables have sticky headers, zebra rows, and column-level sort/filter icons.
Search is local to the table it filters.
Rows open details or expand.
Screen and campaign views expose per-screen, per-day evidence.
Screen-day rows are searchable and clickable.
Any stated day carries the screen's timezone.
Charts have visible values and a business interpretation.
No native select elements are used.
No dead controls are visible.
Every color/radius/type comes from a token, not a literal.
Surfaces step correctly: shell darkest, then workspace, then popovers/drawers.
Red appears at most once per screen region, and never next to a destructive action.
Offline states use --offline (grey), not --danger.
Glow appears only on an active rail or a live status dot, twice at most.
Every corner is square.
Each content block has a marker line with a sequential number.
The block's primary action sits inline in its marker row.
The primary grid draws column rules, enumerates rows, and carries four corner crosshairs.
Machine values are mono; human prose is Manrope.
Metric values are heavy numerals, not body weight.
Only one filled button per screen region; all other actions are outlined.
Line weights come from the four-step scale; adjacent surfaces are separated by a line.
Relations are drawn as orthogonal routes with elbow turns and junction dots, passing behind blocks.
Dashed means provisional, dotted means inferred — and nothing is dashed or dotted decoratively.
Selection reads as a recess (darker fill + rail), never as elevation.
The accent appears as a source and at most one echo.
Empty vertical space is left empty; no block is stretched to fill it.
Surfaces over 400×400 are subdivided by panel joints.
The design matches what the code can actually do (Golden Rule).
Figma frame, code, and this contract agree — or the mismatch is flagged.
The screen is readable in 10 seconds.
```

Final result: a simple, calm, readable enterprise product — matched to real code capability, tokenized
for easy reskinning, and kept in sync between VS Code and Figma via MCP.