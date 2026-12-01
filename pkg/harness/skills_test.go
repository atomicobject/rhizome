package harness

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeSkills(t *testing.T) {
	got := NormalizeSkills([]Skill{
		{Name: "  rhizome ", Description: " Vault context ", Scope: " project "},
		{Name: "   "},
		{Name: "Action-Items", Description: "First wins", Scope: "project"},
		{Name: "action-items", Description: "Duplicate ignored", Scope: "user"},
		{Name: "babysit-pr", Description: "Watch PR", Scope: "user"},
	})
	require.Equal(t, []Skill{
		{Name: "Action-Items", Description: "First wins", Scope: "project"},
		{Name: "babysit-pr", Description: "Watch PR", Scope: "user"},
		{Name: "rhizome", Description: "Vault context", Scope: "project"},
	}, got)
}
