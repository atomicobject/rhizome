package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"path"
	"path/filepath"
	"slices"
	"strings"

	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mark3labs/mcp-go/mcp"
)

// NodeLinkTool implements the node_link MCP tool.
func NodeLinkTool(config Config) func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := request.GetArguments()
		ensure, err := parseNodeLinkEnsure(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if ensure == ontology.EnsureLinkTargetApply && !config.ReadWrite {
			encoded, _ := json.Marshal(map[string]string{
				"code":    "apply_requires_read_write",
				"message": "node_link ensure=apply requires MCP read-write mode",
			})
			return mcp.NewToolResultError(string(encoded)), nil
		}
		inputs, err := nodeLinkInputsFromArgs(args)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if len(inputs) == 0 {
			return mcp.NewToolResultError("provide refs or targets"), nil
		}
		reader := resolveNoteReader(config)
		if ensure == ontology.EnsureLinkTargetApply {
			reader = &obsidian.Note{}
		}
		notes, err := reader.GetNotesList(config.VaultDef)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("node_link: %v", err)), nil
		}
		inputs, locators, err := resolveNodeLinkInputs(ctx, config.VaultDef, reader, notes, inputs)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("node_link: %v", err)), nil
		}
		refs := make([]ontology.NodeRef, 0, len(inputs))
		for _, input := range inputs {
			refs = append(refs, input.ref)
		}
		if err := validateNodeLinkRefFormats(refs, config); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		schema, err := ontoschema.LoadSchema(config.VaultPath)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("node_link: %v", err)), nil
		}
		if ensure == ontology.EnsureLinkTargetApply {
			embedded := make([]ontology.NodeRef, 0, len(refs))
			for _, ref := range refs {
				// The writer reindexes every note it is given, so one missing note would
				// fail the batch after the others were edited. Locators reports it instead.
				// The note list omits ignored notes, so ask for the source itself.
				if ref.Kind != ontology.NodeKindEmbedded {
					continue
				}
				if _, err := reader.GetModTime(config.VaultDef, ref.NotePath); err == nil {
					embedded = append(embedded, ref)
				}
			}
			if len(embedded) > 0 {
				if config.ApplyLinkTargets == nil {
					return mcp.NewToolResultError("node_link apply requires an explicit live writer"), nil
				}
				_, err := config.ApplyLinkTargets(ctx, schema.Hash, ontology.LinkTargetRequest{Refs: embedded, Ensure: ensure, Purpose: "node_link"})
				if err != nil {
					return mcp.NewToolResultError(fmt.Sprintf("node_link: %v", err)), nil
				}
			}
		}
		readEnsure := ensure
		if readEnsure == ontology.EnsureLinkTargetApply {
			readEnsure = ontology.EnsureLinkTargetNever
		}
		resolved, err := ontology.NodeLinkService{
			VaultDef:   config.VaultDef,
			NoteReader: reader,
			Schema:     schema,
		}.WithNotePaths(notes).Locators(ctx, ontology.LinkTargetRequest{
			Refs:    refs,
			Ensure:  readEnsure,
			Purpose: "node_link",
		})
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("node_link: %v", err)), nil
		}
		for _, input := range inputs {
			if locator, ok := resolved[ontology.NodeLocatorKey(input.ref)]; ok {
				locators[input.key] = locator
			}
		}
		return respondJSON(map[string]any{
			"ensure":   string(ensure),
			"locators": locators,
		}, "marshal node_link result")
	}
}

func parseNodeLinkEnsure(args map[string]any) (ontology.EnsureLinkTargetMode, error) {
	raw, _ := args["ensure"].(string)
	switch strings.TrimSpace(raw) {
	case "", string(ontology.EnsureLinkTargetNever):
		return ontology.EnsureLinkTargetNever, nil
	case string(ontology.EnsureLinkTargetPlan):
		return ontology.EnsureLinkTargetPlan, nil
	case string(ontology.EnsureLinkTargetApply):
		return ontology.EnsureLinkTargetApply, nil
	default:
		return ontology.EnsureLinkTargetNever, fmt.Errorf("invalid ensure value %q (expected never, plan, or apply)", raw)
	}
}

// nodeLinkInput keeps the locator key a caller asked with beside the ref it
// names. name holds an authored link's note part; canonical refs leave it empty.
type nodeLinkInput struct {
	key  string
	name string
	ref  ontology.NodeRef
}

// resolveNodeLinkInputs points authored names at the note a wikilink would
// open. A name that fits several notes gets an unresolved locator instead, so
// no caller can cite or edit a guess. Unmatched names keep their literal path.
func resolveNodeLinkInputs(ctx context.Context, vaultDef obsidian.VaultDefinition, reader obsidian.NoteReader, notes []string, inputs []nodeLinkInput) ([]nodeLinkInput, map[string]ontology.NodeLocator, error) {
	names := obsidian.BuildNotePathCache(notes)
	var aliases *obsidian.NotePathCache
	resolved := make([]nodeLinkInput, 0, len(inputs))
	ambiguous := map[string]ontology.NodeLocator{}
	for _, input := range inputs {
		if _, exact := names.NotePaths[input.name]; exact || input.name == "" {
			resolved = append(resolved, input)
			continue
		}
		candidates := names.ResolveNoteCandidates(input.name)
		if folder := path.Dir(input.name); folder != "." {
			// A wikilink falls back to the same filename in another folder. A mistyped
			// path must not cite or edit that note.
			candidates = slices.DeleteFunc(candidates, func(candidate obsidian.ResolvedNoteTarget) bool {
				return paths.LinkKey(path.Dir(candidate.Path)) != paths.LinkKey(folder)
			})
		} else if len(candidates) == 0 {
			// Aliases need every note's frontmatter, so only an unmatched name pays for them.
			if aliases == nil {
				var err error
				if aliases, err = actions.NoteLinkCache(ctx, vaultDef, reader, notes); err != nil {
					return nil, nil, err
				}
			}
			candidates = aliases.ResolveNoteCandidates(input.name)
		}
		if len(candidates) > 1 {
			fits := make([]string, 0, len(candidates))
			for _, candidate := range candidates {
				fits = append(fits, candidate.Path)
			}
			ambiguous[input.key] = ontology.NodeLocator{
				Ref:           input.ref,
				Kind:          input.ref.Kind,
				SourceLocator: input.key,
				Status:        ontology.NodeLocatorUnresolved,
				Diagnostics: []ontology.NodeLinkDiagnostic{{
					Code:     "note_ambiguous",
					NotePath: input.ref.NotePath,
					Ref:      input.ref,
					Message:  fmt.Sprintf("%q fits %d notes; use a full path: %s", input.name, len(fits), strings.Join(fits, ", ")),
				}},
			}
			continue
		}
		if len(candidates) == 1 {
			input.ref.NotePath = candidates[0].Path
		}
		resolved = append(resolved, input)
	}
	return resolved, ambiguous, nil
}

func nodeLinkInputsFromArgs(args map[string]any) ([]nodeLinkInput, error) {
	inputs := make([]nodeLinkInput, 0)
	if rawRefs, ok := args["refs"]; ok {
		parsed, err := parseNodeLinkRefValues(rawRefs)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, parsed...)
	}
	if rawTargets, ok := args["targets"]; ok {
		targets, err := stringArrayArgValue(rawTargets, "targets")
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			input, err := nodeLinkInputFromTarget(target)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, input)
		}
	}
	separateNodeLinkKeys(inputs)
	return inputs, nil
}

// separateNodeLinkKeys keeps a bare name from sharing a locator key with a path.
// "Dup" and "Dup.md" can name different notes, so when a batch asks for both,
// the bare name's locator is filed under the name as written.
func separateNodeLinkKeys(inputs []nodeLinkInput) {
	isBare := func(input nodeLinkInput) bool { return input.name != "" && input.name != input.ref.NotePath }
	pathKeys := map[string]bool{}
	for _, input := range inputs {
		if !isBare(input) {
			pathKeys[input.key] = true
		}
	}
	for i, input := range inputs {
		if isBare(input) && pathKeys[input.key] {
			inputs[i].key = input.name + strings.TrimPrefix(input.key, input.ref.NotePath)
		}
	}
}

func parseNodeLinkRefValues(raw any) ([]nodeLinkInput, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("refs must be an array of NodeRef objects or JSON strings")
	}
	inputs := make([]nodeLinkInput, 0, len(items))
	for _, item := range items {
		var ref ontology.NodeRef
		switch v := item.(type) {
		case map[string]any:
			data, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &ref); err != nil {
				return nil, err
			}
		case string:
			input := strings.TrimSpace(v)
			if strings.HasPrefix(input, "{") {
				if err := json.Unmarshal([]byte(input), &ref); err != nil {
					return nil, err
				}
			} else {
				parsed, err := nodeLinkInputFromTarget(input)
				if err != nil {
					return nil, err
				}
				inputs = append(inputs, parsed)
				continue
			}
		default:
			return nil, fmt.Errorf("refs entries must be NodeRef objects or strings")
		}
		if ref.IsZero() {
			return nil, fmt.Errorf("refs entries require notePath")
		}
		inputs = append(inputs, nodeLinkInput{key: ontology.NodeLocatorKey(ref), ref: ref})
	}
	return inputs, nil
}

func stringArrayArgValue(raw any, name string) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array of strings", name)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		value, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s entries must be strings", name)
		}
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out, nil
}

func nodeLinkInputFromTarget(input string) (nodeLinkInput, error) {
	target := unwrapNodeLinkTarget(input)
	if target == "" {
		return nodeLinkInput{}, fmt.Errorf("empty link target")
	}
	notePath, fragment := splitNodeLinkTarget(target)
	if strings.TrimSpace(notePath) == "" {
		return nodeLinkInput{}, fmt.Errorf("target %q is missing a note path", input)
	}
	name, err := paths.CleanNotePath(notePath)
	if err != nil {
		return nodeLinkInput{}, fmt.Errorf("target %q has an invalid note path: %w", input, err)
	}
	// A target without an extension names a Markdown note until it matches another format.
	normalized := name
	if filepath.Ext(name.String()) == "" {
		normalized = paths.EnsureNoteExtension(name.String(), ".md")
	}
	ref := ontology.NodeRef{NotePath: normalized.String(), Kind: ontology.NodeKindNote}
	if fragment != "" {
		ref.Fragment = strings.TrimPrefix(fragment, "#")
		ref.Kind = ontology.NodeKindEmbedded
	}
	return nodeLinkInput{key: ontology.NodeLocatorKey(ref), name: name.String(), ref: ref}, nil
}

func validateNodeLinkRefFormats(refs []ontology.NodeRef, config Config) error {
	runtime, err := config.NoteMetadata.FormatRuntime()
	if err != nil {
		// Older direct callers did not compose note metadata. Preserve their
		// Markdown-compatible behavior; production MCP composition supplies it.
		return nil
	}
	for _, ref := range refs {
		path, err := paths.CleanNotePath(ref.NotePath)
		if err != nil {
			return fmt.Errorf("node_link: invalid note path %q", ref.NotePath)
		}
		provider, ok := runtime.ProviderForPath(paths.RelPath(path))
		if !ok || !runtime.CanProject(provider.Descriptor().ID) {
			return fmt.Errorf("node_link: note format for %q does not support link locators", ref.NotePath)
		}
	}
	return nil
}

func unwrapNodeLinkTarget(input string) string {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "[[") && strings.HasSuffix(input, "]]") {
		input = strings.TrimSuffix(strings.TrimPrefix(input, "[["), "]]")
		if idx := strings.Index(input, "|"); idx >= 0 {
			input = input[:idx]
		}
	}
	return strings.TrimSpace(input)
}

func splitNodeLinkTarget(target string) (string, string) {
	if idx := strings.LastIndex(target, "#"); idx > 0 {
		return strings.TrimSpace(target[:idx]), strings.TrimSpace(target[idx+1:])
	}
	return strings.TrimSpace(target), ""
}
