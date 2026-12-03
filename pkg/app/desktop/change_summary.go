package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/claude"
	"github.com/atomicobject/rhizome/pkg/harness/codex"
)

// ChangeInput is one file decision to summarize, as the update review shows it.
type ChangeInput struct {
	Path string `json:"path"`
	Kind string `json:"kind,omitempty"`
	Diff string `json:"diff,omitempty"`
}

type ChangeSummary struct {
	Path    string `json:"path"`
	Summary string `json:"summary"`
}

// ChangeSummaries names the agent and model that wrote the summaries.
type ChangeSummaries struct {
	Provider  harness.Kind    `json:"provider"`
	Model     string          `json:"model,omitempty"`
	Summaries []ChangeSummary `json:"summaries"`
}

// summaryFamilies is each agent's small, fast model family. Antigravity has
// no tool-free generation mode, so it has none.
var summaryFamilies = map[harness.Kind]string{harness.KindClaude: "haiku", harness.KindCodex: "luna"}

const summaryTimeout = 3 * time.Minute

const summarySchema = `{"type":"object","additionalProperties":false,"required":["summaries"],"properties":{"summaries":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["path","summary"],"properties":{"path":{"type":"string"},"summary":{"type":"string"}}}}}}`

// SummarizeChanges asks the person's chat agent, on its small model, what
// each file decision would change. It prefers the agent chat uses and falls
// back to another signed-in agent that can run a one-shot call.
func (s *Service) SummarizeChanges(ctx context.Context, changes []ChangeInput) (ChangeSummaries, error) {
	if len(changes) == 0 {
		return ChangeSummaries{}, problem("invalid_request", "Name the file changes to summarize.")
	}
	drivers := map[harness.Kind]harness.Harness{harness.KindClaude: claude.New(), harness.KindCodex: codex.New()}
	if s.chatHarnesses != nil {
		drivers = s.chatHarnesses()
	}
	report, err := agentchat.Report(ctx, s.env, drivers)
	if err != nil {
		return ChangeSummaries{}, problem("chat_config", "Cannot read user configuration. Repair it before asking for summaries.")
	}
	kind, status := summaryAgent(report)
	if kind == "" {
		return ChangeSummaries{}, problem("summary_unavailable", "Sign in to Claude Code or Codex to see summaries of these changes.")
	}
	request := harness.GenerateRequest{Prompt: summaryPrompt(changes), Schema: json.RawMessage(summarySchema)}
	if model, ok := agentchat.LatestOfFamily(status.Models, summaryFamilies[kind]); ok {
		request.Model = model.ID
		if slices.Contains(model.Efforts, "low") {
			request.Effort = "low"
		}
	} else if kind == harness.KindClaude {
		request.Model = "haiku"
	}
	// Ends the agent's call before the native host's five-minute bridge
	// timeout kills this process and orphans it.
	ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	result, err := drivers[kind].Generate(ctx, request)
	if err != nil {
		return ChangeSummaries{}, problem("summary_failed", fmt.Sprintf("Could not summarize the changes: %v", err))
	}
	var output struct {
		Summaries []ChangeSummary `json:"summaries"`
	}
	if err := json.Unmarshal(result.Output, &output); err != nil {
		return ChangeSummaries{}, problem("summary_failed", "The summary came back in an unexpected shape.")
	}
	if output.Summaries == nil {
		output.Summaries = []ChangeSummary{}
	}
	model := result.Model
	if model == "" {
		model = request.Model
	}
	return ChangeSummaries{Provider: kind, Model: model, Summaries: output.Summaries}, nil
}

func summaryAgent(report agentchat.SettingsResponse) (harness.Kind, agentchat.Status) {
	usable := func(item agentchat.HarnessStatus) bool {
		return summaryFamilies[item.Kind] != "" && item.Status.Installed && item.Status.LoggedIn &&
			!report.Settings.Harnesses[item.Kind].Disabled
	}
	for _, item := range report.Harnesses {
		if item.Kind == report.Resolved.Harness && usable(item) {
			return item.Kind, item.Status
		}
	}
	for _, item := range report.Harnesses {
		if usable(item) {
			return item.Kind, item.Status
		}
	}
	return "", agentchat.Status{}
}

func summaryPrompt(changes []ChangeInput) string {
	var b strings.Builder
	b.WriteString(`A developer is updating the files Rhizome manages in their repository. For each file below, Rhizome wants to write its own version, but the file in the repository differs from what Rhizome expects, usually because someone edited it. The developer must choose between keeping their file and taking Rhizome's version.

Each diff runs from the file as it is now in the repository (lines starting with "-") to Rhizome's version (lines starting with "+").

For each file, write one or two short, plain sentences that help the developer choose: what taking Rhizome's version would change, and anything in the current file that would be lost. Name the concrete behavior or wording that changes. Do not describe line counts or diff mechanics. If the change is only formatting or wording, say so. A diff that ends with "[diff truncated" shows only part of the file's changes; summarize what it shows and say the change continues. Return one summary per file, using the path exactly as given.
`)
	for _, change := range changes {
		fmt.Fprintf(&b, "\n## %s\n", change.Path)
		switch change.Kind {
		case "remove":
			b.WriteString("Rhizome's version deletes this file.\n")
		case "unknown":
			b.WriteString("Rhizome has no record of writing the current file.\n")
		}
		if change.Diff != "" {
			fmt.Fprintf(&b, "```diff\n%s\n```\n", strings.TrimRight(change.Diff, "\n"))
		}
	}
	return b.String()
}
