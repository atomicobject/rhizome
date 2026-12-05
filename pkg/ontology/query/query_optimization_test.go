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

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

type atomicCountingNoteReader struct {
	*obsidian.Note
	contents atomic.Int64
}

func (r *atomicCountingNoteReader) GetContents(vaultDef obsidian.VaultDefinition, path string) (string, error) {
	r.contents.Add(1)
	return r.Note.GetContents(vaultDef, path)
}

type queryHydrationSpyStore struct {
	Store
	mu              sync.Mutex
	metadataCalls   int
	propertyCalls   int
	lastProps       [][]string
	lastPropPaths   [][]string
	tagCalls        int
	assessmentCalls int
	issueFlagCalls  int
}

func (s *queryHydrationSpyStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	s.mu.Lock()
	s.metadataCalls++
	s.mu.Unlock()
	return s.Store.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func (s *queryHydrationSpyStore) CurrentNotePropertyValues(ctx context.Context, notePaths []string, onlyProperties []string, sourceFilter semdb.NotePropertySource) ([]semdb.NotePropertyValueRow, error) {
	s.mu.Lock()
	s.propertyCalls++
	s.lastProps = append(s.lastProps, append([]string(nil), onlyProperties...))
	s.lastPropPaths = append(s.lastPropPaths, append([]string(nil), notePaths...))
	s.mu.Unlock()
	return s.Store.CurrentNotePropertyValues(ctx, notePaths, onlyProperties, sourceFilter)
}

func (s *queryHydrationSpyStore) CurrentNoteTags(ctx context.Context, notePaths []string) ([]semdb.NoteTagRow, error) {
	s.mu.Lock()
	s.tagCalls++
	s.mu.Unlock()
	return s.Store.CurrentNoteTags(ctx, notePaths)
}

func (s *queryHydrationSpyStore) OntologyAssessmentsByPaths(ctx context.Context, notePaths []string) (map[string]semdb.OntologyNoteAssessmentRow, error) {
	s.mu.Lock()
	s.assessmentCalls++
	s.mu.Unlock()
	return s.Store.OntologyAssessmentsByPaths(ctx, notePaths)
}

func (s *queryHydrationSpyStore) OntologyAssessmentFlagsByPaths(ctx context.Context, notePaths []string) (map[string]semdb.OntologyAssessmentFlags, error) {
	s.mu.Lock()
	s.issueFlagCalls++
	s.mu.Unlock()
	return s.Store.OntologyAssessmentFlagsByPaths(ctx, notePaths)
}

func TestSectionSelectionReadsIndexOnlyClassification(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
enum ConfidenceGrade { high medium low }

type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String
}

type Reviewer @node(paths: ["reviewers/*.md"]) {
  name: String
}

type Story implements Section @node(locator: EMBEDDED) {
  status: String @field
}

type StoriesSection implements Section {
  stories: [Story!] @contains(level: H3)
}

type SourcesSection implements Section @node(locator: EMBEDDED) {
  confidence: String @field
  grade: ConfidenceGrade @field
  reviewer: Reviewer @link(includeBodyLinks: false, includeBacklinks: false)
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
  incoming: [SourceDoc!] @neighbors(direction: INBOUND, type: "SourceDoc", scope: SUBTREE)
  bothDir: [SourceDoc!] @neighbors(direction: BOTH, type: "SourceDoc", scope: SUBTREE)
}

type AmbiguousSection implements Section {
  note: String @field
}

type Claim @node(paths: ["claims/*.md"]) {
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
  storiesSection: StoriesSection @contains(level: H2, heading: "Stories")
}

type AmbigClaim @node(paths: ["ambig/*.md"]) {
  ambigOne: AmbiguousSection @contains(level: H2, heading: "Alpha")
  ambigTwo: [AmbiguousSection!] @contains(level: H2)
}
`, map[string]string{
		"claims/c1.md": "---\ntype: Claim\n---\n# C1\n\n## Sources\n\nconfidence:: high\n",
	})

	classifyOn := func(t *testing.T, typeName, query, sectionFieldName string) bool {
		t.Helper()
		prepared, errs := Prepare(env.execSchema, query)
		require.Empty(t, errs)
		rootField := prepared.Operation.SelectionSet[0].(*ast.Field)
		parentDef := env.execSchema.Schema.Types[typeName]
		for _, sel := range rootField.SelectionSet {
			if f, ok := sel.(*ast.Field); ok && f.Name == sectionFieldName {
				return SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, f)
			}
		}
		t.Fatalf("section field %s not found in query", sectionFieldName)
		return false
	}
	classify := func(t *testing.T, query string, sectionFieldName string) bool {
		return classifyOn(t, "Claim", query, sectionFieldName)
	}

	require.True(t, classify(t, `{ claim(first: 5) { sourcesSection { __typename id nodeId nodeKind notePath path ref { ref kind notePath fragment nodeId structural typeName } resolvedType title updatedAt issueCount confidence grade reviewer { path } sources { path title } } } }`, "sourcesSection"))
	require.True(t, classify(t, `fragment SecFields on SourcesSection { title confidence sources { path } } query { claim(first: 5) { sourcesSection { ...SecFields } } }`, "sourcesSection"))
	require.True(t, classify(t, `{ claim(first: 5) { storiesSection { title stories { title status ref { structural } } } } }`, "storiesSection"))

	// Non-indexed fields must return false.
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { title content } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { title level } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { children { title } } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { workspace { fields { name } } } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { locator { status } } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { incoming { path } } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { sourcesSection { bothDir { path } } } }`, "sourcesSection"))
	require.False(t, classify(t, `{ claim(first: 5) { storiesSection { stories { title content } } } }`, "storiesSection"))
	// Ambiguous sibling sections sharing AmbiguousSection without distinct headings must return false.
	require.False(t, classifyOn(t, "AmbigClaim", `{ ambigClaim(first: 5) { ambigOne { title } } }`, "ambigOne"))
	require.False(t, classifyOn(t, "AmbigClaim", `{ ambigClaim(first: 5) { ambigTwo { title } } }`, "ambigTwo"))
}

func TestIndexBackedMarkdownSectionsEquivalenceErrorsWarningsAndZeroDiskOpens(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
enum ConfidenceGrade { high medium low }

type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String
}

type Reviewer @node(paths: ["reviewers/*.md"]) {
  name: String
}

type Story implements Section @node(locator: EMBEDDED) {
  status: String @field
}

type StoriesSection implements Section {
  stories: [Story!] @contains(level: H3)
}

type SourcesSection implements Section @node(locator: EMBEDDED) {
  confidence: String @field
  grade: ConfidenceGrade @field
  reviewers: [Reviewer!] @link(includeBodyLinks: false, includeBacklinks: false)
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
}

type RequiredSection implements Section {
  note: String @field
}

type Claim @node(paths: ["claims/*.md"]) {
  status: String
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
  storiesSection: StoriesSection @contains(level: H2, heading: "Stories")
  requiredSection: RequiredSection @contains(level: H2, heading: "Must Exist", required: true)
}
`, map[string]string{
		"sources/s1.md":   "---\ntype: SourceDoc\nsummary: First source\n---\n# Source One\n",
		"sources/s2.md":   "---\ntype: SourceDoc\nsummary: Second source\n---\n# Source Two\n",
		"reviewers/r1.md": "---\ntype: Reviewer\nname: Alice\n---\n# Alice\n",
		"claims/good.md": `---
type: Claim
status: verified
---

# Good Claim

## Sources

confidence:: high
grade:: high
reviewers:: [[r1]]
reviewers:: [[s1]]
reviewers:: [[nonexistent]]

Supported by [[s1]] and [[s2]].

## Stories

### Story Alpha
status:: ready
^story-alpha

### Story Beta
status:: draft
^story-beta

## Must Exist

note:: present
`,
		"claims/missing-req.md": `---
type: Claim
status: draft
---

# Missing Required

## Sources

confidence:: low
`,
		"claims/dup-heading.md": `---
type: Claim
status: draft
---

# Duplicate Heading

## Sources

confidence:: low

## Sources

confidence:: medium

## Must Exist

note:: ok
`,
	})

	// 1. Index-backed read on valid claim must open ZERO files from disk and match projected output!
	indexQuery := `{
		claim(path: "claims/good.md") {
			path
			sourcesSection {
				__typename
				id
				nodeId
				nodeKind
				notePath
				path
				resolvedType
				title
				ref { ref kind notePath fragment nodeId structural typeName }
				confidence
				grade
				reviewers { path title }
				sources { path title }
			}
			storiesSection {
				title
				stories {
					title
					status
					ref { kind notePath fragment nodeId structural typeName }
				}
			}
			requiredSection { title note }
		}
	}`
	projQuery := `{
		claim(path: "claims/good.md") {
			path
			sourcesSection {
				level
				__typename
				id
				nodeId
				nodeKind
				notePath
				path
				resolvedType
				title
				ref { ref kind notePath fragment nodeId structural typeName }
				confidence
				grade
				reviewers { path title }
				sources { path title }
			}
			storiesSection {
				level
				title
				stories {
					level
					title
					status
					ref { kind notePath fragment nodeId structural typeName }
				}
			}
			requiredSection { level title note }
		}
	}`

	prepIndex, errs := Prepare(env.execSchema, indexQuery)
	require.Empty(t, errs)
	prepProj, errs := Prepare(env.execSchema, projQuery)
	require.Empty(t, errs)

	reader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	deps := env.deps(nil)
	deps.NoteReader = reader

	indexRes := Execute(context.Background(), deps, env.schema, prepIndex)
	require.Empty(t, indexRes.Errors)
	require.Equal(t, int64(0), reader.contents.Load(), "index-backed Markdown section read must perform zero disk opens")

	projReader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	projDeps := env.deps(nil)
	projDeps.NoteReader = projReader
	projRes := Execute(context.Background(), projDeps, env.schema, prepProj)
	require.Empty(t, projRes.Errors)
	require.Greater(t, projReader.contents.Load(), int64(0), "projected read with level must read from disk")

	// Strip the extra `level` field from projected output and compare full deep equivalence!
	projClaim := projRes.Data["claim"].([]any)[0].(map[string]any)
	delete(projClaim["sourcesSection"].(map[string]any), "level")
	delete(projClaim["storiesSection"].(map[string]any), "level")
	for _, st := range projClaim["storiesSection"].(map[string]any)["stories"].([]any) {
		delete(st.(map[string]any), "level")
	}
	delete(projClaim["requiredSection"].(map[string]any), "level")

	indexClaim := indexRes.Data["claim"].([]any)[0].(map[string]any)
	require.Equal(t, projClaim, indexClaim)

	// Verify link_target_missing and wrong_target_type warnings match projected reads identically!
	require.Equal(t, projRes.Extensions["warnings"], indexRes.Extensions["warnings"])
	warnings, _ := indexRes.Extensions["warnings"].([]Warning)
	codes := make([]string, 0, len(warnings))
	for _, w := range warnings {
		codes = append(codes, w.Code)
	}
	require.ElementsMatch(t, []string{"wrong_target_type", "link_target_missing"}, codes)

	// 2. Missing required section error (with zero disk opens!).
	prepMissing, errs := Prepare(env.execSchema, `{ claim(path: "claims/missing-req.md") { requiredSection { title } } }`)
	require.Empty(t, errs)
	missingReader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	missingDeps := env.deps(nil)
	missingDeps.NoteReader = missingReader
	missingRes := Execute(context.Background(), missingDeps, env.schema, prepMissing)
	require.Len(t, missingRes.Errors, 1)
	require.Contains(t, missingRes.Errors[0].Message, "required section Claim.requiredSection is missing")
	require.Equal(t, int64(0), missingReader.contents.Load())

	// 3. Duplicate singular section heading error (with zero disk opens!).
	prepDup, errs := Prepare(env.execSchema, `{ claim(path: "claims/dup-heading.md") { sourcesSection { title } } }`)
	require.Empty(t, errs)
	dupReader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	dupDeps := env.deps(nil)
	dupDeps.NoteReader = dupReader
	dupRes := Execute(context.Background(), dupDeps, env.schema, prepDup)
	require.Len(t, dupRes.Errors, 1)
	require.Contains(t, dupRes.Errors[0].Message, "section Claim.sourcesSection must match a single heading")
	require.Equal(t, int64(0), dupReader.contents.Load())

	// 4. ReadOverlay touched note bypasses index-backed read and projects preview edits!
	overlayDeps := env.deps(nil)
	overlayDeps.ReadOverlay = &noderead.ReadOverlay{
		SourceFormat: "markdown",
		UpdatedContentByPath: map[string]string{
			"claims/good.md": "---\ntype: Claim\nstatus: verified\n---\n\n# Good Claim\n\n## Sources\n\nconfidence:: overlay-low\ngrade:: low\n\nSupported by [[s2]].\n\n## Stories\n\n### Story Alpha\nstatus:: updated\n^story-alpha\n\n## Must Exist\n\nnote:: preview\n",
		},
	}
	overlayRes := Execute(context.Background(), overlayDeps, env.schema, prepIndex)
	require.Empty(t, overlayRes.Errors)
	overlayClaim := overlayRes.Data["claim"].([]any)[0].(map[string]any)
	overlaySources := overlayClaim["sourcesSection"].(map[string]any)
	require.Equal(t, "overlay-low", overlaySources["confidence"])
	require.Equal(t, "low", overlaySources["grade"])
	require.Len(t, overlaySources["sources"].([]any), 1)
}

func TestSelectiveHydrationSkipsUnusedQueriesAndHandlesFragmentsAndResiduals(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type NoteItem @node(paths: ["items/*.md"]) {
  status: String
  category: String
  owner: String
}
`, map[string]string{
		"items/a.md": "---\ntype: NoteItem\nstatus: active\ncategory: cat-a\nowner: team-a\ntags: [t1]\n---\n# Item A\n",
		"items/b.md": "---\ntype: NoteItem\nstatus: draft\ncategory: cat-b\nowner: team-b\ntags: [t2]\n---\n# Item B\n",
	})

	// Path-only query: zero metadata, property, tag, assessment, or issue flag reads!
	t.Run("path only skips metadata properties tags issues and assessments", func(t *testing.T) {
		spy := &queryHydrationSpyStore{Store: env.store}
		deps := env.deps(nil)
		deps.Store = spy
		deps.ExactNoteMetadataRows = nil
		deps.ExactNotePropertyValues = nil
		deps.ExactNoteTags = nil
		prepared, errs := Prepare(env.execSchema, `{ noteItem(first: 10) { path nodeId nodeKind resolvedType __typename } }`)
		require.Empty(t, errs)
		res := Execute(context.Background(), deps, env.schema, prepared)
		require.Empty(t, res.Errors)
		require.Len(t, res.Data["noteItem"].([]any), 2)
		require.Zero(t, spy.metadataCalls)
		require.Zero(t, spy.propertyCalls)
		require.Zero(t, spy.tagCalls)
		require.Zero(t, spy.assessmentCalls)
		require.Zero(t, spy.issueFlagCalls)
	})

	// Named fragment + residual filter (contains is residual) hydrates only requested props!
	t.Run("fragment spread and residual filter hydrate exact needed properties", func(t *testing.T) {
		spy := &queryHydrationSpyStore{Store: env.store}
		deps := env.deps(nil)
		deps.Store = spy
		deps.ExactNoteMetadataRows = nil
		deps.ExactNotePropertyValues = nil
		deps.ExactNoteTags = nil
		prepared, errs := Prepare(env.execSchema, `
			fragment StatusFrag on NoteItem { status }
			query {
				noteItem(first: 10, filters: [{ field: "category", op: contains, value: "cat-a" }]) {
					path
					title
					...StatusFrag
				}
			}
		`)
		require.Empty(t, errs)
		res := Execute(context.Background(), deps, env.schema, prepared)
		require.Empty(t, res.Errors)
		items := res.Data["noteItem"].([]any)
		require.Len(t, items, 1)
		row := items[0].(map[string]any)
		require.Equal(t, "items/a.md", row["path"])
		require.Equal(t, "Item A", row["title"])
		require.Equal(t, "active", row["status"])
		require.Equal(t, 1, spy.metadataCalls)
		require.Equal(t, 1, spy.propertyCalls)
		require.ElementsMatch(t, []string{"category", "status"}, spy.lastProps[0])
		require.Zero(t, spy.tagCalls)
		require.Zero(t, spy.issueFlagCalls)
		require.Equal(t, 1, spy.assessmentCalls)
	})
}

func TestMultiRootConcurrentExecutionDeterministicOrderingAndRace(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Target @node(paths: ["targets/*.md"]) {
  label: String
}

type Sec implements Section @node(locator: EMBEDDED) {
  targets: [Target!] @link(includeBodyLinks: false, includeBacklinks: false)
}

type ReqSec implements Section {
  body: String @field
}

type Doc @node(paths: ["docs/*.md"]) {
  status: String
  sec: Sec @contains(level: H2, heading: "Links")
  req: ReqSec @contains(level: H2, heading: "Required", required: true)
}
`, map[string]string{
		"targets/t1.md": "---\ntype: Target\nlabel: T1\n---\n# T1\n",
		"docs/a.md":     "---\ntype: Doc\nstatus: active\n---\n# Doc A\n\n## Links\n\ntargets:: [[t1]]\ntargets:: [[missing-one]]\n\n## Required\n\nbody:: ok\n",
		"docs/b.md":     "---\ntype: Doc\nstatus: draft\n---\n# Doc B\n\n## Links\n\ntargets:: [[missing-two]]\n",
	})

	queryStr := `
		fragment TopRoots on Query {
			active: doc(first: 10, filters: [{ field: "status", op: eq, value: "active" }]) { path title updatedAt issueCount sec { targets { path } } }
			dupKey: doc(first: 1, filters: [{ field: "status", op: eq, value: "draft" }]) { path }
		}
		query {
			...TopRoots
			dupKey: doc(first: 1, filters: [{ field: "status", op: eq, value: "active" }]) { path }
			missingReq: doc(path: "docs/b.md") { path req { title } sec { targets { path } } }
			capped: nodes(refs: ["docs/a.md", "docs/b.md"], first: 1) { items { requestedRef } }
			targets: target(first: 1) { path title label }
		}
	`
	prepared, errs := Prepare(env.execSchema, queryStr)
	require.Empty(t, errs)

	var baselineJSON []byte
	for i := range 10 {
		res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		// Verify last-write-wins for duplicate response key `dupKey`.
		dupRows := res.Data["dupKey"].([]any)
		require.Len(t, dupRows, 1)
		require.Equal(t, "docs/a.md", dupRows[0].(map[string]any)["path"], "last-write-wins must hold for duplicate root key")

		// Verify deterministic error, warning, truncation, and typedRoots ordering.
		require.Len(t, res.Errors, 1)
		require.Equal(t, []string{"missingReq", "req"}, res.Errors[0].Path)

		warnings, _ := res.Extensions["warnings"].([]Warning)
		require.Len(t, warnings, 2)
		require.Equal(t, "active", warnings[0].Path[0])
		require.Equal(t, "missingReq", warnings[1].Path[0])

		truncated, _ := res.Extensions["truncated"].([]truncatedRead)
		require.Len(t, truncated, 1)
		require.Equal(t, []string{"capped"}, truncated[0].Path)

		typedRoots, _ := res.Extensions["typedRoots"].(map[string]typedRootCoverage)
		require.Contains(t, typedRoots, "active")
		require.Contains(t, typedRoots, "dupKey")
		require.Contains(t, typedRoots, "missingReq")
		require.Contains(t, typedRoots, "targets")

		encoded, err := json.Marshal(res)
		require.NoError(t, err)
		if i == 0 {
			baselineJSON = encoded
		} else {
			require.Equal(t, string(baselineJSON), string(encoded), "multi-root concurrent execution must produce byte-identical deterministic JSON")
		}
	}
}

func TestFlagGatedAssessmentFastPath(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
enum Status { active draft }

type NoteItem @node(paths: ["items/*.md"]) {
  status: Status
  count: Int
  requiredLabel: String!
}
`, map[string]string{
		"items/healthy.md": "---\ntype: NoteItem\nstatus: active\ncount: 42\nrequired-label: ok\n---\n# Healthy\n",
		"items/broken.md":  "---\ntype: NoteItem\nstatus: invalid_enum\ncount: not_an_int\n---\n# Broken\n",
	})

	// 0. When MaterializationVersion is stale (0), issue-gated reads safely fall back to decoding assessments.
	spyStale := &queryHydrationSpyStore{Store: env.store}
	depsStale := env.deps(nil)
	depsStale.Store = spyStale
	prepared, errs := Prepare(env.execSchema, `{ noteItem(path: "items/healthy.md") { path status count requiredLabel } }`)
	require.Empty(t, errs)
	resStale := Execute(context.Background(), depsStale, env.schema, prepared)
	require.Empty(t, resStale.Errors)
	require.Equal(t, 1, spyStale.assessmentCalls, "stale materialization must fall back to full assessment decode")
	require.Equal(t, 0, spyStale.issueFlagCalls)

	// Mark persisted schema state at current materialization version (as production indexing does).
	state, err := env.store.GetOntologySchemaState(context.Background())
	require.NoError(t, err)
	state.MaterializationVersion = ontology.OntologyMaterializationVersion
	require.NoError(t, env.store.UpsertOntologySchemaState(context.Background(), state))

	// 1. Healthy note skips decoding assessment_json when materialized flags are current.
	spy := &queryHydrationSpyStore{Store: env.store}
	deps := env.deps(nil)
	deps.Store = spy
	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	rows := res.Data["noteItem"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	require.Equal(t, "active", row["status"])
	require.Equal(t, int64(42), row["count"])
	require.Equal(t, "ok", row["requiredLabel"])
	require.Equal(t, 0, spy.assessmentCalls, "healthy notes must not decode assessment_json when materialized flags are current")
	require.GreaterOrEqual(t, spy.issueFlagCalls, 1)

	// 2. Broken note has has_issues=1, so it loads its assessment and enforces optional-null + required-error semantics.
	spyBroken := &queryHydrationSpyStore{Store: env.store}
	depsBroken := env.deps(nil)
	depsBroken.Store = spyBroken
	preparedBroken, errs := Prepare(env.execSchema, `{ noteItem(path: "items/broken.md") { path status count requiredLabel } }`)
	require.Empty(t, errs)
	resBroken := Execute(context.Background(), depsBroken, env.schema, preparedBroken)
	require.NotEmpty(t, resBroken.Errors, "missing requiredLabel must report a field error")
	brokenRows := resBroken.Data["noteItem"].([]any)
	require.Len(t, brokenRows, 1)
	brokenRow := brokenRows[0].(map[string]any)
	require.Nil(t, brokenRow["status"], "invalid optional enum must resolve to null")
	require.Nil(t, brokenRow["count"], "invalid optional Int must resolve to null")
	require.Equal(t, 1, spyBroken.assessmentCalls, "issue-bearing note must decode its assessment")
}

// S1: Concurrent roots sharing one named fragment must not race on shared
// selection slices during section prefetch batching.
func TestConcurrentMultiRootSharedFragmentSectionPrefetchRaceFree(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String
}

type Reviewer @node(paths: ["reviewers/*.md"]) {
  name: String
}

type SourcesSection implements Section @node(locator: EMBEDDED) {
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
  reviewer: Reviewer @link(includeBodyLinks: false, includeBacklinks: false)
}

type Claim @node(paths: ["claims/*.md"]) {
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
}
`, map[string]string{
		"sources/s1.md":   "---\ntype: SourceDoc\nsummary: S1\n---\n# S1\n",
		"reviewers/r1.md": "---\ntype: Reviewer\nname: Alice\n---\n# Alice\n",
		"claims/c1.md":    "---\ntype: Claim\n---\n# C1\n\n## Sources\n\nreviewer:: [[r1]]\nSee [[s1]].\n",
		"claims/c2.md":    "---\ntype: Claim\n---\n# C2\n\n## Sources\n\nreviewer:: [[r1]]\nSee [[s1]].\n",
	})

	prepared, errs := Prepare(env.execSchema, `
		fragment ClaimWithSources on Claim {
			path
			sourcesSection {
				sources { path summary }
				reviewer { path name }
			}
		}
		query {
			a: claim(first: 10) { ...ClaimWithSources }
			b: claim(first: 10) { ...ClaimWithSources }
			c: claim(first: 10) { ...ClaimWithSources }
		}
	`)
	require.Empty(t, errs)

	for range 5 {
		res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, res.Errors)
		require.Len(t, res.Data["a"].([]any), 2)
		require.Len(t, res.Data["b"].([]any), 2)
		require.Len(t, res.Data["c"].([]any), 2)
	}
}

// S2: Indexed outbound SUBTREE neighbors preserve authored source order for
// first: N, matching projected execution and falling back cleanly when
// occurrences_json is missing on older rows.
func TestIndexedSectionSubtreeOutboundPreservesAuthoredOrder(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String
}

type SourcesSection implements Section @node(locator: EMBEDDED) {
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
}

type Claim @node(paths: ["claims/*.md"]) {
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
}
`, map[string]string{
		"sources/z.md": "---\ntype: SourceDoc\nsummary: Zulu\n---\n# Zulu\n",
		"sources/a.md": "---\ntype: SourceDoc\nsummary: Alpha\n---\n# Alpha\n",
		"claims/c1.md": "---\ntype: Claim\n---\n# C1\n\n## Sources\n\nFirst [[z]], then [[a]].\n",
	})

	indexedQ, errs := Prepare(env.execSchema, `{ claim(first: 5) { path sourcesSection { sources(first: 1) { path } } } }`)
	require.Empty(t, errs)
	projectedQ, errs := Prepare(env.execSchema, `{ claim(first: 5) { path sourcesSection { level sources(first: 1) { path } } } }`)
	require.Empty(t, errs)

	firstSourcePath := func(res Result) string {
		rows := res.Data["claim"].([]any)
		require.Len(t, rows, 1)
		sec := rows[0].(map[string]any)["sourcesSection"].(map[string]any)
		srcs := sec["sources"].([]any)
		require.Len(t, srcs, 1)
		return srcs[0].(map[string]any)["path"].(string)
	}

	counter := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	deps := env.deps(nil)
	deps.NoteReader = counter
	indexedRes := Execute(context.Background(), deps, env.schema, indexedQ)
	require.Empty(t, indexedRes.Errors)
	require.Equal(t, "sources/z.md", firstSourcePath(indexedRes))
	require.Equal(t, int64(0), counter.contents.Load(), "indexed section subtree read must not open disk")

	projectedRes := Execute(context.Background(), env.deps(nil), env.schema, projectedQ)
	require.Empty(t, projectedRes.Errors)
	require.Equal(t, "sources/z.md", firstSourcePath(projectedRes))

	// Clear occurrences_json (simulating a pre-v31 index) and verify fallback preserves authored order.
	_, err := env.store.DB().ExecContext(context.Background(), `UPDATE ontology_edges SET occurrences_json = '' WHERE provenance = 'section_neighbor'`)
	require.NoError(t, err)
	fallbackRes := Execute(context.Background(), env.deps(nil), env.schema, indexedQ)
	require.Empty(t, fallbackRes.Errors)
	require.Equal(t, "sources/z.md", firstSourcePath(fallbackRes), "fallback must preserve authored order when occurrences_json is absent")

	// S11: When occurrences_json is missing and the source file cannot be projected,
	// return a field error instead of silently reporting zero neighbors.
	require.NoError(t, os.Remove(filepath.Join(env.root, "claims/c1.md")))
	missingRes := Execute(context.Background(), env.deps(nil), env.schema, indexedQ)
	require.NotEmpty(t, missingRes.Errors, "unavailable fallback projection must report a field error instead of empty list")
}

// A2: Outbound subtree neighbor query with first: 1 must apply the limit before
// hydrating target properties, avoiding loading properties for unreturned neighbors.
func TestIndexedSectionSubtreeFirstLimitsHydratedTargets(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String
}

type SourcesSection implements Section @node(locator: EMBEDDED) {
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
}

type Claim @node(paths: ["claims/*.md"]) {
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
}
`, map[string]string{
		"sources/z.md": "---\ntype: SourceDoc\nsummary: Zulu\n---\n# Zulu\n",
		"sources/a.md": "---\ntype: SourceDoc\nsummary: Alpha\n---\n# Alpha\n",
		"claims/c1.md": "---\ntype: Claim\n---\n# C1\n\n## Sources\n\nFirst [[z]], then [[a]].\n",
	})

	deps := env.deps(nil)
	spy := &queryHydrationSpyStore{Store: env.store}
	deps.Store = spy

	prepared, errs := Prepare(env.execSchema, `{ claim(first: 5) { path sourcesSection { sources(first: 1) { path frontmatter } } } }`)
	require.Empty(t, errs)
	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	rows := res.Data["claim"].([]any)
	require.Len(t, rows, 1)
	srcs := rows[0].(map[string]any)["sourcesSection"].(map[string]any)["sources"].([]any)
	require.Len(t, srcs, 1)
	require.Equal(t, "sources/z.md", srcs[0].(map[string]any)["path"])
	require.Equal(t, [][]string{{"sources/z.md"}}, spy.lastPropPaths, "must hydrate properties only for the single retained target")
}

// C3: possibleConcreteTypes handles built-in Note/Node and intersectStrings
// distinguishes nil (unconstrained) from empty non-nil (disjoint).
func TestPossibleConcreteTypesNoteNodeAndIntersectStrings(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Alpha @node(paths: ["alpha/*.md"]) {
  name: String
}

type Beta @node(paths: ["beta/*.md"]) {
  name: String
}
`, map[string]string{
		"alpha/a.md": "---\ntype: Alpha\nname: A\n---\n# A\n",
	})
	exec := &executor{schema: env.schema}
	require.Equal(t, []string{"Alpha", "Beta"}, exec.possibleConcreteTypes("Note"))
	require.Equal(t, []string{"Alpha", "Beta"}, exec.possibleConcreteTypes("Node"))
	require.Equal(t, []string{"Alpha"}, intersectStrings(nil, []string{"Alpha"}))
	require.Empty(t, intersectStrings([]string{}, []string{"Alpha"}), "disjoint non-nil empty slice must not widen back to b")
}

// Verify indexed and projected section titles agree even for punctuation-only
// Markdown headings whose slug is empty and matches the filename stem.
func TestIndexedPunctuationMarkdownHeadingMatchesProjectedTitle(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type GenericSec implements Section {
  body: String @field
}

type Doc @node(paths: ["docs/*.md"]) {
  sections: [GenericSec!] @contains(level: H2)
}
`, map[string]string{
		"docs/---.md": "---\ntype: Doc\n---\n# Doc\n\n## ---\n\nbody:: punctuation\n",
	})

	indexedQ, errs := Prepare(env.execSchema, `{ doc(first: 5) { path sections { title body } } }`)
	require.Empty(t, errs)
	projectedQ, errs := Prepare(env.execSchema, `{ doc(first: 5) { path sections { level title body } } }`)
	require.Empty(t, errs)

	indexedRes := Execute(context.Background(), env.deps(nil), env.schema, indexedQ)
	require.Empty(t, indexedRes.Errors)
	projectedRes := Execute(context.Background(), env.deps(nil), env.schema, projectedQ)
	require.Empty(t, projectedRes.Errors)

	indexedSecs := indexedRes.Data["doc"].([]any)[0].(map[string]any)["sections"].([]any)
	projectedSecs := projectedRes.Data["doc"].([]any)[0].(map[string]any)["sections"].([]any)
	require.Len(t, indexedSecs, 1)
	require.Len(t, projectedSecs, 1)
	require.Equal(t, "---", projectedSecs[0].(map[string]any)["title"])
	require.Equal(t, projectedSecs[0].(map[string]any)["title"], indexedSecs[0].(map[string]any)["title"])
}

// S3: Overlapping heading selectors of different section types on the same
// parent cannot use the indexed path because ontology_nodes stores one binding.
func TestOverlappingDifferentTypeSectionSelectorsFallbackToProjection(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type IntroSection implements Section {
  note: String @field
}

type GenericSection implements Section {
  note: String @field
}

type Doc @node(paths: ["docs/*.md"]) {
  intro: IntroSection @contains(level: H2, heading: "Intro")
  allH2: [GenericSection!] @contains(level: H2)
}
`, map[string]string{
		"docs/d1.md": "---\ntype: Doc\n---\n# D1\n\n## Intro\n\nnote:: hello\n\n## Details\n\nnote:: world\n",
	})

	prepared, errs := Prepare(env.execSchema, `{ doc(first: 5) { path intro { title note } allH2 { title note } } }`)
	require.Empty(t, errs)
	rootField := prepared.Operation.SelectionSet[0].(*ast.Field)
	parentDef := env.execSchema.Schema.Types["Doc"]
	for _, sel := range rootField.SelectionSet {
		f, ok := sel.(*ast.Field)
		if !ok || (f.Name != "intro" && f.Name != "allH2") {
			continue
		}
		require.False(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, f),
			"overlapping section field %s must not be classified as index-only", f.Name)
	}

	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)
	rows := res.Data["doc"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	require.NotNil(t, row["intro"], "named H2 field must resolve even when sibling level-only H2 list exists")
	require.Equal(t, "Intro", row["intro"].(map[string]any)["title"])
	require.Len(t, row["allH2"].([]any), 2)
}

// Greptile P1: Cross-depth overlapping bindings of different section types
// (e.g., Note.direct H3 "Details" and Note.group H2 "Group" -> Group.details H3 "Details")
// cannot use the indexed path because indexNestedSectionTypes stores only one
// type per heading in ontology_nodes.
func TestCrossDepthOverlappingDifferentTypeSectionSelectorsFallbackToProjection(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type DirectDetails implements Section {
  note: String @field
}

type GroupDetails implements Section {
  note: String @field
}

type GroupSection implements Section {
  details: GroupDetails @contains(level: H3, heading: "Details")
}

type Doc @node(paths: ["docs/*.md"]) {
  direct: DirectDetails @contains(level: H3, heading: "Details")
  group: GroupSection @contains(level: H2, heading: "Group")
}
`, map[string]string{
		"docs/d1.md": "---\ntype: Doc\n---\n# D1\n\n## Group\n\n### Details\n\nnote:: shared\n",
	})

	prepared, errs := Prepare(env.execSchema, `{ doc(first: 5) { path direct { title note } group { title details { title note } } } }`)
	require.Empty(t, errs)
	rootField := prepared.Operation.SelectionSet[0].(*ast.Field)
	parentDef := env.execSchema.Schema.Types["Doc"]
	for _, sel := range rootField.SelectionSet {
		f, ok := sel.(*ast.Field)
		if !ok || (f.Name != "direct" && f.Name != "group") {
			continue
		}
		require.False(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, f),
			"cross-depth overlapping section field %s must not be classified as index-only", f.Name)
	}

	// Direct SectionSelectionReadsIndexOnly call on GroupSection.details must also reject.
	groupField := rootField.SelectionSet[2].(*ast.Field)
	detailsField := groupField.SelectionSet[1].(*ast.Field)
	require.False(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, env.execSchema.Schema.Types["GroupSection"], detailsField))

	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)
	rows := res.Data["doc"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	require.NotNil(t, row["direct"])
	require.Equal(t, "shared", row["direct"].(map[string]any)["note"])
	group := row["group"].(map[string]any)
	require.NotNil(t, group["details"])
	require.Equal(t, "shared", group["details"].(map[string]any)["note"])
}

func TestDisjointSiblingNestedSectionsStayIndexOnly(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type ItemSection implements Section {
  note: String @field
}

type GroupA implements Section {
  items: [ItemSection!] @contains(level: H3)
}

type GroupB implements Section {
  items: [ItemSection!] @contains(level: H3)
}

type Doc @node(paths: ["docs/*.md"]) {
  a: GroupA @contains(level: H2, heading: "Section A")
  b: GroupB @contains(level: H2, heading: "Section B")
}
`, map[string]string{
		"docs/d1.md": "---\ntype: Doc\n---\n# D1\n\n## Section A\n\n### One\n\nnote:: from-a\n\n## Section B\n\n### Two\n\nnote:: from-b\n",
	})

	prepared, errs := Prepare(env.execSchema, `{ doc(first: 5) { path a { items { title note } } b { items { title note } } } }`)
	require.Empty(t, errs)
	rootField := prepared.Operation.SelectionSet[0].(*ast.Field)
	parentDef := env.execSchema.Schema.Types["Doc"]
	for _, sel := range rootField.SelectionSet {
		f, ok := sel.(*ast.Field)
		if !ok || (f.Name != "a" && f.Name != "b") {
			continue
		}
		require.True(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, f),
			"disjoint sibling H2 section %s should stay index-only", f.Name)
	}

	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)
	row := res.Data["doc"].([]any)[0].(map[string]any)
	itemsA := row["a"].(map[string]any)["items"].([]any)
	itemsB := row["b"].(map[string]any)["items"].([]any)
	require.Len(t, itemsA, 1)
	require.Equal(t, "from-a", itemsA[0].(map[string]any)["note"])
	require.Len(t, itemsB, 1)
	require.Equal(t, "from-b", itemsB[0].(map[string]any)["note"])
}

// Greptile R2 P1: When Doc.a selects H2 "A" as Item at root scope (whole-note
// catalog scan) and sibling Doc.b selects H2 "B" containing H3 [Item!], a note
// with `## A` and `### A` under `## B` must not fail Doc.a with a duplicate-
// heading error; Doc.a must fall back to projection.
func TestTopLevelSectionSharingTypeWithNestedSiblingSectionFallsBackToProjection(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Item implements Section {
  note: String @field
}

type GroupB implements Section {
  items: [Item!] @contains(level: H3)
}

type Doc @node(paths: ["docs/*.md"]) {
  a: Item @contains(level: H2, heading: "A")
  b: GroupB @contains(level: H2, heading: "B")
}
`, map[string]string{
		"docs/d1.md": "---\ntype: Doc\n---\n# D1\n\n## A\n\nnote:: top-a\n\n## B\n\n### A\n\nnote:: nested-a\n",
	})

	prepared, errs := Prepare(env.execSchema, `{ doc(first: 5) { path a { title note } b { items { title note } } } }`)
	require.Empty(t, errs)
	rootField := prepared.Operation.SelectionSet[0].(*ast.Field)
	parentDef := env.execSchema.Schema.Types["Doc"]
	var aField, bField *ast.Field
	for _, sel := range rootField.SelectionSet {
		if f, ok := sel.(*ast.Field); ok {
			switch f.Name {
			case "a":
				aField = f
			case "b":
				bField = f
			}
		}
	}
	require.NotNil(t, aField)
	require.NotNil(t, bField)
	require.False(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, aField),
		"Doc.a shares Item with nested Doc.b.items across a whole-note catalog scan and must use projection")
	require.True(t, SectionSelectionReadsIndexOnly(env.schema, prepared.Document, parentDef, bField),
		"Doc.b.items is bounded to ## B's byte range and can remain index-only")

	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)
	row := res.Data["doc"].([]any)[0].(map[string]any)
	require.Equal(t, "top-a", row["a"].(map[string]any)["note"])
	itemsB := row["b"].(map[string]any)["items"].([]any)
	require.Len(t, itemsB, 1)
	require.Equal(t, "nested-a", itemsB[0].(map[string]any)["note"])
}

// Greptile P2: Section @link lists with first must cap targets before hydrating
// target note properties/tags in both indexed prefetch and projected fallback paths.
func TestSectionLinkListFirstHydratesOnlyCappedTargets(t *testing.T) {
	var docBuilder strings.Builder
	docBuilder.WriteString("---\ntype: Doc\n---\n# D1\n\n## Refs\n\nrefs:: [[wrong/w1]]\n")
	files := map[string]string{
		"wrong/w1.md": "---\ntype: Other\nstatus: wrong\n---\n# Wrong\n",
	}
	for i := 1; i <= 6; i++ {
		files[fmt.Sprintf("targets/t%d.md", i)] = fmt.Sprintf("---\ntype: Target\nstatus: s%d\n---\n# T%d\n", i, i)
		fmt.Fprintf(&docBuilder, "refs:: [[targets/t%d]]\n", i)
	}
	files["docs/d1.md"] = docBuilder.String()
	env := newCustomQueryTestEnv(t, `
type Target @node(paths: ["targets/*.md"]) {
  status: String
}

type Other @node(paths: ["wrong/*.md"]) {
  status: String
}

type RefsSection implements Section @node(locator: EMBEDDED) {
  refs: [Target!] @link(includeBodyLinks: false, includeBacklinks: false)
}

type Doc @node(paths: ["docs/*.md"]) {
  refs: RefsSection @contains(level: H2, heading: "Refs")
}
`, files)

	cases := []struct {
		name  string
		query string
	}{
		{
			name:  "indexed section prefetch",
			query: `{ doc(first: 5) { path refs { refs(first: 2) { path status } } } }`,
		},
		{
			name:  "projected section fallback",
			query: `{ doc(first: 5) { path refs { level refs(first: 2) { path status } } } }`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := &queryHydrationSpyStore{Store: env.store}
			prepared, errs := Prepare(env.execSchema, tc.query)
			require.Empty(t, errs)

			deps := env.deps(nil)
			deps.Store = spy
			res := Execute(context.Background(), deps, env.schema, prepared)
			require.Empty(t, res.Errors)
			require.NotEmpty(t, res.Extensions["warnings"], "leading wrong-type target should still emit wrong_target_type warning")

			refs := res.Data["doc"].([]any)[0].(map[string]any)["refs"].(map[string]any)["refs"].([]any)
			require.Len(t, refs, 2)
			require.Equal(t, "targets/t1.md", refs[0].(map[string]any)["path"])
			require.Equal(t, "s1", refs[0].(map[string]any)["status"])
			require.Equal(t, "targets/t2.md", refs[1].(map[string]any)["path"])
			require.Equal(t, "s2", refs[1].(map[string]any)["status"])

			hydratedTargetPaths := map[string]struct{}{}
			for _, batch := range spy.lastPropPaths {
				for _, p := range batch {
					if strings.HasPrefix(p, "targets/") || strings.HasPrefix(p, "wrong/") {
						hydratedTargetPaths[p] = struct{}{}
					}
				}
			}
			require.Equal(t, map[string]struct{}{
				"targets/t1.md": {},
				"targets/t2.md": {},
			}, hydratedTargetPaths, "only the first 2 valid link targets should have properties hydrated")
		})
	}
}
