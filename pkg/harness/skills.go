package harness

import (
	"cmp"
	"context"
	"slices"
	"strings"
)

// Skill is one skill or command a harness session can invoke in a workspace.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope,omitempty"`
}

// SkillLister is a Harness that lists the skills its sessions can invoke in
// dir, as the vendor CLI discovers them. Listing spawns a short-lived CLI
// process, so callers cache the result and keep it off hot paths.
type SkillLister interface {
	ListSkills(ctx context.Context, dir string) ([]Skill, error)
}

// NormalizeSkills trims fields, drops empty names, deduplicates by lower-cased
// name (keeping the first entry), and returns skills sorted alphabetically.
func NormalizeSkills(skills []Skill) []Skill {
	seen := make(map[string]struct{}, len(skills))
	out := make([]Skill, 0, len(skills))
	for _, skill := range skills {
		name := strings.TrimSpace(skill.Name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, Skill{
			Name:        name,
			Description: strings.TrimSpace(skill.Description),
			Scope:       strings.TrimSpace(skill.Scope),
		})
	}
	slices.SortFunc(out, func(a, b Skill) int {
		if order := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}
