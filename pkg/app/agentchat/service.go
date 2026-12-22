package agentchat

import (
	"context"
	"database/sql"
	"errors"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

var (
	ErrConflict = errors.New("agent chat conflict")
	ErrNotFound = errors.New("agent session not found")
)

// harnessLabels name the agents as chat does.
var harnessLabels = map[harness.Kind]string{harness.KindClaude: "Claude", harness.KindCodex: "Codex", harness.KindAntigravity: "Antigravity"}

// turnedOff refuses a turn for an agent turned off in Settings, in words the
// composer shows as they are.
type turnedOff harness.Kind

func (e turnedOff) Error() string {
	return harnessLabels[harness.Kind(e)] + " is turned off in Settings."
}
func (turnedOff) Unwrap() error { return ErrConflict }

const statusCacheTTL = 30 * time.Second

const defaultSessionStartupTimeout = 60 * time.Second

type statusCacheEntry struct {
	status    harness.Status
	checkedAt time.Time
}

type turnState struct {
	done     chan struct{}
	sendDone chan struct{}
	record   turnRecord
	// The model and effort the turn runs on, from the chat settings at send.
	model  string
	effort string
	// ctx covers the model change and the harness turn. Stop cancels it
	// only before SendTurn, when the harness has no turn to interrupt.
	ctx          context.Context
	cancel       context.CancelFunc
	started      bool
	interrupted  bool
	transportErr error
	// errorShown: the turn already stored an error event a person reads, so
	// its end adds no second one.
	errorShown bool
	assistant  strings.Builder
	// The message item the last delta belonged to; a turn's separate
	// messages, such as a progress note and its answer, become paragraphs.
	assistantItem string
	finalOffset   int
}

type liveSession struct {
	// steering is held from claiming a steer until the harness answers, and
	// while a turn starts: steers go in order, and never into a later turn.
	// Taken before Service.mu.
	steering          sync.Mutex
	stopped           bool
	sendDone          <-chan struct{}
	session           harness.Session
	ready             chan struct{}
	drained           chan struct{}
	starting          bool
	startupCancel     context.CancelFunc
	running           bool
	turn              *turnState
	questions         map[string]chan RespondRequest
	supportsUserInput bool
	child             bool
	stopOnce          sync.Once
	drainOnce         sync.Once
	page              *pageRelay
	// The process's permission mode, fixed at launch.
	permissionMode harness.PermissionMode
	// generation prefixes the process's turn ids in stored events. A process
	// numbers its turns from one, so a chat resumed in a new process would
	// otherwise repeat an earlier turn's id.
	generation string
}

type chatStore interface {
	Close() error
	TaskSession(context.Context, string) (Session, error)
	EnsureTaskSession(context.Context, string, string, harness.Kind, string, harness.PermissionMode) (Session, error)
	CreateSession(context.Context, string, harness.Kind, string, harness.PermissionMode, string) (Session, error)
	GetSession(context.Context, string) (Session, error)
	UpdateSessionHarness(context.Context, string, harness.Kind, string, string) error
	ListSessions(context.Context, int) ([]Session, error)
	AddMessage(context.Context, string, string, string, ...*ViewContext) (Message, error)
	Messages(context.Context, string) ([]Message, error)
	Citation(context.Context, string, string) (Citation, error)
	AddEvent(context.Context, Event) (Event, error)
	EventsAfter(context.Context, string, int64) ([]Event, error)
	SubagentCounts(context.Context, string) (*SubagentCounts, error)
	Tree(context.Context, string) (Tree, error)
	QueueTurn(context.Context, turnRecord, *callerTurn) (turnRecord, []Event, error)
	TurnQueued(context.Context, string) error
	ActivateTurn(context.Context, turnRecord, Session) ([]Event, error)
	MarkDispatched(context.Context, string) error
	BindProviderTurn(context.Context, turnRecord, string) ([]Event, error)
	FinishTurn(context.Context, turnRecord, turnOutcome) ([]Event, string, error)
	ClaimNextTurn(context.Context, string) (turnRecord, []Event, error)
	ClaimSteer(context.Context, string, string) (bool, []Event, error)
	UnclaimSteer(context.Context, string) ([]Event, error)
	ReadSteer(context.Context, string, string) ([]Event, error)
	HasWaitingTurn(context.Context, string) (bool, error)
	QueueRetry(context.Context, string, string) (turnRecord, []Event, error)
	PendingDestinations(context.Context) ([]string, error)
	StopTree(context.Context, string, bool, *callerTurn, map[string]turnOutcome) (stoppedTree, error)
	CreateDelegation(context.Context, newDelegation) (DelegateResult, turnRecord, []Event, error)
	FindDelegation(context.Context, string, string, string) (DelegateResult, error)
	Delegation(context.Context, string, string, bool) (SubagentNode, error)
	AddRequest(context.Context, callerTurn, Event, string) (requestRecord, []Event, error)
	FinishNativeNodes(context.Context, string, string, int64) ([]Event, error)
	LastEventID(context.Context, string) (int64, error)
	PendingHarnessRequests(context.Context, string) ([]string, error)
	ClaimRequest(context.Context, callerTurn, string, RespondRequest, bool) (requestRecord, error)
	FinishRequest(context.Context, requestRecord, RespondRequest, bool) ([]Event, error)
	CancelRequests(context.Context, string, string, ...any) ([]Event, error)
	RecordActivity(context.Context, Event, bool, bool) ([]Event, error)
}

type Service struct {
	ctx          context.Context
	cancel       context.CancelFunc
	store        chatStore
	vaultPath    string
	harnesses    map[harness.Kind]harness.Harness
	broker       *Broker
	mu           sync.Mutex
	eventWriteMu sync.Mutex
	live         map[string]*liveSession
	closing      bool
	workers      sync.WaitGroup
	stopping     map[string]bool
	// Delayed retries of a wake-up turn the harness refused, per session.
	deliveryRetries map[string]int
	// Stop all counts, per session, so a retry can tell it was stopped.
	stopGenerations map[string]int
	// held lists sessions a Stop all stopped. No wake claims work for one
	// until a person or a parent starts a turn on it directly.
	held map[string]bool
	// stopMu guards stopGenerations, so wake can read one without s.mu.
	// Lock order: s.mu, then stopMu.
	stopMu           sync.Mutex
	status           map[harness.Kind]statusCacheEntry
	statusGeneration uint64
	skills           map[harness.Kind]skillsCacheEntry
	skillsInFlight   map[harness.Kind]*skillsCall
	skillsGeneration uint64
	closeOnce        sync.Once
	closeError       error
	transientEventID atomic.Int64
	startupTimeout   time.Duration
	steerTimeout     time.Duration
	pageRelayOrigin  string
	pageTimeout      time.Duration
	// deliveryRetryDelay spaces retries of a refused wake-up turn.
	deliveryRetryDelay time.Duration
	problems           func() []string
}

func NewService(ctx context.Context, vaultPath string, harnesses map[harness.Kind]harness.Harness) (*Service, error) {
	store, err := OpenStore(ctx, vaultPath)
	if err != nil {
		return nil, err
	}
	if err := store.Reconcile(ctx); err != nil {
		_ = store.Close()
		return nil, err
	}
	// Messages a restart left waiting run once the person sends again, not
	// when a subagent's results arrive.
	waiting, err := store.WaitingSessions(ctx)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	held := make(map[string]bool)
	for _, id := range waiting {
		held[id] = true
	}
	serviceCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	return &Service{
		ctx: serviceCtx, cancel: cancel, store: store, vaultPath: vaultPath,
		harnesses: harnesses, broker: NewBroker(), live: make(map[string]*liveSession), stopping: make(map[string]bool),
		deliveryRetries: make(map[string]int), stopGenerations: make(map[string]int), held: held,
		status:         make(map[harness.Kind]statusCacheEntry),
		skills:         make(map[harness.Kind]skillsCacheEntry),
		skillsInFlight: make(map[harness.Kind]*skillsCall),
		startupTimeout: defaultSessionStartupTimeout, steerTimeout: 10 * time.Second, pageTimeout: 20 * time.Second,
		deliveryRetryDelay: 10 * time.Second,
	}, nil
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closing = true
		live := make([]*liveSession, 0, len(s.live))
		for _, item := range s.live {
			live = append(live, item)
		}
		s.live = make(map[string]*liveSession)
		s.mu.Unlock()
		for _, item := range live {
			if item.startupCancel != nil {
				item.startupCancel()
			}
		}
		var errs []error
		for _, item := range live {
			if err := stopLiveSession(item); err != nil {
				errs = append(errs, err)
			}
		}
		s.cancel()
		s.workers.Wait()
		s.broker.Close()
		if err := s.store.Close(); err != nil {
			errs = append(errs, err)
		}
		s.closeError = errors.Join(errs...)
	})
	return s.closeError
}

func (s *Service) Settings(ctx context.Context) (SettingsResponse, error) {
	settings, err := LoadSettings(vaultconfig.FromContext(s.ctx))
	if err != nil {
		return SettingsResponse{}, err
	}
	return settingsResponse(settings, s.harnessStatuses(ctx)), nil
}

// SaveChoice stores the composer's choice; see the package function.
func (s *Service) SaveChoice(ctx context.Context, settings Settings) (SettingsResponse, error) {
	saved, err := SaveChoice(vaultconfig.FromContext(s.ctx), settings)
	if err != nil {
		return SettingsResponse{}, err
	}
	return settingsResponse(saved, s.harnessStatuses(ctx)), nil
}

func resolveHarness(settings Settings, statuses []HarnessStatus) ResolvedHarness {
	byKind := make(map[harness.Kind]Status, len(statuses))
	for _, item := range statuses {
		byKind[item.Kind] = item.Status
	}
	resolved := ResolvedHarness{Reason: "none available"}
	if settings.Harness != "" && !settings.Harnesses[settings.Harness].Disabled {
		resolved = ResolvedHarness{Harness: settings.Harness, Reason: "configured"}
	} else {
		for _, kind := range harnessOrder {
			if status, ok := byKind[kind]; ok && status.Installed && status.LoggedIn && !settings.Harnesses[kind].Disabled {
				resolved = ResolvedHarness{Harness: kind, Reason: "first available"}
				break
			}
		}
	}
	if resolved.Harness != "" {
		status := byKind[resolved.Harness]
		resolved.Model = effectiveModel(settings.Harnesses[resolved.Harness].Model, status.Installed, status.Models)
	}
	return resolved
}

// effectiveModel is the model a turn runs, empty for the harness's default. A
// stale or mistyped model falls back to the default, but only against a model
// list: a harness that reported none, because its probe failed or it reported
// no account, keeps the configured model.
func effectiveModel(model string, installed bool, offered []harness.ModelOption) string {
	if !installed {
		return ""
	}
	if len(offered) == 0 || slices.ContainsFunc(offered, func(option harness.ModelOption) bool { return option.ID == model }) {
		return model
	}
	return ""
}

// turnModel is the model and effort a turn runs, as concrete values wherever
// the harness reports them: the configured model or else the harness default,
// and the configured effort when that model offers it or else its default.
func turnModel(configured HarnessSettings, status harness.Status) (string, string) {
	if !status.Installed {
		// Not probed yet, or missing so the start fails anyway: the saved
		// choice came from an offered list.
		return configured.Model, configured.Effort
	}
	model := effectiveModel(configured.Model, status.Installed, status.Models)
	var option *harness.ModelOption
	for i := range status.Models {
		if status.Models[i].ID == model || model == "" && status.Models[i].Default {
			option = &status.Models[i]
			break
		}
	}
	if option == nil {
		return model, configured.Effort
	}
	effort := configured.Effort
	if effort != "" && len(option.Efforts) > 0 && !slices.Contains(option.Efforts, effort) {
		effort = ""
	}
	if effort == "" {
		effort = option.DefaultEffort
	}
	return option.ID, effort
}

// CreateSession creates a chat on the resolved agent. A submission id names
// the send the chat is for, so a retry returns the chat already created.
func (s *Service) CreateSession(ctx context.Context, title string, submission ...string) (SessionResponse, error) {
	id := ""
	if len(submission) > 0 {
		id = submission[0]
	}
	if err := validateClientSubmissionID(id); err != nil {
		return SessionResponse{}, err
	}
	return s.createRoot(ctx, title, id, "")
}

// GetTaskSession returns the active private chat for taskID, or ErrNotFound when none exists.
func (s *Service) GetTaskSession(ctx context.Context, taskID string) (SessionResponse, error) {
	if strings.TrimSpace(taskID) == "" {
		return SessionResponse{}, errors.New("task id is required")
	}
	session, err := s.store.TaskSession(ctx, taskID)
	if err != nil {
		return SessionResponse{}, sessionError(err)
	}
	return s.GetSession(ctx, session.ID)
}

func (s *Service) EnsureTaskSession(ctx context.Context, taskID, title string) (SessionResponse, error) {
	if strings.TrimSpace(taskID) == "" {
		return SessionResponse{}, errors.New("task id is required")
	}
	// A stored chat remains readable even when no harness is available.
	session, err := s.store.TaskSession(ctx, taskID)
	if err == nil {
		return s.GetSession(ctx, session.ID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SessionResponse{}, err
	}
	return s.createRoot(ctx, title, "", taskID)
}

func (s *Service) createRoot(ctx context.Context, title, id, taskID string) (SessionResponse, error) {
	settings, err := s.Settings(ctx)
	if err != nil {
		return SessionResponse{}, err
	}
	kind := settings.Resolved.Harness
	if kind == "" {
		return SessionResponse{}, errors.New("no installed and logged-in harness is available")
	}
	mode := settings.Settings.Harnesses[kind].PermissionMode
	if taskID != "" {
		session, err := s.store.EnsureTaskSession(ctx, taskID, title, kind, settings.Resolved.Model, mode)
		if err != nil {
			return SessionResponse{}, err
		}
		return s.GetSession(ctx, session.ID)
	}
	session, err := s.store.CreateSession(ctx, title, kind, settings.Resolved.Model, mode, id)
	if err == nil && id != "" {
		// A retry can return a chat whose first turn is running or delegated.
		session.TurnRunning = s.turnRunning(session.ID)
		session.Subagents, err = s.store.SubagentCounts(ctx, session.ID)
	}
	return SessionResponse{Session: session}, err
}

func (s *Service) GetSession(ctx context.Context, id string) (SessionResponse, error) {
	session, err := s.store.GetSession(ctx, id)
	if err != nil {
		return SessionResponse{}, sessionError(err)
	}
	if session.Role == rootRole {
		session.Subagents, err = s.store.SubagentCounts(ctx, id)
		if err != nil {
			return SessionResponse{}, err
		}
	}
	messages, err := s.store.Messages(ctx, id)
	if err != nil {
		return SessionResponse{}, err
	}
	events, err := s.store.EventsAfter(ctx, id, 0)
	// Read last: a turn that ends meanwhile then shows as ended, not as
	// running beside its own last event.
	session.TurnRunning = s.turnRunning(id)
	return SessionResponse{Session: session, Messages: messages, Events: events}, err
}

func (s *Service) ListSessions(ctx context.Context) ([]Session, error) {
	sessions, err := s.store.ListSessions(ctx, 50)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].TurnRunning = s.turnRunning(sessions[i].ID)
		sessions[i].Subagents, err = s.store.SubagentCounts(ctx, sessions[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return sessions, nil
}

func (s *Service) DeleteSession(ctx context.Context, sessionID string) error {
	return s.stopTree(ctx, sessionID, true, nil)
}

func (s *Service) CheckSession(ctx context.Context, id string) error {
	_, err := s.store.GetSession(ctx, id)
	return sessionError(err)
}

func (s *Service) Tree(ctx context.Context, rootID string) (Tree, error) {
	tree, err := s.store.Tree(ctx, rootID)
	return tree, sessionError(err)
}

func (s *Service) EventsAfter(ctx context.Context, sessionID string, afterID int64) ([]Event, error) {
	return s.store.EventsAfter(ctx, sessionID, afterID)
}

func (s *Service) Subscribe(sessionID string) (<-chan Event, func()) {
	return s.broker.Subscribe(sessionID)
}

func (s *Service) turnRunning(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live[sessionID] != nil && s.live[sessionID].running
}

func sessionError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func stopLiveSession(live *liveSession) error {
	live.page.close()
	if live.startupCancel != nil {
		live.startupCancel()
	}
	<-live.ready
	var err error
	if live.session != nil {
		live.stopOnce.Do(func() { err = live.session.Stop() })
	}
	<-live.drained
	return err
}

func (s *Service) failStartup(sessionID string, live *liveSession) {
	s.mu.Lock()
	if s.live[sessionID] == live {
		delete(s.live, sessionID)
	}
	live.page.close()
	live.starting = false
	close(live.ready)
	live.drainOnce.Do(func() { close(live.drained) })
	s.mu.Unlock()
}

func (s *Service) failStartedSession(sessionID string, live *liveSession) {
	s.mu.Lock()
	if s.live[sessionID] == live {
		delete(s.live, sessionID)
	}
	live.page.close()
	live.starting = false
	close(live.ready)
	s.mu.Unlock()
	live.stopOnce.Do(func() { _ = live.session.Stop() })
	live.drainOnce.Do(func() { close(live.drained) })
}
