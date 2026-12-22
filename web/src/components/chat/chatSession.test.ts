import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  addChatCitations,
  chatDraftKey,
  chatPaneDraftKey,
  closeSidebarTab,
  isSessionInSidebar,
  openChatSubagent,
  moveChatDraft,
  openSidebarTab,
  promoteSidebarTab,
  readChatDraft,
  removeSessionFromSidebarTabs,
  requestChatSend,
  resetChatPaneForTests,
  selectSidebarTab,
  setChatDraft,
  setChatDraftText,
  settleChatSubmission,
  takeChatSubmission,
  updateSidebarTabTitle,
  useChatPane,
  useEnterToSend,
  useSidebarSessionIDs,
} from "./chatSession";

const legacy = "rhizome:chat:session:v1";

const storage = "rhizome:chat:tabs:v1";

describe("sidebar chats", () => {
  beforeEach(() => {
    localStorage.clear();
    resetChatPaneForTests();
  });

  it("migrates the saved conversation and restores order, active tab and subagent after reload", () => {
    localStorage.setItem(legacy, "one");
    expect(chatPaneDraftKey()).toBe("session:one");
    expect(JSON.parse(localStorage.getItem(storage)!).tabs).toHaveLength(1);
    openChatSubagent("child");
    const two = openSidebarTab({ sessionID: "two", title: "Two" });
    expect(localStorage.getItem(legacy)).toBe("two");
    openSidebarTab({ sessionID: "one", title: "One" });
    expect(localStorage.getItem(legacy)).toBe("one");
    resetChatPaneForTests();
    const { result } = renderHook(useChatPane);
    expect(result.current.tabs.map((tab) => tab.title)).toEqual(["One", "Two"]);
    expect(result.current.subagentID).toBe("child");
    act(() => selectSidebarTab(two));
    expect(result.current.subagentID).toBe("");
    act(() => updateSidebarTabTitle("two", "Renamed"));
    expect(result.current.tabs[1]?.title).toBe("Renamed");
  });

  it("recovers from corrupt or inconsistent storage using the legacy session", () => {
    localStorage.setItem(legacy, "original");

    for (const bad of [
      "{",
      '{"tabs":[]}',
      '{"activeTabID":"gone","tabs":[{"id":"a","sessionID":"b"}]}',
    ]) {
      resetChatPaneForTests();
      localStorage.setItem(storage, bad);
      expect(chatPaneDraftKey()).toBe("session:original");
    }
  });

  it("isolates blank drafts and keeps their text out of storage", () => {
    expect(chatDraftKey("")).toBe("new");
    const first = openSidebarTab();
    expect(chatPaneDraftKey()).toBe("new:" + first);
    setChatDraft("secret draft");
    const second = openSidebarTab();
    expect(chatPaneDraftKey()).toBe("new:" + second);
    expect(readChatDraft(chatPaneDraftKey()).text).toBe("");
    selectSidebarTab(first);
    expect(readChatDraft(chatPaneDraftKey()).text).toBe("secret draft");
    expect(localStorage.getItem(storage)).not.toContain("secret draft");
    expect(localStorage.getItem(legacy)).toBeNull();
  });

  it("deduplicates promotion without stealing focus and ignores a closed tab's late creation", () => {
    const blank = openSidebarTab();
    const previous = openSidebarTab({ sessionID: "existing" });
    const active = openSidebarTab();
    promoteSidebarTab(blank, "existing", "Updated");
    const { result } = renderHook(useChatPane);
    expect(result.current.tabs.map((tab) => tab.id)).toEqual([
      expect.any(String),
      previous,
      active,
    ]);
    expect(result.current.activeTabID).toBe(active);
    act(() => closeSidebarTab(active));
    expect(result.current.activeTabID).toBe(previous);
    act(() => promoteSidebarTab(active, "late"));
    expect(isSessionInSidebar("late")).toBe(false);
  });

  it("tracks sidebar membership, selects a neighbor, and replaces the last tab without its submit", () => {
    localStorage.setItem(legacy, "one");
    const two = openSidebarTab({ sessionID: "two" });
    const three = openSidebarTab({ sessionID: "three" });
    selectSidebarTab(two);
    const { result } = renderHook(() => ({ pane: useChatPane(), ids: useSidebarSessionIDs() }));
    act(() => removeSessionFromSidebarTabs("two"));
    expect(result.current.pane.activeTabID).toBe(three);
    expect(result.current.ids).toEqual(new Set(["one", "three"]));
    act(() => removeSessionFromSidebarTabs("one"));
    act(() => requestChatSend("pending"));
    expect(result.current.pane.submit).not.toBeNull();
    act(() => closeSidebarTab(three));
    expect(result.current.pane.tabs).toHaveLength(1);
    expect(result.current.pane.activeTabID).not.toBe(three);
    expect(result.current.pane.submit).toBeNull();
    expect(result.current.ids.size).toBe(0);
  });
});

describe("Enter while another message is on its way", () => {
  beforeEach(() => {
    localStorage.clear();
    resetChatPaneForTests();
  });

  const press = (key: string) => {
    const send = vi.fn<() => void>();

    const hook = renderHook(
      ({ draftKey, inFlight }) => useEnterToSend(draftKey, inFlight, () => send()),
      { initialProps: { draftKey: key, inFlight: true } },
    );

    act(() => hook.result.current());

    return { hook, send };
  };

  it("never sends the same words from another draft", () => {
    setChatDraftText("task:a:run:1", "continue");
    setChatDraftText("task:a:future", "continue");
    const { hook, send } = press("task:a:run:1");

    hook.rerender({ draftKey: "task:a:future", inFlight: true });
    hook.rerender({ draftKey: "task:a:future", inFlight: false });
    expect(send).not.toHaveBeenCalled();
  });

  it("does not send again a message Stop put back", () => {
    addChatCitations("session:one", [
      { kind: "quote", label: "A", text: "a", source: { kind: "note", title: "A", route: "/a" } },
    ]);
    const submission = takeChatSubmission("session:one")!;
    const { hook, send } = press("session:one");

    act(() => settleChatSubmission(submission, false));
    hook.rerender({ draftKey: "session:one", inFlight: false });
    expect(readChatDraft("session:one").citations).toHaveLength(1);
    expect(send).not.toHaveBeenCalled();
  });

  it("follows a new chat's draft that is only a quote", () => {
    addChatCitations(chatDraftKey(""), [
      { kind: "quote", label: "A", text: "a", source: { kind: "note", title: "A", route: "/a" } },
    ]);
    const { hook, send } = press(chatDraftKey(""));

    act(() => void moveChatDraft(chatDraftKey(""), chatDraftKey("one")));
    hook.rerender({ draftKey: chatDraftKey("one"), inFlight: false });
    expect(send).toHaveBeenCalledTimes(1);
  });

  it("follows a new chat's draft to the chat's own key", () => {
    setChatDraftText(chatDraftKey(""), "continue");
    const { hook, send } = press(chatDraftKey(""));

    act(() => void moveChatDraft(chatDraftKey(""), chatDraftKey("one")));
    hook.rerender({ draftKey: chatDraftKey("one"), inFlight: true });
    hook.rerender({ draftKey: chatDraftKey("one"), inFlight: false });
    expect(send).toHaveBeenCalledTimes(1);
  });
});
