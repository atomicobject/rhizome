# Changelog

## [Unreleased]

- Sandboxed HTML notes now include their own validated grant origin in `connect-src` so WebKit can fetch adjacent vault resources over local HTTP without weakening `sandbox allow-scripts`, opaque-origin isolation, or per-grant boundaries.
- Rapid follow-up edits to distinct fields on the same embedded view row no longer fail with `This note changed. Please reload it and try again.` when an earlier `rowRevision`-witnessed field append advances the server's preview before the view refreshes; live edit sessions retain bounded, exact verified intermediate preview witnesses scoped to that unchanged row and revalidate disk origin, span pairing, and target field state while still rejecting sibling, reordered, overwritten, or stale-disk addresses.
- GraphQL `nodes(refs:)` batches now report item-level `error.code` `"ambiguous_ref"` when a ref matches multiple notes or identifiers (keeping `ref` and `node` null without guessing or leaking candidate paths), while missing or failed refs continue to report `"unresolved_ref"` and the root preserves its aggregate `"unresolved_ref"` warning.
- Markdown search now coalesces and deduplicates lexical `doc_section` hits with their matching ontology-backed heading hits before ranking limits and across facets, preserving the strongest score and catalog/typed metadata so another real destination fits while keeping same-label headings at different byte locations and typed records distinct.
- Desktop and web ranked search (`/api/v1/search`) now projects HTML note display snippets from the HTML provider's visible search regions instead of raw markup, excluding `<head>`, scripts, styles, templates, `hidden`/`aria-hidden` elements, comments, and `rhizome-metadata` JSON, skipping leading title repeats, bounding output on valid UTF-8 boundaries with an ellipsis when cut mid-sentence, and marking `snippetStatus: "unavailable"` when no displayable body exists while preserving authored HTML source and MCP full-body content.
- First-page ranked searches (without a continuation token) whose index generation changes mid-flight now return `ErrIndexChanged` (and HTTP 409 `INDEX_CHANGED` on `/api/v1/search`) instead of falsely reporting a stale continuation (`CONTINUATION_STALE`), keeping first-page snapshot verification and true continuation guards intact while giving the web search workspace clear state feedback and a manual `Refresh search` recovery action without extra retries or provider calls.
- Ranked search now retains distinguishing single digits alongside meaningful words (such as `plain text 7`, `Phase 2`, and `Sprint 7`) in SQLite FTS5 queries and `queryframe` concept/specificity scoring without matching digits inside longer numbers or relaxing single-letter noise, stopwords, or bare-number queries.
- Ranked search now gives same-path code results stable, source-based identities (using persisted `anchorID` or code metadata when `anchorID` is absent) so selecting, navigating, refreshing, or opening the second of multiple matches on one file opens its own line instead of the first, while preserving unambiguous legacy `path#fqn` and `path#` deep links.
- Typed `text:` queries that warn with `source_unavailable` now report `status: "unknown_candidate_bound"` and `hasMore: null` in `extensions.typedRoots` unless lookahead already proved `status: "capped"`, preventing falsely `complete` empty or partial results while indexing is in flight.
- Code search now deduplicates hits that resolve to the same code anchor (such as a lexical module hit and a rolled-up vector module hit) by canonical anchor identity instead of FQN alone, preventing duplicate module rows from crowding out other results while keeping distinct symbols, owners, and doc-only file citations separate.
- GraphQL and view sorts on typed fields now treat YAML `null` values, non-scalar containers (mappings and empty arrays), and blank Markdown presence rows as missing (`NULLS LAST`) across both indexed SQL and residual/overlay paths, while preserving explicit empty strings (`""`) on structured `RECORD` fields. Previously, `null` and malformed nested mappings could sort as `""` ahead of real values in ascending order even though GraphQL reported `null` (and `exists` excluded nulls and Markdown blanks).
- Note hydration and GraphQL `node`, `note`, `nodes`, and `resolve` queries no longer fall back to raw frontmatter `type:` when an ontology schema is loaded and `ontology_note_types` has no row, so unknown or selector-mismatched declarations stay `UntypedNote` with empty `resolvedType` and null `ref.typeName` while keeping raw `frontmatter.type` and `assessment.declaredType` intact and letting narrow `resolve` and `nodes` reads skip note-property queries.
- AO Knowledge drift views (`ao-kb.review` and `ao-kb.attention`) now gate model-dependent group actions (`Write all back`, `Add all the dates`, `Fix them all`) until product-model bindings and model index reads complete, report model-bindings read errors with Retry, and keep independent actions and knowledge-only vaults usable.
- Code search results for docless modules now select a renderable outline, excerpt, or full body instead of an empty signature plan, fall back across renderable code plans when a selected plan yields no signal, and skip boilerplate headers (such as `<?php`, `use`, `namespace`, shebangs, and standalone braces) when building code previews.
- Ranked search tabs now reject root-only folder filters (`/` or repeated slashes) instead of sending an invalid `folder=/` request to `/api/v1/search`, preserving the active folder filter while keeping root and untyped folder listings working.
- Clearing a list field with `values: []` through `/api/v1/edits` or `/api/v1/edit-sessions` now writes an empty list (`[]`) instead of `[""]`, keeps explicit empty lists across session serialization and restart, rejects scalar or `null` list payloads, and distinguishes `[]`, `[""]`, `""`, `null`, and unset in field-change witnesses.
- Staging multiple ID-less edits of the same kind in one batch (such as two frontmatter updates or two added embedded items on one collection) now keeps every edit in order instead of dropping earlier ones before the session is created or saved.
- The editor keeps pending changes visible after a failed restore. If a Save reply is lost, retrying confirms the earlier Save and leaves newer edits ready to save.
- Typed `text:` queries now also warn with `source_unavailable` during full-discovery and non-in-place note or record saves when lexical or ontology rows are temporarily retired before ontology publication finishes, preventing a falsely complete empty result.

- `rzm validate` checks just the notes you name, and tells you more about what it leaves out:
  - `rzm validate docs/a.md` runs the default checks and reports only that note, then says how many issues are elsewhere. It takes several notes or folders, also after a check, as in `rzm validate broken-links docs/`. `rzm agent validate`, `validate fix` and code mode's `validate` accept paths too. The exit code follows the named notes, and a path that does not exist, or a path or scope option that is empty, is an error. A repair that could also change a note you did not name is reported instead of applied.
  - A list that is cut short says so, for example `Showing 20 of 26 issues; --max-issues 0 lists all`, and the JSON marks the check `truncated`. `--max-issues 0` now lists every issue. Before, it listed 20.
  - `--scope-note` limits every check. Before, all but `fragile-external` ignored it.
  - `rzm validate --json` prints the same JSON as `rzm agent validate`.
  - Text output shows the notes a check adds, such as links to notes that never existed. Before, only the JSON had them.
- A linked Git worktree uses the current user set in the main checkout, so approvals and "my action items" have a name there. A user set in the worktree wins. `rzm agent current-user show` and `validate` name the file the value came from in `source`.
- Compounding's rule lookup (`lookup.mjs --task`) no longer says that no shard matches when the search behind it failed, as it did in a new worktree without an index. It gives the reason in one line and ranks the shards by the words they share with the task. With five shards or fewer it lists them all without searching. In a repository without shards it says so.
- When you ask an agent to close an effort, it shows the edits and applies them without asking again. It still stops for an unresolved drift finding, an item to carry forward, a material deviation, or an owed check without an assignee.
- `rzm agentic-engineering effort-close` names each frozen story it leaves unsettled, with its status, in the preview and after applying. It also names frozen stories that no spec has.
- The agentic-engineering actions accept comma-separated IDs for `--stories`, `--specs`, `--satisfy` and `--pull-requests`. A comma in an existing spec path or a link label stays part of the name.
- `rzm agentic-engineering status` counts owed checks when one of them has no assignee. Before, one incomplete item made it report that no owed checks were read and that the action-items add-on might be off.
- `rzm agentic-engineering drift --effort` reads the effort and its stories from their files when the index is not ready, and says that the graph was not read. Before, it said that the effort does not exist.
- The Knowledge Base starter tells agents and people more, with less to read:
  - `node .rhizome/modules/kb/scripts/kb-graph.mjs schema` prints every record kind with its fields, links, allowed values, and an example, from the tables that writes are checked against.
  - Every Knowledge Base script answers `--help` with its commands. Before, most of them stopped with an error.
  - `verify-quotes.mjs --strict` fails when a quote's source is missing or its line does not exist, and names each one. Before, it counted them and passed. A locator it cannot read, such as a timestamp, still does not fail.
  - `verify-quotes.mjs`, `areas.mjs verify`, and `neighborhoods.mjs verify` take `--baseline <file>`, an earlier report of the same command. Only failures that report does not have count, so problems you already knew about can stay.
  - Client-facing Areas and Neighborhoods leave out claims marked `internal`, `confidential`, `restricted` or `private`, in any case, as every other client read does. Before, they left out only `team-only` and `leadership`. An Area, summary or finding that links to such a claim is withheld until the next refresh. A Neighborhood summary written before this version can still draw on one it does not cite, so refresh those summaries if you use these labels.
  - When meaning search is off, `survey.js` finds records that share the most words with your phrases, and says that results are by words only. Before, it needed every word of a phrase in one record and showed the search engine's error.
  - `follow-ups.js` lists open commitments as overdue, upcoming, and undated.
  - The skill's `inquire.md` is a quarter shorter, so an agent can read it in one call. Rare recipes moved to `inquire-recipes.md`.
- `rzm status` shows in five lines whether setup is up to date, what changed since the last index, whether semantic search works and why not, and whether the runtime is up. It only reads. `rzm doctor` and `rzm health` do the same.
- When a command fails after parsing its arguments, the CLI shows the error once and leaves out the list of flags.
- `rzm index` finishes notes, links and code when the embedding key or provider is missing. It warns once that embeddings are pending and why, and the next run with a provider adds them. Before, it stopped.
- `rzm search` searches by text, with a warning, when there are no embeddings or the provider is missing. When search was turned on after the last index, it and `rzm status` say to run `rzm index --rebuild`, which adds the embeddings. In a checkout without an index it says to run `rzm index`. Before, it stopped with a metadata mismatch.
- Without a terminal, `rzm index` prints its start, warnings and result instead of a line for every step.
- When an index was written by a newer Rhizome, the message says so and names `rzm update`. It no longer suggests a rebuild, which would replace the newer index.
- When a repository is not trusted, the message says that only a person may run `rzm trust`, in their own terminal.
- A scheduled task's prompt says how large its note for the next run is, what size to aim for, and when and how the previous run ended.
- Queries that agents write on the first try now work or say what to change:
  - In code mode, `rzm.graphql` and `rzm.query` are other names for `rzm.ontologyQuery`, and all accept a plain query string. An unknown method's error names the closest real ones.
  - `rzm ontology query` and `rzm agent ontology-query` accept the query as an argument, and `rzm graphql`, or `rzm query`, runs the same command. `rzm ontology query` prints a failed query or bad input as JSON on stdout and exits 1, so a pipe shows the reason.
  - A code-mode query that fails before it runs returns `{data: null, errors: [...]}` as its payload. Before, the payload was empty.
  - A shared interface's rows expose `title`, `path` and `ref`, and notes expose `notePath` as well as `path`. A field your schema declares with one of these names keeps its meaning.
  - `filters` and `sort` accept one object without brackets. Before, `filters: {...}` was ignored and returned every record. `op: in` also reads its list from `value`. An unknown filter field's error lists the fields that exist, and an error about an argument or input object names what it takes. The examples in the schema map now show a filter.
  - `__typename` works on every object, and `__type` and `__schema` work beside other roots.
  - In a vault without embeddings, a `semantic:` root returns an error for that root only. Before, the whole query failed.
  - Without an embedding provider, the `semantic_query` tool and `rzm.semanticQuery` search by text and add a `semantic_unavailable` warning. Before, they stopped with an error. `rzm.semanticQuery` also accepts one string or `{query: "..."}`.
  - A query can ask for a field by the key its notes store it under, such as `sourceDate` for `recordedDate`, unless two fields share that key. Enum values match in any case, so `ASC` means `asc`.
- When `rzm agent code execute` runs out of time, the error names the calls that finished and the ones still waiting. A longer `--timeout` now also applies to a single slow call, up to 5 minutes. Redirecting the output to a file writes the whole result there instead of a summary.
- The `rhizome` skill's code mode guide is half as long, so agents can read it in one step. Rarely needed parts moved to `code-mode-details.md`.
- In Problems, **Save fixes** stays available after you review a repair or reload the page, as long as the review is current and you have confirmed any required choices.
- Chat now treats Codex as ready without prompting you to sign in when your configured provider requires no OpenAI login.
- Rhizome rejects a Codex session when the handshake omits or garbles the Codex version. Previously, the operating system version could enable features the client did not support.
- Rhizome keeps links from C# comments to notes when you also configure PHP or another language. It now respects `code.csharp.scan` and `code.csharp.ignore`. If `csharp` is your only language block, Rhizome now looks for note links only in C# files by default, both when indexing and when updating links. Add other file patterns to `code.scan` to keep their links in scope.
- In desktop Chat, **Check again** finds agents installed in a new login PATH directory or missed when the login shell failed at startup. You no longer need to restart the app.
- The AO Knowledge index check now treats `#` in a filename such as `fees#2026.md` as part of the name. Previously it looked for a fragment and reported the note as missing.
- `rzm validate fix` reports a conflict if adding a missing section would pull existing list items or deeper headings into it. Previously those items could disappear from their original field and make the new section look complete.
- `rzm agent semantic-query` omits `parentNodeID` for whole-note matches. A match could previously list the note itself or one of its sections as its parent.
- When two searches in the same runtime ask the same embedding provider about identical text at the same time, Rhizome sends the text once. Canceling one search leaves the other running.
- App and agent searches no longer return results that match only an internal index ID or type. For example, searching for `anchor` could return unrelated functions.
- The legacy assessment tracker now finds open assumptions on every page by reading the tag on each checkbox line. Previously it looked in the display title, which omits tags.
- `rzm validate` and the app's issue list report a number without quotes in a text or ID field when reading it changes how it is written. `version: 1.10` reads as `1.1`, `serial: 007` as `7`. Put the value in quotes, as in `version: "1.10"`, to keep it. A vault with such a value now fails `rzm validate` until it is fixed. The first start after this update rewrites the ontology index once; no text is sent to the embedding provider again.
- `rzm agent next-id` reports an unknown type, unsupported identifier, or invalid path before it builds or refreshes the index. Valid requests still check the latest identifiers.
- `rzm validate ontology` now reports missing or wrong-type targets in embedded link fields, including assignees on open and completed action items. Existing ontology indexes refresh once on upgrade.
- When a typed text search finds a note whose fields are unavailable during a save, GraphQL now warns and the Knowledge inquiry marks the result incomplete. Other matches stay visible. Retry after indexing finishes.
- If the server refuses to discard one change, the edit bar and the browser backup now keep all the edits that Save will write.
- GraphQL `groupCounts` treats a link to the wrong type as missing. For example, a task assigned to a project instead of a person no longer counts toward a required assignee group.
- GraphQL `exists` filters on note link fields now check authored link values consistently across indexed and selector-filtered queries, so notes with unresolved or multiple targets are no longer dropped by `find` or `path`.
- Edit sessions now save each list value as a separate inline property. Commas within a value stay intact, and clearing a list removes its properties. Existing ontology indexes refresh once on upgrade.
- GraphQL `linked` now includes notes named in declared link fields, including plain note paths. `backlinked` follows the same links in reverse, and `connected` lists each note once across both directions. Results now follow path order, so the first page can change.
- GraphQL `Section.children` now returns the same child headings whether you query an embedded Markdown section directly or through its note.
- GraphQL now keeps leading and trailing spaces in YAML and JSON record strings and list items. Adding `content` or `workspace` to a query also keeps cross-file references that matched a name with surrounding spaces. Existing ontology indexes refresh once on upgrade.
- GraphQL filters on nested frontmatter fields (`@field(path: ...)`) no longer match malformed mappings, mixed lists, or blank values as if they were empty text. Previously, indexed reads could return those notes for range and empty-string filters while returning `null` for the field itself.
- A GraphQL query now uses one validation run for all scopes and record issue counts, even if a new run finishes while the query is running.
- Confirmed broken-link repairs now edit only the reviewed wikilink occurrences and escape display-preserving aliases (`\|`) inside Markdown tables and callout tables so rows stay intact and escaped aliases re-validate cleanly. Existing note metadata indexes refresh once on upgrade.
- Relationship suggestions in tables now use title order across all eligible notes. Searching by label, path, or wiki link can find matches beyond the first 200 files, and the API reports when more matches exist.
- The index takes about a quarter less disk space, because two tables no longer give every note a page of its own that is mostly empty. An index of 5,000 notes shrinks from 151 MB to 110 MB. Existing indexes are converted once, the first time this version opens them. Nothing is sent to an embedding provider again.
- The desktop editor keeps your draft if a validation repair is updating the same note. Save again after the repair finishes.
- A first `rzm index`, and one after a large change, reads and prepares several notes at once where it took them one by one. In a vault of 5,000 notes a first index takes about 3.6 s instead of 4.0 s.
- `rzm index` does less repeated work after a small edit: it no longer resolves the folders of a note before each time it opens it, and it sorts the link graph once instead of twice. In a vault of 5,000 notes this saves about 0.08 s per run.
- `rzm index` no longer reads the whole database after every run to look for damage and refresh query statistics. It does so once a day, after a large change, after a restart of the machine, and after an indexing process died. In a vault of 5,000 notes this saves about 0.2 s per run and 100 MB of peak memory.
- `rzm index` is faster after a small edit. It no longer works out where the same folder really is once for every note in it. In a vault of 5,000 notes, indexing one edited note takes about 1.1 s instead of 1.5 s.
- One odd line no longer hides other records:
  - Items or sections that repeat a block ID, as a copied line does, are all listed. Before, only the last item appeared. A link to the ID opens the first section that has it, or else the first item, and making a link to a copy gives the copy its own ID. While IDs repeat, an edit to one of those items, or inside it, is refused if the note changed in the meantime, so it cannot land on the wrong one.
  - Queries and views read list items with the same text, and empty items, one by one. Before, they failed with "ambiguous source span identity". Editing one of several identical items is still refused, because Rhizome cannot tell which one you mean.
  - An impossible date in a YAML file, such as `2026-02-30`, empties only that field and is reported as a validation issue. Before, every row of the file disappeared.
  - Asking the app's server for a file that does not parse answers at once. Before, the request waited a minute and failed.
- A typed field now shows, sorts and filters by one value in three cases that disagreed. A declared `title` filters, sorts and groups by the title you see, also when it comes from the note's heading. A number field named `score` shows its value instead of nothing. A link field written as a Markdown link, such as `who:: [Ada](ada.md)`, now reaches its note, in the body and in frontmatter. Existing indexes update once on upgrade, without sending text to the embedding provider again. A view also keeps a note's typed links when the note has a nested field, such as one read from `meta.title`. Before, those links stopped opening their record.
- Four more kinds of note no longer stop the whole vault from indexing:
  - A note with items directly under its title whose IDs come from the note's, such as `## Step one`. Those items now get their IDs, as deeper ones do. When neither the item nor the note has an ID, `rzm validate` reports the missing one.
  - A note with a typed section that lacks a required field. `rzm validate` reports the field.
  - A note where a nested item repeats the block ID of the item above it.
  - A note with a typed heading named like `## Item 1`.

  An ID that comes from the note's now also works when the note's ID uses another accepted property name, and never repeats one already written in the note. The first start after this update rewrites the ontology index once.

- Sorting a query by a type's own `updatedAt` field uses the value in the note, not the time its file last changed. Before, lists of the newest changes in an AO Knowledge vault came out in path order when a clone or copy gave every file the same time. A declared field that differs from `path` or `notePath` only in letter case, such as `Path`, now also sorts and filters by its own value.
- `rzm note properties set`, `delete`, and `rename` now stop before editing if a selected path loses leading spaces or names a non-Markdown file. Previously, selecting ` Inbox/a.md` could edit `Inbox/a.md`, and selecting `a.html` could edit `a.html.md`. Property and tag edits also stop if a symlink changes targets during an edit.
- Saving a property of an HTML note no longer overwrites a newer value. When the note's type came from its path or a `matches` rule, Rhizome skipped the check for a change made since the page loaded. It now reports the conflict, as it does for other notes. The edits API also checks an expected value sent with a plain `value` or `values`, which it ignored before.
- **Make linkable** asks you to reload when a list item’s source has changed. Previously, it could give a different item the block ID intended for the one you opened.
- Adding a block ID to a list item in a note with Windows line endings keeps the line ending whole. Before, the ID landed between the carriage return and the line feed.
- When one save changes the same property more than once, the last change wins. Before, setting a list and then removing it could keep the list, and HTML notes refused some repeated changes.
- Setting a new field on a story or other section that has subsections writes it above the first subsection. Before, it went to the end of the last subsection, so the edit seemed to save but the story still had no value. Adding a missing `id::` line, also with `rzm graph file-context --ensure-link-targets apply`, had the same fault and named the subsection instead. Notes already saved that way are not repaired: move the line above the subsection by hand.
- A field in brackets, such as `(priority:: low)` or `[priority:: low]`, now reads as `low`. Before, it read as `low)`, and the closing bracket was lost when you edited the field. With two such fields on one line, editing one damaged both. Editing keeps the brackets, and clearing the field removes them. A new value that would end its field early, or change another field on the line, is refused. Existing indexes correct their stored values once on upgrade, without sending unchanged text to an embedding provider. Notes that already lost a bracket are not repaired.
- When a file or folder cannot be read, the error names its path in the vault instead of its full path on disk.
- The notes listed for a code file keep the same order each time you open it.
- Opening a local graph by note reference now shows the same center and links as opening it by path. A duplicate center could displace a linked note under a node limit. In notes-only mode, the center ID could point to a missing node.
- Note previews leave out nested frontmatter values, as the note pane does. Before, they showed raw text such as `map[name:Ann]`. A date without a time in an untyped note now shows as a date.
- Hovering a link to a root note, such as `CONTEXT.md`, shows its preview even when another folder has a note with the same file name. A link by bare name, such as `[[CONTEXT]]`, still has no preview while two notes match.
- Links from code comments to notes report the right line after a multi-line string. Before, an escaped line break or a quoted value spanning lines shifted every later link in the file upwards, so opening one landed on the wrong line. Python files with Windows line endings also keep a comment that follows such a string. Existing indexes correct their stored lines once on upgrade, without sending text to an embedding provider.
- Queries return every field they ask for inside `ref`, `locator`, and other built-in objects. Before, an aliased field such as `structuralFingerprint: structural` was missing with no error, so custom views that selected it lost their check for conflicting edits when saving. Repeating a field, or asking for it in two fragments, now combines the requested fields instead of dropping some.
- `rzm note move` and `rzm note rename` keep Markdown links working. Links such as `[x](../a/Old.md)`, and the moved note's own relative links, now follow the move. A new name with a space is written as `New%20Name.md`; before, it left text that was no longer a link. A link to a different note with the same file name is left alone.
- `rzm note move` and `rzm note rename` stop before changing anything when a link would no longer reach its note, because two notes would share a name or the link cannot hold the new name. The message lists each link. To move anyway, pass `--update-backlinks=false` to `move` or `--no-backlinks` to `rename`.
- `rzm note rename` uses the vault that contains the current folder, like `rzm note move`. Before, it asked for a vault name.
- Typed queries and grouped counts warn when a note's frontmatter does not parse and its records could be missing from the result. The `malformed_source` warning names the notes. Before, a filtered query left them out and still reported a complete read.
- Query and view range filters (`gt`, `gte`, `lt`, `lte`) on number, date, timestamp, and true/false fields now report an error when the bound is not a valid value, such as `next week`, `2025-02-30`, or `lots`. Previously they compared it as text and could return every record. A date alone, such as `2026-03-20`, filters a timestamp field from midnight UTC.
- A type page and its authoring guide load when a section type contains itself, directly or through another section type. Before, the page never loaded and memory kept growing. The guide now expands a repeated section type once.
- `rzm index --rebuild` keeps the embeddings you already paid for, so unchanged text is no longer sent to the provider again. It prints how many it kept, and still works when the old index is damaged or unreadable. An index it could not open, for example because of its permissions, is renamed and not deleted. Add `--discard-embeddings` to pay for every embedding again. Recovering an index from an old version of Rhizome keeps them too. The first index run now always records which model made the code embeddings, which a rebuild needs to keep them.
- A type's note list shows each field issue once instead of twice.
- Opening a worktree in a second desktop installation with a different build leaves the first app's runtime running. To switch, finish your work there. In the second app, choose **Restart Rhizome** from the repository menu, then **Try again**.
- Rhizome Desktop on Linux adds a system tray icon that keeps scheduled tasks running in the background when you close windows or press Quit, with **Quit Completely**, **Launch at login**, and **System tray** settings matching macOS. Its application menu also drops the macOS-style app submenu in favor of standard Linux **File**, **Edit**, **View**, **Go**, **Window**, and **Help** menus.
- Agents can find operations by topic, ask which links a vault allows and see which kinds of links a record actually has. Ordinary reads skip this exploration.
- Code mode can print repeated rows as a compact table. It also preserves important failures and write outcomes when a script returns only part of the result.
- `rzm agent list-properties --match`, and `listProperties` and `listTags` in agent code, return an empty list when the match selects no notes. Before, they reported on every note in the vault.
- `rzm agent list-tags` lists an indexed vault's tags. It had always returned an empty list.
- The `kb/kb-graph` action now waits for the full JSON request. It could report a usage error when a caller sent valid input in chunks.
- A module action that reports problems and fails, such as `rzm kb check`, now shows its findings on the command line, to agents, and to custom views. Before, it showed only `exit status 1`. The command still exits 1.
- `rzm agentic-engineering status` lists only what needs you once your current user is set. It never recognized the configured Person, so it listed everyone's decisions and owed checks. When the current user does not resolve to a Person, `status` says why and lists everything, and the Delivery page no longer filters by it. `rzm agent current-user show` help now says it does not look the Person up.
- Compounding's `lookup.mjs --task` skips `rzm search` when the repository has no context shards. Fresh repositories now return an empty result without a search error.
- One note no longer stops the whole vault from indexing. These notes used to: a list item with a field like `first id:: ^x`, a `#` line in a code block inside a list item, a block ID used twice in a note, a block ID on the line above `---`, and a blank property name. A list item now keeps the text and nested items after such a code block, and a tag or field inside the code block is no longer read as the item's own. The first start after this update reads every note again once.
- A code fence or stray backtick in a note's properties no longer hides the headings below it.
- A code block that opens on a list marker line, such as ``1. ```sh``, no longer hides the sections and items after it. The same goes for a line that starts with inline code in three backticks.
- Adding a field to a list item no longer writes it inside the item's code block when that block has a blank line or never closes. Renaming a heading, and rewriting an identifier in a validation fix, leave matching text inside a code block alone.
- An empty `.rhizome/config.yml`, or one with only comments, means all defaults. Before, every `rzm` command in that repository stopped with only `EOF`. An empty `.rhizome/source-ownership.yml` or current-user file now acts as a missing one. Changing a setting keeps the comments of a repository or user config that held only comments. An empty scheduled task, module action, module lifecycle file, or fenced query recipe says what it lacks.
- A query that asks for `content` or `locator` on a story or acceptance criterion keeps its derived ID, such as `SPEC-0001-US1`, when the note has no `id::` line. Before, the ID was missing and the query reported an error. A written ID such as `^SPEC-0001-US1` now also reads as `SPEC-0001-US1` in these queries, as it already did in others.
- `rzm agent node-link` and the `node_link` MCP tool report a link target as `unresolved` when no note has that path or name, and name the candidates when several notes fit. Before, they answered `linkable` with `exists: true`, so an agent could write a broken link. A name or alias that fits one note now returns that note's real path.
- `node_link` with `ensure=apply` adds the block ID a link needs when `rzm mcp serve` runs with `--read-write`. Before, it always failed with "requires an explicit live writer".
- Antigravity no longer queues a follow-up message if the request to send it was already cancelled. Previously, the turn could keep running while it waited for an answer to that message.
- `rzm note rename-heading` updates Markdown links such as `[x](Note.md#old-part)`, `Note.md#Old%20part`, and `#old-part`, along with reference definitions, nested links such as `[[Note#Parent#Old part]]`, and links through a note's alias. Before, it left them broken and said that no references remained. It now prints a line for each link it could not update. Headings written with closing hashes (`## Old part ##`) or underlined can be renamed.
- `ontology.queryPlan` now flags filters that typed execution refuses on concrete types (unknown fields, computed relations, malformed range bounds, and unsupported or unresolved link targets) with `projection_fallback` and the matching warning instead of reporting `indexed_with_residual`.

## [v0.62.0] - 2026-12-24

- Pages, query recipes, and views keep answering from the previous index while an ontology change rewrites it, including after a restart and while the schema file has an error. A query that needs something only the new schema has waits for the rewrite. Edits still need the current schema.
- Changing only the documentation in an ontology file (descriptions, `@guidance`, `@policy`, comments, or formatting) no longer rewrites the ontology index. Guides and field descriptions show the new wording at once. The first start after this update rewrites the ontology index once.
- A page, view, or note that has to wait for indexing shows what Rhizome is doing, how far along it is, and how long it has taken. It fills in by itself when the index is ready, and the rest of the window stays usable. When indexing fails, the page says so and offers Retry, with the error under Details. Indexing that no page waits for shows its progress in the toolbar's activity list.
- The Knowledge Base starter's `kb` skill answers open-ended questions such as briefings, comparisons, estimates, and what-ifs, not only lookups. Agents search from several angles at once, read the original words, and check a draft against the evidence, including its conditions, prohibitions, and exceptions, before answering. Open questions take longer and use more tokens than before.
- The Knowledge Base starter has three read scripts agents can run or combine: `survey.js` searches claims and assertions, `trace.js` follows one record's corrections and checks, and `passages.js` opens the original passages. They keep to the selected products and refuse a client audience.
- Knowledge Base ingest, curation, and the weekly Areas task create, split, merge, and re-parent Areas without asking, then report what changed. A person still decides an Area's `pin` and `products`, and an existing Area's `audience`. `areas.mjs structure` shows what needs a place, and `areas.mjs evolve` applies a checked batch of changes.
- Client Areas withhold and rewrite text that cites a claim that has become restricted. Their summaries and findings link to notes only with plain wikilinks.
- The Knowledge Base skill asks before changing a Concept when new evidence suggests a split or a merge. In a single-product team KB, it can check approved changes for lost claims, altered evidence, and summaries that need another look.
- When a client selects a product, Knowledge Base inquiry withholds linked records from other products even in verbose results. Citations to an unrestricted Source in scope can still appear when the Source itself did not match the query.
- The Knowledge Base starter's read scripts no longer lose the product list in `.kb/config/vault.md` when it holds a comment. Before, one product's reads could return another's records.
- Boards in the Knowledge Base's Explore scrolls like a page. A board fills the window's width and scrolls down, stays centred when the window is wider, and scrolls sideways only when you zoom in past the window. Resizing the window no longer leaves a column cut off at the edge.
- Ontology types can accept other frontmatter `type:` spellings with `@node(declaredTypes: ["raw-transcript"])`, so notes that follow another naming convention validate without being rewritten. The type's selectors must still match, and queries keep the GraphQL name. Earlier versions of Rhizome reject a schema that uses the argument.
- Keyword queries on typed Markdown notes find the title and opening prose before the first heading. Existing indexes refresh once on upgrade.
- Sending from a window that still shows the old agent, after another window chose a different one, no longer creates thousands of empty chats. The window switches to the chosen agent and sends the message once.
- The sidebar, right pane, and menu buttons no longer show their icons sideways while open.

## [v0.61.0] - 2026-12-22

- Every view has a new design: the list stays in place and the open record sits beside it. J, K, and the arrow keys move through the list, Enter opens the full record, and Escape returns. The record's pane can be resized, and becomes a page with a Back button in a narrow window.
- All notes opens on one list of what needs a look, where you left off, what changed, and every type and folder. Briefings start with the answer, and a group opens on its Briefing only when two or more of its types hold notes.
- Notes and the records inside them read as one page: each fact shows once, empty fields share a line, and metadata such as `assignee::` reads as words.
- Problems, Changes, and Search show the selected item beside the list. In Search, click to select and press Enter to open.
- Tables, cards, and boards share the design, long lists answer the keyboard about three times faster, and board columns follow a schema's `@view(order:)`. The right pane no longer has a Record tab.
- Tasks opens with what needs you, with runs, conversation, and settings as tabs. A new **All chats** page lists every chat with its last question and answer. Ontology lists types beside the map, and Explorer shows source with line numbers.
- The Agentic Engineering, Compounding, Action Items, Uncovered Requirements, Knowledge Base, and AO KB views are rebuilt. The knowledge bases compare two claims on one page and no longer have a pager or ⌘F into search. If you edited your installed copies, `rzm init` asks which version to keep.
- Custom views can use the same parts from `@rhizome/kit`, including `Ledger`, `Band`, `Row`, `Leaf`, `Ask`, `Mark`, `Panel`, and `useLedgerSelection`. `setViewParams` takes `{ replace: true }` to change a param without adding a step to Back.
- Much of Rhizome is faster, most of all on large vaults and repositories:
  - Search shows matches on your words right away and adds related results when they are ready. Changing a search's scope or filters answers faster, and a search without a network no longer pauses for about three seconds.
  - The first index of a large code repository is several times faster. Repositories with symlinked notes, or `CONTEXT.md` files outside the note folders, no longer redo most of their index on every start.
  - `rzm validate`, `rzm agent validate`, and validation fixes finish several times faster. Agent queries answer faster, especially when several run at once.
  - Marking a record done or reopening it updates the page as soon as you click. On macOS, saving waits for the drive once instead of at every step.
  - Explorer opens faster, Agentic Engineering's Home and Work lists settle sooner, and views that read many records respond faster. Reopening Rhizome from another device no longer downloads the app again.
- Heading and link edits on heavily linked notes appear about four times sooner, and several notes open in browser tabs no longer stop later tabs from loading.
- Agent chat is quieter and looks the same on the Agent page, in the side pane, and in Tasks. An agent's reasoning and tool calls fold into one line between its messages when it finishes, and open with a click. Skills, files, and quotes are chips in the message box and in sent messages. Token counts are gone.
- You can send a message while an agent works. Claude Code, Codex, and Antigravity read it during the turn when they can. Otherwise it waits and runs next.
- When a turn fails, the chat shows the reason as a reply with a Retry button.
- Rhizome Desktop has display zoom from 50% to 200%, with Ctrl/Cmd and `+`, `-`, or `0`, or from the View menu. On Linux, a touchpad pinch zooms canvases instead of the whole window, and Ctrl+scroll over other content no longer scrolls.
- `rzm init` no longer hides a team's rules from Claude Code: the `CLAUDE.md` it creates now includes `AGENTS.md`. Rerun `rzm init` to fix one an earlier version created; a `CLAUDE.md` you wrote is unchanged.
- `rzm init` no longer deletes text after a mention of an old Rhizome heading in `AGENTS.md` or `CLAUDE.md`.
- Agentic Engineering status no longer reads "Approval pending" as an approved plan, suggests work from an archived effort, calls a pull request ready while another effort in it is open, says checks pass when none were reported, or credits a pushed commit's checks to later local work.
- `rzm tasks start` applies a task's `deny` list in Claude Code, and refuses to start the task in Codex, which cannot enforce it.
- In GraphQL, the response no longer covers the Run button in a narrow window. Page titles no longer disappear when your system reduces motion.
- The Rhizome Cloud reader alpha, which is deployed separately, has the same lists and page header.
- Pages that read typed notes open sooner after Rhizome starts or a schema changes. Changing only a type's display names no longer makes the saved index unusable, the ontology updates before code is indexed, and a page that opens during the update waits for it instead of showing an error.
- A vault that already has an index no longer looks stuck on "Indexing" at launch until you reload the page.
- If a list item moves before you click **Mark done**, Rhizome asks you to retry when it can't identify the item safely. Previously, it could check a different item and report success.
- The skill list in a Codex chat no longer fails with "token too long".
- When a repository's configured development build is missing, Desktop offers its bundled Rhizome or a file picker.
- `rzm validate` no longer reports an unknown `ReferenceDoc` type in Rhizome's own guides when Action items, Compounding, or a knowledge base starter is installed without Agentic Engineering. In an existing vault, run `rzm init --refresh-docs` to update the guides. New Legacy assessment findings notes no longer report the same problem.

## [v0.60.0] - 2026-12-21

- Large vaults are faster: tables and boards load only the rows on screen, tabs, records, and large folders open sooner, and small edits no longer recheck the whole vault. Queries for list items, references, and tags are faster too.
- Knowledge Base and AO KB Assertions show the first 40 matches. Search, filters, and sorting cover every match. Choose **Show all** before printing or using browser Find.
- Workspaces served by `rzm serve` have a phone layout with a full-screen sidebar, search, and chat, and touch controls for boards and graphs.
- Rhizome Desktop on Linux follows Omarchy themes unless you have chosen a theme. Papercraft and Arcade also recolor the dock icon.
- `rzm index` picks up configuration changes saved just before it runs while Rhizome is open, and fails if the configuration cannot be loaded. This fixes an intermittent AO KB setup failure.
- Older indexes that could not save new embeddings are repaired automatically.
- `rzm serve` no longer hits repeated internal errors or logs false shutdown warnings when a browser tab reconnects to an HTML note that has not been indexed yet. Warnings no longer garble the indexing progress bar.
- Section links in HTML and other provider notes no longer fail after a note is moved or deleted.
- Keyboard Shortcuts is under Help in Desktop. In the browser, Appearance and Keyboard shortcuts are under More.
- The `rhizome` skill teaches agents to look up records directly and load collections a page at a time.
- The repository includes an early alpha of Rhizome Cloud, a hosted reader for GitHub vaults. It is built and deployed separately and is not part of the CLI or Desktop.

## [v0.59.0] - 2026-12-14

- Unified Agents, sidebar chat, and Tasks: **Notes** and **Agents** are now the two primary toolbar destinations (with **Ontology**, **Explorer**, **GraphQL**, and **Tasks** in the **More** menu across Web and Desktop). Sidebar chat adds multiple tabs with independent drafts and citations, immediate Agents rail updates, and **In sidebar** / **Back to note** continuity. Tasks live under **Agents** with an **All runs** view, **Needs you** filter, blocker-first status, verified delivery evidence, a per-vault delivery default (`tasks.defaultLand`), and one private conversation per task with separate drafts per run and for future instructions.
- Drop, paste, or pick files (up to 50 MiB) in the Agent page, sidebar chat, or subagent replies. Uploads save privately under `.rhizome/agent/attachments/` (out of Git and the index) so agents can read them without an extra prompt, appearing as numbered chips and inline references.
- **All notes** opens on a shared **Home** in every vault (with or without a starter): search, a vault map of areas and folders, a personal reading list, **Continue reading**, and **Recently changed** since a marker only you move. All notes, group, and type **Briefings** open the exact affected set in Problems or a type's Table. Agentic Engineering adds **Story review** on Home with **Criteria**, **Settle** from **Drift**, and **Compare** by story ID.
- Knowledge Base Home now opens on an area reader with scoped links into **Explore**, which replaces **Experimental** and brings **Boards**, **Atlas**, **Strata**, and **Structure** together while preserving your place and product across modes. **Decision check** moves to a tab beside Home and opens decisions as **Answer**, **Compare**, or **Trace**.
- Knowledge Base follow-ups: meeting commitments are native `KbClaim(kind: follow-up)` records with owners, a due date or timeframe, and status checked by `kb-graph.mjs apply`. **Definition & delivery → Follow-ups** groups them by due date or owner, **Decision check** summarizes what each organization owes (tag your own organization actor `home` to list what others owe first), and follow-ups appear on their own record pages and linked meetings, questions, and records.
- Asking the Knowledge Base to ingest a transcript now curates affected records, closes supported follow-ups, and refreshes affected Neighborhood and Area summaries in the same run. Weekly reviews look for patterns across sources, and four shortcut skills (`kb-ingest`, `kb-curate`, `kb-next`, `kb-brief`) start common workflows directly.
- Knowledge Base reads are faster in large vaults: assertion pages show the claim and cited passage before loading the rest of the graph, **Decisions** uses the index to find assertions with a Connections section, and lists, dashboards, inquiry scripts, and audits read fewer unrelated records.
- Guided Desktop setup lets you preview a trusted folder before writing any files, start with local search, or compare Knowledge Base and Agentic Engineering with one example before reviewing proposed writes; app Settings group technical controls under **Services and tools**. Desktop remembers your sidebar selection, open tabs, and active tab across your 32 most recent worktrees when switching vaults or relaunching.
- Incremental `rzm index` runs are substantially faster on large repositories: vector updates and reads use direct point lookups instead of `sqlite-vec` `IN` scans, retired vectors are removed synchronously and bloated `vec0` tables compact automatically, unchanged code symbols keep their identity and vectors across edits, code-context sync scopes to impacted callers, validation fingerprinting and Go/note/graph passes run in parallel, TypeScript parsing recovers from four grammar quirks, and explicit indexing supersedes queued boot catch-up runs. Schema and projection upgrades preserve unchanged notes and embeddings in place.
- Custom views can configure workspace header subtitles, actions, and tab-row switches (`useViewHeader`), open a type's Table at chosen records (`recordsParams`), and preserve scroll position on Back and Forward. Validation reports `note_metadata_invalid`, with field and line when known, for notes whose frontmatter fails to parse.
- Fixes and agent diagnostics: chat Markdown source links open in **Notes** and line references open highlighted in **Explorer** instead of hitting a blank 404, missing pages and render failures show a recovery screen with a copyable request-ID report, the chat model picker retries missing model lists and falls back to **Default model**, Boards and Atlas keep controls and camera positions steady, `rzm agent code execute` surfaces the first runtime permission denial in `diagnostics`, and the Knowledge Base, Agentic Engineering, and skill-authoring guides teach tighter index-first lookups.

## [v0.58.0] - 2026-12-07

- Knowledge Base concepts with up to 600 claims can be split into named `Neighborhood` notes. Review a proposed split and apply exactly that proposal with `neighborhoods.mjs propose-split --apply --from`, with no model calls. Atlas loads neighborhoods on demand and groups claims by neighborhood or kind.
- Boards opens a concept as its headline and prose plus one board of readable claim cards per neighborhood or kind. Area boards show concept headlines and child area summaries.
- `triage.mjs` matches unfiled claims to concepts and flags redundant, contradictory, or superseding claim pairs from stored vectors, with no embedding calls. `assertions.mjs apply` batch-edits Assertion concepts, status, and connections (including from a triage report), previewing until `--apply`. GraphQL adds `similarNodes` for stored-vector similarity.
- **Select for chat** picks individual cards, regions, claim marks, and circles on Boards, Atlas, and Structure, with note paths and a query for current data. **Select for chat** and **Full window** move to the top bar, and to the native toolbar in Desktop.
- `rzm agent code execute` writes results over about 6 KB to a file and prints a short summary (`--inline` or `--max-stdout-bytes` to change). Unknown-field errors list allowed names, KB reads explain version mismatches, and `rzm agent evaluate-batch --check-credentials` explains why Jev is unavailable.
- Desktop's **Update Rhizome files** checks again before review, so it no longer fails as stale after `rzm init` runs elsewhere. The Knowledge Base **Experimental** folder sits below the group's other views.

## [v0.57.0] - 2026-12-07

- Standalone Knowledge Base starter (`kb`): built on a newer, more powerful knowledge representation that keeps Markdown sources and claims alongside YAML model records under `model/`, indexed automatically and explored with the `kb` skill. Home highlights risks, questions, and gaps that need a person; model records open on their own pages and can be sent to Chat. Existing knowledge bases built with the AO KB skill and the prompt toolkit can be converted into it (preview with `--dry-run`), though the move is a one-way door.
- Area notes and four experimental Knowledge Base views under **Knowledge Base → Experimental**: **Atlas** (concept map), **Boards** (risks and decisions by area), **Strata** (evidence over time), and **Structure** (claim distribution), backed by live claim counts.
- Redesigned Agentic Engineering starter: the sidebar group is now **Agentic Engineering** (replacing **Delivery**; update old bookmarks). Home highlights next actions, pull requests with their checks, and human-only checks, alongside new **Work**, **Specs**, **Decisions**, and **Upkeep** views. New `rzm agentic-engineering` commands read delivery state from Git and preview effort, story, and decision edits before applying.
- GraphQL supports text and semantic search on YAML and JSON records, follows their links in `localGraph`, and adds `groupCounts` to tally indexed records by field, tag, relation, or date bucket without fetching rows.
- The AO KB starter can now fetch any official `kb-site` release tag during binding refresh (warning when the reader differs from the latest verified release) and unifies its ontology, model bindings, and views under the **Knowledge Base** sidebar group. Refresh bindings and reindex after upgrading.
- Curation, Assertion, and Source views load faster in large knowledge bases. Curation recognizes links to model records and folds long drift lists behind **Show more**, and Knowledge Base views load reliably when assertions use headlines as titles.
- Restarting an unchanged repository skips redundant re-parsing, editing one note in a repository with embedded records no longer rebuilds projections for the whole vault, and ontology queries load less data.
- Views refresh after connection drops, tab changes made during startup stick, and going back to a deleted section lets you retry it. Custom sidebar views can group into collapsible folders with `mount.folder`. Desktop keeps the Notes selector available in HTML previews and adds **Help → Release Notes**.
- `rzm init` generates much shorter managed `AGENTS.md` blocks and consolidates default skills: custom view guidance moves into `rhizome`, and the legacy assessment skills move to the optional `legacy-assessment` add-on.
- Dev builds report structured build identity (`rzm version --json`) and skip automatic release pinning and downloads during `rzm init`. Switch any worktree to Rhizome Dev or a custom binary locally with `rzm use` (or Desktop's toolbar pill) without editing `.rhizome/config.yml`, while init guards dev-written starter files against silent downgrade.

## [v0.56.0] - 2026-12-03

- Cite passages or pick records across reading views and send them together in Chat. Reopen sources from the draft or conversation. Supported views let agents inspect the selected data and query related records. The composer highlights skill invocations.
- The AO KB starter expands Knowledge Base with Home, Knowledge, Decisions, a system map, Definition & delivery, and Curation. Browse record pages and filter by product. Agents can trace evidence and model links with `ao-kb-rhizome`. Binding refresh registers new model and curation files for indexing and keeps edited generated views.
- Typed GraphQL queries accept `text:` to match all search words without embeddings. Combine it with field filters and sorting. Results rank by relevance by default and expose it as `score`. The AO KB and Agentic Engineering starters document when to use it.
- Desktop restores each window's page, tabs, and view state after a restart. It verifies each vault's selected build and reloads the page when that build changes. See the active build in Repository Settings.
- The repository update review distinguishes **Yours** and **Rhizome** in diffs and highlights changed words. A signed-in Claude Code or Codex agent can summarize each file.
- HTML notes appear in Quick Open by default, including in vaults with the legacy `**/*.md` default. AO KB records open linked HTML notes. `rzm index --explain <path>` explains whether a file would be indexed.
- Ordinary Markdown edits can update views without reindexing backlinks. On macOS, Rhizome detects editor saves that replace the file. Validation issues, AO KB citations, and bulk selections keep the scroll position when they refresh or clear.
- Large ontology diagrams open faster, and the Atlas keeps relation lines visible while you hover over or focus types.
- Ontologies can choose a title field with `@display(role: TITLE)`. AO KB assertions use their headline in tabs, the Info panel, and GraphQL. Breadcrumbs turn file slugs into readable titles.
- Custom views can save several fields and linked checkboxes together with `useSetFields`. The file view API returns HTTP 404 for missing files on every platform.
- `NO_WEB=1 make build` writes `rzm-cli`, so CLI-only builds leave the web-enabled `rzm` available to Rhizome Dev.

## [v0.55.0] - 2026-12-02

- Chat agents can delegate to subagents you can watch, open, and reply to. Respond to their questions and approval requests from the main chat. The parent agent receives completed results automatically.
- Type `$` or `/` to find skills for the selected chat agent. Chat supports Antigravity, including Gemini 4 Neon. Delivery, Knowledge, Compounding, and Tasks can send prepared prompts straight to chat or copy them.
- Chat sends your first message even when the coding agent's settings are still loading.
- Scheduled tasks support fixed times, days, time zones, time windows, and a grace period for missed runs. Turn on **Run tasks on this machine** per repository. On macOS, Rhizome Desktop keeps hosting tasks from the menu bar when its windows close.
- Tasks that declare `writes` can commit in the open checkout. With pushing enabled for the repository and machine, tasks can also push their commits or open pull requests.
- Quiet task runs stay out of the inbox. Tasks can keep handoff notes, honor a daily token cap, and alert through a notification command. `rzm tasks status` shows upcoming runs and why a task is waiting. `rzm tasks doctor` checks commands and MCP requirements.
- Pin views and note types in the Notes sidebar, switch sections from the toolbar menu, and see indexing and routine setup progress in the toolbar activity indicator. The Notes sidebar shows one bottom panel at a time and fits more of the Files tree. Long schedules wrap in the Tasks table.
- Rhizome Desktop opens worktrees pinned to its bundled version without a download. For unavailable pinned versions, **Use the app’s Rhizome** can open the worktree while preserving the shared pin. The CLI can also use an installed Rhizome Dev executable for an exact pin match.
- AO Knowledge Base can open shared Knowledge while product model setup is pending, filter assertions by registered product tags, and check the exact pinned engine. Long titles and searches fit inside the Knowledge sidebar panel. Chat can explain setup issues the app shows, and **Repair with chat** drafts a prompt from an AO Knowledge Base setup error.
- Experience and companion skill guidance covers shared queries, sidebar panels, and chat handoffs. Custom views can use `sendToChat` or `SendToChatButton`, and record pages can wrap long titles with `wrapTitle`. Refreshed repositories can track nested module scripts in `agent/`.
- Note selection respects filesystem casing, and GraphQL record locators work for files with `#` in their names. Model records and conflict entries open in the running app. New inline properties keep their list indentation.
- Building the web UI leaves Git clean. Use `make build` for the full build or `NO_WEB=1 make build` for the CLI without the UI.
- On Windows, cancelling or timing out a Rhizome hook stops the handler and the processes it started.

## [v0.54.0] - 2026-11-20

- File path selectors and explicit note references follow the vault filesystem's casing behavior. AO KB setup now accepts `mocs` when its schema selects `MOCs`, while returned paths keep their actual spelling and sensitive filesystems retain distinct files.
- Chat turns tell the agent about starter setup problems the app is showing (failed, blocked, or waiting on input), so it can explain them.
- The Notes sidebar shows one bottom panel at a time, an experience panel such as Delivery or Files, and the Files tree is denser.
- The AO KB Knowledge panel no longer scrolls sideways on long rows.

## [v0.53.0] - 2026-11-16

- Chat beside what you're looking at: the right pane gains a Chat tab in every section (`]` or ⌥⌘B; ⌘B now toggles the left sidebar). Messages carry the note, view, or type on screen, the agent can read the page with `page_text`, and sessions default to a new Auto permission mode with few prompts.
- Chat chooses its agent, model, reasoning, and permission mode from the composer. The picker shows the latest model of each family, new chats start on the latest Opus (otherwise Sol), and signed-out or missing agents get an in-place notice. Rhizome Desktop finds Claude Code and Codex from the login shell's PATH, and Settings → Chat shows each agent's status.
- Agents can explain Rhizome, recommend and install starters, customize note types, schema, and views, and automate vault work. First-time setup lists optional add-ons such as AO KB and Compounding.
- Upgrading a repository's Rhizome refreshes the agent files `rzm init` generates: Desktop's "Update to X" reviews and applies both, the toolbar offers "Update Rhizome files" when they fall behind, and `rzm update` reruns `rzm init`. Legacy upgrades recover verified ownership from Git history and list unverified files with `--take` and `--keep` choices.
- The live indexer matches `rzm index`, survives interruptions without full recrawls, and embeds changed notes in groups packed to the provider's limits. Index version v1.18.0 repairs code-to-note links once without re-embedding.
- Delivery loads about 10× faster with nested, parallel reads; spec, effort, and Knowledge site pages also load faster.
- The Notes sidebar has a Files tree in place of the Folder panel. Delivery's stages are tabs, untyped notes are listable from the Overview, and table titles open their note.
- Fixes: empty required link lists no longer block ontology publication, and queries reject unpublished schema changes. `rzm init` handles a Codex config with a `[features]` table. User-owned macOS apps can update by replacing their contents in place, with rollback.
- The README and user guides start from Rhizome Desktop, with a new command-line reference.

## [v0.52.1] - 2026-11-12

- Experiences: a folder of custom views with an `experience.yml` runs as one site, in one long-lived frame per window that keeps each tab's page, with an optional Notes sidebar panel. Custom views can render Markdown with `@rhizome/kit/markdown`, keep their params across tab switches and reloads, and come first in the view switcher.
- Agentic Engineering repositories get a Delivery experience: a Shape, Build, and Settle workflow map, selectable story and effort lists that compose one agent prompt, inline spec criteria, and effort resume briefs.
- The optional `ao-kb` add-on reads an AO KB repository side by side with AO's skills, with a Knowledge site of KB overview, record pages, and Review. KB notes are editable; YAML and JSON model records stay read-only.
- YAML and JSON files named by an include become read-only typed records with GraphQL and search. `.rhizome/source-ownership.yml` marks paths owned by another tool and refuses writes to them. `@field(path: ...)` and `@link(path: ...)` read nested frontmatter.
- Rhizome Desktop for Linux: AppImages for Ubuntu 24.04 GNOME on x64 and Arm64, with Secret Service sign-in and signed in-app updates.
- Desktop Settings has a Repository tab that changes a set-up repository's workflow, add-ons, agents, and search provider after listing the files it will write. Installed starters finish setup and indexing automatically, and folders whose selected Rhizome can't serve them offer a fix instead of a dead end.
- Sandboxed Claude Code and Codex agents can reach the repository's Rhizome runtime through loopback-only network access that `rzm init` configures.
- Fixes from an invariant audit: repository custom views and actions require `rzm trust`, `rzm serve --host` rejects spoofed loopback hosts, note and settings writes no longer lose concurrent changes, index writes keep code chunks and embeddings attached to their anchors, and fourteen cancellation and overlap bugs are fixed.
- `rzm` and the team API gateway build with Go 1.27.4, fixing GO-2026-6859.
- Contract changes: the status API's `generation` is an opaque string; GraphQL responses carry `extensions.generation` and `extensions.truncated`; filters on unknown fields or computed relations are errors; `frame` is a reserved view param name.

## [v0.51.0] - 2026-11-06

- Rhizome Desktop for Apple silicon Macs: one window per repository, ⌘O and ⇧⌘O finders for repositories and worktrees, runtime controls, and a bundled `rzm`. The app is signed, notarized, and updates itself.
- Install the app and its CLI with `brew install --cask atomicobject/tap/rhizome-desktop`, or download the DMG. The CLI-only formula remains for Linux, Intel Macs, and headless use. `rzm desktop [path]` opens a folder in the app.
- Releases are prepared as a reviewed pull request with the `rhizome-release` skill and built, signed, notarized, and published by CI from the public repository.
- Redesigned workbench: themes with Light, Dark, or Match System appearance, one persistent sidebar, ⌘P to find notes and code, calmer notes, and cleaner collection headers with Find, Filter, and View menus.
- Types and All notes open on a Briefing of what needs attention, what is in motion, and what changed. Display groups get an Overview map.
- Explorer shows the whole vault, groups large folders, expands folders in place, and draws links between code and notes.
- Atomic Object staff can sign in with `rzm auth login` or **Sign in with Atomic Object** to use Voyage and Jev through the team server. Desktop Settings shows which provider each repository uses and imports keys from 1Password.
- Scheduled tasks: declare periodic agent work in `.rhizome/tasks/*.yml`, run it in each teammate's Claude Code or Codex after a free check, and review runs on the Tasks page. **Test once** tries a task before merge.
- Optional `compounding` add-on turns past agent sessions into reviewed fixes, documentation edits, guard rules, and context shards. With `rzm init --hooks on`, shards reach agents as they work and guard rules block matching tool calls.
- Starters install as modules under `.rhizome/modules/<name>/` with their ontology, recipes, views, tasks, actions, and scripts.
- Search finds notes by the link text other notes use for them and ranks short title matches higher.
- Custom views can render live Mermaid diagrams, run module actions, and keep state in the URL.
- Note interfaces get typed GraphQL roots that filter, sort, and page across their concrete types.
- `rzm` commands work from any subdirectory of a repository.
- `rzm init` reruns show a change list, ask once, and only ask about generated files someone edited. Optional add-ons can be turned on or off from its settings menu.
- Rhizome no longer re-embeds unchanged text, cold embedding passes no longer flood the indexing queue, idle runtimes do far less background work, open note tabs use much less memory, and the ontology and Explorer load faster.
- `rzm diagnostics perf` summarizes the last day of runtime and web UI performance offline.
- Removed `rzm code index` and `rzm code index-anchors`; `rzm index` refreshes code and notes together.
- `rzm note rename-heading` never adds block IDs, and its `--upgrade-to-block-id` and `--fallback` options are removed.
- Each repository rebuilds derived ontology data once on first use after upgrading. Nothing is re-embedded.

## [v0.50.5] - 2026-08-11

- Make `rzm index --rebuild` clobber and recreate the unified SQLite index, including stale WAL/SHM sidecars.

## [v0.50.4] - 2026-08-11

- Indexing now always discovers exact `CONTEXT.md` files without weakening repository containment or ignore rules.
- Semantic-query now uses indexed execution paths that reduce latency while preserving output parity and reporting actionable readiness problems.
- One-shot agent and CLI operations now avoid result-neutral runtime startup, watchers, leader work, and unnecessary stores.
- Effort identifiers now support a filename-derived DATETIME strategy with deterministic allocation and collision reconciliation.
- The release branch now uses migrated DATETIME effort identifiers across its authoritative notes and structured references.

## [v0.50.3] - 2026-07-31

- Improved file-context performance and consistency while preserving indexed retrieval parity and making freshness and truncation behavior explicit.

## [v0.50.2] - 2026-07-23

- Release publishing is now atomic, retry-safe, topology-validated, and supports both main-line releases and release-branch hotfixes.
- Pinned command delegation now uses one shared resolver and reports multi-target results accurately.
- Targeted agent startup now uses a fast minimal path and read-only indexed enrichment for richer context with lower latency.

## [v0.50.1] - 2026-07-18

- Repository configuration now preserves settings it does not yet understand, improving compatibility across versions.
- Validation now provides deterministic identifier repair and link rewriting, while warning when delegated repositories use unsupported configuration.
- Code intelligence now resolves modern TypeScript and JavaScript modules and relationships more accurately across NodeNext, monorepo, ESM, CommonJS, and barrel patterns.

## [v0.50.0] - 2026-07-17

- Added projection-backed validation, deterministic identifier reconciliation, transactional repair operations, CI suites, and executable remediation guidance.
- Consolidated public API and agent surfaces around typed registries and canonical versioned contracts while retiring legacy routes, filenames, compatibility paths, and configuration keys.
- Added first-launch index readiness signaling and retries, plus runtime-aware SQLite locking and safeguards for shared filesystems and WAL recovery.
- Replaced generated answer cards with richer source-owned semantic chunks for ontology and code retrieval.
- Hardened web data lifecycles, restored interface-aware note search and graph document discovery, and restored public workspace projection parity.
- Fixed embedded-node GraphQL resolution for Markdown and code-path collisions while retaining code reference fallbacks.
- Added evidence-grounded release orchestration with reviewable artifacts, curated changelog generation, validation, resumable publishing, and safe partial retries.

## [v0.49.0] - 2026-06-19

- PHP support added for indexing and code intelligence, with better coverage on legacy PHP codebases.
- Sparse-graph fallback keeps hotspot and doc coverage reports useful even when call graphs are incomplete.
- Validation now surfaces next actions and clearer issue states.
- Init/onboarding improved with smoother bootstrap, self-hosted dev binary delegation, and starter management workflows.
- Search and query outputs now provide better ranking, rationale evidence, and tighter validation.
- Spec-driven workflow guidance and agent docs were simplified and expanded for easier use.
- Removed the `RHIZOME_SQLITE_TXLOCK` tuning knob; Rhizome now selects transaction locking internally per operation.

## [v0.48.0] - 2026-05-21

- Better link hygiene checks, with validation catching and fixing more broken or non-Obsidian-friendly links.
- Execution notes now use UTC timestamps and event kinds for clearer effort history.
- Identifier-first Obsidian wikilinks and alias mirroring are now the preferred note-linking path.
- Live serve/index behavior is more reliable with shared SQLite handles and improved freshness events.
- Notes and type navigation now share a single scrollable rail for easier browsing.
- macOS installer PATH registration now fails fast when `/etc/paths.d` cannot be written.

## [v0.47.0] - 2026-05-14

- Add the `complex-domain` starter for source-backed requirements, feature areas, domain models, workflows, and traceability views.
- Add recipes and views for requirement coverage, source review, feature-area backlogs, and domain traceability.
- Add domain-focused skills for requirements ingest, curation, modeling, workflow mapping, spec drafting, traceability review, and domain backport.
- Support starter composition through skill-template overlays, including `complex-domain` extending `spec-driven` skills at render time.
- Add `skill-overlays` validation and `--skill-overlay-manifest` debug output for init runs.
- Switch effort closure to a `Closure Checklist` and remove the old `blocked` / `audit-status` / `backport-status` / `compound-status` workflow fields.

## [v0.46.0] - 2026-05-11

- Added a focused-note **Info** sidebar with related notes, code links, issues, nearby nodes, and local graph
- Added **List/Info** sidebar tabs and automatic Info focus when a pane is selected
- Kept focused note state in the URL `note=` query and clear it when the last pane closes
- Rendered wikilinks and note links now use real web URLs while preserving click-to-open behavior
- Improved stacked-pane focus/scroll behavior for more reliable navigation
- Improved note and section resolution, including structural refs and `name` frontmatter title fallback
- Moved the local graph out of the inline note pane and into the sidebar Info view

## [v0.45.1] - 2026-05-10

- More reliable cache readiness checks during concurrent refreshes.
- Retry certain unique-constraint index failures with a fresh rebuild.
- Release builds now include the frontend assets automatically.
- Improved startup robustness when a crawl is already in progress.
- Fewer false failures from partially stale index state during rebuilds.

## [v0.45.0] - 2026-05-10

- Better configured-table editing with improved overlays, row actions, and inline field editing
- More reliable edit sessions across the web UI and API, including cleaner dirty-state handling and replay behavior
- Fewer ontology/live-sync surprises: indexing, visibility, and locking issues are hardened
- Faster and more accurate configured views from ontology pushdown and full read-model replacement
- Action-items and other views now fail more gracefully, with richer error reporting instead of crashes
- Smoother setup and runtime commands for install, init, serve, and index
- Stricter view/config validation surfaces invalid recipes earlier

## [v0.44.0] - 2026-05-07

- Unified the configured type home and table view experience
- Added direct cell editing for enum, boolean, and relation fields
- Added GraphQL-backed configured views with ordered grouped tables
- Improved ontology table loading with indexed field-value read support
- Added core identity and action item starter templates
- Added item-backed embedded action items and unified type-home entry points

## [v0.43.0] - 2026-05-04

- New public API for GraphQL and REST access to ontology data
- Added an in-app GraphQL explorer for public queries
- Aligned CLI and web GraphQL behavior for parity
- Stricter validation now catches invalid lifecycle states and broken links earlier
- Improved ontology/schema validation for schema-first remediation
- Hardened query recipes for skill metadata and saved query use
- Breaking/behavior change: previously tolerated invalid notes, links, or lifecycle states may now fail validation

## [v0.42.0] - 2026-05-02

- Support nested spec and effort directories without false typed-note classification.
- Keep freeform sibling notes untyped unless they provide the required identifier.
- Add first-class `Plan` notes and updated spec-driven authoring guidance.
- Add `note-by-path` for loading a note and its immediate neighborhood.
- Add batch `next-id` allocation for creating multiple same-type notes at once.
- Add `companion-docs` validation to catch broken companion-doc paths earlier.
- Update docs for durable wikilinks, multi-template installs, and the new id workflow.

## [v0.41.0] - 2026-05-02

- Add safe heading rename commands (`note rename-heading`, `agent note-rename-heading`) that update links and guard fragile external references.
- Switch embedded nodes to identifier-backed block IDs and add validation for orphaned block IDs to reduce broken references.
- Extend `validate` with new checks and auto-fix guidance for fragile external links and block ID issues.
- Promote query recipes to first-class, humanized artifacts with improved CLI (`query-recipe`, `query-recipe render`) and refreshed examples.
- Enhance `init` interactive flow with a settings menu, including toggling the default workflow template.
- Update agent skills, ontology docs, and starters to remove context packs, clarify quality gates, and improve spec-driven workflows.

## Unreleased

- Improve spec-driven story authoring: section-backed embedded nodes now parse metadata bullets, and starter specs use descriptive `USn - Outcome` headings with list-style `#criterion` acceptance criteria.
- Repo launchers now auto-repair missing or stale pinned platform binaries before running normal commands.
- Add `rhizome.devBinaryDir` for self-hosting development repos that must delegate to `bin/<goos>/rzm` without a release pin.
- Promote query-recipe out of `ontology`: `rzm query-recipe {list,show,validate,run}` and `rzm agent query-recipe {list,validate,run}` are the new entry points; the old `rzm ontology query-recipe` and `rzm agent ontology-query-recipe` paths are removed.
- Rename MCP tool `ontology_query_recipe` to `query_recipe`.
- Bump recipe `apiVersion` from `rhizome.ontology-query-recipe.v1` to `rhizome.query-recipe.v1`. Recipes carrying the old envelope now fail validation as `unsupported_api_version`.
- Default `rzm query-recipe list` to a human-friendly table and `rzm query-recipe validate` to grouped per-recipe issue rendering. Add `--json` to either for the legacy JSON shape.
- Add `rzm query-recipe show <id>` printing problem, inputs, GraphQL preview, output contract, adaptation guidance, and a synthesized example invocation.
- Add `rzm query-recipe run --summary` to emit a stderr summary footer alongside the JSON envelope.
- Fix the bundled `story-acceptance-pack` recipe so it selects `UserStory.efforts` (plural) to match the live schema.

## [v0.40.0] - 2026-04-30

- Add integrated agent chat surface with richer retrieval tools and provider/model filtering.
- Introduce saved ontology query recipes (YAML + GraphQL variables) and `query_recipe` CLI support.
- Align spec-driven and new project-kb starters around AO-KB query recipes and phase-oriented skills.
- Document rationale and subsystem flows for search, ontology, indexing, and agent behavior.
- Upgrade ontology read/query runtime for more robust graph reads, answer cards, and runtime queries.
- Tighten validation and lifecycle rules (including frozen-scope drift detection) to surface vault/ontology issues earlier.
- Refine LLM provider handling and model metadata; model selection behavior may differ when defaults are used.

## [v0.39.0] - 2026-04-28

- Introduced NodeRead-based ontology graph reads and embedded node IDs, improving graph navigation, local graphs, and type detail UX.
- Enhanced search and answer engine with ontology-aware answer packets, a stronger card index, and refined semantic ranking.
- Improved unified indexing for ontology, notes, and code, fixing ontology-aware note chunking/indexing and reducing regressions.
- Added manifest-backed install and `rzm update` flow for safer, version-pinned installation and upgrades.
- Expanded skills and guidance with new refactor-planning and development-loop skills plus richer spec-driven/ontology docs.
- Improved `rzm init` with better credential rejection/skip handling and new environment configuration helpers.
- Breaking: retired reorganize commands in favor of refactor-planning; ontology schema and search behavior are more ontology-driven and may alter existing queries and navigation.

## [v0.38.0] - 2026-04-20

- Revamped ontology UI (type detail, node views, styling) for clearer graph exploration and navigation.
- Introduced ontology type-instance handling to better represent and inspect concrete entities.
- Improved search locality and repair logic to return more relevant ontology results and recover from partial data.
- Refined Notes and Explorer Workspace components and added tests to increase stability of the web experience.
- Standardized userstory endpoint on canonical browser identity for more predictable cross-session behavior.
- Renamed installer entrypoint to `install-rzm.sh`; update scripts or docs that referenced the previous name.

## [v0.37.0] - 2026-04-18

- Add Ontology Atlas workspace for interactive exploration of note types and their relationships
- Improve ontology graph layout and edge routing for clearer, more readable diagrams
- Introduce ontology note and type detail panes for in-place inspection of schema and related notes
- Enhance Notes workspace with improved type-aware navigation and hierarchical note-type rail
- Unify graph styling and type accent colors across ontology and notes views
- Increase test coverage for ontology and notes UI components to improve stability and confidence

## Unreleased

- Register the macOS user install path in `/etc/paths.d/rhizome` so desktop apps can discover `rzm`.
- Add manifest-backed `rzm update` with repo version pinning via `.rhizome/config.yml`.
- Replace the installer zip flow with a hosted `install-rzm.sh` bootstrap that supports user installs and repo launchers at caller-chosen paths.
- Delegate normal global `rzm` commands to the repo-pinned platform binary when `rhizome.version` is configured.
- Prefer `make build` output at `bin/<goos>/rzm` when running inside the Rhizome source checkout.
- Refresh managed repo launchers during `update --pinned` and guard against overwriting unmanaged launcher files.
- Publish latest and versioned S3 artifacts with SHA256 checksums while keeping legacy secret-suffixed archive aliases.
- Add Ontology Atlas page (`/ontology`) to the web app: hub view with stats, schema ER diagram (Mermaid), and per-type detail pages showing matchers, fields, typed relations, implemented interfaces, companion docs, and example notes.
- New `GET /api/ontology/atlas` endpoint and path-style `GET /api/ontology/types/{name}` (replaces the older `/api/ontology/type?name=` query form). Extended `TypeDoc` JSON with `locator`, `propertyCase`, `semantics`, `implements`, and `companionDocs`.

## [v0.36.1] - 2026-04-17

- Add macOS installer zip (`install-rzm.command` + `rzm` launcher) for simplified one-time installation.
- Publish the macOS installer zip as an extra file in GitHub Releases.
- Document a stable macOS installer S3 URL in the README alongside existing platform binaries.
- Update `make cut-release` flow to publish GitHub artifacts and stable S3 downloads, including the installer, in one step.

## [v0.36.0] - 2026-04-17

- Introduced ontology-driven Notes workspace with dedicated home views (all, modified, issues, by type).
- Enhanced ontology editing UI with inline body/narrative editing, property panels, and improved identity display.
- Expanded validation system with cached results, richer checks, and staged autofix workflows.
- Added UI issue widgets for broken links, duplicate preferred identifiers, and generic validation issues.
- Documented and scaffolded ontology-driven transcript ingestion, including starter templates.
- Improved semantic index migration and embed owner handling for more robust indexing and search.
- Updated OpenAPI schema and generated web client to cover new notes, ontology, and validation endpoints.

## [v0.35.0] - 2026-04-15

- Expand `rzm agent surface`:
  - Return a curated, ordered command list with `source` and `category` metadata.
  - Advertise discovery tools (`semantic-query`, `files`, `file-context`, `report`, ontology commands) and note-safe operations like `note-move`.
  - Document a canonical agent retrieval loop and session usage in the surface notes.
- Harden indexing:
  - Add automatic detection of corrupt or schema-incompatible SQLite indexes and trigger a full rebuild when needed.
  - Factor index rebuild into a reusable helper and improve error messages instead of failing with opaque SQL errors.
- Improve note search and `list` performance:
  - Index normalized note search terms (path, title, content segments) in a new `note_search_terms` table.
  - Use the metadata store to pre-filter candidates for `find:` and boolean expressions, falling back to fuzzy matching only when necessary.
- Make `rzm serve` more robust:
  - Defer runtime shutdown until after the HTTP server stops and background goroutines complete.
  - Attach the watcher hub to the web runtime so browser surfaces can observe live note changes.
- Evolve the ontology browser workspace:
  - Introduce a canonical node workspace graph (heterogeneous nodes, typed edges, derived views) as the primary browser contract.
  - Add SSE-first node event plumbing (`/api/ontology/events`) and node-scoped workspace APIs (`/api/ontology/node-workspace`, `/api/ontology/nodes/resolve`) behind the UI.
  - Update the web app to consume node-centric workspaces, unify structural/section handling, and avoid duplicate section rendering.
- Clarify inline property and schema authoring:
  - Update authoring guides to prefer one `key:: value` per line for inline properties and avoid list bullets for metadata.
  - Align embedded/section schema guidance and examples with the new inline property stance.
- Add `foundation-review` agent skill:
  - Ship a new skill for reviewing foundational architecture phases, wired into `.agents`, `.claude`, and starter templates.
  - Document it in the agent workflow as the canonical “Review” phase between implement and audit.

## [v0.34.0] - 2026-04-13

- Add ontology workspace to the web app with URL-based ontology note navigation and improved graph views.
- Default typed notes to a structural view for clearer, spec-driven editing.
- Introduce validation CLI with deterministic fixes and fix-plan reporting, plus a rationale CLI with confidence-aware graph analysis.
- Consolidate Rhizome docs into a spec-driven knowledge base, including ontology section types, starter patterns, and requirements-only specs.
- Implement ontology edit session read/write APIs and web UI support for interactive ontology editing.
- Enhance Obsidian alias handling and coderef parsing (including HTML/CSS comment families) for more reliable anchors and references.
- Optimize indexing and semantic sync (call-edge streaming, writeback batching, web graph caching) for better performance on large repositories.

## [v0.33.1] - 2026-04-07

- Streamlined `serve` stderr output in non-debug mode, reducing background indexer and watcher noise.
- Added compact, color-aware C/M/D indicators for watcher file activity on long-running sessions.
- Improved progress bar log filtering so important lines are kept even when prefixed with timestamps.
- Fixed background indexing cleanup to restore logging correctly and emit a clear “Watching file system…” ready message.
- Refined semantic indexing progress reporting, including better unchanged/skip messages and a final “Index complete” for notes-only runs.
- Updated internal gitignore to exclude SQLite database artifacts from Rhizome’s internal repository.

## [v0.33.0] - 2026-04-07

- Added ontology support and documentation for GraphQL interfaces and section contracts, including section-local neighbor traversal.
- Expanded ontology reference docs with guidance on property naming, interfaces, sections, query usage, and revision workflows.
- Updated bundled example ontologies (project KB, codebase docs) to showcase typed sections and interface-backed contracts.
- Introduced `rhizome-skill-creator` skill plus reference notes for building Rhizome-aware Agent Skills from live repo surfaces.
- Renamed skills to clarify scope: `rhizome-docs` → `rhizome-code-docs`, `rhizome-markdown-authoring` → `rhizome-note-authoring`, and updated all callers.
- Corrected ontology compiler check so `@section` fields must target `Section` or a concrete type that implements `Section`.
- Removed deprecated `.mcp.json` configuration and adjusted `.rhizome/.gitignore` to reflect current Rhizome database handling.

## [v0.32.0] - 2026-04-06

- Strengthen ontology validation: `rzm ontology validate` now enforces schema/typed-note contracts, flags unresolved internal note links with line/link details, and prints per-type note inventories.
- Add ontology sections: introduce `@section(level:, heading:, required:)`, `SectionLevel`, and the `Section` interface for heading-derived body structure with subtree-scoped `@neighbors`.
- Add ontology interfaces: support GraphQL `interface` / `implements` for shared contracts, including interface-aware validation, reference docs, authoring guides, and query fragments.
- Enhance ontology tooling surfaces: reference/authoring docs and schema views now show type roles (note/section/interface), implemented interfaces, section bindings, and neighbor scopes.
- Extend ontology query engine: allow querying sections (built-in `Section` fields, nested section types, subtree neighbors) and using interfaces in roots, fragments, and ambient relations.
- Simplify agent integration: consolidate MCP tooling behind `agentapi`, removing legacy MCP server/adapters while keeping startup responsive via the existing async runtime.

## [v0.31.0] - 2026-04-06

- Introduced a full ontology subsystem for notes and skills (GraphQL SDL schemas, CLI commands, and guides) to support ontology-driven authoring and querying.
- Switched from MCP to an agent CLI + serve runtime as the default integration surface, with `.agents` skills and refreshed Rhizome skill templates.
- Enhanced `rzm init` to manage `.rhizome` (including gitignore), add a Rhizome skill-creator template, and streamline onboarding docs and workflows.
- Changed default note property naming to kebab-case and added `rzm list` / `rzm properties` tooling for inspecting and working with note metadata. **Breaking:** update any configs or queries that relied on old property names.
- Re-architected the indexing and embeddings pipeline (single-writer, batched writes, sqlite-vec) for more reliable runs, fewer lock issues, and clearer unified index progress.
- Improved semantic and ontology-aware search with locality-aware retrieval, better seed-local behavior, and correct enforcement of traversal `maxDepth`.
- Added `rzm serve` and related agent/ontology/query commands, plus web runtime updates, to provide more stable, ontology-backed agent sessions.

## [v0.30.0] - 2026-02-09

- Speed up indexing with parallel note/code ingest, content-hash + mtime guards, and adaptive batched writers; unchanged files are skipped more reliably.
- Move unified search and code-intel/indexing orchestration into shared app packages, simplifying `rzm code search` and `rzm index` behavior and making future tuning safer.
- Tighten SQLite usage for unified indexes: per-open tx-lock options, 1 GiB mmap default, and explicit WAL checkpoints after batch index / graph maintenance.
- Make MCP watching more resilient: better handling of Windows directory deletes, suppression of noisy cache paths, and coalesced stale/resync events to avoid hot loops.
- Extend MCP + agent integration: Cursor skills are now generated by `rzm init`, MCP tool list is complete, and skill docs include Cursor tool-name conventions.
- Clarify docs around unified code index design, concurrency, and rebuild behavior, including where to look for reverse-index and checkpoint logic.
- Behavior change: tx-lock is no longer controlled by mutating `RHIZOME_SQLITE_TXLOCK` at runtime; callers should rely on DSN/open options instead.

## [v0.29.0] - 2026-02-04

- Optimize call-edge indexing with a reverse index and def-delta based rebuilds, so only changed and impacted files have call edges recomputed (with deterministic logging and safe fallbacks).
- Extend `semantic_query` with explicit `mode` support (including per-query modes), richer intent catalog (`search`, `docs_for_code`, `related_to_seed`, `overview`, `code_for_docs`, `find_usages`, `go_to_def`, `explain_symbol`, `tests_for_code`, etc.), and response metadata (`modeApplied`, `modeDetected`, `modeScore`, `warnings`).
- Add dedicated retrievers for definitions, call edges, and tests-for-code, improving IDE-style intents (go-to-definition, find usages/callers/callees, tests for a file) while avoiding vector noise.
- Harden code indexing: introduce tree-sitter parse timeouts and limits, preserve previous intel on parse failures/timeouts, and improve Python/TS/C# call/type-ref extraction and logging.
- Switch ignore handling to go-git’s gitignore implementation with root + nested `.gitignore` support and clearer directory negation semantics, aligning indexing/search with Git behavior.
- Enhance compression and embeddings: add token-aware chunked compression with parallelism and Cerebras-tuned defaults; integrate Voyage AI as an embeddings provider with token-aware batching and team API key support.
- Improve robustness of env and MCP tooling by tolerating invalid `.env` keys and malformed YAML frontmatter, and by enforcing `mode` (not `intent`) for MCP `semantic_query` calls.

## [v0.28.0] - 2026-01-16

- Add intent-driven LLM compression for tools and contextpacks, with new principle-based prompts and a compression cache (now the default; can be tuned/disabled in config).
- Introduce Contextpack Hub and expanded documentation for defining, sharing, and reusing contextpacks.
- Harden vault watcher behavior with retries and fsnotify-based fallbacks to reduce missed updates and improve reliability across platforms.
- Improve `init` command idempotency, diff UX, and add `--reject-all` to quickly decline all proposed template/config updates.
- Enhance code anchors with suffix matching and a `code anchors validate` command for safer, more flexible anchor references.
- Migrate MCP server to the new async LiveRuntime for more robust long-running sessions and capability-based tools.
- Add Cerebras LLM provider and refine embeddings configuration (preserve explicit overrides; remove redundant fields).

## [v0.27.11] - 2026-01-14

- Improve SQLite integrity checks with retries and a longer timeout to better handle slow or locked databases.
- Avoid retrying when actual corruption is detected, keeping corruption reporting accurate.
- Extend integrity-check timeout to 15s to better support slow filesystems (e.g., remote dev environments).
- Add detailed diagnostic logging to the filesystem watch hub for incoming events and watcher lifecycle.
- Log when internal, ignored, or out-of-vault paths are dropped to make watch behavior easier to understand.
- Add logging for recursive directory walking and watch additions to assist in debugging missing file events.

## [v0.27.10] - 2026-01-14

- Filter out internal `.rhizome/` events at the watcher backend level to avoid `db.sqlite-wal` flooding the event buffer
- Improve watcher stability and responsiveness on large or busy vaults by reducing noise from internal database writes
- Prevent unnecessary rescans and downstream reactions to changes in `.rhizome/` internals (no breaking changes)

## [v0.27.9] - 2026-01-14

- Avoid unnecessary `RebuildAllCallEdges` on boot when call edges are already present, improving startup performance
- Add `HasAnyCallEdges` check to the SQLite store to detect existing call edges efficiently
- Stop attaching file-system watches to the `.rhizome/` directory to prevent event buffer flooding from database files
- Continue tracking `.rhizome/ignore` changes while filtering other `.rhizome/` files from watcher events
- Improve overall watcher robustness and reduce risk of buffer overflows in large or busy vaults

## [v0.27.8] - 2026-01-14

- Reduce verbosity of filesystem watcher (fsnotify/FSEvents) logging
- Continue logging user-relevant file events for visibility into changes
- Simplify internal watcher logging while preserving error diagnostics
- Keep watcher behavior and defaults unchanged (no breaking changes)

## [v0.27.7] - 2026-01-14

- Improve watchhub diagnostic logging for filesystem watcher behavior
- Log backend creation and FS notification enablement to aid troubleshooting
- Add detailed logs for root additions, recursive walks, and already-walked paths
- Log handling of internal ignore roots and final watcher setup state (including watch counts)

## [v0.27.6] - 2026-01-14

- Fix fsnotify watcher not receiving events in leader/follower mode when the backend is enabled after startup  
- Ensure watch roots are only marked as walked when a backend is present, allowing proper re-walk on later fsnotify enablement  
- Improve reliability of file/secret change detection in clustered and delayed-initialization setups

## [v0.27.5] - 2026-01-14

- Toned down repeated debug logging during graph score lock contention for clearer diagnostics
- Improved lock contention message to explicitly note when another process is indexing
- Added a summary log of total watched paths after watcher setup to assist troubleshooting
- Preserved existing graph scoring and watcher behavior; no breaking changes or default flips

## [v0.27.4] - 2026-01-14
- Treat MCP server `context.Canceled` as a normal shutdown instead of a fatal error
- Add debug logs for successful and failed code root registration in MCP/codeanchor
- Log when the code watcher is ready, including counts of note and code roots
- Improve embedding watcher logs with duration and error counts for note embedding runs
- Increase debug output to make MCP and embedding behavior easier to diagnose without altering user-facing defaults

## [v0.27.3] - 2026-01-14

- Improve MCP startup time by opening the session store asynchronously so the initial handshake is not blocked
- Make MCP connections more responsive for clients while background session initialization completes
- Ensure session cleanup is started only after the session store is successfully opened
- Update MCP documentation to explicitly require async handling for session store opening alongside other slow operations

## [v0.27.2] - 2026-01-14

- Fix MCP handshake timeouts by ensuring initialization is async and non-blocking
- Run directory watch root enumeration in a background goroutine to avoid blocking MCP startup
- Move session cleanup to an asynchronous task so clients connect reliably even on large stores
- Document MCP startup responsiveness requirements in AGENTS and indexing pipeline reference

## [v0.27.1] - 2026-01-14

- Fix edge re-indexing so existing code edges are correctly refreshed, improving code graph accuracy.
- Treat unchanged-but-touched files as “touched” in the index and refresh their mtimes, reducing stale code intel.
- Clarify incremental indexing stats by accurately counting `Indexed` vs `Unchanged` files.
- Add store support for bulk mtime refresh of code paths to make incremental indexing more reliable.
- Correct `init` config saving so updated embedding provider settings are written to the proper project config path.
- Refine Rhizome docs/onboarding guidance for better agent use of CONTEXT and note tools (docs-only).

## [v0.27.0] - 2026-01-14

- Optimize incremental indexing: rebuild call edges and wikilink graph only for changed files/notes to speed up `rzm index` on small edits.
- Harden SQLite usage: distinguish real corruption from transient busy/locked errors and gate destructive recovery on index-lock ownership.
- Improve CLI/MCP coordination: background semantic embedding and graph scoring defer when CLI requests priority via the shared index lock.
- Require explicit embeddings provider configuration (breaking): semantic search and embeddings now fail fast unless a provider is set; `rzm init` upgrades old configs by prompting for a provider or disabling embeddings.
- Preserve embeddings `provider` in config to avoid silent default changes between releases.
- Track anchor changes more precisely so scope recomputation and graph scoring only run when anchors or notes actually change.

## [v0.26.0] - 2026-01-13

- Change default embeddings provider to Ollama, add provider-choice prompts in `rzm init`, and wire Ollama endpoints into `.rhizome/config.yml`.
- Optimize MCP context tools: reuse `sessionId`, prewarm graph analysis on server boot, and refine `vault_context`/`file_context` guidance for once-per-session usage.
- Extend `file_context` with `submoduleDepth` to include submodule `CONTEXT.md` docs, and tighten vault_context output to focus on high-signal module docs.
- Add interactive, diff-based template updates to `rzm init` with per-hunk approval, persistent rejection tracking, and new `--skip-rejected` / `--clear-rejections` flags.
- Harden SQLite index lifecycle: safe WAL sidecar cleanup, embeddings-domain repair, and more conservative purge behavior to avoid corruption under concurrent MCP/index use.
- Enable FTS5 in CI/tests and builds, add a vendor patch for go-sqlite3 FTS5, and switch to native per-OS builds instead of cross-compiling.
- Reduce default context packing budget from 150k to 50k chars and update Rhizome docs/skills (specify/plan/implement, hub-notes, docs) to favor token-dense, two-tier note models.

## [v0.25.1] - 2026-01-10

- Enabled SQLite FTS5 in all release binaries for improved full-text search
- Updated `go install` instructions to include `-tags fts5` for consistent behavior with releases
- Clarified that local builds without `-tags fts5` will not include the enhanced search capabilities

## [v0.25.0] - 2026-01-10

- Optimize unified indexing to rebuild call edges only for files that actually changed, speeding up incremental runs.
- Auto-detect scope config changes (vault includes/excludes, code roots) and invalidate mtime caches so new in-scope files are picked up without `--rebuild`.
- Switch all SQLite usage to `mattn/go-sqlite3` with FTS5 enabled by default for intel and embeddings stores.
- Introduce explicit write-access mode for anchor services, making read-only commands (e.g., `rzm code explain`) avoid index writes.
- Add scope-config hash metadata and mtime-cache invalidation APIs to the intel store for more predictable reindex behavior.
- Breaking: remove Windows arm64 release target and associated documentation; Windows support is now amd64-only.

## [v0.24.0] - 2026-01-10

- Add `rzm changelog` command backed by an embedded `CHANGELOG.md` for easy release history inspection
- Recompute code anchor scopes when notes defining `code-anchors` are ingested, even if no code files changed
- Improve codeanchor watcher with periodic deletion reconciliation on Linux/Windows to clean up stale indexed paths
- Tighten RHIZOME.md and MCP usage templates with explicit `vault_context` session rules and code-anchor authoring guidance
- Refine ignore system documentation, splitting behavior vs. implementation notes to make configuration and debugging clearer
- Enhance release script to manage version files, embedded changelog, tags, and cleanup automatically during `cut_release` runs

## [v0.23.0] - 2026-01-10

- Switched macOS vault watching to an FSEvents backend to avoid file descriptor exhaustion on large trees
- Added shared write mutexes and more aggressive WAL checkpointing across MCP stores to improve SQLite index stability
- Fixed semantic chunk hash computation and unified hashing between note and code indexers for correct embedding cache reuse
- Clarified and implemented indexing pipeline concurrency + batching requirements (per-path transactions, parallel-parse/serial-write, provider batching)
- Updated `rzm init` to remove stale rhizome.* prompts/skills, standardize on `rhizome-` names, and keep agent artifacts in sync
- Expanded RHIZOME.md and related docs with a unified documentation philosophy (agents as primary audience, tests as executable docs)

## [v0.22.5] - 2026-01-10

- No user-facing changes; behavior matches v0.22.4.
- Internal maintenance only; no new features or bug fixes.
- No breaking changes or default flips in this release.
- No configuration changes or migrations required.

## [v0.22.4] - 2026-01-10
- Avoid duplicate `RebuildAllCallEdges` execution to reduce redundant analysis work
- Improve performance and stability for workflows that trigger repeated call-graph rebuilds
- Ensure `RecomputeAnchorScopes` respects completed call-edge rebuilds via internal state tracking

## [v0.22.3] - 2026-01-10

- Parallelized `RebuildAllCallEdges` to speed up code-intel indexing on larger projects.
- Added periodic progress logging during call-edge rebuilds for better visibility into long runs.
- Improved robustness of call-edge rebuilding by continuing past individual file errors.
- Updated `cut_release.sh` to present explicit major/minor/patch version choices with a suggested option.
- Changed release script fallback to default to a minor version bump when LLM suggestions are unavailable and surfaced LLM reasoning text.

## [0.22.2] - 2026-01-10

- Speed up `RebuildAllCallEdges` by batching call/import/type-ref edge writes to the intel store
- Add `UpsertIntelCallEdgesForPathsBatch` to SQLite store for transactional, batched edge upserts
- Preserve compatibility for non-batch intel stores by falling back to per-path edge updates

## [v0.22.1] - 2026-01-10

- Fix duplicate `doc_links` constraint violations in SQLite-backed stores by using `INSERT OR REPLACE`
- Improve reliability of `ReplaceDocLinksForPath` and batch variants when re-indexing documentation links
- Ensure doc link updates consistently overwrite existing records instead of failing on duplicates

## [v0.22.0] - 2026-01-10

- Speed up note and code indexing by increasing batch sizes to 500 items per write lane.
- Batch note upserts into single transactions to reduce database round-trips during indexing.
- Batch doc link writes for both notes and code, improving performance on large projects.
- Clarify that multi-process leader/follower watcher mode is enabled by default, with optional config/CLI overrides.
- Improve robustness and throughput for large vaults by reducing per-file transaction overhead.

## [v0.21.0] - 2026-01-10

- Speed up code indexing by batching file summary updates into a single transaction
- Improve consistency of symbol, inheritance, and annotation data when files are reindexed
- Reduce chances of partial index updates on failures through atomic batch operations
- Optimize SQLite index writes by reusing prepared statements for batched summaries
- Fix S3 release publishing script to correctly match goreleaser output directories across OS/arch targets

## [v0.20.0] - 2026-01-10

- Enable CGO in release builds and add cross-compilation toolchains so tree-sitter indexing works on macOS, Linux, and Windows amd64.
- Add index lock priority mechanism so CLI index commands can preempt background MCP indexing instead of waiting indefinitely.
- Update MCP background index, semantic embed scheduler, and graph score scheduler to use yielding heartbeats that respect CLI priority and re-queue remaining work.
- Refine graph edge weights and doc scoring so documentation links drive importance, with tuned weights for calls, type refs, imports, and tests.
- Remove redundant embedding cache writes during semantic sync to reduce indexing overhead on large repositories.
- Refresh banner copy and expand documentation on Rhizome’s purpose, release build requirements, and recommended documentation structure (CONTEXT.md, in-code docs).

## [v0.18.0] - 2026-01-09

- Add `rzm graph web` command to mirror web UI graph endpoints from the CLI, with JSON and timing output.
- Extend Python and TypeScript indexers to emit import and type-reference edges, enriching the code graph used by search and navigation.
- Introduce a centralized edge-kind registry to control weights and priorities for calls/imports/tests/type refs, fixing under-weighted import/test edges in graph-based ranking.
- Optimize graph construction (global, local, and module views) with edge aggregation, module collapsing, and cached ignore checks for better performance on large vaults.
- Normalize embedding storage so the cache is the primary source of truth, add pruning of stale cache entries, and route chunk/item queries through the cache.
- Improve embedding sync robustness with expanded OpenAI/network retry logic and progress that separates cache reuse from new embedding work.
- Ensure release tooling updates the in-repo version so `rzm --version` correctly reports v0.18.0.

## [0.17.0] - 2026-01-08
- Speed up unified indexing with better concurrency, planning, and mtime-based short-circuiting
- Add automatic recovery for corrupted SQLite index databases to reduce rebuilds and failures
- Improve Go and Python code indexing and fix missing web graph edges for test files
- Add markdown link rewriting on note rename/move and prefer markdown links for coderefs by default
- Switch search embeddings to oai provider and refresh skills/onboarding documentation
- Refine web UI graph styling, colors, and file tree for clearer navigation
- Expand and reorganize MCP tools for semantic queries, files/context, graph, and health operations

## [v0.16.0] - 2026-01-07

- Speed up incremental code and note indexing with mtime-based skips, batched SQLite writes, and conditional call-edge/scope recomputation.
- Improve unified index and semantic embedding concurrency with shared write locks, coordinated provider concurrency, and parallel planning/embedding.
- Make filesystem watching case-insensitive on Windows/macOS for watcher paths, watch roots, and pending events to reduce missed/duplicate updates.
- Harden MCP leader transitions by enabling FS notifications only after subscribers are registered, and add exponential backoff/retry for semantic embeds and graph score rebuilds.
- Add S3 release utilities: `make release-s3-check` for AWS preflight validation and `make release-s3-dry` for dry-run uploads; integrate preflight into `cut_release.sh`.
- Enhance SQLite-based intel and embedding stores with centralized write helpers, schema-rebuild safety, and periodic logging of write wait/hold times.

## [v0.15.0] - 2026-01-06

- Add bundled web UI (`rzm web`) with graph and search views for interactive vault exploration.
- Enhance semantic search: type filters, query normalization, better packing, and fixes for non-code vaults.
- Speed up and harden indexing with background indexing, unified WatchHub, index locks, and fewer unnecessary resyncs.
- Improve onboarding and init flows with updated MCP-aware templates, agent skills, and RHIZOME.md/CONTEXT.md docs.
- Add Ollama-first embeddings defaults, batching, and safer rebuild behavior; refine OpenAI retries and embedding reuse.
- Upgrade code intelligence with better language indexers, unified note/code embeddings, and tuned graph/community scoring.
- Centralize path handling and ignore rules for more reliable behavior across platforms, especially Windows.

## [v0.14.0] - 2025-12-17

- Add `--use-fts-body` option to unified search to render code snippets from the FTS code index (faster, includes doc comments; falls back to file reads when unavailable).
- Enhance `rzm code overview` with directory-level aggregation, graph-based ranking, CONTEXT.md summaries, submodule listings, better test detection, and a new `--depth` flag.
- Improve embeddings performance and resilience: raise OpenAI concurrency caps and introduce generation-based lazy pruning for note and code indexes to preserve useful items across branch switches.
- Index Go package-level doc comments into anchors and semantic chunks so package docs appear in search and context.
- Add `--no-config` flag to `rzm init` to update project templates without modifying existing config.
- Tidy indexing UX and config writes: drop verbose per-item embedding logs from `rzm index` and limit `SaveCodeConfig` to minimal local code settings.
- Add and wire new documentation hubs and reference notes for search, retrieval, relevance, graph algorithms, vault config/ignore, and knowledge handles.

## [v0.13.0] - 2025-12-17

- Generate a standalone `RHIZOME.md` during `rzm init` and switch AGENTS/CLAUDE/Cursor/Codex harnesses to reference it instead of embedding Rhizome guidance.
- Restructure `.rhizome/config.yml` to use top-level `noteEmbeddings`, `codeEmbeddings`, `graph`, and `agents` keys; `rzm init` migrates existing `agent:` configs in-place.
- Change default code query embeddings to `text-embedding-3-small`, inherit provider/endpoint from note embeddings, and auto-reset code indexes when metadata (model/provider/dimensions) changes.
- Move logs to `.rhizome/logs.d/` with a `.rhizome/logs` symlink to today’s file, and always print logging setup warnings even without `--debug`.
- Improve `rzm init` robustness: handle `.claude` as a file, tolerate problematic symlinked directories, add `--agentsmd` to disable `AGENTS.md` updates, and treat some path issues as non-fatal warnings.
- Drop legacy `appliesToAnchors` frontmatter and CLI output; code anchors now rely solely on `code-anchors` definitions.

## [v0.12.0] - 2025-12-17

- Unify note + code embeddings and intel graph into a single index, improving semantic linking between notes and code.
- Introduce unified semantic + code search and code-intel graph (anchors/edges), with new CLI commands for code search, overview, analytics, and relatedness (including C# and multi-language support).
- Optimize search and indexing performance via SQL-filtered vector search, batch indexing, adaptive retriever concurrency, and an embedding reuse cache; preserve embeddings across schema rebuilds.
- Make MCP startup asynchronous with readiness-gated tools, fixing init blocking and improving reliability of semantic tools.
- Expand and refine AGENTS/init pipeline: agent-agnostic harness templates, richer code-intel guidance, and persisted agent mode overrides.
- Add lexical prefiltering for notes and adaptive retriever timing to improve result relevance and reduce unnecessary work.
- Breaking: migrate to a unified SQLite schema and reorganized packages (`app`, `vault`, `anchors`, `search`); code-intel and embedding data will be migrated and some CLI code commands have changed.

## [v0.11.0] - 2025-12-12

- BREAKING: `graph file-context`, `graph vault-context`, and MCP `file_context`/`vault_context` now return budgeted, LLM-optimized text output by default (instead of JSON).
- Add code anchor indexing for Go and TypeScript/JavaScript (Tree-sitter), including improved matching (glob/dir anchors, TS import path-tail fallback) and updated CLI/MCP wiring.
- Add `index` command to manage semantic + code indexes together (`--status`, `--rebuild`, `--semantic`, `--code`).
- Improve `file_context` output: directory-aware context, explicit output budgeting (`budgetChars`), frontmatter stubs/blessed-frontmatter surfacing when content is omitted, and expanded linked notes for hubs/MOCs.
- Add optional inclusion of context docs in graph analysis (with cache key support and tests).
- Refine `vault_context` defaults/payload shape (trim components/topAuthority payload, hide components by default).
- Streamline `init` (AGENTS.md Rhizome section generator + templates) and add CLI banner/logo assets.
- Add comprehensive docs covering graph analysis, list/prompt DSL, coderefs, code anchors, and embeddings; add a polyglot integration fixture + integration tests.

## [v0.10.0] - 2025-12-09

- Add `graph file-context` CLI command and MCP `file_context` tool (alias: `note_context`) to return graph + community context for notes and documentation context for code files (linked notes, ancestor `CONTEXT.md`, inferred communities).
- Add optional code reference scanning (configured via `.rhizome.yaml`) to index `[[wikilinks]]` and `@NotePath` mentions in source code; expose `codeRefs` in `files`/`file_context` responses and apply a soft authority boost to referenced notes.
- Support collection-style vaults with `vault add` options (`--root`, `--includes`, `--excludes`, `--links`) and enhanced `vault list`; semantic indexing and MCP caching now respect glob-based includes/excludes.
- Add `graph broken-links`, `graph dead-ends`, and `graph stale` commands to surface missing wikilinks, inbound-only notes, and notes stale by modification time.
- Add `vault_health` MCP tool to return a JSON health report (brokenLinks, staleNotes, deadEnds, suggestedMerges) with configurable thresholds and filters.
- Update `rename` and `move` commands to optionally rewrite code references when code ref scanning is enabled, reporting code ref update counts.
- Wire CLI version to `pkg/version.Version` and set it via GoReleaser ldflags for accurate release reporting.

## [v0.9.0] - 2025-12-08
- Improve `semantic search` to interleave chunk matches across notes and rank notes by average chunk relevance; `--limit` now controls total chunks (default 25).
- Add `semantic find-connections` (alias: `similar`) to discover notes connected to a given note via stored chunk embeddings, with chunk-level context.
- Change MCP `semantic_query` to return per-note groups with aggregate scores and chunk arrays, matching the CLI’s chunk-based search model.
- Add MCP `find_connections` tool to expose embedding-based note connections (with query/match metadata and reasons) to agents.
- Simplify `graph note-context` output by replacing the `related` notes list with a single embedding-based `similarity` score to top community notes.
- BREAKING: Remove `semantic search --chunks` flag and change `--limit` semantics; scripts depending on the old note-level search output may need updates.

## [v0.8.0] - 2025-12-07

- Add opt-in semantic search CLI (`rhizome semantic index/search/similar/status/enable/disable/rebuild`) using OpenAI or local Ollama embeddings
- Wire semantic index into MCP: `note_context` now includes `related` semantic notes; new `semantic_query` tool returns chunk-level matches with text
- Simplify MCP surface: remove `community_detail`, drop daily-note tools, and streamline `vault_context` to a compact summary plus optional `note_context` payloads
- Enhance graph commands: `graph note-context` accepts file arguments instead of `--files` and can include semantically similar notes; `graph vault-context` defaults to concise output with `--all` for full detail
- Improve semantic index UX: progress bar during indexing, `semantic status` for provider/index metadata, deterministic test provider, and automatic gitignore entries for the SQLite index
- Strengthen cache and watcher reliability, including `.obsidianignore`-aware resyncs, better dirty-path tracking, and reduced SQLite lock contention during background updates

## [v0.7.0] - 2025-12-07
- Added `graph vault-context` and `graph note-context` commands to emit JSON vault and per-note graph context (communities, hubs/authorities, neighbors, backlinks, recency).
- Replaced PageRank with HITS hub/authority scores across graph stats, communities, and MCP responses, with CLI output updated to show both hub and authority metrics.
- Turned on multi-hop recency cascading by default for graph analysis (CLI and MCP); use `--recency-cascade=false` or `recencyCascade:false` to opt out. **Default behavior change.**
- Enriched MCP graph tools (`community_list`, `community_detail`) and added `note_context` / `vault_context` tools with authority distributions, recency summaries, bridge strength, weak components, and key-note/MOC detection.
- Parallelized graph build and recency computation, reused cached note metadata (including derived content times), and fixed a Windows watcher deadlock for more reliable, faster runs on large vaults.
- Increased default graph listing limits (e.g., `graph --limit` now 100) and added optional timing output for graph commands and MCP to inspect analysis cost.

## [0.6.2] - 2025-12-06
- Refresh analysis cache providers before using cached backlinks/graph data for more accurate results.
- Prevent the files MCP tool from mutating base `SuppressedTags` when per-call overrides are supplied.
- Reload `.obsidianignore` patterns on crawl/resync so ignore changes apply without restarting.
- Clarify daily note MCP tool description (no longer claims to create missing notes).
- Update `move_notes` MCP tool comment to reflect default backlink rewriting behavior.
- Simplify release script to pass the generated release notes file directly to GoReleaser.

## [0.6.1] - 2025-12-06

- Fix Windows-specific issues (path separators, JSON escaping, permission/error handling) for more reliable behavior on Windows
- Harden file-watcher and cache behavior, including race-condition fixes and real fsnotify-based integration tests
- Improve analysis cache correctness by avoiding caching results when the vault version changes during computation
- Add GitHub Actions CI workflow for linting, unit/integration tests across Linux/macOS/Windows, and multi-OS builds
- Enhance developer tooling with new Makefile targets (`lint`, `integration`, `test_all`) and a more capable release helper script
- Rewrite README into a clearer project landing page with badges, feature overview, command reference, and MCP usage docs

## [v0.6.0] - 2025-12-06

- Add `file` command group so move/rename operations work for both notes and attachments, updating backlinks/embeds by default.
- Improve backlink/graph performance and reliability via analysis memoization and a hardened vault cache with watcher fallback.
- Extend `properties` CLI with `set`, `delete`, and `rename` operations for bulk frontmatter editing (YAML-aware, with dry-run and worker controls).
- Replace MCP tag/property tools with unified `mutate_tags` and `mutate_properties` operations, supporting scoped inputs and dry-run summaries.
- Enhance `prompt` command to optionally emit absolute paths in `<file path="...">` blocks for better downstream tooling.
- Breaking: flip default for `note move --update-backlinks` to `true`; pass `--update-backlinks=false` to skip backlink/embedding rewrites.
