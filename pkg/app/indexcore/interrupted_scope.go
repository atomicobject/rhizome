package indexcore

import (
	"context"
	"maps"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
)

func (d *Discovery) affectEveryCandidate() {
	for _, c := range d.Snapshot.Candidates() {
		if c.Present {
			d.affected[c.Path.String()] = struct{}{}
		}
	}
}

// affectInterruptedCode adds the paths recovery must read again. Code whose rows
// already match its source is not reparsed. Its note links commit before those
// rows, so they are resolved again; its edges, and those of callers left stale,
// are rebuilt when the structure is finalized.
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
	code := map[string]bool{}
	for _, c := range d.Snapshot.Candidates() {
		code[c.Path.String()] = c.Present && c.Owner == notediscovery.Code
	}
	for _, path := range d.interrupted {
		if isCode, found := code[path]; isCode {
			d.unlinkedCode = append(d.unlinkedCode, path)
			d.codeDocLinkRescan[path] = struct{}{}
		} else if found {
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
