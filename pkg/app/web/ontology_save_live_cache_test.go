package web

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/runtimeview"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

// Reads go directly to disk without a watcher-fed note cache, so a read
// immediately after an ontology save observes the fresh committed bytes.
func TestOntologySaveReturnsFreshDiskBytesImmediately(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.Live = &webRuntimeView{snapshot: runtimeview.Snapshot{
		IntelStore: srv.runtime.Intel(),
	}}

	const notePath = "specs/100-demo/plan.md"
	original, err := os.ReadFile(filepath.Join(fixture.root, notePath))
	require.NoError(t, err)
	base, err := buildMarkdownDocumentSnapshotCompat(notePath, string(original), time.Time{})
	require.NoError(t, err)
	saved := string(original) + "\nSaved directly to disk.\n"

	ctx := context.Background()
	created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{{
		Kind: "setSource", Path: notePath, Markdown: saved,
		Expected: &OntologyEditExpected{SourceHash: base.ContentFingerprint, SourceContent: string(original)},
	}}})
	require.NoError(t, err)
	committed, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionCommitRequest{
		RequestID: "fresh-disk-save", ExpectedRevision: created.Revision,
	})
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
	require.Empty(t, committed.Warnings)

	read, err := srv.defaultOntologyNoteReader().GetContents(fixture.vaultDef, notePath)
	require.NoError(t, err)
	require.Equal(t, saved, read, "a read right after the save must observe the saved bytes")
}
