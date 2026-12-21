# Delivery experience

Delivery places specs, stories, efforts, and decisions by evidence rather than authored status buckets (SPEC-0143). `lib/model.mjs` owns every derivation: effort positions, story delivery states, the Needs-you ranking, owed checks, the ledger, drift grid, gate track, cadence, upkeep, and review rounds. Views only read and present; they never compute a position or a count of their own. The module's scripts import the same file.

Reads: one portfolio GraphQL query (`data.tsx`), the `in-flight` action for branches and pull requests, and the `history` action for landing commits and release tags. When a read fails the pages say so ("showing the default branch only", "pull request state not read") instead of guessing.

Pages: Home (group default), then Work, Specs, Decisions, and Upkeep as ordered standalone pages with a `tab` param and the AO KB area anatomy. `spec.tsx` serves the five spec types and `effort.tsx` both effort forms; `story` and `decision` params focus one item. `trace.tsx` and `branch-effort.tsx` are hidden utilities; the second renders the `show` action's text, labelled with its ref and commit. `stage.tsx` keeps the old stage ids for one release, rendering the tab that replaced each.

Story review: Home pairs the checks that need a person (filtered by owner) with Story review, whose links open Upkeep › Settle narrowed to one Drift cell (`cell` param). Drift (`drift.tsx`) shows the status-by-effort matrix or its list (`show=list`) with an inspector for the picked story; Settle (`settle.tsx`) reviews that set one story at a time (`story` param) with the effort's exceptions, the proposed status change, and a dry-run preview for one story or all of them; Compare (`compare.tsx`, `tab=compare`) lines the review list up against the default preview by story id and explains each difference. A spec page opened on a delivered story becomes its criteria guide (`guide.tsx`): each acceptance criterion beside what the effort reports (`evidence.tsx`, `criteriaEvidence`). Leaving a story as authored makes no edit.

Requests: every agent request comes from a pure builder in `lib/requests.mjs` that names the skill route, the records, the scope, and a guard. Writes are never made from a page: a write action runs as a dry run in a sheet, and the previewed edits go to chat as a draft.

Charts are hand-built SVG and HTML sharing one keyboard model (`lib/chart.tsx`); each has a caption that states its encoding and a table twin. CSS is plain token CSS prefixed `aed-`; the panel is the kit's `Panel` parts.

Tests live outside the shipped module, in `pkg/app/cli/init/testdata/agentic-engineering/` (`node --test` runs them; so does `TestAgenticEngineeringDeliveryLibrary`).
