package query

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/internal/testkit/recordfixture"
	"github.com/atomicobject/rhizome/internal/testkit/structuralfixture"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/search/semantic"
	"github.com/stretchr/testify/require"
)

type countedRecordProjector struct {
	formats    noteformat.Runtime
	descriptor noteformat.Descriptor
	calls      *sync.Map
}

func (p countedRecordProjector) Descriptor() noteformat.Descriptor { return p.descriptor }
func (p countedRecordProjector) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	v, _ := p.calls.LoadOrStore(source.Path().String(), new(atomic.Int64))
	count := v.(*atomic.Int64)
	count.Add(1)
	return p.formats.Project(source)
}

func TestMixedFormatRecordsRoundTripThroughSharedReads(t *testing.T) {
	files := recordfixture.Files()
	files[".rhizome/source-ownership.yml"] = "sources:\n  - owner: Fixture author\n    reason: Change this with the owning tool.\n    paths: [model/**, generated/**, account.yaml, product.yaml]\n"
	env := newConfiguredQueryTestEnv(t, recordfixture.SDL, files, recordfixture.Includes)
	deps := env.deps(nil)
	reader := &structuralfixture.Reader{Paths: []string{"model/services.yaml", "model/groups.yml", "generated/model.json", "account.yaml", "product.yaml", "evidence.md"}}
	deps.NoteReader = reader
	calls := &sync.Map{}
	var projectors []noteformat.Projector
	for _, id := range env.noteFormats.Registry().IDs() {
		p, _ := env.noteFormats.Provider(id)
		projectors = append(projectors, countedRecordProjector{env.noteFormats, p.Descriptor(), calls})
	}
	formats, err := noteformat.NewRuntime(env.noteFormats.Registry(), projectors...)
	require.NoError(t, err)
	deps.NoteFormats = formats
	q, errs := Prepare(env.execSchema, `{ service(sort:[{field:"id"}]) {id name empty nothing absent refs{id} checks tolerant reads{id}} grouped {id group} transition {from to} accountEntry {id title} productEntry {id title} }`)
	require.Empty(t, errs)
	result := Execute(t.Context(), deps, env.schema, q)
	require.Empty(t, result.Errors)
	require.Equal(t, []any{
		map[string]any{"id": "A", "name": "Shared title", "empty": "", "nothing": nil, "absent": nil, "refs": []any{map[string]any{"id": "B"}, map[string]any{"id": "B"}}, "checks": []any{"B"}, "tolerant": []any{"unknown", "*"}, "reads": []any{map[string]any{"id": "B"}}},
		map[string]any{"id": "B", "name": "Shared title", "empty": nil, "nothing": nil, "absent": nil, "refs": []any{}, "checks": []any{}, "tolerant": []any{}, "reads": []any{}},
	}, result.Data["service"])
	require.Equal(t, []any{map[string]any{"id": "account", "title": "1"}}, result.Data["accountEntry"])
	require.Equal(t, []any{map[string]any{"id": "product", "title": "2"}}, result.Data["productEntry"])
	require.Equal(t, []any{map[string]any{"from": "A", "to": "B"}}, result.Data["transition"])
	require.Len(t, result.Data["grouped"], 3)
	require.Zero(t, reader.Reads.Load(), "summary fields stay index-only")
	calls.Range(func(_, v any) bool { require.Zero(t, v.(*atomic.Int64).Load()); return true })
	q, errs = Prepare(env.execSchema, `{service(filters:[{field:"id",op:eq,value:"A"}]){id content jobs{id} workspace{source sourceRevision{content} capabilities{canEdit canEditFields canNavigateChildren readOnlyReason} bodies{source markdown level blockId} fields{name present values}}}}`)
	require.Empty(t, errs)
	result = Execute(t.Context(), deps, env.schema, q)
	require.Empty(t, result.Errors)
	rows := result.Data["service"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	require.Contains(t, row["content"], `"a/b~":"untouched alpha evidence"`)
	require.Equal(t, []any{map[string]any{"id": "plan"}, map[string]any{"id": "ship"}}, row["jobs"])
	workspace := row["workspace"].(map[string]any)
	source := workspace["source"].(ontology.NodeSourceContent)
	require.Equal(t, "/services/0", source.Address)
	require.Equal(t, "yaml", string(source.Format))
	require.Equal(t, "source_value", source.Representation)
	require.Equal(t, recordfixture.Services, workspace["sourceRevision"].(map[string]any)["content"])
	require.Contains(t, workspace["capabilities"].(map[string]any)["readOnlyReason"], "Change this with the owning tool.")
	for _, raw := range workspace["bodies"].([]any) {
		body := raw.(map[string]any)
		require.Empty(t, body["markdown"])
		require.Nil(t, body["level"])
		require.Nil(t, body["blockId"])
	}
	require.EqualValues(t, 1, reader.Reads.Load())
	v, ok := calls.Load("model/services.yaml")
	require.True(t, ok)
	require.EqualValues(t, 1, v.(*atomic.Int64).Load(), "one real parser invocation for rich content/children/workspace")
	_, errs = Prepare(env.execSchema, `{service{level}}`)
	require.NotEmpty(t, errs)
	_, errs = Prepare(env.execSchema, `{service{workspace{source}}}`)
	require.Empty(t, errs)
	require.NotContains(t, strings.Join(reader.Paths, " "), "unselected")
}

func TestRecordReferencesResolveExactMarkdownTargets(t *testing.T) {
	sdl := referenceRegressionSDL + `
type Evidence @node(paths:["evidence.md"]){name:String}
type Citation @node(locator:EMBEDDED) @source(shape:RECORD,paths:["*.yaml"],select:"citations",key:{field:"id"},title:["id"],space:"test",logicalKind:"citation") { evidence:[Evidence!] @field(path:"evidence") @references(to:["Evidence"],mode:STRICT,values:ELEMENTS,edge:{name:"evidence"}) }`
	env := newConfiguredQueryTestEnv(t, sdl, map[string]string{"model.yaml": "citations: [{id: C, evidence: [evidence.md]}]\n", "evidence.md": "---\nname: Recorded evidence\n---\n# Evidence\n"}, []string{"*.md", "*.yaml"})
	q, errs := Prepare(env.execSchema, `{citation{evidence{name}}}`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, q)
	require.Empty(t, result.Errors)
	require.Equal(t, []any{map[string]any{"evidence": []any{map[string]any{"name": "Recorded evidence"}}}}, result.Data["citation"])
}

func TestMarkdownEvidenceLinksKeepSameTitleRecordsDistinct(t *testing.T) {
	sdl := referenceRegressionSDL + `type Evidence @node(paths:["evidence.md"]){name:String}`
	files := map[string]string{"model.yaml": "rows: [{id: A}, {id: B}]\n", "evidence.md": "# Evidence\n"}
	initial := newConfiguredQueryTestEnv(t, sdl, files, []string{"*.md", "*.yaml"})
	rows, err := initial.store.OntologyNodesByPaths(t.Context(), []string{"model.yaml"})
	require.NoError(t, err)
	var refs []string
	for _, row := range rows {
		if row.TypeName == "Row" {
			refs = append(refs, row.SourceLocator)
		}
	}
	require.Len(t, refs, 2)
	files["evidence.md"] = "# Evidence\n\nSee [A](<" + refs[0] + ">) and [B](<" + refs[1] + ">).\n"
	env := newConfiguredQueryTestEnv(t, sdl, files, []string{"*.md", "*.yaml"})
	q, errs := Prepare(env.execSchema, `{evidence{workspace{sourceLinks{resolvedRef{ref}}}}}`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, q)
	require.Empty(t, result.Errors)
	linked := result.Data["evidence"].([]any)[0].(map[string]any)["workspace"].(map[string]any)["sourceLinks"].([]any)
	var targets []string
	for _, raw := range linked {
		targets = append(targets, raw.(map[string]any)["resolvedRef"].(map[string]any)["ref"].(string))
	}
	require.ElementsMatch(t, refs, targets)
}

func TestStructuredRecordLocalGraphReturnsRecordAndNoteEdges(t *testing.T) {
	sdl := `
type Host @node(default: true) { status: String }
type Evidence @node(paths: ["evidence.md", "noise.md"]) { name: String }
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/services.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  calls: [Service!] @field(path: "calls") @references(to: ["Service"], mode: STRICT, values: ELEMENTS, edge: {name: "calls"})
  owns: [Collection!] @field(path: "owns") @references(to: ["Collection"], mode: STRICT, values: ELEMENTS, edge: {name: "owns"})
  evidence: [Evidence!] @field(path: "evidence") @references(to: ["Evidence"], mode: STRICT, values: ELEMENTS, edge: {name: "evidence"})
}
type Collection @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/collections.yaml"], select: "collections", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "collection") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
}
`
	files := map[string]string{
		"model/services.yaml":    "services:\n  - id: S1\n    name: Checkout\n    calls: [S2]\n    owns: [C1]\n    evidence: [evidence.md]\n  - id: S2\n    name: Billing\n  - id: S3\n    name: Unrelated\n    evidence: [noise.md]\n",
		"model/collections.yaml": "collections:\n  - id: C1\n    name: Orders\n",
		"evidence.md":            "---\nname: Audit proof\n---\n# Audit proof\nSee [[noise]].\n",
		"noise.md":               "---\nname: Noise\n---\n# Noise\n",
	}
	env := newConfiguredQueryTestEnv(t, sdl, files, []string{"*.md", "model/*.yaml"})
	q, errs := Prepare(env.execSchema, `{
		service(filters: [{field: "id", op: eq, value: "S1"}]) {
			id
			localGraph {
				nodes { id nodeKind typeName notePath title sourceLocator }
				edges { source target kind relation }
			}
		}
	}`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, q)
	require.Empty(t, result.Errors)

	rows := result.Data["service"].([]any)
	require.Len(t, rows, 1)
	lg := rows[0].(map[string]any)["localGraph"].(map[string]any)
	nodesByID := map[string]map[string]any{}
	for _, raw := range lg["nodes"].([]any) {
		node := raw.(map[string]any)
		nodesByID[node["id"].(string)] = node
	}

	var callsEdge, ownsEdge, evidenceEdge map[string]any
	for _, raw := range lg["edges"].([]any) {
		edge := raw.(map[string]any)
		if edge["kind"] != "ontology" {
			continue
		}
		switch edge["relation"] {
		case "calls":
			callsEdge = edge
		case "owns":
			ownsEdge = edge
		case "evidence":
			evidenceEdge = edge
		default:
			t.Fatalf("unexpected ontology relation on S1 localGraph: %v", edge)
		}
	}
	require.NotNil(t, callsEdge, "same-file RECORD -> RECORD @references edge must be present")
	require.NotNil(t, ownsEdge, "cross-file RECORD -> RECORD @references edge must be present")
	require.NotNil(t, evidenceEdge, "RECORD -> Markdown Note @references edge must be present")

	callsTarget := nodesByID[callsEdge["target"].(string)]
	require.Equal(t, "EMBEDDED", callsTarget["nodeKind"])
	require.Equal(t, "Service", callsTarget["typeName"])
	require.Equal(t, "Billing", callsTarget["title"])

	ownsTarget := nodesByID[ownsEdge["target"].(string)]
	require.Equal(t, "EMBEDDED", ownsTarget["nodeKind"])
	require.Equal(t, "Collection", ownsTarget["typeName"])
	require.Equal(t, "model/collections.yaml", ownsTarget["notePath"])
	require.Equal(t, "Orders", ownsTarget["title"])

	evidenceTarget := nodesByID[evidenceEdge["target"].(string)]
	require.Equal(t, "NOTE", evidenceTarget["nodeKind"])
	require.Equal(t, "Evidence", evidenceTarget["typeName"])
	require.Equal(t, "evidence.md", evidenceTarget["notePath"])
	require.NotContains(t, nodesByID, "note:noise.md", "unrelated records and host/note doc edges must not leak")
}

func TestStructuredRecordRootTextSearchAndFilters(t *testing.T) {
	sdl := `
type Host @node(default: true) { status: String }
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  tier: String @field(path: "tier")
}
`
	files := map[string]string{
		"model/services.yaml": `services:
  - id: S1
    name: Settlement Engine
    tier: core
    notes: "orchid telescope settlement orchid telescope"
  - id: S2
    name: Ledger Adapter
    tier: edge
    notes: "orchid telescope archive"
  - id: S3
    name: Orchid Watcher
    tier: core
    notes: "monitors orchid health only"
`,
	}
	env := newConfiguredQueryTestEnv(t, sdl, files, []string{"model/*.yaml"})

	// Bound scalar AND unbound YAML text (recordOwnText), BM25 ranking, filters, paging, and coverage.
	q, errs := Prepare(env.execSchema, `{
		unbound: service(text: "orchid telescope", first: 10) { id name tier }
		bound: service(text: "Settlement Engine", first: 10) { id name }
		filtered: service(text: "orchid telescope", filters: [{field: "tier", op: eq, value: "edge"}], first: 10) { id }
		paged: service(text: "orchid telescope", first: 1, offset: 1) { id }
		none: service(text: "-- !!", first: 10) { id }
	}`)
	require.Empty(t, errs)
	require.True(t, q.UsesLexical)
	require.False(t, q.UsesSemantic)

	result := Execute(t.Context(), env.deps(nil), env.schema, q)
	require.Empty(t, result.Errors)
	require.Equal(t, []any{
		map[string]any{"id": "S1", "name": "Settlement Engine", "tier": "core"},
		map[string]any{"id": "S2", "name": "Ledger Adapter", "tier": "edge"},
	}, result.Data["unbound"], "higher BM25 density ranks first and partial match S3 is excluded")
	require.Equal(t, []any{
		map[string]any{"id": "S1", "name": "Settlement Engine"},
	}, result.Data["bound"])
	require.Equal(t, []any{
		map[string]any{"id": "S2"},
	}, result.Data["filtered"])
	require.Equal(t, []any{
		map[string]any{"id": "S2"},
	}, result.Data["paged"])
	require.Empty(t, result.Data["none"])

	coverage := result.Extensions["typedRoots"].(map[string]typedRootCoverage)
	require.Equal(t, "complete", coverage["unbound"].Status)
	require.False(t, *coverage["unbound"].HasMore)
	require.Equal(t, "complete", coverage["paged"].Status)
	require.False(t, *coverage["paged"].HasMore)

	for _, bad := range []string{
		`{ service(text: "   ") { id } }`,
		`{ service(text: "orchid", semantic: ["orchid"]) { id } }`,
	} {
		_, errs := Prepare(env.execSchema, bad)
		require.NotEmpty(t, errs, bad)
	}
}

func TestStructuredRecordRootSemanticSearchAndUnavailableError(t *testing.T) {
	sdl := `
type Host @node(default: true) { status: String }
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  tier: String @field(path: "tier")
}
`
	rawYAML := `services:
  - id: S1
    name: Observatory
    tier: core
    detail: "orchid telescope calibration"
  - id: S2
    name: Warehouse
    tier: edge
    detail: "pallet barcode scanning"
`
	env := newConfiguredQueryTestEnv(t, sdl, map[string]string{"model/services.yaml": rawYAML}, []string{"model/*.yaml"})

	// Without SemanticSearcher, returns the standard unavailable error.
	q, errs := Prepare(env.execSchema, `{ service(semantic: ["orchid telescope"], first: 5) { id name } }`)
	require.Empty(t, errs)
	require.True(t, q.UsesSemantic)
	unavail := Execute(t.Context(), env.deps(nil), env.schema, q)
	require.NotEmpty(t, unavail.Errors)
	require.Contains(t, unavail.Errors[0].Message, "semantic search is unavailable")

	// With deterministic embedding provider + OntologyNodeSyncer + semantic.Searcher.
	providerInfo := embeddings.ProviderConfig{Provider: "test", Model: "deterministic", Dimensions: 8}
	provider := embeddings.NewDeterministicProvider(providerInfo)
	syncer := embedindex.OntologyNodeSyncer{
		Schema:       env.schema,
		Store:        env.store,
		Provider:     provider,
		ProviderInfo: providerInfo,
	}
	source := testkit.NoteSource(t, "model/services.yaml", rawYAML, 1)
	projection, err := ontology.ProjectNoteSourceSnapshot(source, env.schema)
	require.NoError(t, err)
	require.NoError(t, syncer.SyncProjections(t.Context(), projection))

	searcher := &semantic.Searcher{IntelStore: env.store, NoteProvider: provider}
	result := Execute(t.Context(), env.deps(searcher), env.schema, q)
	require.Empty(t, result.Errors)
	rows := result.Data["service"].([]any)
	require.Len(t, rows, 2)

	qFiltered, errs := Prepare(env.execSchema, `{ service(semantic: ["orchid telescope"], filters: [{field: "tier", op: eq, value: "core"}], first: 5) { id tier } }`)
	require.Empty(t, errs)
	filtered := Execute(t.Context(), env.deps(searcher), env.schema, qFiltered)
	require.Empty(t, filtered.Errors)
	require.Equal(t, []any{map[string]any{"id": "S1", "tier": "core"}}, filtered.Data["service"])
}

func TestHomogeneousRecordInterfaceRootSpansConcreteTypesWithFiltersAndText(t *testing.T) {
	sdl := `
type Host @node(default: true) { status: String }
interface GraphRecord {
  id: ID
  name: String
  tier: String
}
type Service implements GraphRecord @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/services.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  tier: String @field(path: "tier")
  privateSvc: String @field(path: "privateSvc")
}
type Collection implements GraphRecord @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/collections.yaml"], select: "collections", key: {field: "id"}, title: ["label"], space: "test", logicalKind: "collection") {
  id: ID @field(path: "id")
  name: String @field(path: "label")
  tier: String @field(path: "tier")
}
`
	files := map[string]string{
		"model/services.yaml":    "services:\n  - id: S1\n    name: Checkout\n    tier: core\n    privateSvc: internal\n    summary: \"quartz ledger routing\"\n  - id: S2\n    name: Helper\n    tier: edge\n    summary: \"unrelated text\"\n",
		"model/collections.yaml": "collections:\n  - id: C1\n    label: Orders\n    tier: core\n    summary: \"quartz ledger storage\"\n",
	}
	env := newConfiguredQueryTestEnv(t, sdl, files, []string{"model/*.yaml"})
	require.NotNil(t, env.execSchema.Schema.Query.Fields.ForName("graphRecord"), "homogeneous RECORD interface gets a collection root")

	deps := env.deps(nil)
	reader := &structuralfixture.Reader{Paths: []string{"model/services.yaml", "model/collections.yaml"}}
	deps.NoteReader = reader

	q, errs := Prepare(env.execSchema, `{
		all: graphRecord(sort: [{field: "id", direction: asc}]) { __typename id name tier }
		core: graphRecord(filters: [{field: "tier", op: eq, value: "core"}], sort: [{field: "id", direction: asc}]) { __typename id name }
		matched: graphRecord(text: "quartz ledger", filters: [{field: "tier", op: eq, value: "core"}], sort: [{field: "id", direction: asc}]) { __typename id name ... on Node { ref { notePath } } }
	}`)
	require.Empty(t, errs)
	result := Execute(t.Context(), deps, env.schema, q)
	require.Empty(t, result.Errors)
	require.Zero(t, reader.Reads.Load(), "index-only interface reads should not project host files")

	require.Equal(t, []any{
		map[string]any{"__typename": "Collection", "id": "C1", "name": "Orders", "tier": "core"},
		map[string]any{"__typename": "Service", "id": "S1", "name": "Checkout", "tier": "core"},
		map[string]any{"__typename": "Service", "id": "S2", "name": "Helper", "tier": "edge"},
	}, result.Data["all"])
	require.Equal(t, []any{
		map[string]any{"__typename": "Collection", "id": "C1", "name": "Orders"},
		map[string]any{"__typename": "Service", "id": "S1", "name": "Checkout"},
	}, result.Data["core"])
	matched := result.Data["matched"].([]any)
	require.Len(t, matched, 2)
	for i, want := range []struct{ typename, id, name, notePath string }{
		{"Collection", "C1", "Orders", "model/collections.yaml"},
		{"Service", "S1", "Checkout", "model/services.yaml"},
	} {
		row := matched[i].(map[string]any)
		require.Equal(t, want.typename, row["__typename"])
		require.Equal(t, want.id, row["id"])
		require.Equal(t, want.name, row["name"])
		require.Equal(t, want.notePath, row["ref"].(map[string]any)["notePath"])
	}

	// Private field on one concrete implementor is rejected on the interface root.
	badQ, errs := Prepare(env.execSchema, `{ graphRecord(filters: [{field: "privateSvc", op: eq, value: "internal"}]) { id } }`)
	require.Empty(t, errs)
	badRes := Execute(t.Context(), env.deps(nil), env.schema, badQ)
	require.NotEmpty(t, badRes.Errors)
	require.Contains(t, badRes.Errors[0].Message, "not a shared interface field")
}

func TestEmbeddedRootSearchArgsLimitedToRecordTypesAndRecordInterfaces(t *testing.T) {
	sdl := `
type Host @node(default: true) {
  status: String
  stories: [Story!] @contains(level: H2)
  items: [ChecklistItem!] @contains(shape: LIST_ITEM, marker: "#item")
}
type Story implements Section @node(locator: EMBEDDED) {
  status: String @field
}
type ChecklistItem implements Section @node(locator: EMBEDDED) @source(shape: LIST_ITEM, marker: "#item") {
  label: String @field
}
interface RecordEntity {
  id: ID
  name: String
}
type Service implements RecordEntity @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "services", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
}
`
	env := newConfiguredQueryTestEnv(t, sdl, map[string]string{
		"model/services.yaml": "services:\n  - id: S1\n    name: Checkout\n",
	}, []string{"*.md", "model/*.yaml"})

	serviceField := env.execSchema.Schema.Query.Fields.ForName("service")
	require.NotNil(t, serviceField)
	require.NotNil(t, serviceField.Arguments.ForName("text"), "RECORD embedded root must expose text:")
	require.NotNil(t, serviceField.Arguments.ForName("semantic"), "RECORD embedded root must expose semantic:")

	ifaceField := env.execSchema.Schema.Query.Fields.ForName("recordEntity")
	require.NotNil(t, ifaceField)
	require.NotNil(t, ifaceField.Arguments.ForName("text"), "homogeneous RECORD interface root must expose text:")
	require.NotNil(t, ifaceField.Arguments.ForName("semantic"), "homogeneous RECORD interface root must expose semantic:")

	for _, nonRecordRoot := range []string{"story", "checklistItem"} {
		field := env.execSchema.Schema.Query.Fields.ForName(nonRecordRoot)
		require.NotNil(t, field, "non-RECORD embedded root %q must still exist", nonRecordRoot)
		require.Nil(t, field.Arguments.ForName("text"), "non-RECORD embedded root %q must not expose text:", nonRecordRoot)
		require.Nil(t, field.Arguments.ForName("semantic"), "non-RECORD embedded root %q must not expose semantic:", nonRecordRoot)
		require.NotNil(t, field.Arguments.ForName("first"))
		require.NotNil(t, field.Arguments.ForName("offset"))
		require.NotNil(t, field.Arguments.ForName("filters"))
		require.NotNil(t, field.Arguments.ForName("sort"))
	}

	_, errs := Prepare(env.execSchema, `{ story(text: "alpha") { id } }`)
	require.NotEmpty(t, errs)
	_, errs = Prepare(env.execSchema, `{ story(semantic: ["alpha"]) { id } }`)
	require.NotEmpty(t, errs)
}
