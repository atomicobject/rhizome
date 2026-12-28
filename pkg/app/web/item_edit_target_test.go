package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// A list item without a block ID is named by its offset in the text the page
// showed. Each case reads the note as a page does and sends what Mark done
// sends: the item's offset, its fingerprint in the path, and the page's text.
type itemEditFixture struct {
	t         *testing.T
	srv       *Server
	path      string
	sessionID string
}

const (
	itemEditNote = "docs/playground/party.md"
	itemEditHead = "---\ntitle: Party\n---\n\n# Party\n\n## Action Items\n\n"
)

func newItemEditFixture(t *testing.T, items string) *itemEditFixture {
	fixture := prepareOntologyFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(schemaPath, append(schema, []byte(`

type ActionItem implements Section @node(locator: EMBEDDED) {
  title: String!
  done: Boolean! @field(sourceKind: CHECKBOX)
  priority: String @field
}

type Party @node(paths: ["docs/playground/*.md"]) {
  title: String!
  status: String
  actionItems: [ActionItem!] @contains(shape: CHECKBOX_ITEM, marker: "#action-item")
}
`)...), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(fixture.root, "docs", "playground"), 0o755))
	f := &itemEditFixture{t: t, path: filepath.Join(fixture.root, itemEditNote)}
	f.write(items)
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	f.srv = newFixtureServer(t, fixture, nil)
	return f
}

func todo(name string) string { return "- [ ] " + name + " #action-item\n" }
func done(name string) string { return "- [x] " + name + " #action-item\n" }

func (f *itemEditFixture) write(items string) {
	require.NoError(f.t, os.WriteFile(f.path, []byte(itemEditHead+items), 0o644))
}

func (f *itemEditFixture) items() string {
	saved, err := os.ReadFile(f.path)
	require.NoError(f.t, err)
	return strings.TrimPrefix(string(saved), itemEditHead)
}

type itemPage struct {
	f       *itemEditFixture
	content string
	hash    string
}

// read is what an open page shows: the session's staged text, or the note.
func (f *itemEditFixture) read() itemPage {
	ctx := context.Background()
	defs, err := f.srv.ontologyDefinitions()
	require.NoError(f.t, err)
	scope := f.srv.nodeReadScope(ctx, defs)
	if f.sessionID != "" {
		overlay, err := f.srv.readOverlayForEditSession(ctx, &EditSessionReadRequest{SessionID: f.sessionID})
		require.NoError(f.t, err)
		scope = f.srv.nodeReadScopeWithOverlay(ctx, defs, overlay)
	}
	note, err := scope.Projection(ctx, ontology.NodeRef{NotePath: itemEditNote, Kind: ontology.NodeKindNote})
	require.NoError(f.t, err)
	if note.Snapshot == nil {
		return itemPage{f, string(note.RootSnapshot.RawSource), note.RootSnapshot.ContentHash}
	}
	return itemPage{f, note.Snapshot.Content, note.Snapshot.ContentFingerprint}
}

// set is the operation the page sends for the nth item whose line has text.
func (p itemPage) set(text string, nth int, field, value string) OntologyEditOp {
	t := p.f.t
	start := -1
	for from := 0; nth >= 0; nth-- {
		at := strings.Index(p.content[from:], text)
		require.GreaterOrEqual(t, at, 0, "no item %q in\n%s", text, p.content)
		start, from = from+at, from+at+1
	}
	start = strings.LastIndex(p.content[:start], "\n") + 1
	defs, err := p.f.srv.ontologyDefinitions()
	require.NoError(t, err)
	snapshot, err := ontology.BuildDocumentSnapshot(itemEditNote, p.content, time.Time{})
	require.NoError(t, err)
	var ref ontology.NodeRef
	for _, span := range snapshot.SourceSpans {
		if span.Range.Start == start {
			projection, err := ontology.ProjectNodeFromSnapshot(snapshot, defs.schema, ontology.NodeRef{NotePath: itemEditNote, NodeID: span.ID, Kind: ontology.NodeKindEmbedded})
			require.NoError(t, err)
			ref = projection.Ref
		}
	}
	require.NotEmpty(t, ref.NodeID, "no item starts at %d", start)
	path := itemEditNote + "#struct:" + ref.Structural
	return OntologyEditOp{
		ID: "field:" + path + ":" + ref.NodeID + ":" + field, Kind: "setField", Path: path, NodeID: ref.NodeID,
		Field: field, FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: value},
		Expected: &OntologyEditExpected{SourceHash: p.hash, SourceContent: p.content},
	}
}

func (p itemPage) markDone(text string) OntologyEditOp { return p.set(text, 0, "done", "true") }

func (f *itemEditFixture) stage(ops ...OntologyEditOp) (OntologyEditSessionResponse, error) {
	ctx := context.Background()
	if f.sessionID == "" {
		created, err := f.srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: ops})
		f.sessionID = created.SessionID
		return created, err
	}
	return f.srv.stageOntologyEditSessionResponse(ctx, f.sessionID, OntologyEditSessionStageRequest{Ops: ops})
}

func (f *itemEditFixture) mustStage(ops ...OntologyEditOp) OntologyEditSessionResponse {
	staged, err := f.stage(ops...)
	require.NoError(f.t, err)
	return staged
}

func (f *itemEditFixture) save() string {
	committed, err := f.srv.commitOntologyEditSessionResponse(context.Background(), f.sessionID, OntologyEditSessionCommitRequest{})
	require.NoError(f.t, err)
	require.Empty(f.t, committed.Conflicts)
	f.sessionID = ""
	return f.items()
}

func TestItemEditTargetsTheItemThePageShowed(t *testing.T) {
	// Equal lengths, so an inserted item moves the next one onto a clicked offset.
	alpha, bravo, yanke := todo("Alpha"), todo("Bravo"), todo("Yanke")

	t.Run("another program moved a sibling onto the clicked offset", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		page := f.read()
		f.write(yanke + alpha + bravo)
		_, err := f.stage(page.markDone("Bravo"))
		require.ErrorContains(t, err, "reload")
		require.Equal(t, yanke+alpha+bravo, f.items())
	})
	t.Run("the same while the session has edits", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo+todo("Zulu1"))
		f.mustStage(f.read().markDone("Zulu1"))
		page := f.read()
		f.write(yanke + alpha + bravo + todo("Zulu1"))
		_, err := f.stage(page.markDone("Bravo"))
		require.ErrorContains(t, err, "reload")
		require.Equal(t, yanke+alpha+bravo+done("Zulu1"), f.save())
	})
	t.Run("an unsaved edit moved the item", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo+todo("Zulu1"))
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		f.mustStage(f.read().markDone("Bravo"))
		f.mustStage(f.read().markDone("Zulu1"))
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo")+done("Zulu1"), f.save())
	})
	t.Run("two edits to the item it moved", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		f.mustStage(f.read().markDone("Bravo"))
		f.mustStage(f.read().set("Bravo", 0, "priority", "low"))
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo")+"  priority:: low\n", f.save())
	})
	t.Run("a page that shows the note the edits start from", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		page := f.read()
		f.mustStage(page.set("Alpha", 0, "priority", "high"))
		f.mustStage(page.markDone("Bravo"))
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo"), f.save())
	})
	t.Run("a page that has not read the last edit", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo+todo("Zulu1"))
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		page := f.read()
		f.mustStage(page.set("Bravo", 0, "priority", "low"))
		_, err := f.stage(page.markDone("Zulu1"))
		require.ErrorContains(t, err, "reload")
		f.mustStage(f.read().markDone("Zulu1"))
		require.Equal(t, alpha+"  priority:: high\n"+bravo+"  priority:: low\n"+done("Zulu1"), f.save())
	})
	t.Run("Mark done is taken back", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().markDone("Bravo"))
		reopened := f.mustStage(f.read().set("Bravo", 0, "done", "false"))
		require.Empty(t, reopened.Ops)
		require.Equal(t, alpha+bravo, f.items())
	})
	t.Run("Mark done is taken back after an edit moved it", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		f.mustStage(f.read().markDone("Bravo"))
		reopened := f.mustStage(f.read().set("Bravo", 0, "done", "false"))
		require.Len(t, reopened.Ops, 1)
		require.Equal(t, alpha+"  priority:: high\n"+bravo, f.save())
	})
	t.Run("undo after a sibling was inserted on disk", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().markDone("Bravo"))
		f.write(yanke + alpha + bravo)
		reopened := f.mustStage(f.read().set("Bravo", 0, "done", "false"))
		require.Empty(t, reopened.Ops)
		require.Equal(t, yanke+alpha+bravo, f.items())
	})
	t.Run("an offset without source evidence", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		op := f.read().markDone("Bravo")
		op.Expected = nil
		_, err := f.stage(op)
		require.ErrorContains(t, err, "reload")
		require.Equal(t, alpha+bravo, f.items())
	})
	t.Run("two items trade texts", func(t *testing.T) {
		f := newItemEditFixture(t, todo("Alpha")+"  priority:: no\n"+todo("Alpha")+"  priority:: ok\n")
		page := f.read()
		f.mustStage(page.set("Alpha", 0, "priority", "ok"), page.set("Alpha", 1, "priority", "no"))
		f.mustStage(f.read().markDone("Alpha"))
		require.Equal(t, done("Alpha")+"  priority:: ok\n"+todo("Alpha")+"  priority:: no\n", f.save())
	})
	t.Run("identical items are refused", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+alpha+bravo)
		_, err := f.stage(f.read().set("Alpha", 1, "done", "true"))
		require.ErrorContains(t, err, ontology.ErrAmbiguousSourceSpanIdentity.Error())
		require.Equal(t, alpha+alpha+bravo, f.items())
	})
	t.Run("items an edit made identical", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+"  priority:: no\n"+alpha+"  priority:: ok\n")
		f.mustStage(f.read().set("Alpha", 0, "priority", "ok"))
		f.mustStage(f.read().set("Alpha", 1, "done", "true"))
		require.Equal(t, alpha+"  priority:: ok\n"+done("Alpha")+"  priority:: ok\n", f.save())
	})
	t.Run("a page from before its own save", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		page := f.read()
		f.save()
		f.mustStage(page.markDone("Bravo"))
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo"), f.save())
	})
	t.Run("a stale click cannot follow swapped text to another item", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		page := f.read()
		f.write(bravo + alpha)
		_, err := f.stage(page.markDone("Bravo"))
		require.ErrorContains(t, err, "reload")
		require.Equal(t, bravo+alpha, f.items())
	})
	t.Run("the path and offset disagree", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		page := f.read()
		op := page.markDone("Bravo")
		op.NodeID = page.markDone("Alpha").NodeID
		_, err := f.stage(op)
		require.ErrorContains(t, err, "reload")
		require.Equal(t, alpha+bravo, f.items())
	})
	t.Run("a pending click in the browser backup is not a saved target", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo+todo("Zulu1"))
		staged := f.mustStage(f.read().markDone("Zulu1"))
		click := f.read().markDone("Bravo")
		require.True(t, f.srv.deleteOntologyEditSession(f.sessionID))
		f.write(yanke + alpha + bravo + todo("Zulu1"))
		_, err := f.srv.stageOntologyEditSessionResponse(context.Background(), f.sessionID, OntologyEditSessionStageRequest{
			Ops: []OntologyEditOp{click},
			Snapshot: &OntologyEditSessionSnapshot{
				Version: 3, SessionID: f.sessionID, Ops: append(staged.Ops, click),
				BaseDocuments: staged.BaseDocuments, BaseFingerprints: staged.BaseFingerprints,
			},
		})
		require.ErrorContains(t, err, "reload")
		require.Equal(t, yanke+alpha+bravo+done("Zulu1"), f.save())
	})
	t.Run("the server forgot the session", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		staged := f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		click := f.read().markDone("Bravo")
		require.True(t, f.srv.deleteOntologyEditSession(f.sessionID))
		_, err := f.srv.stageOntologyEditSessionResponse(context.Background(), f.sessionID, OntologyEditSessionStageRequest{
			Ops: []OntologyEditOp{click},
			Snapshot: &OntologyEditSessionSnapshot{
				Version: 3, SessionID: f.sessionID, Ops: append(staged.Ops, click),
				BaseDocuments: staged.BaseDocuments, BaseFingerprints: staged.BaseFingerprints,
			},
		})
		require.NoError(t, err)
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo"), f.save())
	})
	t.Run("a restart restores accepted edits before checking each queued click", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo+todo("Zulu1"))
		page := f.read()
		staged := f.mustStage(page.markDone("Alpha"))
		first, second := page.markDone("Bravo"), page.markDone("Zulu1")
		require.True(t, f.srv.deleteOntologyEditSession(f.sessionID))
		recovered, err := f.srv.stageOntologyEditSessionResponse(context.Background(), f.sessionID, OntologyEditSessionStageRequest{
			Ops: []OntologyEditOp{first},
			Snapshot: &OntologyEditSessionSnapshot{
				Version: 3, SessionID: f.sessionID, Ops: append(staged.Ops, first, second),
				BaseDocuments: staged.BaseDocuments, BaseFingerprints: staged.BaseFingerprints,
			},
		})
		require.NoError(t, err)
		require.Len(t, recovered.Ops, 2)
		f.mustStage(second)
		require.Equal(t, done("Alpha")+done("Bravo")+done("Zulu1"), f.save())
	})
	t.Run("operations sent again keep their items", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		staged := f.mustStage(f.read().markDone("Bravo"))
		resent, err := f.srv.stageOntologyEditSessionResponse(context.Background(), f.sessionID, OntologyEditSessionStageRequest{Ops: staged.Ops, Replace: true})
		require.NoError(t, err)
		require.Equal(t, staged.Ops, resent.Ops)
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo"), f.save())
	})
	t.Run("an offset in the path alone", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+bravo)
		f.mustStage(f.read().set("Alpha", 0, "priority", "high"))
		op := f.read().markDone("Bravo")
		op.Path, op.NodeID = op.NodeID, ""
		f.mustStage(op)
		require.Equal(t, alpha+"  priority:: high\n"+done("Bravo"), f.save())
	})
	t.Run("a block ID names its item in any text", func(t *testing.T) {
		f := newItemEditFixture(t, alpha+"- [ ] Bravo #action-item ^bravo\n")
		page := f.read()
		f.write(yanke + alpha + "- [ ] Bravo #action-item ^bravo\n")
		op := page.markDone("Bravo")
		op.Path, op.NodeID = itemEditNote+"#^bravo", ""
		f.mustStage(op)
		require.Equal(t, yanke+alpha+"- [x] Bravo #action-item ^bravo\n", f.save())
	})
}
