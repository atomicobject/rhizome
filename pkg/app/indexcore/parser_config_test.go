package indexcore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestParserConfigurationMissingStampReparsesExistingCodeOnceAndSurvivesFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src/pkg"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/pkg/util.py"), []byte("def answer():\n    return 42\n"), 0600))
	configure := func(roots []string) {
		t.Helper()
		require.NoError(t, f.writer.Close())
		f.request.CodeConfig.Enabled = true
		f.request.CodeConfig.PythonRoots = roots
		f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{VaultPath: f.root, CodeCfg: f.request.CodeConfig, Store: f.store, IncludeIndexers: true, WriteAccess: true})
		f.writer = indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
		t.Cleanup(func() { _ = f.writer.Close() })
	}
	configure([]string{"src"})
	// Simulate an index written before parser hashes were recorded.
	f.publish(t, f.request)
	var fqn string
	require.NoError(t, f.store.DB().QueryRow(`SELECT fqn FROM symbols WHERE file='src/pkg/util.py' AND kind='func'`).Scan(&fqn))
	require.Equal(t, "pkg.util.answer", fqn)

	// Change Python root on an unstamped index: missing stamp cannot prove the
	// existing symbols match, so existing code must reparse once.
	configure([]string{"src/pkg"})
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	upgraded := f.publish(t, f.request)
	require.Equal(t, 1, upgraded.Code.Indexed, "an absent parser stamp with existing code must reparse once")
	require.NoError(t, f.store.DB().QueryRow(`SELECT fqn FROM symbols WHERE file='src/pkg/util.py' AND kind='func'`).Scan(&fqn))
	require.Equal(t, "util.answer", fqn)
	stored, present, err := f.store.GetMetadata(ctx, sqlite.MetaKeyParserConfigHash)
	require.NoError(t, err)
	require.True(t, present)
	require.Equal(t, f.request.ParserConfigHash, stored)
	second := f.publish(t, f.request)
	require.Zero(t, second.Code.Indexed, "once stamped, unchanged restart must not reparse")

	// Subsequent root change that fails mid-convergence keeps the old stamp.
	configure([]string{"src"})
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(context.Context) error { return context.Canceled }})
	require.True(t, errors.Is(err, context.Canceled))
	retained, present, err := f.store.GetMetadata(ctx, sqlite.MetaKeyParserConfigHash)
	require.NoError(t, err)
	require.True(t, present)
	require.Equal(t, stored, retained, "a failed convergence must keep the previous parser stamp")
	recovered := f.publish(t, f.request)
	require.Equal(t, 1, recovered.Code.Indexed)
	stored, present, err = f.store.GetMetadata(ctx, sqlite.MetaKeyParserConfigHash)
	require.NoError(t, err)
	require.True(t, present)
	require.Equal(t, f.request.ParserConfigHash, stored)
	require.NoError(t, f.store.DB().QueryRow(`SELECT fqn FROM symbols WHERE file='src/pkg/util.py' AND kind='func'`).Scan(&fqn))
	require.Equal(t, "pkg.util.answer", fqn)
	unchanged := f.publish(t, f.request)
	require.Zero(t, unchanged.Code.Indexed, "a successful convergence must not repeat the forced parse")
}

func TestMissingCodeReverseIndexStampsWithExistingCodeRequireRebuild(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		key  string
	}{
		{name: "missing_reverse_index_version", key: "reverse_index_version"},
		{name: "missing_indexer_version", key: "indexer_version"},
		{name: "missing_reverse_index_backfill_complete", key: "reverse_index_backfill_complete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			ctx := context.Background()
			require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src/pkg"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/pkg/util.py"), []byte("def answer():\n    return 42\n"), 0o600))
			require.NoError(t, f.writer.Close())
			f.request.CodeConfig.Enabled = true
			f.request.CodeConfig.PythonRoots = []string{"src"}
			f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
			f.request.ScopeConfigHash = "scope-v1"
			f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
				VaultPath: f.root, CodeCfg: f.request.CodeConfig, Store: f.store, IncludeIndexers: true, WriteAccess: true,
			})
			f.writer = indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
			t.Cleanup(func() { _ = f.writer.Close() })

			initial := f.publish(t, f.request)
			require.Equal(t, 1, initial.Code.Indexed)
			for _, w := range initial.DerivedWork {
				require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{w}))
			}

			// Remove the reverse-index/code version metadata key while leaving
			// files.hash, files.indexer_version, and parser_config_hash current.
			_, err := f.store.DB().ExecContext(ctx, `DELETE FROM index_metadata WHERE key = ?`, tc.key)
			require.NoError(t, err)

			// A failed publish must not prematurely certify the missing stamp.
			discovery, err := indexcore.Discover(ctx, f.request, f.store)
			require.NoError(t, err)
			_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{
				AfterPreparedOwnershipCommit: func(context.Context) error { return context.Canceled },
			})
			require.ErrorIs(t, err, context.Canceled)
			_, present, err := f.store.GetMetadata(ctx, tc.key)
			require.NoError(t, err)
			require.False(t, present, "failed discovery must not certify missing %s", tc.key)

			// A successful full discovery must rebuild existing code instead of
			// certifying the missing stamp via hash-first noop.
			rebuilt := f.publish(t, f.request)
			require.Equal(t, 1, rebuilt.Code.Indexed, "missing %s with existing code rows must force code rebuild", tc.key)
			_, present, err = f.store.GetMetadata(ctx, tc.key)
			require.NoError(t, err)
			require.True(t, present, "successful rebuild must restore %s", tc.key)

			// Once rebuilt and stamped, a subsequent unchanged discovery is a noop.
			for _, w := range rebuilt.DerivedWork {
				require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{w}))
			}
			noop := f.publish(t, f.request)
			require.Zero(t, noop.Code.Indexed, "rebuilt and stamped index must not reparse on unchanged discovery")
		})
	}
}
