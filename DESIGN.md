---
name: "Rhizome"
description: "Dense, calm professional workbench for structured code and markdown context."
colors:
  primary-red: "#fd4f57"
  primary-red-hover: "#e63e46"
  primary-red-deep: "#c8313a"
  primary-red-soft: "#ffeaec"
  primary-red-line: "#fccfd2"
  primary-red-ink: "#9c1d24"
  primary-red-dark: "#ff5a62"
  focus-ring-dark: "#ff6b72"
  connection-teal: "#16cbc4"
  connection-teal-soft: "#d8f7f5"
  connection-teal-ink: "#0b6a66"
  link-dark: "#75b9b5"
  success-green: "#2f8a50"
  success-green-ink: "#1e6b3b"
  success-green-soft: "#e4f3e8"
  success-green-dark: "#4cb873"
  success-green-ink-dark: "#7fd69c"
  info-blue: "#3295bd"
  warning-gold: "#dcad66"
  warning-soft: "#fbefd4"
  warning-ink: "#8a5a0f"
  ink: "#1f1e1d"
  ink-muted: "#5b5955"
  ink-faint: "#6b6965"
  surface: "#ffffff"
  surface-tint: "#f5f5f3"
  surface-strong: "#ebeae7"
  border: "#e3e2de"
  border-strong: "#cfcdc8"
  border-faint: "#edece9"
  sheet: "#f8f8f7"
  leaf: "#ffffff"
  band: "#efeeec"
  row-hover: "#f1f1ee"
  rule: "#dddcd8"
  rule-faint: "#e9e8e5"
  mark-quiet: "#e4e2dd"
  ink-dark: "#ecebe9"
  ink-muted-dark: "#b8b5b0"
  ink-faint-dark: "#9c9994"
  bg-dark: "#151413"
  surface-dark: "#1c1b1a"
  surface-tint-dark: "#242321"
  surface-strong-dark: "#2d2c2a"
  border-dark: "#33312f"
  border-strong-dark: "#45433f"
  sheet-dark: "#1c1b1a"
  leaf-dark: "#252422"
  band-dark: "#292826"
  row-hover-dark: "#232220"
  rule-dark: "#3a3835"
  rule-faint-dark: "#302e2b"
  mark-quiet-dark: "#3a3835"
  chrome-text: "#f4f3f1"
  graphite-chrome: "#45433f"
  graphite-top: "#3b3936"
  graphite-muted: "#cbc7c1"
  graphite-pill: "#f1efec"
  graphite-pill-text: "#2b2a28"
  graphite-chrome-dark: "#2b2a28"
  graphite-top-dark: "#232220"
  slate-chrome: "#3d4654"
  spruce-chrome: "#2f4a47"
  oxblood-chrome: "#573538"
  indigo-chrome: "#3c3d63"
  white: "#ffffff"
typography:
  display: { fontFamily: "Merriweather, Georgia, Times New Roman, serif", fontSize: "24px", fontWeight: 900, lineHeight: 1.18, letterSpacing: "-0.015em" }
  headline: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "19px", fontWeight: 700, lineHeight: 1.2, letterSpacing: "-0.01em" }
  leaf-title: { fontFamily: "Merriweather, Georgia, Times New Roman, serif", fontSize: "22px", fontWeight: 900, lineHeight: 1.3, letterSpacing: "-0.012em" }
  band-record: { fontFamily: "Merriweather, Georgia, Times New Roman, serif", fontSize: "13.5px", fontWeight: 900, lineHeight: 1.5, letterSpacing: "-0.008em" }
  section: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "18px", fontWeight: 600, lineHeight: 1.35, letterSpacing: "-0.005em" }
  section-heading: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "15px", fontWeight: 600, lineHeight: 1.35, letterSpacing: "0" }
  title: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "16px", fontWeight: 600, lineHeight: 1.25, letterSpacing: "-0.005em" }
  prose: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "15px", fontWeight: 400, lineHeight: 1.6, letterSpacing: "0" }
  body: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "14px", fontWeight: 400, lineHeight: 1.45, letterSpacing: "0" }
  secondary: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "13px", fontWeight: 500, lineHeight: 1.3, letterSpacing: "0" }
  label: { fontFamily: "Inter, -apple-system, system-ui, Segoe UI, sans-serif", fontSize: "13px", fontWeight: 500, lineHeight: 1.35, letterSpacing: "0" }
  mono: { fontFamily: "JetBrains Mono, ui-monospace, Menlo, Consolas, monospace", fontSize: "12px", fontWeight: 500, lineHeight: 1.4, letterSpacing: "0" }
rounded:
  sm: "3px"
  base: "4px"
  md: "6px"
  lg: "10px"
  palette: "14px"
spacing:
  xxs: "4px"
  xs: "6px"
  sm: "8px"
  md: "10px"
  lg: "14px"
  xl: "18px"
  xxl: "24px"
  xxxl: "32px"
components:
  button-primary: { backgroundColor: "{colors.primary-red-deep}", textColor: "{colors.white}", typography: "{typography.secondary}", rounded: "{rounded.base}", padding: "4px 10px" }
  button-secondary: { backgroundColor: "{colors.surface}", textColor: "{colors.ink}", typography: "{typography.secondary}", rounded: "{rounded.md}", padding: "0 10px", height: "28px" }
  button-ghost: { backgroundColor: "transparent", textColor: "{colors.ink-muted}", typography: "{typography.body}", rounded: "{rounded.md}", padding: "0 8px", height: "30px" }
  input-find: { backgroundColor: "{colors.surface}", textColor: "{colors.ink}", typography: "{typography.body}", rounded: "{rounded.md}", padding: "0 10px", height: "30px" }
  chip-type: { backgroundColor: "{colors.surface-tint}", textColor: "{colors.ink-muted}", typography: "{typography.label}", rounded: "{rounded.sm}", padding: "1px 6px" }
  sidebar-row: { backgroundColor: "{colors.graphite-chrome}", textColor: "{colors.graphite-muted}", typography: "{typography.body}", rounded: "{rounded.md}", padding: "0 10px 0 8px", height: "30px" }
  sidebar-row-active: { backgroundColor: "{colors.graphite-pill}", textColor: "{colors.graphite-pill-text}", typography: "{typography.body}", rounded: "{rounded.md}", height: "30px" }
  ledger-row: { backgroundColor: "{colors.sheet}", textColor: "{colors.ink}", typography: "{typography.body}", padding: "0 16px 0 22px", height: "36px" }
  ledger-row-selected: { backgroundColor: "{colors.leaf}", textColor: "{colors.ink}", typography: "{typography.body}", padding: "0 16px 0 22px", height: "36px" }
  ledger-band: { backgroundColor: "{colors.band}", textColor: "{colors.ink}", typography: "{typography.body}", padding: "0 16px 0 22px", height: "32px" }
  leaf: { backgroundColor: "{colors.leaf}", textColor: "{colors.ink}", typography: "{typography.body}", padding: "20px 28px 28px", width: "460px" }
  finder-palette: { backgroundColor: "{colors.surface}", textColor: "{colors.ink}", typography: "{typography.body}", rounded: "{rounded.palette}", width: "640px" }
  segmented-track: { backgroundColor: "{colors.surface-tint}", textColor: "{colors.ink-muted}", typography: "{typography.secondary}", rounded: "{rounded.md}", padding: "2px", height: "28px" }
  segmented-selected: { backgroundColor: "{colors.surface}", textColor: "{colors.ink}", typography: "{typography.secondary}", rounded: "{rounded.base}", padding: "0 9px", height: "22px" }
  link-prose: { textColor: "{colors.connection-teal-ink}", typography: "{typography.body}" }
---

# Design System: Rhizome

## 1. Overview

**Creative North Star: "The Structured Workbench"**

Rhizome is a precise professional workbench for structured markdown, code context, ontology, and agent collaboration. It is not a consumer notes app and not an AI chat wrapper. Developers and technical leads use it mid-task, so its surfaces stay dense while exposing provenance, relations, status, and next actions.

The shipped workbench follows a Slack-like model. One soft, tinted chrome colour carries the top bar and the sidebar; the work sits on a white content panel inset from the window with a rounded corner; one header line stays quiet and keeps rarely used controls one click away; and fuzzy finders (⌘P, and in Rhizome Desktop ⌘O and ⇧⌘O) replace long navigation lists. Inside the panel, a page that lists records is a **Ledger**: the list is a faint sheet, the open record a white leaf beside it, and the selected row turns white and joins the leaf. Five presets share the same light and dark content colours. Linux Desktop can also follow the active Omarchy palette across the whole workbench.

The identity stays Atomic Object's: warm near-black ink, AO red for focus and risk, teal for connection, Merriweather for a note's name, and JetBrains Mono for identifiers, paths, and code. Inter carries the working UI. The compact red diamond in the top bar remains a temporary app-shell marker; the runner-r mark in `docs/brand/` is the reviewed identity.

The supported product surface is desktop web and Rhizome Desktop. Optimize for 1100 to 1920px working widths; narrower windows reflow where layouts naturally allow it.

**Key Characteristics:**

- Dense but calm: a 14px UI base, 30–36px rows, and progressive disclosure instead of stacked control bands.
- One tinted chrome layer, a white content panel, a faint sheet under every list, and hairlines.
- Prose lives in the open record. A list keeps a mark, a title, one supporting line, people, and a date.
- Typography that separates roles: Merriweather for a note's name, Inter for UI, prose, and every number, JetBrains Mono for identifiers, paths, and code.
- Red is rare and marks the exception: a passed date or a failure. Selection is the leaf's white, never red.
- Status always pairs colour with shape, text, or position. Each status word keeps one mark everywhere: Active is a blue half circle; Complete, Done and Success are a quiet check; unsaved changes use gold triangles; failure, Blocked and Risk use red exclamation discs; Draft, Planned and Proposed use neutral rings; Archived, Dropped and Cancelled use muted dashed rings. Schema tones and lifecycle positions cannot override these words.

## 2. Colors

Neutral surfaces carry the interface, the theme's chrome frames it, red appears only for focus, the one commit action, and real risk, and teal marks relationships and provenance.

Every colour in `web/src/tokens.css` is a `light-dark()` pair resolved by the root `color-scheme`. Appearance follows the operating system unless the root carries `data-appearance="light"` or `"dark"`; Rhizome Desktop sets the app appearance natively. The frontmatter lists light values with `-dark` keys for the dark counterparts that matter. Components read semantic tokens (`--text`, `--surface`, `--border`, `--accent`, `--link`, `--chrome-*`), never the `--ao-*` brand values, or they would not switch appearance.

### Primary

- **AO Red** (`primary-red`; `primary-red-dark` in dark): the `--accent` token. Marks, risk dots, problem counts' shapes, and the brand diamond. White on it is only 3.3:1, so it never fills a labelled control.
- **Deep Red** (`primary-red-deep`): `--accent-fill` and the light `--focus-ring`. Fills the one commit action (Save, Run, the GraphiQL execute button) at 5.3:1 with white, and draws every keyboard focus ring. Dark focus uses `focus-ring-dark`.
- **Red Ink** (`primary-red-ink`): red text such as problem counts on light surfaces and `--syntax-tag`.
- **Red Soft and Line** (`primary-red-soft`, `primary-red-line`): risk backgrounds and borders (error boundaries, refused changes) and text selection highlight. `primary-red-line` is also `--chrome-risk`, the problem count on the chrome.

### Secondary

- **Connection Teal** (`connection-teal`): relation lines and the linked chart series.
- **Link Teal** (`connection-teal-ink`; `link-dark` in dark): `--link`, the colour for links and relationships inside prose and a record's leaf, with a 45% teal underline (`--link-line`) that goes solid on hover.
- Dark link teal is `#75b9b5`: WCAG sRGB relative-luminance contrast is **7.67:1** on `--surface` (`#1c1b1a`) and **7.00:1** on `--surface-sunk` (`#242321`), above AA 4.5:1. The quieter tone also supplies the dark `--link-line` tint.
- **Teal Soft** (`connection-teal-soft`): provenance backgrounds.
- **Success Green** (`success-green`, `--success`; `success-green-dark` in dark): the mark of a good verdict (the ✓ ring of a clean validation, the check of an all-clear answer), 3:1 on every surface. A finished record is a muted check, not green. `--success-ink` (`success-green-ink`, `success-green-ink-dark`) is success text and clears 4.5:1; `--success-soft` (`success-green-soft`) is a success background. Success is never teal, so a passing check never reads as a link.

### Tertiary

- **Info Blue** (`info-blue`): the in-progress status mark and informational tints.
- **Warning Gold** (`warning-gold`, `warning-soft`, `warning-ink`): staged (unsaved) edits everywhere, the dirty tab dot, warnings, the connection banner, and a record gone quiet or stale. Gold means "look again", never "failed".
- **Type palette** (`--type-1` … `--type-13`, each with an `-ink` text variant): twelve saturated categorical hues, plus slot 8, the warm-gray neutral for untyped notes and essential edges. Code keeps its separate `--graph-code` gray. Fills and dots clear 3:1 and text variants clear 4.5:1 against all three content surfaces in each appearance. Dark mode uses its own brighter, saturated colours. Teal stays reserved for links and connections, and red for risk.
- **One colour per type.** `web/src/lib/typePalette.ts` owns type tokens for the leaf's kind line, Finder, Atlas, ontology pages, chips, Explorer and Overview legends. Concrete types use one vivid token everywhere. An interface shares the token of its implementor with the most records (name order breaks ties); an interface without implementors uses the name hash. Code retains its separate Explorer colour. Labels and shapes accompany colour.
- Keep the assignment order `1, 6, 7, 5, 2, 3, 4, 11, 10, 12, 13, 9`: name order, types with records first, with a hash fallback for unlisted names. Hue families remain stable. Grass, chartreuse, and emerald differ in hue and lightness; gold, orange, and copper replace overlapping browns. Twelve hues cannot all remain distinct under common colour-vision deficiencies: retain labels, legends, and shapes, and never encode meaning through colour alone.

| Slot | Hue        | Light fill | Light ink | Dark fill / ink       |
| ---- | ---------- | ---------- | --------- | --------------------- |
| 1    | Blue       | `#1264df`  | `#1453b8` | `#63a6ff`             |
| 2    | Pink       | `#c32ca4`  | `#a31c89` | `#f16cce`             |
| 3    | Gold       | `#aa7400`  | `#885c00` | `#f5bd27`             |
| 4    | Indigo     | `#3238ae`  | `#3238ae` | `#a1a0ff`             |
| 5    | Grass      | `#278b19`  | `#226d16` | `#70d54b`             |
| 6    | Orange     | `#d05200`  | `#aa4200` | `#ff9848`             |
| 7    | Violet     | `#853de0`  | `#7130bf` | `#bd88ff`             |
| 8    | Neutral    | `#8a8682`  | `#5c5853` | `#a29d97` / `#c9c4bd` |
| 9    | Sky        | `#007eae`  | `#006b94` | `#49c8ff`             |
| 10   | Orchid     | `#9c168e`  | `#921584` | `#ef9de4`             |
| 11   | Chartreuse | `#697900`  | `#566400` | `#c4da36`             |
| 12   | Emerald    | `#00652e`  | `#00652e` | `#38bc78`             |
| 13   | Copper     | `#98420a`  | `#98420a` | `#df8746`             |

- **Series palette** (`--series-1` … `--series-8`): neutral `#5c5853 / #c9c4bd`, sky `#007eae / #49c8ff`, gold `#aa7400 / #f5bd27`, secondary neutral `#85817b / #96918a`, pink `#c32ca4 / #f16cce`, chartreuse `#697900 / #c4da36`, orange `#d05200 / #ff9848`, blue `#1264df / #63a6ff` (light / dark). Keep neutral first, with saturated hues shared with the type palette. `--series-link` remains connection teal `#16cbc4 / #2fd3cc`, reserved for linked amounts.
- **Knowledge kind groups** (`--kind-statements`, `--kind-intent`, `--kind-risks`, `--kind-other`): the AO KB Knowledge site's four kind groups ([[ao-kb-knowledge-site|SPEC-0135]] R3), blue `#1264df / #4b92f5`, magenta `#9c168e / #c65ab9`, orange `#d05200 / #e36e1d`, and the `--type-8` neutral for Other kinds (light / dark). The light values are the type hues 1, 10, and 6; the dark values are those hues mixed toward their light values, because the house dark hues fail the colour-vision check. They pass the dataviz palette validator in both appearances (worst simulated separation 13.3 light, 10.1 dark, each at least 3:1 on the surface); the recorded results are in the effort's Execution Notes. Use them only for kind-group marks with a text label beside them, never for confidence or status, and never in the sidebar panel. Relationship lines on the content surface use `--link`, not connection teal, which measures 2.02:1 on light. The site's charts set type at fixed sizes (SPEC-0135 R8): base text, captions, and the matrix body are 14px; legends, axis labels, and column heads are at least 13px, so its chart axes are larger than the house 12px data-tick allowance; nothing is smaller than 12px, and only identifiers (AO IDs, paths, locators) use 12px mono.

### Neutral

The content area uses the sheet, the leaf, and one stronger tint per appearance, separated by clear lightness steps.

- **Ink** (`ink`; `ink-dark`): primary text and structural strokes. A warm near-black, not pure black.
- **Muted and Faint Ink** (`ink-muted`, `ink-faint`; dark counterparts): metadata, column heads, labels, counts, and placeholders. `ink-faint` is the lightest text allowed; it still clears 4.5:1 on the tint.
- **Sheet** (`sheet`; `sheet-dark`): `--sheet`, the surface under every list of records, its column head, and its empty and loading states.
- **Leaf** (`leaf`; `leaf-dark`): `--leaf`, the open record and the selected row that joins it. White in light; one step above the sheet in dark.
- **Band** (`band`; `band-dark`) and **Row hover** (`row-hover`; `row-hover-dark`): `--band` heads a group of rows, `--row-hover` follows the pointer.
- **Rules** (`rule`, `rule-faint`; dark counterparts): `--rule` parts the sheet from the leaf and closes the leaf's foot; `--rule-faint` parts rows and facts.
- **Quiet mark** (`mark-quiet`; `mark-quiet-dark`): `--mark-quiet`, the fill of someone else's initials. Yours are ink.
- **Surface** (`surface`; `surface-dark`): the content panel, notes, the right pane, popovers, and the finder.
- **Tint** (`surface-tint`; `surface-tint-dark`): one value behind `--bg`, `--bg-tint`, `--surface-alt`, and `--surface-sunk`. Board columns, filter bands, code backgrounds, the editor's hover state, and loading placeholders.
- **Strong Tint** (`surface-strong`; `surface-strong-dark`): count badges on tool buttons.
- **Borders** (`border`, `border-strong`, `border-faint`; dark counterparts): `border` separates regions and outlines controls, `border-strong` outlines inputs, segmented controls, and overlays, and `border-faint` separates the properties block. In a ledger the rules above take their place.

In dark mode the content panel has a 1px inset outline at 8% white; cards and board cards use the strong dark border (`#45433f`). Light mode retains its existing panel and card edges.

### Chrome themes

Each preset sets the chrome tokens on `html[data-theme]`, including `--chrome-bg` (sidebar and inset frame), `--chrome-top` (top bar, one step darker), `--chrome-text`, `--chrome-muted`, `--chrome-pill` with `--chrome-pill-text` (the active sidebar row), and the derived `--chrome-raised` (hover, 9% text mix) and `--chrome-active` (current top-bar tab, 16% mix). Selection (`--selection`, `--selection-edge`) is tinted from the chrome, so it changes with the theme.

- **Graphite** (`graphite-chrome`, `graphite-top`, default): warm charcoal. Dark appearance deepens it (`graphite-chrome-dark`, `graphite-top-dark`) and turns the pill into a raised charcoal with light text.
- **Slate** (`slate-chrome`): cool blue-gray.
- **Spruce** (`spruce-chrome`): deep green-teal.
- **Oxblood** (`oxblood-chrome`): muted dark red. It is the chrome, not a risk signal; risk in the chrome stays `--chrome-risk`.
- **Indigo** (`indigo-chrome`): muted blue-violet, never a purple-on-white gradient.

Every preset clears 4.5:1 for chrome text and muted chrome text in both appearances. `web/src/lib/themes.test.ts` checks every pair.

For presets, `--chrome-link` (`#75b9b5` in both appearances) is the one accent for drawing on the chrome, such as the Notes sidebar panel's relationship lines and highlighted marks ([[experiences|SPEC-0136]] R6). It is for lines and marks only, never text: it clears 4.25:1 on every chrome background, which `themes.test.ts` checks, below the 4.5:1 text needs. Panel text stays `--chrome-text` and `--chrome-muted`, and `--link` fails 3:1 on the chrome, so it never draws there.

**Follow Omarchy** is the Linux Desktop default when `~/.local/state/omarchy/current/theme/colors.toml` supplies a valid palette and no theme was saved. The background, foreground and accent drive both chrome and content. Match System follows the palette’s mode. Choosing the opposite appearance swaps the background and foreground. To stop following, choose any preset in Settings → Appearance. If the palette becomes unavailable, Desktop uses Graphite until it returns.

### Named Rules

**The Red Rarity Rule.** Red is for focus, the one commit action, and real risk. A normal screen has red on only a few high-signal elements; a selected row, a chosen enum value, and an active tab are never red.

**The Teal Means Connection Rule.** Teal means a link, a relationship, or provenance, inside prose or a record's leaf. It is never an action, navigation, a record title in a list, decoration, or a status: success is green (`--success`), and people (assignees) are ink, not links.

**The One Validation State Rule.** Clean validation uses the shared `ValidationCheck` green check-circle. A clean validation result reads "✓ No validation issues" in Briefings and "✓ No issues" on Problems (the Problems status line, Briefing, strips), once per screen, with the ✓ in `--success` and the words in `--success-ink` or ink. A result with problems reads as a count, "3 issues". Never "No issues found", "0 issues", "Valid", or a second clean badge on the same screen.

**The Chrome Owns the Theme Rule.** Presets recolour only the top bar, sidebar, and selection. Follow Omarchy also colours the content panel.

**The Sheet and Leaf Rule.** A list sits on the sheet and the open record on the leaf. A page that lists nothing, such as a note, is white. These and the band are the only near-whites; adjacent surfaces must differ by a visible step or a rule.

**The Exception Rule.** Colour marks the exception. Red is a passed date or a failure; gold is quiet, stale, or unsaved. Colour the value, not its row, and say why in its label. If most rows would be coloured, colour none and put the count in the column head.

## 3. Typography

The three families are self-hosted (`web/public/fonts`, `font-display: swap`): Inter as variable woff2 subsets, JetBrains Mono, and Merriweather. The host, every custom-view frame, and the desktop shell load the same files, with no third-party font requests.

**Display Font:** Merriweather, Georgia, Times New Roman, serif
**Body Font:** Inter, -apple-system, system-ui, Segoe UI, sans-serif
**Label/Mono Font:** JetBrains Mono, ui-monospace, Menlo, Consolas, monospace

**Character:** Merriweather gives a note its name; Inter carries the working UI and note prose with neutral, legible density; JetBrains Mono marks identifiers, paths, schema fields, GraphQL, and code, so evidence reads as evidence. Counts, dates, and ages are Inter.

### Hierarchy

The scale is fixed: `--fs-xs` 12, `--fs-sm` 13, `--fs-base` 14, `--fs-md` 15, `--fs-lg` 16, `--fs-xl` 18, `--fs-2xl` 24. Three titles sit between its steps: the header's 19px, the leaf's 22px (25px in a wide leaf), and a record band's 13.5px. Chrome uses weights 400, 500, and 600; 700 is reserved for view titles and 900 for Merriweather.

- **Display** (Merriweather 900, 24px, 1.18): the note title on its own page.
- **Leaf title** (Merriweather 900, 22px, 1.3; 25px once the leaf is 560px wide): the open record's name. A record named by a sentence, such as a decision or an action, takes Inter 600 at 18/26 instead.
- **Record band** (Merriweather 900, 13.5px): a band whose heading is itself a note, such as a spec over its stories. A band that states a threshold or a status is Inter 600 at 14px.
- **Headline** (Inter 700, 19px, 1.2, -0.01em): every page title in the header line: collections, Problems, Agent, Tasks. Its count is 15px in faint ink.
- **Section** (Inter 600, 18px, 1.35): H2 in a note. H1 inside a body is 24px; H4–H6 drop to 15px muted.
- **Section heading** (Inter 600, 15px, 1.35, `--section-font` in `--section-color`, with `--section-gap` 10px below; `.section-heading`): a block or section title in a view body (Briefing blocks, Overview sections, grouped lists, a pane's section). It outranks the 14/500 row titles under it, which outrank 13px metadata.
- **Lead** (Inter 400, 15/23): the record's summary under the leaf title, and a page's one-sentence answer.
- **Title** (Inter 600, 16px, 1.25): H3 in a note and the sidebar's repository or vault name.
- **Prose** (Inter 400, 15px, 1.6): note body text, held to a 540px measure (65–75 characters).
- **Body** (Inter 400, 14px, 1.45): the UI base: table cells, sidebar rows, tabs, controls, and popovers. Title cells use 500.
- **Secondary** (Inter 500, 13px): column heads, document tabs, property and record labels, tool buttons, and the right pane's tabs.
- **Label** (Inter 500, 13px, 1.35, `--label-structure`, also exposed as `--label-font`, with `--label-color`): the one style for rail group heads, column heads, the Properties heading, finder group headings, and fact labels; never a block heading over rows, which takes the section heading. Sentence case, no tracking, no uppercase eyebrows.
- **Mono** (JetBrains Mono 500, 12px): identifiers, paths, code, and kbd hints, nothing else. The key hints in a leaf's foot are the exception: 12px Inter, because they label a button. Counts, dates, ages, and stats strips are Inter with tabular figures (`.num`), never mono. `code`, `kbd`, `samp`, and `pre` default to JetBrains Mono globally, so mono never falls back to the browser's Courier.

### Named Rules

**The Product Type Rule.** Inter owns the working UI and note prose. Merriweather is a note's name and nothing else: on its own page, on its leaf, and on a band that is that note. Page titles are Inter 19/700, and a record's title in a row is Inter 14/500.

**The Scoped Figures Rule.** Tabular figures (`font-variant-numeric: tabular-nums`) apply only to number-bearing elements: counts, dates, ages, ids, and numeric cells. `.num` (base.css) sets Inter with tabular figures for any number or date outside a styled cell. Never set them globally; Inter widens the hyphen under `tnum`, which breaks titles and prose.

**The Fixed Scale Rule.** Product type uses the fixed token sizes, not viewport-fluid scaling, so dense tools stay predictable at every window width.

**The Human Label Rule.** Outside the Ontology Schema tab and code, show types and fields by their human display labels in sentence case ("Acceptance criteria", "Technical spec", "Effort note", "Next step"), never raw identifiers (`AcceptanceCriterion`, `featureAreas`): type `label`/`pluralLabel`, humanized field names, enum labels, and note titles with their Markdown stripped. An exact identifier appears only as secondary mono evidence where a reader inspects schema, and otherwise stays in `title` attributes. The helpers live in `web/src/lib/labels.ts` and `useTypeLabel`.

**The Structural Label Floor.** Sub-group headers, sidebar sublabels, rail sections and groups, legends, and column headers are at least 13px/500. Use `--label-structure: 500 13px/1.35 var(--font-sans)`. 12px is reserved for mono paths, IDs, and data ticks such as chart axes. Sidebar rows share one 16px leading slot: All notes, Recently changed, and Problems have an icon, groups have their disclosure chevron, and views and types leave it empty. Sibling labels align in one column; nested types retain their hierarchy indentation. An empty type row is hidden only when a saved view with the same display name exists in its group.

**The Section Outranks Rows Rule.** A block or section heading is 15/600 with 10px below (`--section-font`, `--section-gap`, `.section-heading`); row titles under it stay 14/500 and metadata 13px. A 12px label never heads a block of rows.

**The Mono Evidence Rule.** Use JetBrains Mono only for identifiers, paths, and code: ids, file paths, schema fields, commands, query fragments, and code references.

**The Numbers and Dates Rule.** Counts, absolute dates, relative times, intervals ("3d", "in 6d", "27h ago", "every 7d"), and stats strips are Inter with tabular figures (`.num`) on every surface, never mono.

**The Plain Reader Rule.** Readers never see developer language: schema setup hints, internal field names, and system diagnostics (versions, accounts, probe output) sit behind an info disclosure, with at most one plain sentence visible. An empty cell or value is a muted "—".

**The Distinguishing Truncation Rule.** Truncation keeps the part that tells items apart: paths and ids truncate in the middle, record titles take two lines before they cut where a sentence names the record (one line in a dense table, with the whole title in the leaf), and prose cuts at a word boundary with "…". A path's directories give way before its filename (the finder splits them into a shrinking directory span and a filename span).

**The Empty Data Recedes Rule.** A column whose values are all empty is hidden, not shown as a column of dashes. A scattered empty cell or value is a muted "—" at reduced emphasis (`.empty-dash`, faint ink, weight 400).

## 4. Layout

**Shell.** A 44px top bar on `--chrome-top` holds the brand (never a vault name, so nothing shifts between sections; the sidebar, or GraphQL's view header, names the vault), the sidebar toggle, the section tabs (Notes, Ontology, Explorer, Agent, Tasks, GraphQL), a centred global search up to 560px wide, and the tools. Below it every section is the same workbench on `--chrome-bg`: the themed sidebar, then the content panel, inset 6px from the right and bottom with a 10px corner. With the sidebar hidden, the panel insets 6px on the left too.

**Resizable panes.** The sidebar ranges from 200 to 400px (264 default) and never takes more than 45% of the window. The right pane ranges from 280 to 560px (340 default), and a ledger's leaf from 360 to 760px (460 default). Each has an 8px drag handle on its inner edge that shows a 2px line on hover and a red line on keyboard focus; it is a `role=separator` that moves in 16px steps with the arrow keys and jumps to its bounds with Home and End. Widths and collapsed state persist per browser; the sidebar's are shared by every section and change only when the user changes them, never on search or a section switch.

**One right pane.** The right pane hosts Info, Outline, and Graph for an active note, and Chat. A record chosen in a list never opens there: it opens in the list's own leaf. Its 40px header matches the note's control bar; `]` toggles it. Below 1200px wide it opens over the content with an overlay shadow instead of narrowing the page.

**Content panel.** In Notes, every page (All notes, a type, a group, a configured view such as Action Items, Problems, Changes, and Search) opens under the page header, and there is one page at a time: opening a view, Problems, or a search from the sidebar, the top-bar search, or another view replaces the current page instead of adding a tab, and Back returns to the page before. The 36px document tab strip is for notes only: it shows only while a note tab is open, with the current page in the first slot (Home's house icon, or the view's, Problems', or the search's name) ahead of the note tabs, and Edit and the right-pane toggle at the right. Each control shows only where it does something: Edit on note tabs and on collection presentations (Table, Cards, Board), or while an edit session is open so it can be saved or discarded; and the pane toggle on note tabs. Briefing, Overview, Problems, and Search show neither. With no note tab open the strip hides and its controls join the header line's tools (`.notes-shell__frame--solo`), so every page's title is at the same height under the top bar, sibling sidebar items look alike, and only opening a note brings the strip back.

**Header line.** Every page has one 50px header line: title and count, tabs beside them, and at most three quiet tools at the right. A list's 34px column head begins directly under it. When the line does not fit, the tools fall back to icons first, then the last tabs move into a More menu, then the tabs take a second line. A description never sits beside the title; it is in the title's tooltip.

**Table column policy.** Every column except the title has a fixed width and never takes a share of extra space: ids 176px, enums and short text 136px, relations 220px, people 160px, dates 116px, due dates 188px (room for an Overdue label), ages 92px, numbers and flags 72px, plus a 30px select cell. The title takes all remaining width and never drops below 240px. When the columns cannot fit at those minimums, relation columns leave first, then ids, then dates; the leaf still shows them, and the footer names them. Rows are 36px in one-line density and about 52px in two-line density with the summary.

**Reading and data surfaces.** A note is a capped reading surface: a centred 540px column for prose, properties, and body blocks, while the note's control row runs edge to edge with the panel gutter, as an HTML note's does. Every other page fills the window: a ledger's columns grow to 1360px together with its leaf (`--ledger-max`), then centre, while the sheet and the leaf still run to the edges. Search reads as a list of excerpts, so it caps at 960. Data surfaces fill the width with bounded columns: board columns are fixed tracks of 260–360px shared by header and cards, so a wider window shows more columns rather than wider ones. Empty board values are 140px strips above dashed drop lanes; populated columns keep their tracks when switching card density. Cards fill an auto-fill grid with a 260px minimum.

**Note rhythm.** Sections separate by space, not rules: 28px above an H2 and 24px above an H3, 8px below any heading, and paragraphs 0.75em apart (about 11px), well under the section gap. The note's lead line of links reads as 13px muted metadata above the body.

**Content gutter.** `--gutter` (22px) is the one left inset inside the content panel: every header line, status line, banner, list's mark column, and composer starts there. Screens never pick their own left edge.

**Spacing scale.** `--sp-1` to `--sp-8`: 4, 6, 8, 10, 14, 18, 24, 32px. Rows and controls use the small steps; section rhythm uses 24 and 28.

### Named Rules

**The Title Never Yields Rule.** In a table, supporting columns leave before the title shrinks below its minimum.

**The Fill the Window Rule.** A page of records fills the window to 1360px of ledger, then centres. Half-blank windows are a defect: the open record, or what changed last, takes the room. Note prose still caps and centres; never stretch a paragraph across a 1920px window.

**The Narrow Page Rule.** Under 900px of page width, whatever the window's, the leaf becomes a page over the list with a Back control, and the list keeps its place under it. At 390px everything stays usable and nothing scrolls sideways.

**The One Grid Rule.** A page has one grid. Marks, titles, and dates line up from the column head to the last row, through every band.

## 5. Elevation & Depth

Rhizome is flat by default and layered by structure. Depth comes from the chrome around an inset panel, the sheet under the leaf, hairlines, and sticky heads before it comes from shadow. Shadows mark only things that float above the work.

### Shadow Vocabulary

- **Resting Surface** (`none`): the content panel, the sheet, the leaf, panes, sidebar rows, board columns, and cards at rest.
- **Low Lift** (`--shadow-sm`, `0 1px 2px rgba(42, 39, 36, 0.06)`): compact controls that need tactile definition.
- **Overlay Lift** (`--shadow`, `0 1px 3px rgba(42, 39, 36, 0.08), 0 2px 6px rgba(42, 39, 36, 0.04)`): menus, popovers, and editor autocomplete.
- **Command Lift** (`--shadow-lg`, `0 10px 28px rgba(42, 39, 36, 0.1)`): the ⌘P finder, the Appearance panel, and the right pane when it overlays the content below 1200px.
- **Scrim** (`--scrim`, ink at 40% in light and black at 60% in dark): behind the ⌘P finder. The desktop ⌘O and ⇧⌘O finders use it at 65% strength so the page stays readable beneath.

In dark appearance every shadow switches to black at 30–60% through `light-dark()`.

Hairlines run the full width of the sheet or leaf they part. Empty values show "—" in muted ink.

### Named Rules

**The Flat Workbench Rule.** Working surfaces are flat at rest. Use the chrome, spacing, hairlines, or the tint for hierarchy before shadow.

**The Overlay Only Rule.** Large soft shadows belong to transient overlays only.

## 6. Shapes

Corners are restrained and technical: 3px (`--r-sm`) for chips, kbd, and tab close buttons; 4px (`--r`) for segmented controls and the edit toggle; 6px (`--r-md`) for buttons, sidebar rows, inputs, board columns, and the editor's focus box; 10px (`--r-lg`) for the inset content panel and popovers; 14px for the finder palettes. Find in view uses 7px. Underlines carry selection in tab rows: a 2px ink bar under the active presentation, document tab, or right-pane tab. Marks in a list are 14px geometric shapes in a 16px column; see Marks.

## 7. Components

### Brand Mark and Top Bar

The top bar is the theme's `--chrome-top`. The brand is a 7px AO-red diamond and "Rhizome" in 15/600 mono; the diamond is a temporary marker, not the identity. The sidebar toggle, a 30px panel-left icon button in muted chrome text, sits just before the section tabs; every section, GraphQL included, has a sidebar. Section tabs are 30px, 14/500, muted chrome text; hover raises them to `--chrome-raised`, and the current section sits on `--chrome-active` with full chrome text. The global search is a 28px field on `--chrome-raised` with a ⌘K hint; its placeholder mixes 20% chrome text into muted chrome text to clear 4.5:1 on the raised field. Right of the search, in every section and at every supported width (the search narrows first; only the narrow wrapped layout below 760px drops them), the vault's counts read "346 typed notes · 13 note types" in muted chrome text with 600 Inter tabular figures: typed notes, and note types as Overview counts them (embedded types such as user stories are not note types). The browser’s More menu contains Appearance and Keyboard shortcuts. Appearance offers Match system, Light, and Dark as a segmented control and the five themes as swatches. Desktop keeps appearance settings in its native menus and Settings, and Keyboard Shortcuts in Help.

### Sidebar

The sidebar sits on `--chrome-bg` and is one frame for every section: it names the vault or repository (16/600), and only its contents change. Notes holds All notes, Recently changed, and Problems, then Views, then the type tree in collapsible groups; Ontology holds an Atlas row and the same type tree; Explorer holds the vault tree; Agent holds the session list; GraphQL holds Docs and History, with Refetch schema, Keyboard shortcuts, and Settings at its foot; Tasks holds All tasks and one row per registered task with its next due time, or, when its last run failed, the risk mark and the word "Failed" in `--chrome-risk`. A type group that also holds saved views names each set with a 13/500 muted "Views" and "Types" subheading (`.notes-left-rail__subhead`), since a view is often named after the type it shows. Rows are 30px, 14px, muted chrome text; only All notes, Recently changed, and Problems have icons. The current page's group is open and the others stay closed until the reader opens them. Hover uses `--chrome-raised`, and the current row is a light pill (`--chrome-pill`, 600 weight, `--chrome-pill-text`). Counts sit at the right in 13px tabular figures; a problem count turns `--chrome-risk`. Focus inside the sidebar is a 2px `--chrome-text` ring inset on the row. A section with a plain list (Tasks, GraphQL) uses the shared `.sidebar-nav` classes (`__head`, `__list`, `__row`, `__name`, `__aside`, `__icon`, `__list--foot`) from `workbench.css`. Buttons and selects on the sidebar are chrome-tinted (`--chrome-raised`, chrome text), never bright surface boxes. There is no note list; ⌘P finds notes.

### Header Line

Every screen in the content panel opens with the same 50px line on the content gutter (`.view-header`, from `ViewHeader`): the Inter 19/700 title (`h2`), its count (15px, faint, tabular), the page's tabs with a 2px ink underline under the current one, and at most three quiet tools or facts at the right (Filter, Display, and Find for a collection; "Next run in 6 days" for Tasks). It closes with a hairline that the current tab's underline sits on. Never put an eyebrow, a Merriweather title, a subtitle, or a second line of facts around it: a description and the type's identity go in the title's tooltip. A nonzero problem count adds `.is-risk` (red ink, 600). On Problems a zero count is omitted, since "No issues" in the status line already says it.

The status line under Problems reads as one phrase, mark, result, "Checked 1h ago", and the Check details disclosure, then Refresh validation 16px after the freshness text it renews, never pushed to the far edge. A clean result reads "✓ No issues · 3 checks in 1.1s · Checked 1h ago" and lists the checks that ran in place of the disclosure, one 34px row each that leads with the check's name (Ontology, Identifiers, Broken links), then a compact `--success` ✓ and the muted result ("579 identifier nodes checked"), so the panel never holds a lone row.

Diagnostics a reader rarely needs (a harness version and account, a primary ref, commit hash, and fetch time) sit behind one ghost "Details" disclosure at the right of the title row (`.header-details`, a `<details>` whose `<dl>` opens as a small popover), never in the line itself.

### Buttons

The classes live in `base.css`; use them rather than restyling a button per screen.

- **Primary (`.button.button--primary`):** Deep Red (`--accent-fill`) with white text, 13/600, for the one commit action on a surface (Save, Run, Send, execute). Hover deepens to `--accent-fill-hover`. GraphiQL's execute button is a 28px primary labelled "Run ⌘↵".
- **Secondary (`.button`):** 28px, white surface, 1px `border-strong`, 6px corners, 13/500 ink. Toolbar actions, Refresh validation, Pause all, Dismiss, pagers, and the 28px icon-only refresh share these metrics. Hover tints to `surface-tint`, never red. Routine actions are never red, as text or fill.
- **Ghost (`.button.button--ghost`):** Filter, Display (the view's display options, distinct from the saved Views menu), the pane toggle, Copy link, Copy beside a command, an HTML note's Refresh and Open, and close buttons are transparent with muted text until hover or open, when they take the tint and full ink.
- **Disabled:** `surface-sunk` with `border` and faint ink, never a pale red.
- **Edit toggle:** 13/600 muted text with a 1px border and 4px corners; in a session it becomes Editing, Review, Save, and Done.
- **Segmented control (`.segmented`):** every mode switch (Light / Dark / Match system, enum pickers in edit mode, the Display popover's "1 line | 2 lines", a task's mode) is one tinted track (`surface-sunk`, 1px `border`, 6px corners, 2px inset) holding 22px segments in 13/500 muted text, so the control is 28px tall like a button. The chosen segment is a raised surface: the panel surface (one step lighter, `surface-strong`, in dark), 1px `border-strong`, 4px corners, and ink 600 text. Never a solid ink fill, and never red.

### Chips, Links, and Counts

- **Type chip (`.type-chip`):** a note's type is one neutral chip: tint background, `border`, 13/500 muted text, 3px corners. An untyped note gets a dashed border. Types never borrow red.
- **Note links:** in prose and in a leaf, teal ink text with a translucent teal underline that goes solid on hover. No chip backgrounds.
- **Quiet links (`.link-quiet`):** in dense lists, rails, banners, and boards, explicit actions ("Review failed run") are ink with no underline until hover or keyboard focus. Record titles add `.link-title`: ink at weight 500, with a teal underline offset 2px on hover and keyboard focus. Trace, briefings, rails, and tables all use it, so equivalent relationships look the same everywhere. Only prose keeps a resting underline.
- **One overflow link (`.list-more`):** a list that holds more than it shows ends with one "Show N more" inside the list, 13/500 muted ink with no underline until hover or focus, aligned to the list's title column. Leaving the view is a separate "Open <view>" link. Never two overflow affordances for one list.
- **Counts:** unboxed, muted, Inter with tabular figures (`.num`). A count on a tool button sits in an 18px `surface-strong` pill. A problem count uses red ink with its label beside it, and a note with problems shows an 8px red dot in lists.

### Inputs / Fields

- **Find in view:** a 30px field, 220px wide (160px in a narrow header), `border-strong`, 7px corners, a search icon, and a ⌘F hint. Focus adds the red ring with 1px offset.
- **Form controls:** `base.css` styles every native `select` and text, search, number, date, and URL `input` app-wide at element specificity: 28px, `border-strong`, 6px corners, `--surface` with `--text` in either appearance, 13/500, a faint-ink hover border, and `surface-sunk` with faint ink when disabled. A single-value `select` drops the native arrow for a 16px chevron (`#7d7872`, 3:1 or better on light and dark surfaces) 7px from its right edge. Checkboxes and radios are 16px with `accent-color: var(--text)`, so a checked box is neutral ink, never red. Component classes win over the base treatment, so restyle only when a control genuinely differs, and keep the chevron. Labels name the setting in human words ("Reasoning effort", "Approval required"), never an identifier. On the sidebar a select takes the chrome tint of the top bar's search field (`--chrome-raised`, no border, chrome text, a light chevron, `--chrome-active` on hover), never a bright surface box; its open list keeps the content surface.
- **Focus:** one keyboard focus style everywhere: a 2px `--focus-ring` outline from `:focus-visible`, offset 2px, inset on cells and tabs. A row in a ledger is the exception: its ring is 1.5px ink, because red in a list means a passed date. Components may inset or offset it, not restyle it. On the chrome the ring is `--chrome-text`.

### The Ledger

Every page that lists records is a Ledger: the collection table, the briefings and overviews, All notes Home, and every starter view. The host builds it from `web/src/components/ledger`, and views from the same parts in `@rhizome/kit`; both load `web/src/ledger.css`. Never build a second list, record pane, or set of marks.

- **Sheet and leaf.** The list is the sheet and the open record the leaf at its right, with one rule between them. The selected row takes the leaf's white and covers that rule, so the record opens out of its row. The leaf is 460px until the reader drags its edge, and every ledger in the browser shares the width.
- **Column head.** 34px, sticky, 13/500 muted, ink with a chevron on the sorted column. The first head may carry the page's count and its exception ("21 checks only a person can close, **12 landed over two weeks ago**").
- **Band.** 32px, sticky under the column head: a mark or a disclosure chevron, the heading, its count, a few quiet words, and column subtotals where they are recorded. A band is a record (Merriweather) or a stated threshold or status (Inter 600), never decoration.
- **Row.** 36px on one line, about 52px on two. A mark, the title at 14/500, then cells in 13px muted ink, with the date last and right-aligned. A second line under the title is 13px muted. A title runs on over the empty cells next to it. A cell with several names shows the first and "+2". Hover tints the row and shows its actions as icons before the date.
- **Leaf.** A 13px kind line (mark, kind, id, and when it changed), the title, a 15/23 lead, label-and-value facts parted by hairlines, then sections under 14/600 headings. Its 46px foot holds the record's actions with labels and key hints, and one "Ask" at the right.
- **Answer.** Where recorded data gives a verdict, one 15px sentence sits above the column head: the verdict in bold, then the fact that qualifies it. Never a row of figure cards, and never a score.
- **States.** An empty list says what would appear in it, in the title column, and adds recorded content such as what closed last. Loading rows appear after 150ms where rows will be. A failed read says what could not load and offers Retry in the same place; a partial one says what is missing in one gold line above what did arrive. A failure never shows as zero or as all clear.

A collection is one result set with presentations chosen from the header's tabs (Table, Board, Cards, Briefing, and saved views); switching presentation never resets search, filters, or sort. Display opens a popover with Group by, Sort, Rows, Columns, Reset to shared (only while the view holds personal settings), and Save view. Active filters appear as removable chips in a tinted band under the header only while a filter is active. Dates, ages, and numbers are Inter with tabular figures; ids are 12px muted mono in the leaf's kind line. An empty cell is a muted "—". Staged edits tint cells warning gold and mark the title with a dot. A grouped table hides the grouped field's column, and a column hides by default when it is empty or one value fills more than 90% of at least 10 rows; the footer names hidden columns and the Display menu shows them again. Bands add the overdue count when nonzero ("Open 21 · 12 overdue"). Trace names its columns in the column head, with coverage and relation labels in its bands.

**The Selection Rule.** A click selects a row, and J, K, and the arrows move. Enter opens the full record, ⌘Enter opens it beside, a letter runs the leaf's action with that hint, and Escape goes back to the list. On a wide page the first useful record is open on load, so the leaf is never blank. The selection sits on the URL where the view declares a param for it, and moving adds no history. Titles are real links or buttons.

**The Actions Appear Once Rule.** An action has one home, the leaf's foot. A row repeats it only as an icon under the pointer, or on focus where no leaf is open. One "Ask" takes the open record to chat; never repeat a chat button on each row or block.

**The Group by Hanging Rule.** A repeated date, project, or parent prints once, in a band or in the first row that has it.

### Marks

One 14px mark in a 16px column says two things: its shape is the kind of record, and its fill says whether it is yours. Every mark has a label, shown beside it or read out and in its tooltip.

- **Shape:** a disc is an outcome or an effort, a checkbox a commitment, a diamond a decision or a question, a square a project or a spec, and a small dot a note's type in its type colour.
- **Fill:** solid is ready for you, half is with you and someone else (or in progress), a ring has nothing ready for you yet, dashed is held, dropped, or gone quiet, and a check is done.

People are initials in a disc: yours on ink, everyone else's on the quiet mark fill. An organization is a rounded chip, and a day is a tile with its date over its month. "Yours" exists only where the data names an owner. A generic built-in view has no owner to read, so its rows use the status marks below, and a type uses its dot.

### Board and Cards

Board columns are tinted bands without a border (6px corners) holding flat white bordered cards, in schema enum order. Empty values are 140px horizontal headers above visible dashed drop lanes at least 160px tall. Populated columns stay open; one Board density setting in Display switches every column between compact and full cards. Staleness is a muted header line ("12 unchanged 30+ days") and a plain age on each card, never a gold pill or a clock on ages, and relation values on cards are muted secondary links (`.link-secondary`), so card titles lead. A move stages an edit until commit or discard, and every drag has a keyboard equivalent. Cards are for low-cardinality types: dense hairline cards in aligned rows of a 260px auto-fill grid, with a fixed line budget: a one-line title shows four summary lines, and a two-line title leaves three. A group header is the label followed by its count ("Proposed 16").

### Status Marks

Status is a 14px mark plus a label driven by the schema tone: hollow ring for neutral, half-filled blue ring for in progress, a muted check for success, gold triangle for warning, a red disc with an exclamation cut out for risk (Failed, Needs attention, errors), and a dashed ring for muted. Finished records are the most common, so they take no colour; green is for a verdict, such as a clean validation. `StatusIcon` draws them with the Ledger's own glyphs, so a status and a mark line up in one column. The risk mark is never a rotated square, which reads as the brand diamond. The host and the kit (`web/kit/statusMark.tsx`, used by every bundled view) draw the same shapes; with no schema tone, a mark falls back to its lifecycle position (done is the check, dropped the muted ring, anything moving the half ring). Colour supports the shape and never stands alone; where a mark has no visible label (a sidebar row), it carries `aria-label` and `title`. On the chrome, the risk mark takes `--chrome-risk`.

**Every ledger row has its mark.** The mark column runs the length of the page, so rows keep their mark under a band that already names the status: the band scrolls away and the column still reads. Outside a ledger, on a board column or a card, a heading that states one status for everything in it is enough, and its cards omit the mark.

### Banners

A condition that affects a whole screen (a new task, a paused queue, unavailable search sources, a refused ref) is one `.banner`: a 36px band on the content gutter with 6px corners, a status mark with its label, concise 13px text (`.banner__text`, `.banner__aside` for a muted time), and an optional 28px `.button` action at the right (`.banner__actions` for two). Tones: neutral tint by default, `.banner--warning` (warning-soft, gold border), and `.banner--risk` (red soft, red line). Repeated conditions merge into one banner whose details sit behind a disclosure; never stack several bands. A banner is never louder than the failure it sits above. On Tasks a failed run is told by its row: the risk mark in Last run, and in the Action cell one quiet action, "Review failed run", the only label a failed run's action ever takes. The risk banner is reserved for an aggregate, two or more failed tasks ("2 tasks failed" and their names); one failure never repeats in a banner. A new task's notice is no banner: the row's secondary line, after the task id, carries the neutral "New" chip (as `.type-chip`, never info blue) and a muted "What it does" disclosure (muted ink with the shared chevron, never teal) that opens the schedule and purpose, with Dismiss, in a full-width row below; the failed run's action stays the row's prominent one. The Tasks header's one fact is a plain scheduling summary ("Next run in 6 days · 1 failed run", "A task is due now", or "Paused"); the primary ref, commit, when the repository last fetched ("Fetched 2m ago"), and where each task's mode comes from (its task default or set here) sit behind Details. The Mode column names the mode alone.

### Right Pane

The pane has a 40px header with its 15/600 title or Info / Outline / Graph tabs (13/500, ink underline when selected) and a close button.

### Sidebar Panel

The panel under the navigation is a small leaf on the chrome: a white card (raised in dark), 8px from the sidebar's edges with 10px corners, a grip on its top edge, a 30px title row, 28px rows, 13/600 section labels with counts, and one footer line for upkeep. Work reads differently from navigation there. It holds what is in hand first, then what the open record connects to; it never lists a page the navigation lists, and it drops a section the open page already shows. Collapsed, it is a 38px bar with its name and the one number that matters. Its colours are the `--panel-*` tokens; a view that must also run on an older host falls back to the chrome, as in `var(--panel-bg, var(--chrome-bg))`.

Relations and Linked notes, in the Info rail and in a leaf, share 16px lucide arrow-left, arrow-right, and arrow-left-right icons at 1.5 stroke in faint ink, including their legends.

### Note Reader

A note opens in a centred 540px column. Above it, an edge-to-edge control row holds the type chip, the mono path (which truncates before any control does), the note's presentations (Structure, Markdown, and any saved view) as a segmented control with no default-view dot (the tooltip names the default), and Copy link as a ghost button with a link icon. The title is Merriweather 24/900. Properties sit directly under the identity line with no visible label (an sr-only heading keeps the landmark), capped at the 540px prose measure so their edges line up with the body, as a two-column grid with a 120px column of 13/500 muted labels and 14px values in 30px rows; a long text value (such as Summary) runs full width beneath its label, showing up to six lines in read mode; only overflow offers "Show full summary", followed by "Show less" when open. Edit mode shows the full field editor. There is no rule on every row; empty properties wait behind a "Show N empty fields" toggle, and a `border-faint` hairline closes the block. Body headings are Inter 600 with more space above than below; a collapsible section's 14px chevron sits in the gutter and shows on hover, on focus, and while collapsed. Prose is 15/1.6 at the 540px measure. Inline code and code blocks use the tint and mono; prose inline code has 2px horizontal padding.

### Section Editor

In edit mode each section body becomes an editor in the same place, with read mode's typography and measure, so toggling Edit does not move the text. It has no box at rest, takes the tint on hover, and draws the red focus ring (1px border plus 1px ring) only while focused. Its padding bleeds outward through negative margins. A changed block turns warning-soft with a gold border. Empty properties stay behind "Show N empty fields" in edit mode too, unless a field has staged changes or an issue, and identifier guidance sits behind an info mark, so entering edit mode barely moves the body. Dates stay in words at rest in edit mode; focus reveals the ISO field (`2026-10-26`) and calendar button, and leaving the field restores words.

### HTML Notes

While an HTML note's preview shows, its host header collapses to one row (title, ID, status, the metadata disclosure, and ghost Refresh and Open) on the note reader's gutter, so the page's own heading is the only large title. Metadata opens as a floating panel. The authored HTML inside the frame is vault content and is never restyled.

### Search

Search uses the shared header line (title, count, and the query as its one fact) with its filters on one row and scope as a segmented control. Header, banner, status line, and results start at the 22px content gutter in a column capped at 960px; excerpts cap at 720px. The note column and Agent conversation stay centred. Degraded sources merge into one banner with the detail behind a disclosure. Code snippets are JetBrains Mono on the tint with whitespace preserved, and each result names what matched in muted text when the data says so.

### Editing States

Every surface shows an edit's state the same way. Editing with nothing staged shows a warning-soft "Editing" chip with warning-ink text and no dot; the control row keeps its neutral border. The labelled staged-change bar remains separate. Staged edits are warning gold everywhere: changed fields, section editors, table cells, cards, the tab dot, and the save bar. Only an error or conflict turns the save bar red, and its message floats below the bar. A change the server refuses is taken back out of the session, so the rest still saves.

### Finders

The ⌘P finder is a native `<dialog>` over the scrim: a 640px palette at most 92px from the top (12% of a short window's height), 14px corners, `border-strong`, and the command lift plus a deep 64px shadow that still separates it from a dark page, entering with a 140ms fade and 6px rise that reduced motion removes. A 56px input row holds a 16px query field; a 13/500 group heading leads a listbox of fixed 46px rows: the icon, then the 14/500 title across the row's full width, then a second line with the 12px mono path and the 13/500 muted type label, right-aligned in a fixed 112px column 12px after the path (a note with no type says "Untyped", so the column never reads ragged). A long path never crowds the label: its directories shrink first, ending in an ellipsis, and the filename stays whole. The list is sized to nine whole rows so the footer never cuts one. Each note row leads with its type's 10px hue dot (`typeAccentColor`, the slot it has in the Atlas and graphs; untyped notes take the `--type-8` neutral), and code rows keep the code-file icon, so the column says what a row is. The active row takes the `--selection` fill alone, like the sidebar's active row, with no edge bar; matched characters are 650-weight ink with a selection-tinted underline, not a highlight fill. A 13px muted footer lists the keys as keycaps with a `border-strong` edge on `surface-sunk`. Focus starts in the input, ↑ and ↓ move, Enter opens, ⌘Enter opens beside, and Esc returns focus.

Rhizome Desktop's ⌘O repository and ⇧⌘O worktree finders draw the same palette in a transparent overlay webview 64px from the top, with 42px rows, a 7px runtime dot, and ⌘1–⌘9 hints on the first nine repositories.

### Desktop Toolbar

Rhizome Desktop's 38px toolbar is the theme's `--chrome-top`, which the overlay title bar extends behind the traffic lights (72px reserved at the left). Its first control after the traffic lights is the sidebar toggle, a 26px icon button pressed while the sidebar shows. Then it holds the repository name (600, up to 240px) and the worktree branch in mono as two click targets whose tooltips name ⌘O and ⇧⌘O; the worktree is quiet on the primary checkout and a `--chrome-pill` on any other. The section tabs are centred, 26px, with the current one on `--chrome-active`. A 26px search on `--chrome-raised` and the issue count in `--chrome-risk` sit at the right. Window and webview backgrounds take the theme, so opening or resizing never flashes white.

Linux keeps the same chrome tokens but replaces its persistent GTK menu row with a header app menu and omits traffic-light spacing. Below 1180px the sections use a current-section selector; below 960px search becomes a focusable compact control, expanding on focus. Linux windows can shrink to 100px wide. The header and runtime retain a readable 480px working canvas with independent horizontal scrolling below that width; they clip rather than compress text. Spacing tightens and focused search can cover the header tools temporarily. GTK overlays keep the content below the header through resize. These platform rules do not change macOS chrome.

### Agent

The Agent screen uses the shared header line: the session title, its message count, and the session's agent and its state ("Claude Code · Ready") as its one fact. The agent's version and account are diagnostics behind a ghost "Details" disclosure at the right of the title row. The sidebar holds only the session list. The conversation and the composer share one centred 760px column (`--agent-column`), so a wide window never stretches the thread. The composer is one framed field (`border-strong`, 10px corners, no resize grip) whose message grows with its content up to 240px, then scrolls, above a bar with the agent controls beside a 28px primary Send.

The agent controls are the same in the right pane and on the Agent page: two 28px ghost buttons in 13/500 muted text that take the tint and full ink on hover or while open, each with a small chevron. The first reads the model and effort ("Opus 5.5 · High", the dot in faint ink) and opens the model picker; the second names the permission mode and opens its menu. The picker is a 430px popover above the composer (10px corners, `border-strong`, the overlay shadow) that floats over the page when the pane is narrower: a 42px search row, then the model list and a 140px Reasoning column split by a hairline. Group headings ("Claude Code", "Codex") are 13/500 muted, with a faint "· signed out" or "· not installed" and nothing louder. Rows are 32px at 14px with a ✓ slot at the left, the current row 600, the keyboard row on `--selection`, and a faint 13px "⌘1" to "⌘9" at the right; efforts are 30px rows with a faint "Default" or the ✓. The mode menu is a 300px popover of 14px labels over 13px muted one-line descriptions. When the chosen agent cannot run, a notice sits in the conversation just above the composer: a tinted box (6px corners, `border`) with the neutral ring (signed out) or dashed ring (not installed), one 13px sentence whose command is a mono chip with a small copy icon, then a 26px Check again and a teal "Use … instead" text link. A muted 13px line in the same place says when the next message starts a new chat with another agent. The sidebar's 28px "New session" button is chrome-tinted like the selects. An empty thread that can take a turn shows "Try asking" (the section label) and three example questions directly above the composer, as quiet 32px action rows with a 16px arrow in faint ink 8px after the question, that fill the composer and focus it. The questions and the composer move together to about 40% of the panel's height (the free space splits 2 above to 3 below), so the panel never opens on a void; the composer's placeholder ("Ask Rhizome…") is its only label. The empty thread never invites a question that cannot be sent.

### GraphQL

GraphQL shares the workbench: the standard sidebar (Docs and History, then Refetch schema, Keyboard shortcuts, and Settings at its foot, each with a 16px outline icon) beside the inset content panel, which opens with the shared header line, "GraphQL" with the vault named in its tooltip, in place of the GraphiQL wordmark. GraphiQL's own tool rail is hidden; the sidebar rows press its buttons, so GraphiQL keeps each panel's state, and the open plugin's row is the current pill. GraphiQL inside the panel is flat: a 40px session tab row whose sessions are text tabs with the shared 2px ink underline under the active one (as `.view-tabs`), then the query and response panes split by one hairline (a 9px drag target), with no floating card, resting shadow, or tinted frame. The query pane leads with a 40px toolbar labelled "Query" (13/500) holding Format and Merge as 28px ghost buttons with a 16px outline icon (1.5 stroke, drawn with lucide's `absoluteStrokeWidth` so it matches the shell's 16-grid icons; without it a 16px lucide icon draws a 1px line) and a short 13/500 visible label (their accessible names start with it: "Format query", "Merge fragments into query"), and Copy as a 28px ghost icon button, then Run, the 28px primary labelled "Run ⌘↵"; the response pane opposite carries the "Response" label and a muted "Run the query to see results" until a result arrives. GraphiQL's palette restates the tokens as HSL triplets, and its Monaco themes are redefined from the syntax tokens in both appearances: keywords `--syntax-keyword`, types `--syntax-type`, `$variables` `--syntax-property`, strings `--syntax-string`, numbers `--syntax-number`, comments `--syntax-comment` (4.5:1), and field names, JSON keys, and brackets in ink or `--syntax-meta`, never VS Code's rotating bracket hues. Line numbers take the faint-ink role (the current line, muted ink). Docs uses the same roles. An empty Variables editor starts as a collapsed bar, and its toggle draws the shared disclosure chevron in a 24px target (right while closed, down while open).

### Ontology Canvas

The canvas uses neutral grid depth, typed cards, type-palette relation lines, and a persistent inspector. At every zoom a card shows its name and count; field counts stay in the tooltip and fields in type details. Structural labels follow the 13px floor. Edges stay 1.5px at every zoom, beneath opaque cards, in the opaque neutral at rest and in the source type's hue while a card is hovered or traced. Relation, implements, and neighbour lines are solid, dashed, and dotted, each in the legend; neighbour links show only while a card is traced. Cards are sized to their two-line name (about 14px on screen at fit zoom), with the description and field counts in the tooltip. A floating "Find a type" box replaces a separate type index; selection uses the neutral `--selection` tint. Canvas colours resolve from the tokens through a probe element and refresh on appearance changes. Graph colour must be labelled or legended; never colour alone.

### Graphs and Maps

Every graph surface (the overview maps, the Atlas, and Explorer) follows the same rules. Essential edges and outlines use `--type-8` or `--link`, which clear 3:1 in both appearances. Labels sit on their own layer above nodes and edges with a 4px surface-coloured halo, placed clear of other nodes and labels, and nodes keep 24px inside the plot. Overview maps are 260px tall and grow by at most 120px for labels, so the Members table stays in view, give each member type its own hue (matching the Members dots), put edge counts where no other edge crosses, and state the expand hint once. Explorer opens at folder level (folders sized by what they hold and coloured by their most common type; very large folders open into subfolders and small ones fold into one node under their parent). Its root graph follows folder containment from the vault at the centre; cross-folder links appear on hover with counts and never drive layout. Selecting a folder focuses the graph and sidebar without opening a right panel; files keep their detail panel and use the sidebar’s current outline file icons. Explorer drops node radii to 2–3px with the hovered neighbourhood emphasised, shows edge labels only on hover or match, keeps its grouped legend (Notes by type, Code, Folders) and banner outside the canvas, and shows a loading state until the first draw; a drawn graph sets `data-graph-ready="true"` on its container (also when there is nothing to draw), which the screenshot tooling waits on.

### Custom Views

Agent-written views build a list of records from the kit's Ledger parts (`Ledger`, `Band`, `Row`, `Leaf`, `Mark`, `useLedgerSelection`), a sidebar panel from `Panel`, `PanelSection`, and `PanelRow`, and anything else from `Section`, `Count`, `Dash`, `Segmented`, `MoreToggle`, and `BarList`, with `@rhizome/ui` components restyled to these rules. Frames receive the raw token text through `boot.js` and mirror the host's `data-appearance` and `data-theme`, so a view built from defaults matches the bundled pages: a sheet with its leaf, one grid, Inter tabular counts, ink record titles and teal prose links, neutral buttons with red only for the one commit action, and neutral loading placeholders that appear after 150ms. Views never set their own theme colours.

## 8. Do's and Don'ts

### Do:

- **Do** keep the shell's model: themed chrome around an inset content panel, one header line, one right pane, and finders for navigation.
- **Do** build every list of records from the Ledger, with one row style, one leaf, and one set of marks.
- **Do** put prose in the leaf, and let a long title clip in the list when the leaf shows it whole.
- **Do** keep supporting table columns fixed and let the title take the slack, with a 240px minimum.
- **Do** cap note prose (540px in a 680px note column), and let every page of records fill the window to 1360px of ledger before it centres.
- **Do** use Merriweather only for a note's name: its page title, its leaf title, and a band that is that note. Use Inter for UI, prose, numbers, and dates, and JetBrains Mono only for identifiers, paths, and code.
- **Do** read semantic tokens so every surface follows appearance and theme.
- **Do** pair colour with labels, icons, shape, or position for validation, graph state, risk, and status.
- **Do** target WCAG AA in all five themes and both appearances, keep visible focus, and respect reduced motion.
- **Do** keep motion to state feedback, overlay entrance, and loading, in the 120 to 250ms range.

### Don't:

- **Don't** set tabular figures globally or on titles and prose.
- **Don't** use red for selection, active tabs, chosen enum values, or theme chrome.
- **Don't** add a near-white beyond the sheet, the leaf, and the band, or use beige tints or preset chrome colours inside the content panel.
- **Don't** stack rows of figures, presets, or toolbars above a list; put rarely used controls behind Display or Filter, and never open with figure cards.
- **Don't** repeat an action or a chat button on every row, or use teal for one.
- **Don't** show a failed or partial read as zero, as empty, or as all clear.
- **Don't** use 700 weights in the sidebar, labels, or pane fields; 700 is for view titles only.
- **Don't** use AI-slop aesthetics: purple-on-white gradients, glassmorphism, oversized hero layouts, decorative blobs or orbs, or soft marketing polish that reduces density.
- **Don't** turn Notion or Coda inspiration into a blocky consumer document editor; Rhizome is closer to Obsidian plus Linear plus Raycast, filtered through AO identity.
- **Don't** use thick coloured side stripes as decoration, nested cards, decorative shadows, or card grids as default scaffolding.
- **Don't** use display fonts in labels, buttons, cells, or data.
- **Don't** colour a routine action red; Refresh, Pause, Dismiss, and similar actions are secondary or ghost buttons.
- **Don't** set counts, dates, or times in mono, or show a raw identifier as a control's value or label.
- **Don't** show readers schema hints, internal field names, or diagnostics outside an info disclosure.
- **Don't** treat the temporary red diamond as the final identity.

### Group activity and map feedback

- Expanded Recent changes bursts nest beneath an ink summary with the shared disclosure chevron and a thin left guide. Collapsing restores one row.
- Outside notes expand to show every loaded row in the page, without an internal height cap. The expander counts loaded rows only; incomplete reads show a visible notice and a Search all notes action.
- Composite map nodes use coloured segments at least 4px wide. Legend labels use the member name followed by a colon, without "ring".

### Round-seven additions

- **Help follows its purpose.** In Briefing and Overview, only computed judgements such as "Review suggested" keep an info icon. Descriptive sections carry their help in the heading's `title` and accessible description. The type header keeps its schema identity in its info tooltip.
- **Record titles stay ink.** Drew dislikes teal record titles. Use ink at weight 500 at rest, with a teal underline on hover and keyboard focus, consistently across tables, boards, search, rails, and bundled views.

### Round-five additions

- **Titles are ink at weight 500.** A navigable record title is a quiet ink link (`.link-quiet.link-title`) at `--title-weight` (500; `.link-title` sets it), never 600. Titles use `var(--text)` at rest, with a teal underline (`var(--link-line)`, offset 2px) on hover and keyboard focus; text may turn `var(--link)` only in those states. Secondary link columns (Governing specs, Source, related specs and materials, and Parent) always use `.link-secondary`: ink-muted, underlined on hover and focus, so secondary relations remain subdued.
- **One disclosure control.** Every expand, collapse, or disclosure draws `<DisclosureChevron>` (`web/src/components/DisclosureChevron.tsx`, class `.disclosure-chevron`): a 16px (`--disclosure-icon`), 1.5-stroke chevron pointing right when closed and turning down when open, through its `open` prop, a parent `[aria-expanded="true"]`, or `details[open] > summary`. As a bare icon button it sits in `.disclosure-toggle`, a 24px (`--disclosure-target`) hit target with an accessible label; inside a larger control (a row, a summary, a text button) that control is the target. Never a bare ▸, ▾, ‹, or › glyph; previous and next use the lucide chevrons in the same 24px target.
- **Counts say what they count.** When two screens show different totals for the same scope, they read the same source or name the scope beside the number ("346 typed notes", "13 note types", "16 types and 2 interfaces"). A bare "16 types" beside Overview's "13 note types" is a defect.
- **Expanders get their own line.** "Show N more" (`.list-more`) is a block on its own row, `--expander-gap` (8px) below the items, never run on from inline text or a comma list.
- **Icons keep a true 1.5px stroke.** Lucide icons at 16px pass `strokeWidth={1.5} absoluteStrokeWidth`, so they match the shell's 16-grid icons.

### Round-four additions

- **Dates read as words.** Read-only dates in tables and cards show as words ("May 31, 2026") in Inter with tabular figures, with the ISO form in the tooltip; editors keep ISO text.
- **Overflow expands in place.** "Show N more" expands the list where it is; "Open <view>" appears only once everything loaded is shown.
- **Kit sections and segmented controls.** The kit's `Section` heading follows the section-heading rule (15/600), and the kit's `Segmented` uses the same raised selected segment as the host's `.segmented`.
- **Graphs.** Overview maps draw relation links solid and plain links dashed, each in the legend, and show a legend entry only when the map draws it. Explorer labels sit on a canvas-coloured backing placed clear of every node and label, and large nodes always keep their labels. Ontology type pages use the shared header tab bar and human type labels, with identifiers as secondary mono.
- **Inspector hierarchy.** In the Info rail, parent headings (Relations, Linked notes) use the section heading (15/600 ink); type group labels are 13/500 muted; links are 14px with type labels on a muted second line.
- **Long property previews** show up to six lines and offer disclosure only on overflow, in a standalone "Show full summary" / "Show less" row with the shared chevron, never an inline "More".
