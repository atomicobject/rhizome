package antigravity

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

var _ harness.SkillLister = (*Driver)(nil)

const commandsWaitAfterOpen = 2 * time.Second

// ListSkills opens a short-lived `agy acp` session in dir, reads the
// `available_commands_update` notification Antigravity emits for that
// workspace, and closes the session without running a turn.
func (d *Driver) ListSkills(ctx context.Context, dir string) ([]harness.Skill, error) {
	path, err := d.runner.LookPath(d.binary)
	if err != nil {
		return nil, harness.Phase(harness.ErrNotInstalled, err)
	}
	cwd := strings.TrimSpace(dir)
	if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return nil, harness.Phase(harness.ErrSpawn, err)
		}
	}
	connection, err := d.start(ctx, path, []string{"acp"}, cwd, nil)
	if err != nil {
		if isNotFound(err) {
			return nil, harness.Phase(harness.ErrNotInstalled, err)
		}
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	probe := newSession(connection, harness.SessionOptions{}, d.cancelTimeout, d.shutdownTimeout)
	probe.mu.Lock()
	probe.commandsCh = make(chan []harness.Skill, 1)
	probe.mu.Unlock()
	defer probe.Stop()

	var initialized initializeResponse
	if err := probe.request(ctx, harness.ErrInitialize, "initialize", initializeParams{
		ProtocolVersion:    1,
		ClientCapabilities: clientCapabilities{},
		ClientInfo:         clientInfo{Name: "rhizome", Title: "Rhizome", Version: "dev"},
	}, &initialized); err != nil {
		return nil, probe.preferTerminal(err)
	}
	var opened sessionResponse
	if err := probe.request(ctx, harness.ErrThreadStart, "session/new", sessionParams{
		Cwd:        cwd,
		MCPServers: []mcpServer{},
	}, &opened); err != nil {
		return nil, probe.preferTerminal(err)
	}
	defer func() {
		if opened.SessionID == "" || probe.lifetime.Err() != nil {
			return
		}
		closeCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_ = probe.request(closeCtx, harness.ErrThreadStart, "session/close", cancelParams{SessionID: opened.SessionID}, nil)
	}()

	wait := time.NewTimer(commandsWaitAfterOpen)
	defer wait.Stop()
	select {
	case skills := <-probe.commandsCh:
		return harness.NormalizeSkills(skills), nil
	case <-ctx.Done():
		return nil, harness.Phase(harness.ErrTimeout, ctx.Err())
	case <-probe.lifetime.Done():
		return nil, probe.transportError()
	case <-wait.C:
		return []harness.Skill{}, nil
	}
}

func (s *session) deliverCommands(commands []availableCommand) {
	s.mu.Lock()
	ch := s.commandsCh
	s.mu.Unlock()
	if ch == nil {
		return
	}
	skills := make([]harness.Skill, 0, len(commands))
	for _, cmd := range commands {
		if strings.TrimSpace(cmd.Name) == "" {
			continue
		}
		skills = append(skills, harness.Skill{
			Name:        cmd.Name,
			Description: cmd.Description,
		})
	}
	select {
	case ch <- skills:
	default:
	}
}
