package codex

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

var _ harness.SkillLister = (*Driver)(nil)

const pluginSyncTimeout = 4 * time.Second

// ListSkills queries `codex app-server`'s `skills/list` RPC for dir and
// returns the enabled skills Codex can invoke there.
func (d *Driver) ListSkills(ctx context.Context, dir string) ([]harness.Skill, error) {
	path, err := d.runner.LookPath(d.binary)
	if err != nil {
		return nil, harness.Phase(harness.ErrNotInstalled, err)
	}
	if _, err := d.checkedVersion(ctx, path); err != nil {
		return nil, err
	}
	cwd := strings.TrimSpace(dir)
	if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return nil, harness.Phase(harness.ErrSpawn, err)
		}
	}
	connection, err := d.start(ctx, path, []string{"app-server"}, cwd, nil)
	if err != nil {
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	pluginsSynced := make(chan struct{})
	signalSynced := sync.OnceFunc(func() { close(pluginsSynced) })
	probe := newSession(connection, harness.SessionOptions{}, cwd, turnCancelTimeout, d.shutdownTimeout, false, func(message rpcMessage) {
		if message.Method == "skills/changed" {
			signalSynced()
		}
	})
	defer probe.Stop()
	if _, err := probe.client.initialize(ctx); err != nil {
		return nil, probe.preferTerminal(err)
	}
	// Codex syncs remote plugins in the background after it starts, and
	// skills/list omits their skills until it sends skills/changed. A canceled
	// caller or closed transport ends the wait, and skills/list reports it.
	select {
	case <-pluginsSynced:
	case <-time.After(pluginSyncTimeout):
	case <-ctx.Done():
	case <-probe.lifetime.Done():
	}
	listed, err := probe.client.skills(ctx, cwd, true)
	if err != nil {
		return nil, probe.preferTerminal(err)
	}
	var skills []harness.Skill
	for _, entry := range listed.Data {
		for _, skill := range entry.Skills {
			if !skill.Enabled || strings.TrimSpace(skill.Name) == "" {
				continue
			}
			description := strings.TrimSpace(skill.Description)
			if description == "" && skill.Interface != nil {
				description = strings.TrimSpace(skill.Interface.ShortDescription)
			}
			if description == "" {
				description = strings.TrimSpace(skill.ShortDescription)
			}
			scope := strings.ToLower(strings.TrimSpace(skill.Scope))
			switch {
			case strings.TrimSpace(skill.PluginID) != "":
				scope = "plugin"
			case scope == "repo":
				scope = "project"
			}
			skills = append(skills, harness.Skill{
				Name:        skill.Name,
				Description: description,
				Scope:       scope,
			})
		}
	}
	return harness.NormalizeSkills(skills), nil
}
