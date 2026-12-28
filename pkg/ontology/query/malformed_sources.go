package query

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
)

const warningMalformedSource = "malformed_source"

// malformedSourceReader reads the malformed notes once, on the first root that
// asks. A note the overlay touches is left out: its staged content replaces
// the source the index judged.
// shortcut: staged metadata that is itself malformed gives no warning; the
// edit session's own validation reports it.
func malformedSourceReader(ctx context.Context, deps Deps) func() ([]ontoschema.MalformedSource, error) {
	return sync.OnceValues(func() ([]ontoschema.MalformedSource, error) {
		rows, err := deps.Store.MalformedNoteSources(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]ontoschema.MalformedSource, 0, len(rows))
		for _, row := range rows {
			if deps.ReadOverlay.TouchesPath(row.Path) {
				continue
			}
			source := ontoschema.MalformedSource{Path: row.Path, TypeName: row.TypeName, Fatal: row.Fatal, HasMetadata: true, HasItems: true}
			if provider, ok := deps.NoteFormats.ProviderForPath(paths.RelPath(row.Path)); ok {
				capabilities := provider.Descriptor().Capabilities
				source.HasMetadata = capabilities.Has(noteformat.CapabilityRootMetadataReading)
				// YAML and JSON read as structure too, but only as records.
				source.HasItems = source.HasMetadata && capabilities.Has(noteformat.CapabilityStructuralReading)
			}
			out = append(out, source)
		}
		return out, nil
	})
}

// warnMalformedSources warns when a root's rows may omit or misplace records
// of notes whose source did not parse. Pagination coverage stays as it is:
// `complete` says the indexed match was exhausted, and this says what the
// index could not know. fields are the ones the root filters, sorts, or groups
// by, and partial says the page may leave matches out. A note the root's path argument or path filters exclude never warns.
func (e *executor) warnMalformedSources(ctx context.Context, typeName string, args map[string]any, fields []string, partial bool, path []string) {
	sources, err := e.malformedSources()
	if err != nil {
		e.addWarning(path, warningMalformedSource, "could not check for malformed notes: "+err.Error())
		return
	}
	if len(sources) == 0 {
		return
	}
	only := ""
	if raw := strings.TrimSpace(stringValue(args["path"])); raw != "" {
		notePath, err := e.normalizedNotePath(raw)
		if err == nil {
			only, err = e.storedNotePath(ctx, notePath)
		}
		if err != nil || e.noteSourceDeleted(only) {
			return
		}
	}
	var pathFilters []pushdown.FilterInput
	for _, filter := range rootFilterInputs(args["filters"]) {
		if pushdown.IsBuiltinFieldKey(filter.Field) {
			pathFilters = append(pathFilters, filter)
		}
	}
	types := e.possibleConcreteTypes(typeName)
	property, _ := args["property"].(map[string]any)
	readsMetadata := property != nil && !strings.EqualFold(strings.TrimSpace(stringValue(property["source"])), string(PropertySourceInline))
	find := strings.Fields(strings.ToLower(stringValue(args["find"])))

	var affected []string
	for _, source := range sources {
		if only != "" && source.Path != only {
			continue
		}
		// The root already evaluated these filters, so an operator error cannot reach here.
		if slices.ContainsFunc(pathFilters, func(filter pushdown.FilterInput) bool {
			matches, _ := rootFilterMatches([]string{source.Path}, filter, "note", nil)
			return !matches
		}) {
			continue
		}
		unknown := false
		if e.typeMatchesOrImplements(source.TypeName, typeName) {
			unknown = readsMetadata || e.schema.MembershipUnknown(source.TypeName, source) ||
				// find takes a note when any word is in its path or title, and ranks by how many are. The title may be lost.
				len(find) > 0 && (partial || !slices.ContainsFunc(find, func(word string) bool { return strings.Contains(strings.ToLower(source.Path), word) })) ||
				slices.ContainsFunc(fields, func(name string) bool { return e.fieldReadsMetadata(source.TypeName, name) })
		} else {
			unknown = slices.ContainsFunc(types, func(name string) bool { return e.schema.MembershipUnknown(name, source) })
		}
		if unknown {
			affected = append(affected, source.Path)
		}
	}
	if len(affected) == 0 {
		return
	}
	e.addWarning(path, warningMalformedSource, fmt.Sprintf(
		"results may omit, misplace, or wrongly include %s records: %d malformed source(s) did not parse, so their type and fields are unknown: %s", typeName, len(affected), sourcePathSample(affected)))
}

func sourcePathSample(affected []string) string {
	const limit = 5
	listed := strings.Join(affected[:min(len(affected), limit)], ", ")
	if more := len(affected) - limit; more > 0 {
		listed += fmt.Sprintf(", and %d more", more)
	}
	return listed
}

// fieldReadsMetadata reports whether the type's field takes its value from the
// metadata block a malformed note loses.
func (e *executor) fieldReadsMetadata(typeName, name string) bool {
	if field := rootSchemaField(e.schema.Types[typeName], name); field != nil {
		return field.SourceKind == ontoschema.FieldSourceFrontmatter
	}
	switch name {
	case "path", "notePath", "ref", recordFieldUpdatedAt:
		return false
	}
	return true
}

// typedRootMetadataFields lists the fields that can drop a record from a typed
// root: its filters, and its sort on a partial page.
func typedRootMetadataFields(args map[string]any, partial bool) []string {
	var fields []string
	for _, filter := range rootFilterInputs(args["filters"]) {
		fields = append(fields, strings.TrimSpace(filter.Field))
	}
	if partial {
		for _, sort := range rootSortInputs(args["sort"]) {
			fields = append(fields, strings.TrimSpace(sort.Field))
		}
	}
	return fields
}

func groupCountsMetadataFields(args map[string]any) []string {
	fields := typedRootMetadataFields(args, false)
	for _, raw := range append(slices.Clip(anyList(args["by"])), args["distinct"]) {
		key, _ := raw.(map[string]any)
		if key != nil {
			fields = append(append(fields, stringValue(key["field"])), stringListValue(key["also"])...)
		}
	}
	return fields
}
