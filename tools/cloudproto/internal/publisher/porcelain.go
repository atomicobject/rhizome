package publisher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type indexModeOID struct {
	mode string
	oid  string
}

func parsePorcelainV2(raw []byte) (reasons []string, paths map[string]struct{}, branchOID string, err error) {
	paths = make(map[string]struct{})
	if len(raw) == 0 {
		return nil, paths, "", nil
	}
	tokens := bytes.Split(raw, []byte{0})
	if len(tokens) > 0 && len(tokens[len(tokens)-1]) == 0 {
		tokens = tokens[:len(tokens)-1]
	}
	for i := 0; i < len(tokens); {
		rec := string(tokens[i])
		i++
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			if strings.HasPrefix(rec, "# branch.oid ") {
				val := strings.TrimSpace(strings.TrimPrefix(rec, "# branch.oid "))
				if val != "(initial)" {
					oid, oidErr := validateCommitOID(val)
					if oidErr != nil {
						return nil, nil, "", oidErr
					}
					branchOID = oid
				}
			}
		case '1':
			fields := strings.SplitN(rec, " ", 9)
			xy := "??"
			if len(fields) > 1 {
				xy = fields[1]
			}
			if len(xy) > 0 && xy[0] != '.' {
				reasons = append(reasons, "staged")
			}
			if len(xy) > 1 && xy[1] != '.' {
				reasons = append(reasons, "unstaged")
			}
			if len(fields) > 8 && fields[8] != "" {
				paths[fields[8]] = struct{}{}
			}
		case '2':
			fields := strings.SplitN(rec, " ", 10)
			xy := "??"
			if len(fields) > 1 {
				xy = fields[1]
			}
			if len(xy) > 0 && xy[0] != '.' {
				reasons = append(reasons, "staged")
			}
			if len(xy) > 1 && xy[1] != '.' {
				reasons = append(reasons, "unstaged")
			}
			if len(fields) > 9 && fields[9] != "" {
				paths[fields[9]] = struct{}{}
			}
			if i < len(tokens) {
				orig := string(tokens[i])
				i++
				if orig != "" {
					paths[orig] = struct{}{}
				}
			}
		case 'u':
			fields := strings.SplitN(rec, " ", 11)
			reasons = append(reasons, "unmerged")
			if len(fields) > 10 && fields[10] != "" {
				paths[fields[10]] = struct{}{}
			}
		case '?':
			reasons = append(reasons, "untracked")
			if len(rec) > 2 {
				paths[rec[2:]] = struct{}{}
			}
		case '!':
			reasons = append(reasons, "ignored")
			if len(rec) > 2 {
				paths[rec[2:]] = struct{}{}
			}
		default:
			reasons = append(reasons, "unknown_status")
		}
	}
	return reasons, paths, branchOID, nil
}

func parseIndexEntries(raw []byte) (entries map[string]indexModeOID, reasons []string, changed []string) {
	entries = make(map[string]indexModeOID)
	for _, rec := range bytes.Split(raw, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		metaB, pathB, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok || len(metaB) < 2 || metaB[1] != ' ' {
			reasons = append(reasons, "index_malformed")
			continue
		}
		flag := metaB[0]
		rel := string(pathB)
		switch flag {
		case 'H':
		case 'h':
			reasons = append(reasons, "index_flag:assume-unchanged")
			changed = append(changed, rel)
		case 'S', 's':
			reasons = append(reasons, "index_flag:skip-worktree")
			changed = append(changed, rel)
		case 'M':
			reasons = append(reasons, "unmerged")
			changed = append(changed, rel)
		default:
			reasons = append(reasons, "index_flag:"+string(flag))
			changed = append(changed, rel)
		}
		fields := strings.Fields(string(metaB[2:]))
		if len(fields) != 3 {
			reasons = append(reasons, "index_malformed")
			changed = append(changed, rel)
			continue
		}
		if fields[2] != "0" {
			reasons = append(reasons, "unmerged")
			changed = append(changed, rel)
			continue
		}
		entries[rel] = indexModeOID{mode: fields[0], oid: fields[1]}
	}
	return entries, reasons, changed
}

func (p *Publisher) getHeadFiles(ctx context.Context, headSHA string) (map[string]headBlobMeta, error) {
	p.cacheMu.Lock()
	if cached, ok := p.headTreeCache[headSHA]; ok {
		p.cacheMu.Unlock()
		return cached, nil
	}
	p.cacheMu.Unlock()

	res, err := p.runGit(ctx, gitRunOpts{repoDir: p.tree, readOnly: true, check: true},
		"ls-tree", "-r", "-l", "-z", headSHA)
	if err != nil {
		return nil, err
	}
	files := make(map[string]headBlobMeta)
	for _, rec := range bytes.Split(res.stdout, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		metaB, pathB, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok {
			continue
		}
		fields := strings.Fields(string(metaB))
		if len(fields) != 4 || fields[1] != "blob" {
			continue
		}
		sz, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			continue
		}
		files[string(pathB)] = headBlobMeta{mode: fields[0], oid: fields[2], size: sz}
	}

	p.cacheMu.Lock()
	if len(p.headTreeCache) >= 32 {
		p.headTreeCache = make(map[string]map[string]headBlobMeta)
	}
	p.headTreeCache[headSHA] = files
	p.cacheMu.Unlock()
	return files, nil
}

func (p *Publisher) verifyWorkingTreeBytes(
	ctx context.Context,
	headSHA string,
	headFiles map[string]headBlobMeta,
	diskFiles map[string]struct{},
) ([]string, []string, error) {
	var reasons []string
	var changed []string

	baseline, err := p.loadCleanBaseline()
	if err != nil {
		return nil, nil, err
	}
	var baselineFiles map[string]string
	if baseline != nil && ((baseline.Head == nil && headSHA == "") || (baseline.Head != nil && *baseline.Head == headSHA)) {
		baselineFiles = baseline.Files
		for rel := range baselineFiles {
			if _, ok := headFiles[rel]; !ok {
				reasons = append(reasons, "baseline_mismatch")
				break
			}
		}
	}

	presentTracked := make([]string, 0, len(headFiles))
	for rel := range headFiles {
		if _, ok := diskFiles[rel]; ok {
			presentTracked = append(presentTracked, rel)
		}
	}
	sort.Strings(presentTracked)
	if len(presentTracked) == 0 {
		return reasons, changed, nil
	}

	if baselineFiles != nil {
		for _, rel := range presentTracked {
			expectedSHA, hasExpected := baselineFiles[rel]
			actualSHA, _, shaErr := sha256FileNoFollow(filepath.Join(p.tree, filepath.FromSlash(rel)), 0)
			if shaErr != nil {
				return nil, nil, shaErr
			}
			if !hasExpected || actualSHA != expectedSHA {
				reasons = append(reasons, "hidden_edit")
				changed = append(changed, rel)
			}
		}
		return reasons, changed, nil
	}

	hasAttrs, attrErr := p.hasGitAttributes(headFiles)
	if attrErr != nil {
		return nil, nil, attrErr
	}
	if !hasAttrs {
		oidSizes := make(map[string]int64, len(presentTracked))
		for _, rel := range presentTracked {
			meta := headFiles[rel]
			oidSizes[meta.oid] = meta.size
		}
		blobs, blobErr := p.readBlobs(ctx, oidSizes, "", p.tree)
		if blobErr != nil {
			return nil, nil, blobErr
		}
		for _, rel := range presentTracked {
			sum := sha256.Sum256(blobs[headFiles[rel].oid])
			expectedSHA := hex.EncodeToString(sum[:])
			actualSHA, _, shaErr := sha256FileNoFollow(filepath.Join(p.tree, filepath.FromSlash(rel)), 0)
			if shaErr != nil {
				return nil, nil, shaErr
			}
			if actualSHA != expectedSHA {
				reasons = append(reasons, "hidden_edit")
				changed = append(changed, rel)
			}
		}
		return reasons, changed, nil
	}

	// Without a matching clean baseline, .gitattributes EOL transforms prevent
	// proving cleanliness from raw Git blobs alone; block advance until recovered.
	if baseline == nil {
		reasons = append(reasons, "baseline_missing")
	} else {
		reasons = append(reasons, "baseline_mismatch")
	}
	return reasons, changed, nil
}
