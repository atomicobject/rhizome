package ontology

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"gopkg.in/yaml.v3"
)

// KeepsWrittenNumber reports whether field shows value, a decoded frontmatter
// value, as the note writes it. YAML reads an unquoted 1.10 as the number 1.1,
// so text would lose its last zeros. YAML reads 008 and very long integers the
// same way. Every other field reads the number, and so
// does aliases, whose values the metadata index owns.
func KeepsWrittenNumber(field *ontoschema.Field, value any) bool {
	if field == nil || field.Kind != ontoschema.FieldKindScalar ||
		(field.SourceKind != ontoschema.FieldSourceFrontmatter && field.SourceKind != "") ||
		slices.ContainsFunc(append(ontoschema.FieldSourceNames(field), field.SourcePath), func(name string) bool { return strings.EqualFold(name, "aliases") }) {
		return false
	}
	kind := ontoschema.ScalarKindForType(field.TypeName)
	return (kind == ontoschema.ScalarKindString || kind == ontoschema.ScalarKindID) && hasDecimal(value)
}

// hasDecimal includes json.Number, which a stored mapping holds for any number.
func hasDecimal(value any) bool {
	switch value := value.(type) {
	case float64, json.Number:
		return true
	case []any:
		return slices.ContainsFunc(value, hasDecimal)
	}
	return false
}

// SameNumber reports whether two texts are spellings of one number.
func SameNumber(a, b string) bool {
	left, leftErr := strconv.ParseFloat(a, 64)
	right, rightErr := strconv.ParseFloat(b, 64)
	return leftErr == nil && rightErr == nil && left == right
}

// writtenNumbers returns value, which doc's frontmatter holds at path, with
// each decimal as the note's YAML spells it when field shows it that way.
func writtenNumbers(doc *noteDoc, field *ontoschema.Field, path []string, value any) any {
	if !KeepsWrittenNumber(field, value) {
		return value
	}
	raw, _, ok := markdownsyntax.Frontmatter(doc.Content)
	if !ok {
		return value
	}
	var document yaml.Node
	if yaml.Unmarshal([]byte(raw), &document) != nil || len(document.Content) != 1 {
		return value
	}
	node := document.Content[0]
	var decoded any = doc.Frontmatter
	for _, name := range path {
		values, _ := decoded.(map[string]any)
		key, found := propertyKey(values, name)
		if !found {
			return value
		}
		if node = yamlValue(node, key); node == nil {
			return value
		}
		decoded = values[key]
	}
	return withYAMLNumbers(value, node)
}

func withYAMLNumbers(value any, node *yaml.Node) any {
	node = resolveYAMLAlias(node)
	switch value := value.(type) {
	case float64:
		if number, err := strconv.ParseFloat(node.Value, 64); node.Kind == yaml.ScalarNode && err == nil && number == value {
			return node.Value
		}
	case []any:
		if node.Kind == yaml.SequenceNode && len(node.Content) == len(value) {
			out := make([]any, len(value))
			for i, item := range value {
				out[i] = withYAMLNumbers(item, node.Content[i])
			}
			return out
		}
	}
	return value
}

// yamlValue finds key in mapping, or in what it merges. The mapping's own keys
// win over merged ones, and an earlier merge wins over a later one.
func yamlValue(mapping *yaml.Node, key string) *yaml.Node {
	mapping = resolveYAMLAlias(mapping)
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	var merged []*yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		name, value := resolveYAMLAlias(mapping.Content[i]), mapping.Content[i+1]
		if name.Tag == "!!merge" {
			if value = resolveYAMLAlias(value); value.Kind == yaml.SequenceNode {
				merged = append(merged, value.Content...)
			} else {
				merged = append(merged, value)
			}
		} else if name.Value == key {
			return value
		}
	}
	for _, source := range merged {
		if value := yamlValue(source, key); value != nil {
			return value
		}
	}
	return nil
}

func resolveYAMLAlias(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode && node.Alias != nil {
		return node.Alias
	}
	return node
}
