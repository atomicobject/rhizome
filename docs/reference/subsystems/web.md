---
summary: "Browser and public HTTP adapters: provider-aware readiness, shared node reads and edit sessions, and bounded runtime ownership."
reference-kind: guide
last-verified: 2026-12-20
code-paths:
  - pkg/app/web
  - pkg/app/graphpresentation
tags: [subsystem/web]
code-anchors:
  go:
    - label: subsystem.web.guidance
      ref: glob:pkg/app/web/**/*.go
    - label: subsystem.web.graphpresentation
      ref: glob:pkg/app/graphpresentation/**/*.go
---

# Web and HTTP guidance

## Scope

`pkg/app/web.NewServer` composes explorer, public query, configured view, edit-session, and event routes around an explicit vault, metadata provider runtime, and available live capabilities. It owns HTTP admission and response behavior. Domain reads, query execution, source mutation, and persistence retain their existing owners.

## Design constraints

- Exact query readiness resolves native file spellings before ownership and publication checks. Its immutable snapshot admits both the requested spelling and verified canonical spelling, while facts retain canonical keys. A case alias cannot wait forever for a nonexistent metadata key.

- The optional `@rhizome/kit/markdown` entry owns Markdown rendering, wikilink conversion, GFM checklist parsing, and source-aware document rendering through `MarkdownDocument` and `markdownLinks`; the core kit does not load their parser. Both entries use the same stamped import map and React runtime. The public kit reuses native narrative wikilink conversion and the source-aware preview resolver for inline Markdown links. Authored Markdown versus wikilink syntax stays in the request with its source path; the returned canonical ref supplies navigation. A view iframe URL never supplies relative-link context.

- An experience panel reads only its declared params from the active workspace URL, like an experience page. Non-identity params update its existing page and preserve local state.

- Experience node navigation preserves the public GraphQL `structural` selector when normalizing host refs or forming node URLs. The shared global toolbar wraps its section navigation below 980px. Browser users can reach Appearance and Keyboard shortcuts through the section menu at every width. Desktop opens the same shortcuts dialog from Help.


- Explorer's `/api/v1/graphs/folders` projects the same cached global graph into trimmed file nodes, first-seen undirected file pairs, and nested-type counts. It preserves maximum edge weight separately for note-code and other evidence. Folder placement and expansion stay client-owned; this projection does not introduce another identity resolver or graph cache. Passing `?notesOnly=true` serves the Notes sidebar `FilesPanel` directly from one atomic read-only SQLite snapshot (`NoteFolderPathsSnapshot`, checking ready metadata and acknowledged ownership reconciliation together) filtered by the active ignore matcher and live note-ownership policy (retaining the last verified ready snapshot during transient metadata rebuilds, answering 503 `INDEX_INITIALIZING` on cold unready, partial, or unreconciled indexes so stale un-tombstoned rows are never newly advertised, and falling back to an uncached notes-only graph only on legacy stores with zero `notes` rows and no pending reconciliation) under the separate `queryKeys.graph.noteFolders` key, without loading code files or edges or disturbing Explorer's cached global graph.

- `pkg/app/graphpresentation` owns graph DTOs and shared pure projection/collapse mechanisms. CLI and HTTP retain their own module, language, ordering and enrichment policy. Browser note-target parsing is shared in `web/src/lib/noteTarget.ts`; synchronous first-paint appearance is generated from the shared theme/settings definitions.
- Linux Desktop reads the active Omarchy palette. `web/src/lib/desktopTheme.ts` applies it at first paint and on theme commands. Kit frames mirror the host’s palette along with its theme and appearance. Standalone browser sessions keep their own preset choices.

- Browser navigation retains note tabs beside one replaceable collection, view, Problems, Changes, or search page; the tab strip appears only while a note is open. Tab data, navigation and reading state outlive rendered bodies: the five most recent native bodies stay resident, with protection for an open editing session and loaded isolated HTML viewers. GraphQL uses the shared workbench sidebar and inset panel. Its browser toggle works; Desktop's remaining GraphQL toggle exclusion is tracked in [[docs/efforts/2026-11-04-15-30-workbench-design-hill-climb|Workbench design hill-climb]]. These 2026-11-04 presentation changes preserve the HTTP, query, and mutation ownership below.

- A framed view adds to the header above it with `rhizome:set-header` (`useViewHeader` in the kit): a subtitle, up to four actions, and a switch at the end of the tab row. The host validates it at the bridge, draws it through the header's slots (`subtitle`, `tools`, `tabTools`) only for the page on screen, answers every one with `rhizome:header-shown` (false where no header sits above the view), and sends a person's choice back as `rhizome:header-action`; the view runs its own handler. An experience page keeps its header while it updates in place and loses it when its tab's next view replaces it. A note page presenting a framed view gives it slots in the note's control row (`OntologyNotePane`): the subtitle after the type chip, tab-row and title actions after the view switcher.
- A note page showing a framed view starts with the right pane closed, so the view has the width it was designed for (`setPaneViewPage` in `shellPanes.ts`). Opening or closing the pane there is a separate remembered choice (`viewPaneOpen`) from the one for ordinary notes, so one click restores the Info pane on every such page.
- The view param `records` (note paths, one per line) limits a type's native Table to those rows for one visit: the Table adds a `path in` filter to its query and never to its remembered state, shows **Show all**, and Back returns to it. The type Briefing's "Open these N in Table" uses it.
- After a browser Back or Forward, a framed single view returns to its scroll position. The host remembers each view's offset per workspace URL from the frame's scroll events (frames are same-origin) and scrolls a new frame there as its content grows, until a person scrolls, types, or points.
- Full window ([[kb-abstraction-layer-and-vault-views#^SPEC-0145-US11|SPEC-0145 US11]]) is `full=1` on the Notes URL. It is stored as a param of the tab's view, so it stays with that tab, survives a reload, and Back reopens it. The top bar shows the toggle beside **Select for chat** only while the active tab shows a custom view or experience page, so neither floats over the view; in Desktop the page reports both (`fullWindow`, `pick`) and the native toolbar draws them, sending `full-window` and `pick` commands back. In full window the shell hides the top bar, sidebar, tab row, right pane, chat drawer, and the active tab's header chrome. Notices stay above the view, and the exit control floats below them. Esc exits unless it was typed in a field or the view called `preventDefault` on it. The sidebar, chat, pane, and search shortcuts, and Desktop's native sidebar, pane, and chat commands, exit full window first. Only the frame on screen may set the state (`rhizome:set-full-window`); a sidebar panel or hidden page cannot. The host posts the state to every view frame (`rhizome:full-window`). In the normal window a custom view fills its pane, and built-in views keep their width cap.

- Typed node and relation reads use request-scoped `noderead` services. GraphQL uses the shared application query engine and recipe registry. Use bounded count and summary reads. Collection headers and configured field metadata request `?notes=none` through `useOntologyTypeMetadataQuery`. Overview needs full notes for statistics. Both staged query keys share the `queryKeys.ontology.type` invalidation prefix.
- Ontology summary HTTP reads (`/api/v1/ontology/summary`, `/api/v1/ontology/types`, and `/api/v1/display-groups`) reuse current summaries through the shared `readCache` (`ontology_summary_read_cache.go`) keyed on `IndexGeneration`, full `schemaHash`, and the active store handle, after checking `IndexReady()` and aligned metadata/schema readiness (`Store.OntologySummarySnapshotReady`). Rebuilding, error, schema-less, query-schema-failed, write-open, or unaligned/unstable responses bypass the cache and are never stored.
- Readiness follows the selected provider and complete publication proof. Raw-only exact reads may use their admitted immutable provider-current fact bundle. Broad, fragmented, workspace, relation, and semantic reads wait for their required publication. Old ready flags alone do not certify current data.
- Server construction validates and retains the explicit metadata runtime. Every read scope receives that runtime so root capabilities follow the provider, including non-Markdown formats. Missing dependencies produce structured errors or retryable readiness responses.
- The legacy node snapshot cache parses Markdown. Registered non-Markdown sources bypass it through the provider-aware read scope, including workspaces returned by a metadata commit; their format, title, and source revision must agree.
- Live operations consume one runtime snapshot containing its matching vault definition and configuration. Runtime-free paths assemble an explicit snapshot. Read fallbacks use existing read-only stores and never create, migrate, repair, or rebuild an index.
- File and rendered-content routes admit only resolved paths within the resolved vault root. Ignore policy applies to both an authored symlink path and its target. The file view names that target as `resolvedPath` only when a symlink is on the way, not when a case-insensitive filesystem corrects the request's case, so a caller that refuses aliases can tell. Validate the application host before dispatch; isolated HTML viewing retains its separate origin and nonce contract.
- Custom view files, stamps, and checks are read through the `os.Root` of the one views folder that holds the definition, after that folder resolves inside the vault. Flat views use `/views/_files|_stamp|_check/` and bare folder keys; module views ([[rhizome-modules|SPEC-0130]]) use `/views/_module/<module>/_files|_stamp|_check/` and the folder key `/module/<module>/<folder>`, so no module route or key can reach or collide with a flat folder, including one named `modules`. The `views.changed` poller stamps every views folder.
- The file view returns reference definitions in `linkDefinitions`. The document renderer can look up a reference-style link there by its authored URL. The `links` array stays limited to link occurrences.
- File and directory reads at `/api/v1/files/view` and `/api/v1/files/tree` return 404 for missing paths, including missing parent directories. Refused and invalid paths return 400.
- Repository and module views run only in a trusted checkout. Their code is served same-origin and can call the whole API, so the shell and the `_files`, `_stamp`, and `_check` routes first check the vault folder with `repositorytrust.Store.Trusted` (`Config.RepositoryTrusted`; nil means the person's store), the same rule module actions and tasks use. Untrusted, the shell answers 403 with a page asking the person to run `rzm trust`, and the file routes answer 403 with the reason. Bundled views (`/views/_bundled/`) and the kit always run.
- Immediate view edits use `POST /api/v1/edits` to commit one batch through the same edit-session checks as Save. The server releases the transient session on completion. Workspace writers stage the batch in the open session. If the source journal needs recovery to confirm the outcome, both commit endpoints return HTTP 503 with `EDIT_RECOVERY_REQUIRED`.
- Source edits go through the shared edit-session and source-transaction owners under a real vault lease. Preview, rebase, commit, recovery, and idempotency receipts preserve conflict outcomes and later external edits. Browser backups are recovery input, not write authority. Every operation that enters a session, whether created, staged, or restored from a client snapshot, passes source-ownership admission on its host before projection, source witnesses, or Markdown-only validation, so an owned host (including a YAML or JSON record) is refused with its owner's reason whatever the request shape; the edit session rechecks at staging and commit.
- Event streams are invalidation signals. Preserve subscribed refs while tracking canonical relocated identity, advance each subscription's version before announcing it so a concurrent watch event cannot repeat the same update, and refresh affected panes and collection data after commits. Provider selection governs eligible events; filename assumptions do not exclude supported formats. Content/graph `IndexGeneration` (`epoch.writes.schema.views.config`) is decoupled from `ValidationGeneration` (`<valSeq>-<stateRevision>`, exposed via `Rhizome-Validation-Generation`, `extensions.validationGeneration`, `/api/v1/status`, and `GlobalEvent.ValidationGeneration`); pure embedding derived-work acknowledgements do not emit `index.changed`, and browser/kit `validate.changed` / `validation.invalidated` events refresh only validation-class or `validationGeneration`-stamped queries.
- Module actions ([[module-actions|SPEC-0131]]) are `GET /api/v1/actions` and `POST /api/v1/actions/{module}/{name}`, served by `pkg/app/actions` with `Config.Actions` (nil means `actions.New` on the vault, which checks the person's repository trust). A run that starts always answers 200 with its envelope, including `refused` and `error`; only an unknown action (404) or input that does not match the declaration (400) answers otherwise, and neither starts a process. POST passes the global mutation-origin guard like every other write.
- Task routes retain the selected checkout separately from repository identity. `POST /api/tasks/tests/{task}` accepts a discovered task ID, never a caller-supplied path, applies trust and busy checks, and launches the existing detached CLI with a retained failure record. Local definitions supplement primary-ref scheduled definitions; mode changes require a primary-ref task. `GET /api/tasks/runs` lists all runs newest-first when `task` is omitted. `POST /api/tasks/default-land` updates `.rhizome/config.yml`'s `tasks.defaultLand` (`pr`, `in-place`, or empty) without touching task definitions or push permissions. `GET` and `POST /api/tasks/chat/{task}` resolve or create one private root chat bound via `scheduled_task_id` (excluded from `/api/agent/sessions` so task chats do not displace regular chats); `POST /api/agent/sessions/{id}/messages` hydrates any `taskRunRef` server-side from authoritative run or definition state rather than trusting client evidence.
- Browser primary navigation exposes **Notes** and **Agents** buttons with a **More** specialist tools menu (`Ontology`, `Explorer`, `GraphQL`, `Tasks`) in both Web and Desktop. Sidebar chat maintains ordered tabs with per-tab drafts and citations, upserts newly created ordinary sessions into the Agents rail cache, and shares selection and return continuity with Agents.
- Browser diagnostics batches (`POST /api/v1/diagnostics/client`) pass the global host and origin checks, are size-bounded and strictly validated, and become one `web.client` event each. Without a recorder or with persistence disabled they are accepted and discarded.
- A missing static document requested with GET and an HTML Accept header returns a standalone 404 page with a link to Notes. With diagnostics enabled, its request ID matches the HTTP completion event. Log these misses and browser batches containing render failures at error level. Keep stacks and file paths out of reports and diagnostics.
- Browser controllers whose state can race keep that state in a pure machine module, `<name>Machine.ts`, exporting `State`, `Event`, `Command`, `initialState` and `step(state, event) → [state, commands]`. The React component or hook is the runner: it holds the one current state, turns DOM, network and timer callbacks into events, and executes commands; timers, abort controllers and promise resolvers are its only refs. Each machine has a zero-DOM test that walks its reachable states and checks the rules of its TLA+ model in [[docs/efforts/2026-12-06-09-32-web-controller-state-machines|EFF-2026-12-06-09-32]]. The vault invalidation bridge treats the first stream open as page load only when no stream error came before it.
- Server-owned handles and subscriptions have one cleanup owner. Cancellation reaches reads and background work. A failed construction releases only resources that construction acquired.

- Agent chat lists root sessions. The tree route returns a snapshot and the cursor for its root event stream. Ancestor streams carry durable subagent summaries and request changes. Each delegated transcript carries its own text and tool events. The session bridge uses a process token and accepts requests over loopback. The request response route uses the request's owning session even when the card is shown at the root. See [[agent-subagents|SPEC-0142]].

## Must-dos when changing this subsystem

Exercise public HTTP routes with real fixture stores and configured providers. For editing or event changes, cover source bytes, readiness, canonical refs, receipts, and refresh behavior. Run the browser checks for the affected user flow and the repository's web end-to-end gate before delivery.

## Review checklist — problems to catch

- Direct catalog or file reads duplicating `noderead` hydration and overlay semantics.
- Writable fallback constructors on query routes, mixed configuration snapshots, or hidden provider initialization.
- Partial publication accepted as complete readiness, or stale source rows admitted by schema flags.
- Lost cancellation, leaked handles/subscriptions, or cleanup of borrowed resources.
- Web-only mutation logic, unbounded response bodies, or failure to refresh canonical node identity after source changes.

## Key files

- `pkg/app/graphpresentation/` for shared graph DTOs and pure transforms.
- `web/src/lib/noteTarget.ts`, `appearanceSettings.ts`, and `web/themeBootstrap.ts` for shared browser target and prepaint policy.

- `pkg/app/web/server.go` and `handlers.go` for composition and HTTP adapters.
- `pkg/app/web/public_api.go`, `ontology.go`, `ontology_summary_read_cache.go`, and `node_workspace.go` for shared query, summary cache, and node reads.
- `pkg/app/web/ontology_sessions.go`, `ontology_commit_receipt.go`, and `node_events.go` for edit and refresh boundaries.
- `web/src/query/vaultInvalidationMachine.ts` and `VaultInvalidationBridge.tsx` for SSE-driven query invalidation.
- `web/src/components/paneStackMachine.ts` and `usePaneStack.ts` for a note tab's pane stack, URL following and read generations.
- `web/src/components/noteTabsMachine.ts` (with `noteTabList.ts`) and `useNoteTabs.ts` for the note tab strip, its address, and restoring stored tabs when the vault name arrives.
- `pkg/app/web/CONTEXT.md` for detailed route, origin, readiness, and browser contracts.

## Related docs

[[noderead]], [[graphql-query]], [[views]], [[ontology]], [[vault-runtime]], and [[stores]].

The global capability list includes the existing `view_preferences.changed` event. Go event values come from `pkg/app/runtime/global_events.go`; the browser and kit share the preference-event constant in `web/src/query/vaultEvents.ts`. Global and node invalidation handlers share only their JSON/SSE transport loop: global events keep named frames, node events keep unnamed frames, and subscriptions, admission and runtime holds remain in each handler.
