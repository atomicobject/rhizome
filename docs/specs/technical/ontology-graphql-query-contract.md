---
type: TechnicalSpec
summary: "Defines the read-only GraphQL query contract generated from Rhizome ontology SDL: bounded roots, generated type surfaces, GraphQL variables, NodeRef locators, section resolution, relation semantics, batching, errors, limits, semantic fallback, and regression fixtures."
id: SPEC-0042
spec-status: active
last-updated: 2026-12-27
aliases:
  - SPEC-0042
  - ontology-graphql-query-contract
---

# Ontology GraphQL query contract

## Summary

Rhizome exposes a read-only GraphQL-shaped query layer over the compiled ontology schema. The query layer is not a general graph database, not a mutation API, and not a second indexing runtime. It turns the live SDL into a bounded executable schema, resolves roots through indexed note/type metadata plus optional semantic search, and hydrates selected note or section fields through the `noderead` request scope.

This spec freezes the current contract for `pkg/ontology/query`: root selectors must be bounded, generated fields must mirror the compiled ontology, GraphQL variables must be accepted for argument values, locator payloads must preserve `NodeRef` identity, structural relations must stay distinct from ambient relations, and broad list relation reads must batch through the shared read layer.

Related governing specs:

- [[structural-node-model-and-ontology-read-path]]
- [[noderef-batch-traversal-read-api]]
- [[ontology-browser-workspace]]
- [[linkable-embedded-node-identifiers]]

## Implementation Surface

- `pkg/ontology/query/schema.go` generates the executable SDL from the compiled ontology schema.
- `pkg/ontology/query/prepare.go` validates the supported query subset and root bounds before execution.
- `pkg/ontology/query/execute.go` dispatches queries; same-package root-family files resolve identities, typed/code/graph roots, node fields, locators, relations, and partial-data errors.
- `pkg/ontology/query/runtime_execute.go` exposes explicit runtime diagnostics such as `ontology.queryPlan(...)` for indexed ontology-node root planning.
- `pkg/ontology/query/loaders.go` creates one `noderead.Scope` per execution loader set and batches hydration, type rows, assessments, and relation traversal behind that scope.
- `pkg/ontology/query/query_test.go` is the normative regression fixture for this contract; add coverage there before changing query semantics.

## Goals

- Define the public GraphQL query shape generated from the compiled ontology schema.
- Preserve predictable read behavior for agents and browser code that query typed notes.
- Keep query execution read-only, bounded, deterministic, and safe for broad list selections.
- Support first-class GraphQL variables so reusable recipes and agent calls do not rewrite query text to inject input.
- Make `NodeRef` locator fields available for notes, structural sections, and embedded nodes.
- Document the edge cases tests must preserve when changing schema generation, preparation, loaders, or execution.

## Non-Goals

- Adding mutations, subscriptions, named fragments, query directives, or arbitrary graph traversal.
- Replacing `noderead.Scope`, ontology indexing, semantic search ranking, or node workspace projection.
- Generating roots for runtime interfaces, empty interfaces, Markdown `SECTION` interfaces, or mixed-role/mixed-shape interfaces (only all-note interfaces and homogeneous `RECORD`-only embedded interfaces generate collection roots).
- Treating every markdown heading as a graph-worthy node.
- Guaranteeing semantic search availability in vaults that do not configure a semantic searcher; the `search` root degrades to lexical lanes there.

## Requirements

### Focused source-link pagination

- `Node.workspace.sourceLinks(first: Int = 100, offset: Int = 0)` MUST preserve authored occurrence order in the focused projection, including duplicates, unresolved and unsupported targets, and embeds.
- `sourceLinkCount: Int!` MUST count those occurrences before pagination without hydrating targets. It MUST use the same projection and edit overlay as the page.
- Offset MUST be nonnegative. Preparation MUST reject a negative literal or variable. An offset at or beyond the count MUST return an empty page.
- Nonpositive `first` MUST retain the existing empty-page behavior. Positive values MUST be clamped to 100. Slicing MUST avoid integer overflow and MUST precede target resolution through the existing request scope.
- Omitting offset MUST retain existing first-page behavior. Count and pages describe authored occurrences, not distinct or resolved targets.
- Consumers traversing pages MUST compare source revision and graph generation. Changed or missing generation, changed revision, errors, or a short page before the count MUST remain incomplete.

### Root Selection Bounds

- `note(path: String!): NoteNode` MUST require a path and return either one resolved typed note object or `null`.
- `notes(type:, find:, property:, semantic:, first:)` MUST require at least one of `type`, `find`, `property`, or `semantic`.
- Generated note and eligible note-interface roots MUST allow an omitted selector with bounded `first`; when supplied, `path`, `find`, `property`, `semantic`, and `text` MUST be mutually exclusive.
- Embedded-node typed roots with a schema-level `@source(...)` MAY accept `filters` and `sort` arguments. Supported predicates and sort keys MUST push into the indexed ontology field-value read model before root pagination. `RECORD`-backed embedded roots and homogeneous `RECORD`-interface roots MUST additionally accept mutually exclusive `text: String` and `semantic: [String!]` selectors; Markdown `SECTION`-backed embedded roots MUST reject both.
- `FieldFilterInput.op` and `SortInput.direction` MUST use explicit GraphQL enums (`FieldFilterOperator` and `SortDirection`) so clients can introspect the supported operator vocabulary; recipe text should use enum literals such as `op: eq` and `direction: asc`.
- `notes(...)` MUST accept at most one retrieval mode among `find`, `property`, and `semantic`; `type` is a filter, not a retrieval mode.
- Typed roots MUST accept at most one retrieval mode among `path`, `find`, `property`, `semantic`, and `text`.
- Prepare-time validation MUST reject unbounded roots before execution so callers cannot accidentally enumerate broad typed collections without a bound.
- Inline fragments on `Query` MUST preserve the same root validation rules as top-level selections.
- Unsupported root fields MUST return query errors, not best-effort path or type guessing.

### GraphQL Variables

- Query operations MUST support GraphQL variable definitions for argument values.
- Variable values MUST be supplied as a JSON object by CLI, agent CLI, in-app agent tools, MCP tools, saved-query-recipe, or future API callers.
- Variable definitions MUST preserve GraphQL type semantics for nullable, non-null, scalar, enum, list, and input-object values supported by the generated schema.
- Operation default variable values MUST be applied when a caller omits the variable.
- Missing required variables, invalid JSON values, and values that cannot be coerced to the declared GraphQL type MUST fail before execution with structured query errors.
- Variables MAY be used anywhere the generated query schema accepts argument values, including root selectors, relation fields, `children(first:)`, and built-in note link fields.
- Variables MUST NOT change field names, type conditions, directive behavior, fragment behavior, operation kind, or root-bounding rules.
- Prepare-time root validation MUST evaluate literal arguments plus supplied variable/default values so a variable-backed root is still proven bounded before execution.
- Execution MUST pass the same validated variable value map to every `ArgumentMap(...)` call so root, relation, section, and child field arguments resolve consistently.
- Saved query recipes SHOULD bind declared inputs to GraphQL variables rather than performing placeholder substitution in query text.

### Generated Schema Surface

- `BuildExecutableSchema` MUST derive SDL from the compiled `ontology.Schema`; handwritten SDL fragments must not drift from the compiled schema.
- The generated SDL MUST include the built-in scalars `Date`, `DateTime`, `URL`, and `JSON`.
- The generated SDL MUST include `PropertySource`, `NeighborDirection`, `SectionLevel`, `OntologySemanticsKind`, `NodeLinkTarget`, and `NodeLocator`.
- `NoteNode` MUST be implemented by every note-role ontology type and expose `path`, `title`, `content`, `frontmatter`, `tags`, `locator`, `linked`, `backlinked`, `connected`, and `score`.
- `NoteNode.score: Float` MUST be nullable; it is populated only when the note was surfaced through a `semantic:` or `text:` argument or the `search` root and MUST be null otherwise so callers cannot mistake a default value for a relevance signal.
- `search(query: [String!]!, type: String, first: Int = 20): NodeSearchResult!` MUST run the shared unified search engine restricted to file-backed notes, with `type` narrowing to that type's concrete implementors before retrieval. It has no mode argument. When no note searcher is configured it MUST return a `search_unavailable` warning with no nodes; engine warnings MUST be surfaced as `NodeSearchResult.warnings`.
- `NoteNode` MUST remain the universal runtime interface for all file-backed note objects. Agents and saved recipes that need "any note" semantics MUST use `NoteNode`, not `Note`.
- Authored ontology SDL MAY define or extend `interface Note` for shared general note fields, but MUST NOT define concrete `type Note`.
- Fields declared directly on authored `interface Note` MUST be nullable at the GraphQL boundary. Non-null `!` fields on `interface Note` are invalid because general note fields cannot be required across a broad vault migration.
- When authored `interface Note` exists, generated `NoteNode` MUST implement `Note`, and every file-backed note object that implements `NoteNode` MUST expose the authored nullable `Note` fields. This includes typed notes, concrete default-note reads, and otherwise-untyped fallback note reads.
- Authored nullable `Note` fields MUST behave as optional general note metadata: absent field sources resolve as null and MUST NOT produce missing-required validation issues.
- The compiler MAY inject authored nullable `Note` fields into generated file-backed note object SDL so schema authors do not repeat shared fields on every concrete type.
- `interface Note` MUST NOT carry note-selection semantics: no `@node`, no `paths`, no `matches`, and no default selector behavior. Fallback/default note behavior belongs to a separate concrete note type in the ontology compiler contract.
- When no authored `interface Note` exists, the runtime MAY provide a compatibility `Note` interface, but callers that need stable universal semantics MUST still use `NoteNode`.
- `Section` MUST be implemented by heading-derived section and embedded-node types and expose `id`, `notePath`, `title`, `level`, `content`, `locator`, and `children`.
- Concrete note types MUST get singular lower-camel query roots that return typed lists, for example `TechnicalSpec` -> `technicalSpec(...)`.
- Interface definitions MUST be emitted with their descriptions, fields, implemented interfaces, and semantics metadata. Authored domain interfaces with at least one transitive concrete implementor, all of note role, MUST get singular lower-camel query roots returning interface-typed lists. Runtime interfaces (including authored `Note`), empty interfaces, and interfaces with section or embedded-node implementors MUST remain rootless.
- Note-interface roots MUST expose the concrete note-root arguments and coverage contract. `path` MUST match any implementing note, retaining the concrete record type. Runtime fields such as `path` and `resolvedType` remain selectable through `... on NoteNode`; interface roots MUST NOT require new authored runtime fields.
- Interface root filters and sorts MUST name shared interface fields or supported runtime keys. Field bindings and capabilities MUST be resolved per concrete implementor. Link inputs MUST resolve against the shared interface target contract; narrower concrete targets contribute nonmatches, while unresolved or ambiguous shared targets MUST remain errors. Equivalent plans MAY collapse into a single multi-type indexed query; otherwise filtering and coherent sorting MUST run across one bounded combined candidate set before pagination. Candidate-bound coverage MUST disclose uncertainty. Independently paginated concrete results MUST NOT be concatenated into an interface page.
- Object type and field descriptions from SDL MUST be preserved in the generated query schema so `ontology-query-schema`, reference, authoring guide, and agent-facing docs share one semantic source.
- Generated root names MUST be conflict-checked against built-ins and other generated roots.
- Runtime helper object names such as `OntologyRuntime`, `CodeRuntime`, `RuntimePath`, and `RuntimeWarning` MUST be reserved so authored ontology types, interfaces, or enums cannot collide with built-in GraphQL runtime types.
- Public node locator inputs MUST use string refs at the GraphQL boundary. Structured `NodeRef` remains an output/diagnostic object; callers SHOULD pass the same author-facing refs used by CLI/query recipes, links, aliases, copied URLs, typed identifiers, and saved workflow state.
- The general-purpose `notes(...)` root MUST return `NoteConnection` with `nodes`, `pageInfo`, and warnings. A separate `notesConnection(...)` root would duplicate the same concept and MUST NOT be generated.
- `nodes(refs:)` MUST be the batch equivalent of repeated `node(ref:)` reads: it preserves input order, returns `requestedRef`, and reports per-item errors for unresolved refs.

### Runtime Utility Roots

- `ontology` and `code` roots MAY expose stable runtime metadata that agents otherwise gather by calling multiple tools, but they MUST stay read-only and bounded.
- Agent chat, session, and runtime metadata MUST NOT be exposed through this public GraphQL runtime surface. Agent-only workflows belong behind internal `/api/agent/*` routes or agent CLI/MCP surfaces.
- Runtime roots MUST NOT be authored ontology types and MUST NOT create user-definable schema roots.
- Runtime field inputs that identify files or notes MUST be normalized through vault-root-relative strict path helpers before any filesystem read, stat, index lookup, or context packing.
- Runtime fields MUST reject or warn on empty required semantic inputs such as blank ontology type names instead of widening to all types.
- `ontology.authoringGuide(type:)` MUST return type-specific authoring guidance and structured unavailable/invalid warnings when the type cannot be served.
- `ontology.nextId(type:, count:)` MUST return identifier allocation state, including a contiguous `ids` batch when requested, and structured errors without writing a note.
- `code.docsForCode(path:)` MUST return bounded docs and note context for an in-vault code path without triggering indexing, code-anchor recomputation, or other write-side maintenance.
- `code.testsForCode(path:)` MUST derive bounded in-vault test candidates without probing outside-vault paths.
- `code.codeForNote(path:)` MUST treat its input as a note path; callers that only have a code path should use code-specific fields.
- The public GraphQL schema MUST NOT expose an `agent` root. Agent command, validation, report, tool, and capability metadata belong to `rzm agent surface` and the agent API/MCP boundary rather than the ontology query schema.
- Runtime execution MUST preserve partial-data behavior: provider failures should surface response-path errors while keeping structured unavailable packs and warnings for the failing field.
- Runtime object selections MUST honor supported inline fragments the same way note and section selections do.

### Locator Fields and NodeRef Identity

- Every note and section selection MUST expose `locator: NodeLocator!`.
- Note locators MUST resolve from a note-root `NodeRef`.
- Section locators MUST resolve from a section or embedded-node `NodeRef`, depending on the concrete section type role.
- Embedded-node locators MUST prefer durable block-id link targets when available.
- If an embedded node cannot be durably linked, the locator MUST expose `requiresFix: true` or unresolved status rather than emitting a fragile heading-only link as if it were stable.
- `NodeLocator` MUST preserve `sourceLocator`, `status`, optional `linkTarget`, optional `wikilink`, optional `markdown`, `exists`, and `requiresFix`.
- `NodeLinkTarget` MUST preserve `markdown`, `wikilink`, `displayLabel`, `exists`, `requiresFix`, and `blockId`.
- Query execution MUST use the same locator/link-target contract as the node workspace and copy-link flows.

### Section and Embedded Resolution

- Section fields MUST resolve through the owning note or owning section; sections do not have standalone query roots.
- Exact heading text plus exact heading level MUST bind `@contains(heading:, level:)` fields.
- List section fields without `heading` MUST return direct children at the requested level in document order.
- Note-scoped list-no-heading matching MAY unwrap a single H1 root so H2 children under a document title can be queried naturally.
- Singular section fields MUST error when multiple headings match.
- Required section fields MUST error when the matching section is missing or empty.
- Section `children(first:)` MUST preserve document order and carry the best concrete section type only when the match is unambiguous.
- Ambiguous child section typing MUST fall back to the built-in `Section` interface rather than guessing one concrete subtype.
- Section scalar and enum fields MUST read inline properties from the section's own content with descendant ranges subtracted.
- Section inline property casing MUST be derived from the enclosing note type's `propertyCase`, so reused section types can work under different note conventions.
- Embedded-node authored identifier fields MUST override the synthetic section `id` in GraphQL selections when the ontology declares an inline `@identifier` field such as `id: ID! @field @identifier(preferred: true)`.
- Packed Dataview-style inline properties are tolerated by parsing, but authoring guidance SHOULD prefer one field per line. For section-backed embedded nodes, the preferred form is a metadata bullet such as `- key:: value`.

### Structural vs Ambient Relations

- `@link` fields MUST resolve structural ontology edges only.
- `@neighbors` fields MUST resolve ambient typed neighbors derived from body links, backlinks, or other indexed ambient evidence.
- `linked` MUST return the distinct notes a note points to through indexed links in prose, frontmatter, lists and inline fields, including resolved paths in declared `@link` fields. A plain path counts only when its target matches the declared field type. A declared field MUST NOT hide an independently indexed link to the same note.
- Before paging, `backlinked` MUST be the exact reverse of `linked`. `connected` MUST return their distinct union. Each list MUST exclude self-links, deduplicate by note path and sort by path before applying `first`. A clipped list MUST report `extensions.truncated`.
- Unfiltered lists MUST include untyped notes. A type filter MUST match a concrete type or an implementation of the requested interface. Wiki links, Markdown links and embeds in a section count as links from the note. A plain path declared only on an embedded node belongs to that node. Use the named field to select a particular relationship.
- Structural and ambient rows MUST remain separate in read models and query loaders so provenance stays explainable to browser and agent surfaces.
- Interface type filters on relation fields MUST match concrete implementations before paging.
- Duplicate ambient relation rows MUST be deduped before GraphQL results are emitted.
- Section-local outbound neighbors with `scope: SUBTREE` MUST scan only the matched section subtree and ignore links inside fenced or inline code examples.
- Section-local inbound or `BOTH` neighbors MUST resolve only when the target can be matched by durable block/heading or indexed embedded-node edge evidence.
- Section structural link fields MUST resolve inline property link values through the note path cache, including aliases, and MUST type-check the resolved note against the field target type or interface.

### Request-Scoped Batching

- Query execution MUST create one loader set per `Execute` call.
- Loaders MUST use a `noderead.Scope` for note hydration, type lookups, assessments, and relation traversal.
- Relation fields across a parent list MUST batch by relation spec across all parent paths before resolving child selections.
- Nested relation fields selected under list results MUST batch per depth and relation spec, not per parent object.
- Repeated target notes in one request scope SHOULD hydrate once for the selected summary/profile path.
- Query-local caches MAY sit above `noderead.Scope`, but their keys must include relation/provenance/type/limit semantics and must mark empty source groups as loaded.
- Structural relation batches MUST be cached by relation name.
- Ambient relation batches MUST be cached by provenance, relation name, destination type filter, and per-source limit.
- Batch caches MUST record empty source groups as loaded so repeated misses do not requery storage.
- Query execution MUST remain read-only over indexed state plus bounded markdown projection/hydration.

### Indexed Ontology Node Root Execution

Note and embedded-node typed roots SHOULD plan from the indexed ontology catalog when the query can be answered by catalog identity, source locator, built-in summary fields, indexed scalar/enum/boolean/date/list fields, and link identity rows.

Supported filters MUST be converted to typed field predicates using the schema field definition. Equality, membership, existence, and scalar comparisons are allowed only when the field capability says the operator is legal. Link predicates MUST accept author-facing note inputs: canonical refs, vault-relative paths with or without `.md`, wikilinks, titles, and aliases. Resolved inputs compare through indexed link field row metadata; unresolved inputs retain raw normalized matching so authored unresolved values can still be found. Ambiguous title or alias inputs MUST NOT widen to multiple targets, and `ontology.queryPlan(...)` MUST warn when a link filter is unresolved or ambiguous.

Supported sort MUST use indexed field rows before root pagination, even when some filters remain residual. Date and scalar sorts should remain deterministic by applying catalog tie-breakers such as note path and source order. If a sort cannot be pushed, execution must treat it as residual rather than pretending the root is fully indexed.

Unsupported filters MAY run as residual filters only after a bounded indexed type candidate set is loaded. Residual filtering MUST NOT trigger unbounded note projection before pagination. Queries that select `content`, workspace/source-preserving section bodies, children, or non-indexed fields MAY project markdown for the bounded result set.

Selections that only require catalog identity, locator metadata, titles, note path, resolved type, indexed scalar/enum/boolean/date/list values, and link identity rows SHOULD avoid markdown content reads. Link relation object selections may still need normal note-resolution support, but they should not require reprojecting the source embedded item.

`ontology.type(...).fields.capability` is the executable field capability surface. It MUST expose the union of legal filter operators plus indexed and residual operator splits so clients can show valid controls without confusing pushed execution with table/runtime residual work.

`ontology.queryPlan(type:, filters:, sort:, select:, first:)` is the explicit debug surface for this behavior. Normal successful roots should stay quiet; callers that ask for a plan can distinguish indexed execution, indexed execution with residual constraints, projection fallback, unavailable index state, link-filter resolution warnings, and empty/stale-suspect indexed roots.

### Grouped Counts

`groupCounts` counts the records of any type that has a typed root (note, `RECORD`-backed embedded, or interface) grouped by indexed values, so views get totals without downloading rows ([[kb-abstraction-layer-and-vault-views|SPEC-0145]] US1).

```graphql
groupCounts(type: String!, by: [GroupKeyInput!]!, filters: [FieldFilterInput!], first: Int = 1000, distinct: GroupKeyInput): GroupCountResult!

enum GroupMode { EACH SET }
enum DateBucket { DAY WEEK MONTH QUARTER }
input GroupKeyInput { field: String!, mode: GroupMode = EACH, bucket: DateBucket, also: [String!], classes: [GroupClassInput!], firstClass: Boolean = false, required: Boolean = false }
input GroupClassInput { label: String!, values: [String!]!, missing: Boolean = false }
type GroupCount { values: [[String!]!]!, count: Int!, distinct: Int }
type GroupCountResult { total: Int!, groups: [GroupCount!]!, truncated: Boolean! }
```

- A key's `field` MUST be an indexed scalar or enum field (value: the authored text), an `@link` field (value: the resolved target note path; unresolved values count as missing), a note-scoped `@neighbors` relation on a note type (value: the neighbor note path, from ambient edges in the declared direction to the declared target type or its implementors), or the builtin `tags` (native note tags without `#`). An authored field named `tags` takes precedence over the builtin.
- `bucket` MUST apply only to Date, DateTime, or String fields. It reads the leading `YYYY-MM-DD` of the text and returns the start of its DAY, ISO WEEK (Monday), MONTH, or QUARTER as `YYYY-MM-DD`; text that is not an ISO date counts as missing.
- `also` MUST read more fields, each groupable like `field`, into the same key: a record's values are the union of all of them (such as its concepts and its tags). `bucket` MUST NOT combine with `also`.
- `classes` MUST replace a record's values, after any `bucket`, with the sorted distinct labels of the classes holding any of them; a value in no class drops out, so a record with none counts as missing, and an empty list drops every value. A class with `missing: true` also holds records with no values for the key. Callers pass a hierarchy as classes (each label holding its own and its descendants' values) to count each node's distinct members in one key, and a scope as one class (such as a product plus the shared records with no products) so every in-scope record of a group lands in one group.
- `firstClass: true` MUST keep only the label of the earliest class, in list order, that a record takes, so each record counts once (such as a display home: areas listed deepest first). It MUST return an error without `classes`.
- `required: true` MUST drop a record with no value for the key, after `bucket` and `classes`, from the groups and from `total`, as a filter would (such as a scope key, so records outside the scope add no groups).
- `values[i]` MUST hold `by[i]`'s value: one element, or an empty list when missing, in `EACH` mode, and the sorted distinct set in `SET` mode. `EACH` counts a record once per distinct value, across every combination of `EACH` keys. Blank values count as missing.
- `distinct` MUST name one more key, read like a `by` key, whose distinct values across each group's records `GroupCount.distinct` counts (such as the sources behind each group's claims). Without it `distinct` MUST be null.
- `total` MUST count distinct matching records. Groups MUST sort by `count` descending, then by values. At most `first` groups (1 to 10,000) return, and `truncated` reports that more existed.
- `filters` MUST accept what the type's typed root accepts and plan through the same pushdown planner. A filter that stays residual MUST return an error, never a partial count. Unknown types, unknown or non-groupable fields (`@reverse`, sections, SUBTREE or embedded-type `@neighbors`), `bucket` on another field, and a staged edit-session overlay MUST return errors.
- Execution MUST read only index tables (`ontology_nodes`, `ontology_node_field_values`, `note_tags`, `ontology_edges`): no note projection and no file reads. The public read cache treats it as an index-generation read.
- The `groupCounts` roots of one request SHOULD share their index reads: each plan's records, each key's values for the type, and the datetime values that range filters compare are read once per request, so a view batching many counts over the same records pays for each read once.

### Stored-Vector Similarity

`similarNodes` scores ontology nodes by exact cosine similarity over their already-stored ordinal-0 `node_body` vectors, as pairs or against on-read group centroids, so scripts can cluster and triage without embedding calls ([[kb-neighborhoods-and-vector-triage|SPEC-0146]] US1).

```graphql
similarNodes(type: String, filters: [FieldFilterInput!], seedNodeIds: [String!], candidateNodeIds: [String!], groups: [SimilarityGroupInput!], topK: Int = 10, minScore: Float = -1.0, first: Int = 2000): SimilarNodesResult!

input SimilarityGroupInput { label: String!, memberNodeIds: [String!]!, anchorNodeId: String, anchorWeight: Float = 0.0 }
type SimilarNodeMatch { seedNodeId: String!, seedPath: String, targetNodeId: String, targetPath: String, groupLabel: String, score: Float!, margin: Float }
type SimilarNodesResult { matches: [SimilarNodeMatch!]!, unembeddedCount: Int!, unembeddedNodeIds: [String!]!, truncated: Boolean!, provider: String, model: String, dimensions: Int, seedCount: Int!, candidateCount: Int! }
```

- IDs MUST be native `ontology_nodes.node_id` values, in and out; explicit `seedNodeIds`, `candidateNodeIds`, `anchorNodeId`, and `memberNodeIds` MAY name nodes of any type.
- Selection: without `seedNodeIds`, `type` is required and `type` + `filters` select the seeds. With `seedNodeIds`, `type` + `filters` select the candidates when `candidateNodeIds` and `groups` are both omitted, and MUST be an error otherwise. `groups` selects group mode and MUST NOT combine with `candidateNodeIds`. Otherwise seeds pair with `candidateNodeIds`, or with each other when it is omitted. Filters plan like `groupCounts`: unknown types, residual filters, and a staged edit-session overlay MUST return errors.
- Execution MUST read only stored vectors and their embedding state, never an embedding provider. A node with no stored vector or no embedding state counts in `unembeddedCount`, and `unembeddedNodeIds` lists the first 100 sorted. All embedded nodes MUST share one `(provider, model, dimensions)`; a mix MUST return an error naming each. Unreadable vector storage MUST return an error with `extensions.code` `SEMANTIC_UNAVAILABLE`.
- Pair mode MUST score each seed against each candidate except itself, keep each seed's top `topK` with `score >= minScore`, then drop the reverse of a pair already kept (the lower seed ID's orientation wins).
- Group mode MUST score each seed against each group's centroid: the unit mean of its embedded members' unit vectors; with `anchorNodeId` and `anchorWeight` in `(0, 1]`, `norm(anchorWeight * anchor + (1 - anchorWeight) * memberCentroid)`, or the anchor alone with no embedded member. A group with neither is not scorable. Each seed keeps its top `topK` groups with `score >= minScore`, and each row carries the seed's `margin` (best minus second-best score over all scorable groups, `null` with fewer than two). Labels MUST be unique. Centroids MUST NOT be persisted.
- `matches` MUST order by `score` descending, then `seedNodeId`, `targetNodeId`, and `groupLabel`, capped at `first` with `truncated`. `seedCount` and `candidateCount` (the group count in group mode) count the distinct selected nodes, embedded or not.
- Bounds MUST return errors, never partial results: at most 5,000 distinct nodes (seeds, candidates, members, anchors), 2,000 seeds, 500 groups, 20,000 member references, and 2,000,000 dot products (distinct unordered pairs in pair mode, seeds × groups in group mode, counted from the requested sets); `topK` 1 to 5,000; `first` 1 to 50,000; `minScore` −1 to 1; `anchorWeight` 0 to 1.
- The public read cache MUST NOT cache it, since embeddings write outside the index generation.

### Error and Nullability Behavior

- `Prepare` MUST return errors for unsupported operations, empty queries, named fragments, directives, fragment spreads, unsupported roots, invalid variable values, and invalid root bounds.
- `Execute` MUST return errors for missing schema, prepared query, store, or note reader dependencies.
- Execution MUST attach a best-effort response path to field-level errors.
- Field-level errors SHOULD omit only the failing field while preserving sibling fields and parent objects when possible.
- Required scalar, enum, structural relation, and section fields MUST report errors when required values are missing or invalid.
- Optional scalar or enum fields with invalid values SHOULD return `null` without leaking raw invalid strings.
- Empty authored list fields MUST round-trip as empty lists when the field exists and validates.
- Missing optional singular relations or sections MUST return `null`.
- Missing optional list relations or sections MUST return an empty list.
- Typed roots with a `path` that resolves to a different concrete type MUST return an empty list, not an error.
- Invalid typed notes MUST still resolve at roots; selecting the invalid required field is what emits the field error.
- Store, hydration, note-reader, or semantic-search failures MUST be surfaced as query errors instead of silently widening or fabricating results.

### Limits and Ordering

- `first` MUST default to `20` for generic roots, typed roots, relation fields, and section children.
- Root `first` values less than or equal to zero MUST behave as the default `20`.
- Root `first` values greater than `200` MUST be capped at `200`.
- `find` roots MUST rank exact substring matches before token matches, then sort ties by path.
- Property roots MUST preserve the store-provided path order after type filtering.
- Semantic roots MUST dedupe by `NoteID` or path before type filtering.
- Section matches and section children MUST preserve markdown document order.
- Built-in note link fields MUST apply requested `first` after interface-aware filtering so broad interface filters return the first matching records, not just the first raw rows.
- Per-source relation limits MUST be explicit in the loader request whenever the field asks for bounded ambient results.

### Semantic Root Selection

- Semantic roots MUST use the configured `SemanticSearcher`; when none is available, execution MUST return `semantic search is unavailable`.
- The `semantic` argument MUST accept `[String!]`. Per GraphQL input coercion, a single-string value MUST coerce into a one-element list so existing recipes continue to parse without rewrites.
- An empty list or omitted `semantic` value MUST NOT be treated as a retrieval mode; if no other retrieval mode is supplied, prepare-time validation MUST fail with a structured error rather than widening to all notes.
- Each input term MUST be embedded and queried independently against the embedding store; results MUST be unioned (not intersected) and aggregated by max similarity across terms and across the matching node's chunks.
- Typed-root and `notes(type:, semantic:, ...)` selections MUST pre-filter by ontology type at the embedding store before similarity search; the resolver MUST NOT apply a post-hoc type filter on top of an already-truncated cross-type candidate list.
- Interface-typed selections (e.g. `notes(type: "SpecLike", semantic: ...)`) MUST resolve to the union of concrete implementing types and pre-filter the store query against that set.
- Typed-filter semantic results MUST aggregate per typed node — one entry per `ontology_node.id` — taking the max similarity across the node's primary body chunks and across input terms; the resolver MUST NOT return chunk-grouped or note-path-grouped results when a type filter is present.
- Untyped `notes(semantic: ...)` selections (no `type` argument) MUST aggregate per note path for cross-type chunk discovery; only typed-filter selections invoke the node-level survey path.
- Semantic results MUST surface through `NoteNode.score` so callers can triage borderline matches and see ranking confidence without rerunning retrieval; non-semantic selections MUST return null for `score`.
- Result ordering MUST be by `score` descending, with ties broken by note path (then node id when applicable) for determinism.
- Semantic retrieval MUST remain an explicit root selector; it MUST NOT become a fallback for unbounded typed roots, unresolved paths, unsupported fields, or relation misses.

### Text Root Selection

- Generated note roots, eligible note-interface roots, `RECORD`-backed embedded roots, and homogeneous `RECORD`-interface roots MUST accept `text: String`. Markdown `SECTION`-backed embedded roots and `notes(...)` do not accept it. On `RECORD` roots, `text` MUST match indexed `ontology_record` FTS rows narrowed to the root's concrete `RECORD` implementors via `Store.SearchRecordNodeIDsByText`, and MUST be mutually exclusive with `semantic: [String!]`.
- `text` MUST match notes whose indexed lexical text (the title or body of one introduction, doc section, provider-owned region, or embedded record of the note) contains every word of the input, with the index's stemming. Whitespace separates words, and every word counts, including one-character words and stopwords. The index tokenizer splits each word, and its parts MUST appear together in order (`soc_2` matches the phrase "soc 2"; `H₂O` is one token). Index metadata such as item kinds, ids, and paths never matches. For typed Markdown with headings, the introduction pairs the authored display title (falling back to a string `title` or `name`) with the prose between frontmatter and the first heading. Other frontmatter fields are not introduction text. A section's title is its heading. A Markdown note without headings is one section titled by its file name, which is that note's title, so it matches like any title. It MUST NOT accept FTS query syntax; quotes and operators in the input are literal.
- Prepare-time validation MUST reject a blank `text` string. Input with no indexable words MUST return no records rather than widening to the type's collection.
- Type and interface narrowing MUST run inside the index query, before the candidate cap, using the root's concrete implementors.
- `filters` and `sort` MUST apply to the full bounded candidate window (at most 5000 notes) before pagination, with the same coverage statuses as other selectors. Without `sort`, results MUST be ordered by relevance, ties broken by note path.
- `NoteNode.score` MUST carry the BM25 relevance (higher is better, comparable only within one query).
- `text` is an explicit lexical selector. It MUST NOT fall back to semantic retrieval, and `semantic:` MUST NOT fall back to it.
- Operations using `text` MUST bypass generation-keyed read caches, because the lexical index is not covered by the index generation. They MUST NOT require the semantic or unified-search runtime.

### Fixture and Regression Expectations

- `pkg/ontology/query/query_test.go` is the primary fixture surface for this contract.
- Schema-generation tests MUST cover built-ins, descriptions, semantics metadata, generated typed roots, interfaces, section types, and embedded-node built-ins.
- Prepare tests MUST cover unsupported root forms, variable-backed root bounds, missing required variables, invalid variable coercion, variable defaults, named fragments, directives, unbounded roots, multiple root modes, and semantic detection inside root inline fragments.
- Execute tests MUST cover structural links, note link built-ins, interface type filters, section matching, section-local neighbors, embedded-node locators, section scalar validation, authored embedded IDs, and semantic roots.
- Batching tests MUST count store calls for multi-parent structural and ambient relation selections and fail on per-parent relation query regressions.
- Fixture notes MUST include both structural frontmatter/inline links and ambient body links/backlinks so relation semantics cannot collapse accidentally.
- Tests that add new section or embedded-node behavior SHOULD include block-id or heading locator coverage when linkability matters.

## User Stories

### US6 - Compose typed note reads with ontology authoring-guide and identifier-allocation context in one GraphQL operation
- id:: ^SPEC-0042-US6
- summary:: Compose typed note reads with ontology authoring-guide and identifier-allocation context in one GraphQL operation.
- status:: ready

#### Acceptance Criteria

- A query can select typed note data beside `ontology.authoringGuide(type:)`, `ontology.nextId(type:, count:)`, and type metadata.
- Runtime ontology fields return structured unavailable or invalid warnings instead of forcing agents to scrape CLI failures.

### US7 - Load code, docs-for-code, tests, and note-related code context through bounded GraphQL runtime fields
- id:: ^SPEC-0042-US7
- summary:: Load code, docs-for-code, tests, and note-related code context through bounded GraphQL runtime fields.
- status:: ready

#### Acceptance Criteria

- Code runtime fields normalize and enforce vault-scoped paths before reading, statting, or packing context.
- Code runtime fields expose docs, notes, tests, and code paths as bounded `RuntimePath` lists with warnings for unavailable evidence.
- Read-only code runtime fields do not trigger indexing, code-anchor recomputation, or other write-side maintenance.

### US8 - Discover agent capabilities from the agent surface rather than public GraphQL
- id:: ^SPEC-0042-US8
- summary:: Discover agent command, validation, report, and tool capabilities from the live agent surface while keeping public GraphQL limited to ontology and bounded code reads.
- status:: ready

#### Acceptance Criteria

- The generated public GraphQL schema exposes `ontology` and bounded `code` runtime roots but no `agent` root.
- `rzm agent surface` is the authoritative discovery path for current `rzm agent` commands, reports, validations, tools, mutation classification, and capability state.
- Agent surface metadata is projected from the same descriptor catalog used for dispatch, with parity tests proving every advertised shared tool is reachable exactly once.
- Capability metadata uses fresh independent readiness snapshots without weakening handler-local wait/degrade behavior or exposing arbitrary command execution.

### US9 - Keep runtime utility roots bounded, read-only, partial-data-friendly, and covered by the same regression surface as existing note queries
- id:: ^SPEC-0042-US9
- summary:: Keep runtime utility roots bounded, read-only, partial-data-friendly, and covered by the same regression surface as existing note queries.
- status:: ready

#### Acceptance Criteria

- Runtime helper GraphQL type names and root names are reserved against authored ontology collisions, with `interface Note` allowed as the sole authored overlap and `NoteNode` preserving universal note reads while implementing authored nullable `Note` fields. ^SPEC-0042-US9-AC1
- Runtime selections preserve inline-fragment behavior and partial-data errors with structured warnings. ^SPEC-0042-US9-AC2
- Runtime root behavior is covered by `pkg/ontology/query/query_test.go` and provider boundary tests. ^SPEC-0042-US9-AC3

### US5 - Survey an entire typed slice for one or more topics and get a ranked, deduped list of typed nodes with score, so candidate triage does not require rerunning chunk-based searches and does not silently drop type-relevant nodes when the typed corpus is small
- id:: ^SPEC-0042-US5
- summary:: Survey an entire typed slice for one or more topics and get a ranked, deduped list of typed nodes with score, so candidate triage does not require rerunning chunk-based searches and does not silently drop type-relevant nodes when the typed corpus is small.
- status:: ready

#### Acceptance Criteria

- Typed-root and `notes(type:, semantic:, ...)` selections accept `semantic: [String!]` as a multi-term union; a single-string value coerces to a one-element list, and an empty list fails prepare with a structured error when no other retrieval mode is supplied.
- Typed-filter semantic execution pre-filters by ontology type at the embedding store before similarity search, so chunks from notes whose type is not requested are never considered, including when the type filter is an interface that resolves to multiple concrete implementations.
- Typed-filter semantic results aggregate per `ontology_node.id`, taking the max similarity across the node's primary body chunks and across input terms; one entry per node is returned, ordered by score descending, with ties broken deterministically.
- `NoteNode.score: Float` is populated for results surfaced through a `semantic:` argument and null otherwise, exposing the per-node aggregate score so callers can triage borderline matches without rerunning retrieval.
- Untyped `notes(semantic: ...)` selections retain note-path-grouped chunk discovery for cross-type cases; only typed-filter and typed-root selections use the node-level survey path.
- Replacing the prior post-hoc type filter with the pre-filter survey is covered by `pkg/ontology/query/query_test.go` regression tests on a corpus where the post-filter would have silently dropped type-relevant results.

### US10 - Find typed notes by the words they contain, combined with field filters and sort, in one bounded query

- id:: ^SPEC-0042-US10
- summary:: A skill or view can ask for the records of one type that mention specific words, narrowed by field filters, without embeddings and without joining two queries in code.
- status:: ready

#### Acceptance Criteria

- `meeting(text: "indemnity clause", filters: [...])` returns only meetings that contain both words and satisfy the filters, ranked by relevance with `score`. ^SPEC-0042-US10-AC1
- An interface root's `text` spans every concrete note implementor; notes of other types never displace matching notes from the candidate window. ^SPEC-0042-US10-AC2
- Blank text is a prepare error, text without words returns nothing, and `text` combined with another selector is rejected. ^SPEC-0042-US10-AC3

## Open Questions

- Should diagnostics for relation batch counts, hydration counts, and cache hits move from tests into a debug result envelope for `ontology query`?
- Should typed roots eventually accept cursor pagination, or is `first` sufficient while the query layer remains agent-oriented and bounded?
- Should section-local inbound neighbors stay in this query layer long term, or move behind a richer `noderead` structural-node traversal plan?
- Should the typed semantic survey expose per-card or per-intent match payloads beside the per-node aggregate `score`, or is the rolled-up node score sufficient for triage?
