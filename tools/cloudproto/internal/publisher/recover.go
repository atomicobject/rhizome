package publisher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func (p *Publisher) buildFreshTreeInStaging(ctx context.Context, targetCommit string) (string, map[string]string, error) {
	var entries []TreeEntry
	if targetCommit != "" {
		var err error
		entries, err = p.preflight(ctx, targetCommit)
		if err != nil {
			return "", nil, err
		}
	}
	tok, err := randomHex(6)
	if err != nil {
		return "", nil, err
	}
	staging := filepath.Join(p.checkoutRoot, ".staging-tree-"+tok)
	if err := mkdirPrivate(staging); err != nil {
		return "", nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(staging)
		}
	}()

	if _, err := p.runGit(ctx, gitRunOpts{check: true}, "init", "-q", "-b", p.branch, staging); err != nil {
		return "", nil, err
	}
	if err := p.configureHardenedRepo(staging); err != nil {
		return "", nil, err
	}
	if err := p.auditTreeConfig(ctx, staging, true); err != nil {
		return "", nil, err
	}

	baseline := make(map[string]string, len(entries))
	if targetCommit != "" {
		if _, err := p.runGit(ctx, gitRunOpts{repoDir: staging, check: true},
			"fetch", "--no-tags", "--no-recurse-submodules", "origin", targetCommit); err != nil {
			return "", nil, err
		}
		if _, err := p.runGit(ctx, gitRunOpts{repoDir: staging, check: true},
			"merge", "--ff-only", "--no-overwrite-ignore", targetCommit); err != nil {
			return "", nil, err
		}
		actualHead, err := p.resolveTreeHead(ctx, staging)
		if err != nil {
			return "", nil, err
		}
		if actualHead != targetCommit {
			return "", nil, fmt.Errorf("publisher: fresh checkout HEAD %q != expected %q", actualHead, targetCommit)
		}
		for _, entry := range entries {
			sha, _, err := sha256FileNoFollow(filepath.Join(staging, filepath.FromSlash(entry.Path)), p.limits.MaxBlobBytes*2)
			if err != nil {
				return "", nil, err
			}
			baseline[entry.Path] = sha
		}
	}
	cleanup = false
	return staging, baseline, nil
}

func (p *Publisher) ensureWorkingTree(ctx context.Context) error {
	if info, err := os.Lstat(p.tree); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: checkout tree must not be a symlink", ErrUnsafeConfig)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: checkout tree must be a directory", ErrUnsafeConfig)
		}
		return p.auditTreeConfig(ctx, p.tree, false)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	unlock, err := p.AcquireWriterLock(lockCtx, true)
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()

	if _, err := os.Lstat(p.tree); err == nil {
		return p.auditTreeConfig(ctx, p.tree, false)
	}
	originTip, err := p.resolveOriginBranchTip(ctx)
	if err != nil {
		return err
	}
	staging, baseline, err := p.buildFreshTreeInStaging(ctx, originTip)
	if err != nil {
		return err
	}
	if err := p.saveCleanBaseline(originTip, baseline); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	if err := os.Rename(staging, p.tree); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	return nil
}

func (p *Publisher) Recover(ctx context.Context, revision string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	unlock, err := p.AcquireWriterLock(ctx, false)
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()

	var targetCommit string
	if revision == "" {
		targetCommit, err = p.resolveOriginBranchTip(ctx)
		if err != nil {
			return "", err
		}
	} else {
		targetCommit, err = p.verifyCommitInOrigin(ctx, revision)
		if err != nil {
			return "", err
		}
	}

	staging, baseline, err := p.buildFreshTreeInStaging(ctx, targetCommit)
	if err != nil {
		return "", err
	}

	stamp := time.Now().UTC().Format("20060102T150405Z")
	var retainedPath string
	for {
		tok, tokErr := randomHex(4)
		if tokErr != nil {
			_ = os.RemoveAll(staging)
			return "", tokErr
		}
		cand := filepath.Join(p.retainedDir, fmt.Sprintf("tree-%s-%s", stamp, tok))
		if _, statErr := os.Lstat(cand); errors.Is(statErr, os.ErrNotExist) {
			retainedPath = cand
			break
		}
	}

	movedOld := false
	rollback := func() {
		if movedOld {
			if _, statErr := os.Lstat(p.tree); errors.Is(statErr, os.ErrNotExist) {
				_ = os.Rename(retainedPath, p.tree)
			}
		}
		_ = os.RemoveAll(staging)
	}

	if info, statErr := os.Lstat(p.tree); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			rollback()
			return "", fmt.Errorf("%w: checkout tree must not be a symlink", ErrUnsafeConfig)
		}
		if err := os.Rename(p.tree, retainedPath); err != nil {
			rollback()
			return "", err
		}
		movedOld = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		rollback()
		return "", statErr
	}

	if err := os.Rename(staging, p.tree); err != nil {
		rollback()
		return "", err
	}

	p.cacheMu.Lock()
	delete(p.auditedConfigSHA, p.tree)
	p.cacheMu.Unlock()

	if err := p.saveCleanBaseline(targetCommit, baseline); err != nil {
		return "", err
	}
	if _, err := p.Observe(ctx); err != nil {
		return "", err
	}
	return retainedPath, nil
}
