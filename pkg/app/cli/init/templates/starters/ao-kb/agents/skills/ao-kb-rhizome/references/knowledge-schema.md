# Knowledge schema

What Rhizome types in an AO KB, how generated names are spelled, and what stays untyped. Read before composing any query, or when a root or field is unknown. Discover exact fields from the live schema; this file names only stable identities.

## Knowledge types

Roots are the type name with its first letter lowercased: `assertion`, `source`, `concept`, `artifact`, `mapOfContent`, `submission`, `curationDocument`, `conflictRegistry`, `conflictEntry`.

| Type | Holds | Notes |
| --- | --- | --- |
| `Assertion` | `assertions/**/*.md` | `aoId` is the frontmatter `id`; `headline` is the label people read; `title` is the headline when set, otherwise the normal note title: frontmatter `title`, then `name`; else the note's H1 when it has exactly one; else, when it has no H1, frontmatter `summary`; else the file stem. Take the stem from `path` when you need it; `kind`, `confidence`, `status`, `products`, `sensitivity`, `validFrom`, `lenses`, `speakerRole`; `concepts`; sections `sourcesSection { citations { recordedLink sources { aoId path } } }` and `connectionsSection` (`supports`, `supportedBy`, `corroboratedBy`, and the rest); `frontmatter*` fields hold map-shaped frontmatter connections; reverse fields such as `supportedBy`, `supersededBy`, `contradictedBy` |
| `Source` | `sources/**` except `sources/_raw/` | `recordedDate`, `extractedAssertionIds` (AO ids as authored strings), `speakerRole`; raw bytes are not records |
| `Concept` | `concepts/**/*.md` | `aliases`; `linkedAssertions` (claims it links), `linkingAssertions` (claims linking it); `relatedConceptsSection { relatedConcepts }` is relatedness, never support |
| `Artifact` | `artifacts/**/*.md` | `artifactType`, `status`, `graphSyncedAt`; `supportedBy` (resolved `supported_by`), `supportValues` (authored values, including ones that resolve to nothing), `additionalAssertionReferences` |
| `MapOfContent` | `_moc.md`, `MOCs/**` | AO's listing lives in `.kb/index/moc-full.md`; page it with `kb_query.py moc --section` |
| `Submission` | `_improvements/` records with a `status`, outside `_archive/` and `_pending-attachments/` | Includes flat `fnd-*.md` findings |
| `CurationDocument` | `.kb/curation/*.md` that `notes.includes` names | File and `recordedUpdatedAt` only; entries are not parsed |
| `ConflictRegistry` → `ConflictGroup` → `ConflictEntry` → `ConflictField { label value }` | `.kb/curation/_conflicts.md` | One entry per `### cf-NNN` heading; `fields` keeps every bold label in authored order (State, Impact, Dependents, Winner, Rule, Resolution, and any new label); `assertions` lists the claims it names. `conflicts.py` owns most values |

AO schemaVersion 4 to 7 keys are read where the current key is absent: `assertionKind` for `kind` (`legacyKind` shows the old key alone), `format` for a source's kind, `attestedBy` for `speaker`, `supportingAssertions` for `supported_by`.

Archived claims and artifacts under `_archived/` are typed records like any other. Exclude or label them.

## Model records

Generated from the KB's metamodel by `refresh-bindings`. Never edit `ontology/ao-model.generated.graphql` or the per-kind view files; refresh regenerates them.

- **Types** are `AOKBModel_<kind>_<origin>`, with origin `single`, `product`, or `account`. One kind can have two concrete types in a product account. Each implements `AOKBModel_<kind>` and `AOKBModelRecord`.
- **Roots** lowercase the first letter: `aOKBModel_flow_single`. `AOKBModelRecord` and the kind interfaces (`AOKBModel_flow`) have no root; `inventory.js` refuses an interface and names its types. List kinds and their fields with `{ __type(name: "AOKBModelRecord") { possibleTypes { name fields { name } } } }`, or run `orient.js`.
- **Escapes:** punctuation in kind and field names becomes `_<hex>_`: `-` is `_2d_` (`AOKBModel_follow_2d_up_single`), `_` is `_5f_` (`v_supported_5f_by`, `v_depends_5f_on`), and `jobs[].flows` is `v_jobs_5b__5d__2e_flows`. Authored fields are `v_<name>`; embedded children are `children_v_<kind>`.
- **Identity:** `aoValue` reads the row's `id`. Concrete types keyed by another field expose it as `aoKey`, such as `code` for users. Key records by `ref { notePath fragment }`. Keyed records have locators `<file>#record:v1:<digest>`; positional records (`record-pos`) lose their locator on any edit to the file.
- **Hosts:** a model YAML file is an `UntypedNote`; its records are typed. `AOKBModelFile` describes each file and its `synced` date.
- **Evidence:** a field declared against claims (usually `v_supported_5f_by`, sometimes `v_rests_5f_on`) resolves each value by the claim's file stem, then its `aoId`, and draws an `evidenced-by` edge. Ambiguous values draw none.

## Untyped and unindexed files

| File | State | Read it with |
| --- | --- | --- |
| `.kb/config/*` (`vault.md`, `phase-state.md`, `phases.md`, `metamodel.yaml`, `manifest.json`, …) | Not indexed | A file read |
| `.kb/index/*` (`kb-index.json`, `kb-weights.json`, `moc-full.md`) | Not indexed; `kb-index.json` runs to megabytes | `kb_query.py` subcommands; never read it whole |
| `.kb/system/*`, `.kb/prompts/*` | Not indexed | A file read |
| `sources/_raw/**` | Not records | A file read |
| `decisions.md`, `handoff.md` | Plain notes (search and backlinks only) | `kb_query.py decisions <terms>` for the log |
| `.kb/curation/*.md` not named in `notes.includes` | Not indexed | A file read |
| `artifacts/_assets/_model/model.yaml` | Untyped by design (the model's manifest) | A file read |

`rzm validate` reports AO's frontmatter types (`system`, `registry`, `curation-registry`, `hub`, `reference`) as unknown. Those values are AO's; leave them.

## Product scope

- Rhizome's projection is a single-product KB, a shared multi-flat account (`bindings/selection.json` has `product: null`; every product in `knowledge-manifest.json`'s `context.products` is admitted and filterable by `products`), or one marked product (`selection.json` names it).
- Knowledge notes: missing, null, or empty-string `products` means shared; `["*"]` means every product. GraphQL returns a missing list as `[]`, so a typed read cannot tell it from an authored `[]`; treat `[]` as shared (product mode never admits an authored `[]`) and read the file when the difference matters.
- Account model rows: missing `products` reaches no product.
- AO resolves its own session product (`--product`, `KB_PRODUCT`, `.kb/local.yaml`, a cwd under `products/<slug>/`, in accounts with product roots). Pass that scope to the scripts; `orient.js` says how much of it Rhizome covers.
