package indexcore

import (
	"context"
	"maps"
	"slices"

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

// affectInterruptedCode adds the code recovery must parse again: what the
// interrupted run ticketed, and files edited since. An unchanged caller it left
// stale needs only its edges rebuilt when the structure is finalized. Recovery
// observes every note already. Changed configuration needs every file.
func (d *Discovery) affectInterruptedCode(ctx context.Context, formats noteformat.Runtime, store *sqlite.Store, reconfigured bool) error {
	if !d.scopedRecovery {
		return nil
	}
	if reconfigured {
		d.scopedRecovery = false
		d.affectEveryCandidate()
		return nil
	}
	for _, c := range d.Snapshot.Candidates() {
		if _, ok := slices.BinarySearch(d.interrupted, c.Path.String()); ok {
			d.affected[c.Path.String()] = struct{}{}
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
	d.staleCallers = scan.staleCallers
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
