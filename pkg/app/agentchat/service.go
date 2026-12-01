package agentchat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

var harnessLabels = map[harness.Kind]string{harness.KindClaude: "Claude Code", harness.KindCodex: "Codex", harness.KindAntigravity: "Antigravity"}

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
	// The model and effort the turn runs on, from the chat settings at send.
	model  string
	effort string
	// ctx covers the model change and the harness turn. Stop cancels it
	// only before SendTurn, when the harness has no turn to interrupt.
	ctx         context.Context
	cancel      context.CancelFunc
	started     bool
	interrupted bool
	assistant   strings.Builder
	// The message item the last delta belonged to; a turn's separate
	// messages, such as a progress note and its answer, become paragraphs.
	assistantItem string
}

type liveSession struct {
	session       harness.Session
	ready         chan struct{}
	drained       chan struct{}
	starting      bool
	startupCancel context.CancelFunc
	running       bool
	turn          *turnState
	pending       map[string]struct{}
	stopOnce      sync.Once
	drainOnce     sync.Once
	page          *pageRelay
	// The process's permission mode, fixed at launch.
	permissionMode harness.PermissionMode
	// generation prefixes the process's turn ids in stored events. A process
	// numbers its turns from one, so a chat resumed in a new process would
	// otherwise repeat an earlier turn's id.
	generation string
}

type chatStore interface {
	Close() error
	CreateSession(context.Context, string, harness.Kind, string) (Session, error)
	GetSession(context.Context, string) (Session, error)
	UpdateSessionHarness(context.Context, string, harness.Kind, string, string) error
	ListSessions(context.Context, int) ([]Session, error)
	ArchiveSession(context.Context, string) error
	AddMessage(context.Context, string, string, string, ...*ViewContext) (Message, error)
	Messages(context.Context, string) ([]Message, error)
	AddEvent(context.Context, Event) (Event, error)
	EventsAfter(context.Context, string, int64) ([]Event, error)
}

type Service struct {
	ctx              context.Context
	cancel           context.CancelFunc
	store            chatStore
	vaultPath        string
	harnesses        map[harness.Kind]harness.Harness
	broker           *Broker
	mu               sync.Mutex
	eventWriteMu     sync.Mutex
	live             map[string]*liveSession
	status           map[harness.Kind]statusCacheEntry
	statusGeneration uint64
	skills           map[harness.Kind]skillsCacheEntry
	skillsInFlight   map[harness.Kind]*skillsCall
	skillsGeneration uint64
	closeOnce        sync.Once
	closeError       error
	transientEventID atomic.Int64
	startupTimeout   time.Duration
	pageRelayOrigin  string
	pageTimeout      time.Duration
	problems         func() []string
}

func NewService(ctx context.Context, vaultPath string, harnesses map[harness.Kind]harness.Harness) (*Service, error) {
	store, err := OpenStore(ctx, vaultPath)
	if err != nil {
		return nil, err
	}
	serviceCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	return &Service{
		ctx: serviceCtx, cancel: cancel, store: store, vaultPath: vaultPath,
		harnesses: harnesses, broker: NewBroker(), live: make(map[string]*liveSession),
		status:         make(map[harness.Kind]statusCacheEntry),
		skills:         make(map[harness.Kind]skillsCacheEntry),
		skillsInFlight: make(map[harness.Kind]*skillsCall),
		startupTimeout: defaultSessionStartupTimeout, pageTimeout: 20 * time.Second,
	}, nil
}

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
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

func (s *Service) CreateSession(ctx context.Context, title string) (SessionResponse, error) {
	settings, err := s.Settings(ctx)
	if err != nil {
		return SessionResponse{}, err
	}
	kind := settings.Resolved.Harness
	if kind == "" {
		return SessionResponse{}, errors.New("no installed and logged-in harness is available")
	}
	session, err := s.store.CreateSession(ctx, title, kind, settings.Resolved.Model)
	return SessionResponse{Session: session}, err
}

func (s *Service) GetSession(ctx context.Context, id string) (SessionResponse, error) {
	session, err := s.store.GetSession(ctx, id)
	if err != nil {
		return SessionResponse{}, sessionError(err)
	}
	session.TurnRunning = s.turnRunning(id)
	messages, err := s.store.Messages(ctx, id)
	if err != nil {
		return SessionResponse{}, err
	}
	events, err := s.store.EventsAfter(ctx, id, 0)
	return SessionResponse{Session: session, Messages: messages, Events: events}, err
}

func (s *Service) ListSessions(ctx context.Context) ([]Session, error) {
	sessions, err := s.store.ListSessions(ctx, 50)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].TurnRunning = s.turnRunning(sessions[i].ID)
	}
	return sessions, nil
}

func (s *Service) DeleteSession(ctx context.Context, sessionID string) error {
	s.mu.Lock()
	live := s.live[sessionID]
	delete(s.live, sessionID)
	s.mu.Unlock()
	if live != nil {
		if err := stopLiveSession(live); err != nil {
			return err
		}
	}
	if err := s.store.ArchiveSession(ctx, sessionID); err != nil {
		return sessionError(err)
	}
	return nil
}

func (s *Service) EventsAfter(ctx context.Context, sessionID string, afterID int64) ([]Event, error) {
	return s.store.EventsAfter(ctx, sessionID, afterID)
}

func (s *Service) Subscribe(sessionID string) (<-chan Event, func()) {
	return s.broker.Subscribe(sessionID)
}

func (s *Service) SendMessage(ctx context.Context, sessionID, content string, view ...*ViewContext) (SendMessageResponse, error) {
	var viewContext *ViewContext
	if len(view) > 0 {
		viewContext = view[0]
	}
	if err := viewContext.Validate(); err != nil {
		return SendMessageResponse{}, err
	}
	if strings.TrimSpace(content) == "" {
		return SendMessageResponse{}, fmt.Errorf("content is required")
	}
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return SendMessageResponse{}, sessionError(err)
	}
	if session.ReadOnly {
		return SendMessageResponse{}, fmt.Errorf("%w: pre-harness sessions are read-only", ErrConflict)
	}
	settings, err := LoadSettings(vaultconfig.FromContext(s.ctx))
	if err != nil {
		return SendMessageResponse{}, err
	}
	live, turn, err := s.beginTurn(session, settings)
	if err != nil {
		return SendMessageResponse{}, err
	}
	if _, err := s.store.AddMessage(s.ctx, sessionID, "user", content, viewContext); err != nil {
		turn.cancel()
		s.finishTurn(sessionID, live, turn)
		return SendMessageResponse{}, err
	}
	go s.sendTurn(session, live, turn, turnText(content, viewContext, s.currentProblems()))
	updated, err := s.store.GetSession(s.ctx, sessionID)
	if err != nil {
		return SendMessageResponse{}, err
	}
	// The turn may already have completed or failed; report the live state so a
	// client cannot overwrite a terminal SSE event with a stale "running".
	updated.TurnRunning = s.turnRunning(sessionID)
	return SendMessageResponse{Session: updated}, nil
}

func (s *Service) beginTurn(session Session, settings Settings) (*liveSession, *turnState, error) {
	driver := s.harnesses[session.Harness]
	if driver == nil {
		return nil, nil, fmt.Errorf("harness %q is unavailable", session.Harness)
	}
	configured := settings.Harnesses[session.Harness]
	if configured.Disabled {
		return nil, nil, turnedOff(session.Harness)
	}
	s.mu.Lock()
	live := s.live[session.ID]
	// A permission mode is a launch option (Claude Code cannot switch to full
	// access mid-session), so a changed one resumes in a new process. Another
	// window may start its own replacement while this one stops, so the
	// process found afterwards is checked again before it is reused.
	for live != nil && !live.starting && !live.running && live.permissionMode != configured.PermissionMode {
		delete(s.live, session.ID)
		s.mu.Unlock()
		if err := stopLiveSession(live); err != nil {
			return nil, nil, err
		}
		s.mu.Lock()
		live = s.live[session.ID]
	}
	if live != nil && (live.starting || live.running) {
		s.mu.Unlock()
		return nil, nil, fmt.Errorf("%w: a turn is already running", ErrConflict)
	}
	// A running process reuses the cached probe, even an expired one, so a
	// turn never waits on a fresh one; starting a process probes as before.
	model, effort := turnModel(configured, s.status[session.Harness].status)
	if live == nil {
		page, err := newPageRelay(s.ctx)
		if err != nil {
			s.mu.Unlock()
			return nil, nil, err
		}
		startupCtx, cancelStartup := context.WithTimeout(s.ctx, s.startupTimeout)
		live = &liveSession{
			page: page, ready: make(chan struct{}), drained: make(chan struct{}), starting: true,
			startupCancel: cancelStartup, pending: make(map[string]struct{}),
			permissionMode: configured.PermissionMode, generation: newID(""),
		}
		s.live[session.ID] = live
		origin := s.pageRelayOrigin
		s.mu.Unlock()

		model, effort = turnModel(configured, s.harnessStatus(s.ctx, session.Harness, driver))
		options := harness.SessionOptions{
			Cwd: s.vaultPath, Model: model, Effort: effort,
			PermissionMode: configured.PermissionMode, Resume: session.HarnessSessionID,
			Instructions: chatInstructions,
		}
		if origin != "" {
			server, pageErr := page.server(origin, session.ID)
			if pageErr != nil {
				cancelStartup()
				s.failStartup(session.ID, live)
				return nil, nil, pageErr
			}
			options.MCPServers = []harness.MCPServer{server}
		}
		harnessSession, err := driver.StartSession(startupCtx, options)
		cancelStartup()
		if err != nil {
			s.failStartup(session.ID, live)
			if s.ctx.Err() == nil {
				s.persistHarnessError(session.ID, session.Harness, err)
			}
			return nil, nil, err
		}
		live.session = harnessSession
		if harnessSession.ID() != "" {
			if err := s.store.UpdateSessionHarness(s.ctx, session.ID, session.Harness, harnessSession.ID(), ""); err != nil {
				s.failStartedSession(session.ID, live)
				return nil, nil, err
			}
		}

		s.mu.Lock()
		if s.live[session.ID] != live || s.ctx.Err() != nil {
			s.mu.Unlock()
			s.failStartedSession(session.ID, live)
			return nil, nil, context.Canceled
		}
		live.starting = false
		close(live.ready)
		go s.drainEvents(session.ID, session.Harness, live)
	}
	turnCtx, cancelTurn := context.WithCancel(s.ctx)
	turn := &turnState{model: model, effort: effort, ctx: turnCtx, cancel: cancelTurn}
	live.running = true
	live.turn = turn
	s.mu.Unlock()
	return live, turn, nil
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
