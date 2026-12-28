package web

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestOntologyEditSessions_ShiftedFieldTargets(t *testing.T) {
	alpha, bravo, charlie := todo("Alpha"), todo("Bravo"), todo("Charlie")
	padding := strings.Repeat("a", len(bravo)-len("  priority:: \n"))
	grown := alpha + "  priority:: " + padding + "\n"

	for _, view := range []string{"kit", "table"} {
		t.Run(view+"/reused offset", func(t *testing.T) {
			f := newItemEditFixture(t, alpha+bravo+charlie)
			first := viewItemField(view, f.read(), "Charlie", "priority", "high", "")
			f.mustStage(first)
			f.mustStage(viewItemField(view, f.read(), "Alpha", "priority", padding, ""))
			page := f.read()
			second := viewItemField(view, page, "Bravo", "priority", "low", "")
			require.Equal(t, first.ID, second.ID)
			require.NotEqual(t, first.Structural, second.Structural)
			second.ID = "field-distinct-sibling"
			if view == "kit" {
				_, err := f.stage(second)
				require.ErrorContains(t, err, "reload")
				second.Expected = &OntologyEditExpected{RowRevision: page.hash}
			}
			staged := f.mustStage(second)
			require.Len(t, staged.Ops, 3)
			require.Equal(t, grown+bravo+"  priority:: low\n"+charlie+"  priority:: high\n", f.save())
		})
		t.Run(view+"/undo at new offset", func(t *testing.T) {
			f := newItemEditFixture(t, alpha+bravo)
			first := viewItemField(view, f.read(), "Bravo", "done", "true", "false")
			f.mustStage(first)
			f.mustStage(viewItemField(view, f.read(), "Alpha", "priority", padding, ""))
			page := f.read()
			undo := viewItemField(view, page, "Bravo", "done", "false", "true")
			require.NotEqual(t, first.ID, undo.ID)
			if view == "kit" {
				_, err := f.stage(undo)
				require.ErrorContains(t, err, "reload")
				undo.Expected = &OntologyEditExpected{RowRevision: page.hash}
			}
			staged := f.mustStage(undo)
			require.NotEmpty(t, staged.SessionWitness)
			require.Len(t, staged.Ops, 1)
			require.Equal(t, grown+bravo, f.save())
		})
	}
}

func TestOntologyEditSessions_UndoSectionRenameFromPreview(t *testing.T) {
	const note = "specs/100-demo/spec.md"
	fixture := prepareOntologyFixtureVault(t)
	file := filepath.Join(fixture.root, note)
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	original := strings.Replace(string(content), "^validation\n", "", 1)
	require.NoError(t, os.WriteFile(file, []byte(original), 0o644))
	srv := newFixtureServer(t, fixture, nil)
	ctx := t.Context()
	first := shiftedSectionTitleOp(t, srv, "", "Validation story", "Changed title")
	first.Expected = nil
	created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{first}})
	require.NoError(t, err)
	undo := shiftedSectionTitleOp(t, srv, created.SessionID, "Changed title", "Validation story")
	undo.Expected = nil
	require.NotEqual(t, first.ID, undo.ID)
	staged, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
		RequestID: "undo", ExpectedWitness: created.SessionWitness, ExpectedRevision: created.Revision, Ops: []OntologyEditOp{undo},
	})
	require.NoError(t, err)
	require.Empty(t, staged.Ops)
	require.False(t, staged.HasUncommittedChanges)
	saved, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, guardedSave(staged))
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeUnchanged, saved.Outcome)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, original, string(data))
}

func viewItemField(view string, page itemPage, name, key, value, before string) OntologyEditOp {
	op := page.set(name, 0, key, value)
	op.Structural = strings.TrimPrefix(op.Path, itemEditNote+"#struct:")
	op.Path = op.NodeID
	op.ID = "setField:" + op.Path + ":" + op.NodeID + ":" + key
	op.Expected = nil
	if view == "table" {
		op.ID = "field:" + url.QueryEscape(op.Path) + ":" + url.QueryEscape(op.NodeID) + ":" + key
		op.Value = value
		expected := &OntologyEditFieldValue{Kind: "unset"}
		if before != "" {
			expected = &OntologyEditFieldValue{Kind: "scalar", Scalar: before}
		}
		op.Expected = &OntologyEditExpected{Field: expected, RowRevision: page.hash}
	}
	return op
}

func TestOntologyEditSessions_UndoReusedTitleAfterFrontmatterShift(t *testing.T) {
	f := newItemEditFixture(t, todo("Alpha")+todo("Beta"))
	head := strings.Replace(itemEditHead, "title: Party", "title: Party\nstatus: open", 1)
	require.NoError(t, os.WriteFile(f.path, []byte(head+todo("Alpha")+todo("Beta")), 0o644))
	beta := viewItemField("kit", f.read(), "Beta", "title", "Gamma", "")
	f.mustStage(beta)
	f.mustStage(viewItemField("kit", f.read(), "Alpha", "title", "Beta", ""))
	f.mustStage(OntologyEditOp{ID: "status", Kind: "setField", Path: itemEditNote, Field: "status", Value: "closed"})
	page := f.read()
	require.Contains(t, page.content, "status: closed")
	require.Contains(t, page.content, todo("Beta")+todo("Gamma"))
	undo := viewItemField("kit", page, "Beta", "title", "Alpha", "")
	require.Equal(t, beta.Structural, undo.Structural)
	require.NotEqual(t, beta.NodeID, undo.NodeID)
	staged := f.mustStage(undo)
	require.Len(t, staged.Ops, 2)
	require.Equal(t, strings.Replace(head, "status: open", "status: closed", 1)+todo("Alpha")+todo("Gamma"), f.save())
}

func TestOntologyEditSessions_StaleTableCannotFollowDuplicateToSibling(t *testing.T) {
	alpha := todo("Alpha")
	f := newItemEditFixture(t, alpha+"  priority:: no\n"+alpha+"  priority:: ok\n")
	f.mustStage(f.read().set("Alpha", 0, "priority", "ok"))
	same := f.read()
	stale := viewItemField("table", same, "Alpha", "done", "true", "false")
	second := same.set("Alpha", 1, "done", "true")
	require.Equal(t, itemEditNote+"#struct:"+stale.Structural, second.Path)
	require.NotEqual(t, stale.NodeID, second.NodeID)
	f.mustStage(same.set("Alpha", 0, "priority", "urgent"))
	_, err := f.stage(stale)
	require.ErrorContains(t, err, "reload")
	f.mustStage(viewItemField("table", f.read(), "Alpha", "done", "true", "false"))
	require.Equal(t, done("Alpha")+"  priority:: urgent\n"+alpha+"  priority:: ok\n", f.save())
}

func TestOntologyEditSessions_StageAnotherNoteWhenFirstWasDeleted(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)
	ctx := t.Context()
	first, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: witnessSummary("Keep this pending")})
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(fixture.root, witnessPlan)))
	second := OntologyEditOp{ID: "later", Kind: "setField", Path: "specs/100-demo/spec.md", Field: "summary", Value: "Also pending"}
	unchanged, err := os.ReadFile(filepath.Join(fixture.root, second.Path))
	require.NoError(t, err)
	next, err := srv.stageOntologyEditSessionResponse(ctx, first.SessionID, OntologyEditSessionStageRequest{
		RequestID: "later", ExpectedWitness: first.SessionWitness, ExpectedRevision: first.Revision, Ops: []OntologyEditOp{second},
	})
	require.NoError(t, err)
	require.Equal(t, append(first.Ops, second), next.Ops)
	_, err = srv.commitOntologyEditSessionResponse(ctx, first.SessionID, guardedSave(next))
	require.Error(t, err)
	live, ok := srv.ontologyEditSession(first.SessionID)
	require.True(t, ok)
	require.Equal(t, next.Ops, live.Ops)
	require.NoFileExists(t, filepath.Join(fixture.root, witnessPlan))
	data, err := os.ReadFile(filepath.Join(fixture.root, second.Path))
	require.NoError(t, err)
	require.Equal(t, unchanged, data)
}

func TestOntologyEditSessions_TableRevisionDisambiguatesIdenticalLocators(t *testing.T) {
	item := func(name, priority string) string {
		return todo(name) + "  priority:: " + priority + "\n"
	}
	left, right := item("Alpha", "no"), item("Alpha", "ok")
	t.Run("a displayed row inherits both the address and the fingerprint of a disk sibling", func(t *testing.T) {
		f := newItemEditFixture(t, item("Zero", "a")+left+right)
		disk := f.read().set("Alpha", 1, "done", "true")
		padding := strings.Repeat("a", 1+len(left))
		f.mustStage(f.read().set("Zero", 0, "priority", padding))
		f.mustStage(f.read().set("Alpha", 0, "priority", "ok"))
		first := viewItemField("table", f.read(), "Alpha", "done", "true", "false")
		require.Equal(t, disk.NodeID, first.NodeID)
		require.Equal(t, disk.Path, itemEditNote+"#struct:"+first.Structural)
		legacy := first
		legacy.Expected = nil
		_, err := f.stage(legacy)
		require.ErrorContains(t, err, "reload")
		f.mustStage(first)
		require.Equal(t, item("Zero", padding)+done("Alpha")+"  priority:: ok\n"+right, f.save())
	})
	t.Run("a stale click now exactly matches a different row in the preview", func(t *testing.T) {
		zero := strings.Repeat("a", 50)
		f := newItemEditFixture(t, item("Zero", zero)+left+right)
		f.mustStage(f.read().set("Alpha", 0, "priority", "ok"))
		stale := viewItemField("table", f.read(), "Alpha", "done", "true", "false")
		f.mustStage(f.read().set("Alpha", 0, "priority", "urgent"))
		urgent := item("Alpha", "urgent")
		shorter := zero[:len(zero)-len(urgent)]
		f.mustStage(f.read().set("Zero", 0, "priority", shorter))
		moved := f.read().set("Alpha", 1, "done", "true")
		require.Equal(t, moved.NodeID, stale.NodeID)
		require.Equal(t, moved.Path, itemEditNote+"#struct:"+stale.Structural)
		_, err := f.stage(stale)
		require.ErrorContains(t, err, "reload")
		stale.Expected = nil
		_, err = f.stage(stale)
		require.ErrorContains(t, err, "reload")
		require.Equal(t, item("Zero", shorter)+urgent+right, f.save())
	})
}

func shiftedSectionTitleOp(t *testing.T, srv *Server, sessionID, before, after string) OntologyEditOp {
	t.Helper()
	const note = "specs/100-demo/spec.md"
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	ctx := t.Context()

	scope := srv.nodeReadScope(ctx, defs)
	if sessionID != "" {
		overlay, err := srv.readOverlayForEditSession(ctx, &EditSessionReadRequest{SessionID: sessionID})
		require.NoError(t, err)
		scope = srv.nodeReadScopeWithOverlay(ctx, defs, overlay)
	}
	node, err := scope.Projection(ctx, ontology.NodeRef{NotePath: note, Fragment: before, Kind: ontology.NodeKindSection})
	require.NoError(t, err)
	ref := node.Ref
	return OntologyEditOp{
		Expected: &OntologyEditExpected{RowRevision: node.Snapshot.ContentFingerprint},
		ID:       "setField:" + ref.String() + ":" + ref.NodeID + ":title",
		Kind:     "setField", Path: ref.String(), NodeID: ref.NodeID, Structural: ref.Structural,
		Field: "title", FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: after},
	}
}

func TestOntologyEditSessions_SectionInheritsSiblingAddressAndTitle(t *testing.T) {
	const note = "specs/100-demo/spec.md"
	const alpha = "### Alpha\nstatus:: READY\n\n"
	const original = "---\nsummary: demo\n---\n# Demo Spec\n\n## Requirements\n\nTest\n\n## Stories\n\n" + alpha + "### Beta\nstatus:: READY\n"
	fixture := prepareOntologyFixtureVault(t)
	file := filepath.Join(fixture.root, note)
	require.NoError(t, os.WriteFile(file, []byte(original), 0o644))
	srv := newFixtureServer(t, fixture, nil)
	ctx := t.Context()
	first := shiftedSectionTitleOp(t, srv, "", "Beta", "Gamma")
	created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{first}})
	require.NoError(t, err)
	grown := "demo" + strings.Repeat("x", len(alpha))
	second := shiftedSectionTitleOp(t, srv, created.SessionID, "Alpha", "Beta")
	shifted, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
		RequestID: "move", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
		Ops: []OntologyEditOp{second, {ID: "summary", Kind: "setField", Path: note, Field: "summary", Value: grown}},
	})
	require.NoError(t, err)
	undo := shiftedSectionTitleOp(t, srv, created.SessionID, "Beta", "Alpha")
	require.Equal(t, first.NodeID, undo.NodeID)
	require.Equal(t, first.Structural, undo.Structural)
	require.NotEqual(t, first.Expected.RowRevision, undo.Expected.RowRevision)
	undo.ID = "undo-moved-title"
	staged, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
		RequestID: "undo", ExpectedRevision: shifted.Revision, ExpectedWitness: shifted.SessionWitness, Ops: []OntologyEditOp{undo},
	})
	require.NoError(t, err)
	require.Len(t, staged.Ops, 2)
	saved, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, guardedSave(staged))
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, strings.NewReplacer("summary: demo", "summary: "+grown, "### Beta", "### Gamma").Replace(original), string(data))
}
