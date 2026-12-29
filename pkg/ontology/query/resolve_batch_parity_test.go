package query

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type resolveWorkCountingStore struct {
	*semdb.Store
	pathLoads       atomic.Int64
	aliasLoads      atomic.Int64
	locatorLoads    atomic.Int64
	propertyLoads   atomic.Int64
	planLoads       atomic.Int64
	flagLoads       atomic.Int64
	assessmentLoads atomic.Int64
}

func (s *resolveWorkCountingStore) CurrentNotePropertyValues(ctx context.Context, paths, props []string, source semdb.NotePropertySource) ([]semdb.NotePropertyValueRow, error) {
	s.propertyLoads.Add(1)
	return s.Store.CurrentNotePropertyValues(ctx, paths, props, source)
}

func (s *resolveWorkCountingStore) CurrentNoteMetadataPaths(ctx context.Context) ([]string, error) {
	s.pathLoads.Add(1)
	return s.Store.CurrentNoteMetadataPaths(ctx)
}

func (s *resolveWorkCountingStore) CurrentNoteAliases(ctx context.Context) (map[string][]string, error) {
	s.aliasLoads.Add(1)
	return s.Store.CurrentNoteAliases(ctx)
}

func (s *resolveWorkCountingStore) OntologyNodesBySourceLocators(ctx context.Context, locators []string) (map[string]readmodel.NodeRow, error) {
	s.locatorLoads.Add(1)
	return s.Store.OntologyNodesBySourceLocators(ctx, locators)
}

func (s *resolveWorkCountingStore) OntologyNodesByTypePlan(ctx context.Context, plan readmodel.NodeQueryPlan) ([]readmodel.NodeRow, error) {
	s.planLoads.Add(1)
	return s.Store.OntologyNodesByTypePlan(ctx, plan)
}

func (s *resolveWorkCountingStore) OntologyAssessmentFlagsByPaths(ctx context.Context, paths []string) (map[string]semdb.OntologyAssessmentFlags, error) {
	s.flagLoads.Add(1)
	return s.Store.OntologyAssessmentFlagsByPaths(ctx, paths)
}

func (s *resolveWorkCountingStore) OntologyAssessmentsByPaths(ctx context.Context, paths []string) (map[string]semdb.OntologyNoteAssessmentRow, error) {
	s.assessmentLoads.Add(1)
	return s.Store.OntologyAssessmentsByPaths(ctx, paths)
}

func (s *resolveWorkCountingStore) reset() {
	s.pathLoads.Store(0)
	s.aliasLoads.Store(0)
	s.locatorLoads.Store(0)
	s.propertyLoads.Store(0)
	s.planLoads.Store(0)
	s.flagLoads.Store(0)
	s.assessmentLoads.Store(0)
}

type barrierModTimeNoteReader struct {
	obsidian.NoteReader
	targets  map[string]bool
	entered  atomic.Int32
	timedOut atomic.Bool
	ready    chan struct{}
	once     sync.Once
}

func (r *barrierModTimeNoteReader) GetModTime(vault obsidian.VaultDefinition, path string) (time.Time, error) {
	if r.targets[path] {
		if r.entered.Add(1) >= int32(len(r.targets)) {
			r.once.Do(func() { close(r.ready) })
		}
		select {
		case <-r.ready:
		case <-time.After(3 * time.Second):
			r.timedOut.Store(true)
		}
	}
	return r.NoteReader.GetModTime(vault, path)
}

func toAnySlice(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}

func buildMultiResolveQuery(refs []string, selectTitle bool) (string, map[string]any) {
	var q strings.Builder
	vars := make(map[string]any, len(refs))
	q.WriteString("query(")
	for i := range refs {
		fmt.Fprintf(&q, "$r%d: String!,", i)
	}
	q.WriteString(") {")
	fields := "found reason path resolvedType ref { notePath kind typeName } candidates { notePath kind }"
	if selectTitle {
		fields += " title"
	}
	for i, ref := range refs {
		fmt.Fprintf(&q, " r%d: resolve(ref: $r%d) { %s }", i, i, fields)
		vars[fmt.Sprintf("r%d", i)] = ref
	}
	q.WriteString(" }")
	return q.String(), vars
}

func TestExecute_MultiResolveAndNodesBatchAvoidRepeatedInventoryAndDiskReads(t *testing.T) {
	const count = 40
	schemaSDL := `
type Product @node(paths: ["*.md", "products/*.md"]) {
  headline: String @field(source: "headline") @display(role: TITLE)
  sku: String @field(source: "sku") @identifier(preferred: true)
}
`
	files := map[string]string{}
	flatRefs := make([]string, 0, count)
	folderRefs := make([]string, 0, count)
	for i := range count {
		flat := fmt.Sprintf("flat%03d.md", i)
		folder := fmt.Sprintf("products/folder%03d.md", i)
		files[flat] = fmt.Sprintf("---\ntype: Product\nheadline: Flat Title %03d\nsku: FLAT-%03d\naliases:\n  - FlatAlias%03d\n---\n# Flat %03d\n", i, i, i, i)
		files[folder] = fmt.Sprintf("---\ntype: Product\nheadline: Folder Title %03d\nsku: FLD-%03d\naliases:\n  - FolderAlias%03d\n---\n# Folder %03d\n", i, i, i, i)
		flatRefs = append(flatRefs, flat)
		folderRefs = append(folderRefs, folder)
	}
	env := newCustomQueryTestEnv(t, schemaSDL, files)

	store := &resolveWorkCountingStore{Store: env.store}
	reader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	deps := env.deps(nil)
	deps.Store = store
	deps.NoteReader = reader

	// 1a. Multi-alias resolve (exact cache-witness shape, no title) on 40 flat root-level refs:
	// scans no vault-wide paths or aliases, batches catalog locator lookup in 1 query, opens zero note bodies.
	witnessQ, witnessVars := buildMultiResolveQuery(flatRefs, false)
	preparedWitness, errs := PrepareWithVariables(env.execSchema, witnessQ, witnessVars)
	require.Empty(t, errs)
	res := Execute(context.Background(), deps, env.schema, preparedWitness)
	require.Empty(t, res.Errors)
	require.EqualValues(t, 0, store.pathLoads.Load(), "flat multi-resolve witness must not scan every metadata path")
	require.EqualValues(t, 0, store.aliasLoads.Load(), "flat multi-resolve witness must not scan every alias")
	require.EqualValues(t, 1, store.locatorLoads.Load(), "flat multi-resolve witness must batch catalog locator lookup in one query")
	require.EqualValues(t, 0, reader.contents.Load(), "plain NOTE resolve witness must not read note bodies from disk")

	// 1b. Multi-alias resolve with title selected (@display(role: TITLE)):
	// still scans no vault-wide paths or aliases, batches locator + title catalog lookup, opens zero note bodies.
	store.reset()
	reader.contents.Store(0)
	resolveQ, resolveVars := buildMultiResolveQuery(flatRefs, true)
	preparedResolve, errs := PrepareWithVariables(env.execSchema, resolveQ, resolveVars)
	require.Empty(t, errs)
	res = Execute(context.Background(), deps, env.schema, preparedResolve)
	require.Empty(t, res.Errors)
	require.EqualValues(t, 0, store.pathLoads.Load(), "flat multi-resolve must not scan every metadata path")
	require.EqualValues(t, 0, store.aliasLoads.Load(), "flat multi-resolve must not scan every alias")
	require.LessOrEqual(t, store.locatorLoads.Load(), int64(2), "flat multi-resolve with display title must batch catalog locator lookups")
	require.EqualValues(t, 0, reader.contents.Load(), "plain NOTE resolve must not read note bodies from disk")
	for i, ref := range flatRefs {
		got := res.Data[fmt.Sprintf("r%d", i)].(map[string]any)
		require.Equal(t, true, got["found"])
		require.Equal(t, ref, got["path"])
		require.Equal(t, fmt.Sprintf("Flat Title %03d", i), got["title"])
	}

	// 2. nodes(refs:) on 40 flat root-level refs: scans no vault-wide inventory, opens zero note bodies.
	store.reset()
	reader.contents.Store(0)
	nodesQ, errs := PrepareWithVariables(env.execSchema, `query HomeTitles($refs: [String!]!) {
  nodes(refs: $refs, first: 100) {
    items {
      requestedRef
      ref { notePath typeName }
      node { ... on NoteNode { path title resolvedType } }
      error { code message }
    }
  }
}`, map[string]any{"refs": toAnySlice(flatRefs)})
	require.Empty(t, errs)
	res = Execute(context.Background(), deps, env.schema, nodesQ)
	require.Empty(t, res.Errors)
	require.EqualValues(t, 0, store.pathLoads.Load(), "flat nodes(refs:) must not scan every metadata path")
	require.EqualValues(t, 0, store.aliasLoads.Load(), "flat nodes(refs:) must not scan every alias")
	require.LessOrEqual(t, store.locatorLoads.Load(), int64(2), "flat nodes(refs:) must batch catalog locator lookups")
	require.EqualValues(t, 0, reader.contents.Load(), "summary nodes(refs:) must not read note bodies from disk")
	items := res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, count)
	for i, raw := range items {
		item := raw.(map[string]any)
		require.Nil(t, item["error"])
		node := item["node"].(map[string]any)
		require.Equal(t, flatRefs[i], node["path"])
		require.Equal(t, fmt.Sprintf("Flat Title %03d", i), node["title"])
		require.Equal(t, "Product", node["resolvedType"])
	}

	// 3. Negative control: all canonical folder-qualified paths must build ZERO path/alias caches
	// and open ZERO note bodies on disk in both multi-resolve and nodes(refs:).
	store.reset()
	reader.contents.Store(0)
	folderResolveQ, folderResolveVars := buildMultiResolveQuery(folderRefs, false)
	preparedFolderResolve, errs := PrepareWithVariables(env.execSchema, folderResolveQ, folderResolveVars)
	require.Empty(t, errs)
	res = Execute(context.Background(), deps, env.schema, preparedFolderResolve)
	require.Empty(t, res.Errors)
	require.EqualValues(t, 0, store.pathLoads.Load(), "folder-qualified multi-resolve must not build path inventory")
	require.EqualValues(t, 0, store.aliasLoads.Load(), "folder-qualified multi-resolve must not build alias inventory")
	require.EqualValues(t, 0, reader.contents.Load(), "folder-qualified multi-resolve must not read note bodies")

	store.reset()
	reader.contents.Store(0)
	folderNodesQ, errs := PrepareWithVariables(env.execSchema, `query HomeTitles($refs: [String!]!) {
  nodes(refs: $refs, first: 100) {
    items { requestedRef node { ... on NoteNode { path title resolvedType } } }
  }
}`, map[string]any{"refs": toAnySlice(folderRefs)})
	require.Empty(t, errs)
	res = Execute(context.Background(), deps, env.schema, folderNodesQ)
	require.Empty(t, res.Errors)
	require.EqualValues(t, 0, store.pathLoads.Load(), "folder-qualified nodes(refs:) must not build path inventory")
	require.EqualValues(t, 0, store.aliasLoads.Load(), "folder-qualified nodes(refs:) must not build alias inventory")
	require.EqualValues(t, 0, reader.contents.Load(), "folder-qualified nodes(refs:) must not read note bodies")
}

// Proves multi-alias resolve roots remain parallel (not serialized onto one
// inventory work unit): two folder resolve roots must both enter GetModTime
// concurrently to release the barrier.
func TestExecute_ResolveRootsStayConcurrent(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Doc @node(paths: ["docs/*.md"]) {
  title: String
}
`, map[string]string{
		"docs/a.md": "---\ntype: Doc\n---\n# A\n",
		"docs/b.md": "---\ntype: Doc\n---\n# B\n",
	})
	barrier := &barrierModTimeNoteReader{
		NoteReader: &obsidian.Note{},
		targets:    map[string]bool{"docs/a.md": true, "docs/b.md": true},
		ready:      make(chan struct{}),
	}
	deps := env.deps(nil)
	deps.NoteReader = barrier

	prepared, errs := Prepare(env.execSchema, `query {
  a: resolve(ref: "docs/a.md") { found path }
  b: resolve(ref: "docs/b.md") { found path }
}`)
	require.Empty(t, errs)
	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	require.Equal(t, int32(2), barrier.entered.Load(), "both resolve roots must overlap concurrently")
	require.False(t, barrier.timedOut.Load(), "resolve roots timed out at barrier (serialized execution)")
	select {
	case <-barrier.ready:
	default:
		t.Fatal("resolve roots did not run concurrently (barrier never closed)")
	}
	require.Equal(t, true, res.Data["a"].(map[string]any)["found"])
	require.Equal(t, true, res.Data["b"].(map[string]any)["found"])
}

func TestExecute_ResolveAndNodesFullEdgeCaseParity(t *testing.T) {
	schemaSDL := `
type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US")
  status: String @field
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type Spec @node(paths: ["*.md", "nested/*.md", "products/*.md"]) {
  headline: String @field(source: "headline") @display(role: TITLE)
  id: String @field(source: "id") @identifier(preferred: true)
  stories: UserStoriesSection @contains(level: H2, heading: "Stories")
}
`
	files := map[string]string{
		"alpha.md":         "---\ntype: Spec\nheadline: Alpha Display\nid: SPEC-001\naliases:\n  - AlphaAlias\n---\n# Alpha\n\n## Stories\n\n### Story One\nid:: SPEC-001.US1\nstatus:: ready\n^us-one\n",
		"beta.md":          "---\ntype: Spec\nheadline: Beta Display\nid: SPEC-002\n---\n# Beta\n",
		"edited.md":        "---\ntype: Spec\nheadline: Edited Display\nid: SPEC-003\n---\n# Edited\n",
		"dup.md":           "---\ntype: Spec\nheadline: Root Dup\n---\n# Root Dup\n",
		"nested/dup.md":    "---\ntype: Spec\nheadline: Nested Dup\n---\n# Nested Dup\n",
		"products/item.md": "---\ntype: Spec\nheadline: Folder Item\nid: SPEC-004\n---\n# Folder Item\n",
		"ambig-id-a.md":    "---\ntype: Spec\nid: AMBIG-ID\n---\n",
		"ambig-id-b.md":    "---\ntype: Spec\nid: AMBIG-ID\n---\n",
		"alias-dup-a.md":   "---\ntype: Spec\naliases:\n  - SharedAlias\n---\n",
		"alias-dup-b.md":   "---\ntype: Spec\naliases:\n  - SharedAlias\n---\n",
	}
	env := newCustomQueryTestEnv(t, schemaSDL, files)

	// Add an indexed code file so code fallback parity is tested too.
	require.NoError(t, os.MkdirAll(filepath.Join(env.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(env.root, "src", "app.go"), []byte("package src\nfunc Run() {}\n"), 0o644))
	require.NoError(t, env.store.ReplaceIntelCodeFile(context.Background(), "src/app.go", nil, nil, nil))

	// Capture real catalog structural fingerprints for alpha.md (root + section) and edited.md (root).
	allNodes, err := env.store.AllOntologyNodes(context.Background())
	require.NoError(t, err)
	var alphaRootFP, alphaSectionFP, editedRootFP string
	for _, n := range allNodes {
		switch {
		case n.NotePath == "alpha.md" && n.NodeKind == string(ontology.NodeKindNote):
			alphaRootFP = n.StructuralFingerprint
		case n.NotePath == "alpha.md" && n.Title == "Stories":
			alphaSectionFP = n.StructuralFingerprint
		case n.NotePath == "edited.md" && n.NodeKind == string(ontology.NodeKindNote):
			editedRootFP = n.StructuralFingerprint
		}
	}
	require.NotEmpty(t, alphaRootFP)
	require.NotEmpty(t, alphaSectionFP)
	require.NotEmpty(t, editedRootFP)

	// Delete beta.md on disk without reindexing, and edit edited.md on disk without reindexing.
	require.NoError(t, os.Remove(filepath.Join(env.root, "beta.md")))
	require.NoError(t, os.WriteFile(filepath.Join(env.root, "edited.md"), []byte("---\ntype: Spec\nheadline: Edited Display\nid: SPEC-003\n---\n# Changed Body\n\nNew heading.\n"), 0o644))

	editedJSONRef, err := json.Marshal(ontology.NodeRef{NotePath: "edited.md", Kind: ontology.NodeKindNote, Structural: editedRootFP})
	require.NoError(t, err)
	alphaPlainJSONRef, err := json.Marshal(ontology.NodeRef{NotePath: "alpha.md", Kind: ontology.NodeKindNote})
	require.NoError(t, err)

	testRefs := []string{
		"alpha.md",                          // flat root path
		"products/item.md",                  // canonical folder path
		"AlphaAlias",                        // unique frontmatter alias
		"SharedAlias",                       // ambiguous frontmatter alias
		"dup.md",                            // ambiguous root/nested basename
		"SPEC-001",                          // note preferred ID
		"SPEC-001.US1",                      // embedded preferred ID
		"AMBIG-ID",                          // ambiguous preferred ID
		"beta.md",                           // deleted on disk before watcher publish
		"edited.md",                         // edited on disk: plain ref still resolves from index
		"alpha.md#struct:" + alphaRootFP,    // valid authored document-root structural fragment
		"alpha.md#struct:" + alphaSectionFP, // valid authored section structural fragment
		"edited.md#struct:" + editedRootFP,  // stale authored document-root structural fragment
		"alpha.md#struct:does-not-exist",    // unknown structural fragment
		string(editedJSONRef),               // stale JSON structural ref
		string(alphaPlainJSONRef),           // plain JSON NOTE ref
		"rhizome://note?ref=alpha.md%23struct%3Aunknown-fp", // URL-encoded stale structural fragment
		"missing.md",          // missing flat file
		"products/missing.md", // missing folder file
		"code:src/app.go",     // explicit code ref
	}

	deps := env.deps(nil)
	deps.PathOwner = func(path string) PathOwner {
		if strings.HasPrefix(path, "src/") {
			return PathOwnerCode
		}
		return PathOwnerNote
	}

	// Compare batched multi-alias resolve against individual single-root resolve for every ref.
	batchResolveQ, batchResolveVars := buildMultiResolveQuery(testRefs, true)
	preparedBatchResolve, errs := PrepareWithVariables(env.execSchema, batchResolveQ, batchResolveVars)
	require.Empty(t, errs)
	batchResolveRes := Execute(context.Background(), deps, env.schema, preparedBatchResolve)
	require.Empty(t, batchResolveRes.Errors)

	for i, ref := range testRefs {
		singleQ, singleVars := buildMultiResolveQuery([]string{ref}, true)
		preparedSingle, singleErrs := PrepareWithVariables(env.execSchema, singleQ, singleVars)
		require.Empty(t, singleErrs, ref)
		singleRes := Execute(context.Background(), deps, env.schema, preparedSingle)
		require.Empty(t, singleRes.Errors, ref)
		require.Equal(t, singleRes.Data["r0"], batchResolveRes.Data[fmt.Sprintf("r%d", i)], "multi-resolve parity mismatch for %q", ref)
	}

	// Spot-check critical behavioral expectations explicitly.
	byInput := map[string]map[string]any{}
	for i, ref := range testRefs {
		byInput[ref] = batchResolveRes.Data[fmt.Sprintf("r%d", i)].(map[string]any)
	}
	require.Equal(t, true, byInput["alpha.md"]["found"])
	require.Equal(t, "Alpha Display", byInput["alpha.md"]["title"])
	require.Equal(t, true, byInput["products/item.md"]["found"])
	require.Equal(t, true, byInput["AlphaAlias"]["found"])
	require.Equal(t, "alpha.md", byInput["AlphaAlias"]["path"])
	require.Equal(t, "ambiguous", byInput["SharedAlias"]["reason"])
	require.Equal(t, "ambiguous", byInput["dup.md"]["reason"])
	require.Equal(t, true, byInput["SPEC-001"]["found"])
	require.Equal(t, true, byInput["SPEC-001.US1"]["found"])
	require.Equal(t, "EMBEDDED", byInput["SPEC-001.US1"]["ref"].(map[string]any)["kind"])
	require.Equal(t, "ambiguous", byInput["AMBIG-ID"]["reason"])
	require.Equal(t, false, byInput["beta.md"]["found"], "deleted note must resolve as unresolved")
	require.Equal(t, true, byInput["edited.md"]["found"], "plain ref to edited note must still resolve from index")
	require.Equal(t, true, byInput["alpha.md#struct:"+alphaRootFP]["found"])
	require.Equal(t, true, byInput["alpha.md#struct:"+alphaSectionFP]["found"])
	require.Equal(t, false, byInput["edited.md#struct:"+editedRootFP]["found"], "stale authored root #struct: must be rejected")
	require.Equal(t, false, byInput["alpha.md#struct:does-not-exist"]["found"])
	require.Equal(t, false, byInput[string(editedJSONRef)]["found"])
	require.Equal(t, true, byInput[string(alphaPlainJSONRef)]["found"])
	require.Equal(t, false, byInput["rhizome://note?ref=alpha.md%23struct%3Aunknown-fp"]["found"])
	require.Equal(t, false, byInput["missing.md"]["found"])
	require.Equal(t, false, byInput["products/missing.md"]["found"])
	require.Equal(t, true, byInput["code:src/app.go"]["found"])

	// Compare batched nodes(refs:) against individual single-item nodes(refs: [ref]) for every ref.
	const nodesQueryStr = `query Batch($refs: [String!]!) {
  nodes(refs: $refs, first: 100) {
    items {
      requestedRef
      ref { notePath kind fragment typeName }
      node {
        nodeKind
        path
        title
        resolvedType
      }
      error { code message }
    }
  }
}`
	preparedBatchNodes, errs := PrepareWithVariables(env.execSchema, nodesQueryStr, map[string]any{"refs": toAnySlice(testRefs)})
	require.Empty(t, errs)
	batchNodesRes := Execute(context.Background(), deps, env.schema, preparedBatchNodes)
	require.Empty(t, batchNodesRes.Errors)
	batchItems := batchNodesRes.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, batchItems, len(testRefs))

	for i, ref := range testRefs {
		preparedSingleNodes, singleErrs := PrepareWithVariables(env.execSchema, nodesQueryStr, map[string]any{"refs": toAnySlice([]string{ref})})
		require.Empty(t, singleErrs, ref)
		singleNodesRes := Execute(context.Background(), deps, env.schema, preparedSingleNodes)
		require.Empty(t, singleNodesRes.Errors, ref)
		singleItem := singleNodesRes.Data["nodes"].(map[string]any)["items"].([]any)[0]
		require.Equal(t, singleItem, batchItems[i], "nodes(refs:) parity mismatch for %q", ref)
	}
	batchByInput := map[string]map[string]any{}
	for i, ref := range testRefs {
		batchByInput[ref] = batchItems[i].(map[string]any)
	}
	for _, ambigRef := range []string{"SharedAlias", "dup.md", "AMBIG-ID"} {
		item := batchByInput[ambigRef]
		require.Nil(t, item["ref"], ambigRef)
		require.Nil(t, item["node"], ambigRef)
		require.Equal(t, "ambiguous_ref", item["error"].(map[string]any)["code"], ambigRef)
	}
	for _, missingRef := range []string{"beta.md", "missing.md", "products/missing.md"} {
		item := batchByInput[missingRef]
		require.Nil(t, item["ref"], missingRef)
		require.Nil(t, item["node"], missingRef)
		require.Equal(t, "unresolved_ref", item["error"].(map[string]any)["code"], missingRef)
	}

	// Verify active edit-session overlay is never shadowed by shared caches in multi-resolve or nodes(refs:).
	overlayDeps := deps
	overlayDeps.ReadOverlay = &noderead.ReadOverlay{
		SourceFormat: noteformat.FormatID("markdown"),
		Notes: map[string]noderead.ReadOverlayNote{
			"staged-new.md": {Content: "---\ntype: Spec\nheadline: Staged Headline\naliases:\n  - StagedAlias\n---\n# Staged\n"},
			"alpha.md":      {Deleted: true},
		},
	}
	overlayRefs := []string{"StagedAlias", "alpha.md", "products/item.md"}
	overlayResolveQ, overlayResolveVars := buildMultiResolveQuery(overlayRefs, true)
	preparedOverlayResolve, errs := PrepareWithVariables(env.execSchema, overlayResolveQ, overlayResolveVars)
	require.Empty(t, errs)
	overlayRes := Execute(context.Background(), overlayDeps, env.schema, preparedOverlayResolve)
	require.Empty(t, overlayRes.Errors)
	require.Equal(t, true, overlayRes.Data["r0"].(map[string]any)["found"])
	require.Equal(t, "staged-new.md", overlayRes.Data["r0"].(map[string]any)["path"])
	require.Equal(t, "Staged Headline", overlayRes.Data["r0"].(map[string]any)["title"])
	require.Equal(t, false, overlayRes.Data["r1"].(map[string]any)["found"], "overlay-deleted alpha.md must stay unresolved")
	require.Equal(t, true, overlayRes.Data["r2"].(map[string]any)["found"])

	// Race stress: run concurrent Execute calls with mixed refs across goroutines.
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r1 := Execute(context.Background(), deps, env.schema, preparedBatchResolve)
			require.Empty(t, r1.Errors)
			r2 := Execute(context.Background(), deps, env.schema, preparedBatchNodes)
			require.Empty(t, r2.Errors)
		}()
	}
	wg.Wait()
}

func TestExecute_ResolveAndNodesDoNotLeakSelectorMismatchedFrontmatterType(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Product @node(paths: ["products/*.md"]) {
  sku: String @field(source: "sku")
}
`, map[string]string{
		"products/in.md": "---\ntype: Product\nsku: IN-1\n---\n# In\n",
		"other/out.md":   "---\ntype: Product\nsku: OUT-1\n---\n# Out\n",
	})
	// Confirm ontology_note_types has no row for other/out.md (selector mismatch).
	typeRows, err := env.store.OntologyTypesByPaths(context.Background(), []string{"other/out.md"})
	require.NoError(t, err)
	require.Empty(t, typeRows["other/out.md"].TypeName)

	store := &resolveWorkCountingStore{Store: env.store}
	deps := env.deps(nil)
	deps.Store = store
	deps.ExactNotePropertyValues = nil

	// 1. Single and multi-alias resolve must stay untyped for selector-mismatched notes
	// while keeping narrow point reads free of property table queries.
	multiQ, errs := Prepare(env.execSchema, `query {
  in: resolve(ref: "products/in.md") { found resolvedType ref { typeName } }
  out: resolve(ref: "other/out.md") { found resolvedType ref { typeName } }
}`)
	require.Empty(t, errs)
	multiRes := Execute(context.Background(), deps, env.schema, multiQ)
	require.Empty(t, multiRes.Errors)
	require.EqualValues(t, 0, store.propertyLoads.Load(), "multi-alias resolve without property fields must not read note properties")

	inResolve := multiRes.Data["in"].(map[string]any)
	require.Equal(t, true, inResolve["found"])
	require.Equal(t, "Product", inResolve["resolvedType"])
	require.Equal(t, "Product", inResolve["ref"].(map[string]any)["typeName"])

	outResolve := multiRes.Data["out"].(map[string]any)
	require.Equal(t, true, outResolve["found"])
	require.Equal(t, "", outResolve["resolvedType"])
	require.Nil(t, outResolve["ref"].(map[string]any)["typeName"])

	store.reset()
	singleQ, errs := Prepare(env.execSchema, `query {
  out: resolve(ref: "other/out.md") { found resolvedType ref { typeName } }
}`)
	require.Empty(t, errs)
	singleRes := Execute(context.Background(), deps, env.schema, singleQ)
	require.Empty(t, singleRes.Errors)
	require.EqualValues(t, 0, store.propertyLoads.Load(), "single resolve must not read note properties")
	require.Equal(t, outResolve, singleRes.Data["out"])

	// 2. nodes(refs:) must return identical UntypedNote identity with or without frontmatter,
	// preserve raw frontmatter.type separately, and avoid reading properties on minimal selections.
	qMinimal, errs := Prepare(env.execSchema, `query {
  nodes(refs: ["products/in.md", "other/out.md"], first: 10) {
    items {
      ref { typeName }
      node {
        __typename
        resolvedType
        ... on UntypedNote { untypedTitle: title }
        ... on Product { sku }
      }
    }
  }
}`)
	require.Empty(t, errs)
	qTypeOnly, errs := Prepare(env.execSchema, `query {
  nodes(refs: ["other/out.md"], first: 10) {
    items {
      ref { typeName }
      node {
        __typename
        resolvedType
        ... on UntypedNote { untypedTitle: title }
      }
    }
  }
}`)
	require.Empty(t, errs)
	qWithFM, errs := Prepare(env.execSchema, `query {
  nodes(refs: ["other/out.md"], first: 10) {
    items {
      ref { typeName }
      node {
        __typename
        resolvedType
        ... on UntypedNote { untypedTitle: title }
        ... on NoteNode { frontmatter }
      }
    }
  }
}`)
	require.Empty(t, errs)

	store.reset()
	typeOnlyItem := Execute(context.Background(), deps, env.schema, qTypeOnly).Data["nodes"].(map[string]any)["items"].([]any)[0].(map[string]any)
	require.EqualValues(t, 0, store.propertyLoads.Load(), "minimal nodes(refs:) without property fields must not read note properties")

	minItems := Execute(context.Background(), deps, env.schema, qMinimal).Data["nodes"].(map[string]any)["items"].([]any)
	inItem := minItems[0].(map[string]any)
	minItem := minItems[1].(map[string]any)
	fmItem := Execute(context.Background(), deps, env.schema, qWithFM).Data["nodes"].(map[string]any)["items"].([]any)[0].(map[string]any)

	require.Equal(t, "Product", inItem["ref"].(map[string]any)["typeName"])
	require.Equal(t, "Product", inItem["node"].(map[string]any)["__typename"])
	require.Equal(t, "Product", inItem["node"].(map[string]any)["resolvedType"])
	require.Equal(t, "IN-1", inItem["node"].(map[string]any)["sku"])
	require.NotContains(t, inItem["node"].(map[string]any), "untypedTitle")

	for _, item := range []map[string]any{typeOnlyItem, minItem, fmItem} {
		require.Nil(t, item["ref"].(map[string]any)["typeName"])
		node := item["node"].(map[string]any)
		require.Equal(t, "UntypedNote", node["__typename"])
		require.Equal(t, "", node["resolvedType"])
		require.Equal(t, "Out", node["untypedTitle"])
		require.NotContains(t, node, "sku")
	}
	require.Equal(t, "Product", fmItem["node"].(map[string]any)["frontmatter"].(map[string]any)["type"])
}

func TestExecute_NodesBatchBatchesIssueFlagsForAuthoredScalarSelections(t *testing.T) {
	const count = 25
	files := map[string]string{}
	refs := make([]string, 0, count)
	for i := range count {
		rel := fmt.Sprintf("products/p%02d.md", i)
		files[rel] = fmt.Sprintf("---\ntype: Product\nsku: SKU-%02d\n---\n# Product %02d\n", i, i)
		refs = append(refs, rel)
	}
	env := newCustomQueryTestEnv(t, `
type Product @node(paths: ["products/*.md"]) {
  sku: String @field(source: "sku")
}
`, files)
	store := &resolveWorkCountingStore{Store: env.store}
	deps := env.deps(nil)
	deps.Store = store

	prepared, errs := PrepareWithVariables(env.execSchema, `query($refs: [String!]!) {
  nodes(refs: $refs, first: 50) {
    items {
      node {
        ... on Product { path sku }
      }
    }
  }
}`, map[string]any{"refs": toAnySlice(refs)})
	require.Empty(t, errs)

	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	items := res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, count)
	for i, raw := range items {
		node := raw.(map[string]any)["node"].(map[string]any)
		require.Equal(t, fmt.Sprintf("SKU-%02d", i), node["sku"])
	}
	require.EqualValues(t, 1, store.assessmentLoads.Load(), "stale materialization must still batch assessment reads in one SQL query")

	// Mark persisted schema state at current materialization version (as production indexing does).
	state, err := env.store.GetOntologySchemaState(context.Background())
	require.NoError(t, err)
	state.MaterializationVersion = ontology.OntologyMaterializationVersion
	require.NoError(t, env.store.UpsertOntologySchemaState(context.Background(), state))

	store.reset()
	res = Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	items = res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, count)
	require.EqualValues(t, 1, store.flagLoads.Load(), "authored scalar selection in nodes(refs:) must batch issue-flag reads in one SQL query")
	require.EqualValues(t, 0, store.assessmentLoads.Load(), "healthy notes at current materialization version must skip assessment_json decode")
}
