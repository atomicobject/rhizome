import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import type { AgentSettings, AgentSettingsResponse } from "../../api/types";
import { withFakeEventSource } from "../../test/fakeEventSource";
import { decodeJSONBody, jsonReply, withFakeFetch } from "../../test/fakeFetch";
import { renderWithQueryClient as render } from "../../test/renderWithQueryClient";
import { capabilities } from "../AgentWorkspace.test-support";
import { ChatDrawer } from "../ChatDrawer";
import { setPaneChat } from "../shellPanes";
import { resetChatAgentForTests } from "./ChatAgentControls";

const allModes = {
  ...capabilities,
  permissionModes: ["auto", "approval-required", "auto-accept-edits", "full-access"] as const,
};

function threeProviders(): AgentSettingsResponse {
  return {
    settings: {
      harness: "claude",
      harnesses: {
        claude: { model: "opus", permissionMode: "auto" },
        codex: { model: "sol", permissionMode: "auto" },
        antigravity: { model: "gemini-4-neon", effort: "high", permissionMode: "auto" },
      },
    },
    resolved: { harness: "claude", model: "opus", reason: "configured" },
    harnesses: [
      {
        kind: "claude",
        status: {
          installed: true,
          loggedIn: true,
          capabilities: { ...allModes, permissionModes: [...allModes.permissionModes] },
          models: [{ id: "opus", displayName: "Opus 5.5", default: true }],
        },
      },
      {
        kind: "codex",
        status: {
          installed: true,
          loggedIn: true,
          capabilities: { ...allModes, permissionModes: [...allModes.permissionModes] },
          models: [{ id: "sol", displayName: "GPT Sol", default: true }],
        },
      },
      {
        kind: "antigravity",
        status: {
          installed: true,
          loggedIn: true,
          capabilities: { ...allModes, permissionModes: [...allModes.permissionModes] },
          models: [
            {
              id: "gemini-4-neon",
              displayName: "Gemini 4 Neon",
              efforts: ["high"],
              defaultEffort: "high",
              default: true,
            },
          ],
        },
      },
    ],
  };
}

const isSettingsBody = (value: unknown): value is { settings: AgentSettings } =>
  typeof value === "object" && value !== null && "settings" in value;

describe("per-provider skill discovery in chat", () => {
  const http = withFakeFetch();
  withFakeEventSource();

  let settings: AgentSettingsResponse;

  beforeEach(() => {
    resetChatAgentForTests();
    window.history.replaceState({}, "", "/ontology");
    window.localStorage.clear();
    setPaneChat(true);
    settings = threeProviders();
    http
      .on("GET", "/api/agent/settings", () => jsonReply(settings))
      .on("PUT", "/api/agent/settings", (request) => {
        settings = { ...settings, settings: decodeJSONBody(request, isSettingsBody).settings };

        return jsonReply(settings);
      })
      .on("GET", "/api/agent/skills", (request) => {
        const harness = request.query.get("harness");

        if (harness === "claude") {
          return jsonReply({
            harness: "claude",
            skills: [
              { name: "claude-only", description: "Only available in Claude", scope: "user" },
              { name: "rhizome", description: "Shared project skill", scope: "project" },
            ],
          });
        }

        if (harness === "codex") {
          return jsonReply({
            harness: "codex",
            skills: [
              { name: "codex-only", description: "Only available in Codex", scope: "user" },
              { name: "rhizome", description: "Shared project skill", scope: "project" },
            ],
          });
        }

        if (harness === "antigravity") {
          return jsonReply({
            harness: "antigravity",
            skills: [
              { name: "gemini-only", description: "Only available in Antigravity" },
              { name: "rhizome", description: "Shared project skill", scope: "project" },
            ],
          });
        }

        return jsonReply({ harness: harness ?? "", skills: [] });
      });
  });

  it("shows only the active provider's skills and updates immediately when switching providers", async () => {
    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    await within(pane).findByRole("button", { name: "Opus 5.5" });

    const composer = within(pane).getByRole("textbox", { name: "Message" });
    fireEvent.focus(composer);
    fireEvent.change(composer, { target: { value: "$" } });

    // Claude Code is active: only Claude's skills appear, rendered with Claude's native `/` sigil.
    const list = await screen.findByRole("listbox", { name: "Skills" });
    expect(await within(list).findByRole("option", { name: /\/claude-only/ })).toBeVisible();
    expect(within(list).getByRole("option", { name: /\/rhizome/ })).toBeVisible();
    expect(within(list).queryByRole("option", { name: /codex-only/ })).toBeNull();
    expect(within(list).queryByRole("option", { name: /gemini-only/ })).toBeNull();

    // Pressing Enter inserts the selected skill in Claude's native `/skill` syntax instead of sending.
    fireEvent.keyDown(composer, { key: "ArrowDown" });
    fireEvent.keyDown(composer, { key: "Enter" });
    expect(composer).toHaveValue("/claude-only ");
    expect(http.count("POST", "/api/agent/sessions")).toBe(0);

    // Switch to Codex in the model picker.
    fireEvent.click(within(pane).getByRole("button", { name: "Opus 5.5" }));
    fireEvent.click(screen.getByRole("option", { name: /GPT Sol/ }));
    await waitFor(() =>
      expect(within(pane).getByRole("button", { name: "GPT Sol" })).toBeVisible(),
    );

    // Slash trigger surfaces only Codex's skills and inserts Codex's native `$skill` syntax.
    fireEvent.change(composer, { target: { value: "/" } });
    const codexList = await screen.findByRole("listbox", { name: "Skills" });
    await waitFor(() =>
      expect(within(codexList).getByRole("option", { name: /\$codex-only/ })).toBeVisible(),
    );
    expect(within(codexList).queryByRole("option", { name: /claude-only/ })).toBeNull();
    expect(within(codexList).queryByRole("option", { name: /gemini-only/ })).toBeNull();
    fireEvent.keyDown(composer, { key: "ArrowDown" });
    fireEvent.keyDown(composer, { key: "Enter" });
    expect(composer).toHaveValue("$codex-only ");

    // Switch to Antigravity in the model picker.
    fireEvent.click(within(pane).getByRole("button", { name: "GPT Sol" }));
    fireEvent.click(screen.getByRole("option", { name: /Gemini 4 Neon/ }));
    await waitFor(() =>
      expect(within(pane).getByRole("button", { name: "Gemini 4 Neon · High" })).toBeVisible(),
    );

    fireEvent.change(composer, { target: { value: "$gem" } });
    const agyList = await screen.findByRole("listbox", { name: "Skills" });
    await waitFor(() =>
      expect(within(agyList).getByRole("option", { name: /\/gemini-only/ })).toBeVisible(),
    );
    expect(within(agyList).queryByRole("option", { name: /claude-only/ })).toBeNull();
    expect(within(agyList).queryByRole("option", { name: /codex-only/ })).toBeNull();
  });

  it("surfaces a lookup error with a retry action and recovers when retried", async () => {
    let attempts = 0;
    let shouldFail = true;

    http.on("GET", "/api/agent/skills", () => {
      attempts += 1;

      if (shouldFail) {
        return jsonReply({ harness: "claude", skills: [], error: "temporary timeout" });
      }

      return jsonReply({
        harness: "claude",
        skills: [{ name: "rhizome", description: "Recovered skill", scope: "project" }],
      });
    });

    render(<ChatDrawer />);

    const pane = screen.getByRole("complementary", { name: "Chat" });
    await within(pane).findByRole("button", { name: "Opus 5.5" });

    const composer = within(pane).getByRole("textbox", { name: "Message" });
    fireEvent.focus(composer);
    await waitFor(() => expect(attempts).toBe(1));

    // Typing a filtered skill token after a failure still shows the error and a keyboard-reachable Retry button.
    fireEvent.change(composer, { target: { value: "$rhi" } });
    const list = await screen.findByRole("listbox", { name: "Skills" });
    expect(await within(list).findByText(/Could not load skills: temporary timeout/)).toBeVisible();

    const retry = within(list).getByRole("button", { name: "Retry" });
    fireEvent.keyDown(composer, { key: "Tab" });
    expect(retry).toHaveFocus();

    // Moving focus out of the picker closes it instead of leaving a stray overlay.
    fireEvent.blur(retry, { relatedTarget: document.body });
    expect(screen.queryByRole("listbox", { name: "Skills" })).toBeNull();

    // Refocusing the composer reopens the error, and clicking Retry recovers the filtered matches.
    fireEvent.focus(composer);
    const reopened = await screen.findByRole("listbox", { name: "Skills" });
    const reopenedRetry = await within(reopened).findByRole("button", { name: "Retry" });
    const attemptsBeforeRetry = attempts;
    shouldFail = false;
    fireEvent.click(reopenedRetry);
    await waitFor(() => expect(attempts).toBe(attemptsBeforeRetry + 1));
    expect(await within(reopened).findByRole("option", { name: /\/rhizome/ })).toBeVisible();
  });
});
