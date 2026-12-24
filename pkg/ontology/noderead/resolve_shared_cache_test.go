package noderead

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type countingPathResolveStore struct {
	*semdb.Store
	pathCalls          atomic.Int64
	aliasCalls         atomic.Int64
	candidateCalls     atomic.Int64
	planCalls          atomic.Int64
	failNextPath       atomic.Bool
	failNextCandidates atomic.Bool
	blockFirstPath     bool
	firstPathStart     chan struct{}
	firstPathResume    chan struct{}
	blockOnce          sync.Once
}

func (s *countingPathResolveStore) CurrentNoteMetadataPaths(ctx context.Context) ([]string, error) {
	s.pathCalls.Add(1)
	if s.failNextPath.Swap(false) {
		return nil, errors.New("injected metadata path failure")
	}
	if s.blockFirstPath {
		s.blockOnce.Do(func() {
			close(s.firstPathStart)
			select {
			case <-s.firstPathResume:
			case <-ctx.Done():
			}
		})
	}
	return s.Store.CurrentNoteMetadataPaths(ctx)
}

func (s *countingPathResolveStore) CurrentNoteAliases(ctx context.Context) (map[string][]string, error) {
	s.aliasCalls.Add(1)
	return s.Store.CurrentNoteAliases(ctx)
}

func (s *countingPathResolveStore) StoredNoteLinkCandidates(ctx context.Context, pathInputs, aliasInputs []string) ([]string, map[string][]string, bool, error) {
	s.candidateCalls.Add(1)
	if s.failNextCandidates.Swap(false) {
		return nil, nil, false, errors.New("injected link candidate failure")
	}
	return s.Store.StoredNoteLinkCandidates(ctx, pathInputs, aliasInputs)
}

func (s *countingPathResolveStore) OntologyNodesByTypePlan(ctx context.Context, plan readmodel.NodeQueryPlan) ([]readmodel.NodeRow, error) {
	s.planCalls.Add(1)
	return s.Store.OntologyNodesByTypePlan(ctx, plan)
}

func buildMultiFileFixture(t *testing.T, schemaSDL string, files map[string]string) (obsidian.VaultDefinition, *semdb.Store, *ontoschema.Schema) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(schemaSDL), 0o644))
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o644))
	}
	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	vault := obsidian.VaultDefinition{Name: "noderead-multi-fixture", Path: root, Links: obsidian.LinkTypeBoth}
	runtime, err := ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.NotNil(t, runtime.Schema)
	return vault, store, runtime.Schema
}

func TestSharedNotePathCacheReusesSingleBuildAcrossSiblingScopes(t *testing.T) {
	files := map[string]string{}
	for i := range 12 {
		files[fmt.Sprintf("item%02d.md", i)] = fmt.Sprintf("---\ntype: Item\naliases:\n  - ItemAlias%02d\n---\n# Item %02d\n", i, i)
	}
	vault, realStore, schema := buildMultiFileFixture(t, `type Item @node(paths: ["*.md"]) { title: String }`, files)
	store := &countingPathResolveStore{Store: realStore}
	svc := NewService(vault, &obsidian.Note{}, store, schema)
	shared := NewSharedNotePathCache()

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := range 12 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			scope := svc.NewScope(ScopeOptions{SharedNotePathCache: shared})
			cache, err := scope.notePathCache(context.Background())
			if err != nil {
				errs <- err
				return
			}
			want := fmt.Sprintf("item%02d.md", idx)
			if got, _ := cache.ResolveNote(fmt.Sprintf("ItemAlias%02d", idx)); got != want {
				errs <- fmt.Errorf("idx %d got %q, want %s", idx, got, want)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, store.pathCalls.Load(), "sibling scopes sharing one SharedNotePathCache must scan paths once")
	require.EqualValues(t, 1, store.aliasCalls.Load(), "sibling scopes sharing one SharedNotePathCache must scan aliases once")
}

func TestSharedNotePathCacheHandlesErrorsCancellationOverlayAndApply(t *testing.T) {
	vault, realStore, schema := buildMultiFileFixture(t, `type Item @node(paths: ["*.md"]) { title: String }`, map[string]string{
		"alpha.md": "---\ntype: Item\n---\n# Alpha\n",
	})

	// 1. Transient error is never cached; next caller succeeds.
	errStore := &countingPathResolveStore{Store: realStore}
	errStore.failNextPath.Store(true)
	shared := NewSharedNotePathCache()
	svc := NewService(vault, &obsidian.Note{}, errStore, schema)
	_, err := svc.NewScope(ScopeOptions{SharedNotePathCache: shared}).notePathCache(context.Background())
	require.Error(t, err)
	cache, err := svc.NewScope(ScopeOptions{SharedNotePathCache: shared}).notePathCache(context.Background())
	require.NoError(t, err)
	gotPath, ok := cache.ResolveNote("alpha")
	require.True(t, ok)
	require.Equal(t, "alpha.md", gotPath)
	require.EqualValues(t, 2, errStore.pathCalls.Load())

	// 2. Waiting caller unblocks immediately on context cancellation.
	blockStore := &countingPathResolveStore{
		Store:           realStore,
		blockFirstPath:  true,
		firstPathStart:  make(chan struct{}),
		firstPathResume: make(chan struct{}),
	}
	blockShared := NewSharedNotePathCache()
	blockSvc := NewService(vault, &obsidian.Note{}, blockStore, schema)
	builderDone := make(chan error, 1)
	go func() {
		_, buildErr := blockSvc.NewScope(ScopeOptions{SharedNotePathCache: blockShared}).notePathCache(context.Background())
		builderDone <- buildErr
	}()
	select {
	case <-blockStore.firstPathStart:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for builder")
	}
	cancelCtx, cancel := context.WithCancel(context.Background())
	waitDone := make(chan error, 1)
	go func() {
		_, waitErr := blockSvc.NewScope(ScopeOptions{SharedNotePathCache: blockShared}).notePathCache(cancelCtx)
		waitDone <- waitErr
	}()
	cancel()
	select {
	case waitErr := <-waitDone:
		require.ErrorIs(t, waitErr, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("canceled waiter blocked on in-flight build")
	}
	close(blockStore.firstPathResume)
	require.NoError(t, <-builderDone)

	// 3. Staged overlay bypasses SharedNotePathCache so staged additions/aliases/deletions stay visible.
	overlay := &ReadOverlay{
		SourceFormat: noteformat.FormatID("markdown"),
		Notes: map[string]ReadOverlayNote{
			"staged.md": {Content: "---\ntype: Item\naliases:\n  - FreshAlias\n---\n# Staged\n"},
			"alpha.md":  {Deleted: true},
		},
	}
	overlayScope := svc.NewScope(ScopeOptions{ReadOverlay: overlay, SharedNotePathCache: shared})
	overlayCache, err := overlayScope.notePathCache(context.Background())
	require.NoError(t, err)
	stagedPath, ok := overlayCache.ResolveNote("FreshAlias")
	require.True(t, ok)
	require.Equal(t, "staged.md", stagedPath)
	_, alphaExists := overlayCache.ResolveNote("alpha")
	require.False(t, alphaExists, "overlay deletion must not be shadowed by committed SharedNotePathCache")

	// 4. invalidateAfterApply drops SharedNotePathCache so post-apply reads rebuild.
	applyStore := &applyCacheBlockingReadStore{
		Store:   realStore,
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	close(applyStore.release)
	applyShared := NewSharedNotePathCache()
	applyScope := NewService(vault, &obsidian.Note{}, applyStore, schema).NewScope(ScopeOptions{SharedNotePathCache: applyShared})
	firstCache, err := applyScope.notePathCache(context.Background())
	require.NoError(t, err)
	_, ok = firstCache.ResolveNote("new")
	require.False(t, ok)
	applyScope.invalidateAfterApply()
	refreshed, err := applyScope.notePathCache(context.Background())
	require.NoError(t, err)
	newPath, ok := refreshed.ResolveNote("new")
	require.True(t, ok)
	require.Equal(t, "specs/new.md", newPath)
}

func TestScopeResolvePrefetchPreferredIdentifierMissesMatchesSingleTargetParity(t *testing.T) {
	schemaSDL := `
type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US")
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H2)
}

type Spec @node(paths: ["specs/*.md"]) {
  id: String! @field(source: "id") @identifier(preferred: true, prefix: "SPEC")
  stories: UserStoriesSection @contains(level: H1, heading: "Stories")
}

type Product @node(paths: ["*.md"]) {
  sku: String @field(source: "sku") @identifier(preferred: true)
}
`
	files := map[string]string{
		"specs/s1.md":     "---\ntype: Spec\nid: SPEC-001\n---\n# Stories\n\n## First\nid:: SPEC-001.US1\n^us-1\n",
		"specs/dup-a.md":  "---\ntype: Spec\nid: DUP-ID\n---\n",
		"specs/dup-b.md":  "---\ntype: Spec\nid: DUP-ID\n---\n",
		"specs/dup-c.md":  "---\ntype: Spec\nid: DUP-ID\n---\n",
		"CLAIM-ID.md":     "---\ntype: Product\nsku: CLAIM-ID\n---\n",
		"claim-other1.md": "---\ntype: Product\nsku: CLAIM-ID\n---\n",
		"claim-other2.md": "---\ntype: Product\nsku: CLAIM-ID\n---\n",
		"alias-wins.md":   "---\ntype: Product\nsku: SKU-999\naliases:\n  - SPEC-001.US1\n---\n",
	}
	for i := range 20 {
		files[fmt.Sprintf("prod%02d.md", i)] = fmt.Sprintf("---\ntype: Product\nsku: SKU-%04d\n---\n# Product %02d\n", i, i)
	}
	vault, realStore, schema := buildMultiFileFixture(t, schemaSDL, files)

	inputs := make([]string, 0, 26)
	for i := range 20 {
		inputs = append(inputs, fmt.Sprintf("prod%02d.md", i))
	}
	inputs = append(inputs,
		"SKU-0005",      // unique note preferred ID
		"^^^SKU-0005",   // non-idempotent triple-caret input: distinct cache key sharing SKU-0005's SQL operand
		"^^^^^SKU-0005", // five-caret input: still carries a caret after second normalization, stays a miss
		"SPEC-001",      // unique Spec preferred ID
		"SPEC-001.US1",  // alias-wins note does NOT claim SPEC-001.US1 -> alias precedence
		"DUP-ID",        // 3 claimants -> 2-candidate ambiguity parity
		"CLAIM-ID",      // basename claimant beyond 2 matches -> still ambiguous
		"missing-id",    // missing everywhere
	)

	batchStore := &countingPathResolveStore{Store: realStore}
	batchSvc := NewService(vault, &obsidian.Note{}, batchStore, schema)
	batchTargets := make([]NodeTarget, len(inputs))
	for i, input := range inputs {
		batchTargets[i] = NodeTarget{Input: input}
	}
	batchResult, err := batchSvc.NewScope(ScopeOptions{}).Resolve(context.Background(), ResolveRequest{
		Targets: batchTargets,
		Hydrate: HydrateOptions{Profile: HydrateSummary, NoteFields: &NoteHydrateFields{NeedMetadata: true, NeedTypes: true}},
	})
	require.NoError(t, err)

	// Run each target on a fresh single-target Scope (prefetch skipped when len(Targets)==1)
	// and verify 100% parity on resolved refs and ambiguity diagnostics.
	singleSvc := NewService(vault, &obsidian.Note{}, realStore, schema)
	batchResolved := map[string]ontology.NodeRef{}
	for _, r := range batchResult.Resolved {
		batchResolved[r.Input] = r.Ref
	}
	batchAmbig := map[string][]ontology.NodeRef{}
	for _, d := range batchResult.Diagnostics {
		if d.Code == "target_ambiguous" {
			batchAmbig[d.Input] = d.Candidates
		}
	}
	for _, input := range inputs {
		singleResult, singleErr := singleSvc.NewScope(ScopeOptions{}).Resolve(context.Background(), ResolveRequest{
			Targets: []NodeTarget{{Input: input}},
			Hydrate: HydrateOptions{Profile: HydrateSummary, NoteFields: &NoteHydrateFields{NeedMetadata: true, NeedTypes: true}},
		})
		require.NoError(t, singleErr, input)
		if len(singleResult.Resolved) > 0 {
			require.Equal(t, singleResult.Resolved[0].Ref, batchResolved[input], "resolved ref mismatch for %s", input)
		} else {
			_, exists := batchResolved[input]
			require.False(t, exists, "unexpected resolved ref for %s", input)
		}
		var singleAmbig []ontology.NodeRef
		for _, d := range singleResult.Diagnostics {
			if d.Code == "target_ambiguous" {
				singleAmbig = d.Candidates
			}
		}
		require.Equal(t, singleAmbig, batchAmbig[input], "ambiguity candidates mismatch for %s", input)
	}

	// Verify batched preferred-identifier prefetch handles mixed hits and misses without per-ID plans.
	require.EqualValues(t, 3, batchStore.planCalls.Load(), "unsaturated mixed-hit chunk must resolve all 3 preferred-ID types in 3 batched plans")
}

func TestScopeResolveFailsImmediatelyOnOneShotLinkCandidateErrorInBatch(t *testing.T) {
	vault, realStore, schema := buildMultiFileFixture(t, `
type Spec @node(paths: ["specs/*.md"]) {
  id: String @field(source: "id") @identifier(preferred: true)
}
`, map[string]string{
		"specs/a.md": "---\ntype: Spec\nid: SPEC-A\naliases:\n  - AliasOne\n---\n",
		"specs/b.md": "---\ntype: Spec\nid: SPEC-B\naliases:\n  - AliasTwo\n---\n",
	})
	store := &countingPathResolveStore{Store: realStore}
	store.failNextCandidates.Store(true)
	scope := NewService(vault, &obsidian.Note{}, store, schema).NewScope(ScopeOptions{})

	_, err := scope.Resolve(context.Background(), ResolveRequest{
		Targets: []NodeTarget{{Input: "AliasOne"}, {Input: "AliasTwo"}},
		Hydrate: HydrateOptions{Profile: HydrateSummary},
	})
	require.Error(t, err, "one-shot link candidate error on first alias must fail the batch immediately instead of being overwritten by retry")
	require.EqualValues(t, 1, store.candidateCalls.Load(), "batch must stop after the first link candidate failure")
}

func TestScopeResolvePrefetchPreferredIdentifiersReusesHitsForIDHeavyBatch(t *testing.T) {
	schemaSDL := `
type Alpha @node(paths: ["alpha/*.md"]) {
  aid: ID @field(source: "aid") @identifier(preferred: true)
}
type Beta @node(paths: ["beta/*.md"]) {
  bid: ID @field(source: "bid") @identifier(preferred: true)
}
type Gamma @node(paths: ["gamma/*.md"]) {
  gid: ID @field(source: "gid") @identifier(preferred: true)
}
`
	files := map[string]string{}
	inputs := make([]string, 0, 30)
	for i := range 10 {
		aID := fmt.Sprintf("ALP-%03d", i)
		bID := fmt.Sprintf("BET-%03d", i)
		gID := fmt.Sprintf("GAM-%03d", i)
		files[fmt.Sprintf("alpha/a%02d.md", i)] = fmt.Sprintf("---\ntype: Alpha\naid: %s\n---\n", aID)
		files[fmt.Sprintf("beta/b%02d.md", i)] = fmt.Sprintf("---\ntype: Beta\nbid: %s\n---\n", bID)
		files[fmt.Sprintf("gamma/g%02d.md", i)] = fmt.Sprintf("---\ntype: Gamma\ngid: %s\n---\n", gID)
		inputs = append(inputs, aID, bID, gID)
	}
	vault, realStore, schema := buildMultiFileFixture(t, schemaSDL, files)
	store := &countingPathResolveStore{Store: realStore}
	svc := NewService(vault, &obsidian.Note{}, store, schema)
	targets := make([]NodeTarget, len(inputs))
	for i, input := range inputs {
		targets[i] = NodeTarget{Input: input}
	}
	res, err := svc.NewScope(ScopeOptions{}).Resolve(context.Background(), ResolveRequest{
		Targets: targets,
		Hydrate: HydrateOptions{Profile: HydrateSummary, NoteFields: &NoteHydrateFields{NeedMetadata: true, NeedTypes: true}},
	})
	require.NoError(t, err)
	require.Len(t, res.Resolved, len(inputs))
	// 3 preferred-ID types => exactly 3 batched FieldOpIn plans, zero per-ID FieldOpEq retries.
	require.EqualValues(t, 3, store.planCalls.Load(), "30 successful IDs across 3 types must reuse prefetched candidates without per-ID equality plans")
}

func TestInputSpecifiesStructuralSelector(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"prod001.md", false},
		{"products/prod001.md", false},
		{"products/prod001.md#heading", false},
		{"products/prod001.md#^block-1", false},
		{"products/prod001.md#struct:abc123", true},
		{"prod001.md#struct:abc123", true},
		{"[[prod001#struct:abc123|Prod]]", true},
		{"[Prod](products/prod001.md#struct:abc123)", true},
		{"rhizome://note?ref=products/prod001.md%23struct%3Aabc123", true},
		{"rhizome://note?ref=products/prod001.md#struct:abc123", true},
		{`{"notePath":"products/prod001.md","kind":"NOTE","structuralFingerprint":"abc123"}`, true},
		{`{"notePath":"products/prod001.md","kind":"NOTE"}`, false},
		{`{"notePath":"notes/weird#struct:literal.md","kind":"NOTE"}`, false},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, InputSpecifiesStructuralSelector(tc.input), tc.input)
	}
}
