// Package status says in five lines what state a vault is in.
package status

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/app/provideraccess"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// Write reports the state of a vault and only reads. A part that cannot be checked says why on its own
// line, so one problem does not hide the others.
func Write(ctx context.Context, out io.Writer, def obsidian.VaultDefinition, metadata notemeta.Indexer) error {
	root := def.BasePath()
	resolved, err := repoconfig.Load(root)
	if err != nil {
		return err
	}
	index, state := indexSummary(ctx, def, resolved, metadata)
	for _, line := range [][2]string{
		{"Vault", root},
		{"Setup", setupSummary(ctx, root)},
		{"Index", index},
		{"Search", searchSummary(ctx, resolved, state)},
		{"Runtime", runtimeSummary(ctx, root)},
	} {
		fmt.Fprintf(out, "%-9s%s\n", line[0], line[1])
	}
	return nil
}

func setupSummary(ctx context.Context, root string) string {
	err := initactions.Run(initactions.RunOptions{Dir: root, Check: true, Env: vaultconfig.FromContext(ctx), Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard})
	switch {
	case errors.Is(err, initactions.ErrChangesPending):
		return "`rzm init` has changes to make; `rzm init --check` lists them"
	case err != nil:
		return "not checked: " + err.Error()
	}
	return "up to date"
}

// indexState is what the index means for search.
type indexState struct {
	readable, embeddingsPending bool
	notes, code                 int
}

func indexSummary(ctx context.Context, def obsidian.VaultDefinition, resolved repoconfig.Resolved, metadata notemeta.Indexer) (string, indexState) {
	store, err := semdb.OpenReadOnlyExisting(repoconfig.UnifiedIndexPath(def.BasePath(), resolved.Code.IndexPath), ctx, sqliteutil.Options{})
	if errors.Is(err, os.ErrNotExist) {
		return "none yet; run `rzm index`", indexState{}
	}
	if err != nil {
		return "not readable: " + err.Error(), indexState{}
	}
	defer func() { _ = store.Close() }()
	fresh, err := indexing.CheckFreshness(ctx, def, resolved, metadata, store)
	if err != nil {
		return "not checked: " + err.Error(), indexState{}
	}
	state := indexState{readable: true, embeddingsPending: fresh.EmbeddingsPending, notes: fresh.Notes, code: fresh.Code}
	held := fmt.Sprintf("notes: %d, code files: %d", fresh.Notes, fresh.Code)
	switch {
	case fresh.Changed > 0:
		return fmt.Sprintf("%s, changed since the last index: %d; run `rzm index`", held, fresh.Changed), state
	case fresh.Unfinished:
		return held + "; some index work is still waiting, so run `rzm index`", state
	}
	return held + ", changed since the last index: none", state
}

func searchSummary(ctx context.Context, resolved repoconfig.Resolved, index indexState) string {
	var on, working, problems, failing []string
	unusable := ""
	code, _ := resolved.CodeEmbeddingsFor(resolved.NoteEmbeddings)
	code.Enabled = code.Enabled && resolved.Code.Enabled
	for _, part := range []struct {
		name   string
		domain embsqlite.Domain
		cfg    embeddings.Config
		held   int
	}{{"notes", embsqlite.Notes, resolved.NoteEmbeddings, index.notes}, {"code", embsqlite.Code, code, index.code}} {
		if !part.cfg.Enabled {
			continue
		}
		stored, err := embeddingProviderProblem(ctx, part.cfg)
		if err != nil {
			failing = append(failing, part.name)
			problems = append(problems, err.Error())
			continue
		}
		if index.readable && part.held > 0 {
			err := embsqlite.ValidateExisting(ctx, embsqlite.File(part.cfg.IndexPath), part.domain, stored)
			// Waiting work is why there are none yet, and a plain run finishes it.
			if errors.Is(err, embeddings.ErrNotEmbedded) && !index.embeddingsPending {
				unusable = cmp.Or(unusable, "the index has no embeddings yet")
			} else if err != nil && !errors.Is(err, embeddings.ErrNotEmbedded) {
				unusable = "the index has other embeddings (" + err.Error() + ")"
			}
		}
		working = append(working, part.name)
		on = append(on, strings.TrimSpace(part.cfg.Provider+" "+part.cfg.Model))
	}
	textOnly := strings.Join(slices.Compact(problems), "; ")
	if len(on) == 0 {
		if textOnly == "" {
			textOnly = "semantic search is off in .rhizome/config.yml"
		}
		return "text only: " + textOnly
	}
	summary := fmt.Sprintf("semantic (%s)", strings.Join(slices.Compact(on), ", "))
	if len(failing) > 0 {
		summary += fmt.Sprintf(" for %s; text only for %s: %s", working[0], failing[0], textOnly)
	}
	switch {
	case !index.readable:
		summary += "; it needs the index"
	case unusable != "":
		// A plain run embeds only what changed. A rebuild embeds the rest and keeps what was paid for.
		summary += "; " + unusable + ", so run `rzm index --rebuild`"
	case index.embeddingsPending:
		summary += "; some text has no embeddings yet, so run `rzm index`"
	}
	return summary
}

// embeddingProviderProblem checks what this computer has, and returns what an index made with it would
// record. It sends nothing and, unlike an index run, does not start Ollama or pull its model.
func embeddingProviderProblem(ctx context.Context, cfg embeddings.Config) (embeddings.IndexMetadata, error) {
	if strings.EqualFold(strings.TrimSpace(cfg.Provider), "ollama") && embeddings.OllamaEndpointIsLocal(cfg.Endpoint) && !embeddings.OllamaInstalled() {
		return embeddings.IndexMetadata{}, errors.New(embeddings.FormatOllamaEnsureError(embeddings.ErrOllamaNotInstalled, cfg.Model))
	}
	providerCfg, err := provideraccess.Default().EmbeddingConfig(vaultconfig.FromContext(ctx), cfg, "")
	if err != nil {
		return embeddings.IndexMetadata{}, err
	}
	provider, err := embeddings.NewProvider(providerCfg)
	if err != nil {
		return embeddings.IndexMetadata{}, err
	}
	if closer, ok := provider.(io.Closer); ok {
		_ = closer.Close()
	}
	return embeddings.MetadataForProvider(provider, providerCfg), nil
}

func runtimeSummary(ctx context.Context, root string) string {
	_, health, err := appruntime.LiveManifest(ctx, root)
	switch {
	case errors.Is(err, appruntime.ErrNoRuntime):
		return "not running"
	case err != nil:
		return "not checked: " + err.Error()
	}
	return fmt.Sprintf("running (pid %d, %s), %s", health.PID, health.Version, indexing.LaneSummary(health.Lane))
}
