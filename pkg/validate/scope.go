package validate

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/shellquote"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// QuoteScopePath writes a path as an argument of a validate command. "./" keeps
// a name that starts with "-" from being read as a flag.
func QuoteScopePath(path string) string {
	if strings.HasPrefix(path, "-") {
		path = "./" + path
	}
	return shellquote.Quote(path)
}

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
		if strings.TrimSpace(input) == "" {
			return nil, errors.New("a path is empty, such as one from an unset variable; leave it out to cover the whole vault")
		}
		// Reading a path trims it, which could name another folder or the whole vault.
		if strings.TrimSpace(input) != input {
			return nil, missingScopeError(input, vault.Root())
		}
		name := input
		named, exists := openAsTyped(vault.Root(), name)
		if !exists {
			name += ".md"
			named, exists = openAsTyped(vault.Root(), name)
		}
		rel, err := vault.RelStrict(name)
		if err != nil {
			return nil, fmt.Errorf("%q is outside the vault at %s", input, vault.Root())
		}
		if !exists {
			return nil, missingScopeError(input, vault.Root())
		}
		found, ok := rel, true
		if rel != "" {
			found, ok = vault.ExistingSpelling(rel)
		}
		// Normalizing drops spaces, final slashes and "x/..", so it can arrive at another path.
		read, err := os.Stat(filepath.Join(vault.Root(), filepath.FromSlash(found.String())))
		if !ok || err != nil || !os.SameFile(named, read) {
			return nil, fmt.Errorf("%q names one file or folder, but Rhizome reads it as another in the vault at %s; name the notes you mean", input, vault.Root())
		}
		if found == "" {
			wholeVault = true
			continue
		}
		scope = append(scope, found.String())
	}
	if wholeVault {
		return nil, nil
	}
	return sortedUnique(scope), nil
}

// openAsTyped finds what the file system opens for input, which may use
// backslashes as separators.
func openAsTyped(root, input string) (os.FileInfo, bool) {
	full := paths.ResolveAgainst(root, input)
	if _, err := os.Lstat(full); err != nil {
		full = paths.ResolveAgainst(root, strings.ReplaceAll(input, `\`, "/"))
	}
	// Windows drops "x\.." without looking for x, so check each folder on the way.
	for i := len(filepath.VolumeName(full)) + 1; i < len(full); i++ {
		if !os.IsPathSeparator(full[i]) {
			continue
		}
		if folder, err := os.Stat(full[:i]); err != nil || !folder.IsDir() {
			return nil, false
		}
	}
	info, err := os.Stat(full)
	return info, err == nil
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
	readsNotes := func(check string) bool {
		registration, ok := lookupCheck(check)
		return ok && registration.Needs.Sources
	}
	if !slices.ContainsFunc(checks, readsNotes) {
		return nil
	}
	// Another check may still read a code folder or Rhizome's own files, but not an ignored note.
	onlyNotes := !slices.ContainsFunc(checks, func(check string) bool { return !readsNotes(check) })
	for _, scope := range r.scopePaths {
		isNote := slices.Contains(obsidian.DefaultNoteExtensions, strings.ToLower(path.Ext(scope))) && !strings.HasPrefix(scope, ".rhizome/")
		if !onlyNotes && !isNote {
			continue
		}
		single := RunContext{scopePaths: []string{scope}}
		if !slices.ContainsFunc(r.sourceSnapshot.paths, func(notePath string) bool { return single.inScope(notePath) }) {
			return fmt.Errorf("%q holds no note that Rhizome reads, so it cannot be validated; check the file type, .rhizome/ignore and the include settings", scope)
		}
	}
	return nil
}

// actionPaths lists every note a repair can write.
func actionPaths(action FixAction) []string {
	written := slices.Clone(action.AffectedPaths)
	for _, edit := range action.Edits {
		written = append(written, edit.NotePath, edit.SourcePath)
	}
	return slices.DeleteFunc(sortedUnique(written), func(path string) bool { return path == "" })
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

	rewritesIdentifier := map[string]bool{}
	if result.identifierRepair != nil {
		for _, binding := range result.identifierRepair.Bindings {
			rewritesIdentifier[binding.Action.ID] = true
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
		if rewritesIdentifier[action.ID] {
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

// scopeRepairs leaves a repair that can write a note the run was not asked about
// to an agent. It must run after the last step that adds repairs to a check.
func (r RunContext) scopeRepairs(fixes []FixAction) {
	for i := range fixes {
		action := &fixes[i]
		others := slices.DeleteFunc(actionPaths(*action), func(path string) bool { return r.inScope(path) })
		if len(others) == 0 || action.Safety == FixSafetyAgent {
			continue
		}
		action.Safety = FixSafetyAgent
		action.Question = ""
		action.Summary = fmt.Sprintf("this repair can also change %s; name that too, or run it without a path", strings.Join(others, ", "))
	}
}
