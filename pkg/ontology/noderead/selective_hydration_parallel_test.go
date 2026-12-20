package noderead

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type selectiveCountingStore struct {
	*semdb.Store
	mu              sync.Mutex
	metadataCalls   int
	propertyCalls   int
	lastProps       [][]string
	tagCalls        int
	typeCalls       int
	issueFlagCalls  int
	locatorCalls    int
	fieldValueCalls int
	lastFieldNames  [][]string
}

func (s *selectiveCountingStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	s.mu.Lock()
	s.metadataCalls++
	s.mu.Unlock()
	return s.Store.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func (s *selectiveCountingStore) CurrentNotePropertyValues(ctx context.Context, notePaths []string, onlyProperties []string, sourceFilter semdb.NotePropertySource) ([]semdb.NotePropertyValueRow, error) {
	s.mu.Lock()
	s.propertyCalls++
	s.lastProps = append(s.lastProps, append([]string(nil), onlyProperties...))
	s.mu.Unlock()
	return s.Store.CurrentNotePropertyValues(ctx, notePaths, onlyProperties, sourceFilter)
}

func (s *selectiveCountingStore) CurrentNoteTags(ctx context.Context, notePaths []string) ([]semdb.NoteTagRow, error) {
	s.mu.Lock()
	s.tagCalls++
	s.mu.Unlock()
	return s.Store.CurrentNoteTags(ctx, notePaths)
}

func (s *selectiveCountingStore) OntologyTypesByPaths(ctx context.Context, notePaths []string) (map[string]semdb.OntologyNoteTypeRow, error) {
	s.mu.Lock()
	s.typeCalls++
	s.mu.Unlock()
	return s.Store.OntologyTypesByPaths(ctx, notePaths)
}

func (s *selectiveCountingStore) OntologyAssessmentFlagsByPaths(ctx context.Context, notePaths []string) (map[string]semdb.OntologyAssessmentFlags, error) {
	s.mu.Lock()
	s.issueFlagCalls++
	s.mu.Unlock()
	return s.Store.OntologyAssessmentFlagsByPaths(ctx, notePaths)
}

func (s *selectiveCountingStore) OntologyNodesBySourceLocators(ctx context.Context, locators []string) (map[string]readmodel.NodeRow, error) {
	s.mu.Lock()
	s.locatorCalls++
	s.mu.Unlock()
	return s.Store.OntologyNodesBySourceLocators(ctx, locators)
}

func (s *selectiveCountingStore) OntologyNodeFieldValuesByNodeIDs(ctx context.Context, nodeIDs []string, fieldNames []string) ([]readmodel.FieldValueRow, error) {
	s.mu.Lock()
	s.fieldValueCalls++
	s.lastFieldNames = append(s.lastFieldNames, append([]string(nil), fieldNames...))
	s.mu.Unlock()
	return s.Store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, fieldNames)
}

func TestScopeSelectiveNoteHydrationAndIncrementalUpgrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, _ := buildFixture(t, `
type Item @node(paths: ["items/*.md"]) {
  headline: String! @display(role: TITLE)
  status: String
  category: String
  owner: String
}
`, "---\ntype: Item\nheadline: Seed\nstatus: active\ncategory: alpha\nowner: team-a\ntags: [one]\n---\n\n# Seed\n")
	writeFixtureNote(t, vault.Path, "items/a.md", "---\ntype: Item\nheadline: Alpha Display Title\nstatus: active\ncategory: cat-a\nowner: team-a\ntags: [t1, t2]\n---\n\n# Alpha\n")
	writeFixtureNote(t, vault.Path, "items/b.md", "---\ntype: Item\nheadline: Beta Display Title\nstatus: draft\ncategory: cat-b\nowner: team-b\ntags: [t3]\n---\n\n# Beta\n")

	runtime, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	counting := &selectiveCountingStore{Store: store}
	scope := NewService(vault, &obsidian.Note{}, counting, runtime.Schema).NewScope(ScopeOptions{})

	// Seed types from catalog rows (simulating OntologyNodesByTypePlan).
	scope.SeedNoteTypes(map[string]semdb.OntologyNoteTypeRow{
		"items/a.md": {NotePath: "items/a.md", TypeName: "Item"},
		"items/b.md": {NotePath: "items/b.md", TypeName: "Item"},
	})

	refA := ontology.NodeRef{NotePath: "items/a.md", Kind: ontology.NodeKindNote}
	refB := ontology.NodeRef{NotePath: "items/b.md", Kind: ontology.NodeKindNote}

	// Pass 1: path + type only -> zero SQL queries!
	recs, err := scope.Hydrate(ctx, []ontology.NodeRef{refA}, HydrateOptions{
		Profile:    HydrateSummary,
		NoteFields: &NoteHydrateFields{NeedTypes: true},
	})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, "items/a.md", recs[0].Path)
	require.Equal(t, "Item", recs[0].TypeName)
	require.Zero(t, counting.metadataCalls)
	require.Zero(t, counting.propertyCalls)
	require.Zero(t, counting.tagCalls)
	require.Zero(t, counting.typeCalls)
	require.Zero(t, counting.issueFlagCalls)
	require.Zero(t, counting.locatorCalls)
	require.Zero(t, counting.fieldValueCalls)

	// Pass 2: upgrade items/a.md to metadata + title role + status only.
	recs, err = scope.Hydrate(ctx, []ontology.NodeRef{refA}, HydrateOptions{
		Profile: HydrateSummary,
		NoteFields: &NoteHydrateFields{
			NeedMetadata:   true,
			NeedTitleRole:  true,
			OnlyProperties: []string{"status"},
		},
	})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, "Alpha Display Title", recs[0].Title)
	require.Equal(t, "active", recs[0].Frontmatter["status"])
	require.NotContains(t, recs[0].Frontmatter, "category")
	require.Equal(t, 1, counting.metadataCalls)
	require.Equal(t, 1, counting.propertyCalls)
	require.Equal(t, []string{"status"}, counting.lastProps[0])
	require.Zero(t, counting.tagCalls)
	require.Zero(t, counting.typeCalls)
	require.Zero(t, counting.issueFlagCalls)
	require.Equal(t, 1, counting.fieldValueCalls)
	require.Equal(t, []string{"headline"}, counting.lastFieldNames[0])

	// Pass 3: repeat exact same fields -> cache hit, zero extra SQL!
	recs, err = scope.Hydrate(ctx, []ontology.NodeRef{refA}, HydrateOptions{
		Profile: HydrateSummary,
		NoteFields: &NoteHydrateFields{
			NeedMetadata:   true,
			NeedTitleRole:  true,
			OnlyProperties: []string{"status"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, "Alpha Display Title", recs[0].Title)
	require.Equal(t, 1, counting.metadataCalls)
	require.Equal(t, 1, counting.propertyCalls)
	require.Equal(t, 1, counting.fieldValueCalls)

	// Pass 4: upgrade items/a.md AND hydrate items/b.md with status + category + tags.
	recs, err = scope.Hydrate(ctx, []ontology.NodeRef{refA, refB}, HydrateOptions{
		Profile: HydrateSummary,
		NoteFields: &NoteHydrateFields{
			NeedMetadata:   true,
			NeedTitleRole:  true,
			NeedTags:       true,
			OnlyProperties: []string{"status", "category"},
		},
	})
	require.NoError(t, err)
	require.Len(t, recs, 2)
	require.Equal(t, "Alpha Display Title", recs[0].Title)
	require.Equal(t, "active", recs[0].Frontmatter["status"])
	require.Equal(t, "cat-a", recs[0].Frontmatter["category"])
	require.ElementsMatch(t, []string{"t1", "t2"}, recs[0].Tags)
	require.Equal(t, "Beta Display Title", recs[1].Title)
	require.Equal(t, "draft", recs[1].Frontmatter["status"])
	require.Equal(t, "cat-b", recs[1].Frontmatter["category"])
	require.ElementsMatch(t, []string{"t3"}, recs[1].Tags)
	require.Equal(t, 1, counting.tagCalls)
	require.Zero(t, counting.issueFlagCalls)

	// Pass 5: full legacy hydration (NoteFields == nil) loads remaining props (owner) + issues.
	recs, err = scope.Hydrate(ctx, []ontology.NodeRef{refA}, HydrateOptions{Profile: HydrateSummary})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, "Alpha Display Title", recs[0].Title)
	require.Equal(t, "active", recs[0].Frontmatter["status"])
	require.Equal(t, "cat-a", recs[0].Frontmatter["category"])
	require.Equal(t, "team-a", recs[0].Frontmatter["owner"])
	require.ElementsMatch(t, []string{"t1", "t2"}, recs[0].Tags)
	require.Equal(t, 1, counting.issueFlagCalls)
}

type parallelBarrierNoteReader struct {
	*obsidian.Note
	reads      atomic.Int64
	inFlight   atomic.Int64
	maxOverlap atomic.Int64
	delay      time.Duration
	onRead     func(path string)
	failOnPath map[string]error
}

func (r *parallelBarrierNoteReader) GetContents(vaultDef obsidian.VaultDefinition, path string) (string, error) {
	cur := r.inFlight.Add(1)
	for {
		prev := r.maxOverlap.Load()
		if cur <= prev || r.maxOverlap.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer r.inFlight.Add(-1)
	r.reads.Add(1)
	if r.onRead != nil {
		r.onRead(path)
	}
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	if err := r.failOnPath[path]; err != nil {
		return "", err
	}
	return r.Note.GetContents(vaultDef, path)
}

func TestScopeParallelColdContentAndProjectionsRaceAndCancel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, _ := buildFixture(t, `
type Doc @node(paths: ["docs/*.md"]) {
  summary: String
}
`, "---\ntype: Doc\nsummary: seed\n---\n\n# Seed\n")
	refs := make([]ontology.NodeRef, 16)
	for i := range refs {
		path := fmt.Sprintf("docs/doc-%02d.md", i)
		writeFixtureNote(t, vault.Path, path, fmt.Sprintf("---\ntype: Doc\nsummary: doc-%02d\n---\n\n# Doc %02d\n\nBody %02d.\n", i, i, i))
		refs[i] = ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindNote, TypeName: "Doc"}
	}
	noteMeta := testkit.NoteMetadataIndexer(t)
	formats, err := noteMeta.FormatRuntime()
	require.NoError(t, err)
	runtime, err := ontologytest.Publish(ctx, noteMeta, vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	t.Run("parallel cold content hydration preserves order and caches", func(t *testing.T) {
		reader := &parallelBarrierNoteReader{Note: &obsidian.Note{}, delay: 2 * time.Millisecond}
		scope := NewService(vault, reader, store, runtime.Schema).WithNoteFormats(formats).NewScope(ScopeOptions{})

		records, err := scope.Hydrate(ctx, refs, HydrateOptions{
			Profile:    HydrateContent,
			NoteFields: &NoteHydrateFields{},
		})
		require.NoError(t, err)
		require.Len(t, records, len(refs))
		for i, rec := range records {
			require.Equal(t, refs[i].NotePath, rec.Path)
			require.Contains(t, rec.Content, fmt.Sprintf("Body %02d.", i))
		}
		require.Equal(t, int64(len(refs)), reader.reads.Load())

		// Second call hits scope content cache with zero disk reads.
		records2, err := scope.Hydrate(ctx, refs, HydrateOptions{
			Profile:    HydrateContent,
			NoteFields: &NoteHydrateFields{},
		})
		require.NoError(t, err)
		require.Len(t, records2, len(refs))
		require.Equal(t, int64(len(refs)), reader.reads.Load())
	})

	t.Run("parallel cold projections preserve order and cache", func(t *testing.T) {
		reader := &parallelBarrierNoteReader{Note: &obsidian.Note{}, delay: 2 * time.Millisecond}
		scope := NewService(vault, reader, store, runtime.Schema).WithNoteFormats(formats).NewScope(ScopeOptions{})

		projections, err := scope.Projections(ctx, refs)
		require.NoError(t, err)
		require.Len(t, projections, len(refs))
		for i, proj := range projections {
			require.NotNil(t, proj)
			require.Equal(t, refs[i].NotePath, proj.Ref.NotePath)
		}
		require.Equal(t, int64(len(refs)), reader.reads.Load())

		// Second call hits projection cache with zero disk reads.
		projections2, err := scope.Projections(ctx, refs)
		require.NoError(t, err)
		require.Len(t, projections2, len(refs))
		require.Equal(t, int64(len(refs)), reader.reads.Load())
	})

	t.Run("parallel cold reads honor cancellation", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		reader := &parallelBarrierNoteReader{
			Note:  &obsidian.Note{},
			delay: 2 * time.Millisecond,
			onRead: func(string) {
				cancel()
			},
		}
		scope := NewService(vault, reader, store, runtime.Schema).WithNoteFormats(formats).NewScope(ScopeOptions{})
		_, err := scope.Hydrate(cancelCtx, refs, HydrateOptions{Profile: HydrateContent})
		require.ErrorIs(t, err, context.Canceled)

		cancelCtx2, cancel2 := context.WithCancel(ctx)
		reader2 := &parallelBarrierNoteReader{
			Note:  &obsidian.Note{},
			delay: 2 * time.Millisecond,
			onRead: func(string) {
				cancel2()
			},
		}
		scope2 := NewService(vault, reader2, store, runtime.Schema).WithNoteFormats(formats).NewScope(ScopeOptions{})
		_, err = scope2.Projections(cancelCtx2, refs)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("cacheGeneration fences in-flight parallel cold projections and content", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		reader := &parallelBarrierNoteReader{
			Note: &obsidian.Note{},
			onRead: func(string) {
				once.Do(func() { close(started) })
				<-release
			},
		}
		scope := NewService(vault, reader, store, runtime.Schema).WithNoteFormats(formats).NewScope(ScopeOptions{})
		done := make(chan error, 1)
		go func() {
			_, err := scope.Projections(ctx, refs[:4])
			done <- err
		}()
		waitApplyCacheBarrier(t, started)
		scope.invalidateAfterApply()
		close(release)
		require.NoError(t, <-done)

		// Cache must not hold stale projections from before invalidation.
		before := reader.reads.Load()
		_, err := scope.Projections(ctx, refs[:2])
		require.NoError(t, err)
		require.Greater(t, reader.reads.Load(), before, "post-invalidation Projections must rebuild instead of reusing stale in-flight entries")
	})
}

func TestOnlyPropertiesUpgradeDoesNotDuplicateOrLoseSectionSummaryCatalogField(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, _ := buildFixture(t, `
type SummarySection implements Section {
  body: String @field
}

type Item @node(paths: ["items/*.md"]) {
  status: String
  summary: SummarySection @contains(level: H2, heading: "Summary") @display(role: SUMMARY)
}
`, "---\ntype: Item\nstatus: active\n---\n\n# Seed\n\n## Summary\n\nSeed summary text.\n")
	writeFixtureNote(t, vault.Path, "items/a.md", "---\ntype: Item\nstatus: open\n---\n\n# Alpha\n\n## Summary\n\nAlpha summary text.\n")

	runtime, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	scope := NewService(vault, &obsidian.Note{}, store, runtime.Schema).NewScope(ScopeOptions{})
	refA := ontology.NodeRef{NotePath: "items/a.md", Kind: ontology.NodeKindNote}

	// Pass 1: hydrate summary catalog field first.
	recs, err := scope.Hydrate(ctx, []ontology.NodeRef{refA}, HydrateOptions{
		Profile:    HydrateSummary,
		NoteFields: &NoteHydrateFields{NeedMetadata: true, NeedTypes: true, CatalogFields: []string{"summary"}},
	})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, []string{"Alpha summary text."}, recs[0].InlineProps["summary"])

	// Pass 2: upgrade with OnlyProperties including "status" and "summary";
	// existing status must not duplicate and section-summary catalog value must survive.
	recs, err = scope.Hydrate(ctx, []ontology.NodeRef{refA}, HydrateOptions{
		Profile: HydrateSummary,
		NoteFields: &NoteHydrateFields{
			NeedMetadata:   true,
			NeedTypes:      true,
			OnlyProperties: []string{"status", "summary"},
		},
	})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, "open", recs[0].Frontmatter["status"])
	require.Equal(t, []string{"Alpha summary text."}, recs[0].InlineProps["summary"])
}

// A failing cold-path worker cancels its siblings. The batch must report that
// failure, even when an earlier-indexed sibling recorded the cancellation, so a
// caller can still isolate a missing source or surface a provider error.
func TestPreferPrimaryErrReportsFailureOverSiblingCancellation(t *testing.T) {
	missing := fmt.Errorf("read plan.html: %w", os.ErrNotExist)
	provider := errors.New("provider projection failed")
	for _, tc := range []struct {
		name string
		errs []error
		want error
	}{
		{"sibling cancellation before missing source", []error{context.Canceled, missing}, missing},
		{"missing source before sibling cancellation", []error{missing, context.Canceled}, missing},
		{"first failure wins", []error{nil, context.Canceled, provider, missing}, provider},
		{"cancellation alone", []error{nil, context.Canceled, nil}, context.Canceled},
		{"no errors", []error{nil, nil}, nil},
	} {
		var got error
		for _, err := range tc.errs {
			got = preferPrimaryErr(got, err)
		}
		require.Equal(t, tc.want, got, tc.name)
	}
}
