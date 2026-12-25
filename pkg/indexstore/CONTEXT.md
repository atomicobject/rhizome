## pkg/indexstore

`Open` is the singular high-level configured index opener. Pass a preloaded code configuration plus explicit ReadOnly/ReadWrite authority and create/repair, optional vault, enablement, context, lock, and pool policy. A nil config resolves repository settings at this boundary.

Missing optional paths or absent existing indexes return nil. Config, access, schema, and repair errors propagate. Callers own cleanup. Embedding repair attempts preservation and never unlinks a live database or suppresses a failed repair.

`Clobber` replaces a closed index database for `rzm index --rebuild`. Besides it, only `rzm new-worktree` removes one, in the target worktree. It carries the paid embedding vectors into the new file, checks each row, treats a damaged old file as nothing to keep, sets aside one that something else kept it from reading, and swaps with one rename so an interrupted call loses no vector. A new table or column that holds paid vectors must be added to its sources.

Low-level schema/domain construction stays in the store packages. Keep this owner neutral: it must not import application orchestration.

ReadOnly uses OpenReadOnlyExisting and rejects create, repair, and write-lock selection. Missing existing indexes remain absent; incompatible schemas return indexing guidance without migration or recovery. ReadWrite is reserved for indexing, runtime writers, metadata/graph maintenance, and commands that explicitly index files.
