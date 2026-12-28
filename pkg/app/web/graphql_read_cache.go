package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

// GraphQL roots the index generation covers: they read the store, note files
// the watcher indexes through the store, the schema, or validation state.
// Typed roots (ExecutableSchema.RootTypes) are covered too.
var graphQLCoveredRoots = map[string]bool{
	"node": true, "nodes": true, "note": true, "notes": true,
	"resolve": true, "validation": true, "ontology": true, "groupCounts": true,
}

// GraphQL roots that read state outside the generation and are never cached:
// search and similarNodes read embeddings, which write through their own
// runtime, and code context packs read code files and code embeddings.
var graphQLBypassRoots = map[string]bool{"search": true, "similarNodes": true, "code": true}

// Fields under `ontology` whose answer depends on the caller or the clock:
// currentUser is the configured person, and nextId allocates identifiers that
// may embed the current time.
var graphQLCallerDependentFields = map[string]bool{"currentUser": true, "nextId": true}

// Fields under `ontology` that read only the schema and the index.
var graphQLCoveredOntologyFields = map[string]bool{
	"schemaHash": true, "type": true, "types": true, "authoringGuide": true, "queryPlan": true, "__typename": true,
}

// publicGraphQLBody answers one public GraphQL request as a response body
// carrying extensions.generation (and extensions.validationGeneration when the
// operation reads validation state). Reads without an edit session, semantic
// arguments, a bypassed root, a caller-dependent field, or a field read from
// note files go through the read cache after readiness admission, when the
// relevant generation(s) are cacheable (SPEC-0136 R4).
func (s *Server) publicGraphQLBody(ctx context.Context, generation string, cacheable bool, req OntologyQueryRequest) ([]byte, string, error) {
	queryHash := readQueryHash("graphql", req.Query, strings.TrimSpace(req.OperationName))
	if req.EditSession != nil {
		s.reads.bypass(queryHash)
		var valGen string
		if defs, defErr := s.ontologyDefinitions(); defErr == nil && defs != nil && defs.exec != nil {
			if prepared, errs := ontologyquery.PrepareWithOptions(defs.exec, req.Query, ontologyquery.PrepareOptions{
				Variables:     req.Variables,
				OperationName: strings.TrimSpace(req.OperationName),
			}); len(errs) == 0 && graphQLUsesValidation(prepared) {
				valGen, _ = s.validationGenerationToken(ctx)
			}
		}
		resp, err := s.executeOntologyQueryOperation(ctx, req.Query, req.Variables, req.OperationName, req.EditSession)
		if err != nil {
			return nil, "", err
		}
		body, err := graphQLResponseBody(resp, generation, valGen)
		return body, valGen, err
	}

	prepare := prepareGraphQL(req.Query, req.Variables, req.OperationName)
	answer, err := answerFromIndex(ctx, s, func(currentOnly bool) (admittedQuery, admittedIndex, error) {
		query, err := s.admitQuery(ctx, prepare, currentOnly)
		return query, query.admittedIndex, err
	}, func(query admittedQuery) (graphQLAnswer, error) {
		return s.answerGraphQL(ctx, generation, cacheable, req, query)
	})
	if invalid, ok := errors.AsType[queryRejected](err); ok {
		body, err := graphQLResponseBody(ontologyquery.Result{Errors: invalid.errs}, generation, "")
		return body, "", err
	}
	return answer.body, answer.validationGeneration, err
}

type graphQLAnswer struct {
	body                 []byte
	validationGeneration string
}

// answerGraphQL executes one admitted query, through the read cache when its
// answer depends only on the generation. An answer from the previous index is
// never stored. It carries the generation read before it ran, which the
// publication then moves, so clients read it again.
func (s *Server) answerGraphQL(ctx context.Context, generation string, cacheable bool, req OntologyQueryRequest, query admittedQuery) (graphQLAnswer, error) {
	prepared := query.prepared
	usesValidation := graphQLUsesValidation(prepared)
	var valGen string
	if usesValidation {
		var valCacheable bool
		valGen, valCacheable = s.validationGenerationToken(ctx)
		cacheable = cacheable && valCacheable
	}
	queryHash := readQueryHash("graphql", req.Query, strings.TrimSpace(req.OperationName))
	var failed error
	run := func(ctx context.Context) ([]byte, bool, error) {
		result, err := s.runAdmittedQuery(ctx, query, prepared, query.snapshot, nil)
		if err != nil {
			return nil, false, err
		}
		failed = answeredWithErrors(result)
		body, err := graphQLResponseBody(result, generation, valGen)
		if err != nil {
			return nil, false, err
		}
		stillCurrent := s.readStillCurrent(ctx, generation)
		if usesValidation {
			stillCurrent = stillCurrent && s.validationReadStillCurrent(ctx, valGen)
		}
		return body, graphQLResultStorable(result) && stillCurrent, nil
	}
	direct := func() (graphQLAnswer, error) {
		s.reads.bypass(queryHash)
		body, _, err := run(ctx)
		return graphQLAnswer{body, valGen}, cmp.Or(err, failed)
	}
	if !cacheable || query.admission != admitCurrent || graphQLReadBypassed(query.defs, prepared) {
		return direct()
	}
	resolve := resolveRefsWith(func(ctx context.Context, prepared *ontologyquery.PreparedQuery) (ontologyquery.Result, error) {
		return s.runAdmittedQuery(ctx, query, prepared, nil, nil)
	}, query.defs.exec)
	witness, err := s.namedSourceWitness(ctx, generation, prepared, resolve)
	if err != nil {
		return direct()
	}
	variables, err := json.Marshal(prepared.Variables)
	if err != nil {
		return graphQLAnswer{}, err
	}
	cacheGen := generation
	if usesValidation {
		cacheGen = generation + "|" + valGen
	}
	// The generation was read before admission, so it can name an older schema
	// than the one that answers. The schema keeps such reads apart.
	key := readCacheKey(cacheGen, witness, "graphql", query.defs.schema.SourceHash, req.Query, strings.TrimSpace(req.OperationName), string(variables))
	body, err := s.reads.do(ctx, key, queryHash, run)
	return graphQLAnswer{body, valGen}, err
}

// readStillCurrent reports whether a body read at generation may be stored:
// the generation did not change during execution, no write was open when it
// was read, and the index is ready, so a startup read cannot outlive the
// readiness transition.
func (s *Server) readStillCurrent(ctx context.Context, generation string) bool {
	current, cacheable := s.indexGeneration(ctx)
	return cacheable && current == generation && s.runtime.IndexReady()
}

func (s *Server) validationReadStillCurrent(ctx context.Context, validationGeneration string) bool {
	current, cacheable := s.validationGenerationToken(ctx)
	return cacheable && current == validationGeneration
}

// graphQLUsesValidation reports whether a prepared operation reads validation
// state: either the top-level validation root or an issueCount field at any
// depth (SPEC-0136 R4).
func graphQLUsesValidation(prepared *ontologyquery.PreparedQuery) bool {
	return ontologyquery.OperationUsesValidation(prepared)
}

func graphQLResponseBody(resp ontologyquery.Result, generation, validationGeneration string) ([]byte, error) {
	for i := range resp.Errors {
		if resp.Errors[i].Extensions == nil {
			resp.Errors[i].Extensions = map[string]any{"code": PublicErrorGraphQLValidation}
		}
	}
	if resp.Extensions == nil {
		resp.Extensions = map[string]any{}
	}
	resp.Extensions["generation"] = generation
	if validationGeneration != "" {
		resp.Extensions["validationGeneration"] = validationGeneration
	}
	return encodeJSONBody(resp)
}

// encodeJSONBody encodes like writeJSON, so cached and direct bodies match.
func encodeJSONBody(payload any) ([]byte, error) {
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

// graphQLResultStorable allows field errors with a path; any other error makes
// the response uncacheable.
func graphQLResultStorable(resp ontologyquery.Result) bool {
	for _, err := range resp.Errors {
		if len(err.Path) == 0 {
			return false
		}
	}
	return true
}

// graphQLReadBypassed reports whether a prepared read depends on state the
// generation does not cover.
func graphQLReadBypassed(defs *ontologyDefinitions, prepared *ontologyquery.PreparedQuery) bool {
	if prepared.UsesSemantic || prepared.UsesSearch || prepared.UsesLexical {
		return true
	}
	if prepared.Introspection {
		return false
	}
	exec := defs.exec
	bypassed := false
	visitGraphQLFields(prepared.Document, prepared.Operation.SelectionSet, func(root *ast.Field) {
		switch {
		case graphQLBypassRoots[root.Name]:
			bypassed = true
		case root.Name == "ontology":
			visitGraphQLFields(prepared.Document, root.SelectionSet, func(field *ast.Field) {
				if !graphQLCoveredOntologyFields[field.Name] {
					bypassed = true
				}
			})
		case root.Name == "validation" || root.Name == "__typename":
		case graphQLCoveredRoots[root.Name] || exec.RootTypes[root.Name] != "":
			if selectionReadsNoteFiles(defs.schema, prepared.Document, root.SelectionSet) {
				bypassed = true
			}
		default:
			// A root this file does not classify is never cached.
			bypassed = true
		}
	})
	return bypassed
}

// graphQLIndexFields are the built-in fields, on every type the node and note
// roots reach, that read only the index. graphQLNoteFileFields are the ones
// that read note files on disk, which change before the watcher's write moves
// the generation. Both are keyed by graphQLFieldKey, so a field on a new type
// is never cached because an index field elsewhere shares its name. A request
// selecting any field outside graphQLIndexFields at any depth bypasses the
// cache; TestGraphQLReadCacheClassifiesEveryReachableField fails until a new
// field is classified here.
var graphQLIndexFields = graphQLFieldKeys(map[string][]string{
	"Node":              {"nodeId", "nodeKind", "path", "ref", "resolvedType", "title"},
	"Note":              {"backlinked", "connected", "evidenceRepresentation", "format", "frontmatter", "issueCount", "linked", "nodeId", "nodeKind", "notePath", "path", "ref", "resolvedType", "score", "sourceCapabilities", "sourceRepresentation", "tags", "title", "updatedAt"},
	"NoteNode":          {"backlinked", "connected", "evidenceRepresentation", "format", "frontmatter", "issueCount", "linked", "nodeId", "nodeKind", "notePath", "path", "ref", "resolvedType", "score", "sourceCapabilities", "sourceRepresentation", "tags", "title", "updatedAt"},
	"Section":           {"id", "issueCount", "nodeId", "nodeKind", "notePath", "path", "ref", "resolvedType", "title", "updatedAt"},
	"EmbeddedRecord":    {"id", "issueCount", "nodeId", "nodeKind", "notePath", "path", "ref", "resolvedType", "title", "updatedAt"},
	"CodeFile":          {"nodeId", "nodeKind", "path", "ref", "resolvedType", "title"},
	"CodeSymbol":        {"nodeId", "nodeKind", "path", "ref", "resolvedType", "title"},
	"NodeRef":           {"fragment", "kind", "nodeId", "notePath", "path", "ref", "structural", "typeName"},
	"NodeRefResolution": {"candidates", "found", "input", "kind", "path", "reason", "ref", "resolvedType", "title"},
	"NodeBatchResult":   {"items", "pageInfo"},
	"NodeBatchItem":     {"error", "node", "ref", "requestedRef"},
	"NoteConnection":    {"nodes", "pageInfo", "warnings"},
	"PageInfo":          {"maxFirst", "queryShapeVersion", "requestedFirst", "returnedCount", "truncated"},
	"RuntimeWarning":    {"code", "message", "path"},
	"GroupCountResult":  {"groups", "total", "truncated"},
	"GroupCount":        {"count", "distinct", "values"},
})

var graphQLNoteFileFields = graphQLFieldKeys(map[string][]string{
	// Note and section bodies and the structure projected from them, the
	// locators, workspace, and graphs that scan section bodies for links.
	"Node":           {"localGraph", "locator", "neighborhood", "workspace"},
	"Note":           {"content", "localGraph", "locator", "neighborhood", "workspace"},
	"NoteNode":       {"content", "localGraph", "locator", "neighborhood", "workspace"},
	"Section":        {"children", "content", "level", "localGraph", "locator", "neighborhood", "workspace"},
	"EmbeddedRecord": {"children", "content", "localGraph", "locator", "neighborhood", "workspace"},
	// Code nodes, which read code files.
	"CodeFile":   {"language", "localGraph", "locator", "neighborhood", "symbols", "workspace"},
	"CodeSymbol": {"docComment", "fqn", "language", "localGraph", "locator", "neighborhood", "signature", "symbol", "workspace"},
})

func graphQLFieldKeys(fields map[string][]string) map[string]bool {
	keys := map[string]bool{}
	for owner, names := range fields {
		for _, name := range names {
			keys[owner+"."+name] = true
		}
	}
	return keys
}

// graphQLFieldKey keys a built-in field by its parent type, or, on an authored
// type, by its NoteNode or Section interface or EmbeddedRecord role, since
// authored type names come from each vault's schema. An authored interface has
// the fields all three share.
func graphQLFieldKey(schema *ontoschema.Schema, parent *ast.Definition, name string) string {
	if parent == nil {
		return ""
	}
	owner := parent.Name
	for _, iface := range parent.Interfaces {
		if iface == "NoteNode" || iface == "Section" {
			owner = iface
			break
		}
	}
	if owner == parent.Name && schema != nil {
		if nt := schema.Types[parent.Name]; nt != nil && nt.Record != nil || schema.Interfaces[parent.Name] != nil {
			owner = "EmbeddedRecord"
		}
	}
	return owner + "." + name
}

// selectionReadsNoteFiles reports whether set selects, at any depth, a field
// read from note files: a built-in field outside graphQLIndexFields, or an
// authored field the index does not hold (non-section embedded containers,
// relations the executor resolves from note files, and fields without an
// indexed query capability), mirroring the query layer's projection rule.
func selectionReadsNoteFiles(schema *ontoschema.Schema, doc *ast.QueryDocument, set ast.SelectionSet) bool {
	reads := false
	visitGraphQLFields(doc, set, func(field *ast.Field) {
		if reads {
			return
		}
		if authored := authoredGraphQLField(schema, field); authored != nil {
			if authored.Kind == ontoschema.FieldKindSection {
				// Index-backed Markdown section resolution only runs under a
				// concrete Note object (never under EmbeddedNode roots or
				// direct node(ref:) section targets, which project from disk).
				if field.ObjectDefinition == nil || field.ObjectDefinition.Kind != ast.Object || !isNoteDefinition(field.ObjectDefinition) {
					reads = true
					return
				}
				if !ontologyquery.SectionSelectionReadsIndexOnly(schema, doc, field.ObjectDefinition, field) {
					reads = true
					return
				}
				sectionType := schema.Types[authored.TypeName]
				if sectionSelectionTargetsReadNoteFiles(schema, doc, sectionType, field.SelectionSet) {
					reads = true
				}
				return
			} else if !authoredFieldIndexed(schema, field.ObjectDefinition, authored) {
				reads = true
				return
			}
		} else if field.Name != "__typename" && !graphQLIndexFields[graphQLFieldKey(schema, field.ObjectDefinition, field.Name)] {
			reads = true
			return
		}
		reads = selectionReadsNoteFiles(schema, doc, field.SelectionSet)
	})
	return reads
}

// sectionSelectionTargetsReadNoteFiles walks an already-verified index-only
// Markdown section selection and checks whether any nested @link/@neighbors
// target note selections (or nested index-only sections) read note files.
func sectionSelectionTargetsReadNoteFiles(schema *ontoschema.Schema, doc *ast.QueryDocument, sectionType *ontoschema.NoteType, set ast.SelectionSet) bool {
	if schema == nil || sectionType == nil || len(set) == 0 {
		return false
	}
	reads := false
	visitGraphQLFields(doc, set, func(field *ast.Field) {
		if reads {
			return
		}
		sf := sectionType.ByName[field.Name]
		if sf == nil {
			// Built-in section fields (ref, title, updatedAt, etc.) were already
			// verified by SectionSelectionReadsIndexOnly; ref subfields stay indexed.
			if field.Name == "ref" && selectionReadsNoteFiles(schema, doc, field.SelectionSet) {
				reads = true
			}
			return
		}
		switch sf.Kind {
		case ontoschema.FieldKindSection:
			if childType := schema.Types[sf.TypeName]; childType != nil {
				if sectionSelectionTargetsReadNoteFiles(schema, doc, childType, field.SelectionSet) {
					reads = true
				}
			}
		case ontoschema.FieldKindLink, ontoschema.FieldKindNeighbor:
			if selectionReadsNoteFiles(schema, doc, field.SelectionSet) {
				reads = true
			}
		}
	})
	return reads
}

// authoredGraphQLField returns the ontology field a selected field reads,
// when its parent is an authored type or interface and the executor resolves
// the authored field: a note node resolves some built-in names first, even
// when its type declares a field of the same name.
func authoredGraphQLField(schema *ontoschema.Schema, field *ast.Field) *ontoschema.Field {
	if schema == nil || field.ObjectDefinition == nil {
		return nil
	}
	if isNoteDefinition(field.ObjectDefinition) && ontologyquery.NoteBuiltinFieldPrecedes(field.Name) {
		return nil
	}
	parent := field.ObjectDefinition.Name
	if noteType := schema.Types[parent]; noteType != nil {
		return noteType.ByName[field.Name]
	}
	if iface := schema.Interfaces[parent]; iface != nil {
		return iface.ByName[field.Name]
	}
	return nil
}

// isNoteDefinition reports whether a field's parent may be a note node, so a
// note's built-in fields can take precedence over authored ones. The executor
// resolves by the concrete node, and an interface or union's possible types
// can include notes even when it declares neither note interface, so any
// abstract parent counts: classifying it as a note only ever bypasses the
// cache, never caches a disk read.
func isNoteDefinition(def *ast.Definition) bool {
	if def.Kind == ast.Interface || def.Kind == ast.Union {
		return true
	}
	return slices.Contains(def.Interfaces, "NoteNode") || slices.Contains(def.Interfaces, "Note")
}

func authoredFieldIndexed(schema *ontoschema.Schema, parent *ast.Definition, field *ontoschema.Field) bool {
	switch field.Kind {
	case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum, ontoschema.FieldKindLink:
		_, ok := ontoschema.FieldQueryCapabilityForField(schema, field)
		return ok
	case ontoschema.FieldKindSection:
		return false
	case ontoschema.FieldKindNeighbor, ontoschema.FieldKindReverse:
		if parent == nil || parent.Kind != ast.Object || schema == nil {
			return false
		}
		if isNoteDefinition(parent) {
			return ontologyquery.NoteRelationReadsIndexOnly(schema, field)
		}
		return false
	}
	return false
}

// visitGraphQLFields calls visit for each field directly in set, looking
// through inline fragments and fragment spreads.
func visitGraphQLFields(doc *ast.QueryDocument, set ast.SelectionSet, visit func(*ast.Field)) {
	seen := map[string]bool{}
	var walk func(ast.SelectionSet)
	walk = func(set ast.SelectionSet) {
		for _, selection := range set {
			switch current := selection.(type) {
			case *ast.Field:
				visit(current)
			case *ast.InlineFragment:
				walk(current.SelectionSet)
			case *ast.FragmentSpread:
				if seen[current.Name] {
					continue
				}
				seen[current.Name] = true
				if fragment := doc.Fragments.ForName(current.Name); fragment != nil {
					walk(fragment.SelectionSet)
				}
			}
		}
	}
	walk(set)
}
