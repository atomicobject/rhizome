package init

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// removalWaitsOn returns the change for the file a removal of rel requires
// when this run would leave that file at another version, such as an edited
// skill router that still links rel or an edited retired SKILL.md that was
// kept; applyRemovals skips such removals. It returns nil when the removal can
// go ahead.
func (p *preparedFiles) removalWaitsOn(rel string, byKey map[string]*change) *change {
	for _, removal := range p.plan.removals {
		if removal.rel != rel {
			continue
		}
		if removal.requiresRemoval != "" {
			if dep := byKey[removal.requiresRemoval]; dep == nil {
				if _, err := os.Stat(filepath.Join(p.root, filepath.FromSlash(removal.requiresRemoval))); err == nil {
					return &change{key: removal.requiresRemoval, rel: removal.requiresRemoval}
				}
			} else if !dep.take {
				return dep
			}
		}
		if removal.requires == "" {
			continue
		}
		router := byKey[removal.requires]
		if router != nil && router.take {
			return nil
		}
		for _, file := range p.plan.files {
			if file.rel == removal.requires && fileMatches(p.root, file.rel, file.content) {
				return nil
			}
		}
		if router == nil {
			router = &change{key: removal.requires, rel: removal.requires}
		}
		return router
	}
	return nil
}

// ownsAfterApply reports whether the record will own a file under dir once
// the run applies, or whether a retired skill's SKILL.md in dir is being
// removed so its legacy markers should be cleaned up.
func (p *preparedFiles) ownsAfterApply(dir string, byKey map[string]*change) bool {
	if p.record.ownsUnder(dir) {
		return true
	}
	for _, c := range p.changes {
		if !c.removal && strings.HasPrefix(c.key, dir+"/") && (c.take || c.state == stateCurrent) {
			return true
		}
		if c.removal && c.key == dir+"/SKILL.md" && c.take && p.removalWaitsOn(c.rel, byKey) == nil {
			return true
		}
	}
	return false
}

func applyRemovals(projectRoot string, plan *filePlan, byKey map[string]*change, record *generatedFiles, report *syncReport) error {
	desired := map[string][]byte{}
	for _, file := range plan.files {
		desired[file.rel] = file.content
	}
	pruneDirs := map[string]bool{}
	for _, removal := range plan.removals {
		c := byKey[removal.rel]
		if c == nil || !c.removal {
			continue
		}
		if !c.take {
			if c.asked {
				record.recordDeclined(removal.rel, declinedRemoval)
				report.Declined = append(report.Declined, removal.rel)
			} else if c.state == stateEdited || c.state == stateUnknown {
				report.Kept = append(report.Kept, removal.rel)
			}
			continue
		}
		if removal.requires != "" && !fileMatches(projectRoot, removal.requires, desired[removal.requires]) {
			continue
		}
		if removal.requiresRemoval != "" {
			if dep := byKey[removal.requiresRemoval]; dep == nil || !dep.take {
				continue
			}
		}
		if err := os.Remove(filepath.Join(projectRoot, filepath.FromSlash(removal.rel))); err != nil && !os.IsNotExist(err) {
			return err
		}
		record.forget(removal.rel)
		report.Removed = append(report.Removed, removal.rel)
		if removal.pruneDir != "" {
			pruneDirs[removal.pruneDir] = true
		}
	}
	dirs := make([]string, 0, len(pruneDirs))
	for dir := range pruneDirs {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if err := removeEmptySkillDir(filepath.Join(projectRoot, filepath.FromSlash(dir))); err != nil {
			return err
		}
	}
	return nil
}

func fileMatches(projectRoot, rel string, want []byte) bool {
	got, err := os.ReadFile(filepath.Join(projectRoot, filepath.FromSlash(rel)))
	return err == nil && contentFingerprint(got) == contentFingerprint(want)
}

// removeEmptySkillDir removes a skill folder once only legacy marker files and
// empty subfolders remain.
func removeEmptySkillDir(dir string) error {
	empty := true
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if filepath.Dir(path) == dir {
			for _, legacy := range legacyManagedSkillFiles {
				if d.Name() == legacy {
					return nil
				}
			}
		}
		empty = false
		return filepath.SkipAll
	})
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !empty {
		return nil
	}
	return os.RemoveAll(dir)
}
