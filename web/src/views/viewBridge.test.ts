import { afterEach, describe, expect, it, vi } from "vitest";

import type { JsonObject } from "../api/parse";

import {
  resetChatPaneForTests,
  setChatAvailable,
  setChatDraft,
  takeChatSubmit,
  chatPaneDraftKey,
  readChatDraft,
} from "../components/chat/chatSession";

import {
  CHAT_RESULT_MESSAGE,
  FRAME_READY_MESSAGE,
  LOCATION_ACCEPTED_MESSAGE,
  LOCATION_RENDERED_MESSAGE,
  OPEN_ISSUES_MESSAGE,
  OPEN_SEARCH_MESSAGE,
  PHASE_MESSAGE,
  SEND_TO_CHAT_MESSAGE,
  SET_HEADER_MESSAGE,
  STAGE_OPS_MESSAGE,
  STAGE_RESULT_MESSAGE,
} from "../lib/customViewMessages";
import {
  isServiceRequest,
  messageStamp,
  runServiceRequest,
  viewRequest,
  type BridgeServices,
} from "./viewBridge";

const quiet = () => vi.spyOn(console, "warn").mockImplementation(() => undefined);

const services = (overrides: Partial<BridgeServices> = {}): BridgeServices => ({
  session: null,
  onOpenNote: vi.fn(),
  onStageOps: vi.fn(async () => undefined),
  ...overrides,
});

describe("viewRequest", () => {
  it("opens a search by query alone, by folder alone, or both, and rejects neither", () => {
    quiet();

    expect(viewRequest({ type: OPEN_SEARCH_MESSAGE, query: "plan" }, [])).toEqual({
      kind: "open-search",
      search: { query: "plan" },
    });
    expect(viewRequest({ type: OPEN_SEARCH_MESSAGE, folder: "Notes" }, [])).toEqual({
      kind: "open-search",
      search: { folder: "Notes" },
    });
    expect(viewRequest({ type: OPEN_SEARCH_MESSAGE }, [])).toBeNull();
    expect(viewRequest({ type: OPEN_SEARCH_MESSAGE, query: " " }, [])).toBeNull();
    expect(viewRequest({ type: OPEN_SEARCH_MESSAGE, folder: "" }, [])).toBeNull();
  });

  it("reads the experience frame's own messages and their page stamps", () => {
    quiet();
    const stamp = { tabId: "note:a.md", navigationId: "n1" };

    expect(viewRequest({ type: FRAME_READY_MESSAGE }, [])).toEqual({ kind: "frame-ready" });
    expect(viewRequest({ type: LOCATION_ACCEPTED_MESSAGE, ...stamp }, [])).toEqual({
      kind: "location-accepted",
      ...stamp,
    });
    expect(viewRequest({ type: LOCATION_RENDERED_MESSAGE, ...stamp, at: 12 }, [])).toEqual({
      kind: "location-rendered",
      ...stamp,
      at: 12,
    });
    expect(viewRequest({ type: LOCATION_ACCEPTED_MESSAGE, tabId: "x" }, [])).toBeNull();
    expect(viewRequest({ type: PHASE_MESSAGE, phase: "first-render", at: 3 }, [])).toEqual({
      kind: "phase",
      phase: "first-render",
      at: 3,
    });
    expect(viewRequest({ type: PHASE_MESSAGE, phase: "painted", at: 3 }, [])).toBeNull();

    expect(messageStamp({ type: STAGE_OPS_MESSAGE, ...stamp })).toEqual(stamp);
    expect(messageStamp({ type: STAGE_OPS_MESSAGE, tabId: 7 })).toEqual({});
  });
});

describe("a view's header", () => {
  // oxlint-disable-next-line anti-slop/no-unknown-parameters -- Tests intentionally send malformed headers.
  const header = (value: unknown) => viewRequest({ type: SET_HEADER_MESSAGE, header: value }, []);

  it("takes a subtitle, actions, and a switch, keeping only the fields it knows", () => {
    expect(
      header({
        subtitle: "Harborview",
        actions: [
          { id: "search", label: "Search the KB", icon: "search", extra: 1 },
          { id: "home", label: "Back to vault Home", icon: "arrow-up-left", place: "tabs" },
          { id: "link", label: "Copy link", quiet: true },
        ],
        switch: {
          id: "mode",
          label: "Read the decision as",
          value: "table",
          options: [
            { value: "answer", label: "Answer" },
            { value: "compare", label: "Compare" },
          ],
        },
      }),
    ).toEqual({
      kind: "header",
      header: {
        subtitle: "Harborview",
        actions: [
          { id: "search", label: "Search the KB", icon: "search" },
          { id: "home", label: "Back to vault Home", icon: "arrow-up-left", place: "tabs" },
          { id: "link", label: "Copy link", quiet: true },
        ],
        switch: {
          id: "mode",
          label: "Read the decision as",
          value: "table",
          options: [
            { value: "answer", label: "Answer" },
            { value: "compare", label: "Compare" },
          ],
        },
      },
    });
    expect(header(null)).toEqual({ kind: "header", header: null });
    expect(header({ parent: true })).toEqual({ kind: "header", header: { parent: true } });
    expect(header({ parent: "yes" })).toEqual({ kind: "header", header: {} });
  });

  it("takes a page's own sections as tabs with their counts", () => {
    const sections = {
      id: "tab",
      label: "Work",
      value: "owed",
      place: "tabs",
      options: [
        { value: "inflight", label: "In flight", count: 0 },
        { value: "owed", label: "Owed checks" },
      ],
    };

    expect(header({ switch: sections })).toEqual({ kind: "header", header: { switch: sections } });
  });

  it("refuses what the header cannot draw", () => {
    vi.spyOn(console, "warn").mockImplementation(() => undefined);

    const action = (fields: JsonObject) =>
      header({ actions: [{ id: "a", label: "A", ...fields }] });

    const option = { value: "a", label: "A" };

    expect(header(undefined)).toBeNull();
    expect(header({ subtitle: " " })).toBeNull();
    expect(header({ subtitle: "x".repeat(81) })).toBeNull();
    expect(action({ icon: "rocket" })).toBeNull();
    expect(action({ place: "footer" })).toBeNull();
    expect(action({ label: "" })).toBeNull();
    expect(
      header({ actions: Array.from({ length: 5 }, (_, i) => ({ id: `${i}`, label: "A" })) }),
    ).toBeNull();
    expect(
      header({
        switch: {
          id: "s",
          label: "S",
          value: "a",
          place: "footer",
          options: [option, { value: "b", label: "B" }],
        },
      }),
    ).toBeNull();
    expect(
      header({
        switch: {
          id: "s",
          label: "S",
          value: "a",
          options: [option, { value: "b", label: "B", count: "many" }],
        },
      }),
    ).toBeNull();
    // An id names one control, so a choice reaches one handler.
    expect(
      header({
        actions: [{ id: "a", label: "A" }],
        switch: { id: "a", label: "S", value: "a", options: [option, { ...option, value: "b" }] },
      }),
    ).toBeNull();
    expect(header({ switch: { id: "s", label: "S", value: "a", options: [option] } })).toBeNull();

    // Switch values stay in page state, so they are bounded like labels.
    const long = "x".repeat(65);
    const options = [option, { ...option, value: "b" }];
    expect(header({ switch: { id: "s", label: "S", value: long, options } })).toBeNull();
    expect(
      header({
        switch: { id: "s", label: "S", value: "a", options: [option, { ...option, value: long }] },
      }),
    ).toBeNull();
  });
});

describe("open issues", () => {
  const open = (scope: JsonObject) => viewRequest({ type: OPEN_ISSUES_MESSAGE, scope }, []);
  const group = { kind: "group", check: "ontology", code: "type_ambiguous", variant: "Note,Task" };

  it("takes an issue group that fits on the Notes URL", () => {
    expect(open(group)).toEqual({ kind: "open-issues", scope: group });
  });

  it("refuses an issue group too long for the Notes URL", () => {
    vi.spyOn(console, "warn").mockImplementation(() => undefined);

    expect(open({ ...group, check: "c".repeat(129) })).toBeNull();
    expect(open({ ...group, code: "c".repeat(129) })).toBeNull();
    expect(open({ ...group, variant: "v".repeat(513) })).toBeNull();
    // Each part fits, but encoded together they pass the budget.
    expect(open({ ...group, variant: "&".repeat(400) })).toBeNull();
  });
});

describe("runServiceRequest", () => {
  it("answers every stage request, with the error when staging fails", async () => {
    const reply = vi.fn();
    const failing = services({ onStageOps: vi.fn(async () => Promise.reject(new Error("no"))) });

    const request = viewRequest(
      { type: STAGE_OPS_MESSAGE, requestId: "r1", ops: [{ op: "x" }] },
      [],
    );

    expect(request && isServiceRequest(request)).toBe(true);

    if (!request || !isServiceRequest(request)) return;
    runServiceRequest(request, services(), reply);
    runServiceRequest(request, failing, reply);
    await vi.waitFor(() => expect(reply).toHaveBeenCalledTimes(2));

    expect(reply.mock.calls).toEqual(
      expect.arrayContaining([
        [{ type: STAGE_RESULT_MESSAGE, requestId: "r1" }],
        [{ type: STAGE_RESULT_MESSAGE, requestId: "r1", error: "no" }],
      ]),
    );
  });
});

describe("a view's chat request", () => {
  afterEach(() => {
    setChatAvailable(false);
    resetChatPaneForTests();
  });

  const chat = (text: string, mode: string) => {
    const request = viewRequest({ type: SEND_TO_CHAT_MESSAGE, requestId: "c1", text, mode }, []);

    if (!request || !isServiceRequest(request)) throw new Error("expected a service request");
    const reply = vi.fn();

    runServiceRequest(request, services(), reply);

    return reply.mock.calls;
  };

  const draft = () => readChatDraft(chatPaneDraftKey()).text;

  it("checks the text and mode", () => {
    quiet();

    expect(viewRequest({ type: SEND_TO_CHAT_MESSAGE, requestId: "c1", text: " " }, [])).toBeNull();
    expect(
      viewRequest({ type: SEND_TO_CHAT_MESSAGE, requestId: "c1", text: "hi", mode: "shout" }, []),
    ).toBeNull();
  });

  it("is refused where the page has no chat, leaving the draft alone", () => {
    setChatDraft("my own thought");

    expect(chat("Prepare a brief", "send")).toEqual([
      [
        {
          type: CHAT_RESULT_MESSAGE,
          requestId: "c1",
          error: "Rhizome chat is not available on this page.",
        },
      ],
    ]);
    expect(takeChatSubmit()).toBeNull();
    expect(draft()).toBe("my own thought");
  });

  it("submits into an empty composer, and puts text after an unsent draft instead", () => {
    setChatAvailable(true);

    expect(chat("Prepare a brief", "send")).toEqual([
      [{ type: CHAT_RESULT_MESSAGE, requestId: "c1" }],
    ]);
    expect(takeChatSubmit()).toBe("Prepare a brief");

    // Typing makes a waiting request the person's, even when the text ends up the same.
    chat("Prepare a brief", "send");
    setChatDraft("Prepare a brief");
    expect(takeChatSubmit()).toBeNull();

    // The person's unsent draft is never replaced or sent unseen.
    setChatDraft("my own thought");
    chat("Prepare a brief", "send");
    expect(takeChatSubmit()).toBeNull();
    expect(draft()).toBe("my own thought\n\nPrepare a brief");

    chat("Then this", "draft");
    expect(takeChatSubmit()).toBeNull();
    expect(draft()).toBe("my own thought\n\nPrepare a brief\n\nThen this");
  });
});
