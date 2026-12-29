package web

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func newRowPreviewWitnessFixture(t *testing.T, items string) *itemEditFixture {
	t.Helper()
	fixture := prepareOntologyFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(schemaPath, append(schema, []byte(`

type Person @node(paths: ["notes/people/*.md"]) {
  title: String!
}

type ActionItem implements Section @node(locator: EMBEDDED) {
  title: String!
  done: Boolean! @field(sourceKind: CHECKBOX)
  status: String @field
  priority: String @field
  assignedTo: Person @link
}

type Party @node(paths: ["docs/playground/*.md"]) {
  title: String!
  status: String
  actionItems: [ActionItem!] @contains(shape: CHECKBOX_ITEM, marker: "#action-item")
}
`)...), 0o644))
	peopleDir := filepath.Join(fixture.root, "notes", "people")
	require.NoError(t, os.MkdirAll(peopleDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(peopleDir, "alice.md"), []byte("---\ntype: Person\ntitle: Alice\n---\n\n# Alice\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(peopleDir, "bob.md"), []byte("---\ntype: Person\ntitle: Bob\n---\n\n# Bob\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(fixture.root, "docs", "playground"), 0o755))
	f := &itemEditFixture{t: t, path: filepath.Join(fixture.root, itemEditNote)}
	f.write(items)
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	f.srv = newFixtureServer(t, fixture, nil)
	return f
}

func viewLinkField(page itemPage, name string, nth int, key, value, before string) OntologyEditOp {
	op := page.set(name, nth, key, value)
	op.Kind = "setLinkField"
	op.Structural = strings.TrimPrefix(op.Path, itemEditNote+"#struct:")
	op.Path = op.NodeID
	op.ID = "field:" + url.QueryEscape(op.Path) + ":" + url.QueryEscape(op.NodeID) + ":" + key
	op.Value = ""
	op.Values = []string{value}
	op.FieldValue = &OntologyEditFieldValue{Kind: "list", Items: []string{value}}
	expected := &OntologyEditFieldValue{Kind: "unset"}
	if before != "" {
		expected = &OntologyEditFieldValue{Kind: "list", Items: []string{before}}
	}
	op.Expected = &OntologyEditExpected{Field: expected, RowRevision: page.hash}
	return op
}

func viewIndexedTableField(page itemPage, name string, nth int, key, value, before string) OntologyEditOp {
	op := page.set(name, nth, key, value)
	op.Structural = strings.TrimPrefix(op.Path, itemEditNote+"#struct:")
	op.Path = op.NodeID
	op.ID = "field:" + url.QueryEscape(op.Path) + ":" + url.QueryEscape(op.NodeID) + ":" + key
	op.Value = value
	expected := &OntologyEditFieldValue{Kind: "unset"}
	if before != "" {
		expected = &OntologyEditFieldValue{Kind: "scalar", Scalar: before}
	}
	op.Expected = &OntologyEditExpected{Field: expected, RowRevision: page.hash}
	return op
}

func TestOntologyEditSessions_RowPreviewWitness(t *testing.T) {
	const (
		alice = "[[notes/people/alice]]"
		bob   = "[[notes/people/bob]]"
	)
	rowItem := func(name, status, assignee string) string {
		return todo(name) + "  status:: " + status + "\n  assigned-to:: " + assignee + "\n"
	}
	alpha := rowItem("Alpha", "open", alice)
	bravo := rowItem("Bravo", "open", bob)

	t.Run("rapid same-row appends from R1 succeed and commit all changes", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))

		r1 := f.read()
		doneOp := viewItemField("table", r1, "Alpha", "done", "true", "false")
		assignOp := viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice)
		priorityOp := viewItemField("table", r1, "Alpha", "priority", "high", "")

		f.mustStage(doneOp)
		staged := f.mustStage(assignOp)
		require.Len(t, staged.Ops, 3)
		staged = f.mustStage(priorityOp)
		require.Len(t, staged.Ops, 4)

		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+bob+"\n  priority:: high\n"+bravo,
			f.save(),
		)
	})

	t.Run("intermediate R2 after R1 append succeeds on same row", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))

		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))
		r2 := f.read()
		f.mustStage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		f.mustStage(viewItemField("table", r2, "Alpha", "priority", "high", ""))

		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+bob+"\n  priority:: high\n"+bravo,
			f.save(),
		)
	})

	t.Run("R0 append followed by delayed R1 refresh edit succeeds on same row", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		r0 := f.read()
		f.mustStage(viewItemField("table", r0, "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r0, "Alpha", "done", "true", "false"))
		f.mustStage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))

		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+bob+"\n"+bravo,
			f.save(),
		)
	})

	t.Run("sibling row edit from R1 is refused", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		_, err := f.stage(viewItemField("table", r1, "Bravo", "done", "true", "false"))
		require.ErrorContains(t, err, "reload")

		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+alice+"\n"+bravo,
			f.save(),
		)
	})

	t.Run("same field overwrite from R1 is refused", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		for _, before := range []string{"false", "true", ""} {
			op := viewItemField("table", r1, "Alpha", "done", "false", before)
			if before == "" {
				op.Expected.Field = nil
			}
			_, err := f.stage(op)
			require.ErrorContains(t, err, "reload")
		}

		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+alice+"\n"+bravo,
			f.save(),
		)
	})

	t.Run("mismatched expected field value from R1 is refused", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		_, err := f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, bob))
		require.ErrorContains(t, err, "reload")

		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+alice+"\n"+bravo,
			f.save(),
		)
	})

	t.Run("external disk reorder or sibling insertion invalidates R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		// Swap rows externally on disk so Bravo sits on Alpha's offset.
		f.write(bravo + alpha)
		_, err := f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")
		require.Equal(t, bravo+alpha, f.items())
	})

	t.Run("offset-colliding and duplicate-fingerprint sibling addresses never write through wrong row", func(t *testing.T) {
		item := func(name, priority string) string {
			return todo(name) + "  priority:: " + priority + "\n  assigned-to:: " + alice + "\n"
		}
		f := newRowPreviewWitnessFixture(t, item("Alpha", "no")+item("Alpha", "ok"))
		r0 := f.read()
		r0Alpha0 := viewIndexedTableField(r0, "Alpha", 0, "done", "true", "false")
		f.mustStage(viewIndexedTableField(r0, "Alpha", 0, "priority", "ok", "no"))

		r1 := f.read()
		r1Alpha0 := viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice)
		r1Alpha1 := viewLinkField(r1, "Alpha", 1, "assignedTo", bob, alice)
		require.Equal(t, r1Alpha0.Structural, r1Alpha1.Structural)
		require.NotEqual(t, r1Alpha0.NodeID, r1Alpha1.NodeID)

		f.mustStage(viewIndexedTableField(r1, "Alpha", 0, "done", "true", "false"))
		r2 := f.read()

		// Sibling row address from R1 is refused.
		_, err := f.stage(r1Alpha1)
		require.ErrorContains(t, err, "reload")

		// R0 structural fingerprint paired with R1 or R2 revision is refused.
		mixedSF := r1Alpha0
		mixedSF.Structural = r0Alpha0.Structural
		_, err = f.stage(mixedSF)
		require.ErrorContains(t, err, "reload")

		wrongRev := mixedSF
		wrongRev.Expected = &OntologyEditExpected{Field: r1Alpha0.Expected.Field, RowRevision: r2.hash}
		_, err = f.stage(wrongRev)
		require.ErrorContains(t, err, "reload")

		// Exact R1 address for Alpha[0] writes only to Alpha[0].
		f.mustStage(r1Alpha0)
		require.Equal(t,
			done("Alpha")+"  priority:: ok\n  assigned-to:: "+bob+"\n"+item("Alpha", "ok"),
			f.save(),
		)
	})

	t.Run("replacement clears R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		// Record an R1 witness via an append first, then replace status from R2.
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))
		r2 := f.read()
		f.mustStage(viewItemField("table", r2, "Alpha", "status", "done", "blocked"))

		_, err := f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")
	})

	t.Run("undo on another note does not disturb this note's R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		otherOp := OntologyEditOp{
			ID: "other-summary", Kind: "setField", Path: witnessPlan, Field: "summary",
			FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "Temp summary"},
		}
		f.mustStage(otherOp)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		// Undo the unrelated note's edit, shrinking session.Ops before this note's ops.
		undoOther := otherOp
		undoOther.FieldValue = &OntologyEditFieldValue{Kind: "scalar", Scalar: "Demo plan summary"}
		f.mustStage(undoOther)

		// Same-field overwrite on this note is still rejected, while untouched assignedTo succeeds.
		_, err := f.stage(viewItemField("table", r1, "Alpha", "done", "false", "false"))
		require.ErrorContains(t, err, "reload")
		f.mustStage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+bob+"\n"+bravo,
			f.save(),
		)
	})

	t.Run("undo pruning clears R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))
		r2 := f.read()
		// Undo status back to disk value so R3 != R1 and ops shrank.
		f.mustStage(viewItemField("table", r2, "Alpha", "status", "open", "blocked"))

		_, err := f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")
	})

	t.Run("replace flag clears R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		staged := f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		_, err := f.srv.stageOntologyEditSessionResponse(t.Context(), f.sessionID, OntologyEditSessionStageRequest{
			Ops: staged.Ops, Replace: true,
		})
		require.NoError(t, err)

		_, err = f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")
	})

	t.Run("non-field edit on same note clears R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo+"\n## Notes\n\nIntro\n")
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		defs, err := f.srv.ontologyDefinitions()
		require.NoError(t, err)
		section, err := f.srv.nodeReadScope(t.Context(), defs).Projection(t.Context(), ontology.NodeRef{
			NotePath: itemEditNote, Fragment: "Notes", Kind: ontology.NodeKindSection,
		})
		require.NoError(t, err)
		blocks := ontology.BuildNodeBody(section, defs.schema)
		require.NotEmpty(t, blocks)
		block := blocks[0]
		f.mustStage(OntologyEditOp{
			ID: "prose", Kind: "setNarrative",
			Path: section.Ref.String(), NodeID: section.Ref.NodeID, Structural: section.Ref.Structural,
			RangeStart: block.Range.Start, RangeEnd: block.Range.End,
			PreviousMarkdown: block.Markdown, Markdown: strings.Replace(block.Markdown, "Intro", "Updated intro", 1),
		})

		_, err = f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")
	})

	t.Run("ensureBlockID on same note clears R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))

		r2 := f.read()
		linkOp := r2.set("Bravo", 0, "done", "true")
		linkOp.ID = ""
		linkOp.Kind = "ensureBlockID"
		linkOp.Field = ""
		linkOp.FieldValue = nil
		linkOp.BlockID = "bravo-id"
		f.mustStage(linkOp)

		_, err := f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")
	})

	t.Run("switching to another row evicts prior row witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))
		r2 := f.read()
		f.mustStage(viewItemField("table", r2, "Bravo", "status", "blocked", "open"))

		_, err := f.stage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		require.ErrorContains(t, err, "reload")

		// Bravo's own R2 witness is active while Alpha's R1 witness was evicted.
		f.mustStage(viewItemField("table", r2, "Bravo", "done", "true", "false"))
		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+alice+"\n"+
				done("Bravo")+"  status:: blocked\n  assigned-to:: "+bob+"\n",
			f.save(),
		)
	})

	t.Run("commit clears retained R1 witness", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "done", "true", "false"))
		sessionID := f.sessionID
		require.Equal(t,
			done("Alpha")+"  status:: blocked\n  assigned-to:: "+alice+"\n"+bravo,
			f.save(),
		)
		_, err := f.srv.stageOntologyEditSessionResponse(t.Context(), sessionID, OntologyEditSessionStageRequest{
			Ops: []OntologyEditOp{viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice)},
		})
		require.ErrorContains(t, err, "reload")
	})

	t.Run("row length growth from R1 append still targets only same row", func(t *testing.T) {
		f := newRowPreviewWitnessFixture(t, alpha+bravo)
		f.mustStage(viewItemField("table", f.read(), "Alpha", "status", "blocked", "open"))
		r1 := f.read()
		f.mustStage(viewItemField("table", r1, "Alpha", "priority", "very-long-priority-value", ""))

		f.mustStage(viewLinkField(r1, "Alpha", 0, "assignedTo", bob, alice))
		_, err := f.stage(viewItemField("table", r1, "Bravo", "done", "true", "false"))
		require.ErrorContains(t, err, "reload")

		require.Equal(t,
			todo("Alpha")+"  status:: blocked\n  assigned-to:: "+bob+"\n  priority:: very-long-priority-value\n"+bravo,
			f.save(),
		)
	})
}
