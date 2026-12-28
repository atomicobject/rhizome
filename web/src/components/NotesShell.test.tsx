import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import { queryKeys } from "../api/queryKeys";
import { isString } from "../api/parse";
import type {
  OntologyNoteListItem,
  OntologySummaryResponse,
  OntologyTypeResponse,
  ViewCatalogEntry,
} from "../api/types";
import type {
  PublicGraphQLResult,
  PublicNode,
  PublicNodeDetailData,
} from "../api/publicGraphQLTypes";
import {
  deferredReply,
  emptyValidationGroupsReply,
  emptyValidationSummariesReply,
  graphQLRequestBody,
  jsonReply,
  type FakeFetchRequest,
  withFakeFetch,
} from "../test/fakeFetch";
import { withFakeEventSource } from "../test/fakeEventSource";
import { renderWithQueryClient as render } from "../test/renderWithQueryClient";
import { readyStatus, settingsWith } from "./AgentWorkspace.test-support";
import { PaneToggle, useChatShortcut } from "./ChatDrawer";
import { NotesShell } from "./NotesShell";
import { buildNotesLocation, selectionForType } from "./notesRoute";
import { resetPanesForTests } from "./shellPanes";
import { viewSegment } from "../test/workspaceView";
import { nativeRecordNode } from "../test/nativeRecordFixture";

const emptyGraph = { nodes: [], edges: [], truncated: false };

/** Notes with the app shell's pane toggle and shortcuts. */
function NotesWithPane() {
  useChatShortcut();

  return (
    <>
      <PaneToggle />
      <NotesShell />
    </>
  );
}

const summary: OntologySummaryResponse = {
  schemaPresent: true,
  totalNotes: 2,
  typedNotes: 2,
  untypedNotes: 0,
  ambiguousNotes: 0,
  issueNotes: 0,
  types: [
    { name: "Plan", label: "Plan", count: 1, issueCount: 0, role: "note" },
    { name: "Spec", label: "Spec", count: 1, issueCount: 0, role: "note" },
  ],
  interfaces: [],
};

function note(path: string, title: string, resolvedType: string): OntologyNoteListItem {
  return {
    ref: { notePath: path, kind: "NOTE" },
    path,
    title,
    resolvedType,
    hasIssues: false,
    updatedAt: 1_713_000_000,
  };
}

const planNote = note("plans/demo-plan.md", "Demo plan", "Plan");

const specNote = note("specs/demo-spec.md", "Demo spec", "Spec");

function typeDetail(typeName: string, notes: OntologyNoteListItem[]): OntologyTypeResponse {
  return {
    count: notes.length,
    issueCount: 0,
    type: { name: typeName, label: typeName, pluralLabel: `${typeName}s`, fields: [] },
    notes,
  };
}

const allNotes = typeDetail("All", [planNote, specNote]);

const planTable: ViewCatalogEntry = {
  id: "plans.default",
  name: "Plan table",
  generated: true,
  source: { kind: "ontology_type", type: "Plan" },
  mount: { kind: "type", type: "Plan", default: true },
  defaults: {},
  variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "plans.default",
    name: "Plan table",
    source: { kind: "ontology_type", type: "Plan" },
    mount: { kind: "type", type: "Plan", default: true },
    variants: { table: { columns: [{ field: "title", label: "Title" }] } },
  },
};

function viewExecution(view: ViewCatalogEntry) {
  return {
    view,
    variant: "table",
    state: {},
    columns: [{ field: "title", label: "Title" }],
    rows: [
      {
        ref: { notePath: planNote.path, kind: "NOTE" },
        path: planNote.path,
        title: planNote.title,
        resolvedType: "Plan",
      },
    ],
    pageInfo: { total: 1, offset: 0, first: 25, returned: 1, hasMore: false },
    definitionFingerprint: "definition",
    sourceFingerprint: "source",
    executionFingerprint: "execution",
  };
}

function publicNode(ref: string): PublicNode {
  const hash = ref.indexOf("#");
  const notePath = hash >= 0 ? ref.slice(0, hash) : ref;
  const suffix = hash >= 0 ? ref.slice(hash + 1) : "";
  const nodeId = suffix.startsWith("node:") ? suffix.slice("node:".length) : "";
  const fragment = nodeId ? "" : suffix;
  const kind = nodeId ? "EMBEDDED" : fragment ? "SECTION" : "NOTE";

  return {
    ref: {
      ref,
      kind,
      notePath,
      path: notePath,
      fragment: fragment || null,
      nodeId: nodeId || null,
    },
    nodeId: nodeId || `note:${notePath}`,
    nodeKind: kind,
    path: notePath,
    title: notePath,
    content: "",
    locator: {
      sourceLocator: ref,
      status: "linkable",
      exists: true,
      requiresFix: false,
    },
  };
}

function requestedRef(request: FakeFetchRequest): string {
  const ref = graphQLRequestBody(request).variables?.ref;

  return isString(ref) ? ref : "";
}

function nodeDetailReply(ref: string): PublicGraphQLResult<PublicNodeDetailData> {
  return { data: { node: publicNode(ref) } };
}

// The sidebar lists no notes (SPEC-0126 US8); a note opens from its URL.
function openNote(path: string) {
  act(() => {
    window.history.pushState({}, "", `/notes?note=${encodeURIComponent(path)}`);
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
}

describe("NotesShell", () => {
  const http = withFakeFetch();
  withFakeEventSource();

  beforeEach(() => {
    window.history.replaceState({}, "", "/notes");
    window.localStorage.clear();
    window.sessionStorage.clear();
    resetPanesForTests();
    // The sidebar's Files panel reads the folder graph.
    http.json("GET", "/api/v1/graphs/folders", {
      files: [],
      links: [],
      nestedTypes: [],
      truncated: false,
    });

    http
      .json("GET", "/api/v1/ontology/summary", summary)
      .json("GET", "/api/v1/ontology/types/__all__", allNotes)
      .json("GET", "/api/v1/ontology/types/Plan", typeDetail("Plan", [planNote]))
      .json("GET", "/api/v1/graphs/global", emptyGraph)
      .json("GET", "/api/v1/views", { views: [] })
      .json("GET", "/api/v2/validate", { status: "never_ran", generation: 0 })
      .onGraphQL("PublicNodeDetail", (request) => jsonReply(nodeDetailReply(requestedRef(request))))
      // All notes Home reads display titles for the notes it lists, and the open one's fields and text.
      .onGraphQL("HomeTitles", () => jsonReply({ data: { nodes: { items: [] } } }))
      .json("GET", "/api/v1/nodes/preview", { error: "not found" }, 404)
      .json("GET", "/api/v1/files/view", { path: "", content: "" });
  });

  it("hides Edit for an owned record using workspace capabilities", async () => {
    http.onGraphQL("PublicNodeDetail", (request) =>
      jsonReply({ data: { node: nativeRecordNode(requestedRef(request)) } }),
    );
    window.history.replaceState({}, "", "/notes?note=services.yaml#record:v1:booking");
    render(<NotesShell />);
    await waitFor(() => {
      expect(screen.getByRole("tab", { name: "Booking service" })).toBeVisible();
      expect(screen.getByText("Managed by AO KB. Change it with the AO KB skills.")).toBeVisible();
    });
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  });

  it("hides Edit and ignores the edit shortcut on an owned Markdown note", async () => {
    // Ownership marks a Markdown note read-only through the same capability as a record.
    const owned = (ref: string): PublicNode => {
      const node = nativeRecordNode(ref);
      const workspace = node.workspace!;

      return {
        ...node,
        title: "Owned claim",
        format: "markdown",
        content: "# Owned claim\n",
        workspace: {
          ...workspace,
          source: undefined,
          bodies: workspace.bodies?.map((body) => ({
            ...body,
            source: undefined,
            locator: "FILE",
          })),
          capabilities: { ...workspace.capabilities, readOnlyReason: "AO KB writes these." },
        },
      };
    };

    http.onGraphQL("PublicNodeDetail", (request) =>
      jsonReply({ data: { node: owned(requestedRef(request)) } }),
    );
    window.history.replaceState({}, "", "/notes?note=assertions/owned.md");
    render(<NotesShell />);
    await waitFor(() => expect(screen.getByText("AO KB writes these.")).toBeVisible());
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    fireEvent.keyDown(window, { key: "E", shiftKey: true, metaKey: true });
    expect(screen.queryByRole("status", { name: /Editing/ })).toBeNull();
    expect(screen.queryByText("Editing")).toBeNull();
  });

  it("loads sidebar and home data and retains each opened note tab", async () => {
    render(<NotesShell />);

    expect(await screen.findByRole("heading", { name: "All notes" })).toBeVisible();
    // One landmark and page heading name the workspace for assistive tech.
    const main = screen.getByRole("main", { name: "Notes workspace" });
    expect(within(main).getByRole("heading", { level: 1, name: "Notes" })).toBeInTheDocument();
    await screen.findByRole("button", { name: "All notes (2)" });
    expect(screen.getByRole("button", { name: "All notes (2)" })).toBeVisible();

    openNote(planNote.path);
    expect(await screen.findByRole("tab", { name: /demo-plan\.md/i })).toBeVisible();

    openNote(specNote.path);
    await waitFor(() => {
      expect(screen.getByRole("tab", { name: /demo-plan\.md/i })).toBeVisible();
      expect(screen.getByRole("tab", { name: /demo-spec\.md/i })).toBeVisible();
    });
  });

  it("opens Chat on Home only when asked, and the active note's context in one right pane that ] and the toggle control", async () => {
    render(<NotesWithPane />);
    await screen.findByRole("button", { name: "All notes (2)" });

    // Home has nothing of its own for the pane, so it keeps its width until
    // the person asks; then the pane holds Chat alone.
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
    expect(screen.queryByRole("tablist", { name: "Open notes" })).toBeNull();
    expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Show right pane" }));
    const home = await screen.findByRole("complementary", { name: "Chat" });
    expect(
      within(home)
        .getAllByRole("tab")
        .map((tab) => tab.textContent),
    ).toEqual(["Chat"]);
    fireEvent.click(within(home).getByRole("button", { name: "Hide right pane" }));

    // A note stays as the person left the pane: hidden, then on its last tab.
    openNote(planNote.path);
    expect(await screen.findByRole("button", { name: "Edit" })).toBeVisible();
    expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Show right pane" }));
    fireEvent.click(await screen.findByRole("tab", { name: "Info" }));
    expect(await screen.findByRole("complementary", { name: "Note context" })).toBeVisible();
    expect(screen.getByRole("tablist", { name: "Open notes" })).toBeVisible();
    expect(screen.getByRole("button", { name: "Edit" })).toBeVisible();

    fireEvent.keyDown(window, { key: "]" });
    await waitFor(() =>
      expect(screen.queryByRole("complementary", { name: "Note context" })).toBeNull(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Show right pane" }));
    expect(await screen.findByRole("complementary", { name: "Note context" })).toBeVisible();

    // F6 cycles the sidebar, the tab row, the note, and the right pane.
    const regions = [
      screen.getByRole("complementary", { name: "Notes navigation" }),
      document.querySelector(".notes-shell__tabs-row"),
      document.querySelector(".notes-shell__panel.is-active"),
      screen.getByRole("complementary", { name: "Note context" }),
    ];

    for (const region of regions) {
      fireEvent.keyDown(window, { key: "F6" });
      expect(region?.contains(document.activeElement)).toBe(true);
    }
  });

  it("shows the pane on Chat with ⌥⌘B, and hides it when Chat is showing", async () => {
    http.json("GET", "/api/agent/settings", settingsWith(readyStatus));
    render(<NotesWithPane />);
    await screen.findByRole("button", { name: "All notes (2)" });
    openNote(planNote.path);
    await screen.findByRole("complementary", { name: "Note context" });

    const chord = { code: "KeyB", key: "∫", altKey: true, metaKey: true, ctrlKey: true };

    const shortcut = navigator.platform.includes("Mac")
      ? { ...chord, ctrlKey: false }
      : { ...chord, metaKey: false };

    fireEvent.keyDown(window, shortcut);
    const pane = await screen.findByRole("complementary", { name: "Chat" });
    expect(within(pane).getByRole("tab", { name: "Chat" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await waitFor(() =>
      expect(within(pane).getByRole("textbox", { name: "Message" })).toHaveFocus(),
    );

    fireEvent.keyDown(window, shortcut);
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Chat" })).toBeNull());
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Show right pane" })).toHaveFocus(),
    );
  });

  it("returns focus to the pane toggle when the pane closes from inside", async () => {
    render(<NotesWithPane />);
    await screen.findByRole("button", { name: "All notes (2)" });

    openNote(planNote.path);
    const pane = await screen.findByRole("complementary", { name: "Note context" });

    // Keyboard activation: the close control holds focus when it is pressed.
    const close = within(pane).getByRole("button", { name: "Hide right pane" });

    close.focus();
    fireEvent.click(close);

    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Show right pane" })).toHaveFocus(),
    );
  });

  it("closes the active note tab when the desktop app asks, but never Home", async () => {
    render(<NotesShell />);

    await screen.findByRole("button", { name: "All notes (2)" });
    openNote(planNote.path);
    expect(await screen.findByRole("tab", { name: /demo-plan\.md/i })).toBeVisible();

    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:close-tab"));
    });
    await waitFor(() => expect(screen.queryByRole("tab", { name: /demo-plan\.md/i })).toBeNull());

    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:close-tab"));
    });
    // Home is still there, with the strip hidden while it is the only tab.
    expect(screen.getByRole("tab", { name: "Home", hidden: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("leaves note tabs alone when the desktop app asks while Notes is not on screen", async () => {
    const shell = render(<NotesShell />);

    await screen.findByRole("button", { name: "All notes (2)" });
    openNote(planNote.path);
    expect(await screen.findByRole("tab", { name: /demo-plan\.md/i })).toBeVisible();
    shell.rerender(<NotesShell active={false} />);

    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:close-tab"));
    });
    expect(screen.getByRole("tab", { name: /demo-plan\.md/i, hidden: true })).toBeInTheDocument();
  });

  it("activates visible note tabs by index or 'last' on rhizome:select-tab and ignores out-of-range indices", async () => {
    const shell = render(<NotesShell />);

    await screen.findByRole("button", { name: "All notes (2)" });
    openNote(planNote.path);
    openNote(specNote.path);
    const homeTab = () => screen.getByRole("tab", { name: "Home" });
    const planTab = () => screen.getByRole("tab", { name: /demo-plan\.md/i });
    const specTab = () => screen.getByRole("tab", { name: /demo-spec\.md/i });
    expect(await screen.findByRole("tab", { name: /demo-spec\.md/i })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    // Index 0 selects Home.
    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:select-tab", { detail: { index: 0 } }));
    });
    await waitFor(() => expect(homeTab()).toHaveAttribute("aria-selected", "true"));
    expect(homeTab()).toHaveFocus();

    // Index 1 selects the first note tab.
    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:select-tab", { detail: { index: 1 } }));
    });
    await waitFor(() => expect(planTab()).toHaveAttribute("aria-selected", "true"));

    // Out-of-range index leaves the active tab unchanged.
    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:select-tab", { detail: { index: 5 } }));
    });
    expect(planTab()).toHaveAttribute("aria-selected", "true");

    // "last" selects the final tab.
    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:select-tab", { detail: { index: "last" } }));
    });
    await waitFor(() => expect(specTab()).toHaveAttribute("aria-selected", "true"));

    // Inactive Notes ignores the event.
    shell.rerender(<NotesShell active={false} />);
    act(() => {
      window.dispatchEvent(new CustomEvent("rhizome:select-tab", { detail: { index: 0 } }));
    });
    expect(screen.getByRole("tab", { name: /demo-spec\.md/i, hidden: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("opens a group and a type from All notes Home as the rail does", async () => {
    http
      .json("GET", "/api/v1/ontology/summary", {
        ...summary,
        types: summary.types?.map((type) => ({ ...type, displayGroup: "Delivery" })),
      })
      .json("GET", "/api/v1/views", {
        views: [],
        targets: [
          {
            kind: "workspace",
            name: "",
            choices: [{ id: "builtin:home", name: "Home", renderer: "home" }],
            defaultChoiceId: "builtin:home",
            panel: { kind: "none" },
          },
        ],
      });
    render(<NotesShell />);

    const groups = await screen.findByRole("navigation", { name: "In this vault" });
    fireEvent.click(within(groups).getByRole("button", { name: /^Delivery/ }));
    await waitFor(() =>
      expect(window.location.pathname).toBe(
        new URL(buildNotesLocation({ selection: { kind: "group", group: "Delivery" } }), "http://x")
          .pathname,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: /^All notes/ }));
    fireEvent.click(await screen.findByRole("button", { name: "Browse all notes" }));
    const types = await screen.findByRole("table", { name: "All notes by type" });
    fireEvent.click(within(types).getByRole("button", { name: "Plans" }));
    fireEvent.click(await screen.findByRole("button", { name: "List them all" }));
    await waitFor(() =>
      expect(window.location.pathname).toBe(
        new URL(buildNotesLocation({ selection: selectionForType("Plan") }), "http://x").pathname,
      ),
    );
  });

  it("opens Recently changed as Home's catch-up and leaves it from All notes", async () => {
    render(<NotesShell />);

    const rail = await screen.findByRole("button", { name: "Recently changed" });
    fireEvent.click(rail);
    await waitFor(() => expect(rail).toHaveAttribute("aria-current", "page"));
    const params = new URLSearchParams(window.location.search);
    expect(params.get("presentation")).toBe("builtin:home");
    expect(params.get("home")).toBe("recent");
    expect(await screen.findByRole("button", { name: "Mark caught up" })).toBeVisible();
    expect(screen.getByRole("button", { name: /^All notes/ })).not.toHaveAttribute("aria-current");

    fireEvent.click(screen.getByRole("button", { name: /^All notes/ }));
    await waitFor(() => expect(rail).not.toHaveAttribute("aria-current"));
    expect(new URLSearchParams(window.location.search).get("home")).toBeNull();
  });

  it("opens Problems in place of Home from the left rail, with no tab strip", async () => {
    http.json("GET", "/api/v1/ontology/types/__issues__", typeDetail("Issues", []));
    render(<NotesShell />);

    fireEvent.click(await screen.findByRole("button", { name: "Problems" }));
    expect(await screen.findByRole("tab", { name: "Problems", hidden: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(window.location.pathname).toBe("/notes/issues");
    // Pages open under the page header; the strip shows only with a note tab open.
    expect(screen.queryByRole("tablist", { name: "Open notes" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /^All notes/ }));
    await waitFor(() => expect(window.location.pathname).toBe("/notes"));
    await waitFor(() =>
      expect(screen.queryByRole("tab", { name: "Problems", hidden: true })).toBeNull(),
    );
    fireEvent.click(screen.getByRole("button", { name: "Problems" }));
    await waitFor(() => expect(window.location.pathname).toBe("/notes/issues"));
    expect(screen.getAllByRole("tab", { name: "Problems", hidden: true })).toHaveLength(1);
  });

  it("recovers one review across Home and Problems and waits for both server and snapshot", async () => {
    window.history.replaceState({}, "", "/notes/issues");
    const key = "rhizome:validation-repair-review";
    const path = "/api/v1/validation/repair-reviews/review-1";

    const saved = {
      id: "review-1",
      vaultIdentity: "vault",
      generation: 7,
      planFingerprint: "prepared-7",
      selectionFingerprint: "selection-1",
      actionIds: ["fix"],
      transactionIds: ["transaction"],
      affectedPaths: ["notes/a.md"],
      preview: [],
      state: "pending",
    };

    sessionStorage.setItem(key, JSON.stringify(saved));
    const validation = deferredReply<unknown>();
    http.on("GET", "/api/v2/validate", () => validation.promise);
    http.on("POST", "/api/v1/validation/groups", emptyValidationGroupsReply);
    http.on("POST", "/api/v1/validation/summaries", emptyValidationSummariesReply);
    http.json("GET", "/api/v1/validation/diagnostics", {
      generation: 7,
      diagnostics: [],
      returned: 0,
      total: 0,
    });
    http.json("GET", path, { error: "Starting", code: "INDEX_INITIALIZING" }, 503);
    render(<NotesShell />);
    const retry = await screen.findByRole("button", { name: "Retry loading review" });
    expect(http.count("GET", path)).toBe(1);
    const save = screen.getByRole("button", { name: "Save fixes" });
    expect(save).toBeDisabled();
    http.json("GET", path, { ...saved, summaryFingerprint: "summary-7" });
    fireEvent.click(retry);
    await waitFor(() => expect(retry).not.toBeInTheDocument());
    await waitFor(() => expect(sessionStorage.getItem(key)).toContain("summary-7"));
    expect(save).toBeDisabled();

    await act(async () => {
      validation.resolve({
        status: "ok",
        health: "current_issues",
        generation: 7,
        publishedGeneration: 7,
        snapshot: {
          vaultIdentity: "vault",
          generation: 7,
          repairPlanFingerprint: "summary-7",
          completion: "complete",
          selectedChecks: ["link_hygiene"],
          checks: [{ check: "link_hygiene", outcome: "completed", issueCount: 1, durationMs: 2 }],
          issueCount: 1,
          finishedAt: 1,
        },
      });
      await validation.promise;
    });
    await waitFor(() => expect(save).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Return to issues" }));
    expect(await screen.findByRole("region", { name: "Problems" })).toBeVisible();
    expect(sessionStorage.getItem(key)).toBeNull();
  });

  it("keeps the Problems scope in its retained panel while a note tab is active", async () => {
    window.history.replaceState(
      {},
      "",
      "/notes/issues?issueScopeKind=note&issueScopeKey=specs%2Fdemo-spec.md",
    );
    http.json("GET", "/api/v1/ontology/types/__issues__", typeDetail("Issues", []));
    render(<NotesShell />);

    const problemsPanel = document.getElementById("panel-collection:issues");
    expect(problemsPanel).not.toBeNull();
    expect(await within(problemsPanel!).findByText("note · specs/demo-spec.md")).toBeVisible();

    act(() => {
      window.history.pushState({}, "", "/notes/issues?note=plans%2Fdemo-plan.md");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    await waitFor(() =>
      expect(screen.getByRole("tab", { name: /demo-plan\.md/i })).toHaveAttribute(
        "aria-selected",
        "true",
      ),
    );
    expect(within(problemsPanel!).getByText("note · specs/demo-spec.md")).toBeInTheDocument();
  });

  it("shows an unavailable home with retry when the summary request fails", async () => {
    let attempts = 0;
    http.on("GET", "/api/v1/ontology/summary", () => {
      attempts += 1;

      return attempts === 1
        ? jsonReply({ error: "Summary request failed" }, 500)
        : jsonReply(summary);
    });

    render(<NotesShell />);

    expect(await screen.findByText(/Workspace data is unavailable/)).toBeVisible();
    expect(screen.queryByText("0 notes")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Retry connection" }));
    await waitFor(() => expect(attempts).toBe(2));
    await waitFor(() => expect(screen.queryByText(/Workspace data is unavailable/)).toBeNull());
    expect(document.querySelector(".type-workspace-header h2")).toHaveTextContent("All notes");
  });

  it("shows a retryable type failure and does not present zero notes as loaded data", async () => {
    window.history.replaceState({}, "", "/notes/spec");
    let attempts = 0;
    http.on("GET", "/api/v1/ontology/types/Spec", () => {
      attempts += 1;

      return attempts === 1
        ? jsonReply({ error: "Specs request failed" }, 500)
        : jsonReply(typeDetail("Spec", [note("specs/recovered.md", "Recovered spec", "Spec")]));
    });

    render(<NotesShell />);

    expect((await screen.findAllByText("Specs request failed")).length).toBeGreaterThan(0);
    expect(screen.getAllByRole("button", { name: "Retry" }).length).toBeGreaterThan(0);
    fireEvent.click(screen.getAllByRole("button", { name: "Retry" })[0]);

    await waitFor(() => expect(attempts).toBe(2));
    expect((await screen.findAllByText("Recovered spec")).length).toBeGreaterThan(0);
  });

  it("keeps cached type notes visible when a refresh fails", async () => {
    window.history.replaceState({}, "", "/notes/spec");
    let attempts = 0;
    http.on("GET", "/api/v1/ontology/types/Spec", () => {
      attempts += 1;

      return attempts === 1
        ? jsonReply(typeDetail("Spec", [note("specs/cached.md", "Cached spec", "Spec")]))
        : jsonReply({ error: "Refresh failed" }, 500);
    });

    const { queryClient } = render(<NotesShell />);
    expect((await screen.findAllByText("Cached spec")).length).toBeGreaterThan(0);

    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.ontology.type("Spec") });
    });
    await waitFor(() => expect(attempts).toBe(2));

    expect(screen.getAllByText("Cached spec").length).toBeGreaterThan(0);
    expect(screen.queryByText("Could not load this note list")).toBeNull();
  });

  it("drops the prior type list while the newly selected type is loading", async () => {
    window.history.replaceState({}, "", "/notes/plan");
    const specReply = deferredReply<OntologyTypeResponse>();
    http
      .json("GET", "/api/v1/ontology/types/Plan", typeDetail("Plan", [planNote]))
      .on("GET", "/api/v1/ontology/types/Spec", () => specReply.promise);

    render(<NotesShell />);
    expect((await screen.findAllByText("Demo plan")).length).toBeGreaterThan(0);

    fireEvent.click(await screen.findByRole("button", { name: "Spec (1)" }));
    await waitFor(() => expect(http.count("GET", "/api/v1/ontology/types/Spec")).toBe(1));
    expect(screen.queryByText("Demo plan")).toBeNull();

    specReply.resolve(typeDetail("Spec", [specNote]));
    expect((await screen.findAllByText("Demo spec")).length).toBeGreaterThan(0);
    expect(screen.queryByText("Demo plan")).toBeNull();
  });

  it("shows type loading and ignores a late response from the previous selection", async () => {
    window.history.replaceState({}, "", "/notes/plan");
    const planReply = deferredReply<OntologyTypeResponse>();
    const specReply = deferredReply<OntologyTypeResponse>();
    http
      .on("GET", "/api/v1/ontology/types/Plan", () => planReply.promise)
      .on("GET", "/api/v1/ontology/types/Spec", () => specReply.promise);

    render(<NotesShell />);
    await waitFor(() => expect(http.count("GET", "/api/v1/ontology/types/Plan")).toBe(1));

    fireEvent.click(await screen.findByRole("button", { name: "Spec (1)" }));
    await waitFor(() => expect(http.count("GET", "/api/v1/ontology/types/Spec")).toBe(1));
    specReply.resolve(typeDetail("Spec", [specNote]));
    expect((await screen.findAllByText("Demo spec")).length).toBeGreaterThan(0);

    planReply.resolve(typeDetail("Plan", [planNote]));
    await waitFor(() => expect(screen.queryByText("Demo plan")).toBeNull());
  });

  it("opens a type's generated table by default despite a legacy table preference", async () => {
    window.localStorage.setItem("rhizome:notes:viewModeByType", JSON.stringify({ Plan: "table" }));
    window.history.replaceState({}, "", "/notes");
    http
      .json("GET", "/api/v1/views", {
        views: [planTable],
        targets: [
          {
            kind: "type",
            name: "Plan",
            defaultChoiceId: "plan-table",
            choices: [
              { id: "builtin:overview", name: "Overview", renderer: "overview" },
              {
                id: "plan-table",
                name: "Table",
                renderer: "table",
                viewId: planTable.id,
                variant: "table",
              },
            ],
          },
        ],
      })
      .json("POST", "/api/v1/views/plans.default/execute", viewExecution(planTable));

    const rendered = render(<NotesShell />);
    fireEvent.click(await screen.findByRole("button", { name: "Expand Other" }));
    fireEvent.click(await screen.findByRole("button", { name: "Plan (1)" }));

    await waitFor(() => expect(http.count("POST", "/api/v1/views/plans.default/execute")).toBe(1));
    expect(window.location.search).not.toContain("view=");
    expect(viewSegment("Table")).toHaveAttribute("aria-pressed", "true");
    // A generated view is named for its type.
    expect(screen.getByRole("region", { name: "Plan view" })).toBeVisible();

    rendered.rerender(<NotesShell active={false} />);
    await act(async () => {
      await rendered.queryClient.invalidateQueries({ queryKey: queryKeys.views.all() });
    });
    expect(http.count("POST", "/api/v1/views/plans.default/execute")).toBe(1);
  });
});
