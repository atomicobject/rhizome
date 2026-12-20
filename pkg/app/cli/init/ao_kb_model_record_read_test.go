package init

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// Verifies the AO KB starter's single model-record read (Q1) against the real Go GraphQL engine:
// keyed YAML records open directly via node(ref:) with exact parity to the typed root, mismatched
// types and missing refs resolve cleanly to null, and positional records stay on the typed root
// with stale-revision handling.
func TestAOKBDirectModelRecordRead(t *testing.T) {
	t.Parallel()
	node := starterNode(t, 22)
	modelModule, err := filepath.Abs("templates/starters/ao-kb/module/views/knowledge/lib/model.ts")
	require.NoError(t, err)
	dataSource, err := os.ReadFile("templates/starters/ao-kb/module/views/knowledge/record/data.ts")
	require.NoError(t, err)
	require.Contains(t, string(dataSource), "ownRecordQuery(")
	require.Contains(t, string(dataSource), "extractOwnRecord(")
	require.Contains(t, string(dataSource), "isMissingRecordError(")

	const ownSelection = `ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } title aoValue updatedAt
      workspace { source capabilities { readOnlyReason } parentRef { notePath fragment typeName } fields { name values links { value resolved title ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } } } }
      out: neighborhood(direction: OUTBOUND, first: 200) { truncated edges { relation target { notePath kind fragment nodeId typeName structuralFingerprint: structural } } }
      in: neighborhood(direction: INBOUND, first: 200) { truncated edges { relation target { notePath kind fragment nodeId typeName structuralFingerprint: structural } } }`

	type builtQuery struct {
		Mode  string `json:"mode"`
		Query string `json:"query"`
	}
	buildQuery := func(typeName, key string) builtQuery {
		t.Helper()
		script := `const m = await import((await import("node:url")).pathToFileURL(process.argv[1]).href);
console.log(JSON.stringify(m.ownRecordQuery(process.argv[2], process.argv[3], process.argv[4])));`
		out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, modelModule, typeName, key, ownSelection).CombinedOutput()
		require.NoError(t, err, "%s", out)
		var built builtQuery
		require.NoError(t, json.Unmarshal(out, &built), "%s", out)
		return built
	}
	extractRecord := func(mode string, data map[string]any, typeName, key string) map[string]any {
		t.Helper()
		encoded, err := json.Marshal(data)
		require.NoError(t, err)
		script := `const m = await import((await import("node:url")).pathToFileURL(process.argv[1]).href);
const out = m.extractOwnRecord(process.argv[2], JSON.parse(process.argv[3]), process.argv[4], process.argv[5]);
console.log(JSON.stringify(out));`
		out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, modelModule, mode, string(encoded), typeName, key).CombinedOutput()
		require.NoError(t, err, "%s", out)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(out, &decoded), "%s", out)
		return decoded
	}
	isMissingError := func(errors []ontologyquery.Error) bool {
		t.Helper()
		msgs := make([]string, 0, len(errors))
		for _, e := range errors {
			msgs = append(msgs, e.Message)
		}
		script := `const m = await import((await import("node:url")).pathToFileURL(process.argv[1]).href);
console.log(JSON.stringify(m.isMissingRecordError(new Error(process.argv[2]))));`
		out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, modelModule, strings.Join(msgs, "\n")).CombinedOutput()
		require.NoError(t, err, "%s", out)
		var ok bool
		require.NoError(t, json.Unmarshal(out, &ok), "%s", out)
		return ok
	}

	root := t.TempDir()
	writeTestFile(t, root, ".rhizome/ontology/schema.graphql", `
interface AOKBModelRecord {
  aoValue: String
}
type AOKBModel_feature_single implements AOKBModelRecord @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/features.yaml"], select: "features", key: {field: "id"}, title: ["t", "$key"], space: "ao", logicalKind: "feature") {
  aoValue: String @field(path: "id")
  v_t: String @field(path: "t")
  v_screens: [AOKBModel_screen_single!] @field(path: "screens") @references(to: ["AOKBModel_screen_single"], mode: TOLERANT, values: ELEMENTS, edge: {name: "uses"})
}
type AOKBModel_screen_single implements AOKBModelRecord @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/screens.yaml"], select: "screens", key: {field: "id"}, title: ["name", "$key"], space: "ao", logicalKind: "screen") {
  aoValue: String @field(path: "id")
  v_name: String @field(path: "name")
}
type AOKBModel_position_single implements AOKBModelRecord @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/positions.yaml"], select: "positions", key: null, title: ["name", "$key"], space: "ao", logicalKind: "position") {
  aoValue: String @field(path: "name")
  v_name: String @field(path: "name")
}
`)
	writeTestFile(t, root, "model/features.yaml", "features:\n  - id: FEAT-book\n    t: Book an appointment\n    screens: [SCR-form]\n  - id: FEAT-cancel\n    t: Cancel an appointment\n")
	writeTestFile(t, root, "model/screens.yaml", "screens:\n  - id: SCR-form\n    name: Booking form\n")
	writeTestFile(t, root, "model/positions.yaml", "positions:\n  - name: First step\n  - name: Second step\n")

	open := func() (func(query string, vars map[string]any) ontologyquery.Result, func()) {
		vault := obsidian.VaultDefinition{
			Name:     "model-direct",
			Root:     root,
			Includes: []string{"model/*.yaml"},
			Links:    obsidian.LinkTypeBoth,
		}
		metadata := testkit.NoteMetadataIndexer(t)
		rt, cleanup, err := ontologytest.Open(context.Background(), metadata, vault, &obsidian.Note{})
		require.NoError(t, err)
		require.True(t, rt.Ready)
		execSchema, err := ontologyquery.BuildExecutableSchema(rt.Schema)
		require.NoError(t, err)
		formats, err := metadata.FormatRuntime()
		require.NoError(t, err)
		deps := ontologyquery.Deps{VaultDef: vault, NoteReader: &obsidian.Note{}, NoteFormats: formats, Store: rt.Store}
		run := func(query string, vars map[string]any) ontologyquery.Result {
			prepared, errs := ontologyquery.PrepareWithVariables(execSchema, query, vars)
			require.Empty(t, errs, query)
			return ontologyquery.ExecutePrepared(context.Background(), deps, rt.Schema, execSchema, prepared)
		}
		return run, cleanup
	}

	run, cleanup := open()
	defer cleanup()

	listed := run(`{
		features: aOKBModel_feature_single(first: 20) { title ref { notePath fragment } }
		positions: aOKBModel_position_single(first: 20) { title ref { notePath fragment } }
	}`, nil)
	require.Empty(t, listed.Errors)
	features := aoRows(listed.Data["features"])
	require.Len(t, features, 2)
	featureRef := aoMap(features[0]["ref"])
	featureKey := aoString(featureRef["notePath"]) + "#" + aoString(featureRef["fragment"])
	require.Contains(t, featureKey, "#record:v1:")

	positions := aoRows(listed.Data["positions"])
	require.Len(t, positions, 2)
	posRef := aoMap(positions[1]["ref"])
	posKey := aoString(posRef["notePath"]) + "#" + aoString(posRef["fragment"])
	require.Contains(t, posKey, "#record-pos:v1:")

	t.Run("keyed record uses direct node(ref:) with exact parity to typed root", func(t *testing.T) {
		built := buildQuery("AOKBModel_feature_single", featureKey)
		require.Equal(t, "direct", built.Mode)
		require.Contains(t, built.Query, "node(ref: $ref)")

		directRes := run(built.Query, map[string]any{"ref": featureKey})
		require.Empty(t, directRes.Errors)
		directRec := extractRecord(built.Mode, directRes.Data, "AOKBModel_feature_single", featureKey)
		require.NotNil(t, directRec)

		typedQuery := `query ModelRecord($ref: String!) { r: aOKBModel_feature_single(first: 1, filters: [{field: "ref", op: eq, value: $ref}]) { __typename ` + ownSelection + ` } }`
		typedRes := run(typedQuery, map[string]any{"ref": featureKey})
		require.Empty(t, typedRes.Errors)
		typedRec := extractRecord("typed", typedRes.Data, "AOKBModel_feature_single", featureKey)
		require.NotNil(t, typedRec)
		require.Equal(t, typedRec, directRec)
	})

	t.Run("wrong concrete type rejects direct node(ref:) identity cleanly", func(t *testing.T) {
		built := buildQuery("AOKBModel_screen_single", featureKey)
		require.Equal(t, "direct", built.Mode)
		res := run(built.Query, map[string]any{"ref": featureKey})
		require.Empty(t, res.Errors)
		require.Nil(t, extractRecord(built.Mode, res.Data, "AOKBModel_screen_single", featureKey))
	})

	t.Run("missing host file returns null with no errors", func(t *testing.T) {
		missingHost := "model/unavailable.yaml#" + aoString(featureRef["fragment"])
		built := buildQuery("AOKBModel_feature_single", missingHost)
		require.Equal(t, "direct", built.Mode)
		res := run(built.Query, map[string]any{"ref": missingHost})
		require.Empty(t, res.Errors)
		require.Nil(t, extractRecord(built.Mode, res.Data, "AOKBModel_feature_single", missingHost))
	})

	t.Run("missing keyed record in an existing host file is classified as missing", func(t *testing.T) {
		missingInHost := "model/features.yaml#record:v1:deadbeefdeadbeef"
		built := buildQuery("AOKBModel_feature_single", missingInHost)
		require.Equal(t, "direct", built.Mode)
		res := run(built.Query, map[string]any{"ref": missingInHost})
		require.NotEmpty(t, res.Errors)
		require.True(t, isMissingError(res.Errors), "errors: %+v", res.Errors)
	})

	t.Run("positional record stays on typed root and handles stale revisions before and after re-index", func(t *testing.T) {
		built := buildQuery("AOKBModel_position_single", posKey)
		require.Equal(t, "typed", built.Mode)
		res := run(built.Query, map[string]any{"ref": posKey})
		require.Empty(t, res.Errors)
		rec := extractRecord(built.Mode, res.Data, "AOKBModel_position_single", posKey)
		require.NotNil(t, rec)
		require.Equal(t, "Second step", rec["title"])

		// Mutate the file on disk without re-indexing: stale positional ref produces record_locator_stale.
		writeTestFile(t, root, "model/positions.yaml", "positions:\n  - name: First step\n  - name: Renamed second step\n")
		staleRes := run(built.Query, map[string]any{"ref": posKey})
		if len(staleRes.Errors) > 0 {
			require.True(t, isMissingError(staleRes.Errors), "errors: %+v", staleRes.Errors)
		} else {
			require.Nil(t, extractRecord(built.Mode, staleRes.Data, "AOKBModel_position_single", posKey))
		}

		// After re-indexing, the old revision-bound positional ref returns an empty typed-root list cleanly.
		reindexedRun, reindexedCleanup := open()
		defer reindexedCleanup()
		afterRes := reindexedRun(built.Query, map[string]any{"ref": posKey})
		require.Empty(t, afterRes.Errors)
		require.Nil(t, extractRecord(built.Mode, afterRes.Data, "AOKBModel_position_single", posKey))
	})
}
