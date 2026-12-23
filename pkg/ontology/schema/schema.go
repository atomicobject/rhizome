package schema

import (
	"fmt"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
)

const (
	ontologyDirName            = ".rhizome/ontology"
	typeFieldName              = "type"
	companionDocsDirectiveName = "companionDocs"
)

var (
	ErrNoOntologyFiles = fmt.Errorf("no ontology files found")
)

// OntologyDir returns the flat committed SDL directory inside a vault/repo
// root. Module ontology folders are found through assetroots.
func OntologyDir(vaultPath string) string {
	return filepath.Join(vaultPath, ontologyDirName)
}

// TypeFieldName returns the frontmatter field used to declare a note's type.
func TypeFieldName() string {
	return typeFieldName
}

type authoredSchemaFile struct {
	path string // absolute
	rel  string // repository-relative, forward slashes
	data []byte
}

// readAuthoredSchemaFiles reads the top-level *.graphql files of every
// ontology root: the flat folder, then each module's ontology folder. Each
// file is named by its repository-relative path so two modules may each ship
// a file with the same name.
func readAuthoredSchemaFiles(vaultPath string) ([]authoredSchemaFile, error) {
	roots, err := assetroots.Roots(vaultPath, assetroots.Ontology)
	if err != nil {
		return nil, err
	}
	var files []authoredSchemaFile
	for _, root := range roots {
		dir := root.Abs(vaultPath)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".graphql" {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			rel := root.Rel + "/" + entry.Name()
			files = append(files, authoredSchemaFile{path: path, rel: rel, data: data})
		}
	}
	if len(files) == 0 {
		return nil, ErrNoOntologyFiles
	}
	return files, nil
}

func compileSchema(vaultPath string, authoredFiles []authoredSchemaFile, pathCase paths.CasePolicy) (*Schema, error) {
	dir := OntologyDir(vaultPath)
	files := make([]string, 0, len(authoredFiles))

	authoredSources := make([]schemaSourceInput, 0, len(authoredFiles))
	noteInterfaceDefined := false
	noteInterfaceExtended := false

	for _, file := range authoredFiles {
		files = append(files, file.path)
		raw := string(file.data)
		rel := file.rel
		// IMPORTANT: inject generated Section fields after hashing authored bytes.
		// Compiler/prelude changes should not dirty every vault snapshot when the
		// repo's SDL did not change.
		input := injectSectionPreludeFields(raw)
		noteDecl, detectErr := detectAuthoredNoteDeclarations(rel, input)
		if detectErr != nil {
			return nil, detectErr
		}
		if noteDecl.concrete {
			return nil, compileError(nil, "reserved_note_type", "Note", "", "`type Note` is reserved; declare shared general fields with `interface Note` and use a separate concrete @node(default: true) type for fallback notes")
		}
		if noteDecl.interfaceDefined {
			noteInterfaceDefined = true
		}
		if noteDecl.interfaceExtended {
			noteInterfaceExtended = true
		}
		authoredSources = append(authoredSources, schemaSourceInput{name: rel, input: input})
	}

	noteExtensionInput := ""
	if noteInterfaceDefined || noteInterfaceExtended {
		var extensionErr error
		noteExtensionInput, extensionErr = noteInterfaceImplementerExtensions(authoredSources)
		if extensionErr != nil {
			return nil, extensionErr
		}
	}

	sources := make([]*ast.Source, 0, len(files)+1)
	sources = append(sources, &ast.Source{
		Name:    "rhizome-ontology-prelude.graphql",
		BuiltIn: true,
		Input:   ontologyPreludeInput(!noteInterfaceDefined),
	})
	for _, source := range authoredSources {
		sources = append(sources, &ast.Source{Name: source.name, Input: source.input})
	}
	if noteExtensionInput != "" {
		sources = append(sources, &ast.Source{Name: "rhizome-note-interface-extensions.graphql", BuiltIn: true, Input: noteExtensionInput})
	}

	if err := validateAdmissionLocations(sources); err != nil {
		return nil, err
	}
	doc, err := gqlparser.LoadSchema(sources...)
	if err != nil {
		return nil, err
	}

	schema := &Schema{
		Hash:                  materializationHash(authoredFiles, pathCase),
		SourceHash:            sourceHash(authoredFiles, pathCase),
		Dir:                   dir,
		Files:                 files,
		EnumTypes:             make(map[string]*EnumType),
		Types:                 make(map[string]*NoteType),
		Interfaces:            make(map[string]*InterfaceType),
		Scalars:               defaultScalarSet(),
		NoteInterfaceAuthored: noteInterfaceDefined || noteInterfaceExtended,
		PathCase:              pathCase,
	}

	names := make([]string, 0, len(doc.Types))
	for name := range doc.Types {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		def := doc.Types[name]
		switch {
		case def == nil, def.BuiltIn:
			continue
		case name == "Query" || name == "Mutation" || name == "Subscription":
			return nil, compileError(def.Position, "root_operation", name, "", "root operation types are not supported in ontology files")
		case def.Kind == ast.Union || def.Kind == ast.InputObject:
			return nil, compileError(def.Position, "unsupported_definition", name, "", "unsupported GraphQL definition kind %s", def.Kind)
		case def.Kind == ast.Scalar:
			if name != "Date" && name != "DateTime" && name != "URL" {
				return nil, compileError(def.Position, "unsupported_scalar", name, "", "unsupported scalar %q", name)
			}
			schema.Scalars[name] = struct{}{}
		case def.Kind == ast.Enum:
			EnumTypeForName := &EnumType{
				Name:        name,
				Description: strings.TrimSpace(def.Description),
				Guidance:    guidanceFromDescriptionAndDirective(def.Description, def.Directives.ForName("guidance")),
				Values:      make([]*EnumValue, 0, len(def.EnumValues)),
				ByName:      make(map[string]*EnumValue, len(def.EnumValues)),
			}
			for _, value := range def.EnumValues {
				enumValue := &EnumValue{
					Name:        value.Name,
					Description: strings.TrimSpace(value.Description),
					Guidance:    guidanceFromDescriptionAndDirective(value.Description, value.Directives.ForName("guidance")),
				}
				enumValue.Policy = policyHintFromDirective(value.Directives.ForName("policy"))
				viewDirective := value.Directives.ForName("view")
				enumValue.View, err = enumValueViewFromDirective(viewDirective)
				if err != nil {
					return nil, withCompileContext(err, viewDirective.Position, name, value.Name)
				}
				EnumTypeForName.Values = append(EnumTypeForName.Values, enumValue)
				EnumTypeForName.ByName[enumValue.Name] = enumValue
			}
			if missing := EnumTypeForName.valuesMissingStage(); len(missing) > 0 {
				return nil, compileError(def.Position, "incomplete_enum_stages", name, "", "enum %s declares @view(stage:) on some values but not on %s; declare a stage on every value or none", name, strings.Join(missing, ", "))
			}
			schema.EnumTypes[name] = EnumTypeForName
		}
	}

	for _, name := range names {
		def := doc.Types[name]
		switch {
		case def == nil:
			continue
		case def.BuiltIn && !(name == "Note" && noteInterfaceExtended):
			continue
		case name == "Query" || name == "Mutation" || name == "Subscription":
			return nil, compileError(def.Position, "root_operation", name, "", "root operation types are not supported in ontology files")
		case def.Kind == ast.Union || def.Kind == ast.InputObject:
			return nil, compileError(def.Position, "unsupported_definition", name, "", "unsupported GraphQL definition kind %s", def.Kind)
		case def.Kind == ast.Scalar || def.Kind == ast.Enum:
			continue
		case def.Kind == ast.Interface:
			iface, compileErr := compileInterfaceType(def, doc, schema)
			if compileErr != nil {
				return nil, compileErr
			}
			if name == "Note" && !schema.NoteInterfaceAuthored {
				continue
			}
			schema.Interfaces[iface.Name] = iface
		case def.Kind == ast.Object:
			if name == "Note" {
				return nil, compileError(def.Position, "reserved_note_type", name, "", "`type Note` is reserved; declare shared general fields with `interface Note` and use a separate concrete @node(default: true) type for fallback notes")
			}
			noteType, compileErr := compileNoteType(def, doc, schema)
			if compileErr != nil {
				return nil, compileErr
			}
			if noteType.Default {
				if schema.DefaultNoteType != "" {
					return nil, compileError(def.Position, "multiple_default_types", name, "", "only one @node(default: true) note type is allowed; %s and %s both declare default", schema.DefaultNoteType, noteType.Name)
				}
				schema.DefaultNoteType = noteType.Name
			}
			schema.Types[noteType.Name] = noteType
		default:
			return nil, compileError(def.Position, "unsupported_definition", name, "", "unsupported GraphQL definition kind %s", def.Kind)
		}
	}

	for _, name := range names {
		noteType := schema.Types[name]
		if noteType == nil {
			continue
		}
		for _, alias := range noteType.DeclaredTypes {
			for _, other := range names {
				if other != name && schema.Types[other] != nil && strings.EqualFold(alias, other) {
					return nil, compileError(doc.Types[name].Position, "declared_type_alias_conflict", name, "", "@node(declaredTypes:) on %s lists %q, which is the name of type %s", name, alias, other)
				}
			}
		}
	}
	if err := validateRecordBindings(schema); err != nil {
		return nil, err
	}
	injectNoteInterfaceFields(schema)
	if err := applyInheritedFieldDisplay(schema); err != nil {
		return nil, err
	}
	if err := validateIdentifierNamespaces(schema); err != nil {
		return nil, err
	}

	for _, noteType := range schema.Types {
		if noteType == nil || EffectiveTypeRole(noteType) != TypeRoleNote {
			continue
		}
		for _, field := range noteType.Fields {
			if field.Kind == FieldKindReverse {
				sources := interfaceImplementersOrConcrete(schema, field.TypeName)
				if len(sources) == 0 {
					return nil, compileError(field.position, "reverse_source_empty", noteType.Name, field.Name, "ontology type %s.%s reverse source type %s has no concrete note types", noteType.Name, field.Name, field.TypeName)
				}
				for _, source := range sources {
					// A plain Section has no authored @link source. Embedded nodes do,
					// and must retain their NodeRef identity in reverse reads.
					if role := EffectiveTypeRole(source); role != TypeRoleNote && role != TypeRoleEmbeddedNode {
						return nil, compileError(field.position, "reverse_source_role", noteType.Name, field.Name, "reverse field %s.%s source %s must be a file-backed note or embedded node", noteType.Name, field.Name, source.Name)
					}
					linked := source.ByName[field.ReverseField]
					if linked == nil || linked.Kind != FieldKindLink || !TypeMatchesOrImplements(schema, noteType.Name, linked.TypeName) {
						return nil, compileError(field.position, "reverse_source_link", noteType.Name, field.Name, "ontology type %s.%s reverse field %q requires %s.%s to be an authored @link targeting %s", noteType.Name, field.Name, field.ReverseField, source.Name, field.ReverseField, noteType.Name)
					}
				}
				continue
			}
			if field.Kind != FieldKindLink || field.Inverse == "" || field.TypeName == "Note" {
				continue
			}
			targetTypes := interfaceImplementersOrConcrete(schema, field.TypeName)
			if len(targetTypes) == 0 {
				return nil, compileError(field.position, "link_target_empty", noteType.Name, field.Name, "ontology type %s.%s references unknown target type %s", noteType.Name, field.Name, field.TypeName)
			}
			for _, targetType := range targetTypes {
				inverseField := targetType.ByName[field.Inverse]
				if inverseField == nil {
					return nil, compileError(field.position, "inverse_field_missing", noteType.Name, field.Name, "ontology type %s.%s inverse %q not found on target type %s", noteType.Name, field.Name, field.Inverse, targetType.Name)
				}
				if inverseField.Kind != FieldKindLink {
					return nil, compileError(field.position, "inverse_field_kind", noteType.Name, field.Name, "ontology type %s.%s inverse %q on target type %s must point to a @link field", noteType.Name, field.Name, field.Inverse, targetType.Name)
				}
				if !TypeMatchesOrImplements(schema, noteType.Name, inverseField.TypeName) {
					return nil, compileError(field.position, "inverse_field_target", noteType.Name, field.Name, "ontology type %s.%s inverse %q on target type %s must target %s, got %s", noteType.Name, field.Name, field.Inverse, targetType.Name, noteType.Name, inverseField.TypeName)
				}
			}
		}
	}
	// Compile-time validation does cross-type checks once so query, index, and
	// semantic-indexing paths can assume a coherent runtime Schema.
	for _, iface := range schema.Interfaces {
		if err := validateImplements(schema, iface.Name, iface.Role, iface.Fields, iface.Implements); err != nil {
			return nil, err
		}
	}
	for _, noteType := range schema.Types {
		if err := validateImplements(schema, noteType.Name, noteType.Role, noteType.Fields, noteType.Implements); err != nil {
			return nil, err
		}
	}

	return schema, nil
}

func (s *Schema) MatchDoc(typeName string, doc *Subject) bool {
	noteType := s.Types[typeName]
	if noteType == nil || EffectiveTypeRole(noteType) != TypeRoleNote || doc == nil {
		return false
	}
	if !noteType.Admits(doc) {
		return false
	}
	for _, matcher := range noteType.Matchers {
		if matcher.Matches(doc) {
			return true
		}
	}
	return false
}

// TypesDeclaredAs lists, sorted, the types whose @node(declaredTypes:) accepts
// the authored type name, ignoring case.
func (s *Schema) TypesDeclaredAs(authored string) []string {
	var out []string
	for name, noteType := range s.Types {
		if noteType != nil && slices.ContainsFunc(noteType.DeclaredTypes, func(alias string) bool {
			return strings.EqualFold(alias, authored)
		}) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func intArg(v any, fallback int) int {
	if n, ok := coerceInt(v); ok {
		return n
	}
	return fallback
}

func unwrapType(t *ast.Type) (list bool, required bool, name string) {
	if t == nil {
		return false, false, ""
	}
	required = t.NonNull
	if t.NamedType != "" {
		return false, required, t.NamedType
	}
	if t.Elem == nil {
		return false, required, ""
	}
	return true, required, t.Elem.Name()
}

func defaultScalarSet() map[string]struct{} {
	return map[string]struct{}{
		"String":   {},
		"Int":      {},
		"Float":    {},
		"Boolean":  {},
		"ID":       {},
		"Date":     {},
		"DateTime": {},
		"URL":      {},
	}
}

func stringArg(v any, fallback string) string {
	s, ok := v.(string)
	if !ok {
		return fallback
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	return s
}

func boolArg(v any, fallback bool) bool {
	b, ok := v.(bool)
	if !ok {
		return fallback
	}
	return b
}

func optionalIntArg(args map[string]any, key string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	raw, ok := args[key]
	if !ok || raw == nil {
		return 0, false
	}
	value, ok := coerceInt(raw)
	return value, ok
}

func stringListArg(v any) ([]string, error) {
	out, err := verbatimListArg(v)
	for i := range out {
		out[i] = filepath.ToSlash(out[i])
	}
	return out, err
}

// verbatimListArg trims entries and drops empty ones, leaving separators as authored.
func verbatimListArg(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, compileError(nil, "invalid_string_list", "", "", "expected list, got %T", v)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, compileError(nil, "invalid_string_list_entry", "", "", "expected string entry, got %T", item)
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func EnumTypeForName(schema *Schema, typeName string) *EnumType {
	if schema == nil {
		return nil
	}
	return schema.EnumTypes[typeName]
}

func EnumValuesSet(schema *Schema, typeName string) map[string]struct{} {
	if schema == nil {
		return nil
	}
	EnumTypeForName := EnumTypeForName(schema, typeName)
	if EnumTypeForName == nil {
		return nil
	}
	values := make(map[string]struct{}, len(EnumTypeForName.Values))
	for _, value := range EnumTypeForName.Values {
		if value == nil {
			continue
		}
		values[value.Name] = struct{}{}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}
