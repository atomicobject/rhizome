import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import type { OntologyEditOp, OntologyEditSessionResponse, ViewCatalogEntry } from "../api/types";
import {
  CHAT_RESULT_MESSAGE,
  EDIT_SESSION_HELLO_MESSAGE,
  EDIT_SESSION_MESSAGE,
  HEADER_ACTION_MESSAGE,
  HEADER_SHOWN_MESSAGE,
  OPEN_COLLECTION_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_NOTE_MESSAGE,
  OPEN_NODE_MESSAGE,
  OPEN_SEARCH_MESSAGE,
  OPEN_VIEW_MESSAGE,
  PARAMS_CHANGED_MESSAGE,
  SEND_TO_CHAT_MESSAGE,
  SET_FULL_WINDOW_MESSAGE,
  SET_HEADER_MESSAGE,
  STAGE_OPS_MESSAGE,
  STAGE_RESULT_MESSAGE,
  VAULT_EVENT_MESSAGE,
  VIEW_PARAMS_MESSAGE,
  VIEW_RENDERED_MESSAGE,
  type ViewMessage,
} from "../lib/customViewMessages";
import { isPlainObject } from "../api/parse";
import { publishVaultEvent } from "../query/vaultEvents";
import { setChatAvailable } from "./chat/chatSession";
import { CustomViewFrame } from "./CustomViewFrame";
import { TypeWorkspaceHeader } from "./TypeWorkspaceHeader";
import { useViewHeaderSlotRefs, ViewHeader, ViewHeaderSlotsProvider } from "./ConfiguredViewHeader";

/** A group's header above a framed view, as HomeTab draws it. */
function GroupPage() {
  const header = useViewHeaderSlotRefs();

  return (
    <ViewHeaderSlotsProvider value={header.slots}>
      <TypeWorkspaceHeader
        typeName=""
        label="Knowledge Base"
        eyebrow="Display group"
        totalNotes={null}
        issueCount={undefined}
        meanRelations={null}
        showStats={false}
        toolsRef={header.toolsRef}
        subtitleRef={header.subtitleRef}
        tabToolsRef={header.tabToolsRef}
        viewSelector={<span>Home</span>}
      />
      <CustomViewFrame view={view} session={null} onOpenNote={vi.fn()} onStageOps={vi.fn()} />
    </ViewHeaderSlotsProvider>
  );
}

/** A standalone page's header, which has one view, so its tabs are the view's to fill. */
function StandalonePage() {
  const header = useViewHeaderSlotRefs();

  return (
    <ViewHeaderSlotsProvider value={header.slots}>
      <ViewHeader
        title="Work"
        toolsRef={header.toolsRef}
        tabToolsRef={header.tabToolsRef}
        tabsRef={header.tabsRef}
        tabs={<span />}
      />
      <CustomViewFrame view={view} session={null} onOpenNote={vi.fn()} onStageOps={vi.fn()} />
    </ViewHeaderSlotsProvider>
  );
}

const view: ViewCatalogEntry = {
  id: "poc.action-board",
  name: "Action Board",
  source: { kind: "custom", entry: "action-board.tsx" },
  mount: { kind: "standalone" },
  defaults: {},
  variants: {},
  definition: {
    apiVersion: "rhizome.view.v1",
    id: "poc.action-board",
    name: "Action Board",
    source: { kind: "custom", entry: "action-board.tsx" },
    mount: { kind: "standalone" },
    variants: {},
  },
};

// oxlint-disable-next-line anti-slop/no-unknown-parameters -- Tests intentionally send malformed postMessage payloads.
function post(source: MessageEventSource | null, origin: string, data: unknown) {
  window.dispatchEvent(new MessageEvent("message", { source, origin, data }));
}

/** The newest frame, which a new address loads into beside the one on screen. */
function newestFrame() {
  return screen.getAllByTitle<HTMLIFrameElement>("Action Board").at(-1)!;
}

describe("CustomViewFrame", () => {
  it("draws a page's own sections as tabs beside its title", () => {
    render(<StandalonePage />);
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const sent = vi.spyOn(frame.contentWindow!, "postMessage");

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: SET_HEADER_MESSAGE,
        header: {
          switch: {
            id: "tab",
            label: "Work",
            value: "inflight",
            place: "tabs",
            options: [
              { value: "inflight", label: "In flight", count: 3 },
              { value: "owed", label: "Owed checks", count: 21 },
              { value: "shipped", label: "Shipped" },
            ],
          },
        },
      }),
    );

    const open = screen.getByRole("tab", { name: "In flight 3" });
    expect(screen.getByRole("tablist", { name: "Work" })).toContainElement(open);
    expect(open).toHaveAttribute("aria-selected", "true");

    const choice = (value: string) => [
      { type: HEADER_ACTION_MESSAGE, id: "tab", value },
      window.location.origin,
    ];

    fireEvent.click(screen.getByRole("tab", { name: "Owed checks 21" }));
    expect(sent).toHaveBeenLastCalledWith(...choice("owed"));
    fireEvent.keyDown(open, { key: "ArrowLeft" });
    expect(sent).toHaveBeenLastCalledWith(...choice("shipped"));
    expect(screen.getByRole("tab", { name: "Shipped" })).toHaveFocus();
  });

  it("gives sections that arrive late a second line when they do not fit the first", async () => {
    vi.spyOn(Element.prototype, "scrollWidth", "get").mockImplementation(function (this: Element) {
      return this.getAttribute("role") === "tablist" ? 500 : 0;
    });
    const { container } = render(<StandalonePage />);
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const row = container.querySelector(".view-header__title-row");
    expect(row).toHaveAttribute("data-fit", "full");

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: SET_HEADER_MESSAGE,
        header: {
          switch: {
            id: "tab",
            label: "Work",
            value: "owed",
            place: "tabs",
            options: [
              { value: "owed", label: "Owed checks" },
              { value: "shipped", label: "Shipped" },
            ],
          },
        },
      }),
    );
    await waitFor(() => expect(row).toHaveAttribute("data-fit", "wrap"));
    vi.restoreAllMocks();
  });

  it("draws the view's header chrome in the header above it and sends choices back", () => {
    const { container } = render(<GroupPage />);
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const sent = vi.spyOn(frame.contentWindow!, "postMessage");
    const subtitle = container.querySelector(".view-header__subtitle")!;

    // The kind shows until the view names its own subtitle.
    expect(subtitle).toHaveAttribute("data-fallback", "Display group");
    expect(subtitle).toBeEmptyDOMElement();

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: SET_HEADER_MESSAGE,
        header: {
          subtitle: "Harborview",
          actions: [
            { id: "search", label: "Search the KB", icon: "search" },
            { id: "home", label: "Back to vault Home", icon: "arrow-up-left", place: "tabs" },
          ],
          switch: {
            id: "mode",
            label: "Read the decision as",
            value: "answer",
            options: [
              { value: "answer", label: "Answer" },
              { value: "compare", label: "Compare" },
            ],
          },
        },
      }),
    );

    expect(sent).toHaveBeenCalledWith(
      { type: HEADER_SHOWN_MESSAGE, shown: true },
      window.location.origin,
    );
    expect(subtitle).toHaveTextContent("Harborview");
    const tabRow = container.querySelector(".view-header__tab-tools")!;
    expect(tabRow).toContainElement(screen.getByRole("button", { name: "Back to vault Home" }));
    expect(screen.getByRole("radio", { name: "Answer" })).toBeChecked();

    fireEvent.click(screen.getByRole("button", { name: "Search the KB" }));
    fireEvent.click(screen.getByRole("radio", { name: "Compare" }));
    expect(sent).toHaveBeenCalledWith(
      { type: HEADER_ACTION_MESSAGE, id: "search" },
      window.location.origin,
    );
    expect(sent).toHaveBeenCalledWith(
      { type: HEADER_ACTION_MESSAGE, id: "mode", value: "compare" },
      window.location.origin,
    );

    act(() =>
      post(frame.contentWindow, window.location.origin, { type: SET_HEADER_MESSAGE, header: null }),
    );
    expect(subtitle).toBeEmptyDOMElement();
    expect(screen.queryByRole("button", { name: "Search the KB" })).toBeNull();
  });

  it("tells a view without a header above it to draw its own controls", () => {
    render(
      <CustomViewFrame view={view} session={null} onOpenNote={vi.fn()} onStageOps={vi.fn()} />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const sent = vi.spyOn(frame.contentWindow!, "postMessage");

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: SET_HEADER_MESSAGE,
        header: { subtitle: "Harborview" },
      }),
    );
    expect(sent).toHaveBeenCalledWith(
      { type: HEADER_SHOWN_MESSAGE, shown: false },
      window.location.origin,
    );
  });

  it("frames the view's standalone URL and opens notes the view asks for", () => {
    const onOpenNote = vi.fn();
    render(
      <CustomViewFrame view={view} session={null} onOpenNote={onOpenNote} onStageOps={vi.fn()} />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");

    expect(frame.getAttribute("src")).toBe("/views/poc.action-board?hosted=1");
    expect(frame.hasAttribute("sandbox")).toBe(false);

    const message: ViewMessage = { type: OPEN_NOTE_MESSAGE, path: "docs/a.md" };
    post(window, window.location.origin, message);
    post(frame.contentWindow, "https://elsewhere.example", message);
    post(frame.contentWindow, window.location.origin, { type: OPEN_NOTE_MESSAGE, path: 7 });
    expect(onOpenNote).not.toHaveBeenCalled();

    post(frame.contentWindow, window.location.origin, message);
    expect(onOpenNote).toHaveBeenCalledExactlyOnceWith("docs/a.md", "activate");

    post(frame.contentWindow, window.location.origin, { ...message, beside: true });
    expect(onOpenNote).toHaveBeenLastCalledWith("docs/a.md", "beside");
  });

  it("bridges canonical navigation only from mounted frames and remounts for a new subject", async () => {
    const onOpenNode = vi.fn();
    const onOpenView = vi.fn();

    const props = {
      view,
      session: null,
      onOpenNote: vi.fn(),
      onStageOps: vi.fn(),
      onOpenNode,
      onOpenView,
    };

    const { rerender } = render(
      <CustomViewFrame {...props} context={{ kind: "group", group: "Delivery" }} />,
    );

    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const source = frame.contentWindow;
    const ref = { notePath: "docs/a.md", fragment: "^story", nodeId: "story", kind: "EMBEDDED" };

    const message: ViewMessage = {
      type: OPEN_NODE_MESSAGE,
      ref,
      view: "story-detail",
      beside: true,
    };

    post(window, window.location.origin, message);
    post(source, "https://elsewhere.test", message);
    expect(onOpenNode).not.toHaveBeenCalled();
    post(source, window.location.origin, message);
    expect(onOpenNode).toHaveBeenCalledExactlyOnceWith(ref, { view: "story-detail", beside: true });
    post(source, window.location.origin, {
      type: OPEN_VIEW_MESSAGE,
      id: "delivery",
      context: { kind: "group", group: "Delivery" },
    });
    expect(onOpenView).toHaveBeenCalledExactlyOnceWith("delivery", {
      kind: "group",
      group: "Delivery",
    });
    expect(frame.src).toContain("context=");

    rerender(<CustomViewFrame {...props} context={{ kind: "group", group: "Knowledge" }} />);
    const next = newestFrame();
    expect(next).not.toBe(frame);

    // The view on screen still answers while the next one loads.
    post(source, window.location.origin, message);
    expect(onOpenNode).toHaveBeenCalledTimes(2);

    fireEvent.load(next);
    await waitFor(() => expect(frame).not.toBeInTheDocument());
    post(source, window.location.origin, message);
    expect(onOpenNode).toHaveBeenCalledTimes(2);
  });

  it("answers an edit from the view on screen after returning to it before the next loaded", async () => {
    let settle: () => void = () => undefined;

    const onStageOps = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          settle = resolve;
        }),
    );

    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps };
    const delivery = { kind: "group", group: "Delivery" } as const;
    const { rerender } = render(<CustomViewFrame {...props} context={delivery} />);
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const sent = vi.spyOn(frame.contentWindow!, "postMessage");

    post(frame.contentWindow, window.location.origin, {
      type: STAGE_OPS_MESSAGE,
      requestId: "stage-1",
      ops: [{ kind: "setField", path: "a.md", field: "title" }],
    });
    rerender(<CustomViewFrame {...props} context={{ kind: "group", group: "Knowledge" }} />);
    settle();
    await waitFor(() =>
      expect(sent).toHaveBeenCalledWith(
        { type: STAGE_RESULT_MESSAGE, requestId: "stage-1" },
        window.location.origin,
      ),
    );

    rerender(<CustomViewFrame {...props} context={delivery} />);
    expect(screen.getByTitle("Action Board")).toBe(frame);
  });

  it("refuses a chat request from a view in a hidden tab or being replaced", () => {
    setChatAvailable(true);
    onTestFinished(() => setChatAvailable(false));

    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps: vi.fn() };

    const { container, rerender } = render(
      <div inert>
        <CustomViewFrame {...props} context={{ kind: "group", group: "Delivery" }} />
      </div>,
    );

    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const sent = vi.spyOn(frame.contentWindow!, "postMessage");
    const request = { type: SEND_TO_CHAT_MESSAGE, text: "Summarize this", mode: "draft" };

    post(frame.contentWindow, window.location.origin, { ...request, requestId: "c1" });
    expect(sent).toHaveBeenLastCalledWith(
      {
        type: CHAT_RESULT_MESSAGE,
        requestId: "c1",
        error: expect.stringContaining("not on screen"),
      },
      window.location.origin,
    );

    container.querySelector("[inert]")!.removeAttribute("inert");
    post(frame.contentWindow, window.location.origin, { ...request, requestId: "c2" });
    expect(sent).toHaveBeenLastCalledWith(
      { type: CHAT_RESULT_MESSAGE, requestId: "c2" },
      window.location.origin,
    );

    // A new address loads beside the view on screen, which no longer owns the page.
    rerender(
      <div>
        <CustomViewFrame {...props} context={{ kind: "group", group: "Knowledge" }} />
      </div>,
    );
    expect(newestFrame()).not.toBe(frame);
    post(frame.contentWindow, window.location.origin, { ...request, requestId: "c3" });
    expect(sent).toHaveBeenLastCalledWith(
      expect.objectContaining({ requestId: "c3", error: expect.stringContaining("not on screen") }),
      window.location.origin,
    );
  });

  it("gives the window only to the view on screen, without remounting it", () => {
    window.history.replaceState({}, "", "/notes?view=poc.action-board&tab=health");
    onTestFinished(() => window.history.replaceState({}, "", "/"));
    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps: vi.fn() };

    const { container } = render(
      <div inert>
        <CustomViewFrame {...props} />
      </div>,
    );

    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");

    const ask = (full: boolean | string) =>
      act(() =>
        post(frame.contentWindow, window.location.origin, { type: SET_FULL_WINDOW_MESSAGE, full }),
      );

    ask(true);
    expect(window.location.search).toBe("?view=poc.action-board&tab=health");

    container.querySelector("[inert]")!.removeAttribute("inert");
    ask("yes");
    expect(window.location.search).toBe("?view=poc.action-board&tab=health");

    ask(true);
    expect(window.location.search).toBe("?view=poc.action-board&tab=health&full=1");
    expect(screen.getByTitle("Action Board")).toBe(frame);

    ask(false);
    expect(window.location.search).toBe("?view=poc.action-board&tab=health");
  });

  it("keeps the current view on screen until the next one has loaded", async () => {
    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps: vi.fn() };

    const { rerender } = render(
      <CustomViewFrame {...props} context={{ kind: "group", group: "Delivery" }} />,
    );

    const current = screen.getByTitle<HTMLIFrameElement>("Action Board");

    rerender(<CustomViewFrame {...props} context={{ kind: "group", group: "Knowledge" }} />);
    const next = newestFrame();

    expect(current).toBeInTheDocument();
    expect(current).not.toHaveAttribute("data-incoming");
    expect(next).toHaveAttribute("data-incoming");

    fireEvent.load(next);
    await waitFor(() => expect(current).not.toBeInTheDocument());
    expect(screen.getByTitle("Action Board")).toBe(next);
    expect(next).not.toHaveAttribute("data-incoming");
  });

  it("waits for a starting kit view to announce its first render", async () => {
    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps: vi.fn() };

    const { rerender } = render(
      <CustomViewFrame {...props} context={{ kind: "group", group: "Delivery" }} />,
    );

    const current = screen.getByTitle<HTMLIFrameElement>("Action Board");

    rerender(<CustomViewFrame {...props} context={{ kind: "group", group: "Knowledge" }} />);
    const next = newestFrame();

    // jsdom builds no document for the view's URL, so stand in a starting kit page's root.
    const root = document.createElement("html");
    root.dataset.rhizomeView = "starting";
    Object.defineProperty(next.contentWindow!.document, "documentElement", { value: root });
    fireEvent.load(next);
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(current).toBeInTheDocument();

    post(next.contentWindow, window.location.origin, { type: VIEW_RENDERED_MESSAGE });
    await waitFor(() => expect(current).not.toBeInTheDocument());
  });

  it("opens GraphQL refs and node view contexts with null optional fields", () => {
    const onOpenNode = vi.fn();
    const onOpenView = vi.fn();
    render(
      <CustomViewFrame
        view={view}
        session={null}
        onOpenNote={vi.fn()}
        onStageOps={vi.fn()}
        onOpenNode={onOpenNode}
        onOpenView={onOpenView}
      />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow;

    const ref = {
      notePath: "Inbox/IP opportunity.md",
      kind: "NOTE",
      typeName: "IPOpportunity",
      fragment: null,
      nodeId: null,
      structuralFingerprint: null,
      parentId: null,
      startByte: null,
      endByte: null,
    };

    post(frame, window.location.origin, { type: OPEN_NODE_MESSAGE, ref, beside: true });
    expect(onOpenNode).toHaveBeenCalledExactlyOnceWith(
      { notePath: ref.notePath, kind: "NOTE", typeName: "IPOpportunity" },
      { view: undefined, beside: true },
    );
    post(frame, window.location.origin, {
      type: OPEN_VIEW_MESSAGE,
      id: "opportunity-detail",
      context: { kind: "node", type: "IPOpportunity", ref },
    });
    expect(onOpenView).toHaveBeenCalledExactlyOnceWith("opportunity-detail", {
      kind: "node",
      type: "IPOpportunity",
      ref: { notePath: ref.notePath, kind: "NOTE", typeName: "IPOpportunity" },
    });
    expect(ref.fragment).toBeNull();
  });

  it("warns with the rejected message type and reason only for its own frame", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined);
    const onOpenNode = vi.fn();
    render(
      <CustomViewFrame
        view={view}
        session={null}
        onOpenNote={vi.fn()}
        onStageOps={vi.fn()}
        onOpenNode={onOpenNode}
      />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow;

    const message = {
      type: OPEN_NODE_MESSAGE,
      ref: { notePath: "a.md", kind: "NOTE", fragment: 7 },
    };

    post(window, window.location.origin, message);
    post(frame, "https://elsewhere.test", message);
    expect(warn).not.toHaveBeenCalled();
    post(frame, window.location.origin, message);
    expect(warn).toHaveBeenLastCalledWith(
      expect.stringContaining(OPEN_NODE_MESSAGE),
      expect.stringContaining("ref"),
    );
    post(frame, window.location.origin, { type: OPEN_VIEW_MESSAGE, id: "detail", context: {} });
    expect(warn).toHaveBeenLastCalledWith(
      expect.stringContaining(OPEN_VIEW_MESSAGE),
      expect.stringContaining("context"),
    );
    expect(onOpenNode).not.toHaveBeenCalled();
    warn.mockRestore();
  });

  it("does not deliver an old stage result into a newly mounted context", async () => {
    let settle: () => void = () => undefined;

    const onStageOps = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          settle = resolve;
        }),
    );

    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps };

    const { rerender } = render(
      <CustomViewFrame {...props} context={{ kind: "group", group: "Delivery" }} />,
    );

    const oldFrame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow;
    post(oldFrame, window.location.origin, {
      type: STAGE_OPS_MESSAGE,
      requestId: "stage-1",
      ops: [{ kind: "setField", path: "a.md", field: "title" }],
    });

    rerender(<CustomViewFrame {...props} context={{ kind: "group", group: "Other" }} />);

    const sent = vi.spyOn(newestFrame().contentWindow!, "postMessage");

    settle();
    await Promise.resolve();
    expect(sent).not.toHaveBeenCalled();
  });

  it("bridges the workspace edit session to the view", async () => {
    const op: OntologyEditOp = { kind: "setField", path: "docs/a.md#item-1", field: "done" };
    // SAFETY: the frame forwards the session untouched; only identity matters here.
    const staged = { sessionId: "sess-1", revision: 2 } as OntologyEditSessionResponse;

    const onStageOps = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error("note is reserved"));

    const { rerender } = render(
      <CustomViewFrame view={view} session={null} onOpenNote={vi.fn()} onStageOps={onStageOps} />,
    );

    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow!;
    const sent = vi.spyOn(frame, "postMessage");
    const origin = window.location.origin;

    post(frame, origin, { type: EDIT_SESSION_HELLO_MESSAGE });
    expect(sent).toHaveBeenLastCalledWith({ type: EDIT_SESSION_MESSAGE, session: null }, origin);

    rerender(
      <CustomViewFrame view={view} session={staged} onOpenNote={vi.fn()} onStageOps={onStageOps} />,
    );
    expect(sent).toHaveBeenLastCalledWith({ type: EDIT_SESSION_MESSAGE, session: staged }, origin);

    const readLifecycle = { revision: 1, outcome: "saved" as const, savedSession: staged };
    rerender(
      <CustomViewFrame
        view={view}
        session={null}
        readLifecycle={readLifecycle}
        onOpenNote={vi.fn()}
        onStageOps={onStageOps}
      />,
    );
    expect(sent).toHaveBeenLastCalledWith(
      { type: EDIT_SESSION_MESSAGE, session: null, readLifecycle },
      origin,
    );

    post(frame, origin, { type: STAGE_OPS_MESSAGE, requestId: "bad", ops: "nope" });
    post(window, origin, { type: STAGE_OPS_MESSAGE, requestId: "stray", ops: [op] });
    post(frame, origin, { type: STAGE_OPS_MESSAGE, requestId: "stage-1", ops: [op] });
    expect(onStageOps).toHaveBeenCalledExactlyOnceWith([op]);
    await waitFor(() =>
      expect(sent).toHaveBeenLastCalledWith(
        { type: STAGE_RESULT_MESSAGE, requestId: "stage-1" },
        origin,
      ),
    );

    post(frame, origin, { type: STAGE_OPS_MESSAGE, requestId: "stage-2", ops: [op] });
    await waitFor(() =>
      expect(sent).toHaveBeenLastCalledWith(
        { type: STAGE_RESULT_MESSAGE, requestId: "stage-2", error: "note is reserved" },
        origin,
      ),
    );
  });

  it("forwards every host vault event to each mounted frame", async () => {
    const props = { view, session: null, onOpenNote: vi.fn(), onStageOps: vi.fn() };

    const { rerender, unmount } = render(
      <CustomViewFrame {...props} context={{ kind: "group", group: "Delivery" }} />,
    );

    const oldFrame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow!;
    const oldSent = vi.spyOn(oldFrame, "postMessage");
    const origin = window.location.origin;

    publishVaultEvent({ event: "schema.invalidated" });
    publishVaultEvent({ event: "views.changed", data: '{"folder":"board"}' });
    expect(oldSent.mock.calls).toEqual([
      [{ type: VAULT_EVENT_MESSAGE, event: "schema.invalidated" }, origin],
      [{ type: VAULT_EVENT_MESSAGE, event: "views.changed", data: '{"folder":"board"}' }, origin],
    ]);

    rerender(<CustomViewFrame {...props} context={{ kind: "group", group: "Knowledge" }} />);

    const next = newestFrame();
    const newSent = vi.spyOn(next.contentWindow!, "postMessage");

    // The view on screen still runs while the next one loads.
    publishVaultEvent({ event: "index.changed" });
    expect(oldSent).toHaveBeenCalledTimes(3);
    expect(newSent).toHaveBeenCalledExactlyOnceWith(
      { type: VAULT_EVENT_MESSAGE, event: "index.changed" },
      origin,
    );

    fireEvent.load(next);
    await waitFor(() => expect(screen.getAllByTitle("Action Board")).toHaveLength(1));
    publishVaultEvent({ event: "index.changed" });
    expect(oldSent).toHaveBeenCalledTimes(3);
    expect(newSent).toHaveBeenCalledTimes(2);

    unmount();
    publishVaultEvent({ event: "index.changed" });
    expect(newSent).toHaveBeenCalledTimes(2);
  });

  it("opens issues and collections only for well-formed requests from its frame", () => {
    const onOpenIssues = vi.fn();
    const onSelectCollection = vi.fn();
    render(
      <CustomViewFrame
        view={view}
        session={null}
        onOpenNote={vi.fn()}
        onStageOps={vi.fn()}
        onOpenIssues={onOpenIssues}
        onSelectCollection={onSelectCollection}
      />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow;
    const origin = window.location.origin;
    const scoped: ViewMessage = { type: OPEN_ISSUES_MESSAGE, scope: { kind: "type", key: "Spec" } };
    const collection: ViewMessage = { type: OPEN_COLLECTION_MESSAGE, name: "Spec" };

    post(window, origin, scoped);
    post(frame, "https://elsewhere.example", scoped);
    post(window, origin, collection);
    post(frame, "https://elsewhere.example", collection);
    post(frame, origin, { type: OPEN_ISSUES_MESSAGE, scope: { kind: "global" } });
    post(frame, origin, { type: OPEN_ISSUES_MESSAGE, scope: { kind: "note", key: " " } });
    post(frame, origin, {
      type: OPEN_ISSUES_MESSAGE,
      scope: { kind: "group", check: "ontology", code: "missing", variant: 7 },
    });
    post(frame, origin, { type: OPEN_COLLECTION_MESSAGE, name: 7 });
    post(frame, origin, { type: OPEN_COLLECTION_MESSAGE, name: "" });
    post(frame, origin, { type: OPEN_COLLECTION_MESSAGE, name: "__issues__" });
    expect(onOpenIssues).not.toHaveBeenCalled();
    expect(onSelectCollection).not.toHaveBeenCalled();

    post(frame, origin, scoped);
    post(frame, origin, { type: OPEN_ISSUES_MESSAGE });
    post(frame, origin, collection);

    const group = {
      kind: "group",
      check: "ontology",
      code: "missing_required_field",
      variant: "Bug.severity",
    };

    post(frame, origin, { type: OPEN_ISSUES_MESSAGE, scope: group });
    expect(onOpenIssues.mock.calls).toEqual([
      [{ kind: "type", key: "Spec" }],
      [undefined],
      [group],
    ]);
    expect(onSelectCollection).toHaveBeenCalledExactlyOnceWith("Spec");
  });

  it("opens a folder search or a workspace view only for well-formed requests from its frame", () => {
    const onOpenSearch = vi.fn();
    const onOpenView = vi.fn();
    render(
      <CustomViewFrame
        view={view}
        session={null}
        onOpenNote={vi.fn()}
        onStageOps={vi.fn()}
        onOpenSearch={onOpenSearch}
        onOpenView={onOpenView}
      />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board").contentWindow;
    const origin = window.location.origin;
    const search: ViewMessage = { type: OPEN_SEARCH_MESSAGE, folder: "Notes" };

    post(window, origin, search);
    post(frame, "https://elsewhere.example", search);
    post(frame, origin, { type: OPEN_SEARCH_MESSAGE, folder: " " });
    post(frame, origin, { type: OPEN_SEARCH_MESSAGE, folder: 7 });
    post(frame, origin, { type: OPEN_SEARCH_MESSAGE, folder: "Notes", query: 7 });
    post(frame, origin, {
      type: OPEN_VIEW_MESSAGE,
      id: "workspace.overview",
      context: { kind: "workspace", group: "Delivery" },
    });
    expect(onOpenSearch).not.toHaveBeenCalled();
    expect(onOpenView).not.toHaveBeenCalled();

    post(frame, origin, search);
    post(frame, origin, { type: OPEN_SEARCH_MESSAGE, folder: "Notes", query: "plan" });
    post(frame, origin, { type: OPEN_SEARCH_MESSAGE, folder: "/" });
    post(frame, origin, {
      type: OPEN_VIEW_MESSAGE,
      id: "workspace.overview",
      context: { kind: "workspace" },
    });
    expect(onOpenSearch.mock.calls).toEqual([
      [{ folder: "Notes" }],
      [{ folder: "Notes", query: "plan" }],
      [{ folder: "/" }],
    ]);
    expect(onOpenView).toHaveBeenCalledExactlyOnceWith("workspace.overview", { kind: "workspace" });
  });
});

describe("CustomViewFrame params", () => {
  const workspace: ViewCatalogEntry = {
    ...view,
    definition: {
      ...view.definition,
      params: [
        { name: "tab", kind: "string", default: "recommendations" },
        { name: "item", kind: "string", identity: true },
      ],
    },
  };

  function renderAt(url: string) {
    window.history.replaceState({}, "", url);
    render(
      <CustomViewFrame view={workspace} session={null} onOpenNote={vi.fn()} onStageOps={vi.fn()} />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");

    return { frame, posted: vi.spyOn(frame.contentWindow!, "postMessage") };
  }

  const viewParamsPosts = (posted: { mock: { calls: unknown[][] } }) =>
    posted.mock.calls.flatMap(([message]) =>
      isPlainObject(message) && message.type === VIEW_PARAMS_MESSAGE ? [message] : [],
    );

  function popTo(url: string) {
    act(() => {
      window.history.replaceState({}, "", url);
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
  }

  it("frames declared params from the workspace URL and ignores undeclared keys", () => {
    const { frame } = renderAt("/notes?view=poc.action-board&tab=health&other=1");

    expect(frame.getAttribute("src")).toBe("/views/poc.action-board?hosted=1&tab=health");
  });

  it("pushes a UI param into history without remounting the frame", () => {
    const { frame, posted } = renderAt("/notes?view=poc.action-board");
    const before = window.history.length;

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: PARAMS_CHANGED_MESSAGE,
        params: { tab: "memory" },
      }),
    );

    expect(window.location.search).toBe("?view=poc.action-board&tab=memory");
    expect(window.history.length).toBe(before + 1);
    expect(screen.getByTitle("Action Board")).toBe(frame);
    expect(viewParamsPosts(posted).at(-1)).toEqual({
      type: VIEW_PARAMS_MESSAGE,
      params: { tab: "memory" },
    });

    // A default leaves the URL.
    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: PARAMS_CHANGED_MESSAGE,
        params: { tab: null },
      }),
    );
    expect(window.location.search).toBe("?view=poc.action-board");
  });

  it("changes the current history entry when the view replaces a UI param", () => {
    const { frame, posted } = renderAt("/notes?view=poc.action-board");
    const before = window.history.length;

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: PARAMS_CHANGED_MESSAGE,
        params: { tab: "memory" },
        replace: true,
      }),
    );

    expect(window.location.search).toBe("?view=poc.action-board&tab=memory");
    expect(window.history.length).toBe(before);
    expect(viewParamsPosts(posted).at(-1)).toEqual({
      type: VIEW_PARAMS_MESSAGE,
      params: { tab: "memory" },
    });
  });

  it("remounts the frame when an identity param changes", () => {
    const { frame } = renderAt("/notes?view=poc.action-board&tab=health");

    act(() =>
      post(frame.contentWindow, window.location.origin, {
        type: PARAMS_CHANGED_MESSAGE,
        params: { item: "finding:a.md" },
      }),
    );

    const next = newestFrame();
    expect(next).not.toBe(frame);
    expect(next.getAttribute("src")).toBe(
      "/views/poc.action-board?hosted=1&tab=health&item=finding%3Aa.md",
    );
  });

  it("rejects params the view did not declare or of the wrong kind", () => {
    const { frame } = renderAt("/notes?view=poc.action-board");
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});

    act(() => {
      post(frame.contentWindow, window.location.origin, {
        type: PARAMS_CHANGED_MESSAGE,
        params: { other: "x" },
      });
      post(frame.contentWindow, window.location.origin, {
        type: PARAMS_CHANGED_MESSAGE,
        params: { tab: 3 },
      });
    });

    expect(window.location.search).toBe("?view=poc.action-board");
    expect(warn).toHaveBeenCalledTimes(2);
    warn.mockRestore();
  });

  it("on Back and Forward, sends changed UI params to the same frame and remounts for identity", () => {
    const { frame, posted } = renderAt("/notes?view=poc.action-board&tab=memory&item=a");

    popTo("/notes?view=poc.action-board&item=a");
    expect(screen.getByTitle("Action Board")).toBe(frame);
    expect(viewParamsPosts(posted).at(-1)).toEqual({
      type: VIEW_PARAMS_MESSAGE,
      params: { tab: "recommendations", item: "a" },
    });

    popTo("/notes?view=poc.action-board&item=b");
    expect(newestFrame()).not.toBe(frame);
  });

  it("relays params a view opens another view with", () => {
    window.history.replaceState({}, "", "/notes");
    const onOpenView = vi.fn();
    render(
      <CustomViewFrame
        view={workspace}
        session={null}
        onOpenNote={vi.fn()}
        onStageOps={vi.fn()}
        onOpenView={onOpenView}
      />,
    );
    const frame = screen.getByTitle<HTMLIFrameElement>("Action Board");
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const open = { type: OPEN_VIEW_MESSAGE, id: "item", context: { kind: "standalone" } };

    post(frame.contentWindow, window.location.origin, { ...open, params: { item: { x: 1 } } });
    post(frame.contentWindow, window.location.origin, { ...open, params: { item: "a", n: 2 } });

    expect(onOpenView).toHaveBeenCalledExactlyOnceWith(
      "item",
      { kind: "standalone" },
      { item: "a", n: 2 },
    );
    warn.mockRestore();
  });

  it("keeps the last workspace params while another app route is showing", () => {
    const { frame } = renderAt("/notes?view=poc.action-board&item=a");

    popTo("/tasks");
    expect(screen.getByTitle("Action Board")).toBe(frame);
  });
});
