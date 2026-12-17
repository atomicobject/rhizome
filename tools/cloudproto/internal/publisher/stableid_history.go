package publisher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (p *Publisher) collectHistoryBlobCandidates(
	ctx context.Context,
	currCommit string,
	relPaths []string,
	limit int,
	candidatesByProj map[string][]string,
	seenByProj map[string]map[string]struct{},
) {
	if len(relPaths) == 0 {
		return
	}
	args := []string{
		"--literal-pathspecs", "log", "-m", "-n", strconv.Itoa(limit),
		"--raw", "--no-renames", "--no-abbrev", "--format=", "-z",
		currCommit, "--",
	}
	args = append(args, relPaths...)
	res, err := p.runGit(ctx, gitRunOpts{gitDir: p.mirror, readOnly: true}, args...)
	if err != nil || res.exitCode != 0 || len(res.stdout) == 0 {
		return
	}
	tokens := bytes.Split(res.stdout, []byte{0})
	if len(tokens) > 0 && len(tokens[len(tokens)-1]) == 0 {
		tokens = tokens[:len(tokens)-1]
	}
	for i := 0; i+1 < len(tokens); {
		meta := strings.TrimLeft(string(tokens[i]), "\n")
		relPath := string(tokens[i+1])
		i += 2
		fields := strings.Fields(meta)
		if len(fields) != 5 || !strings.HasPrefix(fields[0], ":") {
			continue
		}
		status := fields[4]
		if len(status) > 0 && (status[0] == 'R' || status[0] == 'C') && i < len(tokens) {
			i++
		}
		oldMode, newMode := fields[0][1:], fields[1]
		oldOID, newOID := fields[2], fields[3]
		projPath := "notes/" + relPath

		seen := seenByProj[projPath]
		if seen == nil {
			seen = make(map[string]struct{})
			seenByProj[projPath] = seen
		}
		for _, pair := range [2][2]string{{oldMode, oldOID}, {newMode, newOID}} {
			if len(candidatesByProj[projPath]) >= historyCandidatesPerPath {
				break
			}
			mode, oid := pair[0], pair[1]
			if mode != "100644" || oid == "" || isAllZero(oid) {
				continue
			}
			if _, dup := seen[oid]; dup {
				continue
			}
			if _, err := validateCommitOID(oid); err != nil {
				continue
			}
			seen[oid] = struct{}{}
			candidatesByProj[projPath] = append(candidatesByProj[projPath], oid)
		}
	}
}

func isAllZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return len(s) > 0
}

func (p *Publisher) resolveRemovedNoteBlobs(
	ctx context.Context,
	remLeft []string,
	prevEntries map[string]hosted.Entry,
	currCommit string,
	existingFiles map[string]struct{},
) map[string][]byte {
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	resolved := make(map[string][]byte, len(remLeft))
	for _, r := range remLeft {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		rel := strings.TrimPrefix(r, "notes/")
		if _, ok := existingFiles[rel]; !ok {
			continue
		}
		data, err := readFileNoFollow(filepath.Join(p.projNotes, filepath.FromSlash(rel)), p.limits.MaxNoteBytes)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) == prevEntries[r].SHA256 {
			resolved[r] = data
		}
	}

	var missing []string
	for _, r := range remLeft {
		if _, ok := resolved[r]; !ok {
			missing = append(missing, r)
		}
	}
	if len(missing) == 0 {
		return resolved
	}

	candidatesByProj := make(map[string][]string, len(missing))
	seenByProj := make(map[string]map[string]struct{}, len(missing))
	missingRel := make([]string, len(missing))
	for i, r := range missing {
		missingRel[i] = strings.TrimPrefix(r, "notes/")
	}
	p.collectHistoryBlobCandidates(ctx, currCommit, missingRel, historyLogLimit, candidatesByProj, seenByProj)
	for _, r := range missing {
		if ctx != nil && ctx.Err() != nil {
			return nil
		}
		if len(candidatesByProj[r]) == 0 {
			p.collectHistoryBlobCandidates(ctx, currCommit, []string{strings.TrimPrefix(r, "notes/")},
				historyCandidatesPerPath, candidatesByProj, seenByProj)
		}
	}

	var uniqueOIDs []string
	seenAll := make(map[string]struct{})
	for _, r := range missing {
		for _, oid := range candidatesByProj[r] {
			if _, ok := seenAll[oid]; !ok {
				seenAll[oid] = struct{}{}
				uniqueOIDs = append(uniqueOIDs, oid)
			}
		}
	}
	if len(uniqueOIDs) == 0 {
		return nil
	}

	var checkIn bytes.Buffer
	for _, oid := range uniqueOIDs {
		checkIn.WriteString(oid)
		checkIn.WriteByte('\n')
	}
	checkRes, err := p.runGit(ctx, gitRunOpts{
		gitDir:   p.mirror,
		readOnly: true,
		input:    checkIn.Bytes(),
	}, "cat-file", "--batch-check")
	if err != nil || checkRes.exitCode != 0 {
		return nil
	}
	lines := strings.Split(strings.TrimRight(string(checkRes.stdout), "\n"), "\n")
	if len(lines) != len(uniqueOIDs) {
		return nil
	}
	oidSizes := make(map[string]int64)
	for i, expectedOID := range uniqueOIDs {
		fields := strings.Fields(lines[i])
		if len(fields) == 3 && fields[0] == expectedOID && fields[1] == "blob" {
			sz, parseErr := strconv.ParseInt(fields[2], 10, 64)
			if parseErr == nil && sz >= 0 && sz <= p.limits.MaxNoteBytes {
				oidSizes[expectedOID] = sz
			}
		}
	}
	if len(oidSizes) == 0 {
		return nil
	}

	fetched, err := p.readBlobs(ctx, oidSizes, p.mirror, "")
	if err != nil {
		return nil
	}
	for _, r := range missing {
		expectedSHA := prevEntries[r].SHA256
		for _, oid := range candidatesByProj[r] {
			data, ok := fetched[oid]
			if !ok {
				continue
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) == expectedSHA {
				resolved[r] = data
				break
			}
		}
	}
	if len(resolved) != len(remLeft) {
		return nil
	}
	return resolved
}
