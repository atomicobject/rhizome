## pkg/embeddings

Embedding providers, vector contracts, chunking and content-hash caching. Index producers live in `pkg/embedindex`; query execution lives in `pkg/search/semantic`.

- `Provider` supplies `EmbedTexts` and `Dimensions`; `NewProviderForConfig` resolves configuration with an injected environment. Production callers go through `pkg/app/provideraccess`, which chooses a direct key, the team session (`ProviderConfig.Managed`), or the legacy bundle and builds with `NewConfiguredProvider`. This package never reads the session store; managed Voyage rules live in the [search note](../../docs/reference/subsystems/search.md).
- `ForQuery` marks the context of a request that embeds a search query. Voyage with a direct key then gives up on the first failure to connect, because search answers without the vector. Indexing must not set it: its retries keep one failed lookup from ending an index run.
- `sqlite.OpenNotes` and `sqlite.OpenCode` use one shared engine with typed note/code adapters. Every open declares `ReadExisting` or `WriteIndex` and an owned file or borrowed database.
- Provider, model and dimensions bind an index. Queries never migrate or repair it. Paid cache, independent sync visibility and transactional recovery survive domain rebuilds.

### Deep docs

- [[Embeddings (Hub)]]
- [[stores]]
