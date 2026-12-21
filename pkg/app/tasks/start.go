package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// StartPlan is how `rzm tasks start` opens a task in the person's harness.
type StartPlan struct {
	ItemID    string       `json:"item"`
	Task      string       `json:"task"`
	Harness   harness.Kind `json:"harness,omitempty"`
	Dir       string       `json:"dir"`
	Argv      []string     `json:"argv,omitempty"`
	Branch    string       `json:"branch"`
	Prompt    string       `json:"prompt"`
	OpenPulls []string     `json:"openPullRequests,omitempty"`
	prior     ItemState
}

// PlanStart prepares an interactive start of a due or needs-attention item.
// It changes nothing; MarkStarted records the start once the harness runs.
func (s *Service) PlanStart(ctx context.Context, itemID string, kind harness.Kind) (StartPlan, error) {
	st, err := s.store.Load()
	if err != nil {
		return StartPlan{}, err
	}
	it, err := st.Item(itemID)
	if err != nil {
		return StartPlan{}, err
	}
	if it.Kind != KindTask || (it.State != StateDue && it.State != StateAttention) {
		return StartPlan{}, fmt.Errorf("item %s is %s; only a due or needs-attention task can be started", it.ID, it.State)
	}
	ref, commit, def, err := s.currentDefinition(ctx, it.Task)
	if err != nil {
		return StartPlan{}, err
	}
	if strings.TrimSpace(def.Prompt) == "" {
		return StartPlan{}, fmt.Errorf("task %q has no prompt to start", def.ID)
	}
	if kind != "" && len(def.Deny) > 0 && !enforcesDeny(kind) {
		return StartPlan{}, errors.New(cannotEnforceDeny(kind))
	}
	branch, err := s.freeBranch(ctx, def)
	if err != nil {
		return StartPlan{}, err
	}
	plan := StartPlan{
		ItemID: it.ID, Task: def.ID, Harness: kind, Dir: s.opts.Repo.MainCheckout, Branch: branch, prior: it.State,
		Prompt: InteractivePrompt(def, s.locations(def, commit), CheckResult{Summary: it.Summary, Context: it.Context}, ref, branch),
	}
	switch kind {
	case harness.KindClaude:
		plan.Argv = []string{"claude"}
		if len(def.Deny) > 0 {
			plan.Argv = append(append(plan.Argv, "--disallowedTools"), def.Deny...)
		}
		// --disallowedTools takes every argument up to the next flag, so it comes first.
		plan.Argv = append(plan.Argv, "--worktree", worktreeName(def, branch), plan.Prompt)
	case harness.KindCodex:
		plan.Argv = []string{"codex", "--worktree", plan.Prompt}
	}
	plan.OpenPulls = openPulls(ctx, s.opts.Repo.MainCheckout, def.ID)
	return plan, nil
}

// InteractivePrompt is the preamble plus the task's prompt for a session
// the person starts. The harness chose the worktree's starting commit, so
// the first step moves to a new branch at the resolved commit.
func InteractivePrompt(def Definition, loc Locations, check CheckResult, ref, branch string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are starting the scheduled task %q (%s) with the person.\n\n", def.Name, def.ID)
	fmt.Fprintf(&b, "First, in this new worktree, run: git switch -c %s %s\nThat puts the work on its own branch at commit %s of %s.\n\n", branch, loc.Commit, loc.Commit, ref)
	writePromptBody(&b, def, loc, check)
	return b.String()
}

// CopyablePrompt is the task's prompt for a session started some other
// way. It has no `git switch` step, so pasting it into a session in the
// main checkout never moves that checkout's branch.
func CopyablePrompt(def Definition, loc Locations, check CheckResult, ref string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are working on the scheduled task %q (%s) with the person. Its check ran at commit %s of %s.\n\n", def.Name, def.ID, loc.Commit, ref)
	writePromptBody(&b, def, loc, check)
	return b.String()
}

func writePromptBody(b *strings.Builder, def Definition, loc Locations, check CheckResult) {
	writeLocations(b, loc, check)
	writeMemory(b, def, loc)
	if len(def.Deny) > 0 {
		fmt.Fprintf(b, "This task must not use these tools: %s.\n\n", strings.Join(def.Deny, ", "))
	}
	fmt.Fprintf(b, "Confirm the task is still needed against the current code. End every commit message with the line %q. If nothing is left to do, say so and stop without opening a pull request.\n\n", def.Tag())
	b.WriteString("Task instructions:\n\n")
	b.WriteString(strings.TrimSpace(def.Prompt))
	b.WriteString("\n")
}

// CopyPrompt renders any open task item's prompt to copy (SPEC-0127 US6).
// It changes nothing.
func (s *Service) CopyPrompt(ctx context.Context, itemID string) (string, error) {
	st, err := s.store.Load()
	if err != nil {
		return "", err
	}
	it, err := st.Item(itemID)
	if err != nil {
		return "", err
	}
	if it.Kind != KindTask || !it.Active() {
		return "", fmt.Errorf("item %s is %s; only an open task item has a prompt", it.ID, it.State)
	}
	ref, commit, def, err := s.currentDefinition(ctx, it.Task)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(def.Prompt) == "" {
		return "", fmt.Errorf("task %q has no prompt", def.ID)
	}
	return CopyablePrompt(def, s.locations(def, commit), CheckResult{Summary: it.Summary, Context: it.Context}, ref), nil
}

// MarkStarted reserves the item for the harness about to launch and
// records a run of the task. It fails when the repository is not trusted or
// the item changed since the plan, for example because it was run.
func (s *Service) MarkStarted(ctx context.Context, plan StartPlan) error {
	release, err := s.lockRun(ctx, 0)
	if errors.Is(err, errLocked) {
		return ErrBusy
	}
	if err != nil {
		return err
	}
	defer func() { _ = release() }()
	if reason := s.untrusted(); reason != "" {
		return errors.New(reason)
	}
	return s.updateItem(ctx, plan.ItemID, func(st *State, it *Item) error {
		if it.State != plan.prior {
			return fmt.Errorf("item %s is now %s; start it again if it still needs you", it.ID, it.State)
		}
		if other := st.ActiveTaskItem(it.Task); other != nil && other.ID != it.ID && other.State != StateAttention {
			return fmt.Errorf("item %s already has this task %s; finish or discard it first", other.ID, other.State)
		}
		it.set(StateStarted, s.opts.Now())
		it.Branch, it.Reason = plan.Branch, ""
		st.Record(RunRecord{Task: it.Task, At: s.opts.Now(), Outcome: OutcomeStarted})
		return nil
	})
}

// UndoStart returns an item to where it was when the harness exited at
// once, for example because it did not trust the folder.
func (s *Service) UndoStart(ctx context.Context, plan StartPlan, reason string) error {
	return s.updateItem(ctx, plan.ItemID, func(st *State, it *Item) error {
		if it.State != StateStarted || it.Branch != plan.Branch {
			return fmt.Errorf("item %s is now %s; it no longer holds this start", it.ID, it.State)
		}
		it.set(plan.prior, s.opts.Now())
		it.Branch, it.Reason = "", reason
		if n := len(st.History); n > 0 && st.History[n-1].Task == it.Task && st.History[n-1].Outcome == OutcomeStarted {
			st.History = st.History[:n-1]
			delete(st.Last, it.Task)
			for i := len(st.History) - 1; i >= 0; i-- {
				if st.History[i].Task == it.Task {
					st.Last[it.Task] = st.History[i]
					break
				}
			}
		}
		return nil
	})
}

var branchSuffix = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}(-[0-9]+)?$`)

// isTaskBranch reports whether branch is rzm/<task>/<date>[-n]. Requiring
// the date keeps flat task `a` from matching module task `a/b`'s branches.
func isTaskBranch(branch, task string) bool {
	rest, ok := strings.CutPrefix(branch, "rzm/"+task+"/")
	return ok && branchSuffix.MatchString(rest)
}

// openPulls lists open pull requests on this task's branches, using gh
// when it is installed. Any failure means none are known.
func openPulls(ctx context.Context, dir, task string) []string {
	if _, err := exec.LookPath("gh"); err != nil || dir == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "pr", "list", "--state", "open", "--limit", "100", "--json", "url,headRefName")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var pulls []struct {
		URL  string `json:"url"`
		Head string `json:"headRefName"`
	}
	if json.Unmarshal(out, &pulls) != nil {
		return nil
	}
	var urls []string
	for _, p := range pulls {
		if isTaskBranch(p.Head, task) {
			urls = append(urls, p.URL)
		}
	}
	return urls
}
