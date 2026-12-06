// Replays of the TLC bug paths from the useNoteTabs vault-load model
// (NoteTabs.tla). Each `it.fails` reproduces a broken rule against the real
// hook, one act() per model step, and keeps the suite green until a fix lands.
import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";

import { notifyLocationChange } from "./locationStore";
import { type Tab, useNoteTabs } from "./useNoteTabs";

type Props = { vault: string | null };

const pageIds = (tabs: Tab[]) => tabs.flatMap((tab) => (tab.kind === "view" ? [tab.id] : []));

const notePaths = (tabs: Tab[]) => tabs.flatMap((tab) => (tab.kind === "note" ? [tab.path] : []));

function mount(url: string, stored?: object[]) {
  window.history.replaceState({}, "", url);

  if (stored)
    window.sessionStorage.setItem(
      "rhizome:notes:tabs:v3:vault-a",
      JSON.stringify({ v: 3, tabs: stored }),
    );

  return renderHook<ReturnType<typeof useNoteTabs>, Props>(({ vault }) => useNoteTabs(vault), {
    initialProps: { vault: null },
  });
}

// TheURLChangesElsewhere: Back/Forward, or another surface writing a Notes URL.
function urlChangesTo(url: string) {
  act(() => {
    window.history.pushState({}, "", url);
    notifyLocationChange();
  });
}

const storedPageQAndNoteA = [
  { kind: "view", viewId: "plan.q", title: "Q" },
  { kind: "note", path: "a.md" },
];

describe("useNoteTabs vault-load model replays", () => {
  beforeEach(() => {
    window.sessionStorage.clear();
  });

  describe("URL changes before the vault loads (NoteTabs.cfg)", () => {
    it.fails("LoadKeepsOpenNote: Back to Home before the vault loads keeps the note tab", () => {
      const { result, rerender } = mount("/notes?note=a.md");
      urlChangesTo("/notes");
      rerender({ vault: "vault-a" });
      expect(notePaths(result.current.tabs)).toEqual(["a.md"]);
    });

    it.fails("LoadKeepsOpenPage: following a link from a view before the vault loads keeps the view", () => {
      const { result, rerender } = mount("/notes?view=plan.p");
      urlChangesTo("/notes?note=a.md");
      rerender({ vault: "vault-a" });
      expect(pageIds(result.current.tabs)).toEqual(["view:plan.p"]);
    });

    it.fails("LoadKeepsClosedPageClosed: a stored view left by going Home stays closed", () => {
      const { result, rerender } = mount("/notes?note=a.md", storedPageQAndNoteA);
      urlChangesTo("/notes?view=plan.q");
      urlChangesTo("/notes");
      urlChangesTo("/notes?note=a.md");
      rerender({ vault: "vault-a" });
      expect(pageIds(result.current.tabs)).toEqual([]);
    });
  });

  describe("commands only before the vault loads (NoteTabsCommands.cfg)", () => {
    it.fails("LoadKeepsOpenNote: activating Home before the vault loads keeps the note tab", () => {
      const { result, rerender } = mount("/notes?note=a.md");
      act(() => result.current.activate("home"));
      rerender({ vault: "vault-a" });
      expect(notePaths(result.current.tabs)).toEqual(["a.md"]);
    });

    it.fails("LoadKeepsOpenPage: a stored view does not replace the view a note was opened from", () => {
      const { result, rerender } = mount("/notes?view=plan.p", storedPageQAndNoteA);
      act(() => result.current.open("a.md"));
      rerender({ vault: "vault-a" });
      expect(pageIds(result.current.tabs)).toEqual(["view:plan.p"]);
    });

    it.fails("LoadKeepsClosedPageClosed: a view closed by activating Home stays closed", () => {
      const { result, rerender } = mount("/notes?note=a.md", storedPageQAndNoteA);
      act(() => result.current.openView({ id: "plan.q" }));
      act(() => result.current.activate("home"));
      act(() => result.current.open("a.md"));
      rerender({ vault: "vault-a" });
      expect(pageIds(result.current.tabs)).toEqual([]);
    });
  });

  describe("vault name drops after loading (NoteTabsDrop.cfg)", () => {
    it.fails("LoadKeepsClosedNoteClosed: a note closed while the vault name is gone stays closed", () => {
      window.history.replaceState({}, "", "/notes?note=a.md");

      const { result, rerender } = renderHook<ReturnType<typeof useNoteTabs>, Props>(
        ({ vault }) => useNoteTabs(vault),
        { initialProps: { vault: "vault-a" } },
      );

      rerender({ vault: null });
      act(() => result.current.close("note:a.md"));
      rerender({ vault: "vault-a" });
      expect(notePaths(result.current.tabs)).toEqual([]);
    });
  });
});
