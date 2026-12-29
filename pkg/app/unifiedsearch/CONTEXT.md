## pkg/app/unifiedsearch

Shared application search orchestration for CLI and adapters: provider/store bootstrap, effective profiles, seed handling, intent inference, source assessment, answer assembly, and continuation. The planner constructs the complete production search service; this package injects presentation through the packer interface.

- **Entry points**: `Execute` (every caller: CLI, MCP, HTTP, agent code mode, GraphQL `NoteSearcher`), `Run`, `ResolveEffectivePolicy`, `ResolveSeedHandles`, `NormalizeQueryInputs`, `MergeSeedTokens`
- **Key invariant**: `cmd` owns terminal rendering; this package owns retrieval planning, ranking inputs, and conversion into `pkg/app/answer` packets. Adapters hydrate only the page `Execute` returns.
- **Provider lifetime**: factory-created providers register optional closers before store setup and close on every failed run or successful result cleanup. Matching code/note configurations reuse one provider before a second factory is called. Injected providers remain borrowed.
- **Text fallback**: a missing provider, or an index without embeddings, searches by text with a `semantic_unavailable` warning. No index at all is `ErrNoIndex`, because only note file names could match. A provider or model mismatch still fails.
- **Runtime ownership**: `Run` opens providers and stores directly from `Options` or uses injected ones. This package must not import `oneshotruntime`, `bootstrap`, or `mcp` (they depend on the MCP adapter, which calls `Execute`).
- **Intent**: `Execute` uses the explicit intent input, else a mode shared by all query inputs, else `search`; `Result.Intent` is the intent that ran after target repair and is what `ApplicationResult.Request.Intent` reports.
- **Key invariant**: multiple queries should stay focused facets of one task; fan out bounded work, then merge into one answer rather than encouraging a single compound prompt.
- **Key invariant**: canonical NodeRef fields are adapted as source provenance after ranking; answer assembly must not do retrieval or live ontology projection. Canonical code-source identity keys anchor-backed hits by anchor ID rather than FQN alone (keeping distinct symbols, owners, and doc-only file citations separate), while `DedupeCanonicalSources` and `AggregateFacets` alias a single-symbol rolled-up module to its unique concrete symbol unless a real or multi-symbol module claims that anchor, and alias a bare lexical `doc_section` Markdown heading to its unique ontology-backed heading at the same path and source locator while preserving the strongest score and catalog/typed metadata. `CanonicalizeSources` and `CoalesceNoteResults` owner-coalesce only whole-note results (`NodeRef == nil` or `NOTE`) so distinct heading byte locations, embedded nodes, and typed records stay distinct.
- **Diagnostics**: raw/explain state must describe the same run inputs; adapters assemble stage-local trace data without changing ranking, warnings, packing, or answer selection.
- **Continuation**: membership identity excludes page and body presentation budgets, while cursor validation separately binds committed composite index generation, candidate bound, and canonical ordered-source digest. Generation reads bracket query execution so indexing cannot publish a torn result as current; a mid-search generation change returns `ErrIndexChanged` on a first-page request and wraps `ErrCursorStale` only when a continuation token was supplied. The opaque v2 cursor uses lossless zlib compression before base64 encoding, preserving exact query-vector values while reducing response-budget overhead. Existing uncompressed v2 tokens remain readable. Encoded input is capped at 1 MiB and decompressed JSON at 4 MiB to support the permitted 16-query, two-vector, 4096-component shape; malformed or oversized compressed payloads fail before retrieval.
- **Assessment**: adapters consume typed target resolution, primary/supporting eligibility, relevance, roles, availability, and the pure answer response. A populated role or nearest-neighbor score alone cannot establish high confidence.

### Deep docs

- [[search-answer-workflow]]
- [[search-quality-evaluation-corpus]]
- [[unified-search-answer-architecture]]
- [[search-diagnostics-explain-architecture]]
- [[Search (Hub)]]
- [[Search - Answer engine packets]]
