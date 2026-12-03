## pkg/vault/repoconfig

Typed repository YAML, workflow state, global CLI preferences, vault selection, and resolved subsystem settings. `config.Env` supplies host paths and environment lookup; each `Vault` owns its environment rather than changing process globals.

`Load` reads one local document, and `FromLocal` produces a `Resolved` snapshot for code indexing, note/code embeddings, graph, file context, and budget. `ValidateFor` rejects cross-vault snapshot injection. Runtime configuration changes are explicit reloads; derived access performs no file I/O.

Unknown YAML keys survive typed saves; malformed YAML, trailing documents, and wrong known-field types remain errors. A save whose output would not load, such as an alias left without its replaced anchor, fails without replacing the file. Full-file saves reread and merge current disk state, use two spaces, retain existing modes, and skip byte-identical replacements. Source-preserving publication uses `pkg/fileio`. A load never writes. Only init performs the bounded retired workflow migration.

Partial graph, code, and embedding setters load and edit under `UpdateLocalConfig`'s shared lock. Full `SaveLocalConfig` replaces modeled values. Background source-include reconciliation and init publication share the same lock; a partial setter must not save a snapshot loaded before taking it.

Saving loaded config with unchanged workflow settings preserves authored workflow bytes without reserializing, including runtime-pin-only updates. Changed workflows still persist when the main config is unchanged.

Desktop provider settings use `PatchCliConfigValues` for private user-global `env` and `provider_access` edits. It changes only the requested scalar entries in the original YAML tree, preserving unknown root/nested fields and comments. Nil removes an entry. The native caller holds its existing global lock; writes are atomic with mode `0600`, and malformed or multiple documents are rejected without rewriting. Errors never include credential values.

The user configuration's `tasks:` section (`TasksUserConfig`) holds one person's scheduled-task settings on this machine ([[scheduled-tasks|SPEC-0127]] US10), keyed by canonical Git common directory. `UpdateTasksRepository` edits one repository's entry through `UpdateCliConfig`, removes an entry left empty, and drops an empty section; `pkg/app/tasks` owns what the fields mean.
