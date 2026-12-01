package codex

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

var _ harness.SkillLister = (*Driver)(nil)

const defaultPluginRefreshTimeout = 4 * time.Second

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
	starter := d.startSkills
	if starter == nil {
		starter = d.start
	}
	connection, err := starter(ctx, path, []string{"app-server"}, cwd, nil)
	if err != nil {
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	probe := newSession(connection, harness.SessionOptions{}, cwd, turnCancelTimeout, d.shutdownTimeout, false, nil)
	defer probe.Stop()
	if _, err := probe.client.initialize(ctx); err != nil {
		return nil, probe.preferTerminal(err)
	}
	// Refresh installed remote and local marketplace plugins with a bounded
	// sub-timeout so a slow or stalled catalog sync still leaves time for
	// local skills/list. Failure is non-fatal unless the caller canceled or
	// the transport died.
	refreshTimeout := d.pluginRefreshTimeout
	if refreshTimeout <= 0 {
		refreshTimeout = defaultPluginRefreshTimeout
	}
	refreshCtx, cancelRefresh := context.WithTimeout(ctx, refreshTimeout)
	refreshErr := probe.client.refreshPlugins(refreshCtx, cwd)
	cancelRefresh()
	if refreshErr != nil && (ctx.Err() != nil || probe.lifetime.Err() != nil) {
		return nil, probe.preferTerminal(refreshErr)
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
