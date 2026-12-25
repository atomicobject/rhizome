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

const (
	warningMalformedSource   = "malformed_source"
	malformedSourcesReported = 5
)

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
			provider, ok := deps.NoteFormats.ProviderForPath(paths.RelPath(row.Path))
			out = append(out, ontoschema.MalformedSource{
				Path: row.Path, TypeName: row.TypeName, Fatal: row.Fatal,
				HasMetadata: !ok || provider.Descriptor().Capabilities.Has(noteformat.CapabilityRootMetadataReading),
			})
		}
		return out, nil
	})
}

// warnMalformedSources warns when a root's rows may omit or misplace records
// of notes whose source did not parse. Pagination coverage stays as it is:
// `complete` says the indexed match was exhausted, and this says what the
// index could not know. fields are the ones the root filters, sorts, or groups
// by. A note the root's path argument or path filters exclude never warns.
func (e *executor) warnMalformedSources(ctx context.Context, typeName string, args map[string]any, fields []string, path []string) {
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
	readsMetadata := args["property"] != nil || slices.ContainsFunc(fields, func(name string) bool { return e.fieldReadsMetadata(types, name) })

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
		if e.typeMatchesOrImplements(source.TypeName, typeName) {
			if !readsMetadata {
				continue
			}
		} else if !slices.ContainsFunc(types, func(name string) bool { return e.schema.CouldHide(name, source) }) {
			continue
		}
		affected = append(affected, source.Path)
	}
	if len(affected) == 0 {
		return
	}
	listed := strings.Join(affected[:min(len(affected), malformedSourcesReported)], ", ")
	if more := len(affected) - malformedSourcesReported; more > 0 {
		listed += fmt.Sprintf(", and %d more", more)
	}
	e.addWarning(path, warningMalformedSource, fmt.Sprintf(
		"results may omit or misplace %s records: %d malformed source(s) did not parse, so their type and fields are unknown: %s", typeName, len(affected), listed))
}

// fieldReadsMetadata reports whether a field's value comes from the metadata
// block a malformed note loses, for any of the types.
func (e *executor) fieldReadsMetadata(types []string, name string) bool {
	switch name {
	case "path", "notePath", "ref", recordFieldUpdatedAt:
		return false
	}
	return slices.ContainsFunc(types, func(typeName string) bool {
		field := rootSchemaField(e.schema.Types[typeName], name)
		return field == nil || field.SourceKind == ontoschema.FieldSourceFrontmatter
	})
}

// typedRootMetadataFields lists the fields that can drop a record from a typed
// root: its filters, and on a page of a longer result its sort.
func typedRootMetadataFields(args map[string]any, paged bool) []string {
	var fields []string
	for _, filter := range rootFilterInputs(args["filters"]) {
		fields = append(fields, strings.TrimSpace(filter.Field))
	}
	if paged {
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
