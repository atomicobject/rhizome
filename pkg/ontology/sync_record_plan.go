package ontology

import (
	"context"
	"encoding/json"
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
	// inboundTypes are the Markdown types an INBOUND edge can reach. Such an
	// edge is stored under its target, so the hosts and those notes reproject
	// together.
	inboundTypes map[string]bool
}

func newRecordBinding(schema *ontoschema.Schema) *recordBinding {
	hosts := recordTypes(schema)
	if len(hosts) == 0 {
		return nil
	}
	b := &recordBinding{schema: schema, hosts: hosts, targetNames: map[string]bool{}, inboundTypes: map[string]bool{}}
	keys, owners, fields, inbound := map[string]bool{"": true}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, typ := range hosts {
		for _, field := range typ.Fields {
			if field.Record == nil || field.Record.References == nil {
				continue
			}
			rule := field.Record.References
			owners[typ.Name], fields[field.Name] = true, true
			names := append([]string(nil), rule.To...)
			for _, target := range rule.Targets {
				names = append(names, target.Type)
			}
			for _, name := range names {
				b.targetNames[name] = true
				if rule.Edge != nil && rule.Edge.Direction == ontoschema.NeighborDirectionInbound {
					inbound[name] = true
				}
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
		for target := range inbound {
			if ontoschema.TypeMatchesOrImplements(schema, name, target) {
				b.inboundTypes[name] = true
			}
		}
	}
	for key := range keys {
		b.targetKeys = append(b.targetKeys, key)
		if key != "" && key != ontoschema.RecordTargetKeyFileStem {
			b.keyFields = append(b.keyFields, key)
		}
		if key == "title" {
			b.keyFields = append(b.keyFields, WrittenTitleField)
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
// keep names filters them to the names references resolve through. An empty
// key value offers nothing: the catalog publishes a present but empty field
// as one empty value.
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
				if len(values) != 1 || values[0] == "" {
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

func (b *recordBinding) keep(name string) bool { return b.targetNames[name] }

func (b *recordBinding) documentEntries(document *PreparedDocument) []string {
	if document == nil || document.rootProjection == nil {
		return nil
	}
	node := document.rootProjection
	return markdownTargetEntries(b.schema, node.Type, node.Ref.NotePath, document.markdown != nil, func(key string) []string { return node.Fields[key].Values }, b.targetKeys, b.keep)
}

// publishedRecordTarget is a root note as the store last published it.
type publishedRecordTarget struct {
	ref      NodeRef
	typ      *ontoschema.NoteType
	markdown bool
	fields   map[string][]string
}

// field returns the values the note was projected with, so a published note and
// a reprojected one offer the same keys. A title is matched as written.
func (t publishedRecordTarget) field(key string) []string {
	if ReadsNoteTitle(t.typ, t.typ.ByName[key]) {
		key = WrittenTitleField
	}
	return t.fields[strings.ToLower(key)]
}

func (b *recordBinding) decodePublishedTargets(roots []semdb.OntologyPublishedRoot) ([]publishedRecordTarget, []string) {
	out := make([]publishedRecordTarget, 0, len(roots))
	var broken []string
	for _, root := range roots {
		if !slices.Contains(b.targetTypes, root.TypeName) {
			continue
		}
		var ref NodeRef
		if json.Unmarshal([]byte(root.NodeRefJSON), &ref) != nil {
			broken = append(broken, root.NotePath)
			continue
		}
		out = append(out, publishedRecordTarget{ref: ref, typ: b.schema.Types[root.TypeName], markdown: root.FormatID == "markdown", fields: root.Fields})
	}
	return out, broken
}

// publishedTargets returns the published target-type roots, and the paths
// whose stored ref does not decode: those reproject instead of binding.
func (b *recordBinding) publishedTargets(ctx context.Context, store *semdb.Store, paths []string) ([]publishedRecordTarget, []string, error) {
	roots, err := store.OntologyPublishedRoots(ctx, b.targetTypes, b.keyFields, paths)
	if err != nil {
		return nil, nil, err
	}
	out, broken := b.decodePublishedTargets(roots)
	return out, broken, nil
}

// publishedBinding is what the notes a sync reprojects offered hosts when
// they were last published.
type publishedBinding struct {
	entries map[string][]string
	refs    map[string]NodeRef  // root refs of notes a host resolved to
	known   map[string]struct{} // paths whose prior published or retired root was observed
}

// missingTargetRoot reports whether any path in paths previously held a
// reference-target type (per priorTypes) or is being repaired (in incomplete
// but not in edited) yet had no published or retired root to compare against.
func (b *recordBinding) missingTargetRoot(paths, edited, incomplete []string, priorTypes []semdb.OntologyNoteTypeRow, known map[string]struct{}) bool {
	for _, row := range priorTypes {
		if slices.Contains(paths, row.NotePath) && slices.Contains(b.targetTypes, row.TypeName) {
			if _, ok := known[row.NotePath]; !ok {
				return true
			}
		}
	}
	for _, path := range incomplete {
		if slices.Contains(paths, path) && !slices.Contains(edited, path) {
			if _, ok := known[path]; !ok {
				return true
			}
		}
	}
	return false
}

// rebindFor reports whether a sync that reprojects load and deletes gone must
// rebind the host source set before reprojecting anything: it touches a host,
// deletes a note of a target type, edits a note a host resolved to (the
// host stores its root ref: byte span and structure), or repairs a target whose
// prior published root is missing. Otherwise it returns what those notes
// offered when published, to compare once they are reprojected. edited lists
// the notes known to have changed.
func (b *recordBinding) rebindFor(ctx context.Context, store *semdb.Store, edited, load, gone, incomplete []string, priorTypes []semdb.OntologyNoteTypeRow, retiredRoots []semdb.OntologyPublishedRoot) (bool, *publishedBinding, error) {
	paths := normalizeStringSet(append(append([]string(nil), load...), gone...))
	if slices.ContainsFunc(paths, b.isHost) {
		return true, nil, nil
	}
	referenced, err := store.OntologyReferencedTargetPaths(ctx, b.refOwners, b.refFields, paths)
	if err != nil {
		return false, nil, err
	}
	for path := range referenced {
		// Reprojecting a note drops the INBOUND edges stored under it.
		if len(b.inboundTypes) > 0 || slices.Contains(edited, path) || slices.Contains(gone, path) {
			return true, nil, nil
		}
	}
	var retiredForPlan []semdb.OntologyPublishedRoot
	retiredSeen := make(map[string]struct{}, len(retiredRoots))
	for _, root := range retiredRoots {
		if _, seen := retiredSeen[root.NotePath]; seen || !slices.Contains(paths, root.NotePath) {
			continue
		}
		retiredSeen[root.NotePath] = struct{}{}
		retiredForPlan = append(retiredForPlan, root)
	}
	var storePaths []string
	for _, path := range paths {
		if _, ok := retiredSeen[path]; !ok {
			storePaths = append(storePaths, path)
		}
	}
	published, broken := b.decodePublishedTargets(retiredForPlan)
	if len(broken) > 0 {
		return true, nil, nil
	}
	if len(storePaths) > 0 {
		fromStore, storeBroken, err := b.publishedTargets(ctx, store, storePaths)
		if err != nil || len(storeBroken) > 0 {
			return len(storeBroken) > 0, nil, err
		}
		published = append(published, fromStore...)
	}
	binding := &publishedBinding{
		entries: map[string][]string{},
		refs:    map[string]NodeRef{},
		known:   make(map[string]struct{}, len(retiredSeen)+len(published)),
	}
	for path := range retiredSeen {
		binding.known[path] = struct{}{}
	}
	for _, target := range published {
		path := target.ref.NotePath
		// A deleted note's source format left with it, so its published
		// entries are incomplete; any lookup key it offered may now resolve.
		if slices.Contains(gone, path) {
			return true, nil, nil
		}
		binding.known[path] = struct{}{}
		binding.entries[path] = markdownTargetEntries(b.schema, target.typ, path, target.markdown, target.field, b.targetKeys, b.keep)
		if referenced[path] {
			binding.refs[path] = target.ref
		}
	}
	if b.missingTargetRoot(paths, edited, incomplete, priorTypes, binding.known) {
		return true, nil, nil
	}
	for path := range referenced {
		// Nothing published to compare a referenced note against.
		if _, ok := binding.refs[path]; !ok {
			return true, nil, nil
		}
	}
	return false, binding, nil
}

// changed reports whether a reprojected note offers hosts something other
// than it did when published: different lookup entries (a new, retyped,
// re-keyed or renamed target) or, for a note a host resolved to, a moved root.
func (p *publishedBinding) changed(b *recordBinding, jobs []noteSyncJob) bool {
	for _, job := range jobs {
		prepared, path := job.projected.prepared, job.doc.Path
		if !slices.Equal(b.documentEntries(prepared), p.entries[path]) {
			return true
		}
		if ref, ok := p.refs[path]; ok && (prepared == nil || prepared.rootProjection == nil || prepared.rootProjection.Ref != ref) {
			return true
		}
	}
	return false
}

// expand adds what a host rebind reprojects to plan: every current host,
// the notes in reproject and, because an INBOUND edge is stored under its
// target, every current note of a type such an edge can reach. Other targets
// bind from published roots.
func (b *recordBinding) expand(plan *syncPlan, current []string, targets []publishedRecordTarget, reproject []string) {
	if plan.ForcePaths == nil {
		plan.ForcePaths = map[string]struct{}{}
	}
	add := func(path string) {
		plan.LoadPaths = append(plan.LoadPaths, path)
		plan.ReplacePaths = append(plan.ReplacePaths, path)
		plan.ForcePaths[path] = struct{}{}
	}
	for _, path := range current {
		if b.isHost(path) {
			add(path)
		}
	}
	for _, target := range targets {
		if target.typ != nil && b.inboundTypes[target.typ.Name] {
			add(target.ref.NotePath)
		}
	}
	for _, path := range reproject {
		add(path)
	}
	plan.LoadPaths = normalizeStringSet(plan.LoadPaths)
	plan.ReplacePaths = normalizeStringSet(plan.ReplacePaths)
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
