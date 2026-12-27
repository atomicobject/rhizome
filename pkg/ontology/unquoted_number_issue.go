package ontology

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"gopkg.in/yaml.v3"
)

// IssueCodeUnquotedNumber reports a text or ID field whose unquoted frontmatter
// value YAML reads as a number with another spelling: 1.10 becomes 1.1.
const IssueCodeUnquotedNumber = "unquoted_number"

// unquotedNumberIssues belong to the note and not to the field's assessment,
// because GraphQL returns no value for a field that has issues of its own.
func unquotedNumberIssues(doc *noteDoc, noteType *ontoschema.NoteType, assessment *NoteAssessment) []ValidationIssue {
	var issues []ValidationIssue
	var root *yaml.Node
	firstLine := 0
	for _, assessed := range assessment.Fields {
		field := noteType.ByName[assessed.Name]
		if !readsFrontmatterText(field) || !slices.ContainsFunc(assessed.Values, isNumber) {
			continue
		}
		if root == nil {
			start, end, _, ok := markdownsyntax.FrontmatterSpan(doc.Content)
			var document yaml.Node
			if !ok || yaml.Unmarshal([]byte(doc.Content[start:end]), &document) != nil || len(document.Content) == 0 {
				return nil
			}
			root, firstLine = document.Content[0], strings.Count(doc.Content[:start], "\n")
		}
		var readings, quoted []string
		line := 0
		for _, node := range fieldYAMLScalars(root, field) {
			// A style means quotes or an explicit tag, so the author chose the type.
			if tag := node.ShortTag(); node.Style != 0 || (tag != "!!int" && tag != "!!float") {
				continue
			}
			var number any
			if node.Decode(&number) != nil {
				continue
			}
			texts := FieldTextValues(field, number)
			if len(texts) != 1 || texts[0] == node.Value || !slices.Contains(assessed.Values, texts[0]) {
				continue
			}
			if line == 0 {
				line = firstLine + node.Line
			}
			readings = append(readings, fmt.Sprintf("%s as the number %s", node.Value, texts[0]))
			quoted = append(quoted, strconv.Quote(node.Value))
		}
		if len(readings) == 0 {
			continue
		}
		// One issue per field: issue keys do not tell the values of a list apart.
		issues = append(issues, withTypeFieldVariant(ValidationIssue{
			Code:      IssueCodeUnquotedNumber,
			NotePath:  doc.Path,
			TypeName:  noteType.Name,
			FieldName: field.Name,
			Line:      line,
			FixTarget: doc.Path,
			Message: fmt.Sprintf("field %s reads %s; keep the text as written with quotes: %s",
				field.Name, strings.Join(readings, ", "), strings.Join(quoted, ", ")),
		}))
	}
	return issues
}

func readsFrontmatterText(field *ontoschema.Field) bool {
	if field == nil || field.Kind != ontoschema.FieldKindScalar || field.SourceKind == ontoschema.FieldSourceInline {
		return false
	}
	kind := ontoschema.ScalarKindForType(field.TypeName)
	return kind == ontoschema.ScalarKindString || kind == ontoschema.ScalarKindID
}

func isNumber(text string) bool {
	_, err := strconv.ParseFloat(text, 64)
	return err == nil
}

// fieldYAMLScalars returns the scalars of the first property field reads. It
// does not look inside a YAML merge, so a merged number goes unreported.
func fieldYAMLScalars(root *yaml.Node, field *ontoschema.Field) []*yaml.Node {
	paths := [][]string{strings.Split(field.SourcePath, ".")}
	if field.SourcePath == "" {
		paths = nil
		for _, name := range ontoschema.FieldSourceNames(field) {
			paths = append(paths, []string{name})
		}
	}
	for _, path := range paths {
		node := root
		for _, key := range path {
			node = yamlEntry(node, key)
		}
		if node == nil || node.ShortTag() == "!!null" {
			continue
		}
		if node.Kind != yaml.SequenceNode {
			return []*yaml.Node{node}
		}
		items := make([]*yaml.Node, 0, len(node.Content))
		for _, item := range node.Content {
			items = append(items, followYAMLAlias(item))
		}
		return items
	}
	return nil
}

// yamlEntry returns the value that field reads take for key.
func yamlEntry(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	entries := make(map[string]*yaml.Node, len(mapping.Content)/2)
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		name := followYAMLAlias(mapping.Content[i]).Value
		entries[strings.TrimSpace(name)] = followYAMLAlias(mapping.Content[i+1])
	}
	value, _ := lookupProperty(entries, key)
	return value
}

func followYAMLAlias(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		return node.Alias
	}
	return node
}
