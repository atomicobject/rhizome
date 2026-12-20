package codeanchor

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsCodeRefEdge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		kind     string
		expected bool
	}{
		{"calls", true},
		{"type_ref", true},
		{"member_ref", true},
		{"imports", true},
		{"tests", true},
		{"wikilink", false},
		{"coderef", false},
		{"mentions", false},
		{"unknown", false},
		{"CALLS", true},     // case insensitive
		{"  tests  ", true}, // trimmed
	}

	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			assert.Equal(t, tt.expected, IsCodeRefEdge(tt.kind))
		})
	}
}
