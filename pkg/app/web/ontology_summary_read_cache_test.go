package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func getSummaryHTTP(t *testing.T, srv *Server) ([]byte, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.handleOntologySummary(rec, newApplicationRequest(http.MethodGet, "/api/v1/ontology/summary", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	return rec.Body.Bytes(), rec.Header().Get(GenerationHeader)
}

func TestOntologySummaryReadCache_HitsPerGenerationAndMatchesFreshBytes(t *testing.T) {
	t.Setenv(readCacheVerifyEnv, "1")
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
	hash := readQueryHash(ontologySummaryCacheKind)

	directResp, err := srv.ontologySummary(t.Context())
	require.NoError(t, err)
	directBytes, err := encodeJSONBody(directResp)
	require.NoError(t, err)

	firstBody, firstGen := getSummaryHTTP(t, srv)
	secondBody, secondGen := getSummaryHTTP(t, srv)
	require.NotEmpty(t, firstGen)
	require.Equal(t, firstGen, secondGen)
	require.Equal(t, string(directBytes), string(firstBody))
	require.Equal(t, string(directBytes), string(secondBody))

	// /api/v1/ontology/types and /api/v1/display-groups also reuse the cached summary.
	typesRec := httptest.NewRecorder()
	srv.handleOntologyTypes(typesRec, newApplicationRequest(http.MethodGet, "/api/v1/ontology/types", nil))
	require.Equal(t, http.StatusOK, typesRec.Code, typesRec.Body.String())
	require.Equal(t, firstGen, typesRec.Header().Get(GenerationHeader))

	groupsRec := httptest.NewRecorder()
	srv.handleDisplayGroups(groupsRec, newApplicationRequest(http.MethodGet, "/api/v1/display-groups", nil))
	require.Equal(t, http.StatusOK, groupsRec.Code, groupsRec.Body.String())

	metrics := srv.reads.Metrics()
	require.EqualValues(t, 1, metrics.Queries[hash].Executions)
	require.EqualValues(t, 3, metrics.Queries[hash].Hits)
	require.Zero(t, metrics.Queries[hash].Mismatches)

	// Publishing a new note moves the index generation and refreshes the summary.
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "loose-new.md"), []byte("# New Note\n"), 0o644))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	updatedBody, updatedGen := getSummaryHTTP(t, srv)
	require.NotEqual(t, firstGen, updatedGen)
	var updated OntologySummaryResponse
	require.NoError(t, json.Unmarshal(updatedBody, &updated))
	require.Equal(t, directResp.TotalNotes+1, updated.TotalNotes)
	require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions)
	require.Zero(t, srv.reads.Metrics().Queries[hash].Mismatches)
}

func TestOntologySummaryReadCache_ConcurrentRequestsCoalesce(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
	hash := readQueryHash(ontologySummaryCacheKind)

	const callers = 8
	var wg sync.WaitGroup
	bodies := make([][]byte, callers)
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bodies[i], _ = getSummaryHTTP(t, srv)
		}()
	}
	wg.Wait()
	for i := 1; i < callers; i++ {
		require.Equal(t, string(bodies[0]), string(bodies[i]))
	}
	require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Executions)
}

func TestOntologySummaryReadCache_InvalidatesAndBypassesOnSchemaChangeAndUnstableStates(t *testing.T) {
	t.Run("rebuilding never serves cached summary", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		warmBody, _ := getSummaryHTTP(t, srv)
		var warm OntologySummaryResponse
		require.NoError(t, json.Unmarshal(warmBody, &warm))
		require.False(t, warm.Rebuilding)
		require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Executions)

		// Direct SQL delete simulates metadata state cleared without advancing write_generation.
		_, err := fixture.intelStore.DB().ExecContext(t.Context(), `DELETE FROM note_metadata_state`)
		require.NoError(t, err)

		rebuildingBody, _ := getSummaryHTTP(t, srv)
		var rebuilding OntologySummaryResponse
		require.NoError(t, json.Unmarshal(rebuildingBody, &rebuilding))
		require.True(t, rebuilding.Rebuilding)
		require.Equal(t, warm.TotalNotes, rebuilding.TotalNotes)
		require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Bypasses)
	})

	t.Run("mismatched notes_hash bypasses cache", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		state, err := fixture.intelStore.GetNoteMetadataState(t.Context())
		require.NoError(t, err)
		state.LoadedAt++
		state.NotesHash = "next-unaligned-notes-hash"
		require.NoError(t, fixture.intelStore.ApplyNoteMetadataDelta(t.Context(), semdb.NoteMetadataDelta{State: state}))

		for range 2 {
			getSummaryHTTP(t, srv)
		}
		metrics := srv.reads.Metrics()
		require.EqualValues(t, 2, metrics.Queries[hash].Bypasses)
		require.Zero(t, metrics.Entries)
	})

	t.Run("stale materialization version bypasses cache", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		state, err := fixture.intelStore.GetOntologySchemaState(t.Context())
		require.NoError(t, err)
		state.MaterializationVersion = 0
		require.NoError(t, fixture.intelStore.UpsertOntologySchemaState(t.Context(), state))

		for range 2 {
			getSummaryHTTP(t, srv)
		}
		metrics := srv.reads.Metrics()
		require.EqualValues(t, 2, metrics.Queries[hash].Bypasses)
		require.Zero(t, metrics.Entries)
	})

	t.Run("index not ready bypasses cache", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		rt := &Runtime{IntelStore: fixture.intelStore}
		rt.EnableIndexGate() // unready gate
		srv := newFixtureServer(t, fixture, rt)
		hash := readQueryHash(ontologySummaryCacheKind)

		for range 2 {
			getSummaryHTTP(t, srv)
		}
		metrics := srv.reads.Metrics()
		require.EqualValues(t, 2, metrics.Queries[hash].Bypasses)
		require.Zero(t, metrics.Entries)
	})

	t.Run("schema change invalidates and bypasses until republished", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		_, gen1 := getSummaryHTTP(t, srv)
		require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Executions)

		schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
		raw, err := os.ReadFile(schemaPath)
		require.NoError(t, err)
		updatedSchema := string(raw) + "\ntype Memo @node(paths: [\"memos/*.md\"]) { summary: String }\n"
		require.NoError(t, os.WriteFile(schemaPath, []byte(updatedSchema), 0o644))

		// Before republication, schema hash differs from ontology_schema_state -> bypasses cache.
		bodyPre, gen2 := getSummaryHTTP(t, srv)
		require.NotEqual(t, gen1, gen2)
		var pre OntologySummaryResponse
		require.NoError(t, json.Unmarshal(bodyPre, &pre))
		require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Bypasses)

		// After republication, the new schema summary is cached cleanly.
		_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
		require.NoError(t, err)
		bodyPost1, gen3 := getSummaryHTTP(t, srv)
		bodyPost2, gen4 := getSummaryHTTP(t, srv)
		require.Equal(t, gen3, gen4)
		require.Equal(t, string(bodyPost1), string(bodyPost2))
		require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions)
		require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Hits)
	})

	t.Run("invalid schema error is never cached", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
		require.NoError(t, os.WriteFile(schemaPath, []byte("type Broken { ???"), 0o644))

		for range 2 {
			rec := httptest.NewRecorder()
			srv.handleOntologySummary(rec, newApplicationRequest(http.MethodGet, "/api/v1/ontology/summary", nil))
			require.Equal(t, http.StatusBadRequest, rec.Code)
		}
		metrics := srv.reads.Metrics()
		require.EqualValues(t, 2, metrics.Queries[hash].Bypasses)
		require.Zero(t, metrics.Entries)
	})

	t.Run("schema-less vault bypasses cache", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		require.NoError(t, os.RemoveAll(filepath.Join(fixture.root, ".rhizome", "ontology")))
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		for range 2 {
			body, _ := getSummaryHTTP(t, srv)
			var resp OntologySummaryResponse
			require.NoError(t, json.Unmarshal(body, &resp))
			require.False(t, resp.SchemaPresent)
		}
		metrics := srv.reads.Metrics()
		require.EqualValues(t, 2, metrics.Queries[hash].Bypasses)
		require.Zero(t, metrics.Entries)
	})

	t.Run("open store write bypasses cache", func(t *testing.T) {
		fixture := prepareOntologyFixtureVault(t)
		srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
		hash := readQueryHash(ontologySummaryCacheKind)

		// Populate the cache while idle.
		getSummaryHTTP(t, srv)
		require.EqualValues(t, 1, srv.reads.Metrics().Queries[hash].Executions)

		// Hold a real content write transaction open so WritesOpen is true.
		locker := openFixtureDB(t, fixture, sqliteutil.TxLockImmediate)
		tx, err := locker.BeginTx(t.Context(), nil)
		require.NoError(t, err)
		written := make(chan error, 1)
		go func() {
			written <- fixture.intelStore.ReplaceGraphDocScores(context.Background(), nil)
		}()
		require.Eventually(t, func() bool { return semdb.WritesOpen(semdb.WriteSequence()) }, 10*time.Second, time.Millisecond)

		getSummaryHTTP(t, srv)
		stats := srv.reads.Metrics()
		require.Zero(t, stats.Queries[hash].Hits, "no hit while a write is open")
		require.EqualValues(t, 1, stats.Queries[hash].Bypasses)
		require.EqualValues(t, 1, stats.Entries, "nothing stored while a write is open")

		require.NoError(t, tx.Rollback())
		require.NoError(t, <-written)
		require.False(t, semdb.WritesOpen(semdb.WriteSequence()))
		getSummaryHTTP(t, srv)
		require.EqualValues(t, 2, srv.reads.Metrics().Queries[hash].Executions, "the write moved the generation")
	})
}

func TestOntologyTypesPreservesEmptyArrayAfterSummaryRead(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	require.NoError(t, os.WriteFile(schemaPath, []byte("enum ReviewState { OPEN CLOSED }\n"), 0o644))
	_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})
	summary, err := srv.ontologySummary(t.Context())
	require.NoError(t, err)
	require.True(t, summary.SchemaPresent)
	require.Equal(t, []OntologyTypeSummary{}, summary.Types)
	getSummaryHTTP(t, srv)
	rec := httptest.NewRecorder()
	srv.handleOntologyTypes(rec, newApplicationRequest(http.MethodGet, "/api/v1/ontology/types", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, "[]", rec.Body.String())
}
