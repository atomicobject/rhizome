package indexcore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

// codeIndexObserver calls observe once, before the first code file is written.
type codeIndexObserver struct {
	indexcore.Writer
	once    *sync.Once
	observe func() error
}

func (w codeIndexObserver) SubmitCodeIndexWork(ctx context.Context, work anchors.CodeIndexWork) error {
	var err error
	w.once.Do(func() { err = w.observe() })
	if err != nil {
		return err
	}
	return w.Writer.SubmitCodeIndexWork(ctx, work)
}

func (f *fixture) publishThrough(t *testing.T, writer indexcore.Writer) error {
	t.Helper()
	discovery, err := indexcore.Discover(t.Context(), f.request, f.store)
	require.NoError(t, err)
	_, err = indexcore.Publish(t.Context(), f.lease, f.request, discovery, f.service, f.store, writer, indexcore.PublishOptions{})
	return err
}

func writeFixtureFile(t *testing.T, f *fixture, rel, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.root, filepath.FromSlash(rel)), []byte(content), 0o600))
}

func TestPublishMakesOntologyCurrentBeforeIndexingCode(t *testing.T) {
	t.Parallel()
	f := newCodeAndNotesFixture(t, nil)
	ackAll(t, f, f.publish(t, f.request).DerivedWork)

	writeFixtureFile(t, f, ".rhizome/ontology/schema.graphql", "type Entry @node(paths: [\"notes/*.md\"]) { title: String }\n")
	writeFixtureFile(t, f, "notes/source.md", "# Source\nEdited. See [[target]].\n")
	writeFixtureFile(t, f, "src/alpha.go", "package sample\n\nfunc Alpha() int { return 3 }\n")
	schema, err := ontoschema.LoadSchema(f.root)
	require.NoError(t, err)

	var observed sqlite.OntologySchemaState
	var once sync.Once
	require.NoError(t, f.publishThrough(t, codeIndexObserver{Writer: f.writer, once: &once, observe: func() error {
		var err error
		observed, err = f.store.GetOntologySchemaState(t.Context())
		return err
	}}))
	require.True(t, observed.Ready, "typed reads must not wait for code indexing")
	require.Equal(t, schema.Hash, observed.SchemaHash)
	require.Equal(t, ontology.OntologyMaterializationVersion, observed.MaterializationVersion)
}

func TestPublishResolvesNoteMentionsOfCodeIndexedInTheSameRun(t *testing.T) {
	t.Parallel()
	mentions := func(t *testing.T, f *fixture) []string {
		t.Helper()
		edges, err := f.store.GraphDocMentionEdges(t.Context())
		require.NoError(t, err)
		var out []string
		for _, edge := range edges {
			out = append(out, edge.SrcPath+" -> "+edge.DstPath)
		}
		return out
	}
	const (
		note = "# Source\nSee [alpha](../src/alpha.go#Alpha) and [gamma](../src/gamma.go#Gamma).\n"
		code = "package sample\n\nfunc Gamma() int { return 3 }\n"
	)
	want := []string{"notes/source.md -> src/alpha.go", "notes/source.md -> src/gamma.go"}

	t.Run("first index", func(t *testing.T) {
		t.Parallel()
		f := newCodeAndNotesFixture(t, nil)
		writeFixtureFile(t, f, "notes/source.md", note)
		writeFixtureFile(t, f, "src/gamma.go", code)
		f.publish(t, f.request)
		require.Equal(t, want, mentions(t, f))
	})

	t.Run("note and code added together", func(t *testing.T) {
		t.Parallel()
		f := newCodeAndNotesFixture(t, nil)
		ackAll(t, f, f.publish(t, f.request).DerivedWork)
		writeFixtureFile(t, f, "notes/source.md", note)
		writeFixtureFile(t, f, "src/gamma.go", code)
		f.publish(t, f.request)
		require.Equal(t, want, mentions(t, f))
	})

	t.Run("recovery after code indexing stops", func(t *testing.T) {
		t.Parallel()
		f := newCodeAndNotesFixture(t, nil)
		ackAll(t, f, f.publish(t, f.request).DerivedWork)
		writeFixtureFile(t, f, "notes/source.md", note)
		writeFixtureFile(t, f, "src/gamma.go", code)
		stop := errors.New("stop before code")
		var once sync.Once
		require.ErrorIs(t, f.publishThrough(t, codeIndexObserver{Writer: f.writer, once: &once, observe: func() error { return stop }}), stop)
		f.publish(t, f.request)
		require.Equal(t, want, mentions(t, f))
	})
}

func TestPublishRepairsMentionsOfUnchangedNotesAfterIndexerUpgrade(t *testing.T) {
	t.Parallel()
	f := newCodeAndNotesFixture(t, nil)
	writeFixtureFile(t, f, "notes/source.md", "# Source\nSee [alpha](../src/alpha.go#Alpha).\n")
	ackAll(t, f, f.publish(t, f.request).DerivedWork)
	mentions := func() (count int) {
		require.NoError(t, f.store.DB().QueryRow("SELECT count(*) FROM intel_edges WHERE kind = 'mentions'").Scan(&count))
		return count
	}
	require.Equal(t, 1, mentions())

	_, err := f.store.DB().Exec("DELETE FROM intel_edges WHERE kind = 'mentions'")
	require.NoError(t, err)
	_, err = f.store.DB().Exec("UPDATE notes SET indexer_version = 'v1.2.0'")
	require.NoError(t, err)
	f.publish(t, f.request)
	require.Equal(t, 1, mentions())
}

func TestPublishIndexesCodeWhenOntologyFails(t *testing.T) {
	t.Parallel()
	f := newCodeAndNotesFixture(t, nil)
	ackAll(t, f, f.publish(t, f.request).DerivedWork)
	writeFixtureFile(t, f, "notes/source.md", "# Source\nEdited. See [[target]].\n")
	writeFixtureFile(t, f, "src/gamma.go", "package sample\n\nfunc Gamma() int { return 3 }\n")
	failed := errors.New("ontology publication failed")
	require.ErrorIs(t, f.publishThrough(t, stopBeforeOntology{Writer: f.writer, err: failed}), failed)
	require.NoError(t, f.writer.FlushAndWait(t.Context()))
	symbols, err := f.store.IntelAnchorsBySymbol(t.Context(), "Gamma", 10)
	require.NoError(t, err)
	require.NotEmpty(t, symbols, "a failed ontology update must not hold back code search")
}
