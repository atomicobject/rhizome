package views

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// nonViewPlanStore hides readmodel.ViewPlanStore so Service.Execute takes the
// general full-materialization path without any production toggles, while still
// exposing its field counts so count-derived defaults match.
type nonViewPlanStore struct {
	ontologyquery.Store
	fieldValueCounter
}

// spyViewPlanStore records page-first view reads, aggregate calls, edit
// candidate lookups, and note property hydration counts to prove bounded I/O,
// exact fallbacks, and zero wasted pre-fallback work.
type spyViewPlanStore struct {
	*semdb.Store
	viewReads                int
	matchedCountsCalls       int
	matchedDetailsCalls      int
	matchedSummaryCalls      int
	groupExceedsLimitCalls   int
	groupCountsCalls         int
	fieldFillCalls           int
	dateRangeCalls           int
	undeclaredPropsCalls     int
	distinctTagsCalls        int
	distinctFieldValuesCalls int
	pageNodesCalls           int
	editCandidatesCalls      int
	propertyPathsTotal       int
	onHydrateProperties      func()
	onViewRead               func(callIndex int)
}

func (s *spyViewPlanStore) reset() {
	s.viewReads = 0
	s.matchedCountsCalls = 0
	s.matchedDetailsCalls = 0
	s.matchedSummaryCalls = 0
	s.groupExceedsLimitCalls = 0
	s.groupCountsCalls = 0
	s.fieldFillCalls = 0
	s.dateRangeCalls = 0
	s.undeclaredPropsCalls = 0
	s.distinctTagsCalls = 0
	s.distinctFieldValuesCalls = 0
	s.pageNodesCalls = 0
	s.editCandidatesCalls = 0
	s.propertyPathsTotal = 0
}

func (s *spyViewPlanStore) CurrentNotePropertyValues(ctx context.Context, notePaths []string, onlyProperties []string, sourceFilter semdb.NotePropertySource) ([]semdb.NotePropertyValueRow, error) {
	s.propertyPathsTotal += len(notePaths)
	if s.onHydrateProperties != nil {
		cb := s.onHydrateProperties
		s.onHydrateProperties = nil
		cb()
	}
	return s.Store.CurrentNotePropertyValues(ctx, notePaths, onlyProperties, sourceFilter)
}

func (s *spyViewPlanStore) OntologyViewEditCandidates(ctx context.Context, typeName string, labelField string, limit int) ([]readmodel.ViewEditCandidateRow, bool, error) {
	s.editCandidatesCalls++
	return s.Store.OntologyViewEditCandidates(ctx, typeName, labelField, limit)
}

type spyViewPlanReader struct {
	readmodel.ViewPlanReader
	spy *spyViewPlanStore
}

func (r *spyViewPlanReader) MatchedCounts(ctx context.Context, plan readmodel.NodeQueryPlan, capLimit int) (readmodel.ViewMatchedCounts, error) {
	r.spy.matchedCountsCalls++
	return r.ViewPlanReader.MatchedCounts(ctx, plan, capLimit)
}

func (r *spyViewPlanReader) MatchedDetails(ctx context.Context, plan readmodel.NodeQueryPlan, noteOnly bool) (int, bool, error) {
	r.spy.matchedDetailsCalls++
	return r.ViewPlanReader.MatchedDetails(ctx, plan, noteOnly)
}

func (r *spyViewPlanReader) MatchedSummary(ctx context.Context, plan readmodel.NodeQueryPlan, capLimit int, noteOnly bool) (readmodel.ViewMatchedSummary, error) {
	r.spy.matchedSummaryCalls++
	return r.ViewPlanReader.MatchedSummary(ctx, plan, capLimit, noteOnly)
}

func (r *spyViewPlanReader) GroupExceedsLimit(ctx context.Context, plan readmodel.NodeQueryPlan, req readmodel.ViewGroupCountRequest) (bool, bool, error) {
	r.spy.groupExceedsLimitCalls++
	return r.ViewPlanReader.GroupExceedsLimit(ctx, plan, req)
}

func (r *spyViewPlanReader) GroupCounts(ctx context.Context, plan readmodel.NodeQueryPlan, req readmodel.ViewGroupCountRequest) (readmodel.ViewGroupCounts, error) {
	r.spy.groupCountsCalls++
	return r.ViewPlanReader.GroupCounts(ctx, plan, req)
}

func (r *spyViewPlanReader) FieldFillCounts(ctx context.Context, plan readmodel.NodeQueryPlan, regular []readmodel.ViewFieldFillSpec, reverse []readmodel.ViewReverseFillSpec) (map[string]int, error) {
	r.spy.fieldFillCalls++
	return r.ViewPlanReader.FieldFillCounts(ctx, plan, regular, reverse)
}

func (r *spyViewPlanReader) DateRange(ctx context.Context, plan readmodel.NodeQueryPlan, fieldName string, isDateTime, mayHaveMultiRow bool) (readmodel.ViewDateRange, error) {
	r.spy.dateRangeCalls++
	return r.ViewPlanReader.DateRange(ctx, plan, fieldName, isDateTime, mayHaveMultiRow)
}

func (r *spyViewPlanReader) UndeclaredNoteProps(ctx context.Context, plan readmodel.NodeQueryPlan, excludedFrontmatter, excludedInline, singularFrontmatter, strictStringFrontmatter []string, matchedTotal int) ([]readmodel.ViewObservedProp, bool, error) {
	r.spy.undeclaredPropsCalls++
	return r.ViewPlanReader.UndeclaredNoteProps(ctx, plan, excludedFrontmatter, excludedInline, singularFrontmatter, strictStringFrontmatter, matchedTotal)
}

func (r *spyViewPlanReader) DistinctTags(ctx context.Context, plan readmodel.NodeQueryPlan, limit int) ([]string, error) {
	r.spy.distinctTagsCalls++
	return r.ViewPlanReader.DistinctTags(ctx, plan, limit)
}

func (r *spyViewPlanReader) DistinctFieldValues(ctx context.Context, plan readmodel.NodeQueryPlan, fieldName string, knownValues map[string]string, allowNormFastPath bool, limit int) ([]string, error) {
	r.spy.distinctFieldValuesCalls++
	return r.ViewPlanReader.DistinctFieldValues(ctx, plan, fieldName, knownValues, allowNormFastPath, limit)
}

func (r *spyViewPlanReader) PageNodes(ctx context.Context, plan readmodel.NodeQueryPlan, bucket *readmodel.ViewBucketFilter, allowSortCutoff bool) ([]readmodel.NodeRow, error) {
	r.spy.pageNodesCalls++
	return r.ViewPlanReader.PageNodes(ctx, plan, bucket, allowSortCutoff)
}

func (s *spyViewPlanStore) WithOntologyViewRead(ctx context.Context, fn func(readmodel.ViewPlanReader) error) error {
	s.viewReads++
	if s.onViewRead != nil {
		s.onViewRead(s.viewReads)
	}
	return s.Store.WithOntologyViewRead(ctx, func(reader readmodel.ViewPlanReader) error {
		return fn(&spyViewPlanReader{ViewPlanReader: reader, spy: s})
	})
}

const indexedViewsParitySchema = `
type Person @node(paths: ["people/*.md"]) {
  name: String @field
}

enum WorkStatus {
  planned @view(label: "Planned", stage: "open")
  doing @view(label: "Doing", stage: "active")
  shipped @view(label: "Shipped", stage: "done")
  cancelled @view(label: "Cancelled", stage: "dropped")
}

enum ProjectStatus {
  proposed @view(stage: "open")
  live @view(stage: "done")
}

enum Priority {
  low @view(tone: "neutral")
  high @view(tone: "progress")
}

type Project @node(paths: ["projects/*.md"]) {
  status: ProjectStatus @field @display(importance: KEY)
  tasks: [Task!] @reverse(field: "project")
}

type Task @node(paths: ["tasks/*.md"]) {
  status: WorkStatus @field @display(importance: KEY)
  priority: Priority @field @display(importance: KEY)
  summary: String @field
  bucket: String @field
  owner: Person @link
  project: [Project!] @link @display(importance: KEY)
  due: Date @field
  createdAt: DateTime @field(source: "created-at")
}

interface Event {
  held: Date @field @display(importance: KEY)
}

type Meeting implements Event @node(paths: ["meetings/*.md"]) {
  held: Date @field @display(importance: KEY)
  actionItems: [ActionItem!] @contains(shape: CHECKBOX_ITEM, marker: "#action-item")
}

type Workshop implements Event @node(paths: ["workshops/*.md"]) {
  held: Date @field @display(importance: KEY)
}

type ActionItem implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  assignee: Person @link
  due: Date @field(sourceKind: INLINE)
}

type LogEntry @node(paths: ["logs/*.md"]) {
  recorded: DateTime @field @display(importance: KEY)
}
`

func buildIndexedViewsFixture(t *testing.T, schemaText string, files map[string]string, authored []viewconfig.ViewDefinition) (root string, spy *spyViewPlanStore, fastSvc *Service, generalSvc *Service) {
	t.Helper()
	return buildIndexedViewsFixtureWithMtimes(t, schemaText, files, nil, authored)
}

func buildIndexedViewsFixtureWithMtimes(t *testing.T, schemaText string, files map[string]string, mtimes map[string]time.Time, authored []viewconfig.ViewDefinition) (root string, spy *spyViewPlanStore, fastSvc *Service, generalSvc *Service) {
	t.Helper()
	ctx := context.Background()
	root = t.TempDir()
	writeSourceFixture(t, root, ".rhizome/ontology/schema.graphql", schemaText)
	for path, body := range files {
		writeSourceFixture(t, root, path, body)
	}
	for path, ts := range mtimes {
		require.NoError(t, os.Chtimes(filepath.Join(root, path), ts, ts))
	}
	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	vaultDef := obsidian.VaultDefinition{Name: "indexed-views", Path: root, Links: obsidian.LinkTypeBoth}
	runtime, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	if len(mtimes) > 0 {
		paths := make([]string, 0, len(mtimes))
		for p := range mtimes {
			paths = append(paths, p)
		}
		metaRows, err := store.CurrentNoteMetadataRowsByPaths(ctx, paths)
		require.NoError(t, err)
		for p, ts := range mtimes {
			require.Equal(t, ts.Unix(), metaRows[p].Mtime, "expected persisted mtime for %s", p)
		}
	}
	execSchema, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)
	spy = &spyViewPlanStore{Store: store}
	fastSvc = New(ServiceOptions{
		VaultPath:  root,
		VaultDef:   vaultDef,
		NoteReader: &obsidian.Note{},
		Store:      spy,
		Schema:     runtime.Schema,
		ExecSchema: execSchema,
		QueryDeps:  ontologyquery.Deps{VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: spy},
		Views:      authored,
	})
	generalStore := nonViewPlanStore{Store: store, fieldValueCounter: store}
	generalSvc = New(ServiceOptions{
		VaultPath:  root,
		VaultDef:   vaultDef,
		NoteReader: &obsidian.Note{},
		Store:      generalStore,
		Schema:     runtime.Schema,
		ExecSchema: execSchema,
		QueryDeps:  ontologyquery.Deps{VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: generalStore},
		Views:      authored,
	})
	return root, spy, fastSvc, generalSvc
}

func assertExecuteParity(t *testing.T, want, got ExecuteResponse) {
	t.Helper()
	assertJSONDeepEqual(t, "Plan", want.Plan, got.Plan)
	assertJSONDeepEqual(t, "PushedConstraints", want.PushedConstraints, got.PushedConstraints)
	assertJSONDeepEqual(t, "ResidualConstraints", want.ResidualConstraints, got.ResidualConstraints)
	assertJSONDeepEqual(t, "PageInfo", want.PageInfo, got.PageInfo)
	assertJSONDeepEqual(t, "Groups", want.Groups, got.Groups)
	assertJSONDeepEqual(t, "Stats", want.Stats, got.Stats)
	assertJSONDeepEqual(t, "Columns", want.Columns, got.Columns)
	assertJSONDeepEqual(t, "Card", want.Card, got.Card)
	assertJSONDeepEqual(t, "Board", want.Board, got.Board)
	assertJSONDeepEqual(t, "Profile", want.Profile, got.Profile)
	assertJSONDeepEqual(t, "Capabilities", want.Capabilities, got.Capabilities)
	assertJSONDeepEqual(t, "Warnings", want.Warnings, got.Warnings)
	assertJSONDeepEqual(t, "Rows", want.Rows, got.Rows)
	require.Equal(t, want.ClockDependent, got.ClockDependent, "ClockDependent")
	require.Equal(t, want.CallerDependent, got.CallerDependent, "CallerDependent")
	require.Equal(t, want.ValidationDependent, got.ValidationDependent, "ValidationDependent")
	require.NotEmpty(t, got.SourceFingerprint)
	require.NotEmpty(t, got.ExecutionFingerprint)
}

func assertJSONDeepEqual(t *testing.T, label string, want, got any) {
	t.Helper()
	wb, err := json.Marshal(want)
	require.NoError(t, err)
	gb, err := json.Marshal(got)
	require.NoError(t, err)
	var wv, gv any
	require.NoError(t, json.Unmarshal(wb, &wv))
	require.NoError(t, json.Unmarshal(gb, &gv))
	if !reflect.DeepEqual(wv, gv) {
		t.Errorf("%s mismatch:\n  want: %s\n  got:  %s", label, truncateForErr(string(wb)), truncateForErr(string(gb)))
	}
}

func truncateForErr(s string) string {
	if len(s) > 900 {
		return s[:900] + "..."
	}
	return s
}

func TestIndexedPageFirstParityAndBounds(t *testing.T) {
	files := map[string]string{
		"people/alice.md": "---\nname: Alice\n---\n# Alice\n",
		"people/bob.md":   "---\n---\n", // exercises NoteTitle fallback when title and name are absent
		"projects/p1.md":  "---\nstatus: live\n---\n# P1\n",
		"projects/p2.md":  "---\nstatus: proposed\n---\n# P2\n",
		"tasks/t1.md":     "---\ntype: Task\nstatus: doing\npriority: high\nsummary: One\nbucket: Alpha\nowner: \"[[people/alice]]\"\nproject: [\"[[projects/p1]]\"]\ndue: 2026-06-01\ncreated-at: 2026-05-01T00:30:00+02:00\nextra-scalar: foo\nextra-list: [a, b]\nmy_category: core\n---\n# T1\n#alpha\n",
		"tasks/t2.md":     "---\npriority: low\nsummary: Two\nbucket: alpha\ncreated-at: 2026-04-30T23:00:00Z\n---\n# T2\ninline-extra:: hello\n",
		"tasks/t3.md":     "---\nstatus: bogus_status\npriority: high\nsummary: Three\nowner: \"[[people/bob]]\"\nproject: [\"[[projects/p1]]\"]\ndue: 2026-07-15\ncreated-at: 2026-05-05T12:00:00Z\n---\n# T3\n#beta\n",
		"tasks/t4.md":     "---\nstatus: planned\npriority: low\nsummary: Four\nbucket: Alpha\ncreated-at: 2026-05-02T12:00:00Z\n---\n# T4\n",
		"tasks/t5.md":     "---\nstatus: shipped\npriority: high\nsummary: Five\ncreated-at: 2026-05-03T12:00:00Z\n---\n# T5\n",
		"tasks/t6.md":     "---\nstatus: cancelled\npriority: low\nsummary: Six\ncreated-at: 2026-05-04T12:00:00Z\n---\n# T6\n",
		"meetings/m1.md":  "---\nheld: 2026-05-10\n---\n# M1\n- [ ] Ship page-first views #action-item assignee:: [[people/alice]] due:: 2026-06-05\n- [x] Verify parity #action-item assignee:: [[people/bob]] due:: 2026-06-01\n",
		"meetings/m2.md":  "---\nheld: not-a-date\n---\n# M2\n- [ ] Check fallback #action-item due:: 2026-06-10\n",
		"meetings/m3.md":  "---\n---\n# M3\n",
		"workshops/w1.md": "---\nheld: 2026-06-20\n---\n# W1\n",
		"logs/l1.md":      "---\nrecorded: 2026-05-01T00:30:00+02:00\n---\n# L1\n",
		"logs/l2.md":      "---\nrecorded: 2026-04-30T23:00:00Z\n---\n# L2\n",
		"logs/l3.md":      "---\nrecorded: invalid-ts\n---\n# L3\n",
	}
	for i := 7; i <= 26; i++ {
		status := []string{"doing", "planned", "shipped", "cancelled"}[i%4]
		files[fmt.Sprintf("tasks/t%02d.md", i)] = fmt.Sprintf("---\nstatus: %s\npriority: low\nsummary: Task %d\ncreated-at: 2026-05-%02dT10:00:00Z\n---\n# T%02d\n", status, i, 6+(i%20), i)
	}

	authored := []viewconfig.ViewDefinition{
		{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-paged", Name: "Tasks Paged",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 3, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "status"}, {Field: "priority"}, {Field: "owner"}, {Field: "createdAt"}}}},
		},
		{
			APIVersion: viewconfig.APIVersion, ID: "action-items.open", Name: "Action Items",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ActionItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 2,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "due", Direction: "asc"}, {Field: "notePath", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "done"}, {Field: "title"}, {Field: "assignee"}, {Field: "due"}}}},
		},
	}

	root := t.TempDir()
	writeSourceFixture(t, root, ".rhizome/ontology/schema.graphql", indexedViewsParitySchema)
	for path, body := range files {
		writeSourceFixture(t, root, path, body)
	}
	// Backdate t1.md past 30 days so StaleCount == 1.
	oldTime := time.Now().Add(-45 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(root, "tasks/t1.md"), oldTime, oldTime))

	ctx := context.Background()
	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	vaultDef := obsidian.VaultDefinition{Name: "parity", Path: root, Links: obsidian.LinkTypeBoth}
	runtime, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	execSchema, err := ontologyquery.BuildExecutableSchema(runtime.Schema)
	require.NoError(t, err)

	spy := &spyViewPlanStore{Store: store}
	fastSvc := New(ServiceOptions{VaultPath: root, VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: spy, Schema: runtime.Schema, ExecSchema: execSchema, QueryDeps: ontologyquery.Deps{VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: spy}, Views: authored})
	generalStore := nonViewPlanStore{Store: store, fieldValueCounter: store}
	generalSvc := New(ServiceOptions{VaultPath: root, VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: generalStore, Schema: runtime.Schema, ExecSchema: execSchema, QueryDeps: ontologyquery.Deps{VaultDef: vaultDef, NoteReader: &obsidian.Note{}, Store: generalStore}, Views: authored})

	cases := []struct {
		name             string
		id               string
		req              ExecuteRequest
		maxHydratedNotes int
	}{
		{"tasks paged-3 offset 0", "custom.tasks-paged", ExecuteRequest{}, 3},
		{"tasks paged-3 offset 5", "custom.tasks-paged", ExecuteRequest{Page: PageRequest{Offset: 5, First: 3}, PageSet: true}, 3},
		{"tasks generated grouped status page 4", viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Page: PageRequest{Offset: 4, First: 4}, PageSet: true}, 4 + 2}, // page plus linked project and owner statuses
		{"tasks mixed-case bucket group (Alpha vs alpha)", "custom.tasks-paged", ExecuteRequest{Group: &viewconfig.GroupSpec{Field: "bucket"}, Page: PageRequest{Offset: 0, First: 10}, PageSet: true}, 10},
		{"tasks kanban board with lanes", viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "kanban"}, 26 + 3}, // all lanes plus one project and two owners
		{"tasks card variant", viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "card", Page: PageRequest{Offset: 0, First: 3}, PageSet: true}, 3},
		{"tasks filtered priority=high", "custom.tasks-paged", ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "priority", Op: "eq", Value: "high"}}}, 3},
		{"tasks filtered link project=p1", "custom.tasks-paged", ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "project", Op: "eq", Value: "projects/p1.md"}}}, 2},
		{"tasks empty match set", "custom.tasks-paged", ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "priority", Op: "eq", Value: "missing"}}}, 0},
		{"project generated table with reverse tasks", viewconfig.GeneratedTypeID("Project"), ExecuteRequest{}, 2},
		{"action-items authored grouped by done", "action-items.open", ExecuteRequest{}, 0},
		{"action-items authored filtered done=false", "action-items.open", ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "done", Op: "eq", Value: "false"}}}, 0},
		{"action-items generated table", viewconfig.GeneratedTypeID("ActionItem"), ExecuteRequest{}, 0},
		{"event interface month-grouped with invalid and missing dates", viewconfig.GeneratedInterfaceID("Event"), ExecuteRequest{}, 4},
		{"datetime primary date range and month buckets with UTC offsets", viewconfig.GeneratedTypeID("LogEntry"), ExecuteRequest{}, 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := generalSvc.Execute(ctx, tc.id, tc.req)
			require.NoError(t, err)
			spy.reset()
			got, err := fastSvc.Execute(ctx, tc.id, tc.req)
			require.NoError(t, err)

			assertExecuteParity(t, want, got)
			require.GreaterOrEqual(t, spy.viewReads, 1, "expected page-first snapshot read")
			if got.PageInfo.Returned > 0 {
				require.Greater(t, spy.pageNodesCalls, 0, "expected SQL page fetch")
			}
			require.LessOrEqual(t, spy.propertyPathsTotal, tc.maxHydratedNotes, "note property reads must stay within the page budget")
			if tc.id == viewconfig.GeneratedTypeID("Task") && tc.req.Variant == "" {
				require.NotNil(t, got.Stats)
				require.Equal(t, 1, got.Stats.StaleCount)
				require.Greater(t, got.Stats.IssueCount, 0)
				require.True(t, got.ClockDependent)
			}
		})
	}
}

func TestIndexedPageFirstExactFallbacks(t *testing.T) {
	files := map[string]string{
		"people/alice.md": "---\nname: Alice\n---\n# Alice\n",
		"projects/p1.md":  "---\nstatus: live\n---\n# P1\n",
		"tasks/t1.md":     "---\nstatus: doing\npriority: high\nsummary: Alpha\nowner: \"[[people/alice]]\"\nproject: [\"[[projects/p1]]\"]\n---\n# T1\n",
		"tasks/t2.md":     "---\nstatus: planned\npriority: low\nsummary: Beta\nowner: \"[[people/alice]]\"\n---\n# T2\n",
		"tasks/t3.md":     "---\nstatus: shipped\npriority: high\nsummary: Gamma\n---\n# T3\n",
		"tasks/t4.md":     "---\nstatus: cancelled\npriority: low\nsummary: Delta\n---\n# T4\n",
		"tasks/t5.md":     "---\nstatus: doing\npriority: low\nsummary: Epsilon\n---\n# T5\n",
	}
	for i := 1; i <= 25; i++ {
		files[fmt.Sprintf("tasks/hc%02d.md", i)] = fmt.Sprintf("---\nstatus: planned\npriority: low\nbucket: b%02d\nsummary: HC %d\n---\n# HC%02d\n", i, i, i)
	}
	_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, nil)
	ctx := context.Background()

	cases := []struct {
		name string
		req  ExecuteRequest
	}{
		{"search fallback", ExecuteRequest{Variant: "table", Search: "Alpha"}},
		{"residual filter contains", ExecuteRequest{Variant: "table", Filters: []viewconfig.FilterSpec{{Field: "summary", Op: "contains", Value: "Alp"}}}},
		{"residual filter stale", ExecuteRequest{Variant: "table", Filters: []viewconfig.FilterSpec{{Field: "stale", Op: "eq", Value: "false"}}}},
		{"residual sort title", ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "title", Direction: "asc"}}}},
		{"multi-field group", ExecuteRequest{Variant: "table", Group: &viewconfig.GroupSpec{Fields: []string{"status", "priority"}}}},
		{"link-field group", ExecuteRequest{Variant: "table", Group: &viewconfig.GroupSpec{Field: "owner"}}},
		{"list-field group", ExecuteRequest{Variant: "table", Group: &viewconfig.GroupSpec{Field: "project"}}},
		{"high-cardinality group (>16 intersecting page buckets)", ExecuteRequest{Variant: "table", Group: &viewconfig.GroupSpec{Field: "bucket"}, Sort: []viewconfig.SortSpec{{Field: "bucket", Direction: "asc"}}, Page: PageRequest{Offset: 0, First: 25}, PageSet: true}},
		{"beyond-cap truncation (MaxRows=5 on 30 rows)", ExecuteRequest{Variant: "table", Source: SourceRequest{MaxRows: 5}, Page: PageRequest{Offset: 0, First: 3}, PageSet: true}},
		{"unresolved runtime currentUser binding", ExecuteRequest{Variant: "table", Filters: []viewconfig.FilterSpec{{Field: "owner", Op: "eq", ValueFrom: "ontology.currentUser.resolvedRef"}}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want, err := generalSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), tc.req)
			require.NoError(t, err)
			spy.reset()
			got, err := fastSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), tc.req)
			require.NoError(t, err)
			assertExecuteParity(t, want, got)
			require.Zero(t, spy.pageNodesCalls, "ineligible plan must fall back without SQL page fetch")
			if tc.req.Source.MaxRows > 0 {
				require.Equal(t, SourceBounded, got.Plan.SourceCompleteness)
				require.NotNil(t, got.Stats)
				require.True(t, got.Stats.Truncated)
			}
		})
	}

	t.Run("read overlay falls back and reflects staged edits", func(t *testing.T) {
		overlay := &ontologyquery.ReadOverlay{
			SourceFormat: "markdown",
			UpdatedContentByPath: map[string]string{
				"tasks/t2.md": "---\nstatus: doing\npriority: high\nsummary: Staged Beta\n---\n# T2 Staged\n",
			},
			TouchedPaths: []string{"tasks/t2.md"},
		}
		index, err := noderead.BuildReadOverlayIndex(ctx, fastSvc.opts.Schema, overlay)
		require.NoError(t, err)
		overlay.Index = index
		overlayFastOpts := fastSvc.opts
		overlayFastOpts.ReadOverlay = overlay
		overlayFastOpts.SourceResolver = nil
		overlayFast := New(overlayFastOpts)

		overlayGeneralOpts := generalSvc.opts
		overlayGeneralOpts.ReadOverlay = overlay
		overlayGeneralOpts.SourceResolver = nil
		overlayGeneral := New(overlayGeneralOpts)

		req := ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "status", Op: "eq", Value: "doing"}}}
		want, err := overlayGeneral.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
		require.NoError(t, err)
		spy.reset()
		got, err := overlayFast.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.viewReads, "read overlay must bypass indexed fast path")
		require.True(t, strings.Contains(fmt.Sprint(got.Rows), "T2 Staged"))
	})

	t.Run("nested frontmatter JSON falls back for exact sub-key capabilities", func(t *testing.T) {
		nestedFiles := map[string]string{
			"tasks/n1.md": "---\nstatus: doing\nmeta:\n  team: core\n---\n# N1\n",
		}
		_, nestedSpy, nestedFast, nestedGeneral := buildIndexedViewsFixture(t, indexedViewsParitySchema, nestedFiles, nil)
		want, err := nestedGeneral.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{})
		require.NoError(t, err)
		nestedSpy.reset()
		got, err := nestedFast.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, nestedSpy.pageNodesCalls)
	})

	t.Run("faceted relation field falls back for canonical link facet labels", func(t *testing.T) {
		relSchema := `
type Category @node(paths: ["categories/*.md"]) {
  name: String @field
}
type Entry @node(paths: ["entries/*.md"]) {
  category: Category @link
}
`
		relFiles := map[string]string{
			"categories/eng.md": "---\nname: Engineering\n---\n# Engineering\n",
			"entries/e1.md":     "---\ncategory: \"[[categories/eng]]\"\n---\n# E1\n",
		}
		_, relSpy, relFast, relGeneral := buildIndexedViewsFixture(t, relSchema, relFiles, nil)
		want, err := relGeneral.Execute(ctx, viewconfig.GeneratedTypeID("Entry"), ExecuteRequest{})
		require.NoError(t, err)
		relSpy.reset()
		got, err := relFast.Execute(ctx, viewconfig.GeneratedTypeID("Entry"), ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, relSpy.matchedCountsCalls)
		require.Zero(t, relSpy.matchedDetailsCalls)
		require.Zero(t, relSpy.groupExceedsLimitCalls)
		require.Zero(t, relSpy.groupCountsCalls)
		require.Zero(t, relSpy.undeclaredPropsCalls)
		require.Zero(t, relSpy.distinctTagsCalls)
		require.Zero(t, relSpy.distinctFieldValuesCalls)
		require.Zero(t, relSpy.fieldFillCalls)
		require.Zero(t, relSpy.pageNodesCalls)
		catCap := capabilityByKey(got.Capabilities, "category")
		require.NotNil(t, catCap.Facets)
		require.Equal(t, "Engineering", catCap.Facets.Labels["[[categories/eng]]"])
	})

	t.Run("unready metadata snapshot falls back cleanly", func(t *testing.T) {
		unreadyFiles := map[string]string{
			"tasks/u1.md": "---\nstatus: doing\n---\n# U1\n",
		}
		_, unreadySpy, unreadyFast, unreadyGeneral := buildIndexedViewsFixture(t, indexedViewsParitySchema, unreadyFiles, nil)
		require.NoError(t, unreadySpy.Store.ReplaceNoteMetadataSnapshot(ctx, semdb.NoteMetadataSnapshot{
			State: semdb.NoteMetadataState{NotesHash: "", LoadedAt: 0, Ready: false},
		}))
		want, err := unreadyGeneral.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		unreadySpy.reset()
		got, err := unreadyFast.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, unreadySpy.pageNodesCalls)
	})
}

func TestIndexedPageFirstFreshnessAndInvalidation(t *testing.T) {
	files := map[string]string{
		"tasks/t1.md": "---\nstatus: doing\ncreated-at: 2026-05-05T10:00:00Z\n---\n# Task 1\n",
		"tasks/t2.md": "---\nstatus: doing\ncreated-at: 2026-05-04T10:00:00Z\n---\n# Task 2\n",
		"tasks/t3.md": "---\nstatus: planned\ncreated-at: 2026-05-03T10:00:00Z\n---\n# Task 3\n",
		"tasks/t4.md": "---\nstatus: planned\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Task 4\n",
	}
	authored := []viewconfig.ViewDefinition{
		{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-paged", Name: "Tasks Paged",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 2, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "status"}, {Field: "createdAt"}}}},
		},
	}
	root, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
	ctx := context.Background()
	republish := func() {
		t.Helper()
		vaultDef := obsidian.VaultDefinition{Name: "indexed-views", Path: root, Links: obsidian.LinkTypeBoth}
		_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, spy.Store)
		require.NoError(t, err)
	}

	before, err := fastSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{})
	require.NoError(t, err)
	require.Equal(t, 4, before.PageInfo.Total)
	require.Equal(t, "Task 1", before.Rows[0].Title)

	// 1. Page-row title edit updates title and invalidates fingerprints.
	writeSourceFixture(t, root, "tasks/t1.md", "---\nstatus: doing\ncreated-at: 2026-05-05T10:00:00Z\n---\n# Task 1 Updated\n")
	republish()
	afterTitle, err := fastSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{})
	require.NoError(t, err)
	wantTitle, err := generalSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{})
	require.NoError(t, err)
	assertExecuteParity(t, wantTitle, afterTitle)
	require.Equal(t, "Task 1 Updated", afterTitle.Rows[0].Title)
	require.NotEqual(t, before.SourceFingerprint, afterTitle.SourceFingerprint)
	require.NotEqual(t, before.ExecutionFingerprint, afterTitle.ExecutionFingerprint)

	// 2. Non-page membership edit (t4 changes status planned -> shipped) updates stats and fingerprints.
	writeSourceFixture(t, root, "tasks/t4.md", "---\nstatus: shipped\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Task 4\n")
	republish()
	afterOffPage, err := fastSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{})
	require.NoError(t, err)
	wantOffPage, err := generalSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{})
	require.NoError(t, err)
	assertExecuteParity(t, wantOffPage, afterOffPage)
	require.NotEqual(t, afterTitle.SourceFingerprint, afterOffPage.SourceFingerprint)

	// 3. Add a new row and delete an existing row across pagination.
	writeSourceFixture(t, root, "tasks/t5.md", "---\nstatus: doing\ncreated-at: 2026-05-06T10:00:00Z\n---\n# Task 5 New\n")
	require.NoError(t, os.Remove(filepath.Join(root, "tasks/t3.md")))
	republish()
	afterWrite, err := fastSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{Page: PageRequest{Offset: 0, First: 2}, PageSet: true})
	require.NoError(t, err)
	wantWrite, err := generalSvc.Execute(ctx, "custom.tasks-paged", ExecuteRequest{Page: PageRequest{Offset: 0, First: 2}, PageSet: true})
	require.NoError(t, err)
	assertExecuteParity(t, wantWrite, afterWrite)
	require.Equal(t, "Task 5 New", afterWrite.Rows[0].Title)
	require.NotEqual(t, afterOffPage.SourceFingerprint, afterWrite.SourceFingerprint)
}

func TestIndexedPageFirstOverCapAndHighCardinalityRegressions(t *testing.T) {
	ctx := context.Background()

	t.Run("over-cap generated updatedAt preserves path-capped head window warnings facets and membership", func(t *testing.T) {
		files := map[string]string{
			"people/alice.md":  "---\nname: Alice\n---\n# Alice\n",
			"tasks/task-01.md": "---\nstatus: legacy_head\npriority: high\nhead_only_prop: alpha\ncreated-at: 2026-01-01T10:00:00Z\ntags:\n  - head-only-tag\n---\n# Task 01\n",
			"tasks/task-02.md": "---\nstatus: doing\npriority: high\ncreated-at: 2026-01-02T10:00:00Z\n---\n# Task 02\n",
			"tasks/task-03.md": "---\nstatus: planned\npriority: low\ncreated-at: 2026-01-03T10:00:00Z\n---\n# Task 03\n",
			"tasks/task-04.md": "---\nstatus: shipped\npriority: low\ncreated-at: 2026-01-04T10:00:00Z\n---\n# Task 04\n",
			"tasks/task-05.md": "---\nstatus: legacy_tail\npriority: high\ntail_only_prop:\n  - x\n  - y\ncreated-at: 2026-01-05T10:00:00Z\ntags:\n  - tail-only-tag\n---\n# Task 05\n",
			"tasks/task-06.md": "---\nstatus: doing\npriority: low\ncreated-at: 2026-01-06T10:00:00Z\n---\n# Task 06\n",
			"tasks/task-07.md": "---\nstatus: planned\npriority: high\ncreated-at: 2026-01-07T10:00:00Z\n---\n# Task 07\n",
			"tasks/task-08.md": "---\nstatus: shipped\npriority: low\ncreated-at: 2026-01-08T10:00:00Z\n---\n# Task 08\n",
		}
		// Give tail tasks (05..08) strictly newer mtime than head tasks (01..04).
		// Baseline caps generated/residual-updatedAt views by note_path ASC (01..04),
		// so legacy_head/head-only-tag/head_only_prop must appear and tail markers must not.
		baseTime := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
		mtimes := map[string]time.Time{}
		for i := 1; i <= 8; i++ {
			mtimes[fmt.Sprintf("tasks/task-%02d.md", i)] = baseTime.Add(time.Duration(i) * time.Minute)
		}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixtureWithMtimes(t, indexedViewsParitySchema, files, mtimes, nil)

		for _, variant := range []string{"table", "kanban"} {
			req := ExecuteRequest{Variant: variant, Source: SourceRequest{MaxRows: 4}}
			want, err := generalSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
			require.NoError(t, err)
			spy.reset()
			got, err := fastSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
			require.NoError(t, err)
			assertExecuteParity(t, want, got)

			// Verify head-window membership and zero tail leakage.
			require.Equal(t, 4, got.PageInfo.Total)
			require.True(t, got.Stats.Truncated)
			groupValues := make([]string, 0, len(got.Groups))
			for _, g := range got.Groups {
				groupValues = append(groupValues, g.Value)
			}
			require.Contains(t, groupValues, "legacy_head")
			require.NotContains(t, groupValues, "legacy_tail")
			tagsCap := capabilityByKey(got.Capabilities, "tags")
			require.Contains(t, tagsCap.Values, "head-only-tag")
			require.NotContains(t, tagsCap.Values, "tail-only-tag")
			require.NotEmpty(t, capabilityByKey(got.Capabilities, "frontmatter.head_only_prop").Key)
			require.Empty(t, capabilityByKey(got.Capabilities, "frontmatter.tail_only_prop").Key)

			// Verify residual updatedAt sort and cap-bound warnings are preserved.
			require.Empty(t, got.PushedConstraints.Sort)
			require.Equal(t, []viewconfig.SortSpec{{Field: "updatedAt", Direction: "desc"}}, got.ResidualConstraints.Sort)
			warnCodes := make([]string, 0, len(got.Warnings))
			for _, w := range got.Warnings {
				warnCodes = append(warnCodes, w.Code)
			}
			require.Contains(t, warnCodes, "view_source_may_be_truncated")
			require.Contains(t, warnCodes, "view_residual_constraints_cap_bound")
			require.Contains(t, warnCodes, "view_sort_cap_bound")

			// Verify early over-cap bailout did zero pre-fallback assessment/aggregate/page work
			// and only ran edit candidates once (inside the general fallback path).
			require.Equal(t, 1, spy.matchedCountsCalls)
			require.Zero(t, spy.matchedDetailsCalls)
			require.Zero(t, spy.groupExceedsLimitCalls)
			require.Zero(t, spy.groupCountsCalls)
			require.Zero(t, spy.fieldFillCalls)
			require.Zero(t, spy.dateRangeCalls)
			require.Zero(t, spy.undeclaredPropsCalls)
			require.Zero(t, spy.distinctTagsCalls)
			require.Zero(t, spy.distinctFieldValuesCalls)
			require.Zero(t, spy.pageNodesCalls)
			require.Equal(t, 2, spy.editCandidatesCalls)
		}

		// Under-cap generated updatedAt (both ASC and DESC) still runs page-first
		// while preserving exact ResidualConstraints.Sort parity.
		for _, dir := range []string{"desc", "asc"} {
			req := ExecuteRequest{
				Variant: "table",
				Sort:    []viewconfig.SortSpec{{Field: "updatedAt", Direction: dir}},
				Page:    PageRequest{Offset: 0, First: 3},
				PageSet: true,
			}
			want, err := generalSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
			require.NoError(t, err)
			spy.reset()
			got, err := fastSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
			require.NoError(t, err)
			assertExecuteParity(t, want, got)
			require.Positive(t, spy.pageNodesCalls, "under-cap updatedAt %s should execute page-first", dir)
			require.Equal(t, []viewconfig.SortSpec{{Field: "updatedAt", Direction: dir}}, got.ResidualConstraints.Sort)
			require.Empty(t, got.PushedConstraints.Sort)
		}
	})

	t.Run("CaseMix vs casemix buckets never cross-leak when casemix sorts newer", func(t *testing.T) {
		files := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\nbucket: CaseMix\ncreated-at: 2026-01-01T10:00:00Z\n---\n# Upper CaseMix\n",
			"tasks/t2.md": "---\nstatus: doing\nbucket: casemix\ncreated-at: 2026-01-01T11:00:00Z\n---\n# Lower casemix\n",
			"tasks/t3.md": "---\nstatus: planned\nbucket: Other\ncreated-at: 2026-01-01T09:00:00Z\n---\n# Other\n",
		}
		authored := []viewconfig.ViewDefinition{
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.tasks-casemix", Name: "Tasks CaseMix",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults: viewconfig.DefaultsSpec{
					First: 10,
					Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
					Group: &viewconfig.GroupSpec{Field: "bucket"},
				},
				Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}, {Field: "createdAt"}}}},
			},
		}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.tasks-casemix", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.tasks-casemix", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Positive(t, spy.pageNodesCalls)
		// Verify each bucket contains exclusively its exact-case row.
		for _, g := range got.Groups {
			for idx := g.RowStart; idx < g.RowEnd; idx++ {
				require.Equal(t, g.Value, got.Rows[idx].Fields["bucket"])
			}
		}
	})

	t.Run("high-cardinality grouping and over-cap filtered views bail out early without wasted aggregates", func(t *testing.T) {
		files := map[string]string{
			"people/alice.md": "---\nname: Alice\n---\n# Alice\n",
		}
		for i := 1; i <= 70; i++ {
			st := "doing"
			if i%2 == 0 {
				st = "planned"
			}
			files[fmt.Sprintf("tasks/t%03d.md", i)] = fmt.Sprintf(
				"---\nstatus: %s\nbucket: id-%03d\nsummary: grp-%02d\nowner: \"[[people/alice]]\"\ncreated-at: 2026-01-01T00:%02d:00Z\n---\n# Task %03d\n",
				st, i, i%20, i%60, i,
			)
		}
		authored := []viewconfig.ViewDefinition{
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.tasks-by-id", Name: "Tasks By Unique Bucket",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 200, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}, Group: &viewconfig.GroupSpec{Field: "bucket"}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
			},
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.tasks-20-buckets", Name: "Tasks 20 Buckets",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 70, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}, Group: &viewconfig.GroupSpec{Field: "summary"}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "summary"}}}},
			},
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.tasks-capped-filtered", Name: "Tasks Capped Filtered",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults: viewconfig.DefaultsSpec{
					First:   10,
					Filters: []viewconfig.FilterSpec{{Field: "status", Op: "eq", Value: "doing"}},
					Sort:    []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
				},
				Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "status"}}}},
			},
		}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)

		// 1. 70 distinct buckets (> maxIndexedGroupBuckets=64): early bailout via
		// bounded GroupExceedsLimit probe before assessments or full bucket aggregation.
		wantID, err := generalSvc.Execute(ctx, "custom.tasks-by-id", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		gotID, err := fastSvc.Execute(ctx, "custom.tasks-by-id", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantID, gotID)
		require.Equal(t, 1, spy.matchedCountsCalls)
		require.Equal(t, 1, spy.groupExceedsLimitCalls)
		require.Zero(t, spy.matchedDetailsCalls)
		require.Zero(t, spy.groupCountsCalls)
		require.Zero(t, spy.undeclaredPropsCalls)
		require.Zero(t, spy.distinctTagsCalls)
		require.Zero(t, spy.distinctFieldValuesCalls)
		require.Zero(t, spy.fieldFillCalls)
		require.Zero(t, spy.dateRangeCalls)
		require.Zero(t, spy.pageNodesCalls)
		// Only the general fallback path should query edit candidates (2 link fields on Task, not 4).
		require.Equal(t, 2, spy.editCandidatesCalls)

		// 1b. Filtered high-cardinality group (> 64 distinct buckets) also bails out
		// via bounded DISTINCT+LIMIT before assessments or full bucket aggregation.
		filtHighCardReq := ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "status", Op: "in", Values: []string{"doing", "planned"}}}}
		wantFiltID, err := generalSvc.Execute(ctx, "custom.tasks-by-id", filtHighCardReq)
		require.NoError(t, err)
		spy.reset()
		gotFiltID, err := fastSvc.Execute(ctx, "custom.tasks-by-id", filtHighCardReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantFiltID, gotFiltID)
		require.Equal(t, 70, gotFiltID.PageInfo.Total)
		require.Equal(t, 1, spy.matchedCountsCalls)
		require.Equal(t, 1, spy.groupExceedsLimitCalls)
		require.Zero(t, spy.matchedDetailsCalls)
		require.Zero(t, spy.groupCountsCalls)
		require.Zero(t, spy.pageNodesCalls)

		// 2. 20 distinct buckets (<= 64) with full page (First=70 >= Total=70) exceeding
		// maxIndexedPageBuckets=16: early bailout in GroupExceedsLimit before assessments or GroupCounts.
		want20, err := generalSvc.Execute(ctx, "custom.tasks-20-buckets", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got20, err := fastSvc.Execute(ctx, "custom.tasks-20-buckets", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want20, got20)
		require.Equal(t, 1, spy.matchedCountsCalls)
		require.Equal(t, 1, spy.groupExceedsLimitCalls)
		require.Zero(t, spy.matchedDetailsCalls)
		require.Zero(t, spy.groupCountsCalls)
		require.Zero(t, spy.undeclaredPropsCalls)
		require.Zero(t, spy.distinctTagsCalls)
		require.Zero(t, spy.distinctFieldValuesCalls)
		require.Zero(t, spy.fieldFillCalls)
		require.Zero(t, spy.dateRangeCalls)
		require.Zero(t, spy.pageNodesCalls)
		require.Equal(t, 2, spy.editCandidatesCalls)

		// 3. Over-cap filtered view (35 doing rows >= MaxRows 10): early bailout right after MatchedCounts.
		capFiltReq := ExecuteRequest{Source: SourceRequest{MaxRows: 10}}
		wantCapFilt, err := generalSvc.Execute(ctx, "custom.tasks-capped-filtered", capFiltReq)
		require.NoError(t, err)
		spy.reset()
		gotCapFilt, err := fastSvc.Execute(ctx, "custom.tasks-capped-filtered", capFiltReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantCapFilt, gotCapFilt)
		require.Equal(t, 1, spy.matchedCountsCalls)
		require.Zero(t, spy.matchedDetailsCalls)
		require.Zero(t, spy.groupExceedsLimitCalls)
		require.Zero(t, spy.groupCountsCalls)
		require.Zero(t, spy.undeclaredPropsCalls)
		require.Zero(t, spy.distinctTagsCalls)
		require.Zero(t, spy.distinctFieldValuesCalls)
		require.Zero(t, spy.fieldFillCalls)
		require.Zero(t, spy.dateRangeCalls)
		require.Zero(t, spy.pageNodesCalls)
		require.Equal(t, 2, spy.editCandidatesCalls)
	})
}

func TestIndexedPageFirstAstraReviewRegressions(t *testing.T) {
	ctx := context.Background()

	t.Run("exact DateTime grouping preserves rows across UTC and offset timestamps", func(t *testing.T) {
		files := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\ncreated-at: \"2026-05-01T00:30:00+02:00\"\n---\n# Offset Task\n",
			"tasks/t2.md": "---\nstatus: doing\ncreated-at: \"2026-04-30T23:00:00Z\"\n---\n# UTC Task\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-dt-group", Name: "Tasks By CreatedAt",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
				Group: &viewconfig.GroupSpec{Field: "createdAt"},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "createdAt"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.tasks-dt-group", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.tasks-dt-group", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Equal(t, 2, got.PageInfo.Returned)
		require.False(t, got.PageInfo.HasMore)
		require.Zero(t, spy.pageNodesCalls)
	})

	t.Run("unsorted view without predicates preserves TypeInstances title ordering via fallback", func(t *testing.T) {
		files := map[string]string{
			"tasks/a.md": "---\nstatus: doing\n---\n# Zulu\n",
			"tasks/b.md": "---\nstatus: doing\n---\n# Alpha\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-unsorted", Name: "Unsorted Tasks",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 1},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.tasks-unsorted", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.tasks-unsorted", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Equal(t, "Alpha", got.Rows[0].Title)
		require.Zero(t, spy.pageNodesCalls)
	})

	t.Run("mixed note and embedded interface falls back cleanly to preserve note capabilities and tags", func(t *testing.T) {
		mixedSchema := `
interface WorkItem {
  summary: String @field
}
type NoteWork implements WorkItem @node(paths: ["work/*.md"]) {
  summary: String @field
}
type HostDoc @node(paths: ["hosts/*.md"]) {
  items: [InlineWork!] @contains(shape: CHECKBOX_ITEM, marker: "#work-item")
}
type InlineWork implements Section & WorkItem @node(locator: EMBEDDED) {
  summary: String @field(sourceKind: INLINE)
}
`
		mixedFiles := map[string]string{
			"work/w1.md":  "---\nsummary: Note item\nextra_prop: hello\ntags:\n  - note-tag\n---\n# Note Work\n",
			"hosts/h1.md": "# Host\n- [ ] Embedded item #work-item summary:: Inline summary\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.mixed-work", Name: "Mixed Work",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "WorkItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "summary", Direction: "asc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "summary"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, mixedSchema, mixedFiles, authored)
		want, err := generalSvc.Execute(ctx, "custom.mixed-work", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.mixed-work", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
		require.Contains(t, capabilityByKey(got.Capabilities, "tags").Values, "note-tag")
		require.NotEmpty(t, capabilityByKey(got.Capabilities, "frontmatter.extra_prop").Key)
	})

	t.Run("slash and zoneless dates and equal-UTC-instant ties match general parser via fallback", func(t *testing.T) {
		files := map[string]string{
			"logs/l1.md": "---\nrecorded: \"2026/05/01 12:30\"\n---\n# Slash DateTime\n",
			"logs/l2.md": "---\nrecorded: \"2026-05-02T10:00:00Z\"\n---\n# ISO DateTime\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.logs-months", Name: "Logs By Month",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "LogEntry"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Sort:  []viewconfig.SortSpec{{Field: "recorded", Direction: "desc"}},
				Group: &viewconfig.GroupSpec{Field: "recorded", Bucket: viewconfig.GroupBucketMonth},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "recorded"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.logs-months", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.logs-months", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
	})

	t.Run("concurrent write generation drift during hydration falls back instead of returning mixed generations", func(t *testing.T) {
		files := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Task 1\n",
			"tasks/t2.md": "---\nstatus: planned\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Task 2\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-drift", Name: "Tasks Drift",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 2, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "status"}}}},
		}}
		root, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)

		// Mutate and republish t1 mid-hydration (after page-first snapshot commits).
		spy.onHydrateProperties = func() {
			writeSourceFixture(t, root, "tasks/t1.md", "---\nstatus: shipped\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Task 1 Shipped\n")
			vaultDef := obsidian.VaultDefinition{Name: "indexed-views", Path: root, Links: obsidian.LinkTypeBoth}
			_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, spy.Store)
			require.NoError(t, err)
		}
		got, err := fastSvc.Execute(ctx, "custom.tasks-drift", ExecuteRequest{})
		require.NoError(t, err)
		want, err := generalSvc.Execute(ctx, "custom.tasks-drift", ExecuteRequest{})
		require.NoError(t, err)
		// Because generation drifted during hydration, fastSvc must fall back and
		// return coherent post-mutation rows, stats, and capabilities (not mixed).
		assertExecuteParity(t, want, got)
		require.Equal(t, "Task 1 Shipped", got.Rows[0].Title)
		require.Equal(t, "shipped", got.Rows[0].Fields["status"])
	})

	t.Run("aliased multi-source fields fall back cleanly", func(t *testing.T) {
		aliasSchema := `
enum WorkStatus {
  doing @view(stage: "active")
  shipped @view(stage: "done")
}
type AliasTask @node(paths: ["tasks/*.md"]) {
  status: WorkStatus @field(sources: ["status", "old-status"])
  createdAt: DateTime @field(source: "created-at")
}
`
		files := map[string]string{
			"tasks/t1.md": "---\nold-status: doing\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Legacy Aliased\n",
			"tasks/t2.md": "---\nstatus: shipped\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Primary\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.alias-tasks", Name: "Alias Tasks",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "AliasTask"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "status"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, aliasSchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.alias-tasks", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.alias-tasks", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
	})

	t.Run("residual multi-key updatedAt + notePath sort preserves general tie-breaking via fallback", func(t *testing.T) {
		files := map[string]string{
			"tasks/a.md": "---\nstatus: doing\n---\n# Task A\n",
			"tasks/b.md": "---\nstatus: doing\n---\n# Task B\n",
		}
		// Force identical mtimes so secondary sort tie-breaking decides order.
		same := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixtureWithMtimes(t, indexedViewsParitySchema, files, map[string]time.Time{
			"tasks/a.md": same,
			"tasks/b.md": same,
		}, nil)

		req := ExecuteRequest{
			Variant: "table",
			Sort: []viewconfig.SortSpec{
				{Field: "updatedAt", Direction: "desc"},
				{Field: "notePath", Direction: "desc"},
			},
			Page:    PageRequest{Offset: 0, First: 10},
			PageSet: true,
		}
		want, err := generalSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
	})

	t.Run("declared scalar field holding nested JSON mapping still triggers fallback", func(t *testing.T) {
		files := map[string]string{
			"tasks/j1.md": "---\nstatus: doing\nsummary:\n  team: core\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Declared JSON\n",
		}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, nil)
		want, err := generalSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
		require.NotEmpty(t, capabilityByKey(got.Capabilities, "frontmatter.summary.team").Key)
	})

	t.Run("sourceFingerprint stays stable when pagination crosses page-first to fallback boundary", func(t *testing.T) {
		files := map[string]string{}
		for i := 1; i <= 25; i++ {
			files[fmt.Sprintf("tasks/t%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\nsummary: g-%02d\ncreated-at: 2026-05-01T00:%02d:00Z\n---\n# T%02d\n",
				i, i, i,
			)
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-fp-boundary", Name: "Tasks FP Boundary",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 5,
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
				Group: &viewconfig.GroupSpec{Field: "summary"},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "summary"}}}},
		}}
		_, spy, fastSvc, _ := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)

		// Small page intersects 5 buckets -> executes page-first.
		spy.reset()
		smallPage, err := fastSvc.Execute(ctx, "custom.tasks-fp-boundary", ExecuteRequest{Page: PageRequest{Offset: 0, First: 5}, PageSet: true})
		require.NoError(t, err)
		require.Positive(t, spy.pageNodesCalls)

		// Larger page intersects 25 buckets (> 16) -> falls back to general path.
		spy.reset()
		largePage, err := fastSvc.Execute(ctx, "custom.tasks-fp-boundary", ExecuteRequest{Page: PageRequest{Offset: 0, First: 25}, PageSet: true})
		require.NoError(t, err)
		require.Zero(t, spy.pageNodesCalls)

		require.Equal(t, smallPage.SourceFingerprint, largePage.SourceFingerprint)
	})

	t.Run("grouped residual done asc + notePath desc falls back to match Go sortRows tie order", func(t *testing.T) {
		files := map[string]string{
			"meetings/a.md": "---\nheld: 2026-05-01\n---\n# Meeting A\n- [ ] Item A #action-item ^act-a\n",
			"meetings/z.md": "---\nheld: 2026-05-02\n---\n# Meeting Z\n- [ ] Item Z #action-item ^act-z\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.action-notepath-desc", Name: "Actions NotePath Desc",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ActionItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "notePath", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "done"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.action-notepath-desc", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.action-notepath-desc", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
	})

	t.Run("grouped pushed string sort preserves empty string before omitted NULL inside empty bucket", func(t *testing.T) {
		files := map[string]string{
			"tasks/a.md": "---\nstatus: doing\n---\n# Omitted Bucket\n",
			"tasks/z.md": "---\nstatus: doing\nbucket: \"\"\n---\n# Empty String Bucket\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-empty-bucket-sort", Name: "Tasks Empty Bucket Sort",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 2,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "bucket", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.tasks-empty-bucket-sort", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.tasks-empty-bucket-sort", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Equal(t, "tasks/z.md", got.Rows[0].Path)
		require.Equal(t, "tasks/a.md", got.Rows[1].Path)
		require.Positive(t, spy.pageNodesCalls)
	})

	t.Run("off-page duplicate unanchored embedded items fall back and preserve view_source_hydration_failed", func(t *testing.T) {
		files := map[string]string{
			"meetings/m1.md": "---\nheld: 2026-05-01\n---\n# M1\n- [ ] Unique task #action-item due:: 2026-05-01 ^act-uniq\n",
			"meetings/m2.md": "---\nheld: 2026-05-02\n---\n# M2\n- [ ] Duplicate task #action-item due:: 2026-05-10\n- [ ] Duplicate task #action-item due:: 2026-05-10\n",
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.actions-offpage-dup", Name: "Actions Offpage Dup",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ActionItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "due", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "due"}}}},
		}}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)
		want, err := generalSvc.Execute(ctx, "custom.actions-offpage-dup", ExecuteRequest{})
		require.NoError(t, err)
		spy.reset()
		got, err := fastSvc.Execute(ctx, "custom.actions-offpage-dup", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, want, got)
		require.Zero(t, spy.pageNodesCalls)
		var codes []string
		for _, w := range got.Warnings {
			codes = append(codes, w.Code)
		}
		require.Contains(t, codes, "view_source_hydration_failed")
	})

	t.Run("declared title field and embedded ITEM_SUMMARY field fall back for exact fill counts and groups", func(t *testing.T) {
		titleSchema := `
type Doc @node(paths: ["docs/*.md"]) {
  title: String @field @display(importance: KEY)
  createdAt: DateTime @field(source: "created-at")
}
type Meeting @node(paths: ["meetings/*.md"]) {
  notes: [NoteItem!] @contains(shape: CHECKBOX_ITEM, marker: "#note-item")
}
type NoteItem implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  summary: String @field(sourceKind: ITEM_SUMMARY) @display(importance: KEY)
}
`
		files := map[string]string{
			"docs/d1.md":     "---\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Heading Only Title\n",
			"meetings/m1.md": "# M1\n- [ ] Check summary #note-item ^n1\n",
		}
		authored := []viewconfig.ViewDefinition{
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.docs-title", Name: "Docs Title",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Doc"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}}}},
			},
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.note-items-summary", Name: "Note Items Summary",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "NoteItem"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 10, Group: &viewconfig.GroupSpec{Field: "summary"}, Sort: []viewconfig.SortSpec{{Field: "summary", Direction: "asc"}}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "summary"}}}},
			},
		}
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixture(t, titleSchema, files, authored)
		for _, id := range []string{"custom.docs-title", "custom.note-items-summary"} {
			want, err := generalSvc.Execute(ctx, id, ExecuteRequest{})
			require.NoError(t, err)
			spy.reset()
			got, err := fastSvc.Execute(ctx, id, ExecuteRequest{})
			require.NoError(t, err)
			assertExecuteParity(t, want, got)
			require.Zero(t, spy.pageNodesCalls)
		}
	})

	t.Run("filtered collapsed interface preserves SourceFingerprint across page-first and fallback and distinguishes filters", func(t *testing.T) {
		files := map[string]string{}
		for i := 1; i <= 20; i++ {
			files[fmt.Sprintf("meetings/m%02d.md", i)] = fmt.Sprintf("---\nheld: 2026-05-%02d\n---\n# M%02d\n", i, i)
			files[fmt.Sprintf("workshops/w%02d.md", i)] = fmt.Sprintf("---\nheld: 2026-06-%02d\n---\n# W%02d\n", i, i)
		}
		authored := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.events-filtered-fp", Name: "Events Filtered FP",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "Event"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 5,
				Sort:  []viewconfig.SortSpec{{Field: "held", Direction: "asc"}},
				Group: &viewconfig.GroupSpec{Field: "held"},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "held"}}}},
		}}
		_, spy, fastSvc, _ := buildIndexedViewsFixture(t, indexedViewsParitySchema, files, authored)

		mayFilter := []viewconfig.FilterSpec{{Field: "held", Op: "gte", Value: "2026-05-01"}, {Field: "held", Op: "lt", Value: "2026-06-01"}}
		juneFilter := []viewconfig.FilterSpec{{Field: "held", Op: "gte", Value: "2026-06-01"}, {Field: "held", Op: "lt", Value: "2026-07-01"}}

		// May filter: 20 distinct held dates, small page (5) -> page-first, large page (20) -> fallback.
		spy.reset()
		maySmall, err := fastSvc.Execute(ctx, "custom.events-filtered-fp", ExecuteRequest{Filters: mayFilter, Page: PageRequest{Offset: 0, First: 5}, PageSet: true})
		require.NoError(t, err)
		require.Positive(t, spy.pageNodesCalls)

		spy.reset()
		mayLarge, err := fastSvc.Execute(ctx, "custom.events-filtered-fp", ExecuteRequest{Filters: mayFilter, Page: PageRequest{Offset: 0, First: 20}, PageSet: true})
		require.NoError(t, err)
		require.Zero(t, spy.pageNodesCalls)
		require.Equal(t, maySmall.SourceFingerprint, mayLarge.SourceFingerprint)

		// June filter has equal count (20) but different predicates -> distinct SourceFingerprint.
		juneLarge, err := fastSvc.Execute(ctx, "custom.events-filtered-fp", ExecuteRequest{Filters: juneFilter, Page: PageRequest{Offset: 0, First: 20}, PageSet: true})
		require.NoError(t, err)
		require.NotEqual(t, mayLarge.SourceFingerprint, juneLarge.SourceFingerprint)
	})

	t.Run("declared String facet with numeric YAML value and singular primary date with repeated list both fall back cleanly", func(t *testing.T) {
		strFacetSchema := `
type Ticket @node(paths: ["tickets/*.md"]) {
  priority: String @field @display(importance: KEY)
  due: Date @field @display(importance: KEY)
  createdAt: DateTime @field(source: "created-at")
}
`
		filesNum := map[string]string{
			"tickets/t1.md": "---\npriority: 1\ndue: 2026-05-01\ncreated-at: 2026-05-01T10:00:00Z\n---\n# T1\n",
			"tickets/t2.md": "---\npriority: high\ndue: 2026-05-02\ncreated-at: 2026-05-02T10:00:00Z\n---\n# T2\n",
		}
		_, spyNum, fastNum, genNum := buildIndexedViewsFixture(t, strFacetSchema, filesNum, nil)
		wantNum, err := genNum.Execute(ctx, viewconfig.GeneratedTypeID("Ticket"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spyNum.reset()
		gotNum, err := fastNum.Execute(ctx, viewconfig.GeneratedTypeID("Ticket"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantNum, gotNum)
		require.Zero(t, spyNum.pageNodesCalls)

		filesDupDate := map[string]string{
			"tickets/t1.md": "---\npriority: high\ndue:\n  - 2026-05-01\n  - 2026-06-01\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Dup Date\n",
		}
		_, spyDup, fastDup, genDup := buildIndexedViewsFixture(t, strFacetSchema, filesDupDate, nil)
		wantDup, err := genDup.Execute(ctx, viewconfig.GeneratedTypeID("Ticket"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spyDup.reset()
		gotDup, err := fastDup.Execute(ctx, viewconfig.GeneratedTypeID("Ticket"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantDup, gotDup)
		require.Zero(t, spyDup.pageNodesCalls)
	})

	t.Run("residual embedded path sort and grouped sortable + residual secondary sort both fall back", func(t *testing.T) {
		files := map[string]string{
			"meetings/m1.md": "---\nheld: 2026-05-01\n---\n# M1\n- [ ] Z item #action-item ^z\n- [ ] A item #action-item ^a\n",
			"tasks/a.md":     "---\nstatus: doing\n---\n# Omitted Bucket\n",
			"tasks/z.md":     "---\nstatus: doing\nbucket: \"\"\n---\n# Empty Bucket\n",
		}
		authored := []viewconfig.ViewDefinition{
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.actions-path-sort", Name: "Actions Path Sort",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ActionItem"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults: viewconfig.DefaultsSpec{
					First: 1,
					Group: &viewconfig.GroupSpec{Field: "done"},
					Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "path", Direction: "asc"}},
				},
				Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "path"}}}},
			},
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.tasks-bucket-updated", Name: "Tasks Bucket UpdatedAt",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults: viewconfig.DefaultsSpec{
					First: 2,
					Group: &viewconfig.GroupSpec{Field: "bucket"},
					Sort:  []viewconfig.SortSpec{{Field: "bucket", Direction: "asc"}, {Field: "updatedAt", Direction: "desc"}},
				},
				Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
			},
		}
		// Make omitted-bucket tasks/a.md strictly newer than empty-string tasks/z.md.
		older := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
		newer := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
		_, spy, fastSvc, generalSvc := buildIndexedViewsFixtureWithMtimes(t, indexedViewsParitySchema, files, map[string]time.Time{
			"tasks/z.md": older,
			"tasks/a.md": newer,
		}, authored)

		for _, id := range []string{"custom.actions-path-sort", "custom.tasks-bucket-updated"} {
			want, err := generalSvc.Execute(ctx, id, ExecuteRequest{})
			require.NoError(t, err)
			spy.reset()
			got, err := fastSvc.Execute(ctx, id, ExecuteRequest{})
			require.NoError(t, err)
			assertExecuteParity(t, want, got)
			require.Zero(t, spy.pageNodesCalls)
		}
	})

	t.Run("JSON inside frontmatter list, repeated/empty-element lifecycle lists, camelCase frontmatter, and section summaries fall back independently", func(t *testing.T) {
		// 1. Nested JSON object inside an undeclared frontmatter list (is_list = 1)
		// independently proves JSON-list detection forces fallback (not singular-list guard).
		listJSONFiles := map[string]string{
			"tasks/jlist.md": "---\nstatus: doing\nextra_items:\n  - name: Alpha\ncreated-at: 2026-05-01T10:00:00Z\n---\n# List JSON\n",
		}
		_, spy1, fast1, gen1 := buildIndexedViewsFixture(t, indexedViewsParitySchema, listJSONFiles, nil)
		want1, err := gen1.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spy1.reset()
		got1, err := fast1.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, want1, got1)
		require.Zero(t, spy1.pageNodesCalls)

		// 2. Repeated identical lifecycle values AND list with empty string element ([doing, ""]) each trigger fallback.
		stale := time.Now().Add(-45 * 24 * time.Hour).Truncate(time.Second)
		for _, tc := range []struct {
			name string
			body string
		}{
			{"identical repeated", "---\nstatus:\n  - doing\n  - doing\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Dup Status\n"},
			{"empty list element", "---\nstatus:\n  - doing\n  - \"\"\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Empty Elem Status\n"},
		} {
			_, spyDup, fastDup, genDup := buildIndexedViewsFixtureWithMtimes(t, indexedViewsParitySchema, map[string]string{"tasks/dupst.md": tc.body}, map[string]time.Time{"tasks/dupst.md": stale}, nil)
			wantDup, err := genDup.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
			require.NoError(t, err)
			spyDup.reset()
			gotDup, err := fastDup.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
			require.NoError(t, err)
			assertExecuteParity(t, wantDup, gotDup)
			require.Zero(t, spyDup.pageNodesCalls, tc.name)
		}

		// 3. propertyCase: CAMEL frontmatter field falls back cleanly.
		camelSchema := `
enum RelStatus {
  draft @view(stage: "open")
  live @view(stage: "done")
}
type Release @node(paths: ["releases/*.md"], propertyCase: CAMEL) {
  releaseStatus: RelStatus @field @display(importance: KEY)
}
`
		camelFiles := map[string]string{
			"releases/r1.md": "---\nreleaseStatus: draft\n---\n# R1\n",
		}
		_, spyCamel, fastCamel, genCamel := buildIndexedViewsFixture(t, camelSchema, camelFiles, nil)
		wantCamel, err := genCamel.Execute(ctx, viewconfig.GeneratedTypeID("Release"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spyCamel.reset()
		gotCamel, err := fastCamel.Execute(ctx, viewconfig.GeneratedTypeID("Release"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantCamel, gotCamel)
		require.Zero(t, spyCamel.pageNodesCalls)

		// 4. Section summary (@display(role: SUMMARY)) on a non-KEY field falls back so inline.<summary> stays present.
		secSchema := `
type Brief @node(paths: ["briefs/*.md"]) {
  abstractText: Section @contains(level: H2, heading: "Abstract") @display(role: SUMMARY, importance: DETAIL)
}
`
		secFiles := map[string]string{
			"briefs/b1.md": "# B1\n\n## Abstract\nShort summary text.\n",
		}
		_, spySec, fastSec, genSec := buildIndexedViewsFixture(t, secSchema, secFiles, nil)
		wantSec, err := genSec.Execute(ctx, viewconfig.GeneratedTypeID("Brief"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spySec.reset()
		gotSec, err := fastSec.Execute(ctx, viewconfig.GeneratedTypeID("Brief"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantSec, gotSec)
		require.Zero(t, spySec.pageNodesCalls)
		require.NotEmpty(t, capabilityByKey(gotSec.Capabilities, "inline.abstracttext").Key)
	})

	t.Run("non-checkbox boolean group sort, wrong-case group key, partial interface facet, and camelCase link picker all match general", func(t *testing.T) {
		// 1. Non-checkbox Boolean group sort (`flag asc, due asc`) with "TRUE" vs "true".
		boolSchema := `
type FlagItem @node(paths: ["flags/*.md"]) {
  flag: Boolean @field
  due: Date @field
}
`
		boolFiles := map[string]string{
			"flags/f1.md": "---\nflag: \"true\"\ndue: 2026-05-01\n---\n# Lower True\n",
			"flags/f2.md": "---\nflag: \"TRUE\"\ndue: 2026-05-02\n---\n# Upper TRUE\n",
		}
		boolViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.flags-bool", Name: "Flags Bool",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "FlagItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "flag"},
				Sort:  []viewconfig.SortSpec{{Field: "flag", Direction: "asc"}, {Field: "due", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "flag"}, {Field: "due"}}}},
		}}
		_, spyBool, fastBool, genBool := buildIndexedViewsFixture(t, boolSchema, boolFiles, boolViews)
		wantBool, err := genBool.Execute(ctx, "custom.flags-bool", ExecuteRequest{})
		require.NoError(t, err)
		spyBool.reset()
		gotBool, err := fastBool.Execute(ctx, "custom.flags-bool", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantBool, gotBool)
		require.Zero(t, spyBool.pageNodesCalls)

		// 2. Wrong-case Group.Field ("STATUS") falls back to match general exact key lookup.
		caseFiles := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\ncreated-at: 2026-05-01T10:00:00Z\n---\n# T1\n",
		}
		_, spyCase, fastCase, genCase := buildIndexedViewsFixture(t, indexedViewsParitySchema, caseFiles, nil)
		caseReq := ExecuteRequest{
			Variant: "table",
			Group:   &viewconfig.GroupSpec{Field: "STATUS"},
			Sort:    []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
		}
		wantCase, err := genCase.Execute(ctx, viewconfig.GeneratedTypeID("Task"), caseReq)
		require.NoError(t, err)
		spyCase.reset()
		gotCase, err := fastCase.Execute(ctx, viewconfig.GeneratedTypeID("Task"), caseReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantCase, gotCase)
		require.Zero(t, spyCase.pageNodesCalls)

		// 3. Partial interface facet (Meeting declares category; Workshop has undeclared category: training).
		partSchema := `
interface Session {
  held: Date @field @display(importance: KEY)
}
type Meeting implements Session @node(paths: ["meetings/*.md"]) {
  held: Date @field @display(importance: KEY)
  category: String @field
}
type Workshop implements Session @node(paths: ["workshops/*.md"]) {
  held: Date @field @display(importance: KEY)
}
`
		partFiles := map[string]string{
			"meetings/m1.md":  "---\nheld: 2026-05-01\ncategory: standup\n---\n# M1\n",
			"workshops/w1.md": "---\nheld: 2026-05-02\ncategory: training\n---\n# W1\n",
		}
		_, spyPart, fastPart, genPart := buildIndexedViewsFixture(t, partSchema, partFiles, nil)
		wantPart, err := genPart.Execute(ctx, viewconfig.GeneratedInterfaceID("Session"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spyPart.reset()
		gotPart, err := fastPart.Execute(ctx, viewconfig.GeneratedInterfaceID("Session"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantPart, gotPart)
		require.Zero(t, spyPart.pageNodesCalls)
		require.Equal(t, []any{"standup"}, capabilityByKey(gotPart.Capabilities, "category").Values)

		// 4. Target Person with propertyCase: CAMEL displayName skips fast link-picker so candidate label matches general.
		camelLinkSchema := `
type Person @node(paths: ["people/*.md"], propertyCase: CAMEL) {
  displayName: String @field
}
type Work @node(paths: ["work/*.md"]) {
  owner: Person @link
  createdAt: DateTime @field(source: "created-at")
}
`
		camelLinkFiles := map[string]string{
			"people/alice.md": "---\ndisplayName: Alice Display\n---\n# Alice Heading\n",
			"work/w1.md":      "---\nowner: \"[[people/alice]]\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# W1\n",
		}
		_, spyCL, fastCL, genCL := buildIndexedViewsFixture(t, camelLinkSchema, camelLinkFiles, nil)
		wantCL, err := genCL.Execute(ctx, viewconfig.GeneratedTypeID("Work"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spyCL.reset()
		gotCL, err := fastCL.Execute(ctx, viewconfig.GeneratedTypeID("Work"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantCL, gotCL)
		require.Zero(t, spyCL.editCandidatesCalls)
	})

	t.Run("non-checkbox boolean grouping, wrong-case residual sort, identifier grouping, embedded camelCase inline, and malformed link-picker list all match general", func(t *testing.T) {
		// 1. Non-checkbox Boolean grouping (`group: flag, sort: due asc`) with "TRUE" vs "false".
		boolSchema := `
type FlagItem @node(paths: ["flags/*.md"]) {
  flag: Boolean @field
  due: Date @field
}
`
		boolFiles := map[string]string{
			"flags/f1.md": "---\nflag: \"TRUE\"\ndue: 2026-05-02\n---\n# Upper TRUE\n",
			"flags/f2.md": "---\nflag: \"false\"\ndue: 2026-05-01\n---\n# Lower false\n",
		}
		boolViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.flags-group", Name: "Flags Group",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "FlagItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 2,
				Group: &viewconfig.GroupSpec{Field: "flag"},
				Sort:  []viewconfig.SortSpec{{Field: "due", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "flag"}, {Field: "due"}}}},
		}}
		_, spyBool, fastBool, genBool := buildIndexedViewsFixture(t, boolSchema, boolFiles, boolViews)
		wantBool, err := genBool.Execute(ctx, "custom.flags-group", ExecuteRequest{})
		require.NoError(t, err)
		spyBool.reset()
		gotBool, err := fastBool.Execute(ctx, "custom.flags-group", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantBool, gotBool)
		require.Zero(t, spyBool.pageNodesCalls)

		// 2. Checkbox sort elision with wrong-case secondary key (`done asc, DUE asc`).
		actFiles := map[string]string{
			"meetings/a.md": "---\nheld: 2026-05-01\n---\n# A\n- [ ] Later due #action-item due:: 2026-05-10 ^a1\n",
			"meetings/b.md": "---\nheld: 2026-05-02\n---\n# B\n- [ ] Earlier due #action-item due:: 2026-05-01 ^b1\n",
		}
		actViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.actions-wrong-case-sort", Name: "Actions Wrong Case Sort",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ActionItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "DUE", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "due"}}}},
		}}
		_, spyAct, fastAct, genAct := buildIndexedViewsFixture(t, indexedViewsParitySchema, actFiles, actViews)
		wantAct, err := genAct.Execute(ctx, "custom.actions-wrong-case-sort", ExecuteRequest{})
		require.NoError(t, err)
		spyAct.reset()
		gotAct, err := fastAct.Execute(ctx, "custom.actions-wrong-case-sort", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantAct, gotAct)
		require.Zero(t, spyAct.pageNodesCalls)

		// 3. Identifier grouping preserves authored caret ("^ABC-1").
		idSchema := `
type SpecDoc @node(paths: ["specs/*.md"]) {
  id: String! @field @identifier
  createdAt: DateTime @field(source: "created-at")
}
`
		idFiles := map[string]string{
			"specs/s1.md": "---\nid: \"^ABC-1\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# S1\n",
		}
		idViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.specs-by-id", Name: "Specs By ID",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "SpecDoc"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "id"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "id"}}}},
		}}
		_, spyID, fastID, genID := buildIndexedViewsFixture(t, idSchema, idFiles, idViews)
		wantID, err := genID.Execute(ctx, "custom.specs-by-id", ExecuteRequest{})
		require.NoError(t, err)
		spyID.reset()
		gotID, err := fastID.Execute(ctx, "custom.specs-by-id", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantID, gotID)
		require.Zero(t, spyID.pageNodesCalls)
		require.Equal(t, "^ABC-1", gotID.Groups[0].Value)

		// 4. Embedded camelCase inline field (`workStatus`) falls back so `inline.workStatus` has no fabricated facet.
		embCamelSchema := `
enum ItemState {
  open @view(stage: "open")
  closed @view(stage: "done")
}
type Host @node(paths: ["hosts/*.md"]) {
  items: [WorkItem!] @contains(shape: CHECKBOX_ITEM, marker: "#work")
}
type WorkItem implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  workStatus: ItemState @field(sourceKind: INLINE)
}
`
		embCamelFiles := map[string]string{
			"hosts/h1.md": "# H1\n- [ ] Task #work workStatus:: open ^w1\n",
		}
		embCamelViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.emb-camel", Name: "Emb Camel",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "WorkItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "workStatus", Direction: "asc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "workStatus"}}}},
		}}
		_, spyEC, fastEC, genEC := buildIndexedViewsFixture(t, embCamelSchema, embCamelFiles, embCamelViews)
		wantEC, err := genEC.Execute(ctx, "custom.emb-camel", ExecuteRequest{})
		require.NoError(t, err)
		spyEC.reset()
		gotEC, err := fastEC.Execute(ctx, "custom.emb-camel", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantEC, gotEC)
		require.Zero(t, spyEC.pageNodesCalls)
		require.Empty(t, capabilityByKey(gotEC.Capabilities, "inline.workStatus").Values)

		// 5. Malformed list on target Person.name (`[Alice, Smith]`) makes OntologyViewEditCandidates return usable=false.
		listPersonFiles := map[string]string{
			"people/alice.md": "---\nname:\n  - Alice\n  - Smith\n---\n# Alice\n",
			"tasks/t1.md":     "---\nstatus: doing\nowner: \"[[people/alice]]\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# T1\n",
		}
		_, spyLP, fastLP, genLP := buildIndexedViewsFixture(t, indexedViewsParitySchema, listPersonFiles, nil)
		wantLP, err := genLP.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		spyLP.reset()
		gotLP, err := fastLP.Execute(ctx, viewconfig.GeneratedTypeID("Task"), ExecuteRequest{Variant: "table"})
		require.NoError(t, err)
		assertExecuteParity(t, wantLP, gotLP)
		ownerCap := capabilityByKey(gotLP.Capabilities, "owner")
		require.NotNil(t, ownerCap.Edit)
		require.Len(t, ownerCap.Edit.Candidates, 1)
		require.Equal(t, "[Alice Smith]", ownerCap.Edit.Candidates[0].Label)
	})

	t.Run("note-root inline, float/date-only grouping, bounded fingerprints, malformed identifier fill, padded sort keys, and dotted facets all match general", func(t *testing.T) {
		// 1. Note-root FieldSourceInline with multi-line paragraph falls back ("Alpha continued").
		inlineNoteSchema := `
type NoteInline @node(paths: ["notes/*.md"]) {
  bucket: String @field(sourceKind: INLINE)
}
`
		inlineNoteFiles := map[string]string{
			"notes/n1.md": "# N1\nbucket:: Alpha\ncontinued\n",
		}
		inlineNoteViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.note-inline-group", Name: "Note Inline Group",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "NoteInline"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "bucket", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spyIN, fastIN, genIN := buildIndexedViewsFixture(t, inlineNoteSchema, inlineNoteFiles, inlineNoteViews)
		wantIN, err := genIN.Execute(ctx, "custom.note-inline-group", ExecuteRequest{})
		require.NoError(t, err)
		spyIN.reset()
		gotIN, err := fastIN.Execute(ctx, "custom.note-inline-group", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantIN, gotIN)
		require.Zero(t, spyIN.pageNodesCalls)
		require.Equal(t, "Alpha continued", gotIN.Groups[0].Value)

		// 2. Exact Float grouping (0.0000001 -> 1e-07), unquoted DateTime date-only,
		// and exact String grouping with YAML float all fall back cleanly.
		scalarSchema := `
type Metric @node(paths: ["metrics/*.md"]) {
  ratio: Float @field
  tag: String @field
  recorded: DateTime @field
}
`
		scalarFiles := map[string]string{
			"metrics/m1.md": "---\nratio: 0.0000001\ntag: 0.0000001\nrecorded: 2026-05-01\n---\n# M1\n",
		}
		scalarViews := []viewconfig.ViewDefinition{
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.metric-float", Name: "Metric Float",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Metric"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 10, Group: &viewconfig.GroupSpec{Field: "ratio"}, Sort: []viewconfig.SortSpec{{Field: "ratio", Direction: "asc"}}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "ratio"}}}},
			},
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.metric-str-float", Name: "Metric Str Float",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Metric"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 10, Group: &viewconfig.GroupSpec{Field: "tag"}, Sort: []viewconfig.SortSpec{{Field: "tag", Direction: "asc"}}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "tag"}}}},
			},
			{
				APIVersion: viewconfig.APIVersion, ID: "custom.metric-dt-dateonly", Name: "Metric DT DateOnly",
				SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Metric"},
				Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
				Defaults:   viewconfig.DefaultsSpec{First: 10, Group: &viewconfig.GroupSpec{Field: "recorded"}, Sort: []viewconfig.SortSpec{{Field: "recorded", Direction: "asc"}}},
				Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "recorded"}}}},
			},
		}
		_, spySc, fastSc, genSc := buildIndexedViewsFixture(t, scalarSchema, scalarFiles, scalarViews)
		for _, id := range []string{"custom.metric-float", "custom.metric-str-float", "custom.metric-dt-dateonly"} {
			wantSc, err := genSc.Execute(ctx, id, ExecuteRequest{})
			require.NoError(t, err)
			spySc.reset()
			gotSc, err := fastSc.Execute(ctx, id, ExecuteRequest{})
			require.NoError(t, err)
			assertExecuteParity(t, wantSc, gotSc)
			require.Zero(t, spySc.pageNodesCalls, id)
		}

		// 3. Bounded fallback sources (MaxRows: 1) with opposite sorts retain row-based
		// SourceFingerprints on both single-type and interface sources.
		capFiles := map[string]string{
			"tasks/t1.md":     "---\nstatus: doing\ndue: 2026-05-01\n---\n# Early\n",
			"tasks/t2.md":     "---\nstatus: doing\ndue: 2026-06-01\n---\n# Late\n",
			"meetings/m1.md":  "---\nheld: 2026-05-01\n---\n# Early Meeting\n",
			"workshops/w1.md": "---\nheld: 2026-06-01\n---\n# Late Workshop\n",
		}
		_, _, fastCap, genCap := buildIndexedViewsFixture(t, indexedViewsParitySchema, capFiles, nil)
		taskAscReq := ExecuteRequest{Variant: "table", Source: SourceRequest{MaxRows: 1}, Sort: []viewconfig.SortSpec{{Field: "due", Direction: "asc"}}}
		taskDescReq := ExecuteRequest{Variant: "table", Source: SourceRequest{MaxRows: 1}, Sort: []viewconfig.SortSpec{{Field: "due", Direction: "desc"}}}
		tAsc, err := fastCap.Execute(ctx, viewconfig.GeneratedTypeID("Task"), taskAscReq)
		require.NoError(t, err)
		tDesc, err := fastCap.Execute(ctx, viewconfig.GeneratedTypeID("Task"), taskDescReq)
		require.NoError(t, err)
		require.NotEqual(t, tAsc.SourceFingerprint, tDesc.SourceFingerprint)
		wTAsc, err := genCap.Execute(ctx, viewconfig.GeneratedTypeID("Task"), taskAscReq)
		require.NoError(t, err)
		assertExecuteParity(t, wTAsc, tAsc)

		evAscReq := ExecuteRequest{Variant: "table", Source: SourceRequest{MaxRows: 1}, Sort: []viewconfig.SortSpec{{Field: "held", Direction: "asc"}}}
		evDescReq := ExecuteRequest{Variant: "table", Source: SourceRequest{MaxRows: 1}, Sort: []viewconfig.SortSpec{{Field: "held", Direction: "desc"}}}
		eAsc, err := fastCap.Execute(ctx, viewconfig.GeneratedInterfaceID("Event"), evAscReq)
		require.NoError(t, err)
		eDesc, err := fastCap.Execute(ctx, viewconfig.GeneratedInterfaceID("Event"), evDescReq)
		require.NoError(t, err)
		require.NotEqual(t, eAsc.SourceFingerprint, eDesc.SourceFingerprint)
		wEAsc, err := genCap.Execute(ctx, viewconfig.GeneratedInterfaceID("Event"), evAscReq)
		require.NoError(t, err)
		assertExecuteParity(t, wEAsc, eAsc)

		// 4. Malformed identifier `id: "^"` counts as filled=1 in stats.Fields on page-first path.
		idSchema := `
type SpecDoc @node(paths: ["specs/*.md"]) {
  id: String! @field @identifier
  createdAt: DateTime @field(source: "created-at")
}
`
		idFiles := map[string]string{
			"specs/s1.md": "---\nid: \"^\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Caret Only\n",
		}
		_, spyID, fastID, genID := buildIndexedViewsFixture(t, idSchema, idFiles, nil)
		idReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}}
		wantID, err := genID.Execute(ctx, viewconfig.GeneratedTypeID("SpecDoc"), idReq)
		require.NoError(t, err)
		spyID.reset()
		gotID, err := fastID.Execute(ctx, viewconfig.GeneratedTypeID("SpecDoc"), idReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantID, gotID)
		require.Positive(t, spyID.pageNodesCalls)
		var idFilled int
		for _, f := range gotID.Stats.Fields {
			if f.Field == "id" {
				idFilled = f.Filled
			}
		}
		require.Equal(t, 1, idFilled)

		// 5. Whitespace-padded runtime sort keys (`" due "` and `" updatedAt "`) fall back cleanly.
		padFiles := map[string]string{
			"meetings/a.md": "---\nheld: 2026-05-01\n---\n# A\n- [ ] Later due #action-item due:: 2026-05-10 ^a1\n",
			"meetings/b.md": "---\nheld: 2026-05-02\n---\n# B\n- [ ] Earlier due #action-item due:: 2026-05-01 ^b1\n",
			"tasks/a.md":    "---\nstatus: doing\n---\n# A\n",
			"tasks/b.md":    "---\nstatus: doing\n---\n# B\n",
		}
		_, spyPad, fastPad, genPad := buildIndexedViewsFixtureWithMtimes(t, indexedViewsParitySchema, padFiles, map[string]time.Time{
			"tasks/a.md": time.Now().Add(-2 * time.Hour).Truncate(time.Second),
			"tasks/b.md": time.Now().Add(-1 * time.Hour).Truncate(time.Second),
		}, nil)

		padActReq := ExecuteRequest{
			Variant: "table",
			Group:   &viewconfig.GroupSpec{Field: "done"},
			Sort:    []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: " due ", Direction: "asc"}},
			Page:    PageRequest{First: 1},
			PageSet: true,
		}
		wantPadAct, err := genPad.Execute(ctx, viewconfig.GeneratedTypeID("ActionItem"), padActReq)
		require.NoError(t, err)
		spyPad.reset()
		gotPadAct, err := fastPad.Execute(ctx, viewconfig.GeneratedTypeID("ActionItem"), padActReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantPadAct, gotPadAct)
		require.Zero(t, spyPad.pageNodesCalls)

		padTaskReq := ExecuteRequest{
			Variant: "table",
			Sort:    []viewconfig.SortSpec{{Field: " updatedAt ", Direction: "desc"}},
			Page:    PageRequest{First: 1},
			PageSet: true,
		}
		wantPadTask, err := genPad.Execute(ctx, viewconfig.GeneratedTypeID("Task"), padTaskReq)
		require.NoError(t, err)
		spyPad.reset()
		gotPadTask, err := fastPad.Execute(ctx, viewconfig.GeneratedTypeID("Task"), padTaskReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantPadTask, gotPadTask)
		require.Zero(t, spyPad.pageNodesCalls)

		// 6. Literal dotted undeclared YAML property (`work.status: open`) exposes no fabricated facet,
		// and declared dotted frontmatter source falls back cleanly.
		dotFiles := map[string]string{
			"tasks/d1.md": "---\nstatus: doing\nwork.status: open\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Dotted\n",
		}
		_, spyDot, fastDot, genDot := buildIndexedViewsFixture(t, indexedViewsParitySchema, dotFiles, nil)
		dotReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}}
		wantDot, err := genDot.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dotReq)
		require.NoError(t, err)
		spyDot.reset()
		gotDot, err := fastDot.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dotReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDot, gotDot)
		require.Positive(t, spyDot.pageNodesCalls)
		require.Empty(t, capabilityByKey(gotDot.Capabilities, "frontmatter.work.status").Values)
	})

	t.Run("interface reverse bindings, clean enum source bindings, link-filter alias transfer witness, and duplicate interface constraints all match general", func(t *testing.T) {
		// 1. Interface with differing concrete @reverse bindings falls back so stats.Fields matches displayed counts.
		revIfaceSchema := `
interface Container {
  tasks: [TaskItem!] @reverse(field: "project") @display(importance: KEY)
}
type FolderA implements Container @node(paths: ["a/*.md"]) {
  tasks: [TaskItem!] @reverse(field: "project") @display(importance: KEY)
}
type FolderB implements Container @node(paths: ["b/*.md"]) {
  tasks: [TaskItem!] @reverse(field: "owner") @display(importance: KEY)
}
type TaskItem @node(paths: ["tasks/*.md"]) {
  project: FolderA @link
  owner: FolderB @link
}
`
		revIfaceFiles := map[string]string{
			"a/a1.md":     "# A1\n",
			"b/b1.md":     "# B1\n",
			"tasks/t1.md": "---\nowner: \"[[b/b1]]\"\n---\n# T1\n",
		}
		_, spyRev, fastRev, genRev := buildIndexedViewsFixture(t, revIfaceSchema, revIfaceFiles, nil)
		revReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "updatedAt", Direction: "desc"}}}
		wantRev, err := genRev.Execute(ctx, viewconfig.GeneratedInterfaceID("Container"), revReq)
		require.NoError(t, err)
		spyRev.reset()
		gotRev, err := fastRev.Execute(ctx, viewconfig.GeneratedInterfaceID("Container"), revReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantRev, gotRev)
		require.Zero(t, spyRev.pageNodesCalls)

		// 2. Clean interface enum with different raw frontmatter source keys falls back so facets don't cross-leak.
		enumIfaceSchema := `
enum State {
  open @view(stage: "open")
  done @view(stage: "done")
}
interface Tracked {
  status: State @field @display(importance: KEY)
}
type AlphaItem implements Tracked @node(paths: ["alpha/*.md"]) {
  status: State @field(source: "status") @display(importance: KEY)
}
type BetaItem implements Tracked @node(paths: ["beta/*.md"]) {
  status: State @field(source: "work-status") @display(importance: KEY)
}
`
		enumIfaceFiles := map[string]string{
			"alpha/a1.md": "---\nstatus: open\n---\n# A1\n",
			"beta/b1.md":  "---\nwork-status: done\n---\n# B1\n",
		}
		enumIfaceViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tracked-by-path", Name: "Tracked By Path",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "Tracked"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "path", Direction: "asc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "status"}}}},
		}}
		_, spyEnum, fastEnum, genEnum := buildIndexedViewsFixture(t, enumIfaceSchema, enumIfaceFiles, enumIfaceViews)
		wantEnum, err := genEnum.Execute(ctx, "custom.tracked-by-path", ExecuteRequest{})
		require.NoError(t, err)
		spyEnum.reset()
		gotEnum, err := fastEnum.Execute(ctx, "custom.tracked-by-path", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantEnum, gotEnum)
		require.Zero(t, spyEnum.pageNodesCalls)
		require.Equal(t, []any{"open"}, capabilityByKey(gotEnum.Capabilities, "frontmatter.status").Values)
		require.Equal(t, []any{"done"}, capabilityByKey(gotEnum.Capabilities, "frontmatter.work-status").Values)

		// 3. Concurrent alias transfer between link-filter resolution and snapshot acquisition
		// triggers fallback via the pre-plan snapshot witness so rows and generation never diverge.
		aliasFiles := map[string]string{
			"people/alice.md": "---\nname: Alice\naliases: [Lead]\n---\n# Alice\n",
			"people/bob.md":   "---\nname: Bob\n---\n# Bob\n",
			"tasks/t1.md":     "---\nstatus: doing\nowner: \"[[people/alice]]\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Alice Task\n",
			"tasks/t2.md":     "---\nstatus: doing\nowner: \"[[people/bob]]\"\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Bob Task\n",
		}
		rootAlias, spyAlias, fastAlias, genAlias := buildIndexedViewsFixture(t, indexedViewsParitySchema, aliasFiles, nil)
		// Call 1 of WithOntologyViewRead is prePlanMeta; call 2 is the page-first transaction.
		// Transfer the "Lead" alias from Alice to Bob right before call 2 starts.
		spyAlias.reset()
		spyAlias.onViewRead = func(callIdx int) {
			if callIdx != 2 {
				return
			}
			spyAlias.onViewRead = nil
			writeSourceFixture(t, rootAlias, "people/alice.md", "---\nname: Alice\n---\n# Alice\n")
			writeSourceFixture(t, rootAlias, "people/bob.md", "---\nname: Bob\naliases: [Lead]\n---\n# Bob\n")
			vaultDef := obsidian.VaultDefinition{Name: "indexed-views", Path: rootAlias, Links: obsidian.LinkTypeBoth}
			_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, spyAlias.Store)
			require.NoError(t, err)
		}
		aliasReq := ExecuteRequest{
			Variant: "table",
			Filters: []viewconfig.FilterSpec{{Field: "owner", Op: "eq", Value: "Lead"}},
			Sort:    []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
		}
		gotAlias, err := fastAlias.Execute(ctx, viewconfig.GeneratedTypeID("Task"), aliasReq)
		require.NoError(t, err)
		wantAlias, err := genAlias.Execute(ctx, viewconfig.GeneratedTypeID("Task"), aliasReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantAlias, gotAlias)
		require.Zero(t, spyAlias.pageNodesCalls)
		require.Len(t, gotAlias.Rows, 1)
		require.Equal(t, "Bob Task", gotAlias.Rows[0].Title)

		// 4. Duplicate interface filter constraints deduplicate PushedConstraints and Plan.Pushed.
		dupIfaceFiles := map[string]string{
			"meetings/m1.md":  "---\nheld: 2026-05-10\n---\n# M1\n",
			"workshops/w1.md": "---\nheld: 2026-05-20\n---\n# W1\n",
		}
		dupIfaceViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.events-dup-filter", Name: "Events Dup Filter",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "Event"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First:   10,
				Filters: []viewconfig.FilterSpec{{Field: "held", Op: "gte", Value: "2026-05-01"}},
				Sort:    []viewconfig.SortSpec{{Field: "held", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "held"}}}},
		}}
		_, spyDupIface, fastDupIface, genDupIface := buildIndexedViewsFixture(t, indexedViewsParitySchema, dupIfaceFiles, dupIfaceViews)
		dupReq := ExecuteRequest{Filters: []viewconfig.FilterSpec{
			{Field: "held", Op: "gte", Value: "2026-05-01"},
			{Field: "held", Op: "gte", Value: "2026-05-01"},
		}}
		wantDupIface, err := genDupIface.Execute(ctx, "custom.events-dup-filter", dupReq)
		require.NoError(t, err)
		spyDupIface.reset()
		gotDupIface, err := fastDupIface.Execute(ctx, "custom.events-dup-filter", dupReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDupIface, gotDupIface)
		require.Positive(t, spyDupIface.pageNodesCalls)
		require.Len(t, gotDupIface.State.Filters, 2)
		require.Len(t, gotDupIface.PushedConstraints.Filters, 1)
		require.Len(t, gotDupIface.Plan.Pushed.Filters, 1)
	})

	t.Run("interface month/date binding divergence, zero-mtime catalog timestamp, and case-distinct high-cardinality bailout all match general", func(t *testing.T) {
		// 1. Interface month groups and primary date stats with differing implementor source keys
		// fall back so undeclared raw properties picked up via merged SourceKeys stay aligned.
		monthIfaceSchema := `
interface ScheduleItem {
  held: Date @field @display(importance: KEY)
}
type AlphaSchedule implements ScheduleItem @node(paths: ["alpha/*.md"]) {
  held: Date @field(source: "held") @display(importance: KEY)
}
type BetaSchedule implements ScheduleItem @node(paths: ["beta/*.md"]) {
  held: Date @field(source: "held-on") @display(importance: KEY)
}
`
		monthIfaceFiles := map[string]string{
			"alpha/a1.md": "---\nheld: 2026-05-10\n---\n# Alpha 1\n",
			"beta/b1.md":  "---\nheld: 2026-05-15\n---\n# Beta With Raw Held\n",
		}
		monthIfaceViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.schedule-months", Name: "Schedule By Month",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "ScheduleItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "held", Bucket: viewconfig.GroupBucketMonth},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "held"}}}},
		}}
		_, spyMI, fastMI, genMI := buildIndexedViewsFixture(t, monthIfaceSchema, monthIfaceFiles, monthIfaceViews)
		wantMI, err := genMI.Execute(ctx, "custom.schedule-months", ExecuteRequest{})
		require.NoError(t, err)
		spyMI.reset()
		gotMI, err := fastMI.Execute(ctx, "custom.schedule-months", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantMI, gotMI)
		require.Zero(t, spyMI.pageNodesCalls)
		require.Equal(t, 2, gotMI.Stats.Dates.Months[0].Count)

		// 2. Zero-mtime (epoch-dated) note preserves catalog UpdatedAt under pushed sort
		// and filtered updatedAt pagination, matching general TypeInstances + enrichRowFromRecord.
		zeroFiles := map[string]string{
			"tasks/z1.md": "---\nstatus: doing\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Epoch Task\n",
			"tasks/z2.md": "---\nstatus: doing\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Recent Task\n",
		}
		recent := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
		_, spyZero, fastZero, genZero := buildIndexedViewsFixtureWithMtimes(t, indexedViewsParitySchema, zeroFiles, map[string]time.Time{
			"tasks/z1.md": time.Unix(0, 0),
			"tasks/z2.md": recent,
		}, nil)
		for _, tc := range []struct {
			name string
			req  ExecuteRequest
		}{
			{"pushed sort", ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}}},
			{"filtered updatedAt desc", ExecuteRequest{
				Variant: "table",
				Filters: []viewconfig.FilterSpec{{Field: "status", Op: "eq", Value: "doing"}},
				Sort:    []viewconfig.SortSpec{{Field: "updatedAt", Direction: "desc"}},
				Page:    PageRequest{First: 1},
				PageSet: true,
			}},
		} {
			wantZ, err := genZero.Execute(ctx, viewconfig.GeneratedTypeID("Task"), tc.req)
			require.NoError(t, err)
			spyZero.reset()
			gotZ, err := fastZero.Execute(ctx, viewconfig.GeneratedTypeID("Task"), tc.req)
			require.NoError(t, err)
			assertExecuteParity(t, wantZ, gotZ)
			require.Positive(t, spyZero.pageNodesCalls, tc.name)
			require.NotZero(t, gotZ.Rows[0].UpdatedAt, tc.name)
		}

		// 3. 40 distinct stems x 2 case variants = 80 case-distinct buckets (> 64):
		// GroupExceedsLimit bails out before MatchedDetails (assessments) or GroupCounts.
		caseFiles := map[string]string{}
		for i := 1; i <= 40; i++ {
			caseFiles[fmt.Sprintf("tasks/u%02d.md", i)] = fmt.Sprintf("---\nstatus: doing\nbucket: Stem%02d\ncreated-at: 2026-05-01T00:%02d:00Z\n---\n# U%02d\n", i, i, i)
			caseFiles[fmt.Sprintf("tasks/l%02d.md", i)] = fmt.Sprintf("---\nstatus: doing\nbucket: stem%02d\ncreated-at: 2026-05-02T00:%02d:00Z\n---\n# L%02d\n", i, i, i)
		}
		caseViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-case-highcard", Name: "Tasks Case HighCard",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 20,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spyCaseHC, fastCaseHC, genCaseHC := buildIndexedViewsFixture(t, indexedViewsParitySchema, caseFiles, caseViews)
		wantCaseHC, err := genCaseHC.Execute(ctx, "custom.tasks-case-highcard", ExecuteRequest{})
		require.NoError(t, err)
		spyCaseHC.reset()
		gotCaseHC, err := fastCaseHC.Execute(ctx, "custom.tasks-case-highcard", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantCaseHC, gotCaseHC)
		require.Equal(t, 1, spyCaseHC.matchedCountsCalls)
		require.Equal(t, 1, spyCaseHC.groupExceedsLimitCalls)
		require.Zero(t, spyCaseHC.matchedDetailsCalls)
		require.Zero(t, spyCaseHC.groupCountsCalls)
		require.Zero(t, spyCaseHC.pageNodesCalls)
	})

	t.Run("distinct interface enum spellings, +Inf float predicate fingerprint invalidation, and 64+missing boundary bailout all match general", func(t *testing.T) {
		// 1. Two interface implementors declare category with different enum types ("Open" vs "open"):
		// uniformKnownEnumValueMap disables norm fast path so exact value_text preserves both buckets and facets.
		diffEnumSchema := `
enum AlphaCat {
  Open
  Closed
}
enum BetaCat {
  open
  closed
}
interface Categorized {
  createdAt: DateTime @field(source: "created-at")
}
type AlphaRec implements Categorized @node(paths: ["alpha/*.md"]) {
  category: AlphaCat @field
  createdAt: DateTime @field(source: "created-at")
}
type BetaRec implements Categorized @node(paths: ["beta/*.md"]) {
  category: BetaCat @field
  createdAt: DateTime @field(source: "created-at")
}
`
		diffEnumFiles := map[string]string{
			"alpha/a1.md": "---\ncategory: Open\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Alpha Open\n",
			"beta/b1.md":  "---\ncategory: open\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Beta open\n",
		}
		diffEnumViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.cat-by-enum", Name: "Cat By Enum",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "Categorized"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "category"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "category"}}}},
		}}
		_, spyDE, fastDE, genDE := buildIndexedViewsFixture(t, diffEnumSchema, diffEnumFiles, diffEnumViews)
		wantDE, err := genDE.Execute(ctx, "custom.cat-by-enum", ExecuteRequest{})
		require.NoError(t, err)
		spyDE.reset()
		gotDE, err := fastDE.Execute(ctx, "custom.cat-by-enum", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantDE, gotDE)
		require.Positive(t, spyDE.pageNodesCalls)
		require.Equal(t, []any{"Open", "open"}, capabilityByKey(gotDE.Capabilities, "category").Values)

		// 2. Infinite Float predicate (`score < +Inf`) encodes JSON-safely in fingerprintIndexedSource
		// and invalidates SourceFingerprint + ExecutionFingerprint when a matching row changes.
		infSchema := `
type Scored @node(paths: ["scored/*.md"]) {
  score: Float @field
}
`
		infFiles := map[string]string{
			"scored/s1.md": "---\nscore: 10.5\n---\n# Original Score\n",
		}
		rootInf, spyInf, fastInf, genInf := buildIndexedViewsFixture(t, infSchema, infFiles, nil)
		infReq := ExecuteRequest{
			Variant: "table",
			Filters: []viewconfig.FilterSpec{{Field: "score", Op: "lt", Value: "+Inf"}},
			Sort:    []viewconfig.SortSpec{{Field: "score", Direction: "desc"}},
		}
		wantInf1, err := genInf.Execute(ctx, viewconfig.GeneratedTypeID("Scored"), infReq)
		require.NoError(t, err)
		spyInf.reset()
		gotInf1, err := fastInf.Execute(ctx, viewconfig.GeneratedTypeID("Scored"), infReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantInf1, gotInf1)
		require.Positive(t, spyInf.pageNodesCalls)

		// Edit matching note and republish: SourceFingerprint and ExecutionFingerprint must change.
		writeSourceFixture(t, rootInf, "scored/s1.md", "---\nscore: 10.5\n---\n# Updated Score\n")
		vaultDefInf := obsidian.VaultDefinition{Name: "indexed-views", Path: rootInf, Links: obsidian.LinkTypeBoth}
		_, err = ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vaultDefInf, &obsidian.Note{}, spyInf.Store)
		require.NoError(t, err)

		gotInf2, err := fastInf.Execute(ctx, viewconfig.GeneratedTypeID("Scored"), infReq)
		require.NoError(t, err)
		wantInf2, err := genInf.Execute(ctx, viewconfig.GeneratedTypeID("Scored"), infReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantInf2, gotInf2)
		require.NotEqual(t, gotInf1.SourceFingerprint, gotInf2.SourceFingerprint)
		require.NotEqual(t, gotInf1.ExecutionFingerprint, gotInf2.ExecutionFingerprint)
		require.Equal(t, "Updated Score", gotInf2.Rows[0].Title)

		// 3. Exact 64 distinct populated buckets + 1 omitted node = 65 total groups (> 64):
		// GroupExceedsLimit catches the missing bucket for both unfiltered and filtered plans
		// before MatchedDetails or GroupCounts run.
		missFiles := map[string]string{
			"tasks/missing.md": "---\nstatus: doing\ncreated-at: 2026-05-01T00:00:00Z\n---\n# Missing Bucket\n",
		}
		for i := 1; i <= 64; i++ {
			missFiles[fmt.Sprintf("tasks/b%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\nbucket: b-%02d\ncreated-at: 2026-05-02T%02d:%02d:00Z\n---\n# B%02d\n",
				i, i/60, i%60, i,
			)
		}
		missViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-64-plus-missing", Name: "Tasks 64 Plus Missing",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spyMiss, fastMiss, genMiss := buildIndexedViewsFixture(t, indexedViewsParitySchema, missFiles, missViews)
		for _, tc := range []struct {
			name string
			req  ExecuteRequest
		}{
			{"unfiltered", ExecuteRequest{}},
			{"filtered", ExecuteRequest{Filters: []viewconfig.FilterSpec{{Field: "status", Op: "eq", Value: "doing"}}}},
		} {
			wantM, err := genMiss.Execute(ctx, "custom.tasks-64-plus-missing", tc.req)
			require.NoError(t, err)
			spyMiss.reset()
			gotM, err := fastMiss.Execute(ctx, "custom.tasks-64-plus-missing", tc.req)
			require.NoError(t, err)
			assertExecuteParity(t, wantM, gotM)
			require.Equal(t, 1, spyMiss.matchedCountsCalls, tc.name)
			require.Equal(t, 1, spyMiss.groupExceedsLimitCalls, tc.name)
			require.Zero(t, spyMiss.matchedDetailsCalls, tc.name)
			require.Zero(t, spyMiss.groupCountsCalls, tc.name)
			require.Zero(t, spyMiss.pageNodesCalls, tc.name)
		}
	})

	t.Run("mixed enum/int interface facet, embedded repeatable relation board lane density, and zero-time primary date all match general", func(t *testing.T) {
		// 1. Mixed interface facet (AlphaRec.category: Enum, BetaRec.category: Int):
		// schemaCapabilitiesEligibleForIndexed rejects before any DB query, preserving [1, "Open"].
		mixedKindSchema := `
enum AlphaCat {
  Open
  Closed
}
interface MixedItem {
  createdAt: DateTime @field(source: "created-at")
}
type AlphaRec implements MixedItem @node(paths: ["alpha/*.md"]) {
  category: AlphaCat @field
  createdAt: DateTime @field(source: "created-at")
}
type BetaRec implements MixedItem @node(paths: ["beta/*.md"]) {
  category: Int @field
  createdAt: DateTime @field(source: "created-at")
}
`
		mixedKindFiles := map[string]string{
			"alpha/a1.md": "---\ncategory: Open\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Alpha Open\n",
			"beta/b1.md":  "---\ncategory: 1\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Beta Int\n",
		}
		mixedKindViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.mixed-kind", Name: "Mixed Kind",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyInterface, Interface: "MixedItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "category"}}}},
		}}
		_, spyMK, fastMK, genMK := buildIndexedViewsFixture(t, mixedKindSchema, mixedKindFiles, mixedKindViews)
		wantMK, err := genMK.Execute(ctx, "custom.mixed-kind", ExecuteRequest{})
		require.NoError(t, err)
		spyMK.reset()
		gotMK, err := fastMK.Execute(ctx, "custom.mixed-kind", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantMK, gotMK)
		require.Zero(t, spyMK.matchedCountsCalls)
		require.Zero(t, spyMK.pageNodesCalls)
		require.Equal(t, []any{1, "Open"}, capabilityByKey(gotMK.Capabilities, "category").Values)

		// 2. Embedded board with singular KEY relation authored twice with distinct targets:
		// RelationLaneDensity runs for repeatable embedded bindings and rejects lane (> 1.25 targets/row).
		embBoardSchema := `
enum ItemState {
  todo @view(stage: "open")
  done @view(stage: "done")
}
type Project @node(paths: ["projects/*.md"]) {
  name: String @field
}
type Host @node(paths: ["hosts/*.md"]) {
  items: [BoardItem!] @contains(shape: CHECKBOX_ITEM, marker: "#board-item")
}
type BoardItem implements Section @node(locator: EMBEDDED) {
  state: ItemState @field(sourceKind: INLINE) @display(importance: KEY)
  project: Project @link @display(importance: KEY)
}
`
		embBoardFiles := map[string]string{
			"projects/p1.md": "---\nname: P1\n---\n# P1\n",
			"projects/p2.md": "---\nname: P2\n---\n# P2\n",
			"hosts/h1.md":    "# Host\n- [ ] Multi project #board-item state:: todo project:: [[projects/p1]] project:: [[projects/p2]] ^b1\n",
		}
		embBoardViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.emb-board", Name: "Emb Board",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "BoardItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "state"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{
				Kanban: &viewconfig.KanbanVariant{ColumnField: "state", Card: &viewconfig.CardSpec{Title: "title"}},
			},
		}}
		_, spyEB, fastEB, genEB := buildIndexedViewsFixture(t, embBoardSchema, embBoardFiles, embBoardViews)
		wantEB, err := genEB.Execute(ctx, "custom.emb-board", ExecuteRequest{Variant: "kanban"})
		require.NoError(t, err)
		spyEB.reset()
		gotEB, err := fastEB.Execute(ctx, "custom.emb-board", ExecuteRequest{Variant: "kanban"})
		require.NoError(t, err)
		assertExecuteParity(t, wantEB, gotEB)
		require.NotNil(t, gotEB.Board)
		require.Empty(t, gotEB.Board.LaneField)

		// 3. Zero-time primary date (`0001-01-01`) falls back so Stats.Dates matches Go's IsZero() empty range.
		zeroDateFiles := map[string]string{
			"meetings/m1.md": "---\nheld: \"0001-01-01\"\n---\n# Year One\n",
		}
		_, spyZD, fastZD, genZD := buildIndexedViewsFixture(t, indexedViewsParitySchema, zeroDateFiles, nil)
		zdReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "held", Direction: "asc"}}}
		wantZD, err := genZD.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), zdReq)
		require.NoError(t, err)
		spyZD.reset()
		gotZD, err := fastZD.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), zdReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantZD, gotZD)
		require.Zero(t, spyZD.pageNodesCalls)
		require.Empty(t, gotZD.Stats.Dates.First)
		require.Empty(t, gotZD.Stats.Dates.Months)
	})

	t.Run("unresolved list-relation lane density, dirty non-facet lifecycle float, declared lowercase updatedat sort, and exists/multi-filter cap bailout all match general", func(t *testing.T) {
		// 1. Embedded KEY list relation with unresolved mixed-case plain values (`Ghost` vs `ghost`):
		// RelationLaneDensity uses normalized unresolved identity (1 target <= 1.25) and keeps lane "project".
		listLaneSchema := `
enum ItemState {
  todo @view(stage: "open")
  done @view(stage: "done")
}
type Project @node(paths: ["projects/*.md"]) {
  name: String @field
}
type Host @node(paths: ["hosts/*.md"]) {
  items: [LaneItem!] @contains(shape: CHECKBOX_ITEM, marker: "#lane-item")
}
type LaneItem implements Section @node(locator: EMBEDDED) {
  state: ItemState @field(sourceKind: INLINE) @display(importance: KEY)
  project: [Project!] @link @display(importance: KEY)
}
`
		listLaneFiles := map[string]string{
			"hosts/h1.md": "# Host\n- [ ] Unresolved dup #lane-item state:: todo project:: Ghost project:: ghost ^l1\n",
		}
		listLaneViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.list-lane-board", Name: "List Lane Board",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "LaneItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "state"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{
				Kanban: &viewconfig.KanbanVariant{ColumnField: "state", Card: &viewconfig.CardSpec{Title: "title"}},
			},
		}}
		_, spyLL, fastLL, genLL := buildIndexedViewsFixture(t, listLaneSchema, listLaneFiles, listLaneViews)
		wantLL, err := genLL.Execute(ctx, "custom.list-lane-board", ExecuteRequest{Variant: "kanban"})
		require.NoError(t, err)
		spyLL.reset()
		gotLL, err := fastLL.Execute(ctx, "custom.list-lane-board", ExecuteRequest{Variant: "kanban"})
		require.NoError(t, err)
		assertExecuteParity(t, wantLL, gotLL)
		require.Positive(t, spyLL.pageNodesCalls)
		require.NotNil(t, gotLL.Board)
		require.Equal(t, "project", gotLL.Board.LaneField)

		// 2. Ungrouped table with non-facet lifecycle field `state` holding YAML float `0.0000001`:
		// strictStringFrontmatter includes lifecycle field, falling back so Stats.Lifecycle reports "1e-07".
		lcFloatSchema := `
enum JobState {
  queued @view(stage: "open")
  done @view(stage: "done")
}
type Job @node(paths: ["jobs/*.md"]) {
  state: JobState @field @display(importance: KEY)
  createdAt: DateTime @field(source: "created-at")
}
`
		lcFloatFiles := map[string]string{
			"jobs/j1.md": "---\nstate: 0.0000001\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Float State\n",
		}
		lcFloatViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.jobs-ungrouped", Name: "Jobs Ungrouped",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Job"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults:   viewconfig.DefaultsSpec{First: 10, Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}},
			Variants:   viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "state"}}}},
		}}
		_, spyLF, fastLF, genLF := buildIndexedViewsFixture(t, lcFloatSchema, lcFloatFiles, lcFloatViews)
		wantLF, err := genLF.Execute(ctx, "custom.jobs-ungrouped", ExecuteRequest{})
		require.NoError(t, err)
		spyLF.reset()
		gotLF, err := fastLF.Execute(ctx, "custom.jobs-ungrouped", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantLF, gotLF)
		require.Zero(t, spyLF.pageNodesCalls)
		require.Equal(t, []StatsValueCount{{Value: "1e-07", Count: 1}}, gotLF.Stats.Lifecycle)

		// 3. Declared lowercase `updatedat: String @field` sorts by its own value,
		// not by the file time that the updatedAt row value shows.
		updLowerSchema := `
type StampNote @node(paths: ["stamps/*.md"]) {
  updatedat: String @field
}
`
		updLowerFiles := map[string]string{
			"stamps/a.md": "---\nupdatedat: alpha\n---\n# Epoch Note\n",
			"stamps/b.md": "---\nupdatedat: beta\n---\n# Recent Note\n",
		}
		recentUL := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
		_, spyUL, fastUL, genUL := buildIndexedViewsFixtureWithMtimes(t, updLowerSchema, updLowerFiles, map[string]time.Time{
			"stamps/a.md": time.Unix(0, 0),
			"stamps/b.md": recentUL,
		}, nil)
		ulReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "updatedat", Direction: "asc"}}}
		wantUL, err := genUL.Execute(ctx, viewconfig.GeneratedTypeID("StampNote"), ulReq)
		require.NoError(t, err)
		spyUL.reset()
		gotUL, err := fastUL.Execute(ctx, viewconfig.GeneratedTypeID("StampNote"), ulReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantUL, gotUL)
		require.Positive(t, spyUL.pageNodesCalls)
		require.Equal(t, "stamps/a.md", gotUL.Rows[0].Path)
		require.Equal(t, "stamps/b.md", gotUL.Rows[1].Path)

		// 4. Over-cap exists and multi-filter views bail out cleanly after bounded MatchedCounts.
		capFiles := map[string]string{}
		for i := 1; i <= 15; i++ {
			capFiles[fmt.Sprintf("tasks/t%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\npriority: high\ncreated-at: 2026-05-%02dT10:00:00Z\n---\n# T%02d\n", i, i,
			)
		}
		_, spyCap, fastCap, genCap := buildIndexedViewsFixture(t, indexedViewsParitySchema, capFiles, nil)
		for _, tc := range []struct {
			name    string
			filters []viewconfig.FilterSpec
		}{
			{"exists filter", []viewconfig.FilterSpec{{Field: "status", Op: "exists"}}},
			{"multi filter", []viewconfig.FilterSpec{{Field: "status", Op: "eq", Value: "doing"}, {Field: "priority", Op: "eq", Value: "high"}}},
		} {
			req := ExecuteRequest{
				Variant: "table",
				Filters: tc.filters,
				Sort:    []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
				Source:  SourceRequest{MaxRows: 5},
			}
			wantC, err := genCap.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
			require.NoError(t, err)
			spyCap.reset()
			gotC, err := fastCap.Execute(ctx, viewconfig.GeneratedTypeID("Task"), req)
			require.NoError(t, err)
			assertExecuteParity(t, wantC, gotC)
			require.Equal(t, 1, spyCap.matchedCountsCalls, tc.name)
			require.Zero(t, spyCap.matchedDetailsCalls, tc.name)
			require.Zero(t, spyCap.pageNodesCalls, tc.name)
		}
	})

	t.Run("declared updatedat/notepath grouping, residual checkbox identifier secondary sort, and multi-filter group probe bailout all match general", func(t *testing.T) {
		// 1. Grouping by declared lowercase `updatedat: String @field` with identical strings
		// and ascending `updatedat` sort falls back, and equal values order by path.
		updGroupSchema := `
type StampNote @node(paths: ["stamps/*.md"]) {
  updatedat: String @field
}
`
		updGroupFiles := map[string]string{
			"stamps/a.md": "---\nupdatedat: same\n---\n# Epoch Note\n",
			"stamps/b.md": "---\nupdatedat: same\n---\n# Recent Note\n",
		}
		updGroupViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.stamps-by-updatedat", Name: "Stamps By updatedat",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "StampNote"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "updatedat"},
				Sort:  []viewconfig.SortSpec{{Field: "updatedat", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "updatedat"}}}},
		}}
		recentUG := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
		_, spyUG, fastUG, genUG := buildIndexedViewsFixtureWithMtimes(t, updGroupSchema, updGroupFiles, map[string]time.Time{
			"stamps/a.md": time.Unix(0, 0),
			"stamps/b.md": recentUG,
		}, updGroupViews)
		wantUG, err := genUG.Execute(ctx, "custom.stamps-by-updatedat", ExecuteRequest{})
		require.NoError(t, err)
		spyUG.reset()
		gotUG, err := fastUG.Execute(ctx, "custom.stamps-by-updatedat", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantUG, gotUG)
		require.Zero(t, spyUG.pageNodesCalls)
		require.Equal(t, "stamps/a.md", gotUG.Rows[0].Path)

		// 2. Grouping by declared `notepath: String @field` where both a.md and b.md store
		// `notepath: tasks/b.md` falls back so path ASC first=1 returns tasks/a.md.
		npSchema := `
type PathNote @node(paths: ["tasks/*.md"]) {
  notepath: String @field
}
`
		npFiles := map[string]string{
			"tasks/a.md": "---\nnotepath: tasks/b.md\n---\n# A\n",
			"tasks/b.md": "---\nnotepath: tasks/b.md\n---\n# B\n",
		}
		npViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.pathnotes-by-notepath", Name: "PathNotes By notepath",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "PathNote"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "notepath"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "notepath"}}}},
		}}
		_, spyNP, fastNP, genNP := buildIndexedViewsFixture(t, npSchema, npFiles, npViews)
		wantNP, err := genNP.Execute(ctx, "custom.pathnotes-by-notepath", ExecuteRequest{})
		require.NoError(t, err)
		spyNP.reset()
		gotNP, err := fastNP.Execute(ctx, "custom.pathnotes-by-notepath", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantNP, gotNP)
		require.Zero(t, spyNP.pageNodesCalls)
		require.Equal(t, "tasks/a.md", gotNP.Rows[0].Path)

		// 3. Residual checkbox sort with embedded `@identifier` secondary key (`done asc, code asc`):
		// `code:: [[Z]]` vs `code:: A` falls back to match Go sortRows (which skips identifier normalization).
		embIDSchema := `
type Host @node(paths: ["hosts/*.md"]) {
  items: [KeyedItem!] @contains(shape: CHECKBOX_ITEM, marker: "#keyed")
}
type KeyedItem implements Section @node(locator: EMBEDDED) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  code: String! @field(sourceKind: INLINE) @identifier
}
`
		embIDFiles := map[string]string{
			"hosts/h1.md": "# H1\n- [ ] First #keyed code:: [[Z]] ^k1\n- [ ] Second #keyed code:: A ^k2\n",
		}
		embIDViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.keyed-by-done-code", Name: "Keyed By Done Code",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "KeyedItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "code", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "code"}}}},
		}}
		_, spyEI, fastEI, genEI := buildIndexedViewsFixture(t, embIDSchema, embIDFiles, embIDViews)
		wantEI, err := genEI.Execute(ctx, "custom.keyed-by-done-code", ExecuteRequest{})
		require.NoError(t, err)
		spyEI.reset()
		gotEI, err := fastEI.Execute(ctx, "custom.keyed-by-done-code", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantEI, gotEI)
		require.Zero(t, spyEI.pageNodesCalls)

		// 4. Multi-filter high-cardinality group (65 distinct buckets under `status=doing AND priority=high`)
		// bails out via streaming GroupExceedsLimit before MatchedDetails or GroupCounts run.
		mfFiles := map[string]string{}
		for i := 1; i <= 65; i++ {
			mfFiles[fmt.Sprintf("tasks/m%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\npriority: high\nbucket: mf-%02d\ncreated-at: 2026-05-01T%02d:%02d:00Z\n---\n# MF %02d\n",
				i, i/60, i%60, i,
			)
		}
		mfViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-mf-highcard", Name: "Tasks MF HighCard",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spyMF, fastMF, genMF := buildIndexedViewsFixture(t, indexedViewsParitySchema, mfFiles, mfViews)
		mfReq := ExecuteRequest{Filters: []viewconfig.FilterSpec{
			{Field: "status", Op: "eq", Value: "doing"},
			{Field: "priority", Op: "eq", Value: "high"},
		}}
		wantMF, err := genMF.Execute(ctx, "custom.tasks-mf-highcard", mfReq)
		require.NoError(t, err)
		spyMF.reset()
		gotMF, err := fastMF.Execute(ctx, "custom.tasks-mf-highcard", mfReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantMF, gotMF)
		require.Equal(t, 1, spyMF.matchedCountsCalls)
		require.Equal(t, 1, spyMF.groupExceedsLimitCalls)
		require.Zero(t, spyMF.matchedDetailsCalls)
		require.Zero(t, spyMF.groupCountsCalls)
		require.Zero(t, spyMF.pageNodesCalls)
	})

	t.Run("case-distinct schema fields, frontmatter/inline container collisions, and near-full page bucket limit all match general", func(t *testing.T) {
		// 1. Case-distinct schema fields (`teamId` vs `teamID`) sharing one normalized catalog key:
		// rejected in prepareIndexedViewPlan with zero DB queries so grouping by teamId stays exact.
		caseFieldSchema := `
type TeamNote @node(paths: ["teams/*.md"]) {
  teamId: String @field(source: "team-a")
  teamID: String @field(source: "team-b")
}
`
		caseFieldFiles := map[string]string{
			"teams/t1.md": "---\nteam-b: core\n---\n# T1\n",
		}
		caseFieldViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.teams-by-teamid", Name: "Teams By teamId",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "TeamNote"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "teamId"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "teamId"}}}},
		}}
		_, spyCF, fastCF, genCF := buildIndexedViewsFixture(t, caseFieldSchema, caseFieldFiles, caseFieldViews)
		wantCF, err := genCF.Execute(ctx, "custom.teams-by-teamid", ExecuteRequest{})
		require.NoError(t, err)
		spyCF.reset()
		gotCF, err := fastCF.Execute(ctx, "custom.teams-by-teamid", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantCF, gotCF)
		require.Zero(t, spyCF.matchedCountsCalls)
		require.Zero(t, spyCF.pageNodesCalls)
		require.Equal(t, "", gotCF.Groups[0].Value)

		// 2. Declared `inline` / `frontmatter` fields colliding with row containers:
		// rejected in prepareIndexedViewPlan with zero DB queries.
		containerSchema := `
type ContainerNote @node(paths: ["cont/*.md"]) {
  inline: String @field
}
`
		containerFiles := map[string]string{
			"cont/c1.md": "---\n---\n# Absent Inline\n",
			"cont/c2.md": "---\ninline: scalar-val\n---\n# Populated Inline\nhidden:: secret\n",
		}
		containerViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.cont-by-inline", Name: "Cont By inline",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ContainerNote"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "inline"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "inline"}}}},
		}}
		_, spyCN, fastCN, genCN := buildIndexedViewsFixture(t, containerSchema, containerFiles, containerViews)
		wantCN, err := genCN.Execute(ctx, "custom.cont-by-inline", ExecuteRequest{})
		require.NoError(t, err)
		spyCN.reset()
		gotCN, err := fastCN.Execute(ctx, "custom.cont-by-inline", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantCN, gotCN)
		require.Zero(t, spyCN.matchedCountsCalls)
		require.Zero(t, spyCN.pageNodesCalls)

		// 3. Near-full page (20 distinct buckets across 20 rows with First=19):
		// tightened probe limit min(64, 16 + (20-19)) = 17 bails out before MatchedDetails or GroupCounts.
		nfFiles := map[string]string{}
		for i := 1; i <= 20; i++ {
			nfFiles[fmt.Sprintf("tasks/nf%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\nbucket: nf-%02d\ncreated-at: 2026-05-01T00:%02d:00Z\n---\n# NF %02d\n",
				i, i, i,
			)
		}
		nfViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-near-full", Name: "Tasks Near Full",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 19,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spyNF, fastNF, genNF := buildIndexedViewsFixture(t, indexedViewsParitySchema, nfFiles, nfViews)
		wantNF, err := genNF.Execute(ctx, "custom.tasks-near-full", ExecuteRequest{})
		require.NoError(t, err)
		spyNF.reset()
		gotNF, err := fastNF.Execute(ctx, "custom.tasks-near-full", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantNF, gotNF)
		require.Equal(t, 1, spyNF.matchedCountsCalls)
		require.Equal(t, 1, spyNF.groupExceedsLimitCalls)
		require.Zero(t, spyNF.matchedDetailsCalls)
		require.Zero(t, spyNF.groupCountsCalls)
		require.Zero(t, spyNF.pageNodesCalls)
	})

	t.Run("case-distinct YAML keys, note-root checkbox fields, partial-page 17-bucket deferral, and selective note-driven facets all match general", func(t *testing.T) {
		// 1a. Case-distinct YAML keys (`priority: low` + `Priority: high`, and
		// scalar+list `label: a` + `Label: [a, b]`): UndeclaredNoteProps catches
		// duplicate frontmatter rows and falls back so facets match general.
		dupYAMLFiles := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\npriority: low\nPriority: high\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Dup Scalar\n",
			"tasks/t2.md": "---\nstatus: doing\npriority: medium\ncreated-at: 2026-05-02T10:00:00Z\n---\n# Clean\n",
		}
		_, spyDY, fastDY, genDY := buildIndexedViewsFixture(t, indexedViewsParitySchema, dupYAMLFiles, nil)
		dyReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}}
		wantDY, err := genDY.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dyReq)
		require.NoError(t, err)
		spyDY.reset()
		gotDY, err := fastDY.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dyReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDY, gotDY)
		require.Zero(t, spyDY.pageNodesCalls)
		require.Equal(t, []any{"low", "medium"}, capabilityByKey(gotDY.Capabilities, "priority").Values)

		// Scalar+list case-distinct YAML keys (`extra: same` + `Extra: [other, same]`):
		dupMixFiles := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\nextra: same\nExtra:\n  - other\n  - same\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Dup Mixed\n",
		}
		_, spyDM, fastDM, genDM := buildIndexedViewsFixture(t, indexedViewsParitySchema, dupMixFiles, nil)
		wantDM, err := genDM.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dyReq)
		require.NoError(t, err)
		spyDM.reset()
		gotDM, err := fastDM.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dyReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDM, gotDM)
		require.Zero(t, spyDM.pageNodesCalls)

		// 1b. Target Person note with case-distinct YAML keys (`name: Alice` + `Name: Bob`):
		// OntologyViewEditCandidates returns usable=false, falling back so picker candidates
		// have no duplicates and match general exactly.
		dupPickerFiles := map[string]string{
			"people/p1.md": "---\nname: Alice\nName: Bob\n---\n# P1\n",
			"people/p2.md": "---\nname: Carol\n---\n# P2\n",
			"tasks/t1.md":  "---\nstatus: doing\nowner: \"[[people/p1]]\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# T1\n",
		}
		_, spyDP, fastDP, genDP := buildIndexedViewsFixture(t, indexedViewsParitySchema, dupPickerFiles, nil)
		wantDP, err := genDP.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dyReq)
		require.NoError(t, err)
		spyDP.reset()
		gotDP, err := fastDP.Execute(ctx, viewconfig.GeneratedTypeID("Task"), dyReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDP, gotDP)
		ownerCap := capabilityByKey(gotDP.Capabilities, "owner")
		require.NotNil(t, ownerCap.Edit)
		require.Len(t, ownerCap.Edit.Candidates, 2)

		// 2. Note-root checkbox field (`done: Boolean @field(sourceKind: CHECKBOX)`):
		// rejected in prepareIndexedViewPlan (zero DB queries) so grouping by `done`
		// preserves the empty bucket from hydrated inline props instead of frontmatter.
		noteCBSchema := `
type NoteCheck @node(paths: ["checks/*.md"]) {
  done: Boolean @field(sourceKind: CHECKBOX)
}
`
		noteCBFiles := map[string]string{
			"checks/c1.md": "---\ndone: true\n---\n# Check Note\n",
		}
		noteCBViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.checks-by-done", Name: "Checks By Done",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "NoteCheck"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "done"}}}},
		}}
		_, spyNCB, fastNCB, genNCB := buildIndexedViewsFixture(t, noteCBSchema, noteCBFiles, noteCBViews)
		wantNCB, err := genNCB.Execute(ctx, "custom.checks-by-done", ExecuteRequest{})
		require.NoError(t, err)
		spyNCB.reset()
		gotNCB, err := fastNCB.Execute(ctx, "custom.checks-by-done", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantNCB, gotNCB)
		require.Zero(t, spyNCB.matchedCountsCalls)
		require.Zero(t, spyNCB.pageNodesCalls)
		require.Equal(t, "", gotNCB.Groups[0].Value)

		// 3. Partial page in 17–64 bucket band (17 singletons + 1 large bucket of 30 rows):
		// First=17 intersects 17 buckets and rejects before MatchedDetails or stale counts run;
		// First=5 intersects 5 buckets, loads deferred MatchedDetails once, and executes page-first.
		partFiles := map[string]string{}
		for i := 1; i <= 17; i++ {
			partFiles[fmt.Sprintf("tasks/s%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\nbucket: a-%02d\ncreated-at: 2026-05-01T00:%02d:00Z\n---\n# S%02d\n",
				i, i, i,
			)
		}
		for i := 1; i <= 30; i++ {
			partFiles[fmt.Sprintf("tasks/z%02d.md", i)] = fmt.Sprintf(
				"---\nstatus: doing\nbucket: z-big\ncreated-at: 2026-05-02T00:%02d:00Z\n---\n# Z%02d\n",
				i, i,
			)
		}
		partViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.tasks-partial-band", Name: "Tasks Partial Band",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "Task"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 17,
				Group: &viewconfig.GroupSpec{Field: "bucket"},
				Sort:  []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "bucket"}}}},
		}}
		_, spyPB, fastPB, genPB := buildIndexedViewsFixture(t, indexedViewsParitySchema, partFiles, partViews)
		wantPB17, err := genPB.Execute(ctx, "custom.tasks-partial-band", ExecuteRequest{})
		require.NoError(t, err)
		spyPB.reset()
		gotPB17, err := fastPB.Execute(ctx, "custom.tasks-partial-band", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantPB17, gotPB17)
		require.Equal(t, 1, spyPB.matchedCountsCalls)
		require.Equal(t, 1, spyPB.groupExceedsLimitCalls)
		require.Equal(t, 1, spyPB.groupCountsCalls)
		require.Zero(t, spyPB.matchedDetailsCalls)
		require.Zero(t, spyPB.undeclaredPropsCalls)
		require.Zero(t, spyPB.pageNodesCalls)

		wantPB5, err := genPB.Execute(ctx, "custom.tasks-partial-band", ExecuteRequest{Page: PageRequest{First: 5}})
		require.NoError(t, err)
		spyPB.reset()
		gotPB5, err := fastPB.Execute(ctx, "custom.tasks-partial-band", ExecuteRequest{Page: PageRequest{First: 5}})
		require.NoError(t, err)
		assertExecuteParity(t, wantPB5, gotPB5)
		require.Equal(t, 1, spyPB.matchedDetailsCalls)
		require.Equal(t, 5, spyPB.pageNodesCalls)

		// 4. Selective 1-note untagged type alongside tagged unrelated notes executes page-first
		// cleanly with note-driven DistinctTags, UndeclaredNoteProps, and DistinctNotePropertyValues.
		selFiles := map[string]string{
			"meetings/m1.md": "---\nheld: 2026-05-01\npriority: alpha\n---\n# Solo Meeting\n",
			"tasks/t1.md":    "---\nstatus: doing\npriority: beta\n---\n# Tagged Task #urgent #ops\n",
			"tasks/t2.md":    "---\nstatus: planned\npriority: gamma\n---\n# Another Task #infra\n",
		}
		_, spySel, fastSel, genSel := buildIndexedViewsFixture(t, indexedViewsParitySchema, selFiles, nil)
		selReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "held", Direction: "asc"}}}
		wantSel, err := genSel.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), selReq)
		require.NoError(t, err)
		spySel.reset()
		gotSel, err := fastSel.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), selReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantSel, gotSel)
		require.Positive(t, spySel.pageNodesCalls)
		require.Equal(t, []any{"alpha"}, capabilityByKey(gotSel.Capabilities, "frontmatter.priority").Values)
		require.Empty(t, capabilityByKey(gotSel.Capabilities, "tags").Values)
	})

	t.Run("section-backed embedded checkbox sort elision and primary Date offset timestamps all match general", func(t *testing.T) {
		// 1. Heading-backed embedded type (`@contains(level: H2)`) with
		// `done: Boolean @field(sourceKind: CHECKBOX)` uses sectionValueBinding,
		// preserving authored inline spellings (`done:: true` vs `done:: 1`):
		// rejected in prepareIndexedViewPlan (zero DB queries) so `1` sorts before `true`.
		secCBSchema := `
type Host @node(paths: ["hosts/*.md"]) {
  sections: [SecCheck!] @contains(level: H2)
}
type SecCheck implements Section @node(locator: EMBEDDED) {
  done: Boolean @field(sourceKind: CHECKBOX)
}
`
		secCBFiles := map[string]string{
			"hosts/a.md": "# A\n## Alpha\ndone:: true\n",
			"hosts/z.md": "# Z\n## Zulu\ndone:: 1\n",
		}
		secCBViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.seccheck-by-done", Name: "SecCheck By Done",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "SecCheck"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 1,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "done"}}}},
		}}
		_, spySCB, fastSCB, genSCB := buildIndexedViewsFixture(t, secCBSchema, secCBFiles, secCBViews)
		wantSCB, err := genSCB.Execute(ctx, "custom.seccheck-by-done", ExecuteRequest{})
		require.NoError(t, err)
		spySCB.reset()
		gotSCB, err := fastSCB.Execute(ctx, "custom.seccheck-by-done", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantSCB, gotSCB)
		require.Zero(t, spySCB.matchedCountsCalls)
		require.Zero(t, spySCB.pageNodesCalls)
		require.True(t, strings.HasPrefix(gotSCB.Rows[0].Path, "hosts/z.md#"))

		// 2. Ungrouped primary `Date` field with unquoted YAML midnight timestamps carrying
		// offsets (`2026-05-01T00:00:00+14:00` precedes `2026-04-30T00:00:00-11:00` in UTC):
		// UndeclaredNoteProps flags NotePropertyValueDateTime on the primary Date field so
		// DateRange falls back and reports First=2026-05-01, Last=2026-04-30.
		dateOffsetFiles := map[string]string{
			"meetings/m1.md": "---\nheld: 2026-05-01T00:00:00+14:00\n---\n# May 1 Plus 14\n",
			"meetings/m2.md": "---\nheld: 2026-04-30T00:00:00-11:00\n---\n# Apr 30 Minus 11\n",
		}
		_, spyDO, fastDO, genDO := buildIndexedViewsFixture(t, indexedViewsParitySchema, dateOffsetFiles, nil)
		doReq := ExecuteRequest{Variant: "table", Group: &viewconfig.GroupSpec{Field: "none"}, Sort: []viewconfig.SortSpec{{Field: "path", Direction: "asc"}}}
		wantDO, err := genDO.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), doReq)
		require.NoError(t, err)
		spyDO.reset()
		gotDO, err := fastDO.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), doReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDO, gotDO)
		require.Zero(t, spyDO.pageNodesCalls)
		require.Equal(t, "2026-05-01", gotDO.Stats.Dates.First)
		require.Equal(t, "2026-04-30", gotDO.Stats.Dates.Last)

		// Plain unquoted YAML calendar dates on primary Date fields stay on the page-first path.
		datePlainFiles := map[string]string{
			"meetings/m1.md": "---\nheld: 2026-05-01\n---\n# May 1\n",
			"meetings/m2.md": "---\nheld: 2026-04-30\n---\n# Apr 30\n",
		}
		_, spyDP, fastDP, genDP := buildIndexedViewsFixture(t, indexedViewsParitySchema, datePlainFiles, nil)
		wantDP, err := genDP.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), doReq)
		require.NoError(t, err)
		spyDP.reset()
		gotDP, err := fastDP.Execute(ctx, viewconfig.GeneratedTypeID("Meeting"), doReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantDP, gotDP)
		require.Positive(t, spyDP.pageNodesCalls)
		require.Equal(t, "2026-04-30", gotDP.Stats.Dates.First)
		require.Equal(t, "2026-05-01", gotDP.Stats.Dates.Last)
	})

	t.Run("interface concrete identifier fill, embedded empty-target link lane/fill, and year-10000 UTC DateTime range all match general", func(t *testing.T) {
		// 1. Interface KEY `code: String` implemented with `@identifier` on a concrete type:
		// authored `code: "^"` has nonempty value_text and empty value_norm; CheckText uses
		// anyTypeIdentifierField so page-first counts Filled == 1 matching general.
		ifaceIDSchema := `
interface CodedItem {
  code: String @field @display(importance: KEY)
}
type CodedAlpha implements CodedItem @node(paths: ["alpha/*.md"]) {
  code: String @field @identifier @display(importance: KEY)
}
type CodedBeta implements CodedItem @node(paths: ["beta/*.md"]) {
  code: String @field @display(importance: KEY)
}
`
		ifaceIDFiles := map[string]string{
			"alpha/a1.md": "---\ncode: \"^\"\n---\n# Caret Code\n",
			"beta/b1.md":  "---\n---\n# Empty Beta\n",
		}
		_, spyIID, fastIID, genIID := buildIndexedViewsFixture(t, ifaceIDSchema, ifaceIDFiles, nil)
		iidReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "path", Direction: "asc"}}}
		wantIID, err := genIID.Execute(ctx, viewconfig.GeneratedInterfaceID("CodedItem"), iidReq)
		require.NoError(t, err)
		spyIID.reset()
		gotIID, err := fastIID.Execute(ctx, viewconfig.GeneratedInterfaceID("CodedItem"), iidReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantIID, gotIID)
		require.Positive(t, spyIID.pageNodesCalls)
		require.Equal(t, []StatsFieldFill{{Field: "code", Filled: 1}}, gotIID.Stats.Fields)

		// 2. Embedded checkbox board with empty-target wikilink `project:: [[|Label]]`:
		// FieldFillCounts (CheckText) and RelationLaneDensity (trim(value_text) != '')
		// both count the authored link text so Filled == 1 and LaneField == "project".
		emptyTargetSchema := `
enum ItemState {
  todo @view(stage: "open")
  done @view(stage: "done")
}
type Project @node(paths: ["projects/*.md"]) {
  name: String @field
}
type Host @node(paths: ["hosts/*.md"]) {
  items: [EmptyLinkItem!] @contains(shape: CHECKBOX_ITEM, marker: "#el-item")
}
type EmptyLinkItem implements Section @node(locator: EMBEDDED) {
  state: ItemState @field(sourceKind: INLINE) @display(importance: KEY)
  project: Project @link @display(importance: KEY)
}
`
		emptyTargetFiles := map[string]string{
			"hosts/h1.md": "# Host\n- [ ] Alias only #el-item state:: todo project:: Placeholder ^e1\n",
		}
		emptyTargetViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.empty-target-board", Name: "Empty Target Board",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "EmptyLinkItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "state"},
				Sort:  []viewconfig.SortSpec{{Field: "path", Direction: "asc"}},
			},
			Variants: viewconfig.VariantSet{
				Kanban: &viewconfig.KanbanVariant{ColumnField: "state", Card: &viewconfig.CardSpec{Title: "title"}},
			},
		}}
		rootET, spyET, fastET, genET := buildIndexedViewsFixture(t, emptyTargetSchema, emptyTargetFiles, emptyTargetViews)
		// Rewrite the embedded link to `[[|Label]]` (nonempty value_text, empty value_norm)
		// both in the note and in its catalog row so general and page-first execute against
		// identical committed state.
		writeSourceFixture(t, rootET, "hosts/h1.md", "# Host\n- [ ] Alias only #el-item state:: todo project:: [[|Label]] ^e1\n")
		nodesET, err := spyET.Store.OntologyNodesByPaths(ctx, []string{"hosts/h1.md"})
		require.NoError(t, err)
		nodeIDsET := make([]string, 0, len(nodesET))
		for _, n := range nodesET {
			nodeIDsET = append(nodeIDsET, n.NodeID)
		}
		fvsET, err := spyET.Store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDsET, nil)
		require.NoError(t, err)
		for i := range fvsET {
			if fvsET[i].FieldName == "project" {
				fvsET[i].ValueText = "[[|Label]]"
				fvsET[i].ValueNorm = ""
				fvsET[i].TargetNotePath = ""
				fvsET[i].TargetNodeID = ""
				fvsET[i].TargetRefJSON = ""
				fvsET[i].TargetSourceLocator = ""
			}
		}
		require.NoError(t, spyET.Store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
			FullReplace: true,
			Nodes:       nodesET,
			FieldValues: fvsET,
		}))
		wantET, err := genET.Execute(ctx, "custom.empty-target-board", ExecuteRequest{Variant: "kanban"})
		require.NoError(t, err)
		spyET.reset()
		gotET, err := fastET.Execute(ctx, "custom.empty-target-board", ExecuteRequest{Variant: "kanban"})
		require.NoError(t, err)
		assertExecuteParity(t, wantET, gotET)
		require.Positive(t, spyET.pageNodesCalls)
		require.NotNil(t, gotET.Board)
		require.Equal(t, "project", gotET.Board.LaneField)
		require.Contains(t, gotET.Stats.Fields, StatsFieldFill{Field: "project", Filled: 1})

		// 3. DateTime crossing year 9999 on UTC conversion (`9999-12-31T23:30:00-05:00`
		// -> `10000-01-01T04:30:00.000000000Z`): viewUnsupportedDateExpr rejects non-4-digit
		// UTC years so DateRange falls back and orders 2026 first, 9999 last.
		y9999Schema := `
type LogEntry @node(paths: ["logs/*.md"]) {
  recordedAt: DateTime @field(source: "recorded-at")
}
`
		y9999Files := map[string]string{
			"logs/l1.md": "---\nrecorded-at: \"2026-05-01T10:00:00Z\"\n---\n# Now\n",
			"logs/l2.md": "---\nrecorded-at: \"9999-12-31T23:30:00-05:00\"\n---\n# Far Future\n",
		}
		_, spyY9, fastY9, genY9 := buildIndexedViewsFixture(t, y9999Schema, y9999Files, nil)
		y9Req := ExecuteRequest{Variant: "table", Group: &viewconfig.GroupSpec{Field: "none"}, Sort: []viewconfig.SortSpec{{Field: "path", Direction: "asc"}}}
		wantY9, err := genY9.Execute(ctx, viewconfig.GeneratedTypeID("LogEntry"), y9Req)
		require.NoError(t, err)
		spyY9.reset()
		gotY9, err := fastY9.Execute(ctx, viewconfig.GeneratedTypeID("LogEntry"), y9Req)
		require.NoError(t, err)
		assertExecuteParity(t, wantY9, gotY9)
		require.Zero(t, spyY9.pageNodesCalls)
		require.Equal(t, "2026-05-01", gotY9.Stats.Dates.First)
		require.Equal(t, "9999-12-31", gotY9.Stats.Dates.Last)
	})

	t.Run("deleted candidate metadata before ontology sync and undeclared single inline capability List flag both match general", func(t *testing.T) {
		// 1. Delete `people/Alice.md` from note metadata via ApplyNoteMetadataDelta
		// before ontology reconciliation: OntologyViewEditCandidates detects the
		// missing metadata row (usable=false) and falls back so FieldCandidates
		// preserves noteRootItem's full-path label/ordering parity.
		delCandFiles := map[string]string{
			"people/Alice.md": "---\nname: Alice\n---\n# Alice\n",
			"people/Bob.md":   "---\nname: Bob\n---\n# Bob\n",
			"tasks/t1.md":     "---\nstatus: doing\nowner: \"[[people/Bob]]\"\ncreated-at: 2026-05-01T10:00:00Z\n---\n# T1\n",
		}
		_, spyDC, fastDC, genDC := buildIndexedViewsFixture(t, indexedViewsParitySchema, delCandFiles, nil)
		metaState, err := spyDC.Store.GetNoteMetadataState(ctx)
		require.NoError(t, err)
		require.NoError(t, spyDC.Store.ApplyNoteMetadataDelta(ctx, semdb.NoteMetadataDelta{
			State: semdb.NoteMetadataState{
				NotesHash:    metaState.NotesHash + "-del",
				RawNotesHash: metaState.RawNotesHash,
				LoadedAt:     metaState.LoadedAt + 1,
				Ready:        true,
			},
			DeletedPaths: []string{"people/Alice.md"},
		}))
		candReq := FieldCandidatesRequest{Field: "owner", Limit: 10}
		wantCand, err := genDC.FieldCandidates(ctx, viewconfig.GeneratedTypeID("Task"), candReq)
		require.NoError(t, err)
		spyDC.reset()
		gotCand, err := fastDC.FieldCandidates(ctx, viewconfig.GeneratedTypeID("Task"), candReq)
		require.NoError(t, err)
		require.Equal(t, wantCand, gotCand)
		require.Equal(t, 1, spyDC.editCandidatesCalls)

		// 2. Single-occurrence undeclared inline property on a note always sets
		// FieldCapability.List=true matching general hydration ([]string).
		inlineCapFiles := map[string]string{
			"tasks/t1.md": "---\nstatus: doing\ncreated-at: 2026-05-01T10:00:00Z\n---\n# Task\nnote-tag:: single\n",
		}
		_, spyIC, fastIC, genIC := buildIndexedViewsFixture(t, indexedViewsParitySchema, inlineCapFiles, nil)
		icReq := ExecuteRequest{Variant: "table", Sort: []viewconfig.SortSpec{{Field: "createdAt", Direction: "desc"}}}
		wantIC, err := genIC.Execute(ctx, viewconfig.GeneratedTypeID("Task"), icReq)
		require.NoError(t, err)
		spyIC.reset()
		gotIC, err := fastIC.Execute(ctx, viewconfig.GeneratedTypeID("Task"), icReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantIC, gotIC)
		require.Positive(t, spyIC.pageNodesCalls)
		require.True(t, capabilityByKey(wantIC.Capabilities, "inline.note-tag").List)
		require.True(t, capabilityByKey(gotIC.Capabilities, "inline.note-tag").List)
	})

	t.Run("runtime filter bindings execute once and preserve warnings/values through fallback", func(t *testing.T) {
		mineFiles := map[string]string{
			"people/alice.md": "---\nname: Alice\n---\n# Alice\n",
			"meetings/m1.md":  "---\nheld: 2026-05-01\n---\n# Meeting\n- [ ] Ship feature #action-item assignee:: [[people/alice]] due:: 2026-05-05 ^a1\n",
			"meetings/m2.md":  "---\nheld: 2026-05-02\n---\n# Meeting 2\n- [ ] Other item #action-item due:: 2026-05-06 ^a2\n",
		}
		mineViews := []viewconfig.ViewDefinition{{
			APIVersion: viewconfig.APIVersion, ID: "custom.action-items-mine", Name: "My Action Items",
			SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindOntologyType, Type: "ActionItem"},
			Mount:      viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone},
			Defaults: viewconfig.DefaultsSpec{
				First: 10,
				Group: &viewconfig.GroupSpec{Field: "done"},
				Sort:  []viewconfig.SortSpec{{Field: "done", Direction: "asc"}, {Field: "due", Direction: "asc"}},
				Filters: []viewconfig.FilterSpec{
					{Field: "assignee", Op: "eq", ValueFrom: "ontology.currentUser.resolvedRef"},
				},
			},
			Variants: viewconfig.VariantSet{Table: &viewconfig.TableVariant{Columns: []viewconfig.ViewColumn{{Field: "title"}, {Field: "assignee"}, {Field: "due"}}}},
		}}
		_, spyMine, fastBase, genBase := buildIndexedViewsFixture(t, indexedViewsParitySchema, mineFiles, mineViews)
		newWithRuntime := func(base *Service, rt ontologyquery.OntologyRuntimeProvider) *Service {
			opts := base.opts
			opts.SourceResolver = nil
			opts.QueryDeps.OntologyRuntime = rt
			return New(opts)
		}

		// 1. Transient failure on first CurrentUser call, success on second:
		// must bind once, return 0 rows, and preserve current_user_unavailable warning.
		fastFlaky := &flakyCurrentUserRuntime{failFirst: true, resolvedRef: "[[people/alice]]"}
		genFlaky := &flakyCurrentUserRuntime{failFirst: true, resolvedRef: "[[people/alice]]"}
		fastSvcFlaky := newWithRuntime(fastBase, fastFlaky)
		genSvcFlaky := newWithRuntime(genBase, genFlaky)

		wantFail, err := genSvcFlaky.Execute(ctx, "custom.action-items-mine", ExecuteRequest{})
		require.NoError(t, err)
		spyMine.reset()
		gotFail, err := fastSvcFlaky.Execute(ctx, "custom.action-items-mine", ExecuteRequest{})
		require.NoError(t, err)
		assertExecuteParity(t, wantFail, gotFail)
		require.Equal(t, 1, fastFlaky.calls)
		require.Equal(t, 1, genFlaky.calls)
		require.Empty(t, gotFail.Rows)
		require.NotEmpty(t, gotFail.Warnings)
		require.Equal(t, "current_user_unavailable", gotFail.Warnings[0].Code)
		require.Zero(t, spyMine.pageNodesCalls)

		// 2. Successful CurrentUser call followed by residual filter fallback:
		// must still invoke CurrentUser only once and return matching rows.
		fastOK := &flakyCurrentUserRuntime{failFirst: false, resolvedRef: "[[people/alice]]"}
		genOK := &flakyCurrentUserRuntime{failFirst: false, resolvedRef: "[[people/alice]]"}
		fastSvcOK := newWithRuntime(fastBase, fastOK)
		genSvcOK := newWithRuntime(genBase, genOK)
		residualReq := ExecuteRequest{
			Filters: []viewconfig.FilterSpec{
				{Field: "assignee", Op: "eq", ValueFrom: "ontology.currentUser.resolvedRef"},
				{Field: "title", Op: "contains", Value: "Ship"},
			},
		}
		wantOK, err := genSvcOK.Execute(ctx, "custom.action-items-mine", residualReq)
		require.NoError(t, err)
		spyMine.reset()
		gotOK, err := fastSvcOK.Execute(ctx, "custom.action-items-mine", residualReq)
		require.NoError(t, err)
		assertExecuteParity(t, wantOK, gotOK)
		require.Equal(t, 1, fastOK.calls)
		require.Equal(t, 1, genOK.calls)
		require.Len(t, gotOK.Rows, 1)
		require.Zero(t, spyMine.pageNodesCalls)
	})
}

type flakyCurrentUserRuntime struct {
	failFirst   bool
	resolvedRef string
	calls       int
}

func (f *flakyCurrentUserRuntime) AuthoringGuide(context.Context, ontologyquery.OntologyAuthoringGuideRequest) (ontologyquery.OntologyAuthoringGuide, error) {
	return ontologyquery.OntologyAuthoringGuide{}, nil
}

func (f *flakyCurrentUserRuntime) NextID(context.Context, ontologyquery.OntologyNextIDRequest) (ontologyquery.OntologyNextID, error) {
	return ontologyquery.OntologyNextID{}, nil
}

func (f *flakyCurrentUserRuntime) CurrentUser(context.Context) (ontologyquery.OntologyCurrentUser, error) {
	f.calls++
	if f.failFirst && f.calls == 1 {
		return ontologyquery.OntologyCurrentUser{}, fmt.Errorf("transient current-user lookup error")
	}
	return ontologyquery.OntologyCurrentUser{
		Configured:  true,
		Found:       true,
		TypeName:    "Person",
		ResolvedRef: f.resolvedRef,
	}, nil
}

// A view row's updatedAt is the note file's time even when the type declares
// that field, so every sort on it follows the time the row shows.
func TestDeclaredUpdatedAtViewSortFollowsShownTime(t *testing.T) {
	base := time.Now().Add(-10 * time.Hour).Truncate(time.Second)
	_, _, fast, general := buildIndexedViewsFixtureWithMtimes(t, `
type Doc @node(paths: ["docs/*.md"]) { updatedAt: String @field(source: "updatedAt") }
`, map[string]string{
		"docs/a.md": "---\nupdatedAt: \"2026-01-01\"\n---\n# A\n",
		"docs/b.md": "---\nupdatedAt: \"2026-06-01\"\n---\n# B\n",
		"docs/c.md": "---\nupdatedAt: \"2026-03-01\"\n---\n# C\n",
	}, map[string]time.Time{"docs/a.md": base.Add(3 * time.Hour), "docs/b.md": base.Add(time.Hour), "docs/c.md": base.Add(2 * time.Hour)}, nil)
	issues := viewconfig.SortSpec{Field: "hasIssues", Direction: "desc"}
	updated := viewconfig.SortSpec{Field: "updatedAt", Direction: "desc"}
	for _, tc := range []struct {
		sorts []viewconfig.SortSpec
		want  []string
	}{
		{[]viewconfig.SortSpec{updated}, []string{"docs/a.md", "docs/c.md", "docs/b.md"}},
		{[]viewconfig.SortSpec{issues, updated}, []string{"docs/a.md", "docs/c.md", "docs/b.md"}},
		{[]viewconfig.SortSpec{{Field: " updatedAt ", Direction: "desc"}}, []string{"docs/a.md", "docs/c.md", "docs/b.md"}},
		{[]viewconfig.SortSpec{{Field: "frontmatter.updatedAt", Direction: "desc"}}, []string{"docs/b.md", "docs/c.md", "docs/a.md"}},
	} {
		for _, svc := range []*Service{fast, general} {
			got, err := svc.Execute(context.Background(), viewconfig.GeneratedTypeID("Doc"), ExecuteRequest{Variant: "table", Sort: tc.sorts})
			require.NoError(t, err)
			require.Len(t, got.Rows, 3)
			for i, path := range tc.want {
				require.Equal(t, path, got.Rows[i].Path)
				require.Equal(t, got.Rows[i].UpdatedAt, got.Rows[i].Fields["updatedAt"])
			}
		}
	}
}

// Staged edits merge with committed rows in memory by the declared value, so
// the sort keeps the field's type: 10 sorts after 9.
func TestDeclaredUpdatedAtViewSortKeepsTypeUnderOverlay(t *testing.T) {
	_, _, _, general := buildIndexedViewsFixture(t, `
type Doc @node(paths: ["docs/*.md"]) { updatedAt: Int @field(source: "updatedAt") }
`, map[string]string{
		"docs/a.md": "---\nupdatedAt: 9\n---\n# A\n",
		"docs/b.md": "---\nupdatedAt: 10\n---\n# B\n",
		"docs/c.md": "---\nupdatedAt: 1\n---\n# C\n",
	}, nil)
	overlay := &ontologyquery.ReadOverlay{
		SourceFormat:         "markdown",
		UpdatedContentByPath: map[string]string{"docs/c.md": "---\nupdatedAt: 2\n---\n# C\n"},
		TouchedPaths:         []string{"docs/c.md"},
	}
	index, err := noderead.BuildReadOverlayIndex(context.Background(), general.opts.Schema, overlay)
	require.NoError(t, err)
	overlay.Index = index
	opts := general.opts
	opts.ReadOverlay = overlay
	opts.SourceResolver = nil
	got, err := New(opts).Execute(context.Background(), viewconfig.GeneratedTypeID("Doc"), ExecuteRequest{
		Variant: "table", Sort: []viewconfig.SortSpec{{Field: "updatedAt", Direction: "desc"}},
	})
	require.NoError(t, err)
	require.Len(t, got.Rows, 3)
	require.Equal(t, []string{"docs/b.md", "docs/a.md", "docs/c.md"}, []string{got.Rows[0].Path, got.Rows[1].Path, got.Rows[2].Path})
}
