package publisher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

func (p *Publisher) Sync(ctx context.Context, commit string) (SyncResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	entries, err := p.preflight(ctx, commit)
	if err != nil {
		return SyncResult{}, err
	}
	unlock, err := p.AcquireWriterLock(ctx, false)
	if err != nil {
		if errors.Is(err, ErrLocked) {
			obs, obsErr := p.Observe(ctx)
			if obsErr != nil {
				return SyncResult{}, obsErr
			}
			return SyncResult{
				Updated: false,
				Status:  obs.Status,
				Head:    obs.Head,
				Target:  commit,
				Reason:  "locked",
			}, nil
		}
		return SyncResult{}, err
	}
	defer func() { _ = unlock() }()
	return p.syncLocked(ctx, commit, entries)
}

func (p *Publisher) syncLocked(ctx context.Context, commit string, entries []TreeEntry) (SyncResult, error) {
	dirtyReasons, _, headSHA, prevHeadFiles, err := p.inspectWorkingTree(ctx, true)
	if err != nil {
		return SyncResult{}, err
	}
	originHead, err := p.resolveOriginBranchTip(ctx)
	if err != nil {
		return SyncResult{}, err
	}

	if len(dirtyReasons) > 0 {
		return SyncResult{
			Updated: false,
			Status:  StatusDirty,
			Head:    headSHA,
			Target:  commit,
			Reason:  dirtyReasons[0],
		}, nil
	}

	if headSHA == commit {
		curStatus := StatusClean
		if originHead == "" {
			curStatus = StatusDiverged
		} else if headSHA != originHead {
			isAnc, ancErr := p.Ancestor(ctx, headSHA, originHead)
			if ancErr != nil {
				return SyncResult{}, ancErr
			}
			if !isAnc {
				curStatus = StatusDiverged
			}
		}
		return SyncResult{
			Updated: false,
			Status:  curStatus,
			Head:    headSHA,
			Target:  commit,
			Reason:  "up_to_date",
		}, nil
	}

	if headSHA != "" {
		isAnc, ancErr := p.Ancestor(ctx, headSHA, commit)
		if ancErr != nil {
			return SyncResult{}, ancErr
		}
		if !isAnc {
			reason := "rewritten"
			if localAhead, aheadErr := p.Ancestor(ctx, commit, headSHA); aheadErr == nil && localAhead {
				reason = "local_commits"
			}
			return SyncResult{
				Updated: false,
				Status:  StatusDiverged,
				Head:    headSHA,
				Target:  commit,
				Reason:  reason,
			}, nil
		}
	}

	prevBaselineInfo, err := p.loadCleanBaseline()
	if err != nil {
		return SyncResult{}, err
	}
	var prevBaseline map[string]string
	if prevBaselineInfo != nil &&
		((prevBaselineInfo.Head == nil && headSHA == "") || (prevBaselineInfo.Head != nil && *prevBaselineInfo.Head == headSHA)) {
		prevBaseline = prevBaselineInfo.Files
	}
	if headSHA != "" && len(prevBaseline) == 0 && len(prevHeadFiles) > 0 {
		prevOIDs := make(map[string]int64, len(prevHeadFiles))
		for _, meta := range prevHeadFiles {
			prevOIDs[meta.oid] = meta.size
		}
		prevBlobs, blobErr := p.readBlobs(ctx, prevOIDs, "", p.tree)
		if blobErr != nil {
			return SyncResult{}, blobErr
		}
		prevBaseline = make(map[string]string, len(prevHeadFiles))
		for rel, meta := range prevHeadFiles {
			sum := sha256.Sum256(prevBlobs[meta.oid])
			prevBaseline[rel] = hex.EncodeToString(sum[:])
		}
	}

	if _, err := p.runGit(ctx, gitRunOpts{repoDir: p.tree, check: true},
		"fetch", "--no-tags", "--no-recurse-submodules", "origin", commit); err != nil {
		return SyncResult{}, err
	}

	preDirty, _, preHead, _, err := p.inspectWorkingTree(ctx, false)
	if err != nil {
		return SyncResult{}, err
	}
	if len(preDirty) > 0 || preHead != headSHA {
		status := StatusDirty
		reason := "head_changed"
		if len(preDirty) > 0 {
			reason = preDirty[0]
		} else if obs, obsErr := p.Observe(ctx); obsErr == nil {
			status = obs.Status
		}
		return SyncResult{
			Updated: false,
			Status:  status,
			Head:    preHead,
			Target:  commit,
			Reason:  reason,
		}, nil
	}

	if p.beforeMergeHook != nil {
		p.beforeMergeHook()
	}

	// On unborn HEAD, Git's fast path does not enforce --no-overwrite-ignore.
	if headSHA == "" {
		diskFiles, diskSpecials, diskEmpty, walkErr := walkTreeEntries(p.tree, map[string]struct{}{".git": {}})
		if walkErr != nil {
			return SyncResult{}, walkErr
		}
		if len(diskFiles) > 0 || len(diskSpecials) > 0 || len(diskEmpty) > 0 {
			return SyncResult{
				Updated: false,
				Status:  StatusDirty,
				Head:    "",
				Target:  commit,
				Reason:  "unborn_working_tree_not_empty",
			}, nil
		}
	}

	mergeRes, err := p.runGit(ctx, gitRunOpts{repoDir: p.tree}, "merge", "--ff-only", "--no-overwrite-ignore", commit)
	if err != nil {
		return SyncResult{}, err
	}
	if mergeRes.exitCode != 0 {
		postObs, obsErr := p.Observe(ctx)
		if obsErr != nil {
			return SyncResult{}, obsErr
		}
		return SyncResult{
			Updated: false,
			Status:  postObs.Status,
			Head:    postObs.Head,
			Target:  commit,
			Reason:  "merge_refused",
		}, nil
	}

	newHead, err := p.resolveTreeHead(ctx, p.tree)
	if err != nil {
		return SyncResult{}, err
	}
	if newHead != commit {
		postObs, obsErr := p.Observe(ctx)
		if obsErr != nil {
			return SyncResult{}, obsErr
		}
		return SyncResult{
			Updated: false,
			Status:  postObs.Status,
			Head:    newHead,
			Target:  commit,
			Reason:  "head_mismatch",
		}, nil
	}

	newBaseline, err := p.computePostMergeBaseline(ctx, entries, prevHeadFiles, prevBaseline)
	if err != nil {
		return SyncResult{}, err
	}
	if err := p.saveCleanBaseline(commit, newBaseline); err != nil {
		return SyncResult{}, err
	}

	postObs, err := p.Observe(ctx)
	if err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Updated: true,
		Status:  postObs.Status,
		Head:    newHead,
		Target:  commit,
	}, nil
}

func (p *Publisher) computePostMergeBaseline(
	ctx context.Context,
	entries []TreeEntry,
	prevHeadFiles map[string]headBlobMeta,
	prevBaseline map[string]string,
) (map[string]string, error) {
	hasAttrs, err := p.hasGitAttributesForEntries(entries)
	if err != nil {
		return nil, err
	}
	newBaseline := make(map[string]string, len(entries))
	needBlobOIDs := make(map[string]int64)
	var needCheck []TreeEntry

	for _, entry := range entries {
		prev, hasPrev := prevHeadFiles[entry.Path]
		prevSHA, hasBase := prevBaseline[entry.Path]
		if hasPrev && hasBase && prev.mode == entry.Mode && prev.oid == entry.OID {
			// Carry forward unchanged file baseline so concurrent edits are never blessed.
			newBaseline[entry.Path] = prevSHA
			continue
		}
		if !hasAttrs {
			needBlobOIDs[entry.OID] = entry.Size
		}
		needCheck = append(needCheck, entry)
	}

	if !hasAttrs && len(needBlobOIDs) > 0 {
		blobs, err := p.readBlobs(ctx, needBlobOIDs, p.mirror, "")
		if err != nil {
			return nil, err
		}
		for _, entry := range needCheck {
			sum := sha256.Sum256(blobs[entry.OID])
			newBaseline[entry.Path] = hex.EncodeToString(sum[:])
		}
		return newBaseline, nil
	}

	if hasAttrs && len(needCheck) > 0 {
		stRes, err := p.runGit(ctx, gitRunOpts{repoDir: p.tree, readOnly: true, check: true},
			"status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=matching")
		if err != nil {
			return nil, err
		}
		_, dirtyPaths, _, err := parsePorcelainV2(stRes.stdout)
		if err != nil {
			return nil, err
		}
		for _, entry := range needCheck {
			if _, dirty := dirtyPaths[entry.Path]; dirty {
				continue
			}
			sha, _, shaErr := sha256FileNoFollow(filepath.Join(p.tree, filepath.FromSlash(entry.Path)), p.limits.MaxBlobBytes*2)
			if shaErr != nil {
				if errors.Is(shaErr, os.ErrNotExist) || errors.Is(shaErr, ErrUnsafeConfig) {
					continue
				}
				return nil, shaErr
			}
			newBaseline[entry.Path] = sha
		}
	}
	return newBaseline, nil
}
