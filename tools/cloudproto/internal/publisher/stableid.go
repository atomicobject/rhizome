package publisher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	similarityRenameMin       = 0.70
	similarityAmbiguousFloor  = 0.50
	similarityAmbiguousMargin = 0.15
	similarityMaxUnmatched    = 64
	historyLogLimit           = 128
	historyCandidatesPerPath  = 16
)

var emptyBytesSHA256 = func() string {
	sum := sha256.Sum256(nil)
	return hex.EncodeToString(sum[:])
}()

type currNoteMeta struct {
	oid    string
	sha256 string
	size   int64
}

func (p *Publisher) assignStableIDs(
	ctx context.Context,
	prevEntries map[string]hosted.Entry,
	currNotes map[string]currNoteMeta,
	currCommit string,
	currBlobs map[string][]byte,
	existingFiles map[string]struct{},
) (map[string]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	assigned := make(map[string]string, len(currNotes))
	usedIDs := make(map[string]struct{}, len(currNotes))

	freshID := func() (string, error) {
		for {
			cand, err := randomHex(16)
			if err != nil {
				return "", err
			}
			if _, dup := usedIDs[cand]; !dup {
				usedIDs[cand] = struct{}{}
				return cand, nil
			}
		}
	}

	for pathKey := range currNotes {
		if prev, ok := prevEntries[pathKey]; ok {
			assigned[pathKey] = prev.ID
			usedIDs[prev.ID] = struct{}{}
		}
	}

	var removedPaths, addedPaths []string
	for pathKey := range prevEntries {
		if _, ok := currNotes[pathKey]; !ok {
			removedPaths = append(removedPaths, pathKey)
		}
	}
	for pathKey := range currNotes {
		if _, ok := prevEntries[pathKey]; !ok {
			addedPaths = append(addedPaths, pathKey)
		}
	}
	sort.Strings(removedPaths)
	sort.Strings(addedPaths)

	if len(removedPaths) > 0 && len(addedPaths) > 0 {
		remBySHA := make(map[string][]string)
		for _, r := range removedPaths {
			sha := prevEntries[r].SHA256
			remBySHA[sha] = append(remBySHA[sha], r)
		}
		addBySHA := make(map[string][]string)
		for _, a := range addedPaths {
			sha := currNotes[a].sha256
			addBySHA[sha] = append(addBySHA[sha], a)
		}
		prevEmptyCount := 0
		for _, e := range prevEntries {
			if e.SHA256 == emptyBytesSHA256 {
				prevEmptyCount++
			}
		}

		matchedRem := make(map[string]struct{})
		matchedAdd := make(map[string]struct{})
		ambiguousRem := make(map[string]struct{})
		ambiguousAdd := make(map[string]struct{})

		addSHAs := make([]string, 0, len(addBySHA))
		for sha := range addBySHA {
			addSHAs = append(addSHAs, sha)
		}
		sort.Strings(addSHAs)

		for _, sha := range addSHAs {
			addGroup := addBySHA[sha]
			remGroup := remBySHA[sha]
			if len(remGroup) == 0 {
				continue
			}
			if len(remGroup) == 1 && len(addGroup) == 1 {
				if sha == emptyBytesSHA256 && prevEmptyCount > 1 {
					ambiguousRem[remGroup[0]] = struct{}{}
					ambiguousAdd[addGroup[0]] = struct{}{}
					continue
				}
				r, a := remGroup[0], addGroup[0]
				id := prevEntries[r].ID
				assigned[a] = id
				usedIDs[id] = struct{}{}
				matchedRem[r] = struct{}{}
				matchedAdd[a] = struct{}{}
			} else {
				for _, r := range remGroup {
					ambiguousRem[r] = struct{}{}
				}
				for _, a := range addGroup {
					ambiguousAdd[a] = struct{}{}
				}
			}
		}

		var remLeft, addLeft []string
		for _, r := range removedPaths {
			if _, m := matchedRem[r]; !m {
				if _, amb := ambiguousRem[r]; !amb {
					remLeft = append(remLeft, r)
				}
			}
		}
		for _, a := range addedPaths {
			if _, m := matchedAdd[a]; !m {
				if _, amb := ambiguousAdd[a]; !amb {
					addLeft = append(addLeft, a)
				}
			}
		}
		if len(remLeft) > 0 && len(addLeft) > 0 &&
			len(remLeft) <= similarityMaxUnmatched && len(addLeft) <= similarityMaxUnmatched {
			remBytes := p.resolveRemovedNoteBlobs(ctx, remLeft, prevEntries, currCommit, existingFiles)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if remBytes != nil {
				budget := newSimilarityBudget()
				remDocs := make(map[string]*similarityDoc, len(remLeft))
				for _, r := range remLeft {
					doc, err := newSimilarityDoc(ctx, remBytes[r])
					if err != nil {
						return nil, err
					}
					remDocs[r] = doc
				}
				addDocs := make(map[string]*similarityDoc, len(addLeft))
				for _, a := range addLeft {
					doc, err := newSimilarityDoc(ctx, currBlobs[currNotes[a].oid])
					if err != nil {
						return nil, err
					}
					addDocs[a] = doc
				}

				type simPair struct{ r, a string }
				type simCandidate struct {
					sim float64
					r   string
					a   string
				}
				sims := make(map[simPair]similarityResult, len(remLeft)*len(addLeft))
				var candidates []simCandidate
				for _, r := range remLeft {
					rDoc := remDocs[r]
					for _, a := range addLeft {
						res, err := compareSimilarityDocs(ctx, rDoc, addDocs[a], budget)
						if err != nil {
							return nil, err
						}
						sims[simPair{r, a}] = res
						if !res.bounded && res.score >= similarityRenameMin {
							candidates = append(candidates, simCandidate{sim: res.score, r: r, a: a})
						}
					}
				}
				sort.Slice(candidates, func(i, j int) bool {
					if candidates[i].sim != candidates[j].sim {
						return candidates[i].sim > candidates[j].sim
					}
					if candidates[i].r != candidates[j].r {
						return candidates[i].r < candidates[j].r
					}
					return candidates[i].a < candidates[j].a
				})
				for _, cand := range candidates {
					if _, done := assigned[cand.a]; done {
						continue
					}
					threshold := max(similarityAmbiguousFloor, cand.sim-similarityAmbiguousMargin)
					competing := false
					for _, otherA := range addLeft {
						if otherA != cand.a && sims[simPair{cand.r, otherA}].upperBound >= threshold {
							competing = true
							break
						}
					}
					if !competing {
						for _, otherR := range remLeft {
							if otherR != cand.r && sims[simPair{otherR, cand.a}].upperBound >= threshold {
								competing = true
								break
							}
						}
					}
					if !competing {
						id := prevEntries[cand.r].ID
						if _, dup := usedIDs[id]; !dup {
							assigned[cand.a] = id
							usedIDs[id] = struct{}{}
						}
					}
				}
			}
		}
	}

	for _, pathKey := range addedPaths {
		if _, ok := assigned[pathKey]; ok {
			continue
		}
		id, err := freshID()
		if err != nil {
			return nil, err
		}
		assigned[pathKey] = id
	}
	return assigned, nil
}
