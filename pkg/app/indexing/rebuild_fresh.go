package indexing

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// PrepareFreshRebuild clobbers the current SQLite index database so the next
// indexing pass recreates every domain from scratch. Callers must hold the
// vault's index lock; selecting --rebuild is the operator's authorization to
// remove the database and its WAL/SHM sidecars.
//
// The paid embedding vectors survive in the new database unless
// discardEmbeddings is set, so unchanged text is not sent to the provider again.
// An old database that cannot be read never stops the rebuild.
//
// It refuses while a vault runtime is live: the database must never be
// unlinked under an open handle, so a rebuild stops the runtime first
// (SPEC-0104 US2).
func PrepareFreshRebuild(ctx context.Context, vaultPath string, discardEmbeddings bool) error {
	paths, codeDimensions, err := fullRebuildPaths(vaultPath)
	if err != nil {
		return err
	}
	return replaceIndexes(ctx, vaultPath, paths, codeDimensions, discardEmbeddings)
}

func replaceIndexes(ctx context.Context, vaultPath string, paths []string, codeDimensions int, discardEmbeddings bool) error {
	if err := refuseRebuildUnderLiveRuntime(vaultPath); err != nil {
		return err
	}
	for _, path := range paths {
		fmt.Fprintf(os.Stderr, "Indexes: clobbering %s for full rebuild\n", path)
		salvage, err := indexstore.Clobber(ctx, path, codeDimensions, discardEmbeddings)
		if err != nil {
			err = fmt.Errorf("prepare full rebuild at %s: %w", path, err)
			if !discardEmbeddings {
				err = fmt.Errorf("%w\nNo embeddings were lost. Fix the cause and rerun, or add --discard-embeddings to pay for every embedding again", err)
			}
			return err
		}
		fmt.Fprintln(os.Stderr, "Indexes: "+describeSalvage(salvage, discardEmbeddings))
	}
	fmt.Fprintln(os.Stderr, "Indexes: rebuilding from scratch")
	return nil
}

// RunFreshRebuild replaces the index as PrepareFreshRebuild does and fills the new
// one with run. Without a configured size, only the provider's response to new code
// text shows that the kept code vectors are of a former one. Keeping them must not
// fail the rebuild, so it then starts over with those of the provider's size.
func RunFreshRebuild(ctx context.Context, vaultPath string, discardEmbeddings bool, run func() error) error {
	if err := PrepareFreshRebuild(ctx, vaultPath, discardEmbeddings); err != nil {
		return err
	}
	err := run()
	var mismatch *embsqlite.DimensionMismatchError
	if discardEmbeddings || !errors.As(err, &mismatch) {
		return err
	}
	paths, codeDimensions, configErr := fullRebuildPaths(vaultPath)
	if configErr != nil || codeDimensions > 0 {
		return err
	}
	fmt.Fprintf(os.Stderr, "Indexes: the provider's embedding size for code changed from %d to %d; starting over without the code embeddings of the old size\n", mismatch.Want, mismatch.Have)
	if err := replaceIndexes(ctx, vaultPath, paths, mismatch.Have, false); err != nil {
		return err
	}
	return run()
}

func describeSalvage(salvage indexstore.Salvage, discardEmbeddings bool) string {
	switch {
	case discardEmbeddings:
		return "discarded all embeddings"
	case salvage.SetAside != "":
		return fmt.Sprintf("kept %d embeddings; the old index could not be read (%v) and is now at %s. To recover its embeddings, fix the cause, put it and its -wal file in place of the new index and its -wal and -shm files, and rebuild again. Otherwise delete it", salvage.Kept, salvage.Unread, salvage.SetAside)
	case salvage.Unread != nil && salvage.Kept == 0:
		return fmt.Sprintf("no embeddings could be kept: %v", salvage.Unread)
	case salvage.Unread != nil:
		return fmt.Sprintf("kept %d embeddings; part of the old index could not be read: %v", salvage.Kept, salvage.Unread)
	default:
		return fmt.Sprintf("kept %d embeddings", salvage.Kept)
	}
}

func refuseRebuildUnderLiveRuntime(vaultPath string) error {
	manifest, err := appruntime.ReadManifest(vaultPath)
	if err != nil {
		// No manifest, or an unreadable one: no runtime to protect.
		return nil
	}
	if manifest.PID <= 0 || manifest.PID == os.Getpid() || !indexlock.PIDExists(manifest.PID) {
		return nil
	}
	return fmt.Errorf(
		"a vault runtime (pid %d, %s) has this index open; stop it with `rzm stop` before rebuilding",
		manifest.PID, manifest.Mode,
	)
}

// fullRebuildPaths returns the databases to replace, and the vector size configured
// for code or zero.
func fullRebuildPaths(vaultPath string) (paths []string, codeDimensions int, err error) {
	resolved, err := repoconfig.Load(vaultPath)
	if err != nil {
		return nil, 0, err
	}
	embCfg, codeCfg := resolved.NoteEmbeddings, resolved.Code
	codeEmbCfg, _ := resolved.CodeEmbeddingsFor(embCfg)

	embCfg.IndexPath = repoconfig.UnifiedIndexPath(vaultPath, embCfg.IndexPath)
	codeCfg.IndexPath = repoconfig.UnifiedIndexPath(vaultPath, codeCfg.IndexPath)
	codeEmbCfg.IndexPath = repoconfig.UnifiedIndexPath(vaultPath, codeEmbCfg.IndexPath)

	unique := map[string]struct{}{}
	add := func(path string) {
		if path == "" {
			return
		}
		unique[filepath.Clean(path)] = struct{}{}
	}

	add(embCfg.IndexPath)
	add(codeCfg.IndexPath)
	add(codeEmbCfg.IndexPath)

	paths = make([]string, 0, len(unique))
	for path := range unique {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, codeEmbCfg.Dimensions, nil
}
