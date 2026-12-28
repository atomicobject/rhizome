## Semantic embeddings spine

Queries persisted chunk embeddings for retrieval and similar-note consumers.

- **Entry points**: Searcher, QueryEmbedder, QueryEmbeddingMemo, RecentQueries, type surveys, and read-only note retrieval.
- **Boundary**: query execution does not import pkg/embedindex. Index planners, provider lanes, chunk reuse, and writeback producers belong there. Ontology owns source body partitioning, anchors owns code-span extraction, and the embeddings leaf owns persisted chunk labels.
- **Catalog identity**: ontology chunks require current catalog identity. Visible and supplemental root regions query separate pre-limit partitions; owner grouping preserves fair interleaving.
- **Section positions**: ordered section IDs use start-byte and section-ID order with a request-local path cache. A missing section keeps its note-level fallback.
- **Query vectors**: one request memo shares each complete same-text code/note pair across facets and continuation pages. Within that memo, the computing caller owns the attempt. Followers cancel independently and may retry after that caller ends. Failures remain uncached, provider causes survive sibling cancellation, and every returned or snapshotted vector is copied.
- **Recent queries**: a long-lived runtime wraps its provider in `RecentQueries`, which keeps the vectors of the last 128 exact query texts across requests, in memory only. It belongs to one provider instance, so a changed configuration starts empty. Overlapping searches share a call per exact text. Each caller can leave independently. When the last caller leaves, the runtime cancels the call and ignores any late answer. Errors and unusable vectors stay out of the cache. Indexing must use the provider underneath.

### Deep docs

- [[Embeddings (Hub)]]
- [[unified-search-answer-architecture]]
