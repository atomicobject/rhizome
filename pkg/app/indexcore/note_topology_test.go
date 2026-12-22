package indexcore_test

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

var untypedFingerprint = regexp.MustCompile(`^(\["[^"]+\.(?:html|json)",)"[^"]*",`)

const topologySchema = `
type Record @node(paths: ["notes/*.md"]) {
  title: String
  peer: Record @link(inverse: "peer")
  links: [Record!] @link
}
type Alternate @node(matches: ["type:Alternate"]) { title: String }
`

// publishCounted runs one scoped publication and returns its counter totals.
func (f *fixture) publishCounted(t *testing.T, changed ...string) (indexcore.Result, map[string]int64) {
	t.Helper()
	return f.publishCountedWith(t, f.writer, changed...)
}

func (f *fixture) publishCountedWith(t *testing.T, writer indexcore.Writer, changed ...string) (indexcore.Result, map[string]int64) {
	t.Helper()
	request := f.request
	for _, path := range changed {
		request.Paths = append(request.Paths, paths.RelPath(path))
	}
	collector := indexingperf.New()
	ctx := indexingperf.WithCollector(t.Context(), collector)
	discovery, err := indexcore.Discover(ctx, request, f.store)
	require.NoError(t, err)
	result, err := indexcore.Publish(ctx, f.lease, request, discovery, f.service, f.store, writer, indexcore.PublishOptions{})
	require.NoError(t, err)
	totals := map[string]int64{}
	for _, counter := range collector.Snapshot().Counters {
		totals[string(counter.Name)] += counter.Total
	}
	return result, totals
}

func (f *fixture) useAllFormats(t *testing.T) {
	t.Helper()
	formats, err := builtin.NewRuntime()
	require.NoError(t, err)
	f.request.NoteMetadata, err = notemeta.NewIndexer(formats)
	require.NoError(t, err)
	f.request.VaultDefinition.Includes = []string{"notes/**", "notes/*.json"}
}

// writeStamped fixes the modification time so two vaults store equal rows.
func (f *fixture) writeStamped(t *testing.T, name, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(f.root, "notes", name)), 0o755))
	writeFixtureNote(t, f, "notes/"+name, body)
	stamp := time.Unix(1_700_000_000, 0)
	require.NoError(t, os.Chtimes(filepath.Join(f.root, "notes", name), stamp, stamp))
}

func (f *fixture) requireMatchesRebuild(t *testing.T, notes map[string]string, label string) {
	t.Helper()
	fresh := newFixture(t)
	fresh.useAllFormats(t)
	for _, name := range []string{"source.md", "target.md", "untouched.md"} {
		require.NoError(t, os.Remove(filepath.Join(fresh.root, "notes", name)))
	}
	writeFixtureNote(t, fresh, ".rhizome/ontology/schema.graphql", topologySchema)
	for name, body := range notes {
		fresh.writeStamped(t, name, body)
	}
	fresh.publish(t, fresh.request)
	want := dumpPersistedNoteAndOntologyRows(t, t.Context(), fresh.store.DB())
	for table, got := range dumpPersistedNoteAndOntologyRows(t, t.Context(), f.store.DB()) {
		if table == "ontology_note_state" {
			// Any edit that drops a link leaves an untyped target's skip
			// fingerprint stale; it only costs a later reassessment.
			for _, rows := range [][]string{got, want[table]} {
				for i := range rows {
					rows[i] = untypedFingerprint.ReplaceAllString(rows[i], "$1")
				}
			}
		}
		if table == "ontology_schema_state" {
			// An empty issue list is null after a rebuild and [] after a delta.
			for i := range got {
				got[i] = strings.Replace(got[i], `"[]"`, `"null"`, 1)
			}
		}
		require.Equal(t, want[table], got, "%s: %s", label, table)
	}
	wantState, err := fresh.store.GetNoteMetadataState(t.Context())
	require.NoError(t, err)
	gotState, err := f.store.GetNoteMetadataState(t.Context())
	require.NoError(t, err)
	require.Equal(t, wantState.RawNotesHash, gotState.RawNotesHash, label)
	indexed, err := f.store.AllNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Len(t, indexed, len(notes), "%s: every note is indexed", label)
	require.True(t, gotState.Ready, label)
}

func TestScopedNoteCreatesDeletesAndRenamesMatchFreshRebuild(t *testing.T) {
	t.Parallel()
	// Every body resolves differently as the other notes come and go: unresolved
	// links, ambiguous aliases, typed relations and mutual links.
	names := []string{"source.md", "target.md", "untouched.md", "Alpha.md", "beta.md", "Gamma Ray.md", "page.html", "target.html", "data.json"}
	bodies := []string{
		"# Plain\n",
		"See [[target]], [[Alpha#Details]], [[Nick]] [md](beta.md) and [enc](Gamma%20Ray.md).\n",
		"---\naliases: [Nick]\npeer: \"[[Alpha]]\"\n---\n# One\n[[source]]\n",
		"---\naliases: [Nick, Other]\nlinks: [\"[[beta]]\", \"[[Nick]]\", \"[[missing]]\"]\n---\n## Details\n[[Gamma Ray|shown]]\n",
		"---\ntype: Alternate\naliases: [target]\npeer: Nick\n---\n[[Other]] [[alpha]]\n",
		"---\npeer: beta\n---\n[[Gamma Ray]] [[target#Details]]\n",
	}
	pages := []string{
		`<!doctype html><title>One</title><a href="Alpha">a</a> <a href="target.html#x">t</a> <a href="data.json">d</a>`,
		`<!doctype html><base href="target.html"><title>Two</title><a href="#x">t</a>`,
	}
	extensions := func(notes map[string]string) map[string]bool {
		out := map[string]bool{}
		for name := range notes {
			out[filepath.Ext(name)] = true
		}
		return out
	}
	for _, seed := range []int64{3, 11, 27, 29} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewSource(seed))
			f := newFixture(t)
			f.useAllFormats(t)
			writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", topologySchema)
			notes := map[string]string{"source.md": bodies[1], "target.md": bodies[2], "untouched.md": bodies[3]}
			for name, body := range notes {
				f.writeStamped(t, name, body)
			}
			ackAll(t, f, f.publish(t, f.request).DerivedWork)
			for step := range 14 {
				name := names[random.Intn(len(names))]
				body := bodies[random.Intn(len(bodies))]
				switch filepath.Ext(name) {
				case ".html":
					body = pages[random.Intn(len(pages))]
				case ".json":
					body = `{"title": "Data"}`
				}
				before := extensions(notes)
				changed := []string{"notes/" + name}
				switch _, exists := notes[name]; {
				case exists && random.Intn(3) == 0:
					destination := names[random.Intn(len(names))]
					if destination != name && filepath.Ext(destination) == filepath.Ext(name) {
						notes[destination] = notes[name]
						f.writeStamped(t, destination, notes[name])
						changed = append(changed, "notes/"+destination)
						delete(notes, name)
						require.NoError(t, os.Remove(filepath.Join(f.root, "notes", name)))
					}
				case exists && random.Intn(2) == 0:
					delete(notes, name)
					require.NoError(t, os.Remove(filepath.Join(f.root, "notes", name)))
				default:
					notes[name] = body
					f.writeStamped(t, name, body)
				}
				if step%4 == 3 {
					changed = nil // a restart finds the change by a full scan
				}
				result, counters := f.publishCounted(t, changed...)
				ackAll(t, f, result.DerivedWork)
				if maps.Equal(before, extensions(notes)) {
					require.Zero(t, counters["metadata.publication.complete"], "step %d %v", step, changed)
				}

				f.requireMatchesRebuild(t, notes, fmt.Sprintf("step %d %v", step, changed))
			}
		})
	}
}

func TestNoteCreateAndDeleteWorkDoesNotGrowWithVault(t *testing.T) {
	t.Parallel()
	work := func(unrelated int) (create, remove [2]int64) {
		f, projections := newCountingFixture(t)
		for i := range unrelated {
			writeFixtureNote(t, f, fmt.Sprintf("notes/unrelated-%d.md", i), "# Unrelated\nSee [[untouched]].\n")
		}
		writeFixtureNote(t, f, "notes/waiting.md", "# Waiting\nSee [[created]].\n")
		ackAll(t, f, f.publish(t, f.request).DerivedWork)
		measure := func() [2]int64 {
			before := projections.Load()
			result, counters := f.publishCounted(t, "notes/created.md")
			require.Contains(t, result.Notes.ChangedPaths, "notes/waiting.md")
			require.True(t, slices.ContainsFunc(result.DerivedWork, func(w anchors.DerivedWork) bool {
				return w.Kind == anchors.DerivedOntology && w.Path == "notes/waiting.md"
			}), "a reprojected dependent must refresh its ontology embeddings")
			require.Zero(t, counters["metadata.publication.complete"])
			ackAll(t, f, result.DerivedWork)
			return [2]int64{projections.Load() - before, int64(len(result.Notes.ChangedPaths))}
		}
		writeFixtureNote(t, f, "notes/created.md", "# Created\n")
		create = measure()
		require.NoError(t, os.Remove(filepath.Join(f.root, "notes/created.md")))
		return create, measure()
	}
	smallCreate, smallDelete := work(2)
	largeCreate, largeDelete := work(60)
	require.Equal(t, smallCreate, largeCreate)
	require.Equal(t, smallDelete, largeDelete)
	require.LessOrEqual(t, largeCreate[0], int64(12), "projections for one created note and its one dependent")
}

type metadataPathsWriter struct {
	indexcore.Writer
	paths []string
}

func (w *metadataPathsWriter) SubmitNoteMetadataDelta(ctx context.Context, delta sqlite.NoteMetadataDelta) error {
	for _, note := range delta.Notes {
		w.paths = append(w.paths, note.Path)
	}
	return w.Writer.SubmitNoteMetadataDelta(ctx, delta)
}

func TestNoteDeleteDoesNotRepublishReadersOfItsLinkers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFixtureNote(t, f, "notes/hub.md", "# Hub\nSee [[target]].\n")
	writeFixtureNote(t, f, "notes/reader.md", "# Reader\nSee [[hub]].\n")
	ackAll(t, f, f.publish(t, f.request).DerivedWork)
	require.NoError(t, os.Remove(filepath.Join(f.root, "notes/target.md")))
	writer := &metadataPathsWriter{Writer: f.writer}
	f.publishCountedWith(t, writer, "notes/target.md")
	require.Equal(t, []string{"notes/hub.md", "notes/source.md"}, writer.paths)
}

func TestNoteCreateRepublishesCompletelyWhenDependentChangedOnDisk(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFixtureNote(t, f, "notes/waiting.md", "# Waiting\nSee [[created]].\n")
	ackAll(t, f, f.publish(t, f.request).DerivedWork)
	writeFixtureNote(t, f, "notes/created.md", "# Created\n")
	writeFixtureNote(t, f, "notes/waiting.md", "# Waiting\nEdited before its event. See [[created]].\n")
	result, counters := f.publishCounted(t, "notes/created.md")
	require.EqualValues(t, 1, counters["metadata.publication.complete"])
	ackAll(t, f, result.DerivedWork)
	f.publishCounted(t, "notes/waiting.md")
	edges, err := f.store.GraphDocNoteEdgesForPaths(t.Context(), []string{"notes/created.md"})
	require.NoError(t, err)
	require.NotEmpty(t, edges)
}

// Each source resolves its link only through a key or rule that is easy to
// miss when choosing which unchanged notes a created note affects.
func TestNoteCreateRedirectsUnusualLinks(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		notes         map[string]string
		created, body string
		legacy        bool
	}{
		"encoded path": {map[string]string{"a.md": "[x](Gamma%20Ray.md)\n"}, "Gamma Ray.md", "# G\n", false},
		"encoded name in a folder with a percent sign": {map[string]string{"100%/a.md": "[x](Gamma%20Ray.md)\n"}, "100%/Gamma Ray.md", "# G\n", false},
		"first valid note of an extension": {map[string]string{
			"broken.json": "{", "report.json.md": "# R\n", "a.html": `<!doctype html><title>A</title><a href="report.json">r</a>`,
		}, "other.json", `{"title": "Data"}`, false},
		"query on a base note": {map[string]string{
			"Nick.md": "# N\n", "a.html": `<!doctype html><base href="Nick"><title>A</title><a href="?v=1">n</a>`,
		}, "b.md", "---\naliases: [Nick]\n---\n", false},
		"links written by an older version": {map[string]string{"a.md": "[x](Gamma%20Ray.md)\n"}, "Gamma Ray.md", "# G\n", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.useAllFormats(t)
			for _, name := range []string{"source.md", "target.md", "untouched.md"} {
				require.NoError(t, os.Remove(filepath.Join(f.root, "notes", name)))
			}
			writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", topologySchema)
			for name, body := range tc.notes {
				f.writeStamped(t, name, body)
			}
			ackAll(t, f, f.publish(t, f.request).DerivedWork)
			if tc.legacy {
				// An older version stores neither the decoded name nor the proof.
				_, err := f.store.DB().Exec(`DELETE FROM note_link_inputs WHERE lookup_key NOT LIKE '%\%20%' ESCAPE '\'`)
				require.NoError(t, err)
			}
			tc.notes[tc.created] = tc.body
			f.writeStamped(t, tc.created, tc.body)
			result, _ := f.publishCounted(t, "notes/"+tc.created)
			ackAll(t, f, result.DerivedWork)
			f.requireMatchesRebuild(t, tc.notes, name)
			require.Contains(t, result.Notes.ChangedPaths, "notes/"+tc.created)

			// The next create is scoped again, whatever the first one needed.
			tc.notes["next.md"] = "# Next\n"
			f.writeStamped(t, "next.md", "# Next\n")
			result, counters := f.publishCounted(t, "notes/next.md")
			require.Zero(t, counters["metadata.publication.complete"])
			ackAll(t, f, result.DerivedWork)
			f.requireMatchesRebuild(t, tc.notes, name+", next create")
		})
	}
}

func TestNoteDeleteToleratesDependentMissingBeforeItsEvent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeFixtureNote(t, f, "notes/hub.md", "# Hub\nSee [[target]].\n")
	ackAll(t, f, f.publish(t, f.request).DerivedWork)
	require.NoError(t, os.Remove(filepath.Join(f.root, "notes/target.md")))
	require.NoError(t, os.Remove(filepath.Join(f.root, "notes/hub.md")))
	result, _ := f.publishCounted(t, "notes/target.md")
	ackAll(t, f, result.DerivedWork)
	f.publishCounted(t, "notes/hub.md")
	current, err := f.store.CurrentNoteMetadataPaths(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"notes/source.md", "notes/untouched.md"}, current)
}
