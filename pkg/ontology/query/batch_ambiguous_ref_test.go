package query

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestExecute_NodesBatchDistinguishesAmbiguousFromMissingRefs(t *testing.T) {
	schemaSDL := `
type Person @node(paths: ["people/*.md"]) {
  title: String!
  code: String @field(source: "code") @identifier(preferred: true)
}

type Team @node(paths: ["teams/*.md"]) {
  title: String!
  code: String @field(source: "code") @identifier(preferred: true)
}
`
	files := map[string]string{
		"people/beta-test.md": "---\ntype: Person\ncode: SHARED-ID\naliases:\n  - SharedAlias\n---\n# Beta Person\n",
		"teams/beta-test.md":  "---\ntype: Team\ncode: SHARED-ID\naliases:\n  - SharedAlias\n---\n# Beta Team\n",
		"people/unique.md":    "---\ntype: Person\ncode: UNIQUE-ID\naliases:\n  - UniqueAlias\n---\n# Unique Person\n",
		"people/deleted.md":   "---\ntype: Person\n---\n# Deleted Person\n",
	}
	env := newCustomQueryTestEnv(t, schemaSDL, files)

	// Delete people/deleted.md on disk without reindexing to confirm a deleted
	// singular note stays unresolved_ref (never ambiguous_ref).
	require.NoError(t, os.Remove(filepath.Join(env.root, "people", "deleted.md")))

	// Sanity-check resolve(ref:) parity on the same ambiguous stem.
	resolvePrep, errs := Prepare(env.execSchema, `{
  stem: resolve(ref: "beta-test") { found reason candidates { notePath kind } }
  missing: resolve(ref: "no-such-note") { found reason candidates { notePath kind } }
}`)
	require.Empty(t, errs)
	resolveRes := Execute(context.Background(), env.deps(nil), env.schema, resolvePrep)
	require.Empty(t, resolveRes.Errors)
	stemResolved := resolveRes.Data["stem"].(map[string]any)
	require.Equal(t, false, stemResolved["found"])
	require.Equal(t, "ambiguous", stemResolved["reason"])
	require.Len(t, stemResolved["candidates"].([]any), 2)

	// Mixed batch: resolved explicit path, ambiguous stem, missing ref,
	// duplicate ambiguous stem, ambiguous basename, ambiguous wikilink,
	// ambiguous Markdown link, ambiguous copied URL, ambiguous alias,
	// ambiguous preferred ID, deleted note, and resolved alias.
	refs := []string{
		"people/beta-test.md",
		"beta-test",
		"no-such-note",
		"  beta-test  ",
		"beta-test.md",
		"[[beta-test]]",
		"[beta](beta-test.md)",
		"rhizome://note?ref=beta-test",
		"SharedAlias",
		"SHARED-ID",
		"people/deleted.md",
		"UniqueAlias",
	}

	const batchQuery = `query Batch($refs: [String!]!, $first: Int) {
  batch: nodes(refs: $refs, first: $first) {
    pageInfo { requestedFirst returnedCount truncated }
    items {
      requestedRef
      ref { notePath kind typeName }
      node { nodeKind path title resolvedType }
      error { code message }
    }
  }
}`
	prepared, errs := PrepareWithVariables(env.execSchema, batchQuery, map[string]any{
		"refs":  toAnySlice(refs),
		"first": len(refs),
	})
	require.Empty(t, errs)

	store := &resolveWorkCountingStore{Store: env.store}
	reader := &atomicCountingNoteReader{Note: &obsidian.Note{}}
	deps := env.deps(nil)
	deps.Store = store
	deps.NoteReader = reader

	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)

	// No whole-vault metadata scan, no note body disk reads, and bounded batched lookups.
	require.EqualValues(t, 0, store.pathLoads.Load(), "batch must not scan all note metadata paths")
	require.EqualValues(t, 0, store.aliasLoads.Load(), "batch must not scan all aliases")
	require.LessOrEqual(t, store.locatorLoads.Load(), int64(2), "batch must bound catalog locator lookups")
	require.LessOrEqual(t, store.planLoads.Load(), int64(2), "batch must batch preferred-identifier plan lookups")
	require.EqualValues(t, 0, reader.contents.Load(), "summary batch must not read note bodies from disk")

	batch := res.Data["batch"].(map[string]any)
	pageInfo := batch["pageInfo"].(map[string]any)
	require.Equal(t, len(refs), pageInfo["returnedCount"])
	require.Equal(t, false, pageInfo["truncated"])

	items := batch["items"].([]any)
	require.Len(t, items, len(refs))

	// Helper to assert an unresolved/ambiguous item leaves ref and node null
	// and never leaks candidate note paths in error.message.
	assertErrorItem := func(idx int, wantInput, wantCode string) {
		t.Helper()
		item := items[idx].(map[string]any)
		require.Equal(t, wantInput, item["requestedRef"])
		require.Nil(t, item["ref"])
		require.Nil(t, item["node"])
		errObj, ok := item["error"].(map[string]any)
		require.True(t, ok, "item %d (%q) must report error", idx, wantInput)
		require.Equal(t, wantCode, errObj["code"], "item %d (%q) error code", idx, wantInput)
		msg, _ := errObj["message"].(string)
		require.NotEmpty(t, msg)
		require.NotContains(t, msg, "people/beta-test.md", "error message must not expose candidate paths")
		require.NotContains(t, msg, "teams/beta-test.md", "error message must not expose candidate paths")
	}

	// [0]: explicit path resolves cleanly.
	item0 := items[0].(map[string]any)
	require.Equal(t, "people/beta-test.md", item0["requestedRef"])
	require.Nil(t, item0["error"])
	require.Equal(t, "people/beta-test.md", item0["ref"].(map[string]any)["notePath"])
	require.Equal(t, "people/beta-test.md", item0["node"].(map[string]any)["path"])

	// [1], [3], [4], [5], [6], [7], [8], [9]: distinct ambiguous_ref outcomes.
	assertErrorItem(1, "beta-test", "ambiguous_ref")
	assertErrorItem(3, "beta-test", "ambiguous_ref")
	assertErrorItem(4, "beta-test.md", "ambiguous_ref")
	assertErrorItem(5, "[[beta-test]]", "ambiguous_ref")
	assertErrorItem(6, "[beta](beta-test.md)", "ambiguous_ref")
	assertErrorItem(7, "rhizome://note?ref=beta-test", "ambiguous_ref")
	assertErrorItem(8, "SharedAlias", "ambiguous_ref")
	assertErrorItem(9, "SHARED-ID", "ambiguous_ref")

	// [2], [10]: missing and deleted stay unresolved_ref.
	assertErrorItem(2, "no-such-note", "unresolved_ref")
	assertErrorItem(10, "people/deleted.md", "unresolved_ref")

	// [11]: unique alias still resolves cleanly alongside failed siblings.
	item11 := items[11].(map[string]any)
	require.Equal(t, "UniqueAlias", item11["requestedRef"])
	require.Nil(t, item11["error"])
	require.Equal(t, "people/unique.md", item11["node"].(map[string]any)["path"])

	// Existing aggregate root warning compatibility stays intact.
	require.NotNil(t, res.Extensions)
	warnings, _ := res.Extensions["warnings"].([]Warning)
	require.Len(t, warnings, 1)
	require.Equal(t, "unresolved_ref", warnings[0].Code)
	require.Equal(t, []string{"batch"}, warnings[0].Path)
	require.Contains(t, warnings[0].Message, "10 of 12")

	// Capped batch preserves truncation metadata, partial order, and error codes.
	cappedPrep, errs := PrepareWithVariables(env.execSchema, batchQuery, map[string]any{
		"refs":  toAnySlice([]string{"beta-test", "no-such-note", "people/beta-test.md"}),
		"first": 2,
	})
	require.Empty(t, errs)
	cappedRes := Execute(context.Background(), env.deps(nil), env.schema, cappedPrep)
	require.Empty(t, cappedRes.Errors)
	cappedBatch := cappedRes.Data["batch"].(map[string]any)
	require.Equal(t, true, cappedBatch["pageInfo"].(map[string]any)["truncated"])
	cappedItems := cappedBatch["items"].([]any)
	require.Len(t, cappedItems, 2)
	require.Equal(t, "ambiguous_ref", cappedItems[0].(map[string]any)["error"].(map[string]any)["code"])
	require.Equal(t, "unresolved_ref", cappedItems[1].(map[string]any)["error"].(map[string]any)["code"])
	require.Equal(t, []truncatedRead{{Path: []string{"batch"}, Returned: 2, Limit: 2}}, cappedRes.Extensions["truncated"])

	// Single-item batch matches multi-item batch parity.
	singlePrep, errs := PrepareWithVariables(env.execSchema, batchQuery, map[string]any{
		"refs":  toAnySlice([]string{"beta-test"}),
		"first": 1,
	})
	require.Empty(t, errs)
	singleRes := Execute(context.Background(), env.deps(nil), env.schema, singlePrep)
	require.Empty(t, singleRes.Errors)
	singleItem := singleRes.Data["batch"].(map[string]any)["items"].([]any)[0].(map[string]any)
	require.Equal(t, items[1], singleItem)

	// Singular node(ref:) still returns null with no GraphQL error on ambiguity.
	nodePrep, errs := Prepare(env.execSchema, `{ node(ref: "beta-test") { path } }`)
	require.Empty(t, errs)
	nodeRes := Execute(context.Background(), env.deps(nil), env.schema, nodePrep)
	require.Empty(t, nodeRes.Errors)
	require.Nil(t, nodeRes.Data["node"])
}

func TestExecute_NodesBatchOverlayChangesAmbiguity(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) {
  title: String!
}

type Team @node(paths: ["teams/*.md"]) {
  title: String!
}
`, map[string]string{
		"people/beta-test.md": "---\ntype: Person\n---\n# Beta Person\n",
		"teams/beta-test.md":  "---\ntype: Team\n---\n# Beta Team\n",
		"people/solo.md":      "---\ntype: Person\n---\n# Solo Person\n",
	})

	deps := env.deps(nil)
	deps.ReadOverlay = &noderead.ReadOverlay{
		SourceFormat: noteformat.FormatID("markdown"),
		Notes: map[string]noderead.ReadOverlayNote{
			"teams/beta-test.md": {Deleted: true},
			"teams/solo.md":      {Content: "---\ntype: Team\n---\n# Solo Team\n"},
		},
	}

	prepared, errs := Prepare(env.execSchema, `{
  nodes(refs: ["beta-test", "solo", "missing"]) {
    items {
      requestedRef
      ref { notePath }
      node { path }
      error { code message }
    }
  }
}`)
	require.Empty(t, errs)
	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	items := res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, 3)

	// Deleting teams/beta-test.md in the overlay leaves a unique candidate.
	require.Nil(t, items[0].(map[string]any)["error"])
	require.Equal(t, "people/beta-test.md", items[0].(map[string]any)["node"].(map[string]any)["path"])

	// Adding teams/solo.md in the overlay makes "solo" ambiguous.
	require.Nil(t, items[1].(map[string]any)["ref"])
	require.Nil(t, items[1].(map[string]any)["node"])
	require.Equal(t, "ambiguous_ref", items[1].(map[string]any)["error"].(map[string]any)["code"])

	// Missing stays unresolved_ref.
	require.Equal(t, "unresolved_ref", items[2].(map[string]any)["error"].(map[string]any)["code"])
}

func TestExecute_NodesBatchPreservesMixedNoteAndEmbeddedIdentifierAmbiguity(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US")
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type Spec @node(paths: ["notes/specs/*.md"]) {
  id: String! @field(source: "id") @identifier(preferred: true, prefix: "SPEC")
  userStories: UserStoriesSection @contains(level: H2, heading: "User Stories")
}
`, map[string]string{
		"notes/specs/mixed.md": `---
type: Spec
id: SPEC-0042.US1
aliases:
  - SPEC-0042.US1
---

## User Stories

### Duplicate identifier
id:: SPEC-0042.US1
^duplicate-story
`,
	})

	prepared, errs := Prepare(env.execSchema, `{
  nodes(refs: ["SPEC-0042.US1", "SPEC-9999.US1"]) {
    items {
      requestedRef
      ref { notePath kind }
      node { nodeKind }
      error { code message }
    }
  }
}`)
	require.Empty(t, errs)
	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)
	items := res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)

	require.Nil(t, items[0].(map[string]any)["ref"])
	require.Nil(t, items[0].(map[string]any)["node"])
	require.Equal(t, "ambiguous_ref", items[0].(map[string]any)["error"].(map[string]any)["code"])

	require.Nil(t, items[1].(map[string]any)["ref"])
	require.Nil(t, items[1].(map[string]any)["node"])
	require.Equal(t, "unresolved_ref", items[1].(map[string]any)["error"].(map[string]any)["code"])
}

func TestExecute_NodesBatchResolverErrorStaysUnresolvedRef(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Spec @node(paths: ["specs/*.md"]) {
  title: String!
}
`, map[string]string{
		"specs/broken.md":  "# Broken\n\n## Details\n",
		"specs/healthy.md": "# Healthy\n",
	})
	deps := env.deps(nil)
	deps.NoteReader = &sectionNeighborFailureReader{Note: &obsidian.Note{}, failures: map[string]error{
		"specs/broken.md": errors.New("source read failed"),
	}}

	prepared, errs := Prepare(env.execSchema, `{
  nodes(refs: ["specs/broken.md#details-10", "specs/healthy.md"]) {
    items {
      requestedRef
      ref { notePath }
      node { path }
      error { code message }
    }
  }
}`)
	require.Empty(t, errs)
	res := Execute(context.Background(), deps, env.schema, prepared)
	require.Empty(t, res.Errors)
	items := res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)

	broken := items[0].(map[string]any)
	require.Nil(t, broken["ref"])
	require.Nil(t, broken["node"])
	errObj := broken["error"].(map[string]any)
	require.Equal(t, "unresolved_ref", errObj["code"])
	require.Contains(t, errObj["message"], "source read failed")

	healthy := items[1].(map[string]any)
	require.Nil(t, healthy["error"])
	require.Equal(t, "specs/healthy.md", healthy["node"].(map[string]any)["path"])
}

func TestExecute_NodesBatchDoesNotTreatUnindexedIgnoredFileAsAmbiguous(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) {
  title: String!
}
`, map[string]string{
		"people/beta-test.md": "---\ntype: Person\n---\n# Beta Person\n",
	})
	// Create an unindexed/excluded file with the same stem on disk. Because it is
	// not indexed in the vault scope, resolving "beta-test" must neither fail as
	// ambiguous nor expose the unindexed path.
	require.NoError(t, os.MkdirAll(filepath.Join(env.root, "private"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(env.root, "private", "beta-test.md"), []byte("# Secret\n"), 0o644))

	prepared, errs := Prepare(env.execSchema, `{
  nodes(refs: ["beta-test", "private/beta-test.md"]) {
    items {
      requestedRef
      ref { notePath }
      node { path }
      error { code message }
    }
  }
}`)
	require.Empty(t, errs)
	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)
	items := res.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)

	// "beta-test" resolves uniquely to the single indexed note.
	require.Nil(t, items[0].(map[string]any)["error"])
	require.Equal(t, "people/beta-test.md", items[0].(map[string]any)["node"].(map[string]any)["path"])

	// Unindexed file stays unresolved_ref (never ambiguous_ref or leaked).
	require.Nil(t, items[1].(map[string]any)["node"])
	require.Equal(t, "unresolved_ref", items[1].(map[string]any)["error"].(map[string]any)["code"])
}
