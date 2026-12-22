// Package antigravity drives the user's installed Antigravity CLI (`agy`)
// through `agy acp`, its Agent Client Protocol server (JSON-RPC 2.0,
// newline-delimited over stdio). Verified against agy 1.5.14.
//
// A session is an ACP session: `session/new` (or `session/resume`, falling
// back to a new session when the agent cannot read the stored one) carries
// the working directory, stdio MCP servers, and the instructions through
// `_meta.antigravity.systemPrompt.append`. A turn is one `session/prompt`
// whose response ends it; `session/update` notifications stream text,
// thinking, and tool calls; `session/cancel` interrupts. Since agy 1.5.0 a
// second `session/prompt` steers the running turn (steer.go, checked against
// agy 1.6.1).
//
// Models are the agent's `model` config option values (families such as
// gemini-4-neon) and efforts are its `thought_level` values, both set with
// `session/set_config_option`. Status reads `agy models`, which lists each
// family once per thinking level (gemini-4-neon-high).
//
// Permission modes map to ACP session modes: approval-required uses
// `default`, auto uses `auto`, auto-accept-edits uses `accept-edits`, and
// full-access launches with --dangerously-skip-permissions.
//
// agy has no tool-free one-shot mode, so Generate reports ErrUnsupported.
// agy 1.5.20 reports its own questions and subagents as tool calls. ACP carries
// no question response request, child transcript, or MCP tool timeout field.
package antigravity
