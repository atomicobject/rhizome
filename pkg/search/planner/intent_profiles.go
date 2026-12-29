package planner

import (
	"github.com/atomicobject/rhizome/pkg/search"
)

// IntentProfile captures retriever + ranking defaults for a specific intent.
type IntentProfile struct {
	Intent search.Intent
	Label  string

	EnableVector *bool
	EnableIntel  *bool
	EnableGraph  *bool
	EnableRefs   *bool

	MaxPerOwner *int
}

// applyIntentProfile overlays profile fields onto options (only non-nil fields apply).
func applyIntentProfile(opts Options, profile IntentProfile) Options {
	if profile.EnableVector != nil {
		opts.EnableVector = *profile.EnableVector
	}
	if profile.EnableGraph != nil {
		opts.EnableGraph = *profile.EnableGraph
	}
	if profile.MaxPerOwner != nil {
		opts.MaxPerOwner = *profile.MaxPerOwner
	}
	return opts
}

func boolPtr(v bool) *bool { return &v }

func intPtr(v int) *int { return &v }

var intentProfiles = map[search.Intent]IntentProfile{
	search.IntentCodeForDocs: {
		// Keep note-graph noise down; emphasize refs/code expansion.
		EnableGraph: boolPtr(false),
		MaxPerOwner: intPtr(2),
	},
	search.IntentOverview: {
		MaxPerOwner: intPtr(1),
	},
	search.IntentSubsystemOverview: {
		MaxPerOwner: intPtr(2),
	},
	search.IntentGoToDef: {
		EnableVector: boolPtr(false),
		EnableGraph:  boolPtr(false),
		MaxPerOwner:  intPtr(1),
	},
	search.IntentFindUsages: {
		EnableVector: boolPtr(false),
		EnableGraph:  boolPtr(false),
	},
	search.IntentCallers: {
		EnableVector: boolPtr(false),
		EnableGraph:  boolPtr(false),
	},
	search.IntentCallees: {
		EnableVector: boolPtr(false),
		EnableGraph:  boolPtr(false),
	},
	search.IntentTestsForCode: {
		EnableVector: boolPtr(false),
		EnableGraph:  boolPtr(false),
	},
	search.IntentRefactorImpact: {
		EnableVector: boolPtr(false),
		EnableGraph:  boolPtr(false),
	},
	search.IntentSecurityAudit: {
		EnableVector: boolPtr(false),
	},
	search.IntentDataFlow: {
		EnableVector: boolPtr(false),
	},
	search.IntentImplementers: {
		EnableVector: boolPtr(false),
	},
	search.IntentOverrides: {
		EnableVector: boolPtr(false),
	},
	search.IntentImports: {
		EnableVector: boolPtr(false),
	},
}
