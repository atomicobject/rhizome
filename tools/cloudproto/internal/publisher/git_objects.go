package publisher

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func (p *Publisher) resolveOriginBranchTip(ctx context.Context) (string, error) {
	ref := fmt.Sprintf("refs/heads/%s^{commit}", p.branch)
	res, err := p.runGit(ctx, gitRunOpts{gitDir: p.mirror, readOnly: true}, "rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		return "", err
	}
	if res.exitCode != 0 {
		return "", nil
	}
	return validateCommitOID(strings.TrimSpace(string(res.stdout)))
}

func (p *Publisher) resolveTreeHead(ctx context.Context, treeDir string) (string, error) {
	if treeDir == "" {
		treeDir = p.tree
	}
	res, err := p.runGit(ctx, gitRunOpts{repoDir: treeDir, readOnly: true}, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if res.exitCode != 0 {
		return "", nil
	}
	return validateCommitOID(strings.TrimSpace(string(res.stdout)))
}

func (p *Publisher) verifyCommitInOrigin(ctx context.Context, commit string) (string, error) {
	oid, err := validateCommitOID(commit)
	if err != nil {
		return "", err
	}
	res, err := p.runGit(ctx, gitRunOpts{gitDir: p.mirror, readOnly: true}, "cat-file", "-t", oid)
	if err != nil {
		return "", err
	}
	if res.exitCode != 0 || string(bytes.TrimSpace(res.stdout)) != "commit" {
		return "", fmt.Errorf("%w: commit not found in local bare mirror: %s", ErrUnsafeTree, oid)
	}
	return oid, nil
}

func (p *Publisher) preflight(ctx context.Context, commit string) ([]TreeEntry, error) {
	oid, err := p.verifyCommitInOrigin(ctx, commit)
	if err != nil {
		return nil, err
	}
	res, err := p.runGit(ctx, gitRunOpts{gitDir: p.mirror, readOnly: true, check: true}, "ls-tree", "-r", "-l", "-z", oid)
	if err != nil {
		return nil, err
	}
	return validateTreeEntries(res.stdout, p.limits)
}

func (p *Publisher) readBlobs(ctx context.Context, oidSizes map[string]int64, gitDir, repoDir string) (map[string][]byte, error) {
	results := make(map[string][]byte, len(oidSizes))
	if len(oidSizes) == 0 {
		return results, nil
	}
	allOIDs := make([]string, 0, len(oidSizes))
	for oid := range oidSizes {
		allOIDs = append(allOIDs, oid)
	}
	sort.Strings(allOIDs)

	flush := func(batch []string) error {
		if len(batch) == 0 {
			return nil
		}
		var in bytes.Buffer
		for _, oid := range batch {
			in.WriteString(oid)
			in.WriteByte('\n')
		}
		res, err := p.runGit(ctx, gitRunOpts{
			gitDir:   gitDir,
			repoDir:  repoDir,
			readOnly: true,
			input:    in.Bytes(),
			check:    true,
		}, "cat-file", "--batch")
		if err != nil {
			return err
		}
		buf := res.stdout
		pos := 0
		for _, expectedOID := range batch {
			nl := bytes.IndexByte(buf[pos:], '\n')
			if nl < 0 {
				return fmt.Errorf("%w: truncated cat-file --batch header", ErrUnsafeTree)
			}
			header := string(buf[pos : pos+nl])
			pos += nl + 1
			fields := strings.Fields(header)
			if len(fields) != 3 || fields[0] != expectedOID || fields[1] != "blob" {
				return fmt.Errorf("%w: unexpected cat-file --batch record", ErrUnsafeTree)
			}
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if err != nil {
				return fmt.Errorf("%w: invalid cat-file blob size", ErrUnsafeTree)
			}
			expectedSize := oidSizes[expectedOID]
			if size != expectedSize || size < 0 || size > p.limits.MaxBlobBytes {
				return fmt.Errorf("%w: blob size mismatch for %s", ErrUnsafeTree, expectedOID)
			}
			end := pos + int(size)
			if end >= len(buf) || buf[end] != '\n' {
				return fmt.Errorf("%w: truncated blob payload for %s", ErrUnsafeTree, expectedOID)
			}
			data := make([]byte, int(size))
			copy(data, buf[pos:end])
			results[expectedOID] = data
			pos = end + 1
		}
		if pos != len(buf) {
			return fmt.Errorf("%w: unexpected trailing bytes from cat-file --batch", ErrUnsafeTree)
		}
		return nil
	}

	batch := make([]string, 0, min(len(allOIDs), blobBatchMaxOIDs))
	var batchBytes int64
	for _, oid := range allOIDs {
		sz := oidSizes[oid]
		if len(batch) > 0 && (len(batch) >= blobBatchMaxOIDs || batchBytes+sz > blobBatchMaxSize) {
			if err := flush(batch); err != nil {
				return nil, err
			}
			batch = batch[:0]
			batchBytes = 0
		}
		batch = append(batch, oid)
		batchBytes += sz
	}
	if err := flush(batch); err != nil {
		return nil, err
	}
	return results, nil
}

func (p *Publisher) Ancestor(ctx context.Context, older, newer string) (bool, error) {
	oldOID, err := validateCommitOID(older)
	if err != nil {
		return false, err
	}
	newOID, err := validateCommitOID(newer)
	if err != nil {
		return false, err
	}
	opts := gitRunOpts{gitDir: p.mirror, readOnly: true}
	if info, err := os.Lstat(filepath.Join(p.tree, ".git")); err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
		opts = gitRunOpts{
			repoDir:    p.tree,
			readOnly:   true,
			alternates: filepath.Join(p.mirror, "objects"),
		}
	}
	res, err := p.runGit(ctx, opts, "merge-base", "--is-ancestor", oldOID, newOID)
	if err != nil {
		return false, err
	}
	if res.exitCode == 0 {
		return true, nil
	}
	if res.exitCode == 1 || res.exitCode == 128 {
		return false, nil
	}
	return false, fmt.Errorf("publisher: git merge-base --is-ancestor failed: %s", strings.TrimSpace(string(res.stderr)))
}
