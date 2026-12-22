package agentchat

import (
	"slices"
	"strings"

	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// harnessOrder is the order agents are probed and reported, and the order a
// new person's chat falls back through: Claude Code first, so chat starts on
// Opus when Claude Code is ready, then on Sol, then on Gemini.
var harnessOrder = []harness.Kind{harness.KindClaude, harness.KindCodex, harness.KindAntigravity}

func DefaultSettings() Settings {
	return normalizeSettings(Settings{})
}

func LoadSettings(env vaultconfig.Env) (Settings, error) {
	cfg, err := repoconfig.LoadCliConfig(env, true)
	if err != nil {
		return Settings{}, err
	}
	return settingsFrom(cfg.Agent), nil
}

func settingsFrom(agent *repoconfig.AgentUserConfig) Settings {
	if agent == nil {
		return DefaultSettings()
	}
	settings := Settings{SubagentMaxDepth: agent.SubagentMaxDepth, Harness: harness.Kind(agent.Harness), Harnesses: make(map[harness.Kind]HarnessSettings)}
	for key, value := range agent.Harnesses {
		settings.Harnesses[harness.Kind(key)] = HarnessSettings{
			Model: value.Model, Effort: value.Effort,
			PermissionMode: harness.PermissionMode(value.PermissionMode), Disabled: value.Disabled,
		}
	}
	return normalizeSettings(settings)
}

// SaveChoice stores the composer's choice: the agent in settings.Harness and
// that agent's model, effort, and permission mode. Every other stored value,
// including whether an agent is turned off, stays as it is, so a page holding
// older settings cannot undo a newer change or turn an agent back on.
func SaveChoice(env vaultconfig.Env, settings Settings) (Settings, error) {
	settings = normalizeSettings(settings)
	return updateAgent(env, func(agent *repoconfig.AgentUserConfig) {
		agent.Harness = string(settings.Harness)
		if settings.Harness == "" {
			return
		}
		chosen := settings.Harnesses[settings.Harness]
		stored := agent.Harnesses[agent.Harness]
		stored.Model, stored.Effort, stored.PermissionMode = chosen.Model, chosen.Effort, string(chosen.PermissionMode)
		agent.Harnesses[agent.Harness] = stored
	})
}

// SetHarnessDisabled turns one agent on or off for chat and changes nothing else.
func SetHarnessDisabled(env vaultconfig.Env, kind harness.Kind, disabled bool) (Settings, error) {
	return updateAgent(env, func(agent *repoconfig.AgentUserConfig) {
		stored := agent.Harnesses[string(kind)]
		stored.Disabled = disabled
		agent.Harnesses[string(kind)] = stored
	})
}

// updateAgent edits the agent section of the current user configuration
// under its file lock, so writers from other windows and processes keep each
// other's changes.
func updateAgent(env vaultconfig.Env, edit func(*repoconfig.AgentUserConfig)) (Settings, error) {
	var settings Settings
	err := repoconfig.UpdateCliConfig(env, func(cfg *repoconfig.CliConfig) error {
		if cfg.Agent == nil {
			cfg.Agent = &repoconfig.AgentUserConfig{}
		}
		if cfg.Agent.Harnesses == nil {
			cfg.Agent.Harnesses = make(map[string]repoconfig.AgentHarnessConfig)
		}
		edit(cfg.Agent)
		settings = settingsFrom(cfg.Agent)
		return nil
	})
	if err != nil {
		return Settings{}, err
	}
	return settings, nil
}

func normalizeSettings(settings Settings) Settings {
	if settings.SubagentMaxDepth != 2 {
		settings.SubagentMaxDepth = 1
	}
	settings.Harness = harness.Kind(strings.ToLower(strings.TrimSpace(string(settings.Harness))))
	if !slices.Contains(harnessOrder, settings.Harness) {
		settings.Harness = ""
	}

	normalized := make(map[harness.Kind]HarnessSettings, len(harnessOrder))
	for _, kind := range harnessOrder {
		value := settings.Harnesses[kind]
		value.Model = strings.TrimSpace(value.Model)
		value.Effort = strings.TrimSpace(value.Effort)
		value.PermissionMode = normalizePermissionMode(value.PermissionMode)
		normalized[kind] = value
	}
	settings.Harnesses = normalized
	return settings
}

func normalizePermissionMode(mode harness.PermissionMode) harness.PermissionMode {
	switch harness.PermissionMode(strings.ToLower(strings.TrimSpace(string(mode)))) {
	case harness.PermissionAuto:
		return harness.PermissionAuto
	case harness.PermissionApprovalRequired:
		return harness.PermissionApprovalRequired
	case harness.PermissionAutoAcceptEdits:
		return harness.PermissionAutoAcceptEdits
	case harness.PermissionFullAccess:
		return harness.PermissionFullAccess
	default:
		return harness.PermissionAuto
	}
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
