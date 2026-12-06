package ontology

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func recordTypes(schema *ontoschema.Schema) []*ontoschema.NoteType {
	var types []*ontoschema.NoteType
	if schema == nil {
		return nil
	}
	for _, typ := range schema.Types {
		if typ.Record != nil {
			types = append(types, typ)
		}
	}
	return types
}

func matchesAnySource(types []*ontoschema.NoteType, path string) bool {
	for _, typ := range types {
		if sourceMatchersMatchNote(typ.SourceMatchers, &noteDoc{Path: path}) {
			return true
		}
	}
	return false
}

// RecordSourceSetPaths returns touched plus, when a touched path hosts a
// RECORD source, every current RECORD host: positional numbering and logical
// IDs span the declared source set, so semantic chunks refresh with the
// catalog's rebinding. current is read only when such a host is touched.
func RecordSourceSetPaths(schema *ontoschema.Schema, touched []string, current func() ([]string, error)) ([]string, error) {
	types := recordTypes(schema)
	hit := false
	for _, path := range touched {
		if matchesAnySource(types, path) {
			hit = true
			break
		}
	}
	out := append([]string(nil), touched...)
	if hit {
		paths, err := current()
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			if matchesAnySource(types, path) {
				out = append(out, path)
			}
		}
	}
	return normalizeStringSet(out), nil
}

// recordBinding is what RECORD reference binding reads outside its hosts.
// Hosts bind together: positional numbering and logical keys span the source
// set. A Markdown note reaches a host only through its lookup entries (type,
// path, file stem and target-key fields) and, once a reference resolves to
// it, through the root ref the host stores. Anything else leaves hosts alone.
type recordBinding struct {
	schema      *ontoschema.Schema
	hosts       []*ontoschema.NoteType
	targetNames map[string]bool
	targetTypes []string
	targetKeys  []string
	keyFields   []string
	refOwners   []string
	refFields   []string
}

func newRecordBinding(schema *ontoschema.Schema) *recordBinding {
	hosts := recordTypes(schema)
	if len(hosts) == 0 {
		return nil
	}
	b := &recordBinding{schema: schema, hosts: hosts, targetNames: map[string]bool{}}
	keys, owners, fields := map[string]bool{"": true}, map[string]bool{}, map[string]bool{}
	for _, typ := range hosts {
		for _, field := range typ.Fields {
			if field.Record == nil || field.Record.References == nil {
				continue
			}
			rule := field.Record.References
			owners[typ.Name], fields[field.Name] = true, true
			for _, name := range rule.To {
				b.targetNames[name] = true
			}
			for _, target := range rule.Targets {
				b.targetNames[target.Type] = true
			}
			for _, key := range rule.TargetKeys {
				keys[key] = true
			}
		}
	}
	for name, typ := range schema.Types {
		if typ.Record != nil || ontoschema.EffectiveTypeRole(typ) != ontoschema.TypeRoleNote {
			continue
		}
		for target := range b.targetNames {
			if ontoschema.TypeMatchesOrImplements(schema, name, target) {
				b.targetTypes = append(b.targetTypes, name)
				break
			}
		}
	}
	for key := range keys {
		b.targetKeys = append(b.targetKeys, key)
		if key != "" && key != ontoschema.RecordTargetKeyFileStem {
			b.keyFields = append(b.keyFields, key)
		}
	}
	for name := range owners {
		b.refOwners = append(b.refOwners, name)
	}
	for name := range fields {
		b.refFields = append(b.refFields, name)
	}
	slices.Sort(b.targetTypes)
	slices.Sort(b.targetKeys)
	slices.Sort(b.keyFields)
	slices.Sort(b.refOwners)
	slices.Sort(b.refFields)
	return b
}

func (b *recordBinding) isHost(path string) bool { return matchesAnySource(b.hosts, path) }

// markdownTargetEntries lists the reference lookup keys one root note offers;
// keep names filters them to the names references resolve through.
func markdownTargetEntries(schema *ontoschema.Schema, typ *ontoschema.NoteType, notePath string, markdown bool, field func(string) []string, targetKeys []string, keep func(string) bool) []string {
	if typ == nil || ontoschema.EffectiveTypeRole(typ) != ontoschema.TypeRoleNote {
		return nil
	}
	names := []string{typ.Name}
	for name := range schema.Interfaces {
		if ontoschema.TypeMatchesOrImplements(schema, typ.Name, name) {
			names = append(names, name)
		}
	}
	var out []string
	for _, name := range names {
		if keep != nil && !keep(name) {
			continue
		}
		for _, targetKey := range targetKeys {
			value := notePath
			if targetKey == "" || targetKey == ontoschema.RecordTargetKeyFileStem {
				if !markdown {
					continue
				}
				if targetKey != "" {
					value = strings.TrimSuffix(path.Base(value), path.Ext(value))
				}
			} else {
				values := field(targetKey)
				if len(values) != 1 {
					continue
				}
				value = values[0]
			}
			out = append(out, referenceLookupKey(targetKey, name, value))
		}
	}
	slices.Sort(out)
	return out
}

func (b *recordBinding) documentEntries(document *PreparedDocument) []string {
	if document == nil || document.rootProjection == nil {
		return nil
	}
	node := document.rootProjection
	return markdownTargetEntries(b.schema, node.Type, node.Ref.NotePath, document.markdown != nil, func(key string) []string { return node.Fields[key].Values }, b.targetKeys, func(name string) bool { return b.targetNames[name] })
}

// publishedRecordTarget is a root note as the store last published it.
type publishedRecordTarget struct {
	ref      NodeRef
	typ      *ontoschema.NoteType
	markdown bool
	fields   map[string][]string
}

func (t publishedRecordTarget) field(key string) []string { return t.fields[strings.ToLower(key)] }

func (b *recordBinding) publishedTargets(ctx context.Context, store *semdb.Store, paths []string) ([]publishedRecordTarget, error) {
	roots, err := store.OntologyPublishedRoots(ctx, b.targetTypes, b.keyFields, paths)
	if err != nil {
		return nil, err
	}
	out := make([]publishedRecordTarget, 0, len(roots))
	for _, root := range roots {
		var ref NodeRef
		if err := json.Unmarshal([]byte(root.NodeRefJSON), &ref); err != nil {
			return nil, fmt.Errorf("decode published root ref for %s: %w", root.NotePath, err)
		}
		out = append(out, publishedRecordTarget{ref: ref, typ: b.schema.Types[root.TypeName], markdown: root.FormatID == "markdown", fields: root.Fields})
	}
	return out, nil
}

// planHostRebind reports whether touched paths force the host source set to
// rebind before any note is reprojected, and returns the published lookup
// entries of the touched paths for comparison once they are reprojected.
func (b *recordBinding) planHostRebind(ctx context.Context, store *semdb.Store, changed, deleted []string) (bool, map[string][]string, error) {
	touched := normalizeStringSet(append(append([]string(nil), changed...), deleted...))
	for _, path := range touched {
		if b.isHost(path) {
			return true, nil, nil
		}
	}
	// A host stores the root ref (byte span and structure) of each Markdown
	// note it resolved to, so any edit to such a note rebinds the hosts.
	referenced, err := store.OntologyReferencedTargetPaths(ctx, b.refOwners, b.refFields, touched)
	if err != nil || len(referenced) > 0 {
		return len(referenced) > 0, nil, err
	}
	published, err := b.publishedTargets(ctx, store, touched)
	if err != nil {
		return false, nil, err
	}
	entries := map[string][]string{}
	for _, target := range published {
		entries[target.ref.NotePath] = markdownTargetEntries(b.schema, target.typ, target.ref.NotePath, target.markdown, target.field, b.targetKeys, func(name string) bool { return b.targetNames[name] })
	}
	for _, path := range deleted {
		if len(entries[path]) > 0 {
			return true, nil, nil
		}
	}
	return false, entries, nil
}

// keysChanged reports whether a reprojected changed note offers different
// lookup entries than it did when published, such as a new, retyped or
// re-keyed reference target.
func (b *recordBinding) keysChanged(jobs []noteSyncJob, changed []string, published map[string][]string) bool {
	for _, job := range jobs {
		if !slices.Contains(changed, job.doc.Path) {
			continue
		}
		if !slices.Equal(b.documentEntries(job.projected.prepared), published[job.doc.Path]) {
			return true
		}
	}
	return false
}

// expandRecordBindingPlan adds every current host when the plan rebinds the
// host source set: on request, or when any host is already planned.
func expandRecordBindingPlan(plan *syncPlan, b *recordBinding, current []string, rebind bool) bool {
	if plan == nil || b == nil {
		return false
	}
	for _, paths := range [][]string{plan.LoadPaths, plan.DeletePaths} {
		for _, path := range paths {
			rebind = rebind || b.isHost(path)
		}
	}
	if !rebind {
		return false
	}
	if plan.ForcePaths == nil {
		plan.ForcePaths = map[string]struct{}{}
	}
	for _, path := range current {
		if b.isHost(path) {
			plan.LoadPaths = append(plan.LoadPaths, path)
			plan.ReplacePaths = append(plan.ReplacePaths, path)
			plan.ForcePaths[path] = struct{}{}
		}
	}
	plan.LoadPaths = normalizeStringSet(plan.LoadPaths)
	plan.ReplacePaths = normalizeStringSet(plan.ReplacePaths)
	return true
}

func retainPublishedTargets(targets []publishedRecordTarget, current []string) []publishedRecordTarget {
	keep := make(map[string]struct{}, len(current))
	for _, path := range current {
		keep[path] = struct{}{}
	}
	out := targets[:0]
	for _, target := range targets {
		if _, ok := keep[target.ref.NotePath]; ok {
			out = append(out, target)
		}
	}
	return out
}
