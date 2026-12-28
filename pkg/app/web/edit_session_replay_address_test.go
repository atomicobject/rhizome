package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestOntologyEditSessions_OlderTableValueCannotReplaceLaterStage(t *testing.T) {
	f := newItemEditFixture(t, todo("Alpha")+"  priority:: old\n")
	page := f.read()
	current := viewItemField("table", page, "Alpha", "priority", "first", "old")
	stale := viewItemField("table", page, "Alpha", "priority", "second", "old")
	stale.ID = "delayed"
	f.mustStage(current)
	_, err := f.stage(stale)
	require.ErrorContains(t, err, "reload")
	require.Equal(t, todo("Alpha")+"  priority:: first\n", f.save())
}

func TestOntologyEditSessions_ReplacingProseCannotRetargetLaterHeadingEdits(t *testing.T) {
	for _, kind := range []string{"setField", "insertNarrative"} {
		t.Run(kind, func(t *testing.T) {
			fixture := prepareOntologyFixtureVault(t)
			const path = "specs/100-demo/spec.md"
			source := "---\nsummary: Demo\n---\n# Spec\n\n## Before\nOld\n## After\n"
			if kind == "setField" {
				source += "Original\n"
			}
			file := filepath.Join(fixture.root, path)
			require.NoError(t, os.WriteFile(file, []byte(source), 0o644))
			srv := newFixtureServer(t, fixture, nil)
			ctx := t.Context()
			defs, err := srv.ontologyDefinitions()
			require.NoError(t, err)
			scope := srv.nodeReadScope(ctx, defs)
			ref := func(title string) ontology.NodeRef {
				node, err := scope.Projection(ctx, ontology.NodeRef{NotePath: path, Fragment: title, Kind: ontology.NodeKindSection})
				require.NoError(t, err)
				return node.Ref
			}
			before, after := ref("Before"), ref("After")
			start := strings.Index(source, "Old")
			prose := OntologyEditOp{Kind: "setNarrative", ID: "prose", Path: before.String(), NodeID: before.NodeID, Structural: before.Structural, RangeStart: start, RangeEnd: start + 4, PreviousMarkdown: "Old\n", Markdown: "Longer"}
			later := OntologyEditOp{Kind: kind, ID: "later", Path: after.String(), NodeID: after.NodeID, Structural: after.Structural}
			if kind == "setField" {
				later.Field, later.Value = "title", "Last"
			} else {
				later.Markdown = "New body"
			}
			created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{prose, later}})
			require.NoError(t, err)
			prose.Markdown = "Old\n## After"
			if kind == "setField" {
				prose.Markdown += "\nInserted"
			}
			_, err = srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
				RequestID: "replace", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness, Ops: []OntologyEditOp{prose},
			})
			require.Error(t, err, "a new heading took the original target's offset and slug")
			saved, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, guardedSave(created))
			require.NoError(t, err)
			require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			if kind == "setField" {
				require.Equal(t, strings.NewReplacer("Old", "Longer", "## After", "## Last").Replace(source), string(data))
			} else {
				require.Equal(t, strings.Replace(source, "Old", "Longer", 1)+"New body\n\n", string(data))
			}
		})
	}
}

func TestOntologyEditSessions_AcceptedEditsSurviveReplayAndProse(t *testing.T) {
	t.Run("keep mine on conflicted section field", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		const path = "specs/100-demo/spec.md"
		file := filepath.Join(fixture.root, path)
		orig, err := os.ReadFile(file)
		require.NoError(t, err)
		// Drop block ID so the section exercises structural fingerprint resolution.
		base := strings.Replace(string(orig), "^validation\n", "", 1)
		require.NoError(t, os.WriteFile(file, []byte(base), 0o644))
		srv := newFixtureServer(t, fixture, nil)
		ctx := t.Context()

		defs, err := srv.ontologyDefinitions()
		require.NoError(t, err)
		node, err := srv.nodeReadScope(ctx, defs).Projection(ctx, ontology.NodeRef{NotePath: path, Fragment: "Validation story", Kind: ontology.NodeKindSection})
		require.NoError(t, err)
		ref := node.Ref
		op := OntologyEditOp{
			ID: "status-edit", Kind: "setField", Path: ref.String(), NodeID: ref.NodeID, Structural: ref.Structural,
			Field: "status", FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "IN_PROGRESS"},
			Expected: &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "scalar", Scalar: "READY"}},
		}
		created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{op}})
		require.NoError(t, err)

		// External edit changes the section field on disk, causing a conflict.
		disk := strings.Replace(base, "status:: READY", "status:: DONE", 1)
		require.NoError(t, os.WriteFile(file, []byte(disk), 0o644))

		// Keep mine resends the accepted op with updated expected field value.
		keep := created.Ops[0]
		keep.Expected = &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "scalar", Scalar: "DONE"}}
		replaced, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
			RequestID: "keep-mine", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
			Replace: true, Ops: []OntologyEditOp{keep},
		})
		require.NoError(t, err)
		saved, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, guardedSave(replaced))
		require.NoError(t, err)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		after, err := os.ReadFile(file)
		require.NoError(t, err)
		require.Contains(t, string(after), "status:: IN_PROGRESS")
	})

	t.Run("discard conflicted note keeps accepted item edit on another note", func(t *testing.T) {
		f := newItemEditFixture(t, todo("Alpha")+todo("Bravo"))
		const specPath = "specs/100-demo/spec.md"
		specFile := filepath.Join(f.srv.vaultDef().BasePath(), specPath)
		specOrig, err := os.ReadFile(specFile)
		require.NoError(t, err)

		itemOp := f.read().markDone("Bravo")
		specOp := OntologyEditOp{
			ID: "spec-summary", Kind: "setField", Path: specPath, Field: "summary",
			FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "Mine"},
			Expected:   &OntologyEditExpected{Field: &OntologyEditFieldValue{Kind: "scalar", Scalar: "Demo specification"}},
		}
		created, err := f.srv.createOntologyEditSessionResponse(t.Context(), OntologyEditSessionCreateRequest{
			Ops: []OntologyEditOp{specOp, itemOp},
		})
		require.NoError(t, err)
		f.sessionID = created.SessionID

		// Conflict spec note externally while also shifting the item's line offset on disk.
		require.NoError(t, os.WriteFile(specFile, []byte(strings.Replace(string(specOrig), "summary:", "summary: External\n# ", 1)), 0o644))
		f.write(todo("Inserted") + todo("Alpha") + todo("Bravo"))

		// Discard spec note, keeping the accepted item edit.
		kept := created.Ops[1]
		replaced, err := f.srv.stageOntologyEditSessionResponse(t.Context(), created.SessionID, OntologyEditSessionStageRequest{
			RequestID: "discard-spec", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
			Replace: true, Ops: []OntologyEditOp{kept},
		})
		require.NoError(t, err)
		require.Len(t, replaced.Ops, 1)
		saved, err := f.srv.commitOntologyEditSessionResponse(t.Context(), created.SessionID, guardedSave(replaced))
		require.NoError(t, err)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		require.Equal(t, todo("Inserted")+todo("Alpha")+done("Bravo"), f.items())
	})

	t.Run("section field then prose then same section field", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		const path = "specs/100-demo/spec.md"
		source := "---\nsummary: Demo\n---\n# Spec\n\n## Requirements\n\nTest\n\n## Stories\n\n### Alpha\nstatus:: READY\n\nOld prose\n"
		file := filepath.Join(fixture.root, path)
		require.NoError(t, os.WriteFile(file, []byte(source), 0o644))
		srv := newFixtureServer(t, fixture, nil)
		ctx := t.Context()

		defs, err := srv.ontologyDefinitions()
		require.NoError(t, err)
		node, err := srv.nodeReadScope(ctx, defs).Projection(ctx, ontology.NodeRef{NotePath: path, Fragment: "Alpha", Kind: ontology.NodeKindSection})
		require.NoError(t, err)
		ref := node.Ref
		first := OntologyEditOp{
			ID: "status-edit", Kind: "setField", Path: ref.String(), NodeID: ref.NodeID, Structural: ref.Structural,
			Field: "status", FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "IN_PROGRESS"},
		}
		created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{first}})
		require.NoError(t, err)

		reqNode, err := srv.nodeReadScope(ctx, defs).Projection(ctx, ontology.NodeRef{NotePath: path, Fragment: "Requirements", Kind: ontology.NodeKindSection})
		require.NoError(t, err)
		blocks := ontology.BuildNodeBody(reqNode, defs.schema)
		require.NotEmpty(t, blocks)
		block := blocks[0]
		prose := OntologyEditOp{
			ID: "prose-edit", Kind: "setNarrative", Path: reqNode.Ref.String(), NodeID: reqNode.Ref.NodeID, Structural: reqNode.Ref.Structural,
			RangeStart: block.Range.Start, RangeEnd: block.Range.End, PreviousMarkdown: block.Markdown, Markdown: "Updated prose",
		}
		withProse, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
			RequestID: "prose", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
			Ops: []OntologyEditOp{prose},
		})
		require.NoError(t, err)

		second := created.Ops[0]
		second.FieldValue = &OntologyEditFieldValue{Kind: "scalar", Scalar: "DONE"}
		updated, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
			RequestID: "status-again", ExpectedRevision: withProse.Revision, ExpectedWitness: withProse.SessionWitness,
			Ops: []OntologyEditOp{second},
		})
		require.NoError(t, err)
		saved, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, guardedSave(updated))
		require.NoError(t, err)
		require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
		after, err := os.ReadFile(file)
		require.NoError(t, err)
		require.Contains(t, string(after), "status:: DONE")
		require.Contains(t, string(after), "Updated prose")
	})

	t.Run("discard another note when accepted link edit owner was removed on disk", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
		schemaData, err := os.ReadFile(schemaPath)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(schemaPath, []byte(strings.Replace(string(schemaData), "status: String @field", "status: String @field\n  related: Spec @link", 1)), 0o644))

		const specPath = "specs/100-demo/spec.md"
		const planPath = "specs/100-demo/plan.md"
		specFile := filepath.Join(fixture.root, specPath)
		specOrig, err := os.ReadFile(specFile)
		require.NoError(t, err)
		srv := newFixtureServer(t, fixture, nil)
		ctx := t.Context()

		defs, err := srv.ontologyDefinitions()
		require.NoError(t, err)
		node, err := srv.nodeReadScope(ctx, defs).Projection(ctx, ontology.NodeRef{NotePath: specPath, Fragment: "Validation story", Kind: ontology.NodeKindSection})
		require.NoError(t, err)
		ref := node.Ref

		linkOp := OntologyEditOp{
			ID: "story-link", Kind: "setLinkField", Path: ref.String(), NodeID: ref.NodeID, Structural: ref.Structural,
			Field: "related", FieldValue: &OntologyEditFieldValue{Kind: "list", Items: []string{"specs/100-demo/spec"}},
		}
		planOp := OntologyEditOp{
			ID: "plan-summary", Kind: "setField", Path: planPath, Field: "summary",
			FieldValue: &OntologyEditFieldValue{Kind: "scalar", Scalar: "Changed plan"},
		}
		created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{linkOp, planOp}})
		require.NoError(t, err)

		// Another program removes the anchored story section on disk.
		withoutStory := strings.Split(string(specOrig), "### Validation story")[0]
		require.NoError(t, os.WriteFile(specFile, []byte(withoutStory), 0o644))

		// Discarding plan.md resends only the accepted link edit on spec.md.
		replaced, err := srv.stageOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionStageRequest{
			RequestID: "discard-plan", ExpectedRevision: created.Revision, ExpectedWitness: created.SessionWitness,
			Replace: true, Ops: []OntologyEditOp{created.Ops[0]},
		})
		require.NoError(t, err)
		require.Len(t, replaced.Ops, 1)
		require.Equal(t, created.Ops[0].ID, replaced.Ops[0].ID)
	})
}

func TestOntologyEditSessions_NarrativePreservesUnchangedItemInBlock(t *testing.T) {
	f := newItemEditFixture(t, "Intro paragraph\n\n"+todo("Alpha"))
	ctx := t.Context()
	defs, err := f.srv.ontologyDefinitions()
	require.NoError(t, err)
	section, err := f.srv.nodeReadScope(ctx, defs).Projection(ctx, ontology.NodeRef{
		NotePath: itemEditNote, Fragment: "Action Items", Kind: ontology.NodeKindSection,
	})
	require.NoError(t, err)
	blocks := ontology.BuildNodeBody(section, defs.schema)
	require.NotEmpty(t, blocks)
	block := blocks[0]
	require.Contains(t, block.Markdown, "Intro paragraph")
	require.Contains(t, block.Markdown, "Alpha")
	page := f.read()
	prose := OntologyEditOp{
		ID: "prose", Kind: "setNarrative", Path: section.Ref.String(), NodeID: section.Ref.NodeID, Structural: section.Ref.Structural,
		RangeStart: block.Range.Start, RangeEnd: block.Range.End, PreviousMarkdown: block.Markdown,
		Markdown: strings.Replace(block.Markdown, "Intro paragraph", "Longer intro paragraph", 1),
	}
	item := page.markDone("Alpha")
	created, err := f.srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{prose, item}})
	require.NoError(t, err)
	saved, err := f.srv.commitOntologyEditSessionResponse(ctx, created.SessionID, guardedSave(created))
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
	require.Equal(t, "Longer intro paragraph\n\n"+done("Alpha"), f.items())
}
