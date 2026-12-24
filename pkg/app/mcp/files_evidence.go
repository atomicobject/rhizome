package mcp

import (
	"strings"

	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/paths"
)

// Only plain path arguments have a one-to-one correspondence with requested
// sources. Boolean expressions select a set, and a path can also be a folder.
// Use visible results before paging, never a filesystem probe for a missing path.
func filesInputCoverage(inputs []string, parsed []actions.ListInput, visible []string) (map[string]bool, []int) {
	if len(inputs) != len(parsed) {
		return nil, nil
	}
	matched := make(map[string]bool, len(parsed))
	for i, input := range parsed {
		if input.Type != actions.InputTypeFile || input.Value != strings.Trim(inputs[i], `"`) {
			return nil, nil
		}
		if !strings.ContainsAny(input.Value, "*?[") {
			matched[paths.Normalize(input.Value).String()] = false
		}
	}
	if len(matched) == 0 {
		return nil, nil
	}
	for _, file := range visible {
		for p := paths.Normalize(file).String(); p != ""; {
			if _, requested := matched[p]; requested {
				matched[p] = true
			}
			i := strings.LastIndexByte(p, '/')
			if i < 0 {
				break
			}
			p = p[:i]
		}
	}
	var unmatched []int
	for i, input := range parsed {
		if ok, requested := matched[paths.Normalize(input.Value).String()]; requested && !ok {
			unmatched = append(unmatched, i)
		}
	}
	return matched, unmatched
}

// Report each gap once so code-mode outcome diagnostics can retain the
// warning codes even when the script projects away individual rows.
func filesEvidenceWarnings(response FilesResponse) []actions.IndexedContextWarning {
	var warnings []actions.IndexedContextWarning
	if len(response.UnmatchedInputIndexes) > 0 {
		warnings = append(warnings, actions.IndexedContextWarning{
			Code:    "files_unmatched_inputs",
			Message: "Some inputs have no visible match. Check unmatchedInputIndexes before drawing conclusions about absence.",
		})
	}
	for _, file := range response.Files {
		if file.MetadataStatus == "differs_from_live" {
			warnings = append(warnings, actions.IndexedContextWarning{
				Code:    "files_metadata_mismatch",
				Message: "For notes marked differs_from_live, projected tags and frontmatter describe another version of the live content.",
			})
			break
		}
	}
	return warnings
}
