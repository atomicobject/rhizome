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

func TestScopedNoteCreatesDeletesAndRenamesMatchFreshRebuild(t *testing.T) {
	t.Parallel()
	// Every body resolves differently as the other notes come and go: unresolved
	// links, ambiguous aliases, typed relations and mutual links.
	names := []string{"source.md", "target.md", "untouched.md", "Alpha.md", "beta.md", "Gamma Ray.md", "page.html", "target.html", "data.json"}
	bodies := []string{
		"# Plain\n",
		"See [[target]], [[Alpha#Details]], [[Nick]] and [md](beta.md).\n",
		"---\naliases: [Nick]\npeer: \"[[Alpha]]\"\n---\n# One\n[[source]]\n",
		"---\naliases: [Nick, Other]\nlinks: [\"[[beta]]\", \"[[Nick]]\", \"[[missing]]\"]\n---\n## Details\n[[Gamma Ray|shown]]\n",
		"---\ntype: Alternate\naliases: [target]\npeer: Nick\n---\n[[Other]] [[alpha]]\n",
		"---\npeer: beta\n---\n[[Gamma Ray]] [[target#Details]]\n",
	}
	pages := []string{
		`<!doctype html><title>One</title><a href="Alpha">a</a> <a href="target.html#x">t</a> <a href="data.json">d</a>`,
		`<!doctype html><base href="target.html"><title>Two</title><a href="#x">t</a>`,
	}
	formats, err := builtin.NewRuntime()
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(formats)
	require.NoError(t, err)
	extensions := func(notes map[string]string) map[string]bool {
		out := map[string]bool{}
		for name := range notes {
			out[filepath.Ext(name)] = true
		}
		return out
	}
	useAllFormats := func(f *fixture) {
		f.request.NoteMetadata = indexer
		f.request.VaultDefinition.Includes = []string{"notes/*"}
	}
	stamp := time.Unix(1_700_000_000, 0)
	for _, seed := range []int64{3, 11, 27, 29} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewSource(seed))
			write := func(f *fixture, name, body string) {
				writeFixtureNote(t, f, "notes/"+name, body)
				require.NoError(t, os.Chtimes(filepath.Join(f.root, "notes", name), stamp, stamp))
			}
			f := newFixture(t)
			useAllFormats(f)
			writeFixtureNote(t, f, ".rhizome/ontology/schema.graphql", topologySchema)
			notes := map[string]string{"source.md": bodies[1], "target.md": bodies[2], "untouched.md": bodies[3]}
			for name, body := range notes {
				write(f, name, body)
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
						write(f, destination, notes[name])
						changed = append(changed, "notes/"+destination)
						delete(notes, name)
						require.NoError(t, os.Remove(filepath.Join(f.root, "notes", name)))
					}
				case exists && random.Intn(2) == 0:
					delete(notes, name)
					require.NoError(t, os.Remove(filepath.Join(f.root, "notes", name)))
				default:
					notes[name] = body
					write(f, name, body)
				}
				if step%4 == 3 {
					changed = nil // a restart finds the change by a full scan
				}
				result, counters := f.publishCounted(t, changed...)
				ackAll(t, f, result.DerivedWork)
				if maps.Equal(before, extensions(notes)) {
					require.Zero(t, counters["metadata.publication.complete"], "step %d %v", step, changed)
				}

				fresh := newFixture(t)
				useAllFormats(fresh)
				for _, name := range []string{"source.md", "target.md", "untouched.md"} {
					require.NoError(t, os.Remove(filepath.Join(fresh.root, "notes", name)))
				}
				writeFixtureNote(t, fresh, ".rhizome/ontology/schema.graphql", topologySchema)
				for name, body := range notes {
					write(fresh, name, body)
				}
				fresh.publish(t, fresh.request)
				label := fmt.Sprintf("step %d %v", step, changed)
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
				require.True(t, gotState.Ready, label)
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
