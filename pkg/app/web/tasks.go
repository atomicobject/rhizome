package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/app/tasks"
)

// TasksAPI is the part of the scheduled-tasks service the Tasks page
// (SPEC-0127 US8), the Desktop host stream, and the runtime's due-task
// check (SPEC-0104 US7) use. *tasks.Service implements it.
type TasksAPI interface {
	SetDefaultLand(ctx context.Context, land string) error
	TaskDefinitionSummary(ctx context.Context, taskID string) (string, string, string, error)
	Status(ctx context.Context) (tasks.Report, error)
	LiveState(ctx context.Context) (tasks.LiveState, error)
	Runs(task string) ([]tasks.RunView, error)
	RunDetail(id string, after int64) (tasks.RunDetail, error)
	PrecheckRun(ctx context.Context, itemID string) error
	RequestRun(ctx context.Context, task string) (string, error)
	PrecheckTest(ctx context.Context, taskID string) (tasks.TestSource, error)
	RecordTestLaunchError(ctx context.Context, taskID, reason string) error
	Snooze(ctx context.Context, itemID string, until time.Time) error
	Skip(ctx context.Context, itemID string) error
	Discard(ctx context.Context, itemID string) error
	Done(ctx context.Context, itemID string) error
	SetMode(ctx context.Context, task, mode string) error
	SetPaused(ctx context.Context, paused bool) error
	PauseUntil(ctx context.Context, until time.Time) error
	RecordLaunchError(ctx context.Context, itemID, reason string) error
	CopyPrompt(ctx context.Context, itemID string) (string, error)
	HostStatus(ctx context.Context) (tasks.HostStatus, error)
	NextDueAt(ctx context.Context) (time.Time, bool, error)
	RunLockHeld() bool
	Stop(ctx context.Context, wait time.Duration) (bool, error)
}

var (
	taskRunIDPattern  = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)
	taskItemIDPattern = regexp.MustCompile(`^[0-9]{1,18}$`)
)

// launchTaskRun starts `rzm tasks run <item>` detached in the vault, the
// way the runtime starts `rzm tasks run-due`.
func launchTaskRun(vaultPath, itemID string) (*appruntime.Detached, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return appruntime.StartDetachedTo(nil, exe, vaultPath, "tasks", "run", itemID)
}

func launchTaskTest(vaultPath, file string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return appruntime.StartDetached(exe, vaultPath, "tasks", "run", "--file", file)
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	if s.cfg.TasksOpener == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("tasks unavailable"))
		return
	}
	// Split the escaped path so a qualified task id sent as `a%2Fb` stays
	// one segment.
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.EscapedPath(), "/api/tasks"), "/"), "/")
	if parts[0] == "" {
		parts = nil
	}
	for i, part := range parts {
		unescaped, err := url.PathUnescape(part)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		parts[i] = unescaped
	}
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	var serve func(TasksAPI)
	switch {
	case len(parts) == 0 && get:
		serve = func(api TasksAPI) { s.serveTasksStatus(w, r, api) }
	case len(parts) == 1 && parts[0] == "state" && get:
		serve = func(api TasksAPI) {
			state, err := api.LiveState(r.Context())
			writeTasksResult(w, state, err)
		}
	case len(parts) == 1 && parts[0] == "runs" && get:
		task := r.URL.Query().Get("task")
		if task != "" && !tasks.ValidID(task) {
			writeError(w, http.StatusBadRequest, errors.New("a valid task id is required"))
			return
		}
		serve = func(api TasksAPI) {
			runs, err := api.Runs(task)
			if runs == nil {
				runs = []tasks.RunView{}
			}
			writeTasksResult(w, map[string]any{"runs": runs}, err)
		}
	case len(parts) == 2 && parts[0] == "runs" && get:
		id := parts[1]
		if !taskRunIDPattern.MatchString(id) {
			writeError(w, http.StatusBadRequest, errors.New("invalid run id"))
			return
		}
		after, err := parseTasksAfter(r.URL.Query().Get("after"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		serve = func(api TasksAPI) {
			detail, err := api.RunDetail(id, after)
			if errors.Is(err, tasks.ErrRunNotFound) || errors.Is(err, os.ErrNotExist) {
				writeError(w, http.StatusNotFound, fmt.Errorf("run %s not found", id))
				return
			}
			writeTasksResult(w, detail, err)
		}
	case len(parts) == 3 && parts[0] == "items" && parts[2] == "prompt" && get:
		itemID := parts[1]
		if !taskItemIDPattern.MatchString(itemID) {
			writeError(w, http.StatusBadRequest, errors.New("invalid item id"))
			return
		}
		serve = func(api TasksAPI) {
			prompt, err := api.CopyPrompt(r.Context(), itemID)
			if err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"prompt": prompt})
		}
	case len(parts) == 3 && parts[0] == "items" && post:
		itemID, action := parts[1], parts[2]
		if !taskItemIDPattern.MatchString(itemID) {
			writeError(w, http.StatusBadRequest, errors.New("invalid item id"))
			return
		}
		serve = s.taskItemAction(w, r, itemID, action)
	case post && (len(parts) == 2 && parts[0] == "run" || len(parts) == 3 && parts[0] == "tasks" && parts[2] == "run"):
		// Run now: `run/<task>` is the Tasks page's, `tasks/<task>/run` Desktop's.
		task := parts[1]
		if !tasks.ValidID(task) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task id"))
			return
		}
		serve = func(api TasksAPI) {
			itemID, err := api.RequestRun(r.Context(), task)
			if err != nil {
				writeError(w, http.StatusConflict, err)
				return
			}
			s.launchItemRun(w, r.Context(), api, itemID)
		}
	case len(parts) == 2 && parts[0] == "tests" && post:
		task := parts[1]
		if !tasks.ValidID(task) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task id"))
			return
		}
		serve = func(api TasksAPI) {
			source, err := api.PrecheckTest(r.Context(), task)
			if err != nil {
				code := http.StatusBadRequest
				if errors.Is(err, tasks.ErrBusy) {
					code = http.StatusConflict
				}
				writeError(w, code, err)
				return
			}
			launchedAt := time.Now().UTC()
			launch := s.tasksTestLaunch
			if launch == nil {
				launch = launchTaskTest
			}
			if err := launch(s.cfg.VaultPath, source.File); err != nil {
				_ = api.RecordTestLaunchError(r.Context(), task, err.Error())
				writeError(w, http.StatusInternalServerError, fmt.Errorf("start task test: %w", err))
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"launchedAt": launchedAt.Format(time.RFC3339Nano), "sourceCheckout": source.Checkout})
		}
	case len(parts) == 1 && parts[0] == "default-land" && post:
		var req struct {
			DefaultLand *string `json:"defaultLand"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DefaultLand == nil {
			writeError(w, http.StatusBadRequest, errors.New("defaultLand is required"))
			return
		}
		serve = func(api TasksAPI) { writeTasksAction(w, api.SetDefaultLand(r.Context(), *req.DefaultLand)) }
	case len(parts) == 2 && parts[0] == "chat" && get:
		task := parts[1]
		if !tasks.ValidID(task) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task id"))
			return
		}
		if s.agentService == nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("agent unavailable"))
			return
		}
		serve = func(_ TasksAPI) {
			resp, err := s.agentService.GetTaskSession(r.Context(), task)
			if err != nil {
				writeAgentError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
		}
	case len(parts) == 2 && parts[0] == "chat" && post:
		task := parts[1]
		if !tasks.ValidID(task) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task id"))
			return
		}
		if s.agentService == nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("agent unavailable"))
			return
		}
		serve = func(api TasksAPI) {
			title := task
			if report, err := api.Status(r.Context()); err == nil {
				for _, entry := range report.Tasks {
					if entry.ID == task && strings.TrimSpace(entry.Name) != "" {
						title = entry.Name
						break
					}
				}
			}
			resp, err := s.agentService.EnsureTaskSession(r.Context(), task, title)
			if err != nil {
				writeAgentError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
		}
	case len(parts) == 2 && parts[0] == "modes" && post:
		task := parts[1]
		if !tasks.ValidID(task) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task id"))
			return
		}
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		serve = func(api TasksAPI) { writeTasksAction(w, api.SetMode(r.Context(), task, req.Mode)) }
	case len(parts) == 1 && parts[0] == "pause" && post:
		var req struct {
			Until *time.Time `json:"until"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, errors.New(`pause takes no body or {"until": RFC3339}`))
			return
		}
		serve = func(api TasksAPI) {
			if req.Until == nil {
				writeTasksAction(w, api.SetPaused(r.Context(), true))
				return
			}
			writeTasksAction(w, api.PauseUntil(r.Context(), *req.Until))
		}
	case len(parts) == 1 && parts[0] == "resume" && post:
		serve = func(api TasksAPI) { writeTasksAction(w, api.SetPaused(r.Context(), false)) }
	case len(parts) == 1 && parts[0] == "host" && get:
		serve = func(api TasksAPI) { s.serveTaskHost(w, r, api) }
	case len(parts) == 2 && parts[0] == "host" && parts[1] == "drain" && post:
		serve = func(api TasksAPI) { s.drainTaskHost(w, r, api) }
	case len(parts) == 1 && parts[0] == "stop" && post:
		serve = func(api TasksAPI) {
			stopped, err := s.stopTaskRun(r.Context(), api)
			writeTasksResult(w, map[string]bool{"stopped": stopped}, err)
		}
	case len(parts) == 1 && parts[0] == "machine" && post:
		var req struct {
			RunHere *bool `json:"runHere"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RunHere == nil {
			writeError(w, http.StatusBadRequest, errors.New(`machine needs {"runHere": bool}`))
			return
		}
		serve = func(api TasksAPI) { s.setTaskMachine(w, r, api, *req.RunHere) }
	case get || post:
		writeError(w, http.StatusNotFound, errors.New("unknown tasks route"))
		return
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	if serve == nil {
		return
	}
	api, err := s.cfg.TasksOpener(r.Context(), s.cfg.VaultPath)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	serve(api)
}

// serveTasksStatus answers the status report. Inside a runtime it also
// knows whether a Desktop host holds it: with tasks on for this machine and
// no host stream, a scheduled task that could otherwise run is blocked by
// no-host. The CLI cannot know, so its report never says so.
func (s *Server) serveTasksStatus(w http.ResponseWriter, r *http.Request, api TasksAPI) {
	report, err := api.Status(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if report.RunHere && !s.cfg.TaskHosts.Held() {
		report.Tasks = slices.Clone(report.Tasks)
		for i := range report.Tasks {
			if t := &report.Tasks[i]; t.Scheduled && t.BlockedBy == "" {
				t.BlockedBy = tasks.BlockedNoHost
			}
		}
	}
	writeJSON(w, http.StatusOK, report)
}

// taskItemAction validates an item action's request and returns how to
// serve it, or writes the error and returns nil.
func (s *Server) taskItemAction(w http.ResponseWriter, r *http.Request, itemID, action string) func(TasksAPI) {
	ctx := r.Context()
	switch action {
	case "run":
		return func(api TasksAPI) { s.launchItemRun(w, ctx, api, itemID) }
	case "snooze":
		var req struct {
			Until time.Time `json:"until"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Until.IsZero() {
			writeError(w, http.StatusBadRequest, errors.New(`snooze needs {"until": RFC3339}`))
			return nil
		}
		return func(api TasksAPI) { writeTasksAction(w, api.Snooze(ctx, itemID, req.Until)) }
	case "skip":
		return func(api TasksAPI) { writeTasksAction(w, api.Skip(ctx, itemID)) }
	case "discard":
		return func(api TasksAPI) { writeTasksAction(w, api.Discard(ctx, itemID)) }
	case "done":
		return func(api TasksAPI) { writeTasksAction(w, api.Done(ctx, itemID)) }
	}
	writeError(w, http.StatusNotFound, fmt.Errorf("unknown item action %q", action))
	return nil
}

// launchItemRun starts an item's run in a separate process and answers with
// when it launched and which item it runs. Prechecking and starting hold the
// runtime's dispatch lock (TaskHosts.Launch), so a second request before the
// first run takes the run lock answers 409 instead of starting another.
func (s *Server) launchItemRun(w http.ResponseWriter, ctx context.Context, api TasksAPI, itemID string) {
	launchedAt := time.Now().UTC()
	launch := s.tasksLaunch
	if launch == nil {
		launch = launchTaskRun
	}
	var spawnErr error
	err := s.cfg.TaskHosts.Launch(func() (*appruntime.Detached, error) {
		if err := api.PrecheckRun(ctx, itemID); err != nil {
			return nil, err
		}
		launchedAt = time.Now().UTC()
		child, err := launch(s.cfg.VaultPath, itemID)
		spawnErr = err
		return child, err
	})
	switch {
	case spawnErr != nil:
		_ = api.RecordLaunchError(ctx, itemID, spawnErr.Error())
		writeError(w, http.StatusInternalServerError, fmt.Errorf("start task run: %w", spawnErr))
		return
	case err != nil:
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"launchedAt": launchedAt.Format(time.RFC3339Nano), "item": itemID})
}

func parseTasksAfter(raw string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	after, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || after < 0 {
		return 0, errors.New("after must be a non-negative integer")
	}
	return after, nil
}

func writeTasksResult(w http.ResponseWriter, payload any, err error) {
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// writeTasksAction answers an item, mode, or pause action. Its errors are
// the person's to fix (an item in the wrong state, an unknown mode), except
// a run in progress.
func writeTasksAction(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, struct{}{})
	case errors.Is(err, tasks.ErrBusy):
		writeError(w, http.StatusConflict, err)
	default:
		writeError(w, http.StatusBadRequest, err)
	}
}
