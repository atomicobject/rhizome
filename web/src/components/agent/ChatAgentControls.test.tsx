import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import type { AgentHarnessKind, AgentSettings, AgentSettingsResponse } from "../../api/types";
import { queryKeys } from "../../api/queryKeys";
import { decodeJSONBody, deferredReply, jsonReply, withFakeFetch } from "../../test/fakeFetch";
import { renderWithQueryClient as render } from "../../test/renderWithQueryClient";
import { capabilities } from "../AgentWorkspace.test-support";
import { ChatAgentControls, resetChatAgentForTests, useChatAgent } from "./ChatAgentControls";
import { ChatAgentNotice } from "./ChatAgentNotice";

const allModes = {
  ...capabilities,
  permissionModes: ["auto", "approval-required", "auto-accept-edits", "full-access"] as const,
};

/** Claude Code ready and chosen; Codex installed but signed out. */
function twoAgents(): AgentSettingsResponse {
  return {
    settings: {
      harness: "claude",
      harnesses: {
        claude: { model: "opus", effort: "high", permissionMode: "auto" },
        codex: { permissionMode: "approval-required" },
        antigravity: { permissionMode: "approval-required" },
      },
    },
    resolved: { harness: "claude", model: "opus", reason: "configured" },
    harnesses: [
      {
        kind: "codex",
        status: {
          installed: true,
          loggedIn: false,
          loginHint: "codex login",
          capabilities: { ...allModes, permissionModes: [...allModes.permissionModes] },
          models: [
            {
              id: "sol",
              displayName: "GPT Sol",
              efforts: ["low", "medium"],
              defaultEffort: "medium",
              default: true,
            },
            { id: "terra", displayName: "GPT Terra", efforts: ["low"], defaultEffort: "low" },
          ],
        },
      },
      {
        kind: "claude",
        status: {
          installed: true,
          loggedIn: true,
          capabilities: { ...allModes, permissionModes: [...allModes.permissionModes] },
          models: [
            { id: "opus", displayName: "Opus 5.5", efforts: ["low", "high", "max"], default: true },
            { id: "sonnet", displayName: "Sonnet 5.5", efforts: ["low", "high"] },
          ],
        },
      },
    ],
  };
}

const isSettingsBody = (value: unknown): value is { settings: AgentSettings } =>
  typeof value === "object" && value !== null && "settings" in value;

function Composer({ session }: { session?: { harness?: AgentHarnessKind } }) {
  const agent = useChatAgent(session);

  return (
    <form className="agent-composer">
      <div className="agent-composer__frame">
        <ChatAgentNotice agent={agent} />
        <textarea aria-label="Message" />
        <ChatAgentControls agent={agent} />
        <button type="button" disabled={Boolean(agent.blocker)}>
          Send
        </button>
      </div>
    </form>
  );
}

describe("chat's agent picker", () => {
  const http = withFakeFetch();
  let response: AgentSettingsResponse;

  beforeEach(() => {
    resetChatAgentForTests();
    response = twoAgents();
    http
      .on("GET", "/api/agent/settings", () => jsonReply(response))
      .on("PUT", "/api/agent/settings", (request) => {
        response = { ...response, settings: decodeJSONBody(request, isSettingsBody).settings };

        return jsonReply(response);
      });
  });

  const saved = () =>
    decodeJSONBody(http.requests("PUT", "/api/agent/settings").at(-1)!, isSettingsBody).settings;

  const refreshes = () =>
    http.requests("GET", "/api/agent/settings").filter((request) => request.query.has("refresh"));

  const openPicker = async () => {
    fireEvent.click(await screen.findByRole("button", { name: "Opus 5.5 · High" }));

    return screen.getByRole("dialog", { name: "Choose a model" });
  };

  it("keeps the latest choice when an earlier save answers after it", async () => {
    const replies: ((body: AgentSettingsResponse) => void)[] = [];

    http.on("PUT", "/api/agent/settings", (request) => {
      const settings = decodeJSONBody(request, isSettingsBody).settings;

      return new Promise((resolve) => {
        replies.push((body) => resolve(jsonReply({ ...body, settings })));
      });
    });
    render(<Composer />);
    const picker = await openPicker();

    fireEvent.click(within(picker).getByRole("radio", { name: "Max" }));
    fireEvent.click(within(picker).getByRole("option", { name: /Sonnet 5.5/ }));
    await waitFor(() => expect(replies).toHaveLength(1));

    replies[0]!(response);
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)));
    expect(screen.getByRole("button", { name: /^Sonnet 5.5/ })).toBeVisible();
    await waitFor(() => expect(replies).toHaveLength(2));
    replies[1]!(response);
    expect(await screen.findByRole("button", { name: /^Sonnet 5.5/ })).toBeVisible();
    expect(saved().harnesses.claude).toMatchObject({ model: "sonnet" });
  });

  it("keeps the latest choice when an earlier save fails after it", async () => {
    const replies: ((ok: boolean) => void)[] = [];

    http.on("PUT", "/api/agent/settings", (request) => {
      const settings = decodeJSONBody(request, isSettingsBody).settings;

      return new Promise((resolve) => {
        replies.push((ok) =>
          resolve(ok ? jsonReply({ ...response, settings }) : jsonReply({ error: "busy" }, 500)),
        );
      });
    });
    render(<Composer />);
    const picker = await openPicker();

    fireEvent.click(within(picker).getByRole("radio", { name: "Max" }));
    fireEvent.click(within(picker).getByRole("option", { name: /Sonnet 5.5/ }));
    await waitFor(() => expect(replies).toHaveLength(1));

    replies[0]!(false);
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)));
    expect(screen.getByRole("button", { name: /^Sonnet 5.5/ })).toBeVisible();
    await waitFor(() => expect(replies).toHaveLength(2));
    replies[1]!(true);
    expect(await screen.findByRole("button", { name: /^Sonnet 5.5/ })).toBeVisible();
  });

  it("keeps recovered models and the saved choice when a save fails and settings cannot be read", async () => {
    http.on("PUT", "/api/agent/settings", () => jsonReply({ error: "busy" }, 500));
    const recovered = structuredClone(response);
    response.harnesses[0]!.status.models = [];
    http.on("GET", "/api/agent/settings", () => jsonReply(recovered), {
      when: (request) => request.query.get("refresh") === "1",
    });
    const { queryClient } = render(<Composer />);
    const picker = await openPicker();
    await within(picker).findByRole("option", { name: "GPT Sol" });
    http.on("GET", "/api/agent/settings", () => jsonReply({ error: "busy" }, 500));
    const reads = http.count("GET", "/api/agent/settings");

    fireEvent.click(within(picker).getByRole("option", { name: /Sonnet 5.5/ }));

    await waitFor(() => expect(http.count("GET", "/api/agent/settings")).toBe(reads + 1));
    await waitFor(() => expect(queryClient.isMutating()).toBe(0));
    const reopened = await openPicker();
    expect(within(reopened).getByRole("option", { name: "GPT Sol" })).toBeVisible();
    expect(refreshes()).toHaveLength(1);
  });

  it("restores what the server holds after a save whose reply was lost", async () => {
    let readable = true;

    http
      .on("PUT", "/api/agent/settings", (request) => {
        response = { ...response, settings: decodeJSONBody(request, isSettingsBody).settings };

        return jsonReply({ error: "reply lost" }, 500);
      })
      .on("GET", "/api/agent/settings", () =>
        readable ? jsonReply(response) : jsonReply({ error: "busy" }, 500),
      );
    render(<Composer />);
    fireEvent.click(within(await openPicker()).getByRole("option", { name: /Sonnet 5.5/ }));
    expect(await screen.findByRole("button", { name: "Sonnet 5.5 · High" })).toBeVisible();
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)));

    // The server now holds Sonnet but rejects the next save outright.
    http.on("PUT", "/api/agent/settings", () => jsonReply({ error: "busy" }, 500));
    readable = false;
    fireEvent.click(screen.getByRole("button", { name: "Sonnet 5.5 · High" }));
    fireEvent.click(
      within(screen.getByRole("dialog", { name: "Choose a model" })).getByRole("option", {
        name: /Opus 5.5/,
      }),
    );
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(2));
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)));
    expect(screen.getByRole("button", { name: "Sonnet 5.5 · High" })).toBeVisible();
  });

  it("groups each agent's models, Claude Code first, with a faint note for a signed-out one", async () => {
    render(<Composer />);
    const picker = await openPicker();

    const groups = within(picker).getAllByRole("group");
    expect(groups.map((group) => group.getAttribute("aria-label"))).toEqual([
      "Claude Code",
      "Codex",
    ]);
    expect(groups[1]).toHaveTextContent(/^Codex· signed out/);
    expect(
      within(picker)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["✓Opus 5.5Ctrl+1", "Sonnet 5.5Ctrl+2", "GPT SolCtrl+3", "GPT TerraCtrl+4"]);
    expect(within(picker).getByRole("option", { name: /Opus 5.5/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // Claude Code names no default effort, so "Default" leaves it to the agent.
    const reasoning = within(picker).getByRole("radiogroup", { name: "Reasoning" });
    expect(
      within(reasoning)
        .getAllByRole("radio")
        .map((radio) => radio.textContent),
    ).toEqual(["Default", "Low", "High✓", "Max"]);
    expect(within(picker).getByRole("combobox", { name: "Search models" })).toHaveFocus();
  });

  it("recovers missing model lists when the picker opens by shortcut with Claude already resolved", async () => {
    const codex = response.harnesses[0]!;

    const antigravity = {
      kind: "antigravity",
      status: {
        installed: true,
        loggedIn: true,
        capabilities: codex.status.capabilities,
        models: [
          { id: "gemini-flash", displayName: "Gemini Flash" },
          { id: "gemini-pro", displayName: "Gemini Pro", default: true },
        ],
      },
    } satisfies AgentSettingsResponse["harnesses"][number];

    const timedOut = (agent: AgentSettingsResponse["harnesses"][number]) => ({
      ...agent,
      status: { ...agent.status, loggedIn: false, lastError: "status probe timed out", models: [] },
    });

    response.settings.harness = undefined;

    const recovered = {
      ...response,
      resolved: { harness: "antigravity", model: "gemini-pro", reason: "first available" },
      harnesses: [codex, timedOut(response.harnesses[1]!), antigravity],
    } satisfies AgentSettingsResponse;

    response = {
      ...response,
      harnesses: [timedOut(codex), response.harnesses[1]!, timedOut(antigravity)],
    };
    const refresh = deferredReply<AgentSettingsResponse>();
    http.on("GET", "/api/agent/settings", () => refresh.promise, {
      when: (request) => request.query.get("refresh") === "1",
    });
    render(<Composer />);
    await screen.findByRole("button", { name: "Opus 5.5 · High" });
    expect(refreshes()).toHaveLength(0);

    fireEvent.keyDown(window, { key: "M", code: "KeyM", shiftKey: true, ctrlKey: true });
    const picker = screen.getByRole("dialog", { name: "Choose a model" });
    const modelsUnder = (name: string) => within(within(picker).getByRole("group", { name }));

    const search = within(picker).getByRole("combobox", { name: "Search models" });

    for (let i = 0; i < 3; i++) fireEvent.keyDown(search, { key: "ArrowDown" });
    expect(search).toHaveAttribute(
      "aria-activedescendant",
      modelsUnder("Antigravity").getByRole("option", { name: "Default model" }).id,
    );
    refresh.resolve(recovered);
    expect(await modelsUnder("Codex").findByRole("option", { name: "GPT Sol" })).toBeVisible();
    expect(modelsUnder("Antigravity").getByRole("option", { name: "Gemini Pro" })).toBeVisible();
    expect(modelsUnder("Claude Code").getByRole("option", { name: "Opus 5.5" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(refreshes()).toHaveLength(1);
    fireEvent.keyDown(search, { key: "Enter" });
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    expect(saved().harnesses.antigravity.model).toBe("gemini-pro");
  });

  it("keeps Enter on the saved model when its list arrives", async () => {
    response.settings.harness = "codex";
    response.settings.harnesses.codex.model = "terra";
    const recovered = structuredClone(response);
    response.harnesses[0]!.status.models = [];
    http.on("GET", "/api/agent/settings", () => jsonReply(recovered), {
      when: (request) => request.query.get("refresh") === "1",
    });
    render(<Composer />);
    fireEvent.click(await screen.findByRole("button", { name: "Codex" }));
    const selected = await screen.findByRole("option", { name: "GPT Terra" });
    const search = screen.getByRole("combobox", { name: "Search models" });
    expect(search).toHaveAttribute("aria-activedescendant", selected.id);
  });

  it("keeps a newer model choice when recovery finishes after its save", async () => {
    const codex = response.harnesses[0]!;
    const recovered = response;
    response = {
      ...response,
      harnesses: [{ ...codex, status: { ...codex.status, models: [] } }, response.harnesses[1]!],
    };
    const refresh = deferredReply<AgentSettingsResponse>();
    http.on("GET", "/api/agent/settings", () => refresh.promise, {
      when: (request) => request.query.get("refresh") === "1",
    });
    const { queryClient } = render(<Composer />);
    const picker = await openPicker();
    const search = within(picker).getByRole("combobox", { name: "Search models" });

    fireEvent.keyDown(search, { key: "E", code: "KeyE", shiftKey: true, ctrlKey: true });
    expect(refreshes()).toHaveLength(1);
    response.harnesses[0]!.status.lastError = "probe still unavailable";
    fireEvent.click(within(picker).getByRole("option", { name: "Sonnet 5.5" }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    await waitFor(() => expect(queryClient.isMutating()).toBe(0));

    refresh.resolve(recovered);
    await waitFor(() => expect(queryClient.isFetching()).toBe(0));
    fireEvent.click(await screen.findByRole("button", { name: "Sonnet 5.5 · High" }));
    const reopened = screen.getByRole("dialog", { name: "Choose a model" });

    expect(within(reopened).getByRole("option", { name: "GPT Sol" })).toBeVisible();
    expect(within(reopened).getByRole("option", { name: "Sonnet 5.5" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(saved().harnesses.claude).toMatchObject({ model: "sonnet" });
  });

  it("lists the featured models until Show all models, and a search finds every model", async () => {
    const claude = response.harnesses.find((item) => item.kind === "claude")!.status;
    claude.models = [
      { id: "opus", displayName: "Opus 5.5", efforts: ["high"], default: true, featured: true },
      { id: "sonnet", displayName: "Sonnet 5.5", featured: true },
      { id: "opus-old", displayName: "Opus 5" },
    ];
    render(<Composer />);
    const picker = await openPicker();

    const names = () =>
      within(picker)
        .getAllByRole("option")
        .map((option) => option.querySelector(".chat-model-picker__name")?.textContent);

    expect(names()).toEqual(["Opus 5.5", "Sonnet 5.5", "GPT Sol", "GPT Terra"]);

    fireEvent.click(within(picker).getByRole("button", { name: "Show all models" }));
    expect(names()).toEqual(["Opus 5.5", "Sonnet 5.5", "Opus 5", "GPT Sol", "GPT Terra"]);
    expect(within(picker).getByRole("button", { name: "Show fewer models" })).toHaveAttribute(
      "aria-expanded",
      "true",
    );

    // A highlighted row that "Show fewer models" hides leaves Enter choosing the first row.
    const search = within(picker).getByRole("combobox", { name: "Search models" });
    fireEvent.mouseMove(within(picker).getByRole("option", { name: /GPT Terra/ }));
    fireEvent.click(within(picker).getByRole("button", { name: "Show fewer models" }));
    expect(search).toHaveAttribute(
      "aria-activedescendant",
      within(picker).getAllByRole("option")[0].id,
    );

    fireEvent.change(within(picker).getByRole("combobox", { name: "Search models" }), {
      target: { value: "opus 5" },
    });
    expect(names()).toEqual(["Opus 5.5", "Opus 5"]);
    expect(within(picker).queryByRole("button", { name: /models$/ })).toBeNull();
  });

  it("chooses with ↑/↓ and Enter, keeping an effort the new model offers", async () => {
    render(<Composer />);
    const picker = await openPicker();
    const search = within(picker).getByRole("combobox", { name: "Search models" });

    fireEvent.keyDown(search, { key: "ArrowDown" });
    fireEvent.keyDown(search, { key: "Enter" });

    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    expect(saved().harness).toBe("claude");
    expect(saved().harnesses.claude).toMatchObject({ model: "sonnet", effort: "high" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(await screen.findByRole("button", { name: "Sonnet 5.5 · High" })).toBeVisible();
  });

  it("searches and chooses with ⌘ and a digit; a signed-out agent's model shows the notice and holds Send", async () => {
    render(<Composer />);
    const picker = await openPicker();
    const search = within(picker).getByRole("combobox", { name: "Search models" });

    fireEvent.change(search, { target: { value: "terra" } });
    expect(
      within(picker)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["GPT TerraCtrl+1"]);
    fireEvent.keyDown(search, { key: "1", ctrlKey: true });

    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    expect(saved()).toMatchObject({
      harness: "codex",
      harnesses: {
        codex: { model: "terra", effort: "", permissionMode: "approval-required" },
        claude: { model: "opus", effort: "high" },
      },
    });

    const notice = await screen.findByText(/Codex is signed out/);
    expect(notice).toHaveTextContent("Codex is signed out. Run codex login in Terminal.");
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "GPT Terra · Low" })).toBeVisible();

    fireEvent.click(screen.getByRole("button", { name: "Use Opus 5.5 instead" }));
    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(2));
    expect(saved()).toMatchObject({
      harness: "claude",
      harnesses: { claude: { model: "opus", effort: "high" } },
    });
    await waitFor(() => expect(screen.queryByText(/signed out/)).toBeNull());
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });

  it("moves to Reasoning with ⇧⌘E from the open picker's search", async () => {
    render(<Composer />);
    const search = within(await openPicker()).getByRole("combobox", { name: "Search models" });

    act(() => {
      fireEvent.keyDown(search, { key: "E", code: "KeyE", shiftKey: true, ctrlKey: true });
    });

    expect(
      within(screen.getByRole("radiogroup", { name: "Reasoning" })).getByRole("radio", {
        name: "High",
      }),
    ).toHaveFocus();
  });

  it("keeps a choice still saving when a background read answers first", async () => {
    let reply: (() => void) | undefined;

    http.on("PUT", "/api/agent/settings", (request) => {
      const settings = decodeJSONBody(request, isSettingsBody).settings;

      return new Promise((resolve) => {
        reply = () => resolve(jsonReply({ ...response, settings }));
      });
    });
    const { queryClient } = render(<Composer />);
    fireEvent.click(within(await openPicker()).getByRole("option", { name: /Sonnet 5.5/ }));
    await waitFor(() => expect(reply).toBeDefined());

    // Another window's Settings change reloads settings while the save waits.
    await act(() => queryClient.refetchQueries({ queryKey: queryKeys.agent.settings() }));
    await act(() => new Promise((resolve) => setTimeout(resolve, 20)));
    expect(screen.getByRole("button", { name: /^Sonnet 5.5/ })).toBeVisible();
    reply!();
  });

  it("opens on Reasoning with ⇧⌘E and saves the effort chosen there", async () => {
    render(<Composer />);
    await screen.findByRole("button", { name: "Opus 5.5 · High" });

    // Outside the composer ⇧⌘E stays the Notes shortcut that starts editing.
    act(() => {
      fireEvent.keyDown(document.body, { key: "E", code: "KeyE", shiftKey: true, ctrlKey: true });
    });
    expect(screen.queryByRole("dialog")).toBeNull();

    act(() => {
      fireEvent.keyDown(screen.getByRole("textbox", { name: "Message" }), {
        key: "E",
        code: "KeyE",
        shiftKey: true,
        ctrlKey: true,
      });
    });

    const high = within(screen.getByRole("radiogroup", { name: "Reasoning" })).getByRole("radio", {
      name: "High",
    });

    expect(high).toHaveFocus();
    fireEvent.keyDown(high, { key: "ArrowDown" });
    const max = screen.getByRole("radio", { name: "Max" });
    expect(max).toHaveFocus();
    fireEvent.click(max);

    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    expect(saved().harnesses.claude).toMatchObject({ model: "opus", effort: "max" });
    expect(await screen.findByRole("button", { name: "Opus 5.5 · Max" })).toBeVisible();

    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("marks the agent's own default effort when it names one", async () => {
    response.settings.harness = "codex";
    response.settings.harnesses.codex.effort = "low";
    response.harnesses[0].status.loggedIn = true;
    render(<Composer />);
    fireEvent.click(await screen.findByRole("button", { name: "GPT Sol · Low" }));

    const reasoning = screen.getByRole("radiogroup", { name: "Reasoning" });
    expect(
      within(reasoning)
        .getAllByRole("radio")
        .map((radio) => radio.textContent),
    ).toEqual(["Low✓", "MediumDefault"]);
  });

  it("offers the permission modes on ⇧⌘A, in order, and saves the one chosen", async () => {
    render(<Composer />);
    await screen.findByRole("button", { name: "Auto" });

    act(() => {
      fireEvent.keyDown(window, { key: "A", code: "KeyA", shiftKey: true, ctrlKey: true });
    });
    const menu = screen.getByRole("menu", { name: "Permission mode" });
    const items = within(menu).getAllByRole("menuitemradio");
    expect(items.map((item) => item.querySelector(".chat-mode-menu__label")?.textContent)).toEqual([
      "Ask first",
      "Auto",
      "Accept edits",
      "Full access",
    ]);
    expect(items[1]).toHaveFocus();
    expect(items[1]).toHaveAttribute("aria-checked", "true");
    fireEvent.click(items[0]);

    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    expect(saved().harnesses.claude).toMatchObject({
      model: "opus",
      permissionMode: "approval-required",
    });
    expect(await screen.findByRole("button", { name: "Ask first" })).toBeVisible();
  });

  it("offers the picker on a fresh setup with no agent installed, and choosing one says it isn't installed", async () => {
    response.settings = {
      harnesses: {
        claude: { permissionMode: "auto" },
        codex: { permissionMode: "auto" },
        antigravity: { permissionMode: "auto" },
      },
    };
    response.resolved = { reason: "none available" };

    for (const item of response.harnesses)
      item.status = { ...item.status, installed: false, loggedIn: false, models: [] };

    render(<Composer />);

    expect(await screen.findByText(/No coding agent is installed/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Choose a model" })).toBeVisible();
    expect(screen.queryByRole("button", { name: "Auto" })).toBeNull();

    act(() => {
      fireEvent.keyDown(window, { key: "M", code: "KeyM", shiftKey: true, ctrlKey: true });
    });
    const picker = screen.getByRole("dialog", { name: "Choose a model" });
    expect(
      within(picker)
        .getAllByRole("option")
        .map((option) => option.textContent),
    ).toEqual(["Default modelCtrl+1", "Default modelCtrl+2"]);
    const codex = within(picker).getByRole("group", { name: "Codex" });
    expect(codex).toHaveTextContent(/^Codex· not installed/);
    expect(refreshes()).toHaveLength(0);
    fireEvent.click(within(codex).getByRole("option", { name: "Default model" }));

    await waitFor(() => expect(http.count("PUT", "/api/agent/settings")).toBe(1));
    expect(saved()).toMatchObject({ harness: "codex", harnesses: { codex: { model: "" } } });
    expect(await screen.findByText(/Codex isn't installed/)).toBeVisible();
    expect(screen.getByRole("button", { name: "Codex" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
  });

  it("hides an agent turned off in Settings", async () => {
    response.settings.harnesses.codex.disabled = true;
    response.harnesses[0]!.status.models = [];
    render(<Composer />);
    const picker = await openPicker();

    expect(
      within(picker)
        .getAllByRole("group")
        .map((group) => group.getAttribute("aria-label")),
    ).toEqual(["Claude Code"]);
    expect(refreshes()).toHaveLength(0);
  });

  it("says the next message starts a new chat when the open one runs another agent", async () => {
    render(<Composer session={{ harness: "codex" }} />);

    expect(await screen.findByText("Sends in a new chat with Claude Code")).toBeVisible();
    expect(screen.getByRole("button", { name: "Send" })).toBeEnabled();
  });
});
