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
	"github.com/stretchr/testify/require"
)

func enableCodeOnFixture(t *testing.T, f *fixture, configure func(*anchors.Config)) {
	t.Helper()
	f.request.CodeConfig.Enabled = true
	f.request.CodeConfig.AutomaticScope = true
	f.request.CodeConfig.GoRoots = []string{"."}
	if configure != nil {
		configure(&f.request.CodeConfig)
	}
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath: f.root, CodeCfg: f.request.CodeConfig, Store: f.store, IncludeIndexers: true, WriteAccess: true,
	})
	require.NoError(t, f.writer.Close())
	f.writer = indexwriter.New(context.Background(), indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
	t.Cleanup(func() { _ = f.writer.Close() })
}

func ackAllDerived(t *testing.T, f *fixture, res indexcore.Result) {
	t.Helper()
	ctx := context.Background()
	for _, ticket := range res.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
}

func TestCodeNoteRefs_MultiOccurrenceRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/app.go"), []byte(
		"package app\n// See [[target#Overview]] and [target doc](notes/target.md#^blk1)\n// Also @target\nfunc Run() {}\n",
	), 0o600))

	res := f.publish(t, f.request)
	ackAllDerived(t, f, res)

	byFile, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/app.go"})
	require.NoError(t, err)
	require.Len(t, byFile["src/app.go"], 3)
	require.Equal(t, "go", byFile["src/app.go"][0].Lang)
	require.Equal(t, 2, byFile["src/app.go"][0].Line)
	require.Equal(t, "wikilink", byFile["src/app.go"][0].Kind)
	require.Equal(t, "Overview", byFile["src/app.go"][0].Fragment)
	require.Equal(t, "target#Overview", byFile["src/app.go"][0].RawTarget)

	require.Equal(t, 2, byFile["src/app.go"][1].Line)
	require.Equal(t, "mdlink", byFile["src/app.go"][1].Kind)
	require.Equal(t, "^blk1", byFile["src/app.go"][1].Fragment)
	require.Equal(t, "notes/target.md#^blk1", byFile["src/app.go"][1].RawTarget)

	require.Equal(t, 3, byFile["src/app.go"][2].Line)
	require.Equal(t, "mention", byFile["src/app.go"][2].Kind)
	require.Equal(t, "target", byFile["src/app.go"][2].RawTarget)

	byNote, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/target.md"})
	require.NoError(t, err)
	require.Len(t, byNote["notes/target.md"], 3)

	counts, err := f.store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, counts["notes/target.md"])
}

func TestCodeNoteRefs_NoteCreateDeleteRecreateWithoutCodeReparse(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	// Both an anchor-owned Go file and a non-anchor Rust file reference a not-yet-existing note.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/app.go"), []byte(
		"package app\n// Future ref [[FutureDesign#Goals]]\nfunc Run() {}\n",
	), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/lib.rs"), []byte(
		"// Future rust ref [[FutureDesign]]\npub fn run() {}\n",
	), 0o600))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	// No resolved links yet, but both files recorded code_link_inputs.
	counts, err := f.store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, counts)
	inputSrcs, err := f.store.CodeLinkInputSources(ctx, []string{"futuredesign"})
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go", "src/lib.rs"}, inputSrcs)

	// Create notes/FutureDesign.md in a scoped batch (code files untouched).
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/FutureDesign.md"), []byte("# Future Design\n"), 0o600))
	scopedCreate := f.request
	scopedCreate.Paths = []paths.RelPath{"notes/FutureDesign.md"}
	createRes := f.publish(t, scopedCreate)
	ackAllDerived(t, f, createRes)

	// Zero code files reparsed, yet both anchor and non-anchor links resolved!
	require.Equal(t, 0, createRes.Code.Indexed)
	byNote, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/FutureDesign.md"})
	require.NoError(t, err)
	require.Len(t, byNote["notes/FutureDesign.md"], 2)
	require.Equal(t, "src/app.go", byNote["notes/FutureDesign.md"][0].CodePath)
	require.Equal(t, "Goals", byNote["notes/FutureDesign.md"][0].Fragment)
	require.Equal(t, "src/lib.rs", byNote["notes/FutureDesign.md"][1].CodePath)

	// Seed a legacy doc_link row without code_link_inputs to verify defensive cleanup on delete.
	require.NoError(t, f.store.ReplaceDocLinksForPath(ctx, "src/legacy.go", []anchors.DocLink{{
		SrcType: "code", SrcPath: "src/legacy.go", DstKind: "note", DstPath: "notes/FutureDesign.md", UpdatedAt: 1,
	}}))

	// Delete notes/FutureDesign.md in a scoped batch.
	require.NoError(t, os.Remove(filepath.Join(f.root, "notes/FutureDesign.md")))
	scopedDelete := f.request
	scopedDelete.Paths = []paths.RelPath{"notes/FutureDesign.md"}
	delRes := f.publish(t, scopedDelete)
	ackAllDerived(t, f, delRes)

	require.Equal(t, 0, delRes.Code.Indexed)
	byNoteAfterDelete, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/FutureDesign.md"})
	require.NoError(t, err)
	require.Empty(t, byNoteAfterDelete["notes/FutureDesign.md"], "both tracked and legacy doc_links must be removed on delete")

	// code_link_inputs must survive note deletion so recreating restores the links.
	inputSrcsAfterDelete, err := f.store.CodeLinkInputSources(ctx, []string{"futuredesign"})
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go", "src/lib.rs"}, inputSrcsAfterDelete)

	// Recreate notes/FutureDesign.md: links return without reparsing code symbols!
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/FutureDesign.md"), []byte("# Future Design v2\n"), 0o600))
	recreateRes := f.publish(t, scopedCreate)
	ackAllDerived(t, f, recreateRes)

	require.Equal(t, 0, recreateRes.Code.Indexed)
	byNoteRecreated, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/FutureDesign.md"})
	require.NoError(t, err)
	require.Len(t, byNoteRecreated["notes/FutureDesign.md"], 2)
}

func TestCodeNoteRefs_SameBatchAndIncrementalAliasResolution(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	// Cold start: note defines alias SPEC-100 and code file cites [[SPEC-100]] in the same batch.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/spec.md"), []byte(
		"---\naliases:\n  - SPEC-100\n---\n# Spec\n",
	), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/app.go"), []byte(
		"package app\n// See [[SPEC-100]] and [[SPEC-200]]\nfunc Run() {}\n",
	), 0o600))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	byFile, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/app.go"})
	require.NoError(t, err)
	require.Len(t, byFile["src/app.go"], 1)
	require.Equal(t, "notes/spec.md", byFile["src/app.go"][0].NotePath)
	require.Equal(t, "SPEC-100", byFile["src/app.go"][0].RawTarget)

	// Update alias from SPEC-100 -> SPEC-200 in a scoped batch without modifying src/app.go.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/spec.md"), []byte(
		"---\naliases:\n  - SPEC-200\n---\n# Spec\n",
	), 0o600))
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/spec.md"}
	res := f.publish(t, scoped)
	ackAllDerived(t, f, res)

	require.Equal(t, 0, res.Code.Indexed)
	byFileAfter, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/app.go"})
	require.NoError(t, err)
	require.Len(t, byFileAfter["src/app.go"], 1)
	require.Equal(t, "SPEC-200", byFileAfter["src/app.go"][0].RawTarget)

	// Simultaneous same-batch alias addition + new code file citing the brand-new alias.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes/target.md"), []byte(
		"---\naliases:\n  - TGT-999\n---\n# Target\n",
	), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/extra.go"), []byte(
		"package app\n// See [[TGT-999]]\nfunc Extra() {}\n",
	), 0o600))
	bothScoped := f.request
	bothScoped.Paths = []paths.RelPath{"notes/target.md", "src/extra.go"}
	bothRes := f.publish(t, bothScoped)
	ackAllDerived(t, f, bothRes)

	byExtra, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/extra.go"})
	require.NoError(t, err)
	require.Len(t, byExtra["src/extra.go"], 1)
	require.Equal(t, "notes/target.md", byExtra["src/extra.go"][0].NotePath)
	require.Equal(t, "TGT-999", byExtra["src/extra.go"][0].RawTarget)
}

func TestCodeNoteRefs_NonAnchorParityUnchangedRestartDeleteAndDisable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, func(cfg *anchors.Config) {
		cfg.DisabledLanguages = []string{"python"}
	})

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "scripts"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/main.go"), []byte("package main\n// [[source]]\nfunc main() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/lib.rs"), []byte("// [[target]]\npub fn lib() {}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "scripts/deploy.sh"), []byte("#!/bin/sh\n# [[target]]\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "scripts/helper.py"), []byte("# disabled-anchor python [[source]]\ndef helper():\n    pass\n"), 0o600))
	// Set mtimes in an earlier second so the racy-clean guard treats unchanged files as settled.
	settled := time.Now().Add(-2 * time.Second)
	for _, rel := range []string{"src/lib.rs", "scripts/deploy.sh", "scripts/helper.py"} {
		p := filepath.Join(f.root, filepath.FromSlash(rel))
		require.NoError(t, os.Chtimes(p, settled, settled))
	}

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	// Anchor-owned files table contains only src/main.go; non-anchor code_ref_files contains .rs, .sh, and disabled-anchor .py.
	anchorFiles, err := f.store.IndexedFilePaths(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"src/main.go"}, anchorFiles)

	codeRefFiles, err := f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.Len(t, codeRefFiles, 3)
	require.Contains(t, codeRefFiles, "src/lib.rs")
	require.Contains(t, codeRefFiles, "scripts/deploy.sh")
	require.Contains(t, codeRefFiles, "scripts/helper.py")
	require.Equal(t, anchors.IndexerVersion, codeRefFiles["src/lib.rs"].IndexerVersion)

	byNotes, err := f.store.IndexedCodeNoteRefsForNotes(ctx, []string{"notes/target.md", "notes/source.md"})
	require.NoError(t, err)
	require.Len(t, byNotes["notes/target.md"], 2)
	require.Len(t, byNotes["notes/source.md"], 2)

	// Unchanged restart: zero file reads on non-anchor files, zero doc_links writes, zero write_generation advance.
	genBeforeRestart, err := f.store.WriteGeneration(ctx)
	require.NoError(t, err)
	rsPath := filepath.Join(f.root, "src/lib.rs")
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		// Removing read permission proves unchanged non-anchor restart never calls os.ReadFile.
		require.NoError(t, os.Chmod(rsPath, 0o000))
		t.Cleanup(func() { _ = os.Chmod(rsPath, 0o600) })
	}
	restartRes := f.publish(t, f.request)
	require.Empty(t, restartRes.DerivedWork)
	require.Equal(t, 0, restartRes.Code.Indexed)
	genAfterRestart, err := f.store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, genBeforeRestart, genAfterRestart, "unchanged restart must perform zero writes")
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		require.NoError(t, os.Chmod(rsPath, 0o600))
	}

	// Targeted incremental update of a non-anchor file updates its doc_links without full walk.
	time.Sleep(5 * time.Millisecond)
	require.NoError(t, os.WriteFile(rsPath, []byte("// updated ref [[source]]\npub fn lib() {}\n"), 0o600))
	scopedRS := f.request
	scopedRS.Paths = []paths.RelPath{"src/lib.rs"}
	rsEditRes := f.publish(t, scopedRS)
	ackAllDerived(t, f, rsEditRes)
	byRS, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/lib.rs"})
	require.NoError(t, err)
	require.Len(t, byRS["src/lib.rs"], 1)
	require.Equal(t, "notes/source.md", byRS["src/lib.rs"][0].NotePath)

	// Deleting a non-anchor file removes its code_ref_files, doc_links, and code_link_inputs rows.
	require.NoError(t, os.Remove(filepath.Join(f.root, "scripts/deploy.sh")))
	scopedDel := f.request
	scopedDel.Paths = []paths.RelPath{"scripts/deploy.sh"}
	delRes := f.publish(t, scopedDel)
	ackAllDerived(t, f, delRes)
	codeRefFiles, err = f.store.LoadCodeRefFiles(ctx)
	require.NoError(t, err)
	require.NotContains(t, codeRefFiles, "scripts/deploy.sh")
	bySH, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"scripts/deploy.sh"})
	require.NoError(t, err)
	require.Empty(t, bySH["scripts/deploy.sh"])

	// Turning code.enabled=false clears all remaining code_ref_files, doc_links, and code_link_inputs.
	f.request.CodeConfig.Enabled = false
	f.request.CodeConfig.GoRoots = nil
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	disableRes := f.publish(t, f.request)
	ackAllDerived(t, f, disableRes)

	hasCodeRefs, err := f.store.HasCodeRefFiles(ctx)
	require.NoError(t, err)
	require.False(t, hasCodeRefs)
	allCounts, err := f.store.IndexedCodeNoteRefCounts(ctx)
	require.NoError(t, err)
	require.Empty(t, allCounts)
	allInputs, err := f.store.AllCodeLinkInputSources(ctx)
	require.NoError(t, err)
	require.Empty(t, allInputs)

	// Subsequent unchanged restart with code.enabled=false does zero writes.
	genDisabledBefore, err := f.store.WriteGeneration(ctx)
	require.NoError(t, err)
	noopRes := f.publish(t, f.request)
	require.Empty(t, noopRes.DerivedWork)
	genDisabledAfter, err := f.store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, genDisabledBefore, genDisabledAfter)
}

func TestCodeNoteRefs_IndexerVersionUpgradeBackfillsOccurrencesPreservingVectors(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	enableCodeOnFixture(t, f, nil)

	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src/app.go"), []byte(
		"package app\n// See [[target#SecA]] and [[target#SecB]] and [[UnresolvedLater]]\nfunc Run() {}\n",
	), 0o600))

	initial := f.publish(t, f.request)
	ackAllDerived(t, f, initial)

	// Simulate pre-v1.19.0 persisted state: old indexer_version, empty meta_json, empty code_link_inputs, plus a cached vector.
	_, err := f.store.DB().ExecContext(ctx, `UPDATE files SET indexer_version = 'v1.18.0' WHERE path = 'src/app.go'`)
	require.NoError(t, err)
	require.NoError(t, f.store.SetIndexerVersion(ctx, "v1.18.0"))
	_, err = f.store.DB().ExecContext(ctx, `UPDATE doc_links SET lang = '', meta_json = '' WHERE src_path = 'src/app.go'`)
	require.NoError(t, err)
	_, err = f.store.DB().ExecContext(ctx, `DELETE FROM code_link_inputs`)
	require.NoError(t, err)
	_, err = f.store.DB().ExecContext(ctx, `INSERT INTO intel_embedding_cache(provider, model, dimensions, text_hash, vector, format) VALUES ('local', 'm', 2, 'keep-vec', X'0000803f00000000', 'v1')`)
	require.NoError(t, err)

	// Full discovery detects v1.18.0 -> v1.19.0 and backfills meta_json + code_link_inputs.
	upgradeRes := f.publish(t, f.request)
	ackAllDerived(t, f, upgradeRes)

	byFile, err := f.store.IndexedCodeNoteRefsForFiles(ctx, []string{"src/app.go"})
	require.NoError(t, err)
	require.Len(t, byFile["src/app.go"], 2)
	require.Equal(t, "go", byFile["src/app.go"][0].Lang)
	require.Equal(t, "SecA", byFile["src/app.go"][0].Fragment)
	require.Equal(t, "SecB", byFile["src/app.go"][1].Fragment)

	srcs, err := f.store.CodeLinkInputSources(ctx, []string{"unresolvedlater"})
	require.NoError(t, err)
	require.Equal(t, []string{"src/app.go"}, srcs)

	ver, ok, err := f.store.IndexerVersion(ctx)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, anchors.IndexerVersion, ver)

	var vecCount int
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_embedding_cache WHERE text_hash = 'keep-vec'`).Scan(&vecCount))
	require.Equal(t, 1, vecCount, "cached embeddings must survive v1.19.0 backfill")
}
