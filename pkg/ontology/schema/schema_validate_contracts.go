package schema

func validateImplements(schema *Schema, typeName string, role TypeRole, fields []*Field, implements []string) error {
	if implementsInterface(schema, implements, "Section") && role == TypeRoleNote {
		return compileError(nil, "interface_section_role", typeName, "", "ontology type %s cannot implement Section", typeName)
	}
	if implementsInterface(schema, implements, "Note") {
		switch {
		case role == TypeRoleSection || role == TypeRoleEmbeddedNode:
			return compileError(nil, "interface_note_role", typeName, "", "ontology type %s cannot implement Note; interface Note is reserved for file-backed note types", typeName)
		case role == TypeRoleInterface && implementsInterface(schema, implements, "Section"):
			return compileError(nil, "interface_note_role", typeName, "", "ontology interface %s cannot implement both Note and Section", typeName)
		}
	}
	for _, ifaceName := range implements {
		if ifaceName == "Section" {
			continue
		}
		iface := schema.Interfaces[ifaceName]
		if iface == nil {
			return compileError(nil, "unknown_interface", typeName, "", "ontology type %s implements unknown interface %s", typeName, ifaceName)
		}
		for _, ifaceField := range iface.Fields {
			if err := validateImplementedField(schema, typeName, fields, ifaceField); err != nil {
				return err
			}
		}
	}
	return nil
}

func implementsInterface(schema *Schema, implements []string, target string) bool {
	for _, name := range implements {
		if name == target {
			return true
		}
		if schema != nil {
			if iface := schema.Interfaces[name]; iface != nil && implementsInterface(schema, iface.Implements, target) {
				return true
			}
		}
	}
	return false
}

// validateNodeBuiltinFields rejects section and embedded/RECORD fields whose
// authored GraphQL type cannot satisfy the generated Node interface. File-backed
// note types are exempt because GraphQL resolves Node built-ins ahead of authored
// note fields.
func validateNodeBuiltinFields(noteType *NoteType) error {
	if noteType == nil || (noteType.Role != TypeRoleSection && noteType.Role != TypeRoleEmbeddedNode) {
		return nil
	}
	for _, field := range noteType.Fields {
		if field == nil {
			continue
		}
		switch field.Name {
		case "title", "nodeId", "nodeKind":
			if field.Kind == FieldKindScalar && field.TypeName == "String" && !field.List && field.Required {
				continue
			}
			got := SDLType(field.TypeName, field.List, field.Required)
			if noteType.Record != nil && field.Name == "title" {
				return compileError(field.position, "node_builtin_field_conflict", noteType.Name, field.Name,
					"RECORD type %s field %s has type %s, which cannot satisfy Node.title: String!; use title: String! if always present, omit the field to use @source(title: [...]), or bind @field(path: %q) under another field name",
					noteType.Name, field.Name, got, field.SourcePath)
			}
			return compileError(field.position, "node_builtin_field_conflict", noteType.Name, field.Name,
				"type %s field %s has type %s, which cannot satisfy Node.%s: String!",
				noteType.Name, field.Name, got, field.Name)
		case "path", "resolvedType":
			if field.Kind == FieldKindScalar && field.TypeName == "String" && !field.List {
				continue
			}
			got := SDLType(field.TypeName, field.List, field.Required)
			return compileError(field.position, "node_builtin_field_conflict", noteType.Name, field.Name,
				"type %s field %s has type %s, which cannot satisfy Node.%s: String",
				noteType.Name, field.Name, got, field.Name)
		case "ref", "locator", "workspace":
			if noteType.Record != nil && field.SourcePath != "" {
				return compileError(field.position, "node_builtin_field_conflict", noteType.Name, field.Name,
					"RECORD type %s field %s conflicts with reserved Node.%s runtime field; bind @field(path: %q) under another field name",
					noteType.Name, field.Name, field.Name, field.SourcePath)
			}
			return compileError(field.position, "node_builtin_field_conflict", noteType.Name, field.Name,
				"type %s field %s conflicts with reserved Node.%s runtime field",
				noteType.Name, field.Name, field.Name)
		}
	}
	return nil
}

func validateImplementedField(schema *Schema, typeName string, fields []*Field, expected *Field) error {
	for _, field := range fields {
		if field.Name != expected.Name {
			continue
		}
		if field.TypeName != expected.TypeName && !TypeMatchesOrImplements(schema, field.TypeName, expected.TypeName) {
			return compileError(field.position, "interface_field_target", typeName, field.Name, "ontology type %s field %s must target %s to satisfy interface, got %s", typeName, field.Name, expected.TypeName, field.TypeName)
		}
		if field.List != expected.List {
			return compileError(field.position, "interface_field_list", typeName, field.Name, "ontology type %s field %s list shape does not satisfy implemented interface", typeName, field.Name)
		}
		if expected.Required && !field.Required {
			return compileError(field.position, "interface_field_required", typeName, field.Name, "ontology type %s field %s must be required to satisfy implemented interface", typeName, field.Name)
		}
		if field.Kind != expected.Kind {
			return compileError(field.position, "interface_field_kind", typeName, field.Name, "ontology type %s field %s kind %s does not satisfy interface kind %s", typeName, field.Name, field.Kind, expected.Kind)
		}
		return nil
	}
	return compileError(nil, "interface_field_missing", typeName, expected.Name, "ontology type %s is missing interface field %s", typeName, expected.Name)
}
