package indexcore_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func applyResolvedRepoConfig(t *testing.T, f *fixture) {
	t.Helper()
	resolved, err := repoconfig.Load(f.root)
	require.NoError(t, err)
	f.request.CodeConfig = resolved.Code
	f.request.ParserConfigHash = resolved.Code.ParserConfigHash()
	if resolved.Local != nil {
		f.request.ScopeConfigHash = resolved.Local.ScopeConfigHash()
	}
	f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath: f.root, CodeCfg: resolved.Code, Store: f.store, IncludeIndexers: true, WriteAccess: true,
	})
	require.NoError(t, f.writer.Close())
	f.writer = indexwriter.New(context.Background(), indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
	t.Cleanup(func() { _ = f.writer.Close() })
}

func TestCodeNoteRefs_DirectSaveValidationStyleCreateAndAliasResolveOnPublish(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/spec.md"), []byte(
		"---\naliases:\n  - SPEC-100\n---\n# Spec\n",
	), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/app.go"), []byte(
		"package app\n// See [[FutureDesign]] and [[SPEC-100]] and [[SPEC-200]]\nfunc Run() {}\n",
	), 0o600))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	// (a) Direct validation-style create (BuildPathDelta + SubmitNoteMetadataDelta) followed by Publish.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/FutureDesign.md"), []byte("# Future Design\n"), 0o600))
	createDelta, err := f.request.NoteMetadata.BuildPathDelta(ctx, f.request.VaultDefinition, &obsidian.Note{}, f.store, []string{"notes/FutureDesign.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, createDelta)
	require.NoError(t, f.writer.SubmitNoteMetadataDelta(ctx, *createDelta))
	require.NoError(t, f.writer.FlushAndWait(ctx))

	pending, err := f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go"}, pending, "direct save must durably queue src/app.go in code_link_rescan")

	afterCreate := f.publish(t, f.request)
	ackAllDerived(t, f, afterCreate)

	byNote, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/FutureDesign.md"})
	require.NoError(t, err)
	require.Len(t, byNote["notes/FutureDesign.md"], 1)
	require.Equal(t, "src/app.go", byNote["notes/FutureDesign.md"][0].CodePath)
	pending, err = f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending, "Publish must drain code_link_rescan after re-resolving")

	// (b) Direct validation-style alias replacement followed by Publish (including noop path when note version is stamped).
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/spec.md"), []byte(
		"---\naliases:\n  - SPEC-200\n---\n# Spec\n",
	), 0o600))
	aliasDelta, err := f.request.NoteMetadata.BuildPathDelta(ctx, f.request.VaultDefinition, &obsidian.Note{}, f.store, []string{"notes/spec.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, aliasDelta)
	require.NoError(t, f.writer.SubmitNoteMetadataDelta(ctx, *aliasDelta))
	require.NoError(t, f.writer.FlushAndWait(ctx))

	pending, err = f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go"}, pending)

	afterAlias := f.publish(t, f.request)
	ackAllDerived(t, f, afterAlias)

	bySpec, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/spec.md"})
	require.NoError(t, err)
	require.Len(t, bySpec["notes/spec.md"], 1)
	require.Equal(t, "SPEC-200", bySpec["notes/spec.md"][0].RawTarget)
	pending, err = f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)

	// Also verify publishHashFirstNoop drains code_link_rescan even when no structural note/code changes remain.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/spec.md"), []byte(
		"---\naliases:\n  - SPEC-100\n---\n# Spec\n",
	), 0o600))
	aliasDelta2, err := f.request.NoteMetadata.BuildPathDelta(ctx, f.request.VaultDefinition, &obsidian.Note{}, f.store, []string{"notes/spec.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, aliasDelta2)
	require.NoError(t, f.writer.SubmitNoteMetadataDelta(ctx, *aliasDelta2))
	require.NoError(t, f.writer.FlushAndWait(ctx))
	// Stamp indexer_version so detectChangedPaths treats notes/spec.md as already indexed and enters publishHashFirstNoop.
	require.NoError(t, f.store.StampNoteIndexerVersion(ctx, []string{"notes/spec.md"}, anchors.NoteIndexerVersion))
	// Clear ontology state so checkOntologyCurrent returns true and Publish takes publishHashFirstNoop.
	require.NoError(t, os.RemoveAll(filepath.Join(f.root, ".rhizome/ontology")))
	_, err = f.store.DB().ExecContext(ctx, `DELETE FROM ontology_schema_state`)
	require.NoError(t, err)

	noopRes := f.publish(t, f.request)
	ackAllDerived(t, f, noopRes)

	bySpecNoop, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/spec.md"})
	require.NoError(t, err)
	require.Len(t, bySpecNoop["notes/spec.md"], 1)
	require.Equal(t, "SPEC-100", bySpecNoop["notes/spec.md"][0].RawTarget)
	pending, err = f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
}

func TestCodeNoteRefs_SymlinkContainmentBlocksExternalFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	outside := t.TempDir()
	extFile := filepath.Join(outside, "secret.sh")
	require.NoError(t, os.WriteFile(extFile, []byte("#!/bin/sh\n# [[target]]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "secret.rs"), []byte("// [[target]]\n"), 0o600))

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "scripts"), 0o755))
	require.NoError(t, os.Symlink(extFile, filepath.Join(f.root, "scripts/escape.sh")))
	require.NoError(t, os.Symlink(outside, filepath.Join(f.root, "linked_ext")))

	// Full discovery must ignore both file symlinks and symlinked directories.
	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	codeRefFiles, err := f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.Empty(t, codeRefFiles)
	counts, err := f.store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, counts)

	// Scoped batch targeting an external symlink must be rejected and never indexed.
	scopedExt := f.request
	scopedExt.Paths = []paths.RelPath{"scripts/escape.sh"}
	_, extErr := indexcore.Discover(ctx, scopedExt, f.store)
	require.Error(t, extErr)

	// Even when a symlink resolves inside the vault (so Discover accepts the path),
	// non-anchor sync must refuse symlinks and never index them.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "scripts/real.txt"), []byte("#!/bin/sh\n# [[target]]\n"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(f.root, "scripts/real.txt"), filepath.Join(f.root, "scripts/internal_link.sh")))
	scopedInt := f.request
	scopedInt.Paths = []paths.RelPath{"scripts/internal_link.sh"}
	scopedRes := f.publish(t, scopedInt)
	ackAllDerived(t, f, scopedRes)

	// Even if an external symlink is queued directly in code_link_rescan, G2 must reject and clear it.
	_, err = f.store.DB().ExecContext(ctx, `INSERT INTO code_link_rescan(src_path) VALUES ('scripts/escape.sh'), ('linked_ext/secret.rs')`)
	require.NoError(t, err)
	g2Res := f.publish(t, f.request)
	ackAllDerived(t, f, g2Res)

	codeRefFiles, err = f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.Empty(t, codeRefFiles)
	counts, err = f.store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, counts)
	pending, err := f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
}

func TestCodeNoteRefs_CSharpAndPHPConfigChanges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "Client.cs"), []byte("// [[target]]\nclass Client {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "Other.cs"), []byte("// [[target]]\nclass Other {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "worker.php"), []byte("<?php /* See @target */ function work() {}\n"), 0o600))

	check := func(code string, want ...string) {
		t.Helper()
		cfg := "code: {enabled: true, " + code + "}\n"
		require.NoError(t, os.WriteFile(filepath.Join(f.root, ".rhizome/config.yml"), []byte(cfg), 0o600))
		applyResolvedRepoConfig(t, f)
		ackAllDerived(t, f, f.publish(t, f.request))

		refs, err := f.store.IndexedCodeNoteRefsForNotes(context.Background(), []string{"notes/target.md"})
		require.NoError(t, err)
		var got []string
		for _, ref := range refs["notes/target.md"] {
			got = append(got, ref.CodePath)
		}
		require.ElementsMatch(t, want, got, "code config %s", code)
	}

	check("php: {}", "worker.php")
	check("php: {}, csharp: {}", "Client.cs", "Other.cs", "worker.php")
	check("php: {}, csharp: {scan: [Client.cs]}", "Client.cs", "worker.php")
	check("php: {}, csharp: {ignore: [Client.cs]}", "Other.cs", "worker.php")
	check("php: {}, csharp: {}", "Client.cs", "Other.cs", "worker.php")
	check("csharp: {}", "Client.cs", "Other.cs")
	check("csharp: {}, scan: [worker.php]", "Client.cs", "Other.cs", "worker.php")
}

func TestCodeNoteRefs_RepoConfigScanOnlyDisableAndIgnoreParity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, ".rhizome"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src/ignored"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/lib.rs"), []byte("// [[target]]\npub fn lib() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/app.go"), []byte("package app\n// [[target]]\nfunc Run() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/ignored/gen.go"), []byte("package ignored\n// [[source]]\nfunc Gen() {}\n"), 0o600))

	cfgPath := filepath.Join(f.root, ".rhizome/config.yml")

	// (a) code.scan without enabled: true indexes .rs coderefs only.
	require.NoError(t, os.WriteFile(cfgPath, []byte("notes:\n  includes: [\"notes/*.md\"]\ncode:\n  scan: [\"**/*.rs\"]\n"), 0o600))
	applyResolvedRepoConfig(t, f)
	resScanOnly := f.publish(t, f.request)
	ackAllDerived(t, f, resScanOnly)

	anchorFiles, err := f.store.IndexedFilePaths(ctx)
	require.NoError(t, err)
	require.Empty(t, anchorFiles, "code.scan-only must not enable anchor indexing")
	codeRefFiles, err := f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.Contains(t, codeRefFiles, "src/lib.rs")
	require.Len(t, codeRefFiles, 1)
	byNote, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/target.md"})
	require.NoError(t, err)
	require.Len(t, byNote["notes/target.md"], 1)
	require.Equal(t, "src/lib.rs", byNote["notes/target.md"][0].CodePath)

	// (b) Explicit code.enabled: false wipes code_ref_files and their doc_links.
	require.NoError(t, os.WriteFile(cfgPath, []byte("notes:\n  includes: [\"notes/*.md\"]\ncode:\n  enabled: false\n"), 0o600))
	applyResolvedRepoConfig(t, f)
	resDisabled := f.publish(t, f.request)
	ackAllDerived(t, f, resDisabled)

	hasCodeRefs, err := f.store.HasCodeRefFiles(ctx)
	require.NoError(t, err)
	require.False(t, hasCodeRefs)
	counts, err := f.store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, counts)

	// (c) code.ignore excludes an anchor-owned .go file from emitting coderefs.
	require.NoError(t, os.WriteFile(cfgPath, []byte("notes:\n  includes: [\"notes/*.md\"]\ncode:\n  enabled: true\n  ignore: [\"src/ignored/**\"]\n"), 0o600))
	applyResolvedRepoConfig(t, f)
	resIgnored := f.publish(t, f.request)
	ackAllDerived(t, f, resIgnored)

	byIgnored, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/ignored/gen.go"})
	require.NoError(t, err)
	require.Empty(t, byIgnored["src/ignored/gen.go"], "code.ignore must suppress doc_links for anchor-owned files")
	ignoredInputs, err := f.store.CodeLinkInputSources(ctx, []string{"source"})
	require.NoError(t, err)
	require.NotContains(t, ignoredInputs, "src/ignored/gen.go", "code.ignore must suppress code_link_inputs for anchor-owned files")

	byApp, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/app.go"})
	require.NoError(t, err)
	require.Len(t, byApp["src/app.go"], 1)
	require.Equal(t, "notes/target.md", byApp["src/app.go"][0].NotePath)
}

func TestCodeNoteRefs_ScopedDirtySameSizePreservedMtimeUpdatesDocLinks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	rsPath := filepath.Join(f.root, "src/lib.rs")
	orig := "// [[target]]\npub fn lib() {}\n"
	next := "// [[source]]\npub fn lib() {}\n"
	require.Equal(t, len(orig), len(next), "test requires identical file sizes")

	settled := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	require.NoError(t, os.WriteFile(rsPath, []byte(orig), 0o600))
	require.NoError(t, os.Chtimes(rsPath, settled, settled))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	byRS, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/lib.rs"})
	require.NoError(t, err)
	require.Len(t, byRS["src/lib.rs"], 1)
	require.Equal(t, "notes/target.md", byRS["src/lib.rs"][0].NotePath)

	// Rewrite with identical size and restored mtime, then publish in a scoped batch.
	require.NoError(t, os.WriteFile(rsPath, []byte(next), 0o600))
	require.NoError(t, os.Chtimes(rsPath, settled, settled))

	scoped := f.request
	scoped.Paths = []paths.RelPath{"src/lib.rs"}
	res := f.publish(t, scoped)
	ackAllDerived(t, f, res)

	byRS, err = f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/lib.rs"})
	require.NoError(t, err)
	require.Len(t, byRS["src/lib.rs"], 1)
	require.Equal(t, "notes/source.md", byRS["src/lib.rs"][0].NotePath, "scoped dirty non-anchor file must bypass mtime/size stat shortcut")
}

func TestCodeNoteRefs_RetiredIgnoredNonAnchorNotResurrectedByG2(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "scripts"), 0o755))
	shPath := filepath.Join(f.root, "scripts/deploy.sh")
	require.NoError(t, os.WriteFile(shPath, []byte("#!/bin/sh\n# [[FutureDesign]]\n"), 0o600))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	srcs, err := f.store.CodeLinkInputSources(ctx, []string{"futuredesign"})
	require.NoError(t, err)
	require.Equal(t, []string{"scripts/deploy.sh"}, srcs)

	// Ignore scripts/deploy.sh (while keeping it on disk) AND create notes/FutureDesign.md in the same batch.
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, ".rhizome/ignore"), []byte("scripts/deploy.sh\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/FutureDesign.md"), []byte("# Future Design\n"), 0o600))

	scoped := f.request
	scoped.Paths = []paths.RelPath{"scripts/deploy.sh", "notes/FutureDesign.md"}
	res := f.publish(t, scoped)
	ackAllDerived(t, f, res)

	codeRefFiles, err := f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.NotContains(t, codeRefFiles, "scripts/deploy.sh")
	byNote, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/FutureDesign.md"})
	require.NoError(t, err)
	require.Empty(t, byNote["notes/FutureDesign.md"], "G2 must not resurrect retired/ignored non-anchor files")
	srcsAfter, err := f.store.CodeLinkInputSources(ctx, []string{"futuredesign"})
	require.NoError(t, err)
	require.Empty(t, srcsAfter)
	pending, err := f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
}

func TestCodeNoteRefs_TransientReadErrorPreservesRescanDebtAndCodeRefFiles(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 000 permission test requires non-root unix")
	}
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	rsPath := filepath.Join(f.root, "src/lib.rs")
	goPath := filepath.Join(f.root, "src/app.go")
	require.NoError(t, os.WriteFile(rsPath, []byte("// [[target]]\npub fn lib() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(goPath, []byte("package app\n// [[FutureDesign]]\nfunc Run() {}\n"), 0o600))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	// 1. Transient read failure on non-anchor file must propagate error and preserve code_ref_files + doc_links.
	require.NoError(t, os.Chmod(rsPath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(rsPath, 0o600) })

	scopedRS := f.request
	scopedRS.Paths = []paths.RelPath{"src/lib.rs"}
	dRS, err := indexcore.Discover(ctx, scopedRS, f.store)
	require.NoError(t, err)
	_, err = indexcore.Publish(ctx, f.lease, scopedRS, dRS, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.Error(t, err, "transient permission error on non-anchor file must fail the batch")

	codeRefFiles, err := f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.Contains(t, codeRefFiles, "src/lib.rs", "transient read error must not delete existing code_ref_files row")
	byRS, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/lib.rs"})
	require.NoError(t, err)
	require.Len(t, byRS["src/lib.rs"], 1, "transient read error must not delete existing doc_links")
	require.NoError(t, os.Chmod(rsPath, 0o600))

	// 2. Transient read failure in Step 2 G2 must propagate error and leave code_link_rescan queued until retry succeeds.
	require.NoError(t, os.Chmod(goPath, 0o000))
	t.Cleanup(func() { _ = os.Chmod(goPath, 0o600) })
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/FutureDesign.md"), []byte("# Future Design\n"), 0o600))

	scopedNote := f.request
	scopedNote.Paths = []paths.RelPath{"notes/FutureDesign.md"}
	dNote, err := indexcore.Discover(ctx, scopedNote, f.store)
	require.NoError(t, err)
	_, err = indexcore.Publish(ctx, f.lease, scopedNote, dNote, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.Error(t, err, "transient permission error in G2 must fail the batch")

	pending, err := f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Contains(t, pending, "src/app.go", "transient G2 read error must preserve code_link_rescan debt for retry")

	// Restoring permissions allows the next Publish to drain code_link_rescan and resolve the link.
	require.NoError(t, os.Chmod(goPath, 0o600))
	retryRes := f.publish(t, f.request)
	ackAllDerived(t, f, retryRes)

	pending, err = f.store.PendingCodeLinkRescans(ctx)
	require.NoError(t, err)
	require.Empty(t, pending)
	byFuture, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/FutureDesign.md"})
	require.NoError(t, err)
	require.Len(t, byFuture["notes/FutureDesign.md"], 1)
	require.Equal(t, "src/app.go", byFuture["notes/FutureDesign.md"][0].CodePath)
}
