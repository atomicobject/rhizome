import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { deferredReply, graphQLRequestBody, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { isString } from "../api/parse";
import type { OntologyEditSessionResponse } from "../api/types";
import { queryKeys } from "../api/queryKeys";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { chatAvailable } from "./chat/chatSession";
import { AppShell } from "./AppShell";
import { readyStatus, settingsWith } from "./AgentWorkspace.test-support";
import { notifyDesktopViewState, type DesktopCommand } from "./desktopHost";
import { notifyLocationChange } from "./locationStore";
import { productType, summary, typeResponse } from "./NotesShell.views.fixtures";
import { resetPanesForTests } from "./shellPanes";
import { resetSidebarForTests, SIDEBAR_KEY } from "./sidebarState";
import { reportFixture, stateFixture } from "./tasks/taskFixtures";

type StatusStub = { vaultName: string; vaultPath: string; indexState?: "initializing" | "ready" };

const originalTitle = document.title;

const emptyGraph = { nodes: [], edges: [], truncated: false };

describe("AppShell", () => {
  const http = withFakeFetch();

  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    resetSidebarForTests();
    resetPanesForTests();
    // Workspaces render for real; they only need empty, well-formed reads.
    http
      .json("GET", "/api/v1/starter-readiness", [])
      .json("GET", "/api/v1/files/tree", { path: "", entries: [] })
      .json("GET", "/api/v1/graphs/global", emptyGraph)
      .json("GET", "/api/v1/graphs/folders", {
        files: [],
        links: [],
        nestedTypes: [],
        truncated: false,
      })
      .json("GET", "/api/v1/ontology/atlas", { schemaPresent: false, types: [] })
      .json("GET", "/api/v1/ontology/summary", { schemaPresent: false, totalNotes: 0 })
      .json("GET", "/api/v1/ontology/types/__all__", { count: 0, notes: [] })
      .json("GET", "/api/v1/views", { views: [] })
      .json("GET", "/api/v1/search", { matches: [], warnings: [], lanes: [] })
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 });
  });

  afterEach(() => {
    document.title = originalTitle;
    window.history.replaceState({}, "", "/notes");
  });

  function switchSection(name: string) {
    const primary = screen.getByRole("navigation", { name: "Primary" });

    if (name === "Notes" || name === "Agents") {
      fireEvent.click(within(primary).getByRole("button", { name }));

      return;
    }

    fireEvent.click(within(primary).getByRole("button", { expanded: false }));
    fireEvent.click(screen.getByRole("menuitemradio", { name }));
  }

  function statusReplies(...statuses: StatusStub[]) {
    http.on("GET", "/api/v1/status", () => {
      const next = statuses.length > 1 ? statuses.shift() : statuses[0];

      if (!next) throw new Error("offline");

      return jsonReply(next);
    });
  }

  it("renders a bare HTML note without workspace chrome when the route carries bare=1", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });

    const session = {
      id: "viewer-1",
      url: "https://viewer-1.content.example.test/reports/prototype.html",
      nonce: "nonce-1",
      expiresAt: "2030-01-01T00:00:00Z",
    };

    http
      .on("POST", "/api/v1/html-viewers", () => jsonReply(session, 201))
      .on("DELETE", "/api/v1/html-viewers/viewer-1", () => new Response(null, { status: 204 }));
    window.history.replaceState({}, "", "/notes?note=reports%2Fprototype.html&bare=1");

    render(<AppShell />);

    expect(await screen.findByLabelText("HTML note viewer")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Primary" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open in Rhizome" })).toHaveAttribute(
      "href",
      "/notes?note=reports%2Fprototype.html",
    );
  });

  it("uses the Tasks workspace count without loading task state on Notes or opening a second chat", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    http
      .json("GET", "/api/tasks", reportFixture())
      .json("GET", "/api/tasks/state", stateFixture())
      .json("GET", "/api/tasks/runs", { runs: [] });
    render(<AppShell />);
    await screen.findByRole("navigation", { name: "Primary" });
    expect(http.count("GET", "/api/tasks/state")).toBe(0);
    switchSection("Tasks");
    expect(
      await screen.findByRole("button", { name: "Agents, 3 tasks need you", current: "page" }),
    ).toBeVisible();
    expect(chatAvailable()).toBe(false);
    expect(screen.getByTitle("Tasks and Agent pages include their own chat")).toBeDisabled();
    expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();
    const reads = http.count("GET", "/api/tasks/state");
    switchSection("Notes");
    expect(screen.getByRole("button", { name: "Agents, 3 tasks need you" })).not.toHaveAttribute(
      "aria-current",
    );
    expect(http.count("GET", "/api/tasks/state")).toBe(reads);
    expect(chatAvailable()).toBe(true);
  });

  it("fetches /api/v1/status once, names the vault, and sets document.title", async () => {
    statusReplies({ vaultName: "/Users/someone/testvault", vaultPath: "/Users/someone/testvault" });

    render(<AppShell />);

    // The sidebar names the vault; a path shows as its folder name with the path as a tooltip.
    await screen.findByRole("complementary", { name: "Notes navigation" });
    await waitFor(() =>
      expect(document.querySelector(".workbench-sidebar__header")).toHaveTextContent(/^testvault$/),
    );
    expect(document.querySelector(".workbench-sidebar__header")).toHaveAttribute(
      "title",
      "/Users/someone/testvault",
    );
    expect(document.querySelector(".app-shell__brand small")).toBeNull();

    await waitFor(() => {
      expect(document.title).toBe("Rhizome · testvault");
    });
    // Only Rhizome Desktop reads task items outside the Tasks section.
    expect(http.count("GET", "/api/tasks/state")).toBe(0);

    // Explorer's sidebar names the vault too, and its root row shows the name AppShell handed it.
    switchSection("Explorer");
    expect(await screen.findByTitle("View full graph")).toHaveTextContent("testvault");
    expect(
      screen.getByRole("complementary", { name: "Vault files" }).closest(".workbench-sidebar"),
    ).toHaveTextContent(/^testvault/);
    expect(document.querySelector(".app-shell__brand small")).toBeNull();
    expect(http.count("GET", "/api/v1/status")).toBe(1);
  });

  it("draws no shell before the status fetch resolves", () => {
    const status = deferredReply<StatusStub>();
    http.on("GET", "/api/v1/status", () => status.promise);

    render(<AppShell />);

    // No shell yet, so nothing fills in and shifts when the vault is named.
    expect(document.querySelector(".app-shell")).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent("Opening the workspace…");

    // Cleanup the pending promise.
    status.resolve({ vaultName: "after", vaultPath: "/tmp/x" });
  });

  it("preserves a Changes deep link while vault and stored edits restore", async () => {
    window.history.replaceState({}, "", "/notes/modified");
    sessionStorage.setItem("rhizome:ontology-edit-session:tab-id", "changes-restore");
    localStorage.setItem(
      "rhizome:ontology-edit-session:%2Ftmp%2Fx:changes-restore",
      JSON.stringify({
        version: 3,
        sessionId: "edit-changes",
        ops: [{ kind: "setField", path: "notes/a.md", field: "title", value: "Draft" }],
        baseFingerprints: {},
        baseDocuments: [],
      }),
    );
    const status = deferredReply<StatusStub>();
    const restore = deferredReply<OntologyEditSessionResponse>();
    http.on("GET", "/api/v1/status", () => status.promise);
    http.on("POST", "/api/v1/edit-sessions/edit-changes/preview", () => restore.promise);
    http.json("POST", "/api/v1/edit-sessions/edit-changes/diff", {
      sessionId: "edit-changes",
      totals: { notes: 1, ops: 1, setField: 1 },
      notes: [],
    });

    render(<AppShell />);
    expect(window.location.pathname).toBe("/notes/modified");

    await act(async () => status.resolve({ vaultName: "testvault", vaultPath: "/tmp/x" }));
    await waitFor(() =>
      expect(http.count("POST", "/api/v1/edit-sessions/edit-changes/preview")).toBe(1),
    );
    expect(window.location.pathname).toBe("/notes/modified");

    await act(async () =>
      restore.resolve({
        sessionId: "edit-changes",
        status: "dirty",
        ops: [{ kind: "setField", path: "notes/a.md", field: "title", value: "Draft" }],
        hasUncommittedChanges: true,
        createdAt: "2026-09-14T00:00:00Z",
        updatedAt: "2026-09-14T00:00:00Z",
      }),
    );
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: "Changes", hidden: true })).toHaveAttribute(
        "aria-selected",
        "true",
      ),
    );
    expect(window.location.pathname).toBe("/notes/modified");
  });

  it("surfaces a failed workspace connection and retries it", async () => {
    let attempts = 0;
    http.on("GET", "/api/v1/status", () => {
      attempts += 1;

      if (attempts === 1) throw new Error("offline");

      return jsonReply({ vaultName: "reconnected", vaultPath: "/tmp/x" });
    });

    render(<AppShell />);

    expect(await screen.findByRole("alert")).toHaveTextContent("Workspace unavailable");
    fireEvent.click(screen.getByRole("button", { name: "Retry connection" }));

    await waitFor(() => expect(http.count("GET", "/api/v1/status")).toBe(2));
    await waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });

  it("shows index preparation in the top-bar activity indicator without a content-pushing banner", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x", indexState: "initializing" });

    render(<AppShell />);

    const indicator = await screen.findByTestId("activity-indicator");
    expect(indicator).toHaveTextContent("Indexing");
    fireEvent.click(indicator);
    expect(await screen.findByTestId("activity-popover")).toHaveTextContent("Preparing index");
    expect(screen.queryByTestId("index-ready-banner")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(http.count("GET", "/api/v1/status")).toBe(1);
  });

  it("notices the index is ready when no event says so", async () => {
    const vault = { vaultName: "testvault", vaultPath: "/tmp/x" };
    statusReplies({ ...vault, indexState: "initializing" }, { ...vault, indexState: "ready" });

    render(<AppShell />);

    expect(await screen.findByTestId("activity-indicator")).toHaveTextContent("Indexing");
    await waitFor(() => expect(screen.queryByTestId("activity-indicator")).toBeNull(), {
      timeout: 3_000,
    });
    expect(http.count("GET", "/api/v1/status")).toBe(2);
  });

  it.each([false, true])(
    "reports index republication to the top-bar activity indicator (desktop=%s)",
    async (desktop) => {
      window.__RHIZOME_DESKTOP__ = desktop;

      if (desktop) http.json("GET", "/api/tasks", {}, 404).json("GET", "/api/tasks/state", {}, 404);

      statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x", indexState: "ready" });
      http.json("GET", "/api/v1/ontology/summary", {
        schemaPresent: false,
        totalNotes: 12,
        rebuilding: true,
      });

      const { queryClient } = render(<AppShell />);

      try {
        if (desktop) {
          await waitFor(() => expect(document.title).toContain('"Updating index…"'));
          window.dispatchEvent(
            new CustomEvent("rhizome:desktop", { detail: { command: "activity" } }),
          );
          expect(await screen.findByTestId("activity-popover")).toHaveTextContent(
            "Updating index…",
          );
        } else {
          const indicator = await screen.findByTestId("activity-indicator");
          fireEvent.mouseEnter(indicator);
          expect(await screen.findByTestId("activity-popover")).toHaveTextContent(
            "Updating index…",
          );
        }

        expect(screen.queryByTestId("index-ready-banner")).toBeNull();

        await act(async () => {
          queryClient.setQueryData(queryKeys.ontology.summary(), {
            schemaPresent: false,
            totalNotes: 12,
            rebuilding: false,
          });
        });
        await waitFor(() => expect(screen.queryByTestId("activity-popover")).toBeNull());

        if (!desktop) {
          expect(screen.queryByTestId("activity-indicator")).toBeNull();
        }
      } finally {
        delete window.__RHIZOME_DESKTOP__;
      }
    },
  );

  it("keeps one shared navigation shell while switching workspaces", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });

    render(<AppShell />);

    await screen.findByRole("searchbox", { name: "Search this project" });
    const shell = document.querySelector(".app-shell");
    const navigation = document.querySelector(".app-shell__nav");
    expect(shell).toHaveClass("app-shell");
    expect(shell).not.toHaveClass("app-shell--notes");
    expect(screen.getByRole("searchbox", { name: "Search this project" })).toBeVisible();

    expect(screen.queryByRole("button", { name: "Appearance" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Keyboard shortcuts" })).toBeNull();

    switchSection("Ontology");
    expect(document.querySelector(".app-shell__nav")).toBe(navigation);
    expect(
      within(screen.getByRole("navigation", { name: "Primary" })).getByRole("button", {
        name: "Ontology",
      }),
    ).toBeVisible();
    expect(screen.getByRole("searchbox", { name: "Search this project" })).toBeVisible();
    switchSection("Explorer");
    switchSection("Notes");
    expect(
      within(screen.getByRole("navigation", { name: "Primary" })).getByRole("button", {
        name: "Notes",
      }),
    ).toBeVisible();
    expect(screen.getByRole("searchbox", { name: "Search this project" })).toBeVisible();

    // Wait one microtask cycle to let any leaked effects run.
    await Promise.resolve();
    expect(http.count("GET", "/api/v1/status")).toBe(1);
  });

  it("keeps the sidebar where the user puts it across searches and sections", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    localStorage.setItem("rhizome:notes:panes:v1", JSON.stringify({ sidebar: 300 }));

    render(<AppShell />);

    const sidebar = () => document.querySelector<HTMLElement>(".workbench-sidebar");
    await screen.findByRole("complementary", { name: "Notes navigation" });
    // The Notes shell's stored width carries over.
    expect(sidebar()?.style.getPropertyValue("--sidebar-width")).toBe("300px");

    // A search tab keeps the sidebar.
    fireEvent.change(screen.getByRole("searchbox", { name: "Search this project" }), {
      target: { value: "meetings" },
    });
    fireEvent.submit(screen.getByRole("searchbox", { name: "Search this project" }));
    await waitFor(() => expect(window.location.search).toContain("search=meetings"));
    expect(sidebar()).toBeVisible();

    // Search hides the note surfaces Notes' own pane sits in, so Chat opens
    // in the shared pane instead.
    fireEvent.click(screen.getByRole("button", { name: "Show right pane" }));
    const chat = await screen.findByRole("complementary", { name: "Chat" });
    expect(chat).toBeVisible();
    fireEvent.click(within(chat).getByRole("button", { name: "Hide right pane" }));

    fireEvent.click(screen.getByRole("button", { name: "Hide sidebar" }));
    expect(sidebar()).not.toBeVisible();
    expect(JSON.parse(localStorage.getItem(SIDEBAR_KEY) ?? "{}")).toEqual({
      collapsed: true,
      width: 300,
    });

    // ⌘\ or ⌃⌘S (Ctrl+\ or Ctrl+Alt+S here) shows it again, but not from a text field.
    const search = screen.getByRole("searchbox", { name: "Search this project" });
    fireEvent.keyDown(search, { code: "Backslash", key: "\\", ctrlKey: true, metaKey: true });
    expect(sidebar()).not.toBeVisible();
    fireEvent.keyDown(window, { code: "Backslash", key: "\\", ctrlKey: true, metaKey: true });
    expect(sidebar()).toBeVisible();

    // GraphQL has the same sidebar, so its toggle and shortcuts work there too.
    switchSection("GraphQL");
    const toggle = await screen.findByRole("button", { name: "Hide sidebar" });
    expect(toggle).toBeEnabled();
    fireEvent.keyDown(window, { code: "Backslash", key: "\\", ctrlKey: true, metaKey: true });
    expect(JSON.parse(localStorage.getItem(SIDEBAR_KEY) ?? "{}").collapsed).toBe(true);
  });

  it("follows the sidebar choice another tab makes", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    render(<AppShell />);
    await screen.findByRole("complementary", { name: "Notes navigation" });

    localStorage.setItem(SIDEBAR_KEY, JSON.stringify({ collapsed: true, width: 264 }));
    act(() => {
      window.dispatchEvent(new StorageEvent("storage", { key: SIDEBAR_KEY }));
    });
    expect(screen.getByRole("button", { name: "Show sidebar" })).toHaveAttribute(
      "aria-expanded",
      "false",
    );
  });

  it("labels the header's validation count with what it counts", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    http.json("GET", "/api/v2/validate", {
      status: "ok",
      generation: 1,
      health: "current_issues",
      snapshot: { issueCount: 862 },
    });
    window.history.replaceState({}, "", "/notes");

    render(<AppShell />);

    const badge = await screen.findByRole("button", { name: "Open 862 validation issues" });
    expect(badge).toHaveTextContent("862 issues");
  });

  it("submits trimmed project search from another route and ignores empty input", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    window.history.replaceState({}, "", "/explorer");

    render(<AppShell />);

    const search = await screen.findByRole<HTMLInputElement>("searchbox", {
      name: "Search this project",
    });

    fireEvent.change(search, { target: { value: "   " } });
    fireEvent.submit(search.closest("form")!);
    expect(window.location.pathname).toBe("/explorer");

    fireEvent.change(search, { target: { value: "  embedded node identifiers  " } });
    fireEvent.submit(search.closest("form")!);

    await waitFor(() => expect(window.location.pathname).toBe("/notes"));
    expect(new URLSearchParams(window.location.search).get("search")).toBe(
      "embedded node identifiers",
    );
    // A search is a page, so it opens under the page header without the tab strip.
    expect(
      screen.getByRole("tab", { name: /embedded node identifiers/i, hidden: true }),
    ).toHaveAttribute("aria-selected", "true");
  });

  it("focuses and selects project search with the platform shortcut", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    render(<AppShell />);

    const search = await screen.findByRole<HTMLInputElement>("searchbox", {
      name: "Search this project",
    });

    fireEvent.change(search, { target: { value: "existing query" } });
    fireEvent.keyDown(window, { key: "k", metaKey: true });

    expect(search).toHaveFocus();
    expect(search.selectionStart).toBe(0);
    expect(search.selectionEnd).toBe("existing query".length);
  });

  describe("inside Rhizome Desktop", () => {
    const tabsKey = "rhizome:notes:tabs:v3:testvault";
    const homeKey = "rhizome:notes:home:v1:testvault";
    const railKey = "rhizome:notes:right-rail:tab:v1";

    const send = (
      detail:
        | DesktopCommand
        | { command: "section"; section: string }
        | { command: "theme"; theme: string },
    ) =>
      act(() => {
        window.dispatchEvent(new CustomEvent("rhizome:desktop", { detail }));
      });

    const report = () => JSON.parse(document.title.replace(/^rhizome-desktop:/, ""));

    function noteReplies() {
      http.json(
        "GET",
        "/api/v1/ontology/summary",
        summary({ types: [{ ...productType, name: "Spec", label: "Spec" }] }),
      );
      http.json("GET", "/api/v1/ontology/types/Spec", typeResponse("Spec"));
      http.json("POST", "/api/v1/find/opens", {}).onGraphQL("PublicNodeDetail", (request) => {
        const requested = graphQLRequestBody(request).variables?.ref;
        const path = isString(requested) ? requested.split("#")[0] : "";

        return jsonReply({
          data: {
            node: {
              ref: { ref: path, notePath: path, path, kind: "NOTE" },
              nodeId: `note:${path}`,
              nodeKind: "NOTE",
              path,
              title: path === "docs/a.md" ? "First note" : "Second note",
              content: "# Overview",
              locator: {
                sourceLocator: path,
                status: "linkable",
                exists: true,
                requiresFix: false,
              },
            },
          },
        });
      });
    }

    beforeEach(() => {
      window.__RHIZOME_DESKTOP__ = true;
      statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
      // A runtime without scheduled tasks reports no task items.
      http.json("GET", "/api/tasks", {}, 404).json("GET", "/api/tasks/state", {}, 404);
    });

    afterEach(() => {
      delete window.__RHIZOME_DESKTOP__;
      delete window.__RHIZOME_DESKTOP_TASK_ACK__;
      delete window.__RHIZOME_DESKTOP_VIEW_STATE_HOST__;
      delete window.__RHIZOME_DESKTOP_VIEW_STATE__;
    });

    it("hides the header and reports the section, search, and issues for an older Desktop host", async () => {
      http.json("GET", "/api/v2/validate", {
        status: "ok",
        generation: 1,
        health: "current_issues",
        snapshot: { issueCount: 37 },
      });
      const location = "/notes?search=meetings&searchTab=search-tab%3A17";
      window.history.replaceState({}, "", location);

      render(<AppShell />);

      expect(screen.queryByRole("navigation", { name: "Primary" })).not.toBeInTheDocument();
      expect(screen.queryByRole("searchbox", { name: "Search this project" })).toBeNull();
      expect(screen.queryByRole("button", { name: "Keyboard shortcuts" })).toBeNull();
      await waitFor(() =>
        expect(report()).toEqual({
          v: 1,
          section: "notes",
          search: "meetings",
          location,
          viewState: expect.objectContaining({ [homeKey]: "/notes", [railKey]: "info" }),
          issues: 37,
          health: "current_issues",
          // Search has nothing for the pane until the person chooses Chat.
          paneCollapsed: true,
          pick: { on: false, disabled: false },
        }),
      );
      // The vault title never replaces the report.
      await waitFor(() => expect(http.count("GET", "/api/v1/status")).toBe(1));
      expect(document.title).toMatch(/^rhizome-desktop:/);
    });

    it("reports window state after navigation and after a storage write at the same location", async () => {
      window.__RHIZOME_DESKTOP_TASK_ACK__ = true;
      noteReplies();
      http.json("GET", "/api/v1/views/planning.backlog", {}, 404);
      http.json("GET", "/api/agent/sessions", { sessions: [] });
      window.history.replaceState({}, "", "/ontology");
      const viewKey = 'rhizome:view:transient:v3:["/tmp/x","planning.backlog"]';
      const viewState = (search: string) => JSON.stringify({ filter: "x".repeat(1100), search });

      const state = {
        [tabsKey]: JSON.stringify({ v: 3, tabs: [{ kind: "note", path: "docs/a.md" }] }),
        [homeKey]: "/notes/spec",
        [railKey]: "chat",
        [viewKey]: viewState("draft"),
      };

      for (const [key, value] of Object.entries(state)) sessionStorage.setItem(key, value);

      render(<AppShell />);
      await waitFor(() =>
        expect(report()).toMatchObject({ location: "/ontology", viewState: state }),
      );

      // WebKit only sends the first 1,000 code units to the desktop host.
      const nativeTitle = document.title.slice(0, 1000);
      expect(document.title.length).toBeGreaterThan(nativeTitle.length);
      await act(async () => {
        sessionStorage.setItem(viewKey, viewState("review"));
        notifyDesktopViewState(viewKey);
      });
      expect(report()).toMatchObject({
        location: "/ontology",
        viewState: { ...state, [viewKey]: viewState("review") },
      });
      expect(document.title.slice(0, 1000)).not.toBe(nativeTitle);

      sessionStorage.setItem(viewKey, viewState("ready"));
      act(() => {
        window.history.pushState({}, "", "/explorer");
        notifyLocationChange();
      });
      await waitFor(() =>
        expect(report()).toMatchObject({
          location: "/explorer",
          viewState: { ...state, [viewKey]: viewState("ready") },
        }),
      );

      for (const [section, location] of [
        ["notes", "/notes?view=planning.backlog"],
        ["notes", "/notes?note=docs%2Fa.md"],
        ["notes", "/notes/spec"],
        ["notes", "/notes/group/Planning"],
        ["notes", "/notes?search=meetings&searchTab=search-tab%3A17"],
        ["ontology", "/ontology#schema"],
        ["tasks", "/tasks"],
        ["agent", "/agent"],
        ["graphql", "/graphql"],
      ]) {
        await act(async () => {
          window.history.pushState({}, "", location);
          notifyLocationChange();
        });
        await waitFor(() => expect(report()).toMatchObject({ section, location }));
      }
    });

    it("keeps task identities in replacement reports until Desktop acknowledges them", async () => {
      window.__RHIZOME_DESKTOP_TASK_ACK__ = true;
      window.history.replaceState({}, "", "/ontology");

      const items = Array.from({ length: 40 }, (_, index) => ({
        id: `task-${index}-${"a".repeat(150)}`,
        task: "daily",
        state: "due",
      }));

      http.json("GET", "/api/tasks", reportFixture());
      http.json("GET", "/api/tasks/state", { ...stateFixture(), items });
      render(<AppShell />);
      await waitFor(() => expect(report().tasks?.needs).toBe(items.length));

      const initial = report();

      expect(document.title.length).toBeGreaterThan(1000);
      expect(initial.tasks.items[0]?.id).toBe(items[0].id);
      expect(initial.tasks.items.length).toBeLessThan(items.length);

      await act(async () => {
        window.history.pushState({}, "", "/explorer");
        notifyLocationChange();
      });
      const replacement = report();

      expect(replacement.location).toBe("/explorer");
      expect(replacement.revision).toBeGreaterThan(initial.revision);
      expect(replacement.tasks.items[0]?.id).toBe(items[0].id);

      const acknowledge = (revision: number) =>
        act(() => {
          window.dispatchEvent(
            new CustomEvent("rhizome:desktop", {
              detail: { command: "task-batch-received", revision },
            }),
          );
        });

      acknowledge(initial.revision);
      expect(report()).toEqual(replacement);

      acknowledge(replacement.revision);
      expect(report().tasks.items[0]?.id).toBe(items[replacement.tasks.items.length].id);
    });

    it.each(["fresh", "returning"])(
      "restores the selected window's tabs and Home before Notes mounts (%s)",
      async (visit) => {
        if (visit === "returning") {
          sessionStorage.setItem("__rhizome_desktop_restored__", "1");
          sessionStorage.setItem(tabsKey, JSON.stringify({ v: 3, tabs: [] }));
          sessionStorage.setItem(homeKey, "/notes");
        }

        noteReplies();
        http.onGraphQL("PublicLocalGraph", () => jsonReply({ errors: [{ message: "no graph" }] }));
        window.history.replaceState({}, "", "/notes?note=docs%2Fa.md");
        window.__RHIZOME_DESKTOP_VIEW_STATE_HOST__ = true;

        render(<AppShell />);

        await waitFor(() => expect(document.title).toBe("rhizome-desktop:view-state"));

        await act(async () => {
          window.dispatchEvent(
            new CustomEvent("rhizome:desktop", {
              detail: {
                command: "view-state",
                worktree: "/tmp/x/",
                entries: {
                  [tabsKey]: JSON.stringify({
                    v: 3,
                    tabs: [
                      { kind: "note", path: "docs/a.md", title: "First note" },
                      { kind: "note", path: "docs/b.md", title: "Second note" },
                    ],
                  }),
                  [homeKey]: "/notes/spec",
                  [railKey]: "graph",
                },
              },
            }),
          );
        });

        expect(await screen.findByRole("tab", { name: "Second note" })).toBeVisible();
        expect(screen.getByRole("tab", { name: "First note" })).toHaveAttribute(
          "aria-selected",
          "true",
        );
        expect(sessionStorage.getItem(railKey)).toBe("graph");
        await act(async () => {
          fireEvent.click(screen.getByRole("tab", { name: "Home" }));
        });
        expect(window.location.pathname).toBe("/notes/spec");
        await waitFor(() => expect(report().location).toBe("/notes/spec"));
      },
    );

    it("keeps a restored Home location when the window reopens outside Notes", async () => {
      noteReplies();
      window.history.replaceState({}, "", "/ontology");
      window.__RHIZOME_DESKTOP_VIEW_STATE_HOST__ = true;

      render(<AppShell />);

      await waitFor(() => expect(document.title).toBe("rhizome-desktop:view-state"));

      await act(async () => {
        window.dispatchEvent(
          new CustomEvent("rhizome:desktop", {
            detail: {
              command: "view-state",
              worktree: "/tmp/x/",
              entries: {
                [tabsKey]: JSON.stringify({
                  v: 3,
                  tabs: [{ kind: "note", path: "docs/a.md", title: "First note" }],
                }),
                [homeKey]: "/notes/spec",
                [railKey]: "chat",
              },
            },
          }),
        );
      });

      await waitFor(() =>
        expect(report()).toMatchObject({
          section: "ontology",
          location: "/ontology",
          viewState: expect.objectContaining({ [homeKey]: "/notes/spec" }),
        }),
      );

      await act(async () => {
        window.history.pushState({}, "", "/notes?note=docs%2Fa.md");
        notifyLocationChange();
      });

      expect(await screen.findByRole("tab", { name: "First note" })).toBeVisible();
      await act(async () => {
        fireEvent.click(screen.getByRole("tab", { name: "Home" }));
      });
      expect(window.location.pathname).toBe("/notes/spec");
    });

    it("carries each Tasks request to the app in the title, numbered", async () => {
      // A fresh module graph, since the page keeps its latest request for the
      // document's life and other tests compare the whole report.
      vi.resetModules();
      const { AppShell: FreshShell } = await import("./AppShell");
      const { requestDesktop } = await import("./desktopHost");

      render(<FreshShell />);
      await waitFor(() => expect(report().section).toBe("notes"));
      expect(report()).not.toHaveProperty("request");

      act(() => requestDesktop({ action: "startTask", item: "3" }));
      expect(report().request).toEqual({ action: "startTask", item: "3", n: 1 });
      act(() => requestDesktop({ action: "openTaskWorktree", path: "/repo/wt" }));
      expect(report().request).toEqual({ action: "openTaskWorktree", path: "/repo/wt", n: 2 });
    });

    it("takes the sidebar choice the app sends and reports changes the page makes", async () => {
      render(<AppShell />);
      await screen.findByRole("complementary", { name: "Notes navigation" });
      const sidebar = () => document.querySelector<HTMLElement>(".workbench-sidebar");

      // Until the app sends its choice, the page reports none.
      await waitFor(() => expect(report().section).toBe("notes"));
      expect(report()).not.toHaveProperty("sidebarCollapsed");

      await send({ command: "sidebar", collapsed: true });
      expect(sidebar()).not.toBeVisible();
      await waitFor(() => expect(report().sidebarCollapsed).toBe(true));
      // A reply to the app's command is not a toggle the page made.
      expect(report().sidebarToggles).toBe(0);

      // ⌘\ in the page toggles it, and the report carries the change to the app.
      fireEvent.keyDown(window, { code: "Backslash", key: "\\", ctrlKey: true, metaKey: true });
      expect(sidebar()).toBeVisible();
      await waitFor(() => expect(report().sidebarCollapsed).toBe(false));
      expect(report().sidebarToggles).toBe(1);
      // The app owns the collapsed state; the page keeps only the width.
      expect(JSON.parse(localStorage.getItem(SIDEBAR_KEY) ?? "{}")).toEqual({ width: 264 });

      // Another window of this repository resizes it; only the width follows.
      localStorage.setItem(SIDEBAR_KEY, JSON.stringify({ collapsed: true, width: 320 }));
      act(() => {
        window.dispatchEvent(new StorageEvent("storage", { key: SIDEBAR_KEY }));
      });
      expect(sidebar()?.style.getPropertyValue("--sidebar-width")).toBe("320px");
      expect(sidebar()).toBeVisible();

      // The View menu owns ⌃⌘S in Desktop.
      fireEvent.keyDown(window, {
        code: "KeyS",
        key: "s",
        ctrlKey: true,
        metaKey: true,
        altKey: true,
      });
      expect(sidebar()).toBeVisible();
    });

    it("takes the chrome theme the app sends", async () => {
      render(<AppShell />);

      await send({ command: "theme", theme: "spruce" });
      expect(document.documentElement.dataset.theme).toBe("spruce");
      // Remembered, so a reload paints it before the app sends it again.
      expect(JSON.parse(localStorage.getItem("rhizome:desktop-theme") ?? "{}")).toMatchObject({
        theme: "spruce",
      });
      await send({ command: "theme", theme: "teal" });
      expect(document.documentElement.dataset.theme).toBe("spruce");
      delete document.documentElement.dataset.theme;
      localStorage.removeItem("rhizome:desktop-theme");
    });

    it("turns Select for chat on and off from the toolbar and reports it", async () => {
      http.json("GET", "/api/agent/sessions", { sessions: [] });
      render(<AppShell />);
      await send({ command: "section", section: "ontology" });
      await waitFor(() => expect(report().pick).toEqual({ on: false, disabled: false }));
      // Only a custom view on Notes offers Full window.
      expect(report().fullWindow).toBeUndefined();

      await send({ command: "pick" });
      await waitFor(() => expect(report().pick).toEqual({ on: true, disabled: false }));
      expect(screen.getByRole("region", { name: "Select for chat" })).toBeVisible();

      await send({ command: "pick" });
      await waitFor(() => expect(report().pick).toEqual({ on: false, disabled: false }));
    });

    it("toggles the right pane and Chat on app commands, and reports the pane", async () => {
      http.json("GET", "/api/agent/sessions", { sessions: [] });
      render(<AppShell />);
      await send({ command: "section", section: "ontology" });
      // Ontology has nothing of its own for the pane, so it starts hidden.
      await waitFor(() => expect(report().paneCollapsed).toBe(true));
      expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();

      await send({ command: "pane" });
      await waitFor(() => expect(report().paneCollapsed).toBe(false));
      expect(screen.getByRole("complementary", { name: "Chat" })).toBeVisible();

      await send({ command: "chat" });
      await waitFor(() => expect(report().paneCollapsed).toBe(true));
      expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();

      await send({ command: "chat" });
      await waitFor(() => expect(report().paneCollapsed).toBe(false));

      // The Agent page is the full chat, so it has no right pane to report.
      await send({ command: "section", section: "agent" });
      await waitFor(() => expect(report().section).toBe("agent"));
      expect(report()).not.toHaveProperty("paneCollapsed");
      expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();
    });

    it("rechecks a missing saved agent only in open Chat when Settings checks again", async () => {
      const missing = settingsWith({
        ...readyStatus,
        installed: false,
        loggedIn: false,
        models: [],
      });

      http
        .json("GET", "/api/agent/sessions", { sessions: [] })
        .on("GET", "/api/agent/settings", ({ query }) =>
          jsonReply(query.get("refresh") === "1" ? settingsWith(readyStatus) : missing),
        );
      const { queryClient } = render(<AppShell />);
      await send({ command: "section", section: "ontology" });
      await send({ command: "agent-recheck" });
      expect(http.count("GET", "/api/agent/settings")).toBe(0);

      await send({ command: "pane" });
      const pane = await screen.findByRole("complementary", { name: "Chat" });
      const notice = await within(pane).findByText(/Codex isn't installed/);
      const skills = queryKeys.agent.skills("codex");
      queryClient.setQueryData(skills, { harness: "codex", skills: [] });
      await send({ command: "agent-recheck" });
      await waitFor(() => expect(notice).not.toBeInTheDocument());
      expect(within(pane).getByRole("button", { name: "GPT Standard · Medium" })).toBeVisible();
      expect(
        http.requests("GET", "/api/agent/settings").map((r) => r.query.get("refresh")),
      ).toEqual([null, "1"]);
      expect(queryClient.getQueryState(skills)?.isInvalidated).toBe(true);
      expect(http.count("GET", "/api/agent/skills")).toBe(0);
    });

    it("keeps a switch turned off while an earlier Check Again is still probing", async () => {
      const ready = settingsWith(readyStatus);
      const probe = deferredReply<typeof ready>();
      let current = ready;
      http
        .json("GET", "/api/agent/sessions", { sessions: [] })
        .on("GET", "/api/agent/settings", ({ query }) =>
          query.has("refresh") ? probe.promise : jsonReply(current),
        );
      const { queryClient } = render(<AppShell />);
      await send({ command: "section", section: "ontology" });
      await send({ command: "pane" });
      const pane = await screen.findByRole("complementary", { name: "Chat" });
      await within(pane).findByRole("button", { name: "GPT Standard · Medium" });

      await send({ command: "agent-recheck" });
      await waitFor(() => expect(http.count("GET", "/api/agent/settings")).toBe(2));
      current = structuredClone(ready);
      current.settings.harnesses.codex.disabled = true;
      current.resolved = { reason: "none available" };
      await send({ command: "agent-settings" });
      probe.resolve(ready);
      await waitFor(() => expect(queryClient.isMutating()).toBe(0));
      expect(await within(pane).findByText(/Every coding agent is turned off/)).toBeVisible();
    });

    it("reads the chat settings again when the app's Settings change them", async () => {
      const before = settingsWith(readyStatus);
      http
        .json("GET", "/api/agent/sessions", { sessions: [] })
        .json("GET", "/api/agent/settings", before);
      render(<AppShell />);
      await send({ command: "section", section: "ontology" });
      await send({ command: "pane" });
      const pane = await screen.findByRole("complementary", { name: "Chat" });
      const picker = await within(pane).findByRole("button", { name: "GPT Standard · Medium" });
      expect(picker).toHaveAttribute("title", expect.stringMatching(/^Codex · /));

      http.json("GET", "/api/agent/settings", {
        ...before,
        settings: { ...before.settings, harness: "claude" },
        resolved: { harness: "claude", reason: "configured" },
        harnesses: [...before.harnesses, { kind: "claude", status: readyStatus }],
      });
      await send({ command: "agent-settings" });
      await waitFor(() =>
        expect(picker).toHaveAttribute("title", expect.stringMatching(/^Claude · /)),
      );
    });

    it("switches sections, searches, and opens issues on app commands", async () => {
      render(<AppShell />);

      await send({ command: "section", section: "ontology" });
      expect(window.location.pathname).toBe("/ontology");
      await waitFor(() =>
        expect(report()).toMatchObject({
          v: 1,
          section: "ontology",
          search: "",
          location: "/ontology",
          paneCollapsed: true,
        }),
      );

      // The report follows history the page moves through on its own.
      await act(async () => {
        window.history.back();
        await new Promise((resolve) =>
          window.addEventListener("popstate", resolve, { once: true }),
        );
      });
      await waitFor(() => expect(report().section).toBe("notes"));
      await send({ command: "section", section: "ontology" });

      await send({ command: "section", section: "settings" });
      expect(window.location.pathname).toBe("/ontology");

      await send({ command: "search", query: "  embedded node identifiers  " });
      expect(window.location.pathname).toBe("/notes");
      expect(new URLSearchParams(window.location.search).get("search")).toBe(
        "embedded node identifiers",
      );
      await waitFor(() => expect(report().search).toBe("embedded node identifiers"));

      await send({ command: "issues" });
      expect(window.location.pathname).toBe("/notes/issues");
    });

    it("opens Tasks on the app's section command and reports it", async () => {
      http
        .json("GET", "/api/tasks", reportFixture())
        .json("GET", "/api/tasks/state", stateFixture())
        .json("GET", "/api/tasks/runs", { runs: [] });
      render(<AppShell />);

      await send({ command: "section", section: "tasks" });
      expect(window.location.pathname).toBe("/tasks");
      await waitFor(() => expect(report()).toMatchObject({ v: 1, section: "tasks", search: "" }));
      expect(report().paneCollapsed).toBeUndefined();
      expect(report().pick).toBeUndefined();
      await waitFor(() => expect(screen.getByRole("table")).toHaveTextContent("Docs drift check"));
    });

    it("reports the task items that need the person from any section", async () => {
      http
        .json("GET", "/api/tasks", reportFixture())
        .json("GET", "/api/tasks/state", stateFixture());
      render(<AppShell />);

      await waitFor(() =>
        expect(report().tasks).toEqual({
          needs: 3,
          items: [
            {
              id: "7",
              task: "docs-drift",
              name: "Docs drift check",
              state: "ready",
              text: "Three notes still reference the removed --legacy-index flag",
            },
            {
              id: "9",
              task: "dependency-updates",
              name: "Dependency updates",
              state: "due",
              text: "Four Go modules have minor updates",
            },
            {
              id: "8",
              task: "flaky-tests",
              name: "Flaky test triage",
              state: "needs-attention",
              text: "TestWatchHubDebounce failed 3 of the last 20 CI runs",
            },
          ],
        }),
      );
      expect(report().section).toBe("notes");

      // The app opens a task's page after a click on its notification.
      http
        .json("GET", "/api/tasks/runs", { runs: [] })
        .json("GET", "/api/tasks/chat/docs-drift", { error: "not found" }, 404);
      await send({ command: "task", task: "docs-drift" });
      expect(window.location.pathname).toBe("/tasks/docs-drift");
    });

    it("reads the task state again every minute, even while hidden", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      const hidden = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
      const state = stateFixture();
      http.json("GET", "/api/tasks", reportFixture()).json("GET", "/api/tasks/state", state);

      try {
        render(<AppShell />);
        await waitFor(() => expect(report().tasks?.needs).toBe(3));

        http.json("GET", "/api/tasks/state", { ...state, items: state.items.slice(1) });
        await act(() => vi.advanceTimersByTimeAsync(60_000));
        await waitFor(() => expect(report().tasks?.needs).toBe(2));
        expect(http.count("GET", "/api/tasks/state")).toBe(2);
      } finally {
        hidden.mockRestore();
        vi.useRealTimers();
      }
    });

    it("leaves ⌘K to the app", () => {
      render(<AppShell />);
      const focused = document.activeElement;

      fireEvent.keyDown(window, { key: "k", metaKey: true });

      expect(document.activeElement).toBe(focused);
    });

    it("does not bind browser section shortcuts in the desktop build", async () => {
      const originalPlatform = Object.getOwnPropertyDescriptor(Navigator.prototype, "platform");
      Object.defineProperty(navigator, "platform", { configurable: true, value: "MacIntel" });

      try {
        render(<AppShell />);
        await waitFor(() => expect(report().section).toBe("notes"));

        const event = new KeyboardEvent("keydown", {
          code: "Digit2",
          key: "™",
          altKey: true,
          metaKey: true,
          cancelable: true,
        });

        act(() => {
          window.dispatchEvent(event);
        });

        expect(event.defaultPrevented).toBe(false);
        expect(window.location.pathname).toBe("/notes");
      } finally {
        if (originalPlatform) Object.defineProperty(navigator, "platform", originalPlatform);
        else Reflect.deleteProperty(navigator, "platform");
      }
    });
  });

  it("switches sections with ⌥⌘1–6 on macOS and Ctrl+Shift+1–6 elsewhere in the browser build", async () => {
    statusReplies({ vaultName: "testvault", vaultPath: "/tmp/x" });
    http
      .json("GET", "/api/v1/agent/settings", settingsWith(readyStatus))
      .json("GET", "/api/v1/agent/status", readyStatus)
      .json("GET", "/api/tasks", reportFixture())
      .json("GET", "/api/tasks/state", stateFixture());

    const originalPlatform = Object.getOwnPropertyDescriptor(Navigator.prototype, "platform");

    try {
      Object.defineProperty(navigator, "platform", { configurable: true, value: "MacIntel" });
      render(<AppShell />);
      await screen.findByRole("navigation", { name: "Primary" });

      // Option changes event.key on macOS; matching uses event.code.
      const macEvent = new KeyboardEvent("keydown", {
        code: "Digit2",
        key: "™",
        altKey: true,
        metaKey: true,
        cancelable: true,
      });

      act(() => {
        window.dispatchEvent(macEvent);
      });
      expect(macEvent.defaultPrevented).toBe(true);
      await waitFor(() => expect(window.location.pathname).toBe("/ontology"));

      // IME composition events are ignored.
      const composing = new KeyboardEvent("keydown", {
        code: "Digit3",
        key: "£",
        altKey: true,
        metaKey: true,
        isComposing: true,
        cancelable: true,
      });

      act(() => {
        window.dispatchEvent(composing);
      });
      expect(composing.defaultPrevented).toBe(false);
      expect(window.location.pathname).toBe("/ontology");

      // Off macOS, Ctrl+Shift+1–6 switches sections.
      Object.defineProperty(navigator, "platform", { configurable: true, value: "Linux x86_64" });

      const linuxEvent = new KeyboardEvent("keydown", {
        code: "Digit3",
        key: "#",
        ctrlKey: true,
        shiftKey: true,
        cancelable: true,
      });

      act(() => {
        window.dispatchEvent(linuxEvent);
      });
      expect(linuxEvent.defaultPrevented).toBe(true);
      await waitFor(() => expect(window.location.pathname).toBe("/explorer"));

      const graphqlEvent = new KeyboardEvent("keydown", {
        code: "Digit6",
        key: "^",
        ctrlKey: true,
        shiftKey: true,
        cancelable: true,
      });

      act(() => {
        window.dispatchEvent(graphqlEvent);
      });
      expect(graphqlEvent.defaultPrevented).toBe(true);
      await waitFor(() => expect(window.location.pathname).toBe("/graphql"));
    } finally {
      if (originalPlatform) Object.defineProperty(navigator, "platform", originalPlatform);
      else Reflect.deleteProperty(navigator, "platform");
    }
  });
});
