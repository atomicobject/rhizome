package bootstrap

import (
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
)

func classifyInternalChange(rel string) internalChangeEffect {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	switch {
	case rel == ".rhizome/config.yml":
		return internalChangeEffect{reloadVaultDef: true, refreshMeta: true, refreshOntology: true, invalidateCapabilities: true}
	case rel == ".rhizome/ignore", rel == ".obsidianignore":
		return internalChangeEffect{refreshMeta: true, refreshOntology: true}
	case assetroots.IsAssetRootOrAncestor(rel, assetroots.Ontology):
		return internalChangeEffect{refreshOntology: true, invalidateCapabilities: true}
	case assetroots.IsAssetPath(rel, assetroots.Ontology) && filepath.Ext(rel) == ".graphql":
		return internalChangeEffect{refreshOntology: true, invalidateCapabilities: true}
	case assetroots.IsAssetRootOrAncestor(rel, assetroots.Recipes):
		return internalChangeEffect{invalidateQueryRecipes: true, invalidateCapabilities: true}
	case assetroots.IsAssetPath(rel, assetroots.Recipes) && isYAMLPath(rel):
		return internalChangeEffect{invalidateQueryRecipes: true, invalidateCapabilities: true}
	case rel == ".rhizome/workflows.yml":
		return internalChangeEffect{invalidateValidation: true}
	case assetroots.IsAssetPath(rel, assetroots.Tasks) && isYAMLPath(rel):
		return internalChangeEffect{invalidateValidation: true}
	case assetroots.IsAssetPath(rel, assetroots.Actions) && isYAMLPath(rel):
		return internalChangeEffect{invalidateValidation: true}
	default:
		return internalChangeEffect{}
	}
}

func (effect internalChangeEffect) any() bool {
	return effect.reloadVaultDef || effect.refreshMeta || effect.refreshOntology || effect.invalidateQueryRecipes || effect.invalidateCapabilities || effect.invalidateValidation
}

func isYAMLPath(rel string) bool {
	ext := strings.ToLower(filepath.Ext(filepath.ToSlash(rel)))
	return ext == ".yaml" || ext == ".yml"
}

// isWatchedValidationInputPath identifies non-.rhizome paths read by validation
// checks (such as extra query-recipe and skill roots) whose edits must trigger
// validation invalidation even when no note or code index delta results.
func isWatchedValidationInputPath(rel string) bool {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	switch {
	case rel == "docs/query-recipes" || strings.HasPrefix(rel, "docs/query-recipes/"):
		return true
	case rel == "docs/rhizome-md-templates" || strings.HasPrefix(rel, "docs/rhizome-md-templates/"):
		return true
	case rel == ".agents/skills" || strings.HasPrefix(rel, ".agents/skills/"):
		return true
	default:
		return false
	}
}
