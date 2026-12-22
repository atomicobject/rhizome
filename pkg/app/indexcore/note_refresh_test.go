package indexcore_test

import (
	"context"
	"errors"
	"fmt"

	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/html"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/noteformat/structured"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestScopedNoteEditMatchesFreshRebuild(t *testing.T) {
	t.Parallel()
	const plain = "# Target\n\n## Details\n\nSome text.\n"
	const linked = "# Source\nSee [[target#Details]].\n"
	for _, tt := range []struct {
		name, source, before, after string
	}{
		{"body", linked, plain, "# Target\n\n## Details\n\nNew text.\n"},
		{"editor replacement", linked, plain, "# Target\n\n## Details\n\nReplacement text.\n"},
		{"aliases", "# Source\nSee [[Old Alias]], [[New Alias]].\n", "---\naliases: [Old Alias]\n---\n" + plain, "---\naliases: [New Alias]\n---\n" + plain},
		{"fragment targets", linked, plain, "# Target\n\n## Summary\n\nSome text.\n"},
		{"outgoing graph links", linked, plain + "See [[untouched]].\n", plain + "See [[source]].\n"},
		{"typed relation", linked, plain, "---\npeer: source\n---\n" + plain},
		{"resolved type", "---\npeer: target\n---\n" + linked, plain, "---\ntype: Alternate\n---\n" + plain},
		{"retirement", linked, plain, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, fresh := newFixture(t), newFixture(t)
			for _, fixture := range []*fixture{f, fresh} {
				writeFixtureNote(t, fixture, ".rhizome/ontology/schema.graphql", `
type Record @node(paths: ["notes/*.md"]) {
  title: String
  peer: Record @link(inverse: "peer")
}
type Alternate @node(matches: ["type:Alternate"]) { title: String }
`)
				writeFixtureNote(t, fixture, "notes/source.md", tt.source)
			}
			writeFixtureNote(t, f, "notes/target.md", tt.before)
			initial := f.publish(t, f.request)
			for _, w := range initial.DerivedWork {
				require.NoError(t, f.store.AckDerivedWork(t.Context(), []anchors.DerivedWork{w}))
			}
			for _, fixture := range []*fixture{f, fresh} {
				if tt.after == "" {
					require.NoError(t, os.Remove(filepath.Join(fixture.root, "notes/target.md")))
				} else if tt.name == "editor replacement" {
					writeFixtureNote(t, fixture, "notes/target.md.tmp", tt.after)
					require.NoError(t, os.Rename(filepath.Join(fixture.root, "notes/target.md.tmp"), filepath.Join(fixture.root, "notes/target.md")))
				} else {
					writeFixtureNote(t, fixture, "notes/target.md", tt.after)
				}
			}
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			if tt.name == "editor replacement" {
				scoped.Paths = append(scoped.Paths, "notes/target.md.tmp")
			}
			result := f.publish(t, scoped)
			require.False(t, result.FullDiscovery)
			for _, w := range result.DerivedWork {
				require.NotEqual(t, anchors.DerivedCode, w.Kind, "note edit without code-anchor doc-link changes must not queue DerivedCode work (got path=%q)", w.Path)
			}
			hasCodeWork, err := f.store.HasDerivedWork(t.Context(), anchors.DerivedCode)
			require.NoError(t, err)
			require.False(t, hasCodeWork, "note edit without code-anchor doc-link changes must not leave DerivedCode tickets in store")
			switch tt.name {
			case "body", "editor replacement", "fragment targets":
				require.Equal(t, 1, result.Ontology.Assessed)
			case "outgoing graph links":
				require.Equal(t, 3, result.Ontology.Assessed, "the edited note, and the notes it stopped and started linking to")
			}
			if tt.name == "resolved type" {
				resolved, err := f.store.OntologyTypesByPaths(t.Context(), []string{"notes/target.md"})
				require.NoError(t, err)
				require.Equal(t, "Alternate", resolved["notes/target.md"].TypeName)
			}
			if tt.name == "typed relation" {
				require.Greater(t, result.Ontology.Assessed, 1)
			}
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
		})
	}
}

func TestInPlaceNoteEditRecoversInterruptedPublication(t *testing.T) {
	t.Parallel()
	const sameLinks = "# Target\nUpdated. See [[source]].\n"
	for _, tt := range []struct {
		name, after   string
		afterMetadata bool
	}{
		{"before ingestion", sameLinks, false},
		{"after metadata", sameLinks, true},
		{"after metadata moved a link", "# Target\nUpdated. See [[untouched]].\n", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, fresh := newFixture(t), newFixture(t)
			ctx := t.Context()
			f.publish(t, f.request)
			priorEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
			require.NoError(t, err)
			for _, fixture := range []*fixture{f, fresh} {
				writeFixtureNote(t, fixture, "notes/target.md", tt.after)
			}
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			discovery, err := indexcore.Discover(ctx, scoped, f.store)
			require.NoError(t, err)
			failed := errors.New("interrupted structural publication")
			var writer indexcore.Writer = f.writer
			var options indexcore.PublishOptions
			if tt.afterMetadata {
				writer = stopBeforeOntology{Writer: writer, err: failed}
			} else {
				options.AfterPreparedOwnershipCommit = func(_ context.Context) error { return failed }
			}
			_, err = indexcore.Publish(ctx, f.lease, scoped, discovery, f.service, f.store, writer, options)
			require.ErrorIs(t, err, failed)
			_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
			require.NoError(t, err)
			require.True(t, pending)
			metadata, err := f.store.GetNoteMetadataState(ctx)
			require.NoError(t, err)
			require.Equal(t, tt.afterMetadata, metadata.Ready)
			if tt.after == sameLinks {
				retainedEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
				require.NoError(t, err)
				require.Equal(t, priorEdges, retainedEdges)
			}

			recovered := f.publish(t, scoped)
			require.True(t, recovered.FullDiscovery)
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
		})
	}
}

type stopBeforeOntology struct {
	indexcore.Writer
	err error
}

func (w stopBeforeOntology) SubmitOntologyDelta(context.Context, sqlite.OntologyDelta) error {
	return w.err
}

func recordFixture(t *testing.T) *fixture {
	t.Helper()
	registry, err := noteformat.NewRegistry(markdown.New(), html.New(), structured.NewYAML())
	require.NoError(t, err)
	runtime, err := noteformat.NewRuntime(registry, markdown.New(), html.New(), structured.NewYAML())
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(runtime)
	require.NoError(t, err)
	f := newFixture(t)
	f.request.NoteMetadata = indexer
	f.request.VaultDefinition.Includes = []string{"notes/*.md", "notes/*.html", "model/*.yaml"}
	require.NoError(t, os.MkdirAll(filepath.Join(f.root, "model"), 0o755))
	return f
}

// Unedited notes and records refer to an item inside the edited note. Nothing
// they published may go stale when that item is renamed, removed or retyped.
// The schema compiler rejects @link fields typed as an embedded item, and record
// references resolve only to records and whole notes.
func TestEditedReferenceTargetsMatchFreshRebuild(t *testing.T) {
	t.Parallel()
	const story = "# Target\n\n## Details\n\nBody. ^story\n\n- [ ] Task #todo ^item\n"
	for _, tt := range []struct {
		name  string
		edits []string // successive contents of notes/target.md
	}{
		{"rename a block ID", []string{strings.ReplaceAll(story, "^story", "^tale")}},
		{"remove a block ID, then restore it", []string{strings.ReplaceAll(story, " ^story", ""), story}},
		{"rename a heading", []string{strings.ReplaceAll(story, "Details", "Summary")}},
		{"remove a heading, then restore it", []string{strings.ReplaceAll(story, "## Details\n\n", ""), story}},
		{"rename the title", []string{strings.ReplaceAll(story, "# Target", "# Renamed")}},
		{"retype an embedded item", []string{strings.ReplaceAll(story, "#todo", "#question"), story}},
		{"rename an embedded item's block ID", []string{strings.ReplaceAll(story, "^item", "^task")}},
		{"remove an embedded item, then restore it", []string{strings.ReplaceAll(story, "- [ ] Task #todo ^item\n", ""), story}},
	} {
		for _, cited := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cited by a record %t", tt.name, cited), func(t *testing.T) {
				t.Parallel()
				f, fresh := recordFixture(t), recordFixture(t)
				for _, fx := range []*fixture{f, fresh} {
					writeFixtureNote(t, fx, ".rhizome/ontology/schema.graphql", `
type Record @node(paths: ["notes/*.md"]) {
  title: String
  peer: Record @link
  peers: [Record!] @link(inverse: "peers")
}
type Todo implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#todo", paths: ["notes/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  about: Record @link
}
type Question implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#question", paths: ["notes/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
type Row @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "rows", key: {field: "id"}, title: ["$key"], space: "test", logicalKind: "row") {
  cites: [String!] @field(path: "cites") @references(to: ["Record"], targetKey: "$fileStem", mode: STRICT, values: ELEMENTS, edge: {name: "cites"})
}
`)
					writeFixtureNote(t, fx, "notes/block.md", "---\npeer: \"[[target#^story]]\"\n---\n# Block\n")
					writeFixtureNote(t, fx, "notes/heading.md", "---\npeer: \"[[target#Details]]\"\npeers: [\"[[target#Details]]\"]\n---\n# Heading\n")
					writeFixtureNote(t, fx, "notes/item.md", "---\npeer: \"[[target#^item]]\"\n---\n# Item\n\n- [ ] Ask #todo\n  about:: [[target#^item]]\n")
					if cited {
						writeFixtureNote(t, fx, "model/rows.yaml", "rows:\n  - id: A\n    cites: [target]\n")
					}
				}
				writeFixtureNote(t, f, "notes/target.md", story)
				f.publish(t, f.request)
				scoped := f.request
				scoped.Paths = []paths.RelPath{"notes/target.md"}
				for _, text := range tt.edits {
					writeFixtureNote(t, f, "notes/target.md", text)
					result := f.publish(t, scoped)
					require.False(t, result.FullDiscovery)
					if !cited { // a cited note rebinds its records through the full plan
						require.Equal(t, 1, result.Ontology.Assessed)
					}
					writeFixtureNote(t, fresh, "notes/target.md", text)
					fresh.publish(t, fresh.request)
					requireSamePublishedStructure(t, f, fresh)
				}
				edges, err := f.store.OntologyEdgesForPaths(t.Context(), []string{"notes/target.md"}, false, "", 0)
				require.NoError(t, err)
				incoming := map[string]bool{}
				for _, edge := range edges {
					if edge.DstPath == "notes/target.md" {
						incoming[edge.SrcPath+" "+edge.RelationName] = true
					}
				}
				wanted := []string{"notes/block.md peer", "notes/heading.md peer", "notes/heading.md peers", "notes/item.md peer", "notes/item.md about"}
				if cited {
					wanted = append(wanted, "model/rows.yaml cites")
				}
				for _, want := range wanted {
					require.True(t, incoming[want], "%s must point at the edited note; have %v", want, incoming)
				}
			})
		}
	}
}

// Editing a heading can turn the text under it into a typed section, whose
// links then become relations to notes the edit never touched.
func TestActivatedSectionRelationsMatchFreshRebuild(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, decision, before, after string }{
		{"heading activates a Markdown link", "# Decision\n", "# Spec\n\n## Other\n\nSee [Decision](decision.md).\n", "# Spec\n\n## Requirements\n\nSee [Decision](decision.md).\n"},
		{"heading activates a link to a referencing note", "---\nspec: target\n---\n# Decision\n", "# Spec\n\n## Other\n\nSee [Decision](decision.md).\n", "# Spec\n\n## Requirements\n\nSee [Decision](decision.md).\n"},
		{"heading activates an item's plain link field", "# Decision\n", "# Spec\n\n## Other\n\n### Story\n\nowner:: decision\n^s1\n", "# Spec\n\n## Requirements\n\n### Story\n\nowner:: decision\n^s1\n"},
		{"body adds a Markdown link", "# Decision\n", "# Spec\n\n## Requirements\n\nNone.\n", "# Spec\n\n## Requirements\n\nSee [Decision](decision.md).\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, fresh := newFixture(t), newFixture(t)
			for _, fx := range []*fixture{f, fresh} {
				writeFixtureNote(t, fx, ".rhizome/ontology/schema.graphql", `
type Spec @node(paths: ["notes/target.md"]) {
  title: String
  requirements: Requirements @contains(level: H2, heading: "Requirements")
}
type Requirements implements Section {
  decisions: [Decision!] @neighbors(direction: OUTBOUND, type: "Decision", scope: SUBTREE)
  stories: [Story!] @contains(level: H3)
}
type Story implements Section @node(locator: EMBEDDED) {
  owner: Decision @link
}
type Decision @node(paths: ["notes/decision.md"]) {
  title: String
  spec: Spec @link
}
`)
				writeFixtureNote(t, fx, "notes/decision.md", tt.decision)
			}
			writeFixtureNote(t, f, "notes/target.md", tt.before)
			f.publish(t, f.request)
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			writeFixtureNote(t, f, "notes/target.md", tt.after)
			require.False(t, f.publish(t, scoped).FullDiscovery)
			writeFixtureNote(t, fresh, "notes/target.md", tt.after)
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
			edges, err := fresh.store.OntologyEdgesForPaths(t.Context(), []string{"notes/target.md"}, false, "", 0)
			require.NoError(t, err)
			require.True(t, slices.ContainsFunc(edges, func(e sqlite.OntologyEdgeRow) bool {
				return e.SrcPath == "notes/target.md" && e.DstPath == "notes/decision.md"
			}), "a fresh build must have the relation; have %v", edges)
		})
	}
}

// A note that gains the type a section asks for becomes that section's relation,
// even when only a Markdown link or an item's plain field reaches it.
func TestRetypedLinkTargetMatchesFreshRebuild(t *testing.T) {
	t.Parallel()
	const typeOnly, typeAndHeading = "---\ntags: [decision]\n---\n# Target\n\n## Old\n", "---\ntags: [decision]\n---\n# Target\n\n## New\n"
	const link, item = "See [Decision](target.md).\n", "### Story\n\nowner:: target\n^s1\n"
	for _, tt := range []struct{ name, reference, after string }{
		{"Markdown link, type only", link, typeOnly},
		{"Markdown link, type and heading", link, typeAndHeading},
		{"item field, type only", item, typeOnly},
		{"item field, type and heading", item, typeAndHeading},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, fresh := newFixture(t), newFixture(t)
			for _, fx := range []*fixture{f, fresh} {
				writeFixtureNote(t, fx, ".rhizome/ontology/schema.graphql", `
type Spec @node(paths: ["notes/spec.md"]) {
  requirements: Requirements @contains(level: H2, heading: "Requirements")
}
type Requirements implements Section {
  decisions: [Decision!] @neighbors(direction: OUTBOUND, type: "Decision", scope: SUBTREE)
  stories: [Story!] @contains(level: H3)
}
type Story implements Section @node(locator: EMBEDDED) {
  owner: Decision @link
}
type Decision @node(matches: ["tag:decision"]) { title: String }
`)
				writeFixtureNote(t, fx, "notes/spec.md", "# Spec\n\n## Requirements\n\n"+tt.reference)
			}
			writeFixtureNote(t, f, "notes/target.md", "# Target\n\n## Old\n")
			f.publish(t, f.request)
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			writeFixtureNote(t, f, "notes/target.md", tt.after)
			require.False(t, f.publish(t, scoped).FullDiscovery)
			writeFixtureNote(t, fresh, "notes/target.md", tt.after)
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
			edges, err := fresh.store.OntologyEdgesForPaths(t.Context(), []string{"notes/spec.md"}, false, "", 0)
			require.NoError(t, err)
			require.NotEmpty(t, edges, "a fresh build must have the relation")
		})
	}
}

// A section link the graph cannot settle leaves no edge to its target, so a note
// that changes type and shape in one save must rebuild its neighbors' neighbors.
func TestRetypedAndReshapedTargetReachesUnsettledSectionLinks(t *testing.T) {
	t.Parallel()
	const alias, tag = "aliases: [Shared]\n", "tags: [decision]\n"
	note := func(properties, body string) string {
		if properties != "" {
			properties = "---\n" + properties + "---\n"
		}
		return properties + body
	}
	for _, tt := range []struct {
		name, links, reference string
		source, before, after  string
	}{
		{"ambiguous alias gains its type", obsidian.LinkTypeBoth, "[[Shared]]",
			note(alias, "# Source\n\n[[target]]\n"), note(alias, "# Target\n\n## Old\n"), note(alias+tag, "# Target\n\n## New\n")},
		{"ambiguous alias loses one type", obsidian.LinkTypeBoth, "[[Shared]]",
			note(alias+tag, "# Source\n\n[[target]]\n"), note(alias+tag, "# Target\n\n## Old\n"), note(alias, "# Target\n\n## New\n")},
		{"ambiguous alias gains its type and a link", obsidian.LinkTypeBoth, "[[Shared]]",
			note(alias, "# Source\n\n[[target]]\n"), note(alias, "# Target\n"), note(alias+tag, "# Target\n\n[[untouched]]\n")},
		{"link syntax the vault does not index", obsidian.LinkTypeWikilinks, "[D](target.md)",
			"# Source\n\n[[target]]\n", "# Target\n\n## Old\n", note(tag, "# Target\n\n## New\n")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, fresh := newFixture(t), newFixture(t)
			for _, fx := range []*fixture{f, fresh} {
				fx.request.VaultDefinition.Links = tt.links
				writeFixtureNote(t, fx, ".rhizome/ontology/schema.graphql", `
type Spec @node(paths: ["notes/spec.md"]) {
  requirements: Requirements @contains(level: H2, heading: "Requirements")
}
type Requirements implements Section {
  decisions: [Decision!] @neighbors(direction: OUTBOUND, type: "Decision", scope: SUBTREE)
}
type Decision @node(matches: ["tag:decision"]) { title: String }
`)
				writeFixtureNote(t, fx, "notes/source.md", tt.source)
				writeFixtureNote(t, fx, "notes/spec.md", "# Spec\n\n[[source]]\n\n## Requirements\n\n"+tt.reference+"\n")
			}
			writeFixtureNote(t, f, "notes/target.md", tt.before)
			f.publish(t, f.request)
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			writeFixtureNote(t, f, "notes/target.md", tt.after)
			require.False(t, f.publish(t, scoped).FullDiscovery)
			writeFixtureNote(t, fresh, "notes/target.md", tt.after)
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
			edges, err := fresh.store.OntologyEdgesForPaths(t.Context(), []string{"notes/spec.md"}, false, "", 0)
			require.NoError(t, err)
			require.True(t, slices.ContainsFunc(edges, func(e sqlite.OntologyEdgeRow) bool {
				return e.SrcPath == "notes/spec.md" && e.RelationName == "decisions"
			}), "a fresh build must have the relation; have %v", edges)
		})
	}
}

// Positional records are numbered across every host file, so a link that makes
// one host's backlinks stale must rebind them all.
func TestLinkToRecordHostKeepsRecordNumbering(t *testing.T) {
	t.Parallel()
	f, fresh := recordFixture(t), recordFixture(t)
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "model/a.yaml", "positions: [one]\n")
		writeFixtureNote(t, fx, "model/b.yaml", "positions: [two]\n")
		writeFixtureNote(t, fx, ".rhizome/ontology/schema.graphql", `
type Record @node(paths: ["notes/*.md"]) { title: String }
type Position @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "positions", key: null, title: ["$value"], scalarAs: "id", space: "test", logicalKind: "position") { id: String @field(path: "id") }
`)
	}
	f.publish(t, f.request)
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/target.md", "# Target\nSee [[source]] and [[model/b.yaml]].\n")
	}
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	require.False(t, f.publish(t, scoped).FullDiscovery)
	fresh.publish(t, fresh.request)
	edges, err := f.store.AllGraphDocEdgesWithConfidence(t.Context())
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(edges, func(e sqlite.GraphDocEdge) bool { return e.DstPath == "model/b.yaml" }))
	requireSamePublishedStructure(t, f, fresh)
}

func TestRedisplayedNoteReportsReferencingNotesChanged(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, source, after string }{
		{"title through a wikilink", "# Source\nSee [[target]].\n", "# Renamed\n\n### Old ^story\n"},
		{"title through a Markdown link", "# Source\nSee [Target](target.md).\n", "# Renamed\n\n### Old ^story\n"},
		{"title through an HTML link", "<p><a href=\"target.md\">go</a></p>\n", "# Renamed\n\n### Old ^story\n"},
		{"title through a typed relation", "---\npeer: target\n---\n# Source\n", "# Renamed\n\n### Old ^story\n"},
		{"summary link in an embed", "# Source\n![[target]]\n", "# Target\nsummary:: See [[untouched]]\n\n### Old ^story\n"},
		{"embedded section", "# Source\n![[target#^story]]\n", "# Target\n\n### New ^story\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := recordFixture(t)
			writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", `type Record @node(paths: ["notes/*.md"]) { title: String peer: Record @link }`)
			source := "notes/source.md"
			if tt.name == "title through an HTML link" {
				source = "notes/page.html"
			}
			writeFixtureNote(t, f, source, tt.source)
			writeFixtureNote(t, f, "notes/target.md", "# Target\n\n### Old ^story\n")
			f.publish(t, f.request)
			writeFixtureNote(t, f, "notes/target.md", tt.after)
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			result := f.publish(t, scoped)
			require.Contains(t, result.Notes.ChangedPaths, source)
			assessed := 1
			if tt.name == "summary link in an embed" {
				assessed = 2 // the new destination's backlinks changed
			}
			require.Equal(t, assessed, result.Ontology.Assessed)
		})
	}
}

func TestInPlaceNoteEditRepairsStaleOntologyWitness(t *testing.T) {
	t.Parallel()
	f, fresh := newFixture(t), newFixture(t)
	f.publish(t, f.request)
	require.NoError(t, f.store.UpsertOntologyNoteStates(t.Context(), []sqlite.OntologyNoteStateRow{
		{NotePath: "notes/source.md", SchemaHash: "stale", InputFingerprint: "stale"},
	}))
	for _, fixture := range []*fixture{f, fresh} {
		writeFixtureNote(t, fixture, "notes/target.md", "# Target\nUpdated. See [[source]].\n")
	}
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	require.Greater(t, f.publish(t, scoped).Ontology.Assessed, 1)
	fresh.publish(t, fresh.request)
	requireSamePublishedStructure(t, f, fresh)
}

func TestScopedNoteBatchEditFallbackMatchesFreshRebuild(t *testing.T) {
	const plainTarget = "# Target\n\n## Details\n\nSome text.\n"
	const plainSource = "---\npeer: target\n---\n# Source\nSee [[target#Details]].\n"
	const watcher = "---\npeer: target\n---\n# Watcher\nSee [[target]].\n"
	for _, tt := range []struct {
		name, targetAfter, sourceAfter string
		expectAssessed                 int
	}{
		{
			name:           "in_place_body_batch",
			targetAfter:    "# Target\n\n## Details\n\nUpdated body text.\n",
			sourceAfter:    "---\npeer: target\n---\n# Source\nUpdated source body. See [[target#Details]].\n",
			expectAssessed: 2,
		},
		{
			name:           "heading_change_in_one_note",
			targetAfter:    "# Target\n\n## Renamed\n\nUpdated body text.\n",
			sourceAfter:    "---\npeer: target\n---\n# Source\nUpdated source body. See [[target#Details]].\n",
			expectAssessed: 2,
		},
		{
			name:        "alias_change_in_one_note",
			targetAfter: "---\naliases: [New Target Alias]\n---\n" + plainTarget,
			sourceAfter: "---\npeer: target\n---\n# Source\nUpdated source body. See [[target#Details]].\n",
		},
		{
			name:        "resolved_type_change_in_one_note",
			targetAfter: "---\ntype: Alternate\n---\n" + plainTarget,
			sourceAfter: "---\npeer: target\n---\n# Source\nUpdated source body. See [[target#Details]].\n",
		},
		{
			name:        "inverse_relation_change_in_one_note",
			targetAfter: "---\npeer: watcher\n---\n" + plainTarget,
			sourceAfter: "---\npeer: target\n---\n# Source\nUpdated source body. See [[target#Details]].\n",
		},
		{
			name:        "mixed_edit_and_delete",
			targetAfter: "",
			sourceAfter: "---\npeer: target\n---\n# Source\nUpdated after target removal.\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, fresh := newFixture(t), newFixture(t)
			for _, fx := range []*fixture{f, fresh} {
				writeFixtureNote(t, fx, ".rhizome/ontology/schema.graphql", `
type Record @node(paths: ["notes/*.md"]) {
  title: String
  peer: Record @link(inverse: "peer")
}
type Alternate @node(matches: ["type:Alternate"]) { title: String }
`)
				writeFixtureNote(t, fx, "notes/source.md", plainSource)
				writeFixtureNote(t, fx, "notes/watcher.md", watcher)
			}
			writeFixtureNote(t, f, "notes/target.md", plainTarget)
			initial := f.publish(t, f.request)
			for _, w := range initial.DerivedWork {
				require.NoError(t, f.store.AckDerivedWork(t.Context(), []anchors.DerivedWork{w}))
			}
			for _, fx := range []*fixture{f, fresh} {
				if tt.targetAfter == "" {
					require.NoError(t, os.Remove(filepath.Join(fx.root, "notes/target.md")))
				} else {
					writeFixtureNote(t, fx, "notes/target.md", tt.targetAfter)
				}
				writeFixtureNote(t, fx, "notes/source.md", tt.sourceAfter)
			}
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/source.md", "notes/target.md"}
			orderWriter := &recordingOntologyOrderWriter{Writer: f.writer}
			discovery, err := indexcore.Discover(t.Context(), scoped, f.store)
			require.NoError(t, err)
			result, err := indexcore.Publish(t.Context(), f.lease, scoped, discovery, f.service, f.store, orderWriter, indexcore.PublishOptions{})
			require.NoError(t, err)
			require.NoError(t, f.writer.FlushAndWait(t.Context()))
			require.False(t, result.FullDiscovery)
			for _, w := range result.DerivedWork {
				require.NotEqual(t, anchors.DerivedCode, w.Kind, "note batch without code-anchor doc-link changes must not queue DerivedCode")
			}
			ontologyTickets := make([]string, 0)
			noteTickets := make([]string, 0)
			for _, w := range result.DerivedWork {
				switch w.Kind {
				case anchors.DerivedOntology:
					ontologyTickets = append(ontologyTickets, w.Path)
				case anchors.DerivedNotes:
					noteTickets = append(noteTickets, w.Path)
				}
			}
			switch tt.name {
			case "in_place_body_batch", "heading_change_in_one_note":
				require.Equal(t, tt.expectAssessed, result.Ontology.Assessed)
				changed := []string{"notes/source.md", "notes/target.md"}
				if tt.name == "heading_change_in_one_note" {
					changed = append(changed, "notes/watcher.md") // may display the old heading
				}
				require.Equal(t, changed, result.Notes.ChangedPaths)
				require.Equal(t, []string{"notes/source.md", "notes/target.md"}, ontologyTickets)
				require.Equal(t, []string{"notes/source.md", "notes/target.md"}, noteTickets)
				require.False(t, orderWriter.watcherMarkedBeforeDelta, "a batch that keeps every link must not mark unrelated watcher dirty")
			case "resolved_type_change_in_one_note", "inverse_relation_change_in_one_note":
				require.True(t, orderWriter.watcherMarkedBeforeDelta, "dependent watcher DerivedOntology ticket must be recorded write-ahead before SubmitOntologyDelta")
				require.Contains(t, result.Notes.ChangedPaths, "notes/watcher.md", "dependent watcher must remain in ChangedPaths for watcher notifications")
				require.Contains(t, ontologyTickets, "notes/watcher.md", "dependent watcher must receive a DerivedOntology ticket")
				pendingOnto, err := f.store.PendingDerivedWorkForKind(t.Context(), anchors.DerivedOntology, time.Now(), 32)
				require.NoError(t, err)
				var pendingPaths []string
				for _, w := range pendingOnto {
					pendingPaths = append(pendingPaths, w.Path)
				}
				require.Contains(t, pendingPaths, "notes/watcher.md", "persisted DerivedOntology work must include dependent watcher")
			}
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
		})
	}
}

type recordingOntologyOrderWriter struct {
	indexcore.Writer
	sawOntologyDelta                bool
	watcherMarkedBeforeDelta        bool
	globalOntologyMarkedBeforeDelta bool
}

func (w *recordingOntologyOrderWriter) SubmitDerivedDirty(ctx context.Context, scopes []anchors.DerivedScope) ([]anchors.DerivedWork, error) {
	if !w.sawOntologyDelta {
		for _, scope := range scopes {
			if scope.Kind == anchors.DerivedOntology && scope.Path == "notes/watcher.md" {
				w.watcherMarkedBeforeDelta = true
			}
			if scope.Kind == anchors.DerivedOntology && scope.Path == "" {
				w.globalOntologyMarkedBeforeDelta = true
			}
		}
	}
	return w.Writer.SubmitDerivedDirty(ctx, scopes)
}

func (w *recordingOntologyOrderWriter) SubmitOntologyDelta(ctx context.Context, delta sqlite.OntologyDelta) error {
	w.sawOntologyDelta = true
	return w.Writer.SubmitOntologyDelta(ctx, delta)
}

func TestScopedNoteEditEmptySchemaResetDoesNotPromoteGlobalDerivedWork(t *testing.T) {
	t.Run("plain_vault_without_schema_stays_path_scoped", func(t *testing.T) {
		f := newFixture(t)
		require.NoError(t, os.Remove(filepath.Join(f.root, ".rhizome/ontology/schema.graphql")))
		initial := f.publish(t, f.request)
		for _, w := range initial.DerivedWork {
			require.NoError(t, f.store.AckDerivedWork(t.Context(), []anchors.DerivedWork{w}))
		}

		writeFixtureNote(t, f, "notes/target.md", "# Target\nUpdated plain body. See [[source]].\n")
		scoped := f.request
		scoped.Paths = []paths.RelPath{"notes/target.md"}
		orderWriter := &recordingOntologyOrderWriter{Writer: f.writer}
		discovery, err := indexcore.Discover(t.Context(), scoped, f.store)
		require.NoError(t, err)
		result, err := indexcore.Publish(t.Context(), f.lease, scoped, discovery, f.service, f.store, orderWriter, indexcore.PublishOptions{})
		require.NoError(t, err)
		require.NoError(t, f.writer.FlushAndWait(t.Context()))
		require.False(t, orderWriter.globalOntologyMarkedBeforeDelta, "plain vault without prior schema must not promote scoped save to global DerivedOntology")
		var ontoPaths []string
		for _, w := range result.DerivedWork {
			if w.Kind == anchors.DerivedOntology {
				ontoPaths = append(ontoPaths, w.Path)
			}
		}
		require.Equal(t, []string{"notes/target.md"}, ontoPaths)
	})

	t.Run("removing_existing_schema_promotes_global_derived_ontology_write_ahead", func(t *testing.T) {
		f := newFixture(t)
		initial := f.publish(t, f.request)
		for _, w := range initial.DerivedWork {
			require.NoError(t, f.store.AckDerivedWork(t.Context(), []anchors.DerivedWork{w}))
		}

		require.NoError(t, os.Remove(filepath.Join(f.root, ".rhizome/ontology/schema.graphql")))
		writeFixtureNote(t, f, "notes/target.md", "# Target\nUpdated after schema removal.\n")
		scoped := f.request
		scoped.Paths = []paths.RelPath{"notes/target.md"}
		orderWriter := &recordingOntologyOrderWriter{Writer: f.writer}
		discovery, err := indexcore.Discover(t.Context(), scoped, f.store)
		require.NoError(t, err)
		result, err := indexcore.Publish(t.Context(), f.lease, scoped, discovery, f.service, f.store, orderWriter, indexcore.PublishOptions{})
		require.NoError(t, err)
		require.NoError(t, f.writer.FlushAndWait(t.Context()))
		require.True(t, orderWriter.globalOntologyMarkedBeforeDelta, "removing an existing schema must mark global DerivedOntology write-ahead")
		var ontoPaths []string
		for _, w := range result.DerivedWork {
			if w.Kind == anchors.DerivedOntology {
				ontoPaths = append(ontoPaths, w.Path)
			}
		}
		require.Equal(t, []string{""}, ontoPaths)
	})
}

func writeFixtureNote(t *testing.T, f *fixture, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.root, path), []byte(content), 0600))
}

func requireSamePublishedStructure(t *testing.T, incremental, fresh *fixture) {
	t.Helper()
	ctx := t.Context()
	edges, err := incremental.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	freshEdges, err := fresh.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	require.Equal(t, freshEdges, edges)
	snapshot := func(f *fixture) sqlite.OntologyReadinessSnapshot {
		t.Helper()
		formats, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		readiness, err := f.store.GetOntologyReadiness(ctx, ontology.OntologyProviderHash(formats))
		require.NoError(t, err)
		require.True(t, readiness.Ready, readiness.SchemaState.ErrorJSON)
		_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
		require.NoError(t, err)
		require.False(t, pending)
		v, err := f.store.OntologyReadinessSnapshot(ctx)
		require.NoError(t, err)
		v.MetadataState.LoadedAt, v.SchemaState.LoadedAt = 0, 0
		v.MetadataState.NotesHash, v.SchemaState.NotesHash = "", ""
		if v.SchemaState.ErrorJSON == "null" { // no issues, as is the "[]" left once an issue clears
			v.SchemaState.ErrorJSON = "[]"
		}
		for i := range v.Metadata {
			row := &v.Metadata[i]
			row.NoteID, row.IndexedAt, row.Mtime, row.Projection.UpdatedAt = 0, 0, 0, 0
		}
		for p, row := range v.NoteStates {
			row.UpdatedAt = 0
			v.NoteStates[p] = row
		}
		for p, row := range v.Assessments {
			row.UpdatedAt = 0
			v.Assessments[p] = row
		}
		for i := range v.Nodes {
			v.Nodes[i].UpdatedAt = 0
		}
		for i := range v.FieldValues {
			v.FieldValues[i].UpdatedAt = 0
		}
		for i := range v.NoteTypes {
			v.NoteTypes[i].UpdatedAt = 0
		}
		for i := range v.Edges {
			v.Edges[i].UpdatedAt = 0
		}
		for i := range v.LinkDependencies {
			v.LinkDependencies[i].UpdatedAt = 0
		}
		for i := range v.TypePolicies {
			v.TypePolicies[i].UpdatedAt = 0
		}
		return v
	}
	require.Equal(t, snapshot(fresh), snapshot(incremental))
	targets := func(f *fixture) []sqlite.NoteFragmentTargetRow {
		t.Helper()
		rows, err := f.store.CurrentNoteFragmentTargets(ctx, nil, "", "")
		require.NoError(t, err)
		for i := range rows {
			rows[i].NoteID = 0
		}
		return rows
	}
	require.Equal(t, targets(fresh), targets(incremental))
}
