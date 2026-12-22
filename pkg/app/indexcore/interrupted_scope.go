package indexcore

import (
	"context"
	"maps"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
)

func (d *Discovery) affectEveryCandidate() {
	for _, c := range d.Snapshot.Candidates() {
		if c.Present {
			d.affected[c.Path.String()] = struct{}{}
		}
	}
}

// affectInterruptedCode adds the paths recovery must read again. Code whose rows
// already match its source was committed whole and is not reparsed: replacing it
// would drop relationships that unchanged files hold with it. Its edges, and
// those of callers left stale, are rebuilt when the structure is finalized.
// Recovery observes every note already. Changed configuration needs every file.
func (d *Discovery) affectInterruptedCode(ctx context.Context, formats noteformat.Runtime, store *sqlite.Store, reconfigured bool) error {
	if !d.scopedRecovery {
		return nil
	}
	if reconfigured {
		d.scopedRecovery = false
		d.affectEveryCandidate()
		return nil
	}
	code := map[string]struct{}{}
	for _, c := range d.Snapshot.CodeCandidates() {
		if c.Present {
			code[c.Path.String()] = struct{}{}
		}
	}
	for _, path := range d.interrupted {
		if _, ok := code[path]; ok {
			d.unlinkedCode = append(d.unlinkedCode, path)
		} else {
			d.affected[path] = struct{}{}
		}
	}
	skip := maps.Clone(d.affected)
	for _, c := range d.Snapshot.PresentNoteCandidates() {
		skip[c.Path.String()] = struct{}{}
	}
	scan, err := detectChangedPaths(ctx, d.Snapshot, d.baseline, formats, store, skip)
	if err != nil {
		return err
	}
	for _, path := range scan.changedPaths {
		d.affected[path] = struct{}{}
	}
	d.unlinkedCode = mergePaths(d.unlinkedCode, scan.staleCallers)
	return nil
}

// markInterruptedCodeContext replans all code context: the interrupted run may
// have changed inputs to any file's.
func (d *Discovery) markInterruptedCodeContext(ctx context.Context, writer Writer, tickets map[anchors.DerivedScope]anchors.DerivedWork, result *Result) error {
	if !d.scopedRecovery {
		return nil
	}
	work, err := writer.SubmitDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedCode}})
	if err != nil {
		return err
	}
	addTickets(tickets, work)
	result.CodeContextGlobalFallback = true
	return nil
}
