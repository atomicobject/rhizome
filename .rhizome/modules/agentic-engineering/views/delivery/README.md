# Delivery experience

Delivery places specs, stories, efforts, and decisions by evidence rather than authored status buckets (SPEC-0143). `lib/model.mjs` owns every derivation: effort positions, story delivery states, the Needs-you ranking, owed checks, the ledger, drift grid, gate track, cadence, upkeep, and review rounds. Views only read and present; they never compute a position or a count of their own. The module's scripts import the same file.

Reads: one portfolio GraphQL query (`data.tsx`), the `in-flight` action for branches and pull requests, and the `history` action for landing commits and release tags. When a read fails the pages say so ("showing the default branch only", "pull request state not read") instead of guessing.

Pages: Home (group default), then Work, Specs, Decisions, and Upkeep as ordered standalone pages with a `tab` param and the AO KB area anatomy. `spec.tsx` serves the five spec types and `effort.tsx` both effort forms; `story` and `decision` params focus one item. `trace.tsx` and `branch-effort.tsx` are hidden utilities; the second renders the `show` action's text, labelled with its ref and commit. `stage.tsx` keeps the old stage ids for one release, rendering the tab that replaced each.

Requests: every agent request comes from a pure builder in `lib/requests.mjs` that names the skill route, the records, the scope, and a guard. Writes are never made from a page: a write action runs as a dry run in a sheet, and the previewed edits go to chat as a draft.

Charts are hand-built SVG and HTML sharing one keyboard model (`lib/chart.tsx`); each has a caption that states its encoding and a table twin. CSS is plain token CSS prefixed `aed-` (pages) and `aep-` (panel).

Tests live outside the shipped module, in `pkg/app/cli/init/testdata/agentic-engineering/` (`node --test` runs them; so does `TestAgenticEngineeringDeliveryLibrary`).
