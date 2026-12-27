package cmd

import (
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
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
)

func registerStatusFamily(rootCmd *cobra.Command) {
	options := &vaultCommandOptions{root: rootCmd}
	statusCmd := &cobra.Command{
		Use:     "status",
		Aliases: []string{"doctor", "health"},
		Short:   "Show whether setup, the index, search and the runtime are in order",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			def, err := options.indexScopeVault(cmd)
			if err != nil {
				return err
			}
			return writeStatus(cmd.Context(), cmd.OutOrStdout(), def)
		},
	}
	statusCmd.Flags().StringVarP(&options.vaultName, "vault", "v", "", "vault name (uses the current folder's vault if unset)")
	rootCmd.AddCommand(statusCmd)
}

// writeStatus only reads. A part that cannot be checked says why on its own
// line, so one problem does not hide the others.
func writeStatus(ctx context.Context, out io.Writer, def obsidian.VaultDefinition) error {
	root := def.BasePath()
	resolved, err := repoconfig.Load(root)
	if err != nil {
		return err
	}
	index, state := indexSummary(ctx, def, resolved)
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
type indexState struct{ readable, embeddingsPending bool }

func indexSummary(ctx context.Context, def obsidian.VaultDefinition, resolved repoconfig.Resolved) (string, indexState) {
	store, err := semdb.OpenReadOnlyExisting(repoconfig.UnifiedIndexPath(def.BasePath(), resolved.Code.IndexPath), ctx, sqliteutil.Options{})
	if errors.Is(err, os.ErrNotExist) {
		return "none yet; run `rzm index`", indexState{}
	}
	if err != nil {
		return "not readable: " + err.Error(), indexState{}
	}
	defer func() { _ = store.Close() }()
	metadata, err := newNoteMetadataIndexer()
	if err != nil {
		return "not checked: " + err.Error(), indexState{}
	}
	fresh, err := indexing.CheckFreshness(ctx, def, resolved, metadata, store)
	if err != nil {
		return "not checked: " + err.Error(), indexState{}
	}
	state := indexState{readable: true, embeddingsPending: fresh.EmbeddingsPending}
	held := fmt.Sprintf("notes: %d, code files: %d", fresh.Notes, fresh.Code)
	switch {
	case fresh.Changed > 0:
		return fmt.Sprintf("%s, changed since the last index: %d; run `rzm index`", held, fresh.Changed), state
	case fresh.Unfinished:
		return held + "; the last index did not finish, so run `rzm index`", state
	}
	return held + ", changed since the last index: none", state
}

func searchSummary(ctx context.Context, resolved repoconfig.Resolved, index indexState) string {
	var on, working, problems, failing []string
	code, _ := resolved.CodeEmbeddingsFor(resolved.NoteEmbeddings)
	code.Enabled = code.Enabled && resolved.Code.Enabled
	for _, part := range []struct {
		name string
		cfg  embeddings.Config
	}{{"notes", resolved.NoteEmbeddings}, {"code", code}} {
		if !part.cfg.Enabled {
			continue
		}
		if err := embeddingProviderProblem(ctx, part.cfg); err != nil {
			failing = append(failing, part.name)
			problems = append(problems, err.Error())
			continue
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
	case index.embeddingsPending:
		summary += "; some text has no embeddings yet, so run `rzm index`"
	}
	return summary
}

// embeddingProviderProblem checks what this computer has. It sends nothing and,
// unlike an index run, does not start Ollama or pull its model.
func embeddingProviderProblem(ctx context.Context, cfg embeddings.Config) error {
	if strings.EqualFold(strings.TrimSpace(cfg.Provider), "ollama") && embeddings.OllamaEndpointIsLocal(cfg.Endpoint) && !embeddings.OllamaInstalled() {
		return errors.New(embeddings.FormatOllamaEnsureError(embeddings.ErrOllamaNotInstalled, cfg.Model))
	}
	providerCfg, err := provideraccess.Default().EmbeddingConfig(vaultconfig.FromContext(ctx), cfg, "")
	if err != nil {
		return err
	}
	provider, err := embeddings.NewProvider(providerCfg)
	if closer, ok := provider.(io.Closer); ok && err == nil {
		_ = closer.Close()
	}
	return err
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
