package publisher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var gitStateFiles = []string{
	"MERGE_HEAD",
	"REBASE_HEAD",
	"CHERRY_PICK_HEAD",
	"REVERT_HEAD",
	"BISECT_LOG",
	"AUTO_MERGE",
	"SQUASH_MSG",
	"rebase-merge",
	"rebase-apply",
	"index.lock",
}

func (p *Publisher) hasGitAttributes(trackedPaths map[string]headBlobMeta) (bool, error) {
	for rel := range trackedPaths {
		if rel == ".gitattributes" || strings.HasSuffix(rel, "/.gitattributes") {
			return true, nil
		}
	}
	return p.hasInfoAttributes()
}

func (p *Publisher) hasGitAttributesForEntries(entries []TreeEntry) (bool, error) {
	for _, e := range entries {
		if e.Path == ".gitattributes" || strings.HasSuffix(e.Path, "/.gitattributes") {
			return true, nil
		}
	}
	return p.hasInfoAttributes()
}

func (p *Publisher) hasInfoAttributes() (bool, error) {
	infoAttr := filepath.Join(p.tree, ".git", "info", "attributes")
	st, err := os.Lstat(infoAttr)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return false, fmt.Errorf("%w: unsafe .git/info/attributes", ErrUnsafeConfig)
	}
	return st.Size() > 0, nil
}

func (p *Publisher) inspectWorkingTree(ctx context.Context, forceAudit bool) (
	reasons []string,
	changedPaths map[string]struct{},
	headSHA string,
	headFiles map[string]headBlobMeta,
	err error,
) {
	info, err := os.Lstat(p.tree)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, nil, "", nil, fmt.Errorf("%w: working tree is missing or unsafe", ErrUnsafeConfig)
	}
	if err := p.auditTreeConfig(ctx, p.tree, forceAudit); err != nil {
		return nil, nil, "", nil, err
	}

	changedPaths = make(map[string]struct{})
	gitDir := filepath.Join(p.tree, ".git")
	for _, marker := range gitStateFiles {
		if _, statErr := os.Lstat(filepath.Join(gitDir, marker)); statErr == nil {
			reasons = append(reasons, "git_op:"+marker)
		}
	}

	headRaw, err := readFileNoFollow(filepath.Join(gitDir, "HEAD"), 0)
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: working tree .git/HEAD missing or unsafe", ErrUnsafeConfig)
	}
	headText := strings.TrimSpace(string(headRaw))
	expectedSym := "ref: refs/heads/" + p.branch
	if !strings.HasPrefix(headText, "ref: ") {
		reasons = append(reasons, "detached_head")
	} else if headText != expectedSym {
		reasons = append(reasons, "wrong_branch")
	}

	stRes, err := p.runGit(ctx, gitRunOpts{repoDir: p.tree, readOnly: true, check: true},
		"status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all", "--ignored=matching")
	if err != nil {
		return nil, nil, "", nil, err
	}
	stReasons, stPaths, parsedHead, err := parsePorcelainV2(stRes.stdout)
	if err != nil {
		return nil, nil, "", nil, err
	}
	headSHA = parsedHead
	reasons = append(reasons, stReasons...)
	for pathKey := range stPaths {
		changedPaths[pathKey] = struct{}{}
	}

	lsRes, err := p.runGit(ctx, gitRunOpts{repoDir: p.tree, readOnly: true, check: true},
		"ls-files", "-v", "--stage", "-z")
	if err != nil {
		return nil, nil, "", nil, err
	}
	indexEntries, idxReasons, idxChanged := parseIndexEntries(lsRes.stdout)
	reasons = append(reasons, idxReasons...)
	for _, rel := range idxChanged {
		changedPaths[rel] = struct{}{}
	}

	headFiles = make(map[string]headBlobMeta)
	if headSHA != "" {
		headFiles, err = p.getHeadFiles(ctx, headSHA)
		if err != nil {
			return nil, nil, "", nil, err
		}
		stagedDiff := len(indexEntries) != len(headFiles)
		for rel, idx := range indexEntries {
			hf, ok := headFiles[rel]
			if !ok || hf.mode != idx.mode || hf.oid != idx.oid {
				stagedDiff = true
				changedPaths[rel] = struct{}{}
			}
		}
		for rel := range headFiles {
			if _, ok := indexEntries[rel]; !ok {
				stagedDiff = true
				changedPaths[rel] = struct{}{}
			}
		}
		if stagedDiff {
			reasons = append(reasons, "staged")
		}
	} else if len(indexEntries) > 0 {
		reasons = append(reasons, "staged")
		for rel := range indexEntries {
			changedPaths[rel] = struct{}{}
		}
	}

	diskFiles, diskSpecials, diskEmptyDirs, err := walkTreeEntries(p.tree, map[string]struct{}{".git": {}})
	if err != nil {
		return nil, nil, "", nil, err
	}
	if len(diskSpecials) > 0 {
		reasons = append(reasons, "symlink_or_special")
		for rel := range diskSpecials {
			changedPaths[rel] = struct{}{}
		}
	}
	for rel := range diskFiles {
		if _, ok := headFiles[rel]; !ok {
			reasons = append(reasons, "working_tree_extra")
			changedPaths[rel] = struct{}{}
		}
	}
	for rel := range headFiles {
		if _, ok := diskFiles[rel]; !ok {
			reasons = append(reasons, "working_tree_missing")
			changedPaths[rel] = struct{}{}
		}
	}
	if len(diskEmptyDirs) > 0 {
		reasons = append(reasons, "empty_untracked_dir")
		for rel := range diskEmptyDirs {
			changedPaths[rel] = struct{}{}
		}
	}

	byteReasons, byteChanged, err := p.verifyWorkingTreeBytes(ctx, headSHA, headFiles, diskFiles)
	if err != nil {
		return nil, nil, "", nil, err
	}
	reasons = append(reasons, byteReasons...)
	for _, rel := range byteChanged {
		changedPaths[rel] = struct{}{}
	}

	return dedupeStrings(reasons), changedPaths, headSHA, headFiles, nil
}

func (p *Publisher) Observe(ctx context.Context) (Observation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	dirtyReasons, changedSet, headSHA, _, err := p.inspectWorkingTree(ctx, false)
	if err != nil {
		return Observation{}, err
	}
	originHead, err := p.resolveOriginBranchTip(ctx)
	if err != nil {
		return Observation{}, err
	}

	var divReasons []string
	if headSHA != "" {
		if originHead == "" {
			divReasons = append(divReasons, "branch_missing")
		} else if headSHA != originHead {
			isAnc, ancErr := p.Ancestor(ctx, headSHA, originHead)
			if ancErr != nil {
				return Observation{}, ancErr
			}
			if !isAnc {
				localAhead, aheadErr := p.Ancestor(ctx, originHead, headSHA)
				if aheadErr != nil {
					return Observation{}, aheadErr
				}
				if localAhead {
					divReasons = append(divReasons, "local_commits")
				} else {
					divReasons = append(divReasons, "rewritten")
				}
			}
		}
	}

	status := StatusClean
	if len(dirtyReasons) > 0 {
		status = StatusDirty
	} else if len(divReasons) > 0 {
		status = StatusDiverged
	}

	allReasons := dedupeStrings(append(dirtyReasons, divReasons...))
	changed := make([]string, 0, len(changedSet))
	for pathKey := range changedSet {
		changed = append(changed, pathKey)
	}
	sort.Strings(changed)

	obs := Observation{
		Status:       status,
		Head:         headSHA,
		OriginHead:   originHead,
		Reasons:      allReasons,
		ChangedPaths: changed,
		ObservedAt:   time.Now(),
	}
	p.recordObservation(obs)
	return obs, nil
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
