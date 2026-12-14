package indexcore_test

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	codeemb "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

// noteAnchorDocLinker emits DocLink rows pointing to code anchors based on a
// per-note table, modeling a note-to-code anchor doc-link producer.
type noteAnchorDocLinker struct {
	mu    sync.Mutex
	links map[string][]anchors.DocLink
}

func (l *noteAnchorDocLinker) set(notePath string, links []anchors.DocLink) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.links == nil {
		l.links = map[string][]anchors.DocLink{}
	}
	l.links[notePath] = append([]anchors.DocLink(nil), links...)
}

func (l *noteAnchorDocLinker) LinksForCode(string, []byte, anchors.FileContext) []anchors.DocLink {
	return nil
}

func (l *noteAnchorDocLinker) LinksForNote(note anchors.Note) []anchors.DocLink {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]anchors.DocLink(nil), l.links[note.Path]...)
}

func newCodeAndNotesFixture(t *testing.T, linker anchors.CodeDocLinker) *fixture {
	t.Helper()
	ctx := context.Background()
	f := newFixtureWithContext(t, ctx)
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src", "alpha.go"), []byte("package sample\n\n// Alpha computes alpha.\nfunc Alpha() int { return 1 }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src", "beta.go"), []byte("package sample\n\n// Beta computes beta.\nfunc Beta() int { return 2 }\n"), 0o600))
	require.NoError(t, f.writer.Close())
	f.request.CodeConfig.Enabled = true
	f.request.CodeConfig.GoRoots = []string{"src"}
	f.request.ParserConfigHash = f.request.CodeConfig.ParserConfigHash()
	f.request.ScopeConfigHash = "scope-code-v1"
	f.service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath:       f.root,
		CodeCfg:         f.request.CodeConfig,
		Store:           f.store,
		Linker:          linker,
		IncludeIndexers: true,
		WriteAccess:     true,
	})
	f.writer = indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
	t.Cleanup(func() { _ = f.writer.Close() })
	return f
}

func derivedCodePaths(work []anchors.DerivedWork) []string {
	var out []string
	for _, w := range work {
		if w.Kind == anchors.DerivedCode {
			out = append(out, w.Path)
		}
	}
	sort.Strings(out)
	return out
}

func ackAll(t *testing.T, f *fixture, work []anchors.DerivedWork) {
	t.Helper()
	if len(work) == 0 {
		return
	}
	require.NoError(t, f.writer.FlushAndWait(context.Background()))
	require.NoError(t, f.store.AckDerivedWork(context.Background(), work))
}

func syncCodeEmbeddingsForFixture(t *testing.T, f *fixture, embIndex *codeemb.CodeStore, codePaths []string, full bool) {
	t.Helper()
	ctx := context.Background()
	info := embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8}
	syncer := &embedindex.Syncer{
		Index:           embIndex,
		Provider:        embeddings.NewDeterministicProvider(info),
		ProviderInfo:    info,
		Intel:           f.store,
		Calls:           f.store,
		ChunkWriter:     f.store,
		EmbeddingWriter: f.store,
		Root:            f.root,
		Budget:          embedindex.DefaultChunkBudget(),
		Policy:          embedindex.DefaultSynthesisPolicy(embedindex.PolicyOptions{Budget: embedindex.DefaultChunkBudget()}),
	}
	if full {
		require.NoError(t, syncer.Sync(ctx))
		return
	}
	if len(codePaths) == 0 {
		return
	}
	plan, err := syncer.PlanPaths(ctx, codePaths)
	require.NoError(t, err)
	require.NoError(t, syncer.EmbedWithoutSyncMark(ctx, plan))
}

func codeChunkHashesByPath(t *testing.T, f *fixture) map[string][]string {
	t.Helper()
	ctx := context.Background()
	rows, err := f.store.DB().QueryContext(ctx, `
		SELECT a.path, c.content_hash
		FROM intel_chunks c
		JOIN intel_code_anchors a ON a.anchor_id = c.owner_id
		ORDER BY a.path, c.owner_id, c.ord
	`)
	require.NoError(t, err)
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var path, hash string
		require.NoError(t, rows.Scan(&path, &hash))
		out[path] = append(out[path], hash)
	}
	require.NoError(t, rows.Err())
	return out
}

func TestNoteEditDerivedCodeScopingAndFreshRebuildParity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	linker := &noteAnchorDocLinker{}
	f := newCodeAndNotesFixture(t, linker)
	initial := f.publish(t, f.request)
	ackAll(t, f, initial.DerivedWork)

	codeIdx, err := codeemb.OpenCode(ctx, codeemb.File(filepath.Join(f.root, "code-emb.db")), codeemb.Options{Access: codeemb.WriteIndex, Dimensions: 8})
	require.NoError(t, err)
	t.Cleanup(func() { _ = codeIdx.Close() })
	syncCodeEmbeddingsForFixture(t, f, codeIdx, nil, true)

	var alphaAnchorID, betaAnchorID string
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path = 'src/alpha.go' AND symbol = 'Alpha'`).Scan(&alphaAnchorID))
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path = 'src/beta.go' AND symbol = 'Beta'`).Scan(&betaAnchorID))

	hashesBefore := codeChunkHashesByPath(t, f)
	require.NotEmpty(t, hashesBefore["src/alpha.go"])
	require.NotEmpty(t, hashesBefore["src/beta.go"])

	// 1. Body-only note edit (scoped AND full hash-first discovery) queues NO DerivedCode work.
	writeFixtureNote(t, f, "notes/source.md", "# Source\nBody-only edit 1. See [[target]].\n")
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/source.md"}
	resBodyScoped := f.publish(t, scoped)
	require.Empty(t, derivedCodePaths(resBodyScoped.DerivedWork), "scoped body-only note edit must queue no DerivedCode ticket")
	hasCode, err := f.store.HasDerivedWork(ctx, anchors.DerivedCode)
	require.NoError(t, err)
	require.False(t, hasCode)
	ackAll(t, f, resBodyScoped.DerivedWork)

	writeFixtureNote(t, f, "notes/source.md", "# Source\nBody-only edit 2. See [[target]].\n")
	resBodyFull := f.publish(t, f.request)
	require.Empty(t, derivedCodePaths(resBodyFull.DerivedWork), "full hash-first body-only note edit must queue no DerivedCode ticket")
	ackAll(t, f, resBodyFull.DerivedWork)

	// 2. Adding a note->code anchor doc-link queues ONLY path-scoped DerivedCode for src/alpha.go.
	linker.set("notes/source.md", []anchors.DocLink{{
		SrcType: "note", SrcPath: "notes/source.md", DstKind: "anchor", DstID: alphaAnchorID, Label: "Alpha design",
	}})
	writeFixtureNote(t, f, "notes/source.md", "# Source\nLinks to Alpha. See [[target]].\n")
	resAddLink := f.publish(t, scoped)
	require.Equal(t, []string{"src/alpha.go"}, derivedCodePaths(resAddLink.DerivedWork), "adding anchor doc-link must queue path-scoped DerivedCode for src/alpha.go only")
	syncCodeEmbeddingsForFixture(t, f, codeIdx, derivedCodePaths(resAddLink.DerivedWork), false)
	ackAll(t, f, resAddLink.DerivedWork)

	hashesAfterAdd := codeChunkHashesByPath(t, f)
	require.NotEqual(t, hashesBefore["src/alpha.go"], hashesAfterAdd["src/alpha.go"], "linked code file chunk hashes must update")
	require.Equal(t, hashesBefore["src/beta.go"], hashesAfterAdd["src/beta.go"], "unlinked code file chunk hashes must remain unchanged")

	// Verify exact parity with a fresh full rebuild.
	freshLinker := &noteAnchorDocLinker{}
	freshLinker.set("notes/source.md", []anchors.DocLink{{
		SrcType: "note", SrcPath: "notes/source.md", DstKind: "anchor", DstID: alphaAnchorID, Label: "Alpha design",
	}})
	fresh := newCodeAndNotesFixture(t, freshLinker)
	writeFixtureNote(t, fresh, "notes/source.md", "# Source\nLinks to Alpha. See [[target]].\n")
	fresh.publish(t, fresh.request)
	freshCodeIdx, err := codeemb.OpenCode(ctx, codeemb.File(filepath.Join(fresh.root, "code-emb.db")), codeemb.Options{Access: codeemb.WriteIndex, Dimensions: 8})
	require.NoError(t, err)
	t.Cleanup(func() { _ = freshCodeIdx.Close() })
	syncCodeEmbeddingsForFixture(t, fresh, freshCodeIdx, nil, true)
	require.Equal(t, codeChunkHashesByPath(t, fresh), hashesAfterAdd, "path-scoped code embedding update must match fresh rebuild")

	// 3. Body-only edit to the note when its anchor doc-link is UNCHANGED queues NO DerivedCode work.
	writeFixtureNote(t, f, "notes/source.md", "# Source\nLinks to Alpha with extra prose. See [[target]].\n")
	resUnchangedLink := f.publish(t, scoped)
	require.Empty(t, derivedCodePaths(resUnchangedLink.DerivedWork), "body-only edit with unchanged anchor doc-link must queue no DerivedCode ticket")
	ackAll(t, f, resUnchangedLink.DerivedWork)

	// 4. Changing anchor doc-link label queues ONLY src/alpha.go.
	linker.set("notes/source.md", []anchors.DocLink{{
		SrcType: "note", SrcPath: "notes/source.md", DstKind: "anchor", DstID: alphaAnchorID, Label: "Alpha revised label",
	}})
	writeFixtureNote(t, f, "notes/source.md", "# Source\nLinks to Alpha v2. See [[target]].\n")
	resLabelChange := f.publish(t, scoped)
	require.Equal(t, []string{"src/alpha.go"}, derivedCodePaths(resLabelChange.DerivedWork))
	syncCodeEmbeddingsForFixture(t, f, codeIdx, derivedCodePaths(resLabelChange.DerivedWork), false)
	ackAll(t, f, resLabelChange.DerivedWork)

	// 5. Retargeting anchor doc-link from Alpha to Beta queues BOTH src/alpha.go and src/beta.go (path-scoped).
	linker.set("notes/source.md", []anchors.DocLink{{
		SrcType: "note", SrcPath: "notes/source.md", DstKind: "anchor", DstID: betaAnchorID, Label: "Beta design",
	}})
	writeFixtureNote(t, f, "notes/source.md", "# Source\nLinks to Beta. See [[target]].\n")
	resRetarget := f.publish(t, scoped)
	require.Equal(t, []string{"src/alpha.go", "src/beta.go"}, derivedCodePaths(resRetarget.DerivedWork))
	syncCodeEmbeddingsForFixture(t, f, codeIdx, derivedCodePaths(resRetarget.DerivedWork), false)
	ackAll(t, f, resRetarget.DerivedWork)

	// 6. Deleting the note removes its anchor doc-link and queues path-scoped DerivedCode for src/beta.go only.
	require.NoError(t, os.Remove(filepath.Join(f.root, "notes", "source.md")))
	resDelete := f.publish(t, scoped)
	require.Equal(t, []string{"src/beta.go"}, derivedCodePaths(resDelete.DerivedWork), "deleting note with anchor doc-link must queue path-scoped DerivedCode for prior target")
	syncCodeEmbeddingsForFixture(t, f, codeIdx, derivedCodePaths(resDelete.DerivedWork), false)
	ackAll(t, f, resDelete.DerivedWork)
	require.Equal(t, hashesBefore, codeChunkHashesByPath(t, f), "removing anchor doc-link must restore baseline code chunk hashes")

	// 7. Unresolved anchor doc-link (dst_id not in intel_code_anchors) falls back to global DerivedCode.
	linker.set("notes/untouched.md", []anchors.DocLink{{
		SrcType: "note", SrcPath: "notes/untouched.md", DstKind: "anchor", DstID: "missing-anchor-id", Label: "Dangling",
	}})
	writeFixtureNote(t, f, "notes/untouched.md", "# Untouched\nDangling anchor link.\n")
	scopedUntouched := f.request
	scopedUntouched.Paths = []paths.RelPath{"notes/untouched.md"}
	resUnresolved := f.publish(t, scopedUntouched)
	require.Equal(t, []string{""}, derivedCodePaths(resUnresolved.DerivedWork), "unmapped anchor doc-link must fall back to global DerivedCode")
	ackAll(t, f, resUnresolved.DerivedWork)

	// 8. Code definition change (DefDeltas.HasChanges) with complete reverse-index
	// backfill scopes DerivedCode to the changed file and actual callers (no global fallback).
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src", "alpha.go"), []byte("package sample\n\n// Alpha computes alpha.\nfunc Alpha() int { return 1 }\n\nfunc Gamma() int { return 3 }\n"), 0o600))
	scopedCode := f.request
	scopedCode.Paths = []paths.RelPath{"src/alpha.go"}
	resDefDelta := f.publish(t, scopedCode)
	require.False(t, resDefDelta.CodeContextGlobalFallback, "def delta with complete backfill must not force global fallback")
	require.Equal(t, []string{"src/alpha.go"}, derivedCodePaths(resDefDelta.DerivedWork), "uncalled new symbol must scope DerivedCode to src/alpha.go only")
	require.Equal(t, []string{"src/alpha.go"}, resDefDelta.ImpactedCodeContextPaths)
	ackAll(t, f, resDefDelta.DerivedWork)

	// 9. Code definition change impacting an existing caller includes both callee and caller,
	// excluding unrelated files.
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src", "caller.go"), []byte("package sample\n\nfunc CallAlpha() int { return Alpha() }\n"), 0o600))
	addCaller := f.request
	addCaller.Paths = []paths.RelPath{"src/caller.go"}
	resAddCaller := f.publish(t, addCaller)
	ackAll(t, f, resAddCaller.DerivedWork)

	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src", "alpha.go"), []byte("package sample\n\nfunc Gamma() int { return 3 }\n"), 0o600))
	resRemovedSym := f.publish(t, scopedCode)
	require.False(t, resRemovedSym.CodeContextGlobalFallback)
	require.Equal(t, []string{"src/alpha.go", "src/caller.go"}, derivedCodePaths(resRemovedSym.DerivedWork), "removing Alpha must scope DerivedCode to alpha.go and caller.go without beta.go")
	require.Equal(t, []string{"src/alpha.go", "src/caller.go"}, resRemovedSym.ImpactedCodeContextPaths)
	ackAll(t, f, resRemovedSym.DerivedWork)

	// 10. Incomplete reverse-index backfill still falls back to global DerivedCode on DefDeltas.
	require.NoError(t, f.store.SetReverseIndexBackfillComplete(ctx, false))
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "src", "alpha.go"), []byte("package sample\n\n// Alpha computes alpha.\nfunc Alpha() int { return 1 }\n\nfunc Gamma() int { return 3 }\n"), 0o600))
	resIncompleteBackfill := f.publish(t, scopedCode)
	require.True(t, resIncompleteBackfill.CodeContextGlobalFallback, "incomplete reverse-index backfill must trigger global fallback")
	require.Equal(t, []string{""}, derivedCodePaths(resIncompleteBackfill.DerivedWork), "incomplete backfill must fall back to global DerivedCode")
	ackAll(t, f, resIncompleteBackfill.DerivedWork)

	// 11. Retiring a code file falls back to global DerivedCode.
	require.NoError(t, f.store.SetReverseIndexBackfillComplete(ctx, true))
	require.NoError(t, os.Remove(filepath.Join(f.root, "src", "caller.go")))
	retireCaller := f.request
	retireCaller.Paths = []paths.RelPath{"src/caller.go"}
	resRetire := f.publish(t, retireCaller)
	require.True(t, resRetire.CodeContextGlobalFallback, "retiring a code file must trigger global fallback")
	require.Equal(t, []string{""}, derivedCodePaths(resRetire.DerivedWork), "retiring a code file must fall back to global DerivedCode")
	ackAll(t, f, resRetire.DerivedWork)
}

func TestDueDerivedWorkOnlyFiltersRetryAtWhileUnreadySiblingAlwaysBlocksKind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	initial := f.publish(t, f.request)
	ackAll(t, f, initial.DerivedWork)

	// Seed a ready=1 ticket for notes/source.md with future retry_at.
	readyWork, err := f.store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "notes/source.md"}})
	require.NoError(t, err)
	require.NoError(t, f.store.ActivateDerivedWork(ctx, readyWork))
	require.NoError(t, f.store.RetryDerivedWork(ctx, readyWork[0], time.Now().Add(time.Hour), true))

	// With DueDerivedWorkOnly=true, future retry_at is skipped on hash-first noop.
	dueReq := f.request
	dueReq.DueDerivedWorkOnly = true
	resDue := f.publish(t, dueReq)
	require.Empty(t, resDue.DerivedWork, "DueDerivedWorkOnly=true must exclude tickets with retry_at > now")

	// With DueDerivedWorkOnly=false (explicit rzm index), future retry_at is returned.
	resExplicit := f.publish(t, f.request)
	require.Len(t, resExplicit.DerivedWork, 1)
	require.Equal(t, anchors.DerivedOntology, resExplicit.DerivedWork[0].Kind)
	require.Equal(t, "notes/source.md", resExplicit.DerivedWork[0].Path)

	// Adding an unready (ready=0) sibling forces full recovery in Publish, which
	// replaces and activates all kinds cleanly without stranding ready=0 rows.
	_, err = f.store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "notes/target.md"}})
	require.NoError(t, err)
	resRecovered := f.publish(t, f.request)
	require.NoError(t, f.writer.FlushAndWait(ctx))
	unready, err := f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.False(t, unready)
	var ontoPaths []string
	for _, w := range resRecovered.DerivedWork {
		if w.Kind == anchors.DerivedOntology {
			ontoPaths = append(ontoPaths, strings.TrimSpace(w.Path))
		}
	}
	require.Equal(t, []string{""}, ontoPaths, "unready sibling must trigger global recovery")
}
