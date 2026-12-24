package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type modelBatchSpyStore struct {
	Store
	mu                  sync.Mutex
	neighborhoodCalls   int
	fieldValueCalls     int
	assessmentCalls     int
	neighborhoodErr     error
	neighborhoodFailSrc string
	fieldValueErr       error
	hydrateMetaErr      error
	hydrateMetaFailPath string
	resolvePathsErr     error
}

func (s *modelBatchSpyStore) OntologyNeighborhood(ctx context.Context, q readmodel.NeighborhoodQuery) ([]semdb.OntologyEdgeRow, error) {
	s.mu.Lock()
	s.neighborhoodCalls++
	err := s.neighborhoodErr
	failSrc := s.neighborhoodFailSrc
	s.mu.Unlock()
	if err != nil {
		if failSrc == "" {
			return nil, err
		}
		for _, src := range q.Sources {
			if src.Path == failSrc || src.NodeID == failSrc {
				return nil, err
			}
		}
	}
	return s.Store.OntologyNeighborhood(ctx, q)
}

func (s *modelBatchSpyStore) OntologyNodeFieldValuesByNodeIDs(ctx context.Context, nodeIDs []string, fields []string) ([]readmodel.FieldValueRow, error) {
	s.mu.Lock()
	s.fieldValueCalls++
	err := s.fieldValueErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.Store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, fields)
}

func (s *modelBatchSpyStore) OntologyAssessmentsByPaths(ctx context.Context, notePaths []string) (map[string]semdb.OntologyNoteAssessmentRow, error) {
	s.mu.Lock()
	s.assessmentCalls++
	s.mu.Unlock()
	return s.Store.OntologyAssessmentsByPaths(ctx, notePaths)
}

func (s *modelBatchSpyStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	s.mu.Lock()
	err := s.hydrateMetaErr
	failPath := s.hydrateMetaFailPath
	s.mu.Unlock()
	if err != nil {
		if failPath == "" {
			return nil, err
		}
		for _, p := range paths {
			if p == failPath {
				return nil, err
			}
		}
	}
	return s.Store.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func (s *modelBatchSpyStore) StoredNoteLinkCandidates(ctx context.Context, pathInputs, aliasInputs []string) ([]string, map[string][]string, bool, error) {
	s.mu.Lock()
	err := s.resolvePathsErr
	s.mu.Unlock()
	if err != nil {
		return nil, nil, false, err
	}
	return s.Store.StoredNoteLinkCandidates(ctx, pathInputs, aliasInputs)
}

type modelBatchReader struct {
	*obsidian.Note
	contents atomic.Int64
	modTimes atomic.Int64
}

func (r *modelBatchReader) GetContents(vaultDef obsidian.VaultDefinition, path string) (string, error) {
	r.contents.Add(1)
	return r.Note.GetContents(vaultDef, path)
}

func (r *modelBatchReader) GetContentsContext(ctx context.Context, vaultDef obsidian.VaultDefinition, path string) (string, error) {
	r.contents.Add(1)
	return r.Note.GetContentsContext(ctx, vaultDef, path)
}

func (r *modelBatchReader) GetModTime(vaultDef obsidian.VaultDefinition, path string) (time.Time, error) {
	r.modTimes.Add(1)
	return r.Note.GetModTime(vaultDef, path)
}

func newModelPageTestEnv(t *testing.T) (*queryTestEnv, []string) {
	t.Helper()
	sdl := `
interface AOKBModelRecord {
  aoValue: String
}
type Assertion @node(paths: ["assertions/*.md"]) {
  kbId: String @field(source: "id")
  headline: String @field(source: "headline")
}
type AOKBModelFile @node(paths: ["artifacts/_assets/_model/*.yaml"]) {
  synced: String @field(source: "synced")
}
type AOKBModel_feature_model implements AOKBModelRecord
  @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["artifacts/_assets/_model/*.yaml"], select: "features[]", key: {field: "id"}, title: ["name", "id"], space: "ao", logicalKind: "feature") {
  aoValue: String @field(path: "id")
  v_name: String @field(path: "name")
  v_supported_5f_by: [Assertion!] @field(path: "supported_by") @references(to: ["Assertion"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "evidenced-by", direction: OUTBOUND})
  v_depends_5f_on: [AOKBModel_feature_model!] @field(path: "depends_on") @references(to: ["AOKBModel_feature_model"], mode: STRICT, values: ELEMENTS, edge: {name: "depends-on", direction: OUTBOUND})
}
`
	files := map[string]string{}
	for i := range 6 {
		files[fmt.Sprintf("assertions/a-%02d.md", i)] = fmt.Sprintf("---\nid: a-%02d\nheadline: Assertion %d\n---\n# Assertion %d\n", i, i, i)
	}
	for f := range 2 {
		var buf strings.Builder
		buf.WriteString("synced: \"2026-08-01\"\nfeatures:\n")
		for j := range 8 {
			idx := f*8 + j
			buf.WriteString(fmt.Sprintf("  - id: feat-%02d\n    name: Feature %d\n    supported_by: [a-%02d, a-%02d, a-%02d]\n    depends_on: [feat-%02d]\n",
				idx, idx, idx%6, (idx+1)%6, (idx+2)%6, (idx+1)%16))
		}
		files[fmt.Sprintf("artifacts/_assets/_model/part-%02d.yaml", f)] = buf.String()
	}
	env := newConfiguredQueryTestEnv(t, sdl, files, []string{"**/*.md", "artifacts/_assets/_model/*.yaml"})
	state, err := env.store.GetOntologySchemaState(context.Background())
	require.NoError(t, err)
	state.MaterializationVersion = ontology.OntologyMaterializationVersion
	require.NoError(t, env.store.UpsertOntologySchemaState(context.Background(), state))
	rows, err := env.store.OntologyNodesByType(context.Background(), "AOKBModel_feature_model")
	require.NoError(t, err)
	refs := make([]string, 0, len(rows))
	for _, row := range rows {
		ref := nodeRefFromQueryCatalogRow(row)
		refs = append(refs, ref.NotePath+"#"+ref.Fragment)
	}
	require.Len(t, refs, 16)
	return env, refs
}

func TestRepeatedAliasedModelNodeRootsBatchWorkAndPreserveParity(t *testing.T) {
	env, refs := newModelPageTestEnv(t)

	const refSel = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }"
	parts := make([]string, 0, len(refs))
	for i, ref := range refs {
		parts = append(parts, fmt.Sprintf(`n%d: node(ref: %q) { __typename title %s ... on AOKBModelRecord { aoValue } workspace { source fields { name links { value resolved title %s } } } evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 200) { truncated edges { target { notePath kind fragment nodeId typeName structural } } } }`, i, ref, refSel, refSel))
	}
	batchedQuery := "{ " + strings.Join(parts, "\n") + " }"
	prepared, errs := Prepare(env.execSchema, batchedQuery)
	require.Empty(t, errs)
	selectedPaths, ok := prepared.SelectedNotePaths()
	require.True(t, ok)
	require.Len(t, selectedPaths, 2, "SelectedNotePaths must deduplicate repeated YAML host paths")

	rawDupPrep, rawDupErrs := Prepare(env.execSchema, `{
		a: note(path: "assertions/a-00.md") { path }
		b: note(path: "assertions/a-00.md") { path }
	}`)
	require.Empty(t, rawDupErrs)
	exactPaths, exactOK := rawDupPrep.ExactNotePaths()
	require.True(t, exactOK)
	require.Equal(t, []string{"assertions/a-00.md", "assertions/a-00.md"}, exactPaths, "ExactNotePaths must preserve existing raw-only behavior")

	spy := &modelBatchSpyStore{Store: env.store}
	reader := &modelBatchReader{Note: &obsidian.Note{}}
	var wsBuilds atomic.Int64
	restoreWS := buildQueryWorkspace
	buildQueryWorkspace = func(schema *ontoschema.Schema, projection *ontology.NodeProjection) *ontology.NodeWorkspace {
		wsBuilds.Add(1)
		return restoreWS(schema, projection)
	}
	t.Cleanup(func() { buildQueryWorkspace = restoreWS })

	deps := env.deps(nil)
	deps.Store = spy
	deps.NoteReader = reader

	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	require.Equal(t, int64(2), reader.contents.Load(), "16 aliased model roots across 2 YAML files must open each YAML host once")
	require.Equal(t, int64(2), reader.modTimes.Load(), "16 aliased model roots across 2 YAML files must stat each YAML host once")
	require.Equal(t, 1, spy.neighborhoodCalls, "identical neighborhood selections across aliased roots must batch into 1 SQL query")
	require.Equal(t, 0, spy.assessmentCalls, "lean model workspace selection must not load note assessments")
	require.Equal(t, int64(0), wsBuilds.Load(), "lean model workspace selection must skip full workspace builds")
	require.LessOrEqual(t, spy.fieldValueCalls, 3, "workspace field links must batch across all aliased roots")

	// Verify exact JSON parity against running each single node(ref:) root on the existing path.
	for i, part := range parts {
		singlePrep, singleErrs := Prepare(env.execSchema, "{ "+part+" }")
		require.Empty(t, singleErrs)
		singleRes := Execute(context.Background(), env.deps(nil), env.schema, singlePrep)
		require.Empty(t, singleRes.Errors)
		key := fmt.Sprintf("n%d", i)
		gotJSON, err := json.Marshal(res.Data[key])
		require.NoError(t, err)
		wantJSON, err := json.Marshal(singleRes.Data[key])
		require.NoError(t, err)
		require.Equal(t, string(wantJSON), string(gotJSON), "batched root %s must match single-root output byte-for-byte", key)
	}

	// Verify ordered JSON output preserves declaration order n0, n1, ..., n15.
	encoded, err := json.Marshal(res)
	require.NoError(t, err)
	raw := string(encoded)
	prevPos := -1
	for i := range refs {
		needle := fmt.Sprintf(`"n%d":`, i)
		pos := strings.Index(raw, needle)
		require.Greater(t, pos, prevPos, "response key %s must stay in declaration order", needle)
		prevPos = pos
	}
}

func TestRepeatedAliasedNodeRootsDeterministicOrderLimitsAndMixedRoots(t *testing.T) {
	env, refs := newModelPageTestEnv(t)

	// 1. Truncated neighborhoods with distinct limits + mixed with a typed root + duplicate alias.
	mixedQuery := fmt.Sprintf(`{
		n0: node(ref: %q) {
			title
			evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 1) {
				truncated
				edges { target { notePath } }
				nodes { ... on Assertion { path kbId } }
			}
		}
		mid: assertion(first: 2, sort: [{ field: "kbId", direction: asc }]) { path kbId }
		n1: node(ref: %q) {
			title
			evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 2) {
				truncated
				edges { target { notePath } }
			}
		}
		dup: node(ref: %q) { ... on AOKBModelRecord { aoValue } }
		dup: node(ref: %q) { title ... on AOKBModelRecord { aoValue } }
	}`, refs[0], refs[1], refs[2], refs[2])

	prepared, errs := Prepare(env.execSchema, mixedQuery)
	require.Empty(t, errs)

	var baseline string
	for i := range 6 {
		res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, res.Errors)

		n0Ev := res.Data["n0"].(map[string]any)["evidence"].(map[string]any)
		require.Equal(t, true, n0Ev["truncated"])
		require.Len(t, n0Ev["edges"].([]any), 1)
		require.Len(t, n0Ev["nodes"].([]any), 1)

		n1Ev := res.Data["n1"].(map[string]any)["evidence"].(map[string]any)
		require.Equal(t, true, n1Ev["truncated"])
		require.Len(t, n1Ev["edges"].([]any), 2)

		// Last-write-wins for duplicate alias: the second selection carries title.
		dupNode := res.Data["dup"].(map[string]any)
		require.NotEmpty(t, dupNode["aoValue"])
		require.NotEmpty(t, dupNode["title"])

		// Truncations must appear in exact declaration order: n0 before n1.
		trunc, _ := res.Extensions["truncated"].([]truncatedRead)
		require.Equal(t, []truncatedRead{
			{Path: []string{"n0", "evidence"}, Returned: 1, Limit: 1},
			{Path: []string{"n1", "evidence"}, Returned: 2, Limit: 2},
		}, trunc)

		encoded, err := json.Marshal(res)
		require.NoError(t, err)
		if i == 0 {
			baseline = string(encoded)
		} else {
			require.Equal(t, baseline, string(encoded), "repeated runs must produce byte-identical output")
		}
	}

	// 2. Interleaved deferred neighborhood error on n0 (slot 0) + sync error on n1 (slot 2) +
	//    deferred neighborhood error on n2 (slot 3) must preserve exact 0 -> 2 -> 3 error order!
	errQuery := fmt.Sprintf(`{
		n0: node(ref: %q) {
			evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 5) { truncated edges { target { notePath } } }
		}
		mid: assertion(first: 1) { path }
		n1: node(ref: "") { title }
		n2: node(ref: %q) {
			evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 5) { truncated edges { target { notePath } } }
		}
	}`, refs[0], refs[1])
	errPrep, errPrepareErrs := Prepare(env.execSchema, errQuery)
	require.Empty(t, errPrepareErrs)

	for range 6 {
		spy := &modelBatchSpyStore{Store: env.store, neighborhoodErr: errors.New("neighborhood unavailable")}
		deps := env.deps(nil)
		deps.Store = spy
		res := Execute(context.Background(), deps, env.schema, errPrep)
		require.Len(t, res.Errors, 3)
		require.Equal(t, []string{"n0", "evidence"}, res.Errors[0].Path)
		require.Contains(t, res.Errors[0].Message, "neighborhood unavailable")
		require.Equal(t, []string{"n1"}, res.Errors[1].Path)
		require.Contains(t, res.Errors[1].Message, "node ref is required")
		require.Equal(t, []string{"n2", "evidence"}, res.Errors[2].Path)
		require.Contains(t, res.Errors[2].Message, "neighborhood unavailable")
	}

	// 3. Deferred workspace field link store error attributes to each workspace path in declaration order.
	wsErrQuery := fmt.Sprintf(`{
		n0: node(ref: %q) { workspace { fields { name links { value resolved title } } } }
		n1: node(ref: "") { title }
		n2: node(ref: %q) { workspace { fields { name links { value resolved title } } } }
	}`, refs[0], refs[1])
	wsErrPrep, wsPrepareErrs := Prepare(env.execSchema, wsErrQuery)
	require.Empty(t, wsPrepareErrs)

	spyWS := &modelBatchSpyStore{Store: env.store, fieldValueErr: errors.New("field values unavailable")}
	wsDeps := env.deps(nil)
	wsDeps.Store = spyWS
	wsRes := Execute(context.Background(), wsDeps, env.schema, wsErrPrep)
	require.Len(t, wsRes.Errors, 3)
	require.Equal(t, []string{"n0", "workspace"}, wsRes.Errors[0].Path)
	require.Contains(t, wsRes.Errors[0].Message, "field values unavailable")
	require.Equal(t, []string{"n1"}, wsRes.Errors[1].Path)
	require.Equal(t, []string{"n2", "workspace"}, wsRes.Errors[2].Path)
	require.Contains(t, wsRes.Errors[2].Message, "field values unavailable")

	// 4. Workspace field links selecting ref { typeName } without title must still populate typeName.
	noTitleQuery := fmt.Sprintf(`{
		n0: node(ref: %q) { workspace { fields { name links { value resolved ref { notePath typeName } } } } }
		n1: node(ref: %q) { workspace { fields { name links { value resolved ref { notePath typeName } } } } }
	}`, refs[0], refs[1])
	noTitlePrep, noTitleErrs := Prepare(env.execSchema, noTitleQuery)
	require.Empty(t, noTitleErrs)
	noTitleRes := Execute(context.Background(), env.deps(nil), env.schema, noTitlePrep)
	require.Empty(t, noTitleRes.Errors)
	n0Fields := noTitleRes.Data["n0"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any)
	foundAssertionType := false
	for _, rawField := range n0Fields {
		f := rawField.(map[string]any)
		if f["name"] == "v_supported_5f_by" {
			links := f["links"].([]any)
			require.NotEmpty(t, links)
			firstLink := links[0].(map[string]any)
			require.Equal(t, true, firstLink["resolved"])
			require.Equal(t, "Assertion", firstLink["ref"].(map[string]any)["typeName"])
			foundAssertionType = true
		}
	}
	require.True(t, foundAssertionType, "links selecting ref.typeName without title must hydrate target typeName")
}

func TestRepeatedAliasedNodeRootsLiveDeletionAndOverlayIsolation(t *testing.T) {
	// 1. Live deletion: delete part-01.yaml on disk while keeping indexed SQLite rows.
	env, refs := newModelPageTestEnv(t)
	var part0Ref, part1Ref string
	for _, ref := range refs {
		if strings.HasPrefix(ref, "artifacts/_assets/_model/part-00.yaml#") && part0Ref == "" {
			part0Ref = ref
		}
		if strings.HasPrefix(ref, "artifacts/_assets/_model/part-01.yaml#") && part1Ref == "" {
			part1Ref = ref
		}
	}
	require.NotEmpty(t, part0Ref)
	require.NotEmpty(t, part1Ref)
	require.NoError(t, os.Remove(filepath.Join(env.root, "artifacts", "_assets", "_model", "part-01.yaml")))
	require.NoError(t, os.Remove(filepath.Join(env.root, "assertions", "a-00.md")))

	delQuery := fmt.Sprintf(`{
		liveModel: node(ref: %q) { title workspace { source fields { name links { value resolved title } } } }
		deletedModel: node(ref: %q) { title }
		deletedNote: node(ref: "assertions/a-00.md") { title }
		liveNote: node(ref: "assertions/a-01.md") { title }
	}`, part0Ref, part1Ref)
	delPrep, errs := Prepare(env.execSchema, delQuery)
	require.Empty(t, errs)
	delRes := Execute(context.Background(), env.deps(nil), env.schema, delPrep)
	// liveModel and liveNote succeed cleanly; deletedNote returns null; deletedModel reports error identically to single-root.
	require.NotNil(t, delRes.Data["liveModel"])
	require.NotNil(t, delRes.Data["liveNote"])
	require.Nil(t, delRes.Data["deletedNote"])
	require.Len(t, delRes.Errors, 1)
	require.Equal(t, []string{"deletedModel"}, delRes.Errors[0].Path)

	// Verify single-root behavior matches for deletedModel and deletedNote.
	singleDelModel, errs := Prepare(env.execSchema, fmt.Sprintf(`{ deletedModel: node(ref: %q) { title } }`, part1Ref))
	require.Empty(t, errs)
	singleDelModelRes := Execute(context.Background(), env.deps(nil), env.schema, singleDelModel)
	require.Equal(t, singleDelModelRes.Errors, delRes.Errors)

	// 2. Edit-session ReadOverlay isolation across repeated aliased node(ref:) roots.
	overlayEnv := newFieldLinksTestEnv(t)
	aliasedLinksQuery := `{
		a: node(ref: "notes/projects/apollo.md") {
			workspace {
				fields { name links { value resolved title ref { notePath } } }
				bodies { ref { kind } fields { name links { value resolved title ref { notePath } } } }
			}
		}
		b: node(ref: "notes/projects/apollo.md#^story-one") {
			workspace {
				fields { name links { value resolved title ref { notePath } } }
			}
		}
	}`
	overlayPrep, errs := Prepare(overlayEnv.execSchema, aliasedLinksQuery)
	require.Empty(t, errs)

	stagedDeps := overlayEnv.deps(nil)
	stagedDeps.ReadOverlay = &ReadOverlay{
		SourceFormat: "markdown",
		UpdatedContentByPath: map[string]string{
			"notes/projects/apollo.md": `---
type: Project
name: Apollo
opportunities:
  - "[[third]]"
---

## Stories

### First story
opportunity:: [[third]]
^story-one
`,
		},
		TouchedPaths: []string{"notes/projects/apollo.md"},
		Status:       "dirty",
	}
	stagedRes := Execute(context.Background(), stagedDeps, overlayEnv.schema, overlayPrep)
	require.Empty(t, stagedRes.Errors)
	aLinks := workspaceLinksByField(t, stagedRes.Data["a"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any))
	require.Equal(t, []fieldLink{{"[[third]]", "Third opportunity", "notes/opportunities/third.md"}}, aLinks["opportunities"])
	bLinks := workspaceLinksByField(t, stagedRes.Data["b"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any))
	require.Equal(t, []fieldLink{{"[[third]]", "Third opportunity", "notes/opportunities/third.md"}}, bLinks["opportunity"])

	// Subsequent request without overlay must see committed links again (no cross-request leak).
	committedRes := Execute(context.Background(), overlayEnv.deps(nil), overlayEnv.schema, overlayPrep)
	require.Empty(t, committedRes.Errors)
	committedBLinks := workspaceLinksByField(t, committedRes.Data["b"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any))
	require.Equal(t, []fieldLink{{"[[second]]", "Second opportunity", "notes/opportunities/second.md"}}, committedBLinks["opportunity"])
}

func TestLeanWorkspaceFastPathMatchesFullWorkspace(t *testing.T) {
	env, refs := newModelPageTestEnv(t)

	leanQuery := fmt.Sprintf(`{
		n0: node(ref: %q) { workspace { source fields { name kind sourceKind present values links { value resolved title ref { notePath kind fragment nodeId typeName structural } } } } }
		n1: node(ref: %q) { workspace { source fields { name kind sourceKind present values links { value resolved title ref { notePath kind fragment nodeId typeName structural } } } } }
	}`, refs[0], refs[1])
	fullQuery := fmt.Sprintf(`{
		n0: node(ref: %q) { workspace { version source fields { name kind sourceKind present values links { value resolved title ref { notePath kind fragment nodeId typeName structural } } } } }
		n1: node(ref: %q) { workspace { version source fields { name kind sourceKind present values links { value resolved title ref { notePath kind fragment nodeId typeName structural } } } } }
	}`, refs[0], refs[1])

	leanPrep, errs := Prepare(env.execSchema, leanQuery)
	require.Empty(t, errs)
	fullPrep, errs := Prepare(env.execSchema, fullQuery)
	require.Empty(t, errs)

	var builds atomic.Int64
	restore := buildQueryWorkspace
	buildQueryWorkspace = func(schema *ontoschema.Schema, projection *ontology.NodeProjection) *ontology.NodeWorkspace {
		builds.Add(1)
		return restore(schema, projection)
	}
	t.Cleanup(func() { buildQueryWorkspace = restore })

	leanRes := Execute(context.Background(), env.deps(nil), env.schema, leanPrep)
	require.Empty(t, leanRes.Errors)
	require.Zero(t, builds.Load(), "lean workspace selection on repeated node(ref:) roots must skip BuildUnversionedNodeWorkspace")

	fullRes := Execute(context.Background(), env.deps(nil), env.schema, fullPrep)
	require.Empty(t, fullRes.Errors)
	require.Equal(t, int64(2), builds.Load())
	require.Equal(t, stripWorkspaceVersion(fullRes.Data), leanRes.Data)
}

func TestRepeatedAliasedNodeRootsIsolateBatchFailures(t *testing.T) {
	// S1: A source-specific neighborhood failure must not clear healthy sibling aliases.
	env, refs := newModelPageTestEnv(t)
	var part0Ref, part1Ref string
	for _, ref := range refs {
		if strings.HasPrefix(ref, "artifacts/_assets/_model/part-00.yaml#") && part0Ref == "" {
			part0Ref = ref
		}
		if strings.HasPrefix(ref, "artifacts/_assets/_model/part-01.yaml#") && part1Ref == "" {
			part1Ref = ref
		}
	}
	nbQuery := fmt.Sprintf(`{
		healthy: node(ref: %q) { evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 10) { edges { target { notePath } } } }
		broken: node(ref: %q) { evidence: neighborhood(direction: OUTBOUND, relation: "evidenced-by", first: 10) { edges { target { notePath } } } }
	}`, part0Ref, part1Ref)
	nbPrep, errs := Prepare(env.execSchema, nbQuery)
	require.Empty(t, errs)

	spyNB := &modelBatchSpyStore{
		Store:               env.store,
		neighborhoodErr:     errors.New("source-specific neighborhood error"),
		neighborhoodFailSrc: "artifacts/_assets/_model/part-01.yaml",
	}
	nbDeps := env.deps(nil)
	nbDeps.Store = spyNB
	nbRes := Execute(context.Background(), nbDeps, env.schema, nbPrep)
	require.Len(t, nbRes.Errors, 1, "only the failing alias should report an error")
	require.Equal(t, []string{"broken", "evidence"}, nbRes.Errors[0].Path)
	healthyEdges := nbRes.Data["healthy"].(map[string]any)["evidence"].(map[string]any)["edges"].([]any)
	require.NotEmpty(t, healthyEdges, "healthy sibling must keep its neighborhood edges")
	brokenEdges := nbRes.Data["broken"].(map[string]any)["evidence"].(map[string]any)["edges"].([]any)
	require.Empty(t, brokenEdges)

	// S2(a): IndexedFieldValues failure must not break a staged overlay sibling workspace.
	overlayEnv := newCustomQueryTestEnv(t, fieldLinksSchema, map[string]string{
		"notes/projects/committed.md":   "---\ntype: Project\nname: Committed\nopportunities:\n  - notes/opportunities/second.md\n---\n",
		"notes/projects/staged.md":      "---\ntype: Project\nname: Staged\nopportunities:\n  - notes/opportunities/second.md\n---\n",
		"notes/opportunities/second.md": "---\ntype: Opportunity\ntitle: Second opportunity\n---\n",
		"notes/opportunities/third.md":  "---\ntype: Opportunity\ntitle: Third opportunity\n---\n",
	})
	s2Query := `{
		committed: node(ref: "notes/projects/committed.md") { workspace { fields { name links { value resolved title ref { notePath } } } } }
		staged: node(ref: "notes/projects/staged.md") { workspace { fields { name links { value resolved title ref { notePath } } } } }
	}`
	s2Prep, errs := Prepare(overlayEnv.execSchema, s2Query)
	require.Empty(t, errs)
	s2Deps := overlayEnv.deps(nil)
	s2Deps.Store = &modelBatchSpyStore{Store: overlayEnv.store, fieldValueErr: errors.New("indexed values unavailable")}
	s2Deps.ReadOverlay = &ReadOverlay{
		SourceFormat: "markdown",
		UpdatedContentByPath: map[string]string{
			"notes/projects/staged.md": "---\ntype: Project\nname: Staged\nopportunities:\n  - \"[[third]]\"\n---\n",
		},
		TouchedPaths: []string{"notes/projects/staged.md"},
		Status:       "dirty",
	}
	s2Res := Execute(context.Background(), s2Deps, overlayEnv.schema, s2Prep)
	require.Len(t, s2Res.Errors, 1, "only committed workspace should fail on IndexedFieldValues error")
	require.Equal(t, []string{"committed", "workspace"}, s2Res.Errors[0].Path)
	stagedLinks := workspaceLinksByField(t, s2Res.Data["staged"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any))
	require.Equal(t, []fieldLink{{"[[third]]", "Third opportunity", "notes/opportunities/third.md"}}, stagedLinks["opportunities"])

	// S2(b): Target hydration failure on one committed workspace must not invalidate an unrelated committed sibling.
	s2bEnv := newCustomQueryTestEnv(t, fieldLinksSchema, map[string]string{
		"notes/projects/first.md":       "---\ntype: Project\nname: First\nopportunities:\n  - notes/opportunities/second.md\n---\n",
		"notes/projects/second_proj.md": "---\ntype: Project\nname: SecondProj\nopportunities:\n  - notes/opportunities/third.md\n---\n",
		"notes/opportunities/second.md": "---\ntype: Opportunity\ntitle: Second opportunity\n---\n",
		"notes/opportunities/third.md":  "---\ntype: Opportunity\ntitle: Third opportunity\n---\n",
	})
	s2bQuery := `{
		okProj: node(ref: "notes/projects/first.md") { workspace { fields { name links { value resolved title ref { notePath } } } } }
		badProj: node(ref: "notes/projects/second_proj.md") { workspace { fields { name links { value resolved title ref { notePath } } } } }
	}`
	s2bPrep, errs := Prepare(s2bEnv.execSchema, s2bQuery)
	require.Empty(t, errs)
	s2bDeps := s2bEnv.deps(nil)
	s2bDeps.ExactNoteMetadataRows = nil
	s2bDeps.Store = &modelBatchSpyStore{
		Store:               s2bEnv.store,
		hydrateMetaErr:      errors.New("target metadata unavailable"),
		hydrateMetaFailPath: "notes/opportunities/third.md",
	}
	s2bRes := Execute(context.Background(), s2bDeps, s2bEnv.schema, s2bPrep)
	require.Len(t, s2bRes.Errors, 1, "only the workspace whose target failed hydration should error")
	require.Equal(t, []string{"badProj", "workspace"}, s2bRes.Errors[0].Path)
	okLinks := workspaceLinksByField(t, s2bRes.Data["okProj"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any))
	require.Equal(t, []fieldLink{{"notes/opportunities/second.md", "Second opportunity", "notes/opportunities/second.md"}}, okLinks["opportunities"])

	// S3: Failed fallback Resolve must preserve already-hydrated indexed links in the same workspace.
	s3Env := newCustomQueryTestEnv(t, fieldLinksSchema, map[string]string{
		"notes/projects/mixed.md":       "---\ntype: Project\nname: Mixed\nopportunities:\n  - notes/opportunities/second.md\n---\n",
		"notes/projects/other.md":       "---\ntype: Project\nname: Other\nopportunities:\n  - notes/opportunities/third.md\n---\n",
		"notes/opportunities/second.md": "---\ntype: Opportunity\ntitle: Second opportunity\n---\n",
		"notes/opportunities/third.md":  "---\ntype: Opportunity\ntitle: Third opportunity\n---\n",
	})
	// Rewrite mixed.md on disk after indexing to add an unindexed link alongside the already-indexed one.
	require.NoError(t, os.WriteFile(filepath.Join(s3Env.root, "notes/projects/mixed.md"), []byte("---\ntype: Project\nname: Mixed\nopportunities:\n  - notes/opportunities/second.md\n  - \"[[third]]\"\n---\n"), 0o644))
	s3Query := `{
		mixed: node(ref: "notes/projects/mixed.md") { workspace { fields { name links { value resolved title ref { notePath } } } } }
		other: node(ref: "notes/projects/other.md") { workspace { fields { name links { value resolved title ref { notePath } } } } }
	}`
	s3Prep, errs := Prepare(s3Env.execSchema, s3Query)
	require.Empty(t, errs)
	s3Deps := s3Env.deps(nil)
	s3Deps.Store = &modelBatchSpyStore{Store: s3Env.store, resolvePathsErr: errors.New("resolve inventory unavailable")}
	s3Res := Execute(context.Background(), s3Deps, s3Env.schema, s3Prep)
	require.Len(t, s3Res.Errors, 1)
	require.Equal(t, []string{"mixed", "workspace"}, s3Res.Errors[0].Path)
	mixedLinks := workspaceLinksByField(t, s3Res.Data["mixed"].(map[string]any)["workspace"].(map[string]any)["fields"].([]any))
	require.Equal(t, []fieldLink{
		{"notes/opportunities/second.md", "Second opportunity", "notes/opportunities/second.md"},
		{"[[third]]", "", ""},
	}, mixedLinks["opportunities"], "already-hydrated indexed links must be preserved when fallback Resolve fails")

	// S7: Pure repeated node(ref:) batches must isolate projected relation-count
	// failures per slot and keep errors ordered ahead of later roots.
	s7Env := newCustomQueryTestEnv(t, `
type Assertion @node(paths: ["notes/assertions/*.md"]) {
  sourcesSection: AssertionSources @contains(level: H2, heading: "Sources")
}
type AssertionSources implements Section @node(locator: EMBEDDED) {
  citations: [SourceCitation!] @contains(shape: LIST_ITEM)
}
type SourceCitation implements Section @node(locator: EMBEDDED) {
  sources: [Source!] @neighbors(direction: OUTBOUND, type: "Source")
}
type Source @node(paths: ["notes/sources/*.md"]) { name: String }
`, map[string]string{
		"notes/assertions/bad.md":  "# Bad\n\n## Sources\n\n- [[one]]\n",
		"notes/assertions/good.md": "# Good\n\n## Sources\n\n- [[one]] and [[two]]\n",
		"notes/sources/one.md":     "# One\n",
		"notes/sources/two.md":     "# Two\n",
	})
	s7Rows, err := s7Env.store.OntologyNodesByType(context.Background(), "SourceCitation")
	require.NoError(t, err)
	var s7BadRef, s7GoodRef string
	for _, row := range s7Rows {
		ref := nodeRefFromQueryCatalogRow(row)
		encoded, encErr := json.Marshal(ref)
		require.NoError(t, encErr)
		switch row.NotePath {
		case "notes/assertions/bad.md":
			s7BadRef = string(encoded)
		case "notes/assertions/good.md":
			s7GoodRef = string(encoded)
		}
	}
	require.NotEmpty(t, s7BadRef)
	require.NotEmpty(t, s7GoodRef)
	s7Query := fmt.Sprintf(`{
		bad: node(ref: %q) { ... on SourceCitation { sourcesCount } }
		good: node(ref: %q) { ... on SourceCitation { sourcesCount } }
		after: node(ref: "../escape.md") { title }
	}`, s7BadRef, s7GoodRef)
	s7Prep, errs := Prepare(s7Env.execSchema, s7Query)
	require.Empty(t, errs)
	s7Deps := s7Env.deps(nil)
	s7Deps.Store = &modelBatchSpyStore{
		Store:               s7Env.store,
		neighborhoodErr:     errors.New("projected count store failure"),
		neighborhoodFailSrc: "notes/assertions/bad.md",
	}
	s7Res := Execute(context.Background(), s7Deps, s7Env.schema, s7Prep)
	require.Len(t, s7Res.Errors, 2)
	require.Contains(t, s7Res.Errors[0].Message, "projected count store failure", "slot 0 projected count error must stay ordered ahead of later root errors")
	require.Equal(t, []string{"after"}, s7Res.Errors[1].Path)
	require.Equal(t, 0, s7Res.Data["bad"].(map[string]any)["sourcesCount"])
	require.Equal(t, 2, s7Res.Data["good"].(map[string]any)["sourcesCount"], "healthy sibling root must retain its projected relation count")

	// S8: Full workspace link errors must stay ordered after relationGroups errors,
	// matching the existing non-deferred workspace resolver.
	s8Query := `{
		first: node(ref: "notes/projects/first.md") {
			workspace {
				relationGroups { key label }
				fields { name links { value resolved } }
			}
		}
		second: node(ref: "notes/projects/second_proj.md") {
			workspace {
				fields { name links { value resolved } }
			}
		}
	}`
	s8Prep, errs := Prepare(s2bEnv.execSchema, s8Query)
	require.Empty(t, errs)
	s8Deps := s2bEnv.deps(nil)
	s8Deps.Store = &modelBatchSpyStore{
		Store:           s2bEnv.store,
		neighborhoodErr: errors.New("relationGroups failure"),
		fieldValueErr:   errors.New("workspaceFieldLinks failure"),
	}
	s8Res := Execute(context.Background(), s8Deps, s2bEnv.schema, s8Prep)
	require.Len(t, s8Res.Errors, 3)
	require.Equal(t, []string{"first", "workspace"}, s8Res.Errors[0].Path)
	require.Contains(t, s8Res.Errors[0].Message, "relationGroups failure")
	require.Equal(t, []string{"first", "workspace"}, s8Res.Errors[1].Path)
	require.Contains(t, s8Res.Errors[1].Message, "workspaceFieldLinks failure")
	require.Equal(t, []string{"second", "workspace"}, s8Res.Errors[2].Path)
	require.Contains(t, s8Res.Errors[2].Message, "workspaceFieldLinks failure")
}
