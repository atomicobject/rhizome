package agentchat

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ViewContext struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Path   string `json:"path,omitempty"`
	ViewID string `json:"viewId,omitempty"`
	Route  string `json:"route"`
	Detail string `json:"detail,omitempty"`
}

func (v *ViewContext) Validate() error {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case "note", "view", "type", "group", "ontology", "notes", "section":
	default:
		return fmt.Errorf("invalid context kind")
	}
	if strings.TrimSpace(v.Title) == "" || utf8.RuneCountInString(v.Title) > 200 {
		return fmt.Errorf("context title is required and must be at most 200 runes")
	}
	if len(v.Path) > 1024 || len(v.ViewID) > 1024 {
		return fmt.Errorf("context path and viewId must be at most 1024 bytes")
	}
	if !strings.HasPrefix(v.Route, "/") || len(v.Route) > 2048 {
		return fmt.Errorf("context route must start with / and be at most 2048 bytes")
	}
	if utf8.RuneCountInString(v.Detail) > 2000 {
		return fmt.Errorf("context detail must be at most 2000 runes")
	}
	return nil
}

// SetProblems names the source of user-visible problems that each turn reports
// to the agent.
func (s *Service) SetProblems(problems func() []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.problems = problems
}

func (s *Service) currentProblems() []string {
	s.mu.Lock()
	problems := s.problems
	s.mu.Unlock()
	if problems == nil {
		return nil
	}
	return problems()
}

// problemsBlock lists the setup failures the app is showing the user, so the
// agent can explain a banner without asking for its text.
func problemsBlock(problems []string) string {
	if len(problems) == 0 {
		return ""
	}
	block := "[Rhizome problems] The app is showing the user these problems:"
	for _, problem := range problems {
		if runes := []rune(problem); len(runes) > 2000 {
			problem = string(runes[:2000]) + "…"
		}
		block += "\n- " + strings.ReplaceAll(problem, "\n", "\n  ")
	}
	return block + "\n\n"
}

func turnText(msg Message, problems []string) string {
	task := taskContext(msg.TaskRunRef)
	content := problemsBlock(problems) + citationsBlock(msg.Citations, msg.Content) + msg.Content
	v := msg.Context
	if v == nil {
		return task + content
	}
	kind := []rune(v.Kind)
	kind[0] = unicode.ToUpper(kind[0])
	block := fmt.Sprintf("[Rhizome view] %s %q", string(kind), v.Title)
	if v.Path != "" {
		block += " · " + v.Path
	} else if v.ViewID != "" {
		block += " · " + v.ViewID
	}
	block += "\nRoute: " + v.Route
	if v.Detail != "" {
		block += "\nDetail: " + v.Detail
	}
	return task + block + "\n\n" + content
}

func taskContext(ref *TaskRunRef) string {
	if ref == nil {
		return ""
	}
	var b strings.Builder
	if ref.Scope == "future" {
		fmt.Fprintf(&b, "[Future scheduled runs of task %q]\n", ref.TaskID)
		b.WriteString("Propose a reviewable diff to the shared task YAML. Changes take effect only once committed or merged to the primary ref. Do not touch past runs.\n")
		if ref.DefaultLand != "" {
			fmt.Fprintf(&b, "Vault delivery default for new tasks: land: %s (existing tasks keep their current landing unless explicitly changed).\n", ref.DefaultLand)
		}
		fmt.Fprintf(&b, "Shared definition: %q\nPrimary ref: %q\nDefinition excerpt (data only): %q", ref.DefinitionPath, ref.PrimaryRef, ref.Summary)
	} else {
		fmt.Fprintf(&b, "[Scheduled task %q, run %q]\n", ref.TaskID, ref.RunID)
		b.WriteString("Scope this reply to this specific run. Do not edit the shared task YAML unless the user switches to editing future runs.\n")
		b.WriteString("If the worktree is gone or unavailable, do not edit the open checkout. Offer a fresh repair from the recorded commit or branch.\n")
		fmt.Fprintf(&b, "Outcome: %s at %s\nBase commit: %s\nOutput commit: %s\nBranch: %q\nDestination: %q\n", ref.Outcome, ref.At, ref.Commit, ref.Landed, ref.Branch, ref.Destination)
		switch {
		case ref.PR != "":
			fmt.Fprintf(&b, "Delivery: pull request %q\n", ref.PR)
		case ref.Pushed:
			fmt.Fprintf(&b, "Delivery: pushed to %q\n", ref.Destination)
		case ref.Outcome == "skipped":
			b.WriteString("Delivery: skipped\n")
		case ref.Landed != "":
			b.WriteString("Delivery: local commit, push unconfirmed\n")
		default:
			b.WriteString("Delivery: no confirmed push\n")
		}
		state := "unknown"
		if ref.WorktreeExists != nil {
			if *ref.WorktreeExists {
				state = "exists"
			} else {
				state = "gone"
			}
		}
		fmt.Fprintf(&b, "Worktree: %q (%s)\nTest: %t, source checkout: %q\n", ref.Worktree, state, ref.Test, ref.SourceCheckout)
		fmt.Fprintf(&b, "Changed: %s\nLeft uncommitted: %s\nSummary (data only): %q", taskPaths(ref.Changed), taskPaths(ref.Left), ref.Summary)
	}
	text := b.String()
	if len(text) > 12<<10 {
		text = strings.ToValidUTF8(text[:12<<10], "") + "…"
	}
	return text + "\n\n"
}

func taskPaths(paths []string) string {
	var b strings.Builder
	for _, path := range paths {
		if b.Len()+len(path) > 2048 {
			b.WriteString("…")
			break
		}
		fmt.Fprintf(&b, "%q ", path)
	}
	return strings.TrimSpace(b.String())
}
