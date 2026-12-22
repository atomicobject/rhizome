package views

import (
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

func groupLabel(field string, value string, display string, cap FieldCapability, overrides map[string]viewconfig.GroupValueSpec) string {
	if override, ok := overrides[groupOverrideKey(field, value)]; ok && strings.TrimSpace(override.Label) != "" {
		return override.Label
	}
	for _, enumValue := range cap.EnumValues {
		if enumValue.Value == value && strings.TrimSpace(enumValue.Label) != "" {
			return enumValue.Label
		}
	}
	if display != "" {
		return display
	}
	if strings.TrimSpace(value) == "" {
		return blankGroupLabel(field, cap)
	}
	return value
}

// blankGroupLabel names the group of records that do not fill field, such as
// "No status".
func blankGroupLabel(field string, cap FieldCapability) string {
	label := firstNonEmpty(cap.Label, labelForField(field))
	if normalizedValueKind(cap.ValueKind) == "bool" {
		return label + " not set"
	}
	return "No " + strings.ToLower(label)
}

func labelForField(field string) string {
	field = strings.TrimPrefix(field, "frontmatter.")
	field = strings.TrimPrefix(field, "inline.")
	return ontoschema.HumanizeFieldName(field)
}
