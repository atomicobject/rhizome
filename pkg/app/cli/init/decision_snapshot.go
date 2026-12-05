package init

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"

	"github.com/atomicobject/rhizome/pkg/vault/version"
)

// ErrDecisionsChanged rejects choices made against a different set of file versions.
var ErrDecisionsChanged = errors.New("file decisions changed since review; run rzm init --check --json again")

// ErrPlanStale rejects an apply whose writer build or automatic file writes
// changed since the preview was generated.
var ErrPlanStale = errors.New("planned Rhizome updates changed since review; review the changes again")

// decisionSnapshot covers all reviewable changes, including deferred choices.
// Group membership is canonical so traversal order cannot change the token.
func (p *preparedFiles) decisionSnapshot() string {
	type member struct {
		Key     string
		Path    string
		From    string
		Kind    fileState
		Removal bool
		Current string
		Desired string
		Copies  []string
	}
	groups := map[string][]string{}
	for _, c := range p.changes {
		if needsDecision(c) {
			groups[c.group] = append(groups[c.group], c.key)
		}
	}
	for _, copies := range groups {
		sort.Strings(copies)
	}
	members := []member{}
	for _, c := range p.changes {
		if needsDecision(c) {
			members = append(members, member{
				Key: c.key, Path: c.rel, From: c.from, Kind: c.state, Removal: c.removal,
				Current: snapshotHash(c.current), Desired: snapshotHash(c.desired), Copies: groups[c.group],
			})
		}
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Key < members[j].Key })
	data, _ := json.Marshal(members)
	return snapshotHash(data)
}

func snapshotHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// planDigest hashes the complete planned changes (settings lines, support files,
// pre-choice generated file deltas, pending decisions, and writer build identity)
// so Desktop apply can reject stale previews when the executable or plan changed,
// without being invalidated by --take/--keep choices or release binary installation.
func computePlanDigest(plan rerunPlan, writer version.BuildIdentity) string {
	type fileEntry struct {
		Key     string
		State   fileState
		Removal bool
		Desired string
	}
	// Release builds are uniquely identified by (version, channel); clearing
	// file-mtime-derived BuildID lets a bundled release preview match a freshly
	// installed repo-local binary of the same release during pin advance.
	if !writer.IsDev() {
		writer.BuildID = ""
	}
	var entries []fileEntry
	if plan.res.files != nil {
		for _, c := range plan.res.files.changes {
			entries = append(entries, fileEntry{
				Key:     c.key,
				State:   c.state,
				Removal: c.removal,
				Desired: c.desiredF,
			})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	}
	var settings []string
	for _, line := range plan.settings {
		settings = append(settings, line.mark+" "+line.text)
	}
	var support []string
	for _, line := range plan.supportFiles {
		support = append(support, line.mark+" "+line.text)
	}
	payload := struct {
		Writer   version.BuildIdentity
		Settings []string
		Support  []string
		Entries  []fileEntry
		Decision string
	}{
		Writer:   writer,
		Settings: settings,
		Support:  support,
		Entries:  entries,
	}
	if plan.res.files != nil {
		payload.Decision = plan.res.files.decisionSnapshot()
	}
	data, _ := json.Marshal(payload)
	return snapshotHash(data)
}
