package store

import (
	"fmt"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestDerivedGroupLoadsWithinKindAndAcknowledgesOnlyMatchingRows(t *testing.T) {
	t.Parallel()

	s := newOwnershipTransitionStore(t)
	var scopes []anchors.DerivedScope
	for _, kind := range []anchors.DerivedKind{anchors.DerivedNotes, anchors.DerivedOntology, anchors.DerivedCode} {
		for i := range 70 {
			scopes = append(scopes, anchors.DerivedScope{Kind: kind, Path: fmt.Sprintf("notes/%02d.md", i)})
		}
	}
	work, err := s.MarkDerivedDirty(t.Context(), scopes)
	require.NoError(t, err)
	require.NoError(t, s.ActivateDerivedWork(t.Context(), work))
	group, err := s.PendingDerivedWorkForKind(t.Context(), anchors.DerivedOntology, time.Now(), 64)
	require.NoError(t, err)
	require.Len(t, group, 64)
	replacement, err := s.MarkDerivedDirty(t.Context(), []anchors.DerivedScope{group[0].DerivedScope})
	require.NoError(t, err)
	require.NoError(t, s.ActivateDerivedWork(t.Context(), replacement))
	matched, err := s.AckDerivedWorkMatched(t.Context(), group)
	require.NoError(t, err)
	require.Len(t, matched, 63)
	remaining, err := s.PendingDerivedWorkForKind(t.Context(), anchors.DerivedOntology, time.Now(), 64)
	require.NoError(t, err)
	require.Len(t, remaining, 7)
	matched, err = s.AckDerivedWorkMatched(t.Context(), group)
	require.NoError(t, err)
	require.Empty(t, matched)
}

func TestDerivedGroupWitnessPreservesPathNormalization(t *testing.T) {
	t.Parallel()

	s := newOwnershipTransitionStore(t)
	_, err := s.db.ExecContext(t.Context(), `INSERT INTO notes(path,title,content_hash,mtime,size,indexed_at) VALUES ('notes/existing.md','Existing','hash',1,1,1)`)
	require.NoError(t, err)
	fingerprints, err := s.DerivedSourceFingerprints(t.Context(), anchors.DerivedNotes, []string{"notes/existing.md", "notes/./existing.md"})
	require.NoError(t, err)
	require.Equal(t, fingerprints["notes/existing.md"], fingerprints["notes/./existing.md"])
}

func TestDerivedFullWitnessTracksSourcePaths(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		kind   anchors.DerivedKind
		insert string
		move   string
	}{
		{anchors.DerivedOntology,
			`INSERT INTO ontology_nodes(node_id,note_path,node_ref_json,node_kind,start_byte,end_byte,structural_fingerprint,updated_at) VALUES ('node','before.md','{}','NOTE',0,1,'same',1)`,
			`UPDATE ontology_nodes SET note_path='after.md' WHERE node_id='node'`},
		{anchors.DerivedCode,
			`INSERT INTO intel_code_anchors(anchor_id,lang,kind,path,symbol,start_byte,end_byte,start_line,end_line,fingerprint,updated_at) VALUES ('anchor','go','symbol','before.go','Symbol',0,1,1,1,'same',1)`,
			`UPDATE intel_code_anchors SET path='after.go' WHERE anchor_id='anchor'`},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			s := newOwnershipTransitionStore(t)
			ctx := t.Context()
			_, err := s.db.ExecContext(ctx, tc.insert)
			require.NoError(t, err)
			scope := anchors.DerivedScope{Kind: tc.kind}
			before, err := s.DerivedSourceFingerprint(ctx, scope)
			require.NoError(t, err)
			_, err = s.db.ExecContext(ctx, tc.move)
			require.NoError(t, err)
			after, err := s.DerivedSourceFingerprint(ctx, scope)
			require.NoError(t, err)
			require.NotEqual(t, before, after)
		})
	}
}
