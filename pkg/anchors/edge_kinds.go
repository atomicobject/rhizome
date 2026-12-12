package codeanchor

import "strings"

// IsCodeRefEdge reports whether the edge connects code references.
func IsCodeRefEdge(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "calls", "type_ref", "member_ref", "imports", "tests":
		return true
	default:
		return false
	}
}
