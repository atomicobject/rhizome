package desktop

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/antigravity"
	"github.com/atomicobject/rhizome/pkg/harness/claude"
	"github.com/atomicobject/rhizome/pkg/harness/codex"
)

// ChatSettings reports each chat agent's status and whether it is on.
func (s *Service) ChatSettings(ctx context.Context) (agentchat.SettingsResponse, error) {
	harnesses := map[harness.Kind]harness.Harness{harness.KindCodex: codex.New(), harness.KindClaude: claude.New(), harness.KindAntigravity: antigravity.New()}
	if s.chatHarnesses != nil {
		harnesses = s.chatHarnesses()
	}
	response, err := agentchat.Report(ctx, s.env, harnesses)
	if err != nil {
		return response, problem("chat_config", "Cannot read user configuration. Repair it before changing chat settings.")
	}
	return response, nil
}

// SetChatSettings turns a chat agent on or off and changes no other chat
// setting; an agent that is off is never chosen for chat.
func (s *Service) SetChatSettings(ctx context.Context, req Request) (agentchat.SettingsResponse, error) {
	kind := harness.Kind(req.Harness)
	if kind != harness.KindClaude && kind != harness.KindCodex && kind != harness.KindAntigravity || req.Enabled == nil {
		return agentchat.SettingsResponse{}, problem("invalid_request", "Turn Claude Code, Codex, or Antigravity on or off.")
	}
	if _, err := agentchat.SetHarnessDisabled(s.env, kind, !*req.Enabled); err != nil {
		return agentchat.SettingsResponse{}, problem("chat_config", "Cannot save chat settings. Check your user configuration and file permissions.")
	}
	return s.ChatSettings(ctx)
}
