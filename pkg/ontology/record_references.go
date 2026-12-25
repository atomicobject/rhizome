package ontology

import (
	"sort"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

type RecordReferenceOccurrence struct {
	Ordinal    int
	Value      noteformat.ValueID
	Authored   string
	At         string
	Target     *NodeRef
	Diagnostic string
}
type recordReferenceValue struct {
	value  noteformat.ValueID
	scalar *noteformat.MetadataValue
}
type recordReferenceCandidate struct {
	record   *recordProjection
	document *PreparedDocument
}

// BindRecordDocuments composes only declarative membership/source order and
// logical lookup. The starter remains responsible for AO effective-file merges.
func BindRecordDocuments(documents ...*PreparedDocument) {
	bindRecordDocuments(nil, nil, documents...)
}

// bindRecordDocuments binds documents, resolving Markdown targets among the
// documents and the published roots of notes outside them.
func bindRecordDocuments(schema *ontoschema.Schema, published []publishedRecordTarget, documents ...*PreparedDocument) {
	var records []recordReferenceCandidate
	for _, p := range documents {
		if p == nil {
			continue
		}
		if p.hasValidRecords() {
			p.ensureMutableBinding()
		}
		for _, r := range p.records {
			if r.valid {
				records = append(records, recordReferenceCandidate{r, p})
			}
		}
	}
	sort.SliceStable(records, func(i, j int) bool {
		a, b := records[i], records[j]
		if a.record.depth != b.record.depth {
			return a.record.depth < b.record.depth
		}
		if a.record.identity.SourceOrder != b.record.identity.SourceOrder {
			return a.record.identity.SourceOrder < b.record.identity.SourceOrder
		}
		if a.document.root.NotePath != b.document.root.NotePath {
			return a.document.root.NotePath < b.document.root.NotePath
		}
		return a.record.owner.Order < b.record.owner.Order
	})
	positions := map[string]int{}
	for _, candidate := range records {
		r := candidate.record
		if r.identity.Positional {
			parent := ""
			if r.parent != nil {
				parent = r.parent.identity.LogicalKey
			}
			group := recordDigest(r.identity.Space, r.identity.LogicalKind, parent)
			positions[group]++
			r.identity.LogicalKey = strconv.Itoa(positions[group])
			if parent != "" {
				r.identity.LogicalKey = parent + "." + r.identity.LogicalKey
			}
		}
		r.projection.sourceTitle = candidate.document.recordTitle(r)
	}
	index := buildRecordReferenceIndex(records)
	index.addMarkdownTargets(schema, documents, published)
	for _, p := range documents {
		if p == nil {
			continue
		}
		p.rebindRecordReferences(index)
	}
}

func (p *PreparedDocument) referenceValues(id noteformat.ValueID, mode string) []recordReferenceValue {
	value, _ := p.value(id)
	if mode == "BY_SHAPE" {
		switch value.Kind {
		case noteformat.MetadataArray:
			mode = "ELEMENTS"
		case noteformat.MetadataObject:
			mode = "MAPPING_KEYS"
		default:
			mode = "VALUE"
		}
	}
	switch mode {
	case "ELEMENTS":
		if value.Kind != noteformat.MetadataArray {
			p.recordShapeObservation(id, mode, "sequence")
			return nil
		}
		var out []recordReferenceValue
		for _, item := range value.Items {
			v, _ := p.value(item)
			out = append(out, recordReferenceValue{item, v.Scalar})
		}
		return out
	case "MAPPING_KEYS":
		if value.Kind != noteformat.MetadataObject {
			p.recordShapeObservation(id, mode, "mapping")
			return nil
		}
		var out []recordReferenceValue
		for _, entry := range value.Entries {
			key := entry.Key
			out = append(out, recordReferenceValue{id, &key})
		}
		return out
	default:
		return []recordReferenceValue{{id, value.Scalar}}
	}
}

// writtenReference returns id as the source spells it when it is a decimal, since
// a note's text field that a reference names keeps 1.10 apart from 1.1.
func (p *PreparedDocument) writtenReference(reference recordReferenceValue, id string) string {
	if source, _ := p.value(reference.value); source.Kind == noteformat.MetadataFloat && SameNumber(source.Number, id) {
		return source.Number
	}
	return id
}

func (p *PreparedDocument) bindRecordReferences(record *recordProjection, field *ontoschema.Field, index *recordReferenceIndex) {
	rule := field.Record.References
	binding := record.projection.Fields[field.Name]
	binding.ReferenceOccurrences = nil
	binding.ReferenceTargets = nil
	var values []recordReferenceValue
	for _, source := range binding.SourceValues {
		values = append(values, p.referenceValues(source.Value, rule.Values)...)
	}
	for i, value := range values {
		occurrence := RecordReferenceOccurrence{Ordinal: i, Value: value.value}
		if value.scalar != nil {
			occurrence.Authored = sourceScalarText(*value.scalar)
		}
		reject := func(code, message string) {
			occurrence.Diagnostic = code
			p.recordDiagnostic(record, field.Name, code, message)
		}
		if value.scalar == nil || occurrence.Authored == "" || value.scalar.Kind() == noteformat.MetadataNull {
			if rule.Mode == "STRICT" {
				reject("record_reference_invalid", "reference requires a scalar target")
			}
			binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
			continue
		}
		if rule.AllowWildcard && occurrence.Authored == "*" {
			binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
			continue
		}
		id := occurrence.Authored
		allowed := rule.To
		member := ontoschema.RecordSelector{}
		if rule.Encoding == "TYPED" {
			tag, rest, ok := strings.Cut(id, ":")
			id = rest
			found := false
			if ok {
				for _, target := range rule.Targets {
					if target.Tag == tag {
						allowed = []string{target.Type}
						member = target.MemberPath
						found = true
						break
					}
				}
			}
			if !found {
				reject("record_reference_type", "unknown or missing typed reference tag")
				binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
				continue
			}
		}
		if member.Text != "" {
			var ok bool
			id, occurrence.At, ok = strings.Cut(id, ".")
			if !ok || occurrence.At == "" {
				reject("record_reference_member", "typed member reference needs a suffix")
				binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
				continue
			}
		}
		matches := index.resolve(record.identity.Space, allowed, id, rule.MatchPath)
		if len(matches) == 0 && member.Text == "" {
			physical := index.physicalTargets(allowed, id, p.writtenReference(value, id), rule.TargetKeys)
			if len(physical) == 1 {
				ref := physical[0]
				occurrence.Target = &ref
				binding.ReferenceTargets = append(binding.ReferenceTargets, ref)
				binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
				continue
			}
			if len(physical) > 1 {
				reject("record_reference_ambiguous", "reference matches multiple physical records")
				binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
				continue
			}
		}
		if len(matches) > 1 {
			reject("record_reference_ambiguous", "reference matches multiple logical records")
		} else if len(matches) == 0 {
			if rule.Mode == "STRICT" {
				reject("record_reference_unresolved", "reference target is absent")
			}
		} else {
			target := matches[0]
			valid := true
			if member.Text != "" {
				members := target.document.recordProperty(target.record, member)
				declared := false
				found := false
				first, _, _ := strings.Cut(occurrence.At, ".")
				for _, m := range members {
					v, _ := target.document.value(m.value)
					if v.Scalar == nil {
						continue
					}
					declared = true
					if sourceScalarText(*v.Scalar) == first {
						found = true
					}
				}
				if declared && !found {
					valid = false
					reject("record_reference_member", "unknown declared member")
				}
			}
			if valid {
				ref := target.record.projection.Ref
				occurrence.Target = &ref
				binding.ReferenceTargets = append(binding.ReferenceTargets, ref)
			}
		}
		binding.ReferenceOccurrences = append(binding.ReferenceOccurrences, occurrence)
	}
	record.projection.Fields[field.Name] = binding
}

func (p *PreparedDocument) rebindRecordReferences(index *recordReferenceIndex) {
	hasValid := p.hasValidRecords()
	hasRefDiags := p.hasRecordReferenceDiagnostics()
	if !hasValid && !hasRefDiags {
		return
	}
	p.ensureMutableBinding()
	if hasRefDiags {
		retained := make([]RecordDiagnostic, 0, len(p.diagnostics))
		for _, d := range p.diagnostics {
			if !strings.HasPrefix(d.Code, "record_reference_") {
				retained = append(retained, d)
			}
		}
		p.diagnostics = retained
	}
	for _, r := range p.records {
		if !r.valid {
			continue
		}
		for _, field := range r.typ.Fields {
			if field.Record == nil || field.Record.References == nil {
				continue
			}
			p.bindRecordReferences(r, field, index)
		}
	}
}

func (p *PreparedDocument) hasValidRecords() bool {
	if p == nil {
		return false
	}
	for _, r := range p.records {
		if r != nil && r.valid {
			return true
		}
	}
	return false
}

func (p *PreparedDocument) hasRecordReferenceDiagnostics() bool {
	if p == nil {
		return false
	}
	for _, d := range p.diagnostics {
		if strings.HasPrefix(d.Code, "record_reference_") {
			return true
		}
	}
	return false
}

func (p *PreparedDocument) hasMutableRecordState() bool {
	return p != nil && (len(p.records) > 0 || p.hasRecordReferenceDiagnostics())
}

// ensureMutableBinding detaches only the binding-mutable fields (records,
// recordByID, diagnostics, shapeObservations) from a shared preparation before
// any post-prepare mutation. Immutable structural/Markdown state stays shared.
func (p *PreparedDocument) ensureMutableBinding() {
	if p == nil || !p.sharedBinding {
		return
	}
	if p.immutable {
		panic("ontology: attempted to mutate shared immutable PreparedDocument")
	}
	if len(p.records) > 0 {
		clonedByOrig := make(map[*recordProjection]*recordProjection, len(p.records))
		clonedRecords := make([]*recordProjection, len(p.records))
		for i, orig := range p.records {
			if orig == nil {
				continue
			}
			cp := *orig
			if orig.projection != nil {
				proj := *orig.projection
				proj.Prepared = p
				proj.Record = &cp.identity
				if orig.projection.Fields != nil {
					proj.Fields = make(map[string]FieldBinding, len(orig.projection.Fields))
					for k, v := range orig.projection.Fields {
						proj.Fields[k] = v
					}
				}
				cp.projection = &proj
			}
			clonedRecords[i] = &cp
			clonedByOrig[orig] = &cp
		}
		for _, cp := range clonedRecords {
			if cp != nil && cp.parent != nil {
				if parentCopy := clonedByOrig[cp.parent]; parentCopy != nil {
					cp.parent = parentCopy
				}
			}
		}
		p.records = clonedRecords
		if p.recordByID != nil {
			clonedByID := make(map[string][]*recordProjection, len(p.recordByID))
			for id, list := range p.recordByID {
				next := make([]*recordProjection, len(list))
				for i, orig := range list {
					if cp := clonedByOrig[orig]; cp != nil {
						next[i] = cp
					} else {
						next[i] = orig
					}
				}
				clonedByID[id] = next
			}
			p.recordByID = clonedByID
		}
	} else {
		p.records = nil
		p.recordByID = nil
	}
	if len(p.diagnostics) > 0 {
		p.diagnostics = append([]RecordDiagnostic(nil), p.diagnostics...)
	} else {
		p.diagnostics = nil
	}
	if len(p.shapeObservations) > 0 {
		obs := make(map[string]bool, len(p.shapeObservations))
		for k, v := range p.shapeObservations {
			obs[k] = v
		}
		p.shapeObservations = obs
	} else {
		p.shapeObservations = nil
	}
	p.sharedBinding = false
}
