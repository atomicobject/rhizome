# Ontology authoring

The schema is every top-level `*.graphql` file in `.rhizome/ontology/` and in each module's `.rhizome/modules/<id>/ontology/`; `rzm ontology validate` lists the files it loaded. Changing one changes the project's typed-note contract and may require content migration. Treat it as a high-risk route and use any repo-local ontology workflow or subsystem guidance first. Edit a type in the file that declares it, and put new types beside the views, recipes, and scripts that use them: a module folder when they form one capability, `.rhizome/ontology/` otherwise.

## Design from use

Start with the questions people and agents need to answer and the actions they are authorized to take. Inspect representative notes and the screens or scripts that will consume them before designing fields. Keep prose readable in the body; add a structured property only for a concrete query, filter, sort, validation, relationship, or editing need. Preserve exact relationships for retrieval without turning every useful detail into metadata.

Missing optional information is context, not an obligation. An opportunity describes a problem, an idea describes an approach, and accepted work belongs in the project’s work records. Do not invent next steps, owners, deadlines, or review duties to fill a schema. Test the proposed model with realistic records and its actual consumers before migrating existing content.

## Before editing

1. Start/reuse a session and inspect `ontology-reference`, `ontology-query-schema`, and representative notes.
2. Identify affected types, interfaces, relations, directives, recipes, views, validations, and generated/installed template copies. When the types belong to an experience, also update its scripts, companion skill, and fixtures in the same change; see "Change an experience as one unit" in `custom-views/experiences.md`.
3. Decide whether existing content needs a migration or compatibility is intentionally being removed.
4. Preserve human intent in docstrings and companion docs at the appropriate layer; do not turn the base skill into a shadow ontology.

Use a docstring for concise "what is this?" semantics, `@guidance` for deeper authoring or preservation rules, `@policy` only for simple edit-behavior hints, and companion docs for longer procedures or examples. Treat meaningful embedded nodes as first-class graph/query objects. Use `contextInclude: true` only for relations needed in almost every source read or draft: each one consumes context budget.

Treat **readable title**, **stable identity**, **summary**, and **display-group membership** as separate decisions. Set readable titles in the source or binding so they are available outside custom views. Check the result in tabs, breadcrumbs, the Info rail, and Recent. Keep `@display(group:)` cohesive: align an experience's authored and generated types under its one display group name, and leave a single viewless type ungrouped (`Other`) rather than giving it its own sidebar group.

Use field-level `@display` to shape presentation. A tooltip should help someone decide whether to open the note: keep the summary and a few identifying facts; use `hover: false` for ordering fields, bookkeeping, long explanations, and relationship lists that add noise. `role: SUMMARY` selects the hover preview's lead text; a field named `summary` supplies it by convention unless another field explicitly declares the role. Importance defaults to `NORMAL` and affects these surfaces:

- Hover previews render `KEY` fields as leading chips, then `NORMAL` fields, and omit `DETAIL` fields.
- The properties panel orders `KEY` before `NORMAL`, preserves the existing order within each group, and folds `DETAIL` fields behind a read-mode disclosure. Edit mode, validation issues, and missing required values reveal details.
- Generated views pick columns from the type profile (see the views reference). Native views without an authored column list default to title, identifier, and `KEY` fields in schema order, then Changed; `NORMAL` fields fill only leftover room under the default limit. `DETAIL` fields remain available in the column picker but are not initially visible.

`role: PARENT` makes a type's records a tree, which group views nest and roll up. Declare it on one single-valued `@link` field per note type whose target is the declaring type or an interface it implements, for example `parent: FeatureArea @link @display(role: PARENT)`. An interface may declare it for its implementors. Every type the target admits must be a note type, so section and embedded types cannot form parent trees. Any other placement is a schema compile error. Validation reports a parent chain that repeats as `parent_cycle`; fixing one means choosing which link to change, so ask rather than guess. Leave the field empty on top-level records.

`role: RANK` gives a type's records an order of their own. Declare it on one singular `Int` or `Float` field per type, for example `rank: Float @field @display(role: RANK)`; any other placement is a schema compile error. Records list by it ascending, missing values last, wherever no view sort applies: generated views sort by it, and grouping or laning by a link to the type lists its targets in rank order, then unranked targets by title. A configured view's own sort still decides that view's row order.

`role: TITLE` names a note by a field instead of its file name, for notes whose file names are slugs or identifiers. Declare it on one singular `String` or `ID` field per note type, for example `headline: String @field(source: "headline") @display(role: TITLE)`; an interface may declare it for its implementors, and any other placement is a schema compile error. A non-empty value titles the note in its tab, the Info panel, and GraphQL `title`; a missing value falls back to the frontmatter `title`, single H1, or file name. Search, quick open, and `@title` selectors still use that fallback title.

`hover: false` suppresses a field only in hover previews; it does not affect the properties panel or configured views. A singular section field declared with `@contains` may use `@display(role: SUMMARY)` to supply readable body prose to indexed hover previews and native views. Query it as `summary { content }`; use `@contains(level: H2, heading: "Summary", display: INLINE)` when that prose should also appear directly in the note’s Structure view. Other section display roles and list-valued summaries are unsupported. Section summaries are edited through the section workspace, not as scalar properties.

Give lifecycle enums declared stages with `@view(stage:)`: `open`, `active`, `done`, or `dropped`, on every value or none. Stages drive view behavior (Board columns, stale and finished signals, collapsed `dropped` values); `tone:` only overrides color and defaults from the stage (`open` neutral, `active` progress, `done` success, `dropped` muted), so omit a tone that equals the default:

```graphql
enum TaskStatus {
  todo @view(label: "To do", order: 10, stage: "open")
  ready @view(label: "Ready", order: 20, stage: "open", tone: "info")
  doing @view(label: "Doing", order: 30, stage: "active")
  done @view(label: "Done", order: 90, stage: "done")
  cut @view(label: "Cut", order: 100, stage: "dropped")
}
```

Generated views derive a type profile from schema metadata, not field names: the lifecycle is the first enum field with declared stages (KEY fields first), else the first KEY enum whose authored tones or `collapsed:` infer stages. A lifecycle with an `active` value makes the type a workflow; one without makes it a contract; a KEY or required `Date`/`DateTime` makes it dated; an enum without stages makes it a catalog. Mark the fields that define a type `@display(importance: KEY)` and declare `role: SUMMARY` when the summary field is not named `summary`. Links to the core `Person` type count as people. Read a type's profile from its type documentation.

Use the default canonical authored property naming unless the live schema says otherwise. Add alternate property spellings only as explicit migration or compatibility inputs, never as an unexamined second contract.

When existing notes declare a `type:` that is not a valid or matching GraphQL name, such as `raw-transcript`, and must keep it, list that spelling on the type: `@node(matches: ["sources/_raw AND type:raw-transcript"], declaredTypes: ["raw-transcript"])`. The selectors must still match the note, case is ignored, punctuation is not, and queries keep the GraphQL name. Two types may share a spelling when their selectors tell the notes apart; otherwise validation reports `type_ambiguous`. Use it for conventions you do not control or evidence you must not edit. When a selector tests `type:`, as here, new notes need that spelling too, and the authoring guide shows it; otherwise write the type's own name. Put `declaredTypes` in the `@node` where the type is defined, not on an `extend type`. Do not add spellings to a type a starter owns: its scripts, and the protection of finished efforts, read the authored `type:` text.

## Identifier strategy migration

A user can request the complete workflow in plain language, for example: "Migrate the selected type's identifiers to its approved strategy. Show the plan before applying it. Do not hand-edit identifiers or references."

Treat that as authority to inspect and edit the schema, then preview the supported repair. It is not authority to apply the plan. After the schema change, run `rzm validate identifiers`, then run `rzm validate fix identifiers` without `--apply`. Report the complete mapping, edits, moves, warnings, and fingerprint. Apply with `rzm validate fix identifiers --apply` only after the user approves the preview and any required `--allow-historical` authority. Rerun the same plan after apply; an empty second plan is the idempotence check.

## After editing

- Run the ontology's dedicated validation command advertised by the installed version.
- Reindex or rebuild only when the schema/index contract requires it.
- Validate affected notes, recipes, and views.
- Run representative queries and authoring-guide output for changed types.
- Update the nearest normative documentation and any canonical template source in the same change.
- Sweep skills, canonical prompt/template sources, generated consistency, recipes, tests, and prose for changed roots, types, fields, relations, headings, and companion paths. Validate affected recipes; ask before changing a recipe's workflow purpose.

Never hand-edit generated agent-surface copies. Never guess directive or root syntax from an older schema. Keep schema authoring separate from ordinary structured-note authoring so mutation authority and migration impact remain explicit.
