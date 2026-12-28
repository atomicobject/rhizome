package unifiedsearch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/atomicobject/rhizome/pkg/app/provideraccess"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"

	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// ErrNoIndex stops a search that could only match note file names, because its
// "no matches" would read as an answer.
var ErrNoIndex = errors.New("this checkout has no index yet: run `rzm index`, or read the files directly")

type searchResources struct {
	noteProvider, codeProvider embeddings.Provider
	codeStore                  *embsqlite.CodeStore
	intelStore                 *semdb.Store
	config                     repoconfig.Resolved
	// warnings says why the run falls back to text search.
	warnings []search.Warning
	cleanups *cleanupStack
}

// openSearchResources owns all request-lifetime handles and validates query-only
// metadata before returning any usable providers or indexes.
func openSearchResources(ctx context.Context, opts Options) (searchResources, error) {
	// Root search owns direct provider/store construction, not an agent JSON
	// runtime, so flags cannot become a second, implicit runtime-policy switch.
	// These are the capabilities oneshotruntime.UnifiedSearchPlan declares; they
	// stay inline because oneshotruntime and bootstrap import the MCP adapter,
	// which now calls Execute from this package.
	usesVectorProvider := opts.UseVector
	usesIntelStore := opts.UseIntel || opts.UseRefs || opts.UseVector

	cleanups := &cleanupStack{}
	fail := func(err error) (searchResources, error) {
		cleanups.Close()
		return searchResources{}, err
	}

	var (
		codeStore    *embsqlite.CodeStore
		noteProvider = opts.NoteProvider
		noteCfg      = opts.NoteProviderConfig
		codeProvider = opts.CodeProvider
		intelStore   = opts.IntelStore
	)

	// Without embeddings or a provider there is still text to search. An index
	// embedded by another model still fails below: its owner has to choose.
	// A plain index run embeds only what changed, so it adds none to notes indexed while search was off.
	const notEmbedded = "there are no embeddings yet; run `rzm index --rebuild`"
	var warnings []search.Warning
	var textOnlyKinds, textOnlyReason string
	var resolved repoconfig.Resolved
	textOnly := func(kind, reason string) {
		if kind == "code" && !resolved.Code.Enabled {
			return
		}
		if reason == textOnlyReason {
			kind, warnings = textOnlyKinds+" and "+kind, warnings[:len(warnings)-1]
		}
		textOnlyKinds, textOnlyReason = kind, reason
		warnings = append(warnings, search.Warning{Code: "semantic_unavailable", Kind: "index_state", Source: "unifiedsearch", Message: "searched " + kind + " by text only: " + reason})
	}

	if usesVectorProvider && opts.EmbCfg.Enabled {
		if _, err := os.Stat(opts.EmbCfg.IndexPath); os.IsNotExist(err) {
			return fail(ErrNoIndex)
		}
	}
	if usesVectorProvider && opts.EmbCfg.Enabled {
		provider, providerCfg, err := provideraccess.Default().NewEmbeddings(vaultconfig.FromContext(ctx), opts.EmbCfg, opts.ProviderAPIKey)
		if err != nil {
			textOnly("notes", err.Error())
		} else {
			noteProvider = provider
			noteCfg = providerCfg
			if closer, ok := provider.(io.Closer); ok {
				cleanups.Add(func() { _ = closer.Close() })
			}
			err := embsqlite.ValidateExisting(ctx, embsqlite.File(opts.EmbCfg.IndexPath), embsqlite.Notes, embeddings.MetadataForProvider(provider, providerCfg))
			if errors.Is(err, embeddings.ErrNotEmbedded) {
				noteProvider = nil
				textOnly("notes", notEmbedded)
			} else if err != nil {
				return fail(fmt.Errorf("semantic index metadata mismatch at %s: %w", opts.EmbCfg.IndexPath, err))
			}
		}
	}
	if opts.Config != nil {
		resolved = *opts.Config
		if err := resolved.ValidateFor(opts.VaultPath); err != nil {
			return fail(err)
		}
	} else {
		var err error
		resolved, err = repoconfig.Load(opts.VaultPath)
		if err != nil {
			return fail(err)
		}
	}
	codeEmbCfg, _ := resolved.CodeEmbeddingsFor(opts.EmbCfg)

	if codeProvider == nil && usesVectorProvider && codeEmbCfg.Enabled {
		if _, statErr := os.Stat(codeEmbCfg.IndexPath); statErr == nil {
			providerCfg, err := provideraccess.Default().EmbeddingConfig(vaultconfig.FromContext(ctx), codeEmbCfg, opts.ProviderAPIKey)
			// Reuse the note provider when configs match so one search request
			// does not create duplicate provider clients/rate-limit buckets for
			// code and note embeddings.
			if err == nil && noteProvider != nil && providerConfigsMatch(providerCfg, noteCfg) {
				codeProvider, providerCfg = noteProvider, noteCfg
			} else if err == nil {
				codeProvider, err = embeddings.NewConfiguredProvider(vaultconfig.FromContext(ctx), providerCfg)
				if closer, ok := codeProvider.(io.Closer); ok && err == nil {
					cleanups.Add(func() { _ = closer.Close() })
				}
			}
			if err != nil {
				codeProvider = nil
				textOnly("code", err.Error())
			} else {
				codeMetadata := embeddings.MetadataForProvider(codeProvider, providerCfg)
				codeStore, err = embsqlite.OpenCode(ctx, embsqlite.File(codeEmbCfg.IndexPath), embsqlite.Options{Access: embsqlite.ReadExisting, Dimensions: codeMetadata.Dimensions, Metadata: &codeMetadata})
				var metaErr embeddings.MetadataError
				switch {
				case err == nil:
					cleanups.Add(func() { _ = codeStore.Close() })
				case errors.Is(err, embeddings.ErrNotEmbedded):
					codeProvider, codeStore = nil, nil
					textOnly("code", notEmbedded)
				case errors.As(err, &metaErr):
					return fail(fmt.Errorf("code embeddings metadata mismatch at %s: %w", codeEmbCfg.IndexPath, metaErr))
				default:
					return fail(fmt.Errorf("open code embeddings index: %w", err))
				}
			}
		}
	}
	codeCfg := resolved.Code
	if intelStore == nil && codeCfg.IndexPath != "" && usesIntelStore {
		requireEnabled := codeCfg.Enabled
		if opts.EmbCfg.Enabled || codeEmbCfg.Enabled {
			requireEnabled = false
		}
		if !requireEnabled || codeCfg.Enabled {
			indexPath := repoconfig.UnifiedIndexPath(opts.VaultPath, codeCfg.IndexPath)
			if _, statErr := os.Stat(indexPath); statErr == nil {
				store, err := semdb.OpenReadOnlyExisting(indexPath, ctx, sqliteutil.Options{})
				var newer *migration.ErrFutureSchema
				if errors.As(err, &newer) {
					return fail(newer)
				}
				if err != nil {
					return fail(fmt.Errorf("open search index (run `rzm index` to update it): %w", err))
				}
				intelStore = store
				cleanups.Add(func() { _ = store.Close() })
			} else if os.IsNotExist(statErr) {
				return fail(ErrNoIndex)
			} else {
				return fail(statErr)
			}
		}
	}

	return searchResources{noteProvider: noteProvider, codeProvider: codeProvider, codeStore: codeStore, intelStore: intelStore, config: resolved, warnings: warnings, cleanups: cleanups}, nil
}
