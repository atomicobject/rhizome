## Embedding indexing

Owns note, code, and ontology chunk planning, hash-addressed reuse, provider execution, compatible runtime lanes, and batched writeback producers.

- **Entry points**: Syncer, NoteSyncer, OntologyNodeSyncer, prepared pipelines, NewRuntime, Runtime.EnsureLane, and PolicyFor.
- **Writer contract**: application composition supplies one queued writer. Producers batch before submitting and drain explicit barriers before freshness publication. The concrete writer does not import embedindex.
- **Reuse and retries**: chunk hashes authorize reuse. Changed hashes retire current-vector metadata and sidecars transactionally. Provider failure leaves the current hash eligible for retry; reversion may use a retained hash-addressed vector. Old stranded publications require rzm index --rebuild.
- **Lane compatibility**: provider/model/endpoint/dimensions identify shared nodes. Provider defaults and runtime policy control packing and concurrency; persisted vault config supplies no lane caps. Node sharing changes execution, while source ownership and writeback attribution remain explicit.
- **Provider lifetime**: lanes borrow providers. The application factory closes optional provider caches only after nodes drain, including distinct compatible providers sharing a node.
- **Ready work.** Each prepared pipeline and the shared node pause intake when either queued text count or bytes reach one wave (one full request per provider slot). Each threshold is capped at 16,384 texts or 32 MiB respectively, with room for at least one complete request. A whole owner or submission can cross the threshold. Keep the handoff channels unbuffered so work cannot bypass these limits.
- **Shutdown.** Closing the shared node rejects submissions still waiting for admission and drains accepted work. Keep result handling and cancellation active while intake is paused.
- **Derived cancellation**: note, code, and ontology computation stop queued texts and allow in-flight calls five seconds to return vectors before cancelling them, including partial owners and partially cancelled shared requests. A shared call stays wanted while any submitter remains active. Live publication caches unpublished results through the writer lane; successful code publication updates its hash cache in the existing transaction.
- **Note planning**: source loading and metadata batching have separate helpers. Metadata acknowledgements also select the planning context so a failed earlier batch cannot strand queued notes. Planning joins workers and metadata batching, then flushes the queued metadata barrier before returning. SourceHighWater controls skip decisions; LastSync is diagnostic.
- **Content ownership**: ontology partitions source body parts, anchors extracts source spans, and markdownsyntax owns rune-overlap splitting. Indexing and query share persisted labels through the embeddings leaf. Query packages do not import embedindex.
- **Diagnostics**: preparation records planned/reused work; ontology embedded counts advance after provider success. Compute performs no durable writes. Chunk, vector, and state publication keep owning phases.
- **Complete derived plans**: note and code prepared pipelines pack to configured request caps until preparation closes. `FlushOnSubmit` flushes their final packet at the shared physical node without the streaming coalescing delay. Explicit batch caps and node concurrency stay in force. Results retain their source path for member-scoped publication; note cleanup accepts surviving paths.
- **Ontology execution**: `ComputeDerived` owns bounded slice scheduling and retains successful slices after a sibling fails. Shared-node slices use the node’s concurrency, subject to a lower explicit syncer limit. Direct-provider slices make one gated physical call; compatible shared nodes retain their own batching. Code writeback producers submit batched items through the queue and drain before freshness publication.

### Deep docs

- [[Search - Semantic embedding sync invariants]]
- [[semantic-runtime-lane-policy]]
- [[Embeddings - indexing pipeline]]

## SPEC-0133 boundary, last verified 2026-11-06

**Structural source ownership (SPEC-0133).** Providers emit schema-free owner/value trees; ontology prepares each captured host once and alone selects catalog/search owners. RECORD semantic chunks include selected scalar fields and own unbound scalar leaves, excluding selected descendants and sibling evidence. Empty/null/container presence is persisted without Markdown normalization. A RECORD host change forces rebinding of the declared RECORD source set, including previously unresolved references; full/indexed refreshes use the existing atomic publication. Materialization version 19 invalidates prior derived state.

Native chunk planning covers every selected RECORD, including globally selected children without a parent contains field. Such children use the prepared semantic parent; their evidence remains excluded from the parent chunk. Chunk preparation applies the hosts' indexed record context in one batched catalog read, and touched RECORD hosts expand to their whole source set, so positional titles match the catalog in full and incremental runs.
