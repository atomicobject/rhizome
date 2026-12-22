package claude

import (
	"context"
	"os"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
)

var _ harness.SkillLister = (*Driver)(nil)

// bundledSkills are documented prompt-based Claude Code skills that the CLI
// marks builtin:true alongside terminal-only commands such as /clear and /color.
var bundledSkills = map[string]bool{
	"batch":      true,
	"claude-api": true,
	"debug":      true,
	"doctor":     true,
	"loop":       true,
	"simplify":   true,
	"verify":     true,
}

// ListSkills initializes a short-lived Claude Code process in dir and returns
// the skills Claude Code advertises there (project, user, plugin, synced, and
// documented bundled skills), excluding terminal-only CLI commands.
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
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--strict-mcp-config", "--permission-prompt-tool", "stdio",
		"--permission-mode", "dontAsk", "--tools", "", "--settings", `{"disableAllHooks":true}`,
	}
	connection, err := d.start(ctx, path, args, cwd, claudeEnv())
	if err != nil {
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	probe := d.newSession(connection, false)
	defer probe.Stop()
	response, err := probe.initialize(ctx, "init-skills")
	if err != nil {
		return nil, err
	}
	skills := make([]harness.Skill, 0, len(response.Response.Commands))
	for _, cmd := range response.Response.Commands {
		name := strings.TrimSpace(cmd.Name)
		if name == "" {
			continue
		}
		if cmd.Builtin && !bundledSkills[strings.ToLower(name)] {
			continue
		}
		description, scope := parseClaudeSkillDescription(cmd.Description)
		switch {
		case cmd.Builtin:
			scope = "bundled"
		case scope == "" && strings.Contains(name, ":"):
			scope = "plugin"
		}
		skills = append(skills, harness.Skill{
			Name:        name,
			Description: description,
			Scope:       scope,
		})
	}
	return harness.NormalizeSkills(skills), nil
}

func parseClaudeSkillDescription(raw string) (description, scope string) {
	text := strings.TrimSpace(raw)
	for _, tag := range []struct {
		suffix string
		scope  string
	}{
		{" (project)", "project"},
		{" (user)", "user"},
		{" (claude.ai sync)", "synced"},
	} {
		if trimmed, ok := strings.CutSuffix(text, tag.suffix); ok {
			return strings.TrimSpace(trimmed), tag.scope
		}
	}
	return text, ""
}
