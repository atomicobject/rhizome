package validate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

// ResolveScope returns the vault paths a caller named, spelled as they are on
// disk. A folder stands for everything in it, and the vault root for no scope.
func ResolveScope(vaultPath string, inputs []string) ([]string, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	vault, err := paths.NewVaultPaths(vaultPath)
	if err != nil {
		return nil, err
	}
	scope := make([]string, 0, len(inputs))
	wholeVault := false
	for _, input := range inputs {
		rel, err := vault.RelStrict(strings.TrimSpace(input))
		if err != nil {
			return nil, fmt.Errorf("%q is outside the vault at %s", input, vault.Root())
		}
		if rel == "" {
			wholeVault = true
			continue
		}
		found, ok := vault.ExistingSpelling(rel)
		if !ok {
			found, ok = vault.ExistingSpelling(rel + ".md")
		}
		if !ok {
			return nil, missingScopeError(input, vault.Root())
		}
		scope = append(scope, found.String())
	}
	if wholeVault {
		return nil, nil
	}
	return sortedUnique(scope), nil
}

func missingScopeError(input, root string) error {
	missing := fmt.Errorf("no note, file or folder %q in the vault at %s", input, root)
	if strings.ContainsAny(input, `/\.`) {
		return missing
	}
	if IsSelector(input) {
		return fmt.Errorf("%w; only one suite or check can run at a time", missing)
	}
	if _, err := ResolveSelection([]string{input}, SuiteConfig{}); err != nil {
		return fmt.Errorf("%w; %w", missing, err)
	}
	return missing
}

// inScope reports whether any of the paths is one the run was asked about.
func (r RunContext) inScope(candidates ...string) bool {
	if len(r.scopePaths) == 0 {
		return true
	}
	return slices.ContainsFunc(candidates, func(candidate string) bool {
		return slices.ContainsFunc(r.scopePaths, func(scope string) bool {
			return candidate == scope || strings.HasPrefix(candidate, scope+"/")
		})
	})
}

func (r RunContext) issueInScope(issue Issue) bool {
	return r.inScope(append([]string{issue.Path, issue.Source, structuredIssueString(issue, "fixTarget")}, issue.AffectedNotePaths...)...)
}

// requireScopedNotes refuses a path no selected check reads, such as an ignored
// note: finding nothing there would look like a clean result.
func (r RunContext) requireScopedNotes(checks []string) error {
	for _, check := range checks {
		if registration, ok := lookupCheck(check); !ok || !registration.Needs.Sources {
			return nil
		}
	}
	for _, scope := range r.scopePaths {
		single := RunContext{scopePaths: []string{scope}}
		if !slices.ContainsFunc(r.sourceSnapshot.paths, func(notePath string) bool { return single.inScope(notePath) }) {
			return fmt.Errorf("%q holds no note that Rhizome reads, so it cannot be validated; check the file type, .rhizome/ignore and the include settings", scope)
		}
	}
	return nil
}

// scopeCheckResult keeps the issues about the paths the run was asked about,
// with their repairs, and counts the rest. Checks still read the whole vault,
// because a note's links and identifiers are judged against the others.
func (r RunContext) scopeCheckResult(name string, result CheckResult) CheckResult {
	if len(r.scopePaths) == 0 {
		return result
	}
	kept := make([]Issue, 0, len(result.Issues))
	keys := map[string]struct{}{}
	for _, issue := range result.Issues {
		if !r.issueInScope(issue) {
			continue
		}
		kept = append(kept, issue)
		// finalizeCheckResult reports an issue that has no key.
		if key, err := StableIssueKey(name, issue); err == nil {
			keys[key] = struct{}{}
		}
	}
	if outside := len(result.Issues) - len(kept); outside > 0 {
		result.IssuesOutsideScope += outside
		result.Issues = kept
		result.Summary = ""
		if len(kept) == 0 {
			result.Summary = "no issues in the selected paths"
		}
		if len(result.Buckets) > 0 {
			result.Buckets = BuildMigrationBuckets(kept)
		}
	}

	reachesOtherNotes := map[string]bool{}
	if result.identifierRepair != nil {
		for _, binding := range result.identifierRepair.Bindings {
			reachesOtherNotes[binding.Action.ID] = true
		}
	}
	fixes := make([]FixAction, 0, len(result.Fixes))
	for _, action := range result.Fixes {
		inScope := r.inScope(action.AffectedPaths...)
		if len(action.IssueKeys) > 0 {
			inScope = slices.ContainsFunc(action.IssueKeys, func(key string) bool { _, ok := keys[key]; return ok })
		}
		if !inScope {
			continue
		}
		if reachesOtherNotes[action.ID] {
			action.Safety = FixSafetyAgent
			action.Question = ""
			action.Summary = "this repair changes every note that uses the identifier; run `rzm validate fix identifiers` without a path to review it"
		}
		fixes = append(fixes, action)
	}
	result.Fixes = fixes
	result.identifierRepair = nil
	result.identifierReconciliation = nil
	return result
}
