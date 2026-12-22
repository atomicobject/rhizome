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

// affectInterruptedCode adds the code files the interrupted run did not cover:
// those edited since, and callers whose call edges it left stale. Recovery
// observes every note already. Changed configuration needs every file instead.
func (d *Discovery) affectInterruptedCode(ctx context.Context, formats noteformat.Runtime, store *sqlite.Store, reconfigured bool) error {
	if !d.scopedRecovery {
		return nil
	}
	if reconfigured {
		d.scopedRecovery = false
		d.affectEveryCandidate()
		return nil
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
