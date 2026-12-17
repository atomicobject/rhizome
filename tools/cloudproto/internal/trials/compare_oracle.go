package trials

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func setupTrialOracle(
	ctx context.Context,
	guest hosted.Guest,
	fix Fixture,
	plan WorkloadPlan,
	firstProbeIdx int,
	firstHandle string,
	deadline time.Time,
	broadHitCounts map[string]int,
) (map[int]string, map[string][]string, string, error) {
	handleByIndex := make(map[int]string, len(plan.SampleIndices))
	verifiedBodies := make(map[string][]byte, len(plan.SampleIndices))
	if slices.Contains(plan.SampleIndices, firstProbeIdx) {
		handleByIndex[firstProbeIdx] = firstHandle
		verifiedBodies[firstHandle] = fix.Probes[firstProbeIdx].Body
	}

	for _, idx := range plan.SampleIndices {
		if _, ok := handleByIndex[idx]; ok {
			continue
		}
		probe := fix.Probes[idx]
		sReply, _, _, _, err := checkedRequest(ctx, guest, "u1", "search", probe.Query, deadline, "setup_handles")
		if err != nil {
			return nil, nil, "setup_handles", err
		}
		if len(sReply.Handles) != 1 || sReply.Handles[0] == "" {
			return nil, nil, "setup_handles", fmt.Errorf("%w: setup unique search did not return a single handle", ErrVerification)
		}
		rReply, _, _, _, err := checkedRequest(ctx, guest, "u1", "read", sReply.Handles[0], deadline, "setup_handles")
		if err != nil {
			return nil, nil, "setup_handles", err
		}
		if !bytes.Equal(rReply.Body, probe.Body) {
			return nil, nil, "setup_handles", fmt.Errorf("%w: setup note body mismatch", ErrVerification)
		}
		handleByIndex[idx] = sReply.Handles[0]
		verifiedBodies[sReply.Handles[0]] = probe.Body
	}

	expectedBroad := make(map[string][]string, len(plan.BroadTerms))
	for _, term := range plan.BroadTerms {
		indices := fix.BroadMatches[term]
		wantCount := min(len(indices), maxBroadSearchResults)
		expectedBodies := make(map[string]int, len(indices))
		for _, i := range indices {
			expectedBodies[string(fix.Probes[i].Body)]++
		}
		if wantCount < 2 {
			return nil, nil, "setup_broad", fmt.Errorf("%w: setup broad term expects fewer than 2 matching notes", ErrVerification)
		}
		bReply, _, _, _, err := checkedRequest(ctx, guest, "u1", "search", term, deadline, "setup_broad")
		if err != nil {
			return nil, nil, "setup_broad", err
		}
		if len(bReply.Handles) != wantCount {
			return nil, nil, "setup_broad", fmt.Errorf("%w: setup broad search returned %d handles, want %d", ErrVerification, len(bReply.Handles), wantCount)
		}
		seen := make(map[string]struct{}, len(bReply.Handles))
		for _, h := range bReply.Handles {
			if h == "" {
				return nil, nil, "setup_broad", fmt.Errorf("%w: setup broad search returned empty handle", ErrVerification)
			}
			if _, dup := seen[h]; dup {
				return nil, nil, "setup_broad", fmt.Errorf("%w: setup broad search returned duplicate handle", ErrVerification)
			}
			seen[h] = struct{}{}
		}
		for _, h := range bReply.Handles {
			body, ok := verifiedBodies[h]
			if !ok {
				rReply, _, _, _, err := checkedRequest(ctx, guest, "u1", "read", h, deadline, "setup_broad")
				if err != nil {
					return nil, nil, "setup_broad", err
				}
				body = rReply.Body
				verifiedBodies[h] = body
			}
			if expectedBodies[string(body)] == 0 {
				return nil, nil, "setup_broad", fmt.Errorf("%w: unexpected or repeated note in broad search", ErrVerification)
			}
			expectedBodies[string(body)]--
		}
		expectedBroad[term] = slices.Clone(bReply.Handles)
		broadHitCounts[term] = len(bReply.Handles)
	}
	return handleByIndex, expectedBroad, "", nil
}
