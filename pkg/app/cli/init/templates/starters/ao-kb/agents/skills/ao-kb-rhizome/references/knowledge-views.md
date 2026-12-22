# Knowledge views

The Knowledge Base experience in `.rhizome/modules/ao-kb/views/knowledge/`, and what an agent building, fixing, or pointing someone at it needs to know. Load the `rhizome` skill's custom-views reference for view mechanics; this file adds only what is particular to this experience.

## Pointing people at a page

The Knowledge Base group opens on its home page. Its display group is `Knowledge Base`, so a view mounts `group: Knowledge Base`. Record pages exist for claims, concepts, sources, artifacts, and every model kind; open one with its ref (`notePath` plus `fragment` for model records and conflict entries). Embedded record refs open in the app from Rhizome PR #175 on; an app built before it shows "Public GraphQL node did not resolve" for model records. Workspace URLs use the type's slug (`/notes/aokb-model-record`), not its GraphQL name; when unsure, navigate from the sidebar rather than guessing a URL.

## Where things live

- `experience.yml` lists the experience's types, its panel, and `tailwind: false`: only utilities the kit precompiles work, so use plain CSS in the experience's stylesheets.
- `lib/queries.ts` and `data.tsx` hold the shared knowledge queries; reuse them before writing a new one. `lib/model.ts` and `lib/architecture.ts` read the product model.
- Lists and record pages use the kit's `Ledger`: `sheet.tsx` has the page head, tools line, and menus, `leaves.tsx` what an open record shows beside a list, and `note-page.tsx` the record page of a claim, concept, source, or artifact. Put a new page on these rather than drawing its own head, tabs, or table.
- `model.tsx` is the static record page for every model kind (its bands are in `record/`) and `model-list.tsx` its list page. `refresh-bindings` generates the per-kind `AOKBModel_<kind>_<origin>.yaml` and `_list.yaml` mounts that point at them; edit the entries, not the generated mounts. Model kinds differ by KB, so read them from the schema (`readKinds` in `lib/lenses.ts`), never from a fixed list of roots.
- Existing class names (`.ak-*` in `sheet.css` and `knowledge.css`, and the overview and system stylesheets) are shared across pages. Check before naming a class; reusing a name changes another page's layout.
- A starter refresh restores a deleted starter file. To hide a starter view, keep the file and change its mount (`mount: {kind: standalone, hidden: true}`) so the refresh treats it as edited.

## Data rules

- Every page in an experience shares one frame and one React Query cache. Give each data shape its own `queryKey` (prefix `["ao-kb", …]` and name the shape); share a key only when the query function is the same. Two shapes under one key crash a page until reload, as `model.tsx` and `lib/architecture.ts` once did with `["ao-kb", "model-graph"]`.
- Whole-KB roots ask for the public maximum (`first: 5000`) and report `typedRootCoverage`; declared relation lists without `first` return every row. Say what was not read when coverage is not `complete`, and use `truncation` for capped `neighborhood` and `nodes` reads.
- `useGraphQL` with `options.partial` tolerates a record whose field fails (for example `supports` naming a non-claim) and lists `partialErrors`.
- Unindexed files (`.kb/config/phase-state.md`, `decisions.md` as text) are read with `GET /api/v1/files/view?path=<path>`; `GET /api/v1/files/tree?path=<dir>` lists a folder. Read `.kb/index/kb-weights.json` and `sources/_raw/*.md|txt` with `readVaultText` from `lib/passage.ts`. It refuses an absolute path, a URL, or a `..` segment, and classifies and requests the path as the server cleans it (`./` and doubled slashes dropped). It tries the file view first. For a path under `.kb/index/` or matching `sources/_raw/*.md|txt`, it refuses a response that names a `resolvedPath`, which the file view sets only when a symlink, the file or a folder above it, lies on the path. When the file view cannot serve such a path, it falls back to the `ao-kb/read-evidence` action, which needs a trusted repository and refuses a path whose real location differs from the path asked for. Other paths read through the file view, following symlinks. Show "unavailable" when both refuse, never a clean result.
- Binding freshness comes from the manifests' `status` through the file view. Unless both manifests say `ready`, a page showing model data carries a stale or incomplete notice.

## Handing work to an agent

Views never run AO skills. A page hands the person a request through the kit's `Ask`, which sends it to Rhizome chat or copies it, as the person last chose; use `mode="draft"` for bare `/ao-kb:*` commands so the person finishes them. `asks.tsx` in this experience builds a leaf's requests from it. Chat exists only in the framed workspace, and the chat pane narrows the frame, so layouts must tolerate a narrow width.

## Checking a view

- `rzm validate views` checks every view definition.
- `GET /views/_module/ao-kb/_files/knowledge/<file>.tsx` returns 200 when the module compiles and 422 with the error when it does not.
- Render a page standalone at `/views/<view id>` with its params; check the browser console for errors. A screenshot tool waiting for the page to go idle will hang, because the page keeps a live event stream; wait for a fixed time instead.
