package tasks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// TaskStatus describes one task for `rzm tasks status`.
type TaskStatus struct {
	Scheduled bool          `json:"scheduled"`
	Local     *LocalVersion `json:"local,omitempty"`
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Scope     string        `json:"scope"`
	Every     string        `json:"every"`
	// Schedule describes a wall-clock schedule; Every is then empty.
	Schedule   string     `json:"schedule,omitempty"`
	Mode       Mode       `json:"mode"`
	ModeSource string     `json:"modeSource"`
	LastRun    *RunRecord `json:"lastRun,omitempty"`
	LastTagged *Tagged    `json:"lastTagged,omitempty"`
	NextDue    time.Time  `json:"nextDue,omitzero"`
	Due        bool       `json:"due"`
	// NextAt is when the task is or next comes due (now for an `every`
	// task that never ran); Timezone names the zone of a scheduled slot.
	NextAt   time.Time `json:"nextAt,omitzero"`
	Timezone string    `json:"timezone,omitempty"`
	// BlockedBy is why the task is not running, as a stable code
	// (BlockedNotRunHere, ...), or empty.
	BlockedBy string `json:"blockedBy,omitempty"`
	Item      *Item  `json:"item,omitempty"`
	Tokens    int64  `json:"tokensLast30Days,omitempty"`
	// CheckOnly marks a task with no prompt: its items cannot be run,
	// started, or copied, only handled by hand.
	CheckOnly bool `json:"checkOnly,omitempty"`
	// Land and Writes are the task's landing (SPEC-0127 US12). ModeSource
	// "approval" means a widened landing waits for `rzm tasks approve`.
	Land   string   `json:"land"`
	Writes []string `json:"writes,omitempty"`
}

// Report is the whole `rzm tasks status` result.
type Report struct {
	DefaultLand string    `json:"defaultLand,omitempty"`
	AllowPush   bool      `json:"allowPush,omitempty"`
	PushEnabled bool      `json:"pushEnabled,omitempty"`
	Ref         string    `json:"ref,omitempty"`
	Commit      string    `json:"commit,omitempty"`
	RefError    string    `json:"refError,omitempty"`
	FetchedAt   time.Time `json:"fetchedAt,omitzero"`
	Paused      bool      `json:"paused"`
	// PausedUntil is when a timed pause ends.
	PausedUntil time.Time `json:"pausedUntil,omitzero"`
	// RunHere reports whether the person runs this repository's scheduled
	// tasks on this machine.
	RunHere bool `json:"runHere"`
	// Fetch is the latest fetch of the primary ref's remote.
	Fetch     *FetchStatus `json:"fetch,omitempty"`
	Untrusted string       `json:"untrusted,omitempty"`
	PassError *PassError   `json:"lastPassError,omitempty"`
	// MergeWarning says when the repository's squash merges drop task tags,
	// so team tasks would not see teammates' merged runs.
	MergeWarning string       `json:"mergeWarning,omitempty"`
	StateDir     string       `json:"stateDir"`
	Tasks        []TaskStatus `json:"tasks"`
	Problems     []Problem    `json:"problems,omitempty"`

	// TokenCap is the person's daily token cap here and today's use.
	TokenCap *TokenCap `json:"tokenCap,omitempty"`
}

func (s *Service) SetDefaultLand(ctx context.Context, land string) error {
	s.landMu.Lock()
	defer s.landMu.Unlock()
	if err := repoconfig.SaveLocalTasksDefaultLand(ctx, s.opts.Repo.MainCheckout, land); err != nil {
		return err
	}
	s.opts.Config.DefaultLand = land
	return nil
}

// TaskDefinitionSummary prefers the scheduled revision over any local draft.
func (s *Service) TaskDefinitionSummary(ctx context.Context, taskID string) (path, ref, content string, err error) {
	if !ValidID(taskID) {
		return "", "", "", fmt.Errorf("invalid task id %q", taskID)
	}
	base := TasksDir + "/" + taskID
	if module, name, ok := strings.Cut(taskID, "/"); ok {
		base = assetroots.ModuleDir(module, assetroots.Tasks) + "/" + name
	}
	ref, commit, resolveErr := s.opts.Repo.ResolvePrimary(ctx, s.opts.Config.PrimaryRef)
	if resolveErr == nil {
		files, err := s.opts.Repo.TaskFiles(ctx, commit)
		if err != nil {
			return "", "", "", err
		}
		for _, file := range files {
			if file == base+".yml" || file == base+".yaml" {
				raw, err := s.opts.Repo.ShowFile(ctx, commit, file)
				return file, ref, strings.ToValidUTF8(string(raw[:min(len(raw), 4096)]), ""), err
			}
		}
	} else if !errors.Is(resolveErr, ErrNoPrimaryRef) {
		return "", "", "", resolveErr
	}
	if s.opts.Checkout == "" {
		return "", "", "", os.ErrNotExist
	}
	path, err = gitOutput(ctx, s.opts.Checkout, "ls-files", "--cached", "--others", "--exclude-standard", "--", base+".yml", base+".yaml")
	if err != nil {
		return "", "", "", err
	}
	if path == "" {
		return "", "", "", fmt.Errorf("task %q: %w", taskID, os.ErrNotExist)
	}
	if path != base+".yml" && path != base+".yaml" {
		return "", "", "", fmt.Errorf("ambiguous local task %q", taskID)
	}
	root, err := os.OpenRoot(s.opts.Checkout)
	if err != nil {
		return "", "", "", err
	}
	defer root.Close()
	info, err := root.Lstat(path)
	if err != nil {
		return "", "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", "", fmt.Errorf("expected a regular task file")
	}
	file, err := root.Open(path)
	if err != nil {
		return "", "", "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 4096))
	return path, ref, strings.ToValidUTF8(string(raw), ""), err
}

// Status reports every task's mode, last run, and next due time. It reads
// only; announcements and runs happen in RunDue.
func (s *Service) Status(ctx context.Context) (Report, error) {
	st, err := s.store.Load()
	if err != nil {
		return Report{}, err
	}
	now := s.opts.Now()
	report := Report{Paused: st.PausedAt(now), Fetch: st.Fetch, Untrusted: s.untrusted(), PassError: st.PassError, StateDir: s.stateDir, Tasks: []TaskStatus{}}
	if report.Paused {
		report.PausedUntil = st.PausedUntil
	}
	// An unreadable user configuration is a problem to show, not a reason
	// to hide every task.
	machine, err := s.MachineSettings()
	zone, warning := s.personZone(machine)
	if err != nil {
		warning = "your user configuration could not be read, so tasks do not run on this machine: " + err.Error()
	}
	s.landMu.Lock()
	report.DefaultLand = s.opts.Config.DefaultLand
	s.landMu.Unlock()
	report.AllowPush = s.opts.Config.AllowPush
	report.PushEnabled = machine.Repository.Push
	report.RunHere = machine.Repository.RunHere
	report.TokenCap = todayTokens(&st, machine.Repository.DailyTokenCap, now)
	if t, ok := s.opts.Repo.FetchedAt(); ok {
		report.FetchedAt = t
	}
	ref, commit, err := s.opts.Repo.ResolvePrimary(ctx, s.opts.Config.PrimaryRef)
	report.Ref, report.Commit = ref, commit
	if err != nil {
		report.RefError = err.Error()
		if err := s.addLocalTasks(ctx, &report, nil); err != nil {
			return report, err
		}
		return report, nil
	}
	defs, problems, err := LoadDefinitions(ctx, s.opts.Repo, commit)
	if err != nil {
		return report, err
	}
	report.Problems = problems
	if warning != "" {
		report.Problems = append(report.Problems, Problem{Path: "user configuration", Message: warning})
	}
	tagged := s.lastTagged(ctx, ref, defs)
	for _, def := range defs {
		mode, source := st.ResolveMode(def.ID, s.opts.Config.DefaultMode)
		if m := st.landingMode(def.ID, mode); m != mode {
			mode, source = m, "approval"
		}
		ts := TaskStatus{Scheduled: true, ID: def.ID, Name: def.Name, Scope: def.Scope, Every: def.Every, Mode: mode, ModeSource: source, LastTagged: tagged[def.ID], CheckOnly: strings.TrimSpace(def.Prompt) == "", Land: def.Land, Writes: def.Writes}
		if len(def.Schedule) > 0 {
			ts.Schedule = def.Schedule.String()
		}
		if last, ok := st.LastRun(def.ID); ok {
			ts.LastRun = &last
		}
		d, blocked := taskDue(&st, def, tagged[def.ID], now, zone, s.opts.Config.DefaultMode)
		ts.NextDue, ts.Due, ts.Timezone = d.due.At, d.due.Now, d.due.Zone
		ts.NextAt = d.due.At
		if d.due.Now && ts.NextAt.IsZero() {
			ts.NextAt = now
		}
		if blocked == "" && requirementsBlocked(ts.LastRun) {
			blocked = BlockedRequires
		}
		if blocked == "" && capBlocks(report.TokenCap, mode, def) {
			blocked = BlockedTokenCap
		}
		ts.BlockedBy = blockedBy(report, blocked)
		if it := st.ActiveTaskItem(def.ID); it != nil {
			copy := *it
			ts.Item = &copy
		}
		ts.Tokens = st.TokensLast30Days(def.ID, now)
		report.Tasks = append(report.Tasks, ts)
	}
	for _, def := range defs {
		if def.Scope == ScopeTeam {
			report.MergeWarning = s.cachedMergeWarning(ctx, now)
			break
		}
	}
	if err := s.addLocalTasks(ctx, &report, defs); err != nil {
		return report, err
	}
	return report, nil
}

// blockedBy is the first reason a task does not run: the repository's
// (untrusted, not run here, paused) before the task's own.
func blockedBy(r Report, own string) string {
	switch {
	case r.Untrusted != "":
		return BlockedUntrusted
	case !r.RunHere:
		return BlockedNotRunHere
	case r.Paused:
		return BlockedPaused
	}
	return own
}

// mergeWarningTTL bounds how often one Service asks GitHub for the squash
// setting; the Tasks page polls Status, and gh can take seconds.
const mergeWarningTTL = 10 * time.Minute

// readMergeWarning is mergeWarning; tests replace it.
var readMergeWarning = mergeWarning

func (s *Service) cachedMergeWarning(ctx context.Context, now time.Time) string {
	s.merge.mu.Lock()
	defer s.merge.mu.Unlock()
	if s.merge.at.IsZero() || now.Sub(s.merge.at) >= mergeWarningTTL {
		s.merge.value, s.merge.at = readMergeWarning(ctx, s.opts.Repo.MainCheckout), now
	}
	return s.merge.value
}

// mergeWarning reads the GitHub repository's squash setting with gh, when
// it is installed. Only a squash message built from the commit messages
// keeps the task tag; any failure means nothing is known.
func mergeWarning(ctx context.Context, dir string) string {
	if _, err := exec.LookPath("gh"); err != nil || dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "api", "repos/{owner}/{repo}", "--jq", "[.allow_squash_merge, .squash_merge_commit_message] | @tsv")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) == 2 && fields[0] == "true" && fields[1] != "COMMIT_MESSAGES" {
		return fmt.Sprintf("squash merges use %s as the commit message, which drops the %s line, so teammates' merged runs will not reset team tasks; set the squash message to the commit messages", fields[1], TagKey)
	}
	return ""
}

// Inbox lists the items the person should see now.
func (s *Service) Inbox() ([]Item, error) {
	st, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	now := s.opts.Now()
	items := []Item{}
	for _, it := range st.Items {
		if it.Visible(now) {
			items = append(items, it)
		}
	}
	return items, nil
}
