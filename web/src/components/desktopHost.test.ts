import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { isJsonObject, isString, type JsonObject } from "../api/parse";
import {
  desktopTaskKey,
  desktopTitle,
  desktopTitleWithMeta,
  notifyDesktopViewState,
  restoreDesktopViewState,
  useDesktopViewState,
  useDesktopViewStateReady,
} from "./desktopHost";

const restoredKey = "__rhizome_desktop_restored__";

const tabsKey = "rhizome:notes:tabs:v3:testvault";

const homeKey = "rhizome:notes:home:v1:testvault";

const railKey = "rhizome:notes:right-rail:tab:v1";

const sequenceKey = "rhizome:notes:search-tab-sequence";

const editSessionKey = "rhizome:ontology-edit-session:tab-id";

const transientPrefix = "rhizome:view:transient:v3:";

const disclosurePrefix = "rhizome:ontology-properties:details:v1:";

/** Mirrors HTML / WebKit document.title normalization (strips and collapses ASCII whitespace). */
function normalizeWebKitTitle(title: string): string {
  return title.trim().replace(/[\t\n\f\r ]+/g, " ");
}

function parseDesktopTitle(title: string): JsonObject {
  const parsed: unknown = JSON.parse(title.slice("rhizome-desktop:".length));

  if (!isJsonObject(parsed)) throw new Error("expected a JSON object report");

  return parsed;
}

function parseViewState(report: JsonObject): Map<string, string> {
  if (!isJsonObject(report.viewState)) throw new Error("expected viewState object");
  const result = new Map<string, string>();

  for (const [key, value] of Object.entries(report.viewState)) {
    if (!isString(value)) throw new Error(`expected string for ${key}`);
    result.set(key, value);
  }

  return result;
}

function parseStoredTabsArray(raw: string): JsonObject[] {
  const parsed: unknown = JSON.parse(raw);

  if (!isJsonObject(parsed) || !Array.isArray(parsed.tabs)) throw new Error("expected stored tabs");

  return parsed.tabs.filter(isJsonObject);
}

describe("Desktop view state", () => {
  beforeEach(() => {
    window.__RHIZOME_DESKTOP__ = true;
    sessionStorage.clear();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    delete window.__RHIZOME_DESKTOP__;
    delete window.__RHIZOME_DESKTOP_VIEW_STATE__;
  });

  it("accepts a matching Windows worktree and fills only missing, allowlisted strings", () => {
    sessionStorage.setItem(homeKey, "/notes/live");
    vi.stubGlobal("__RHIZOME_DESKTOP_VIEW_STATE__", {
      worktree: "C:\\Projects\\Specs\\",
      entries: {
        [homeKey]: "/notes/saved",
        [railKey]: "outline",
        [sequenceKey]: 4,
        [`${railKey}:extra`]: "graph",
        [editSessionKey]: "other-tab",
      },
    });

    restoreDesktopViewState("c:/projects/specs");

    expect(sessionStorage.getItem(homeKey)).toBe("/notes/live");
    expect(sessionStorage.getItem(railKey)).toBe("outline");
    expect(sessionStorage.getItem(sequenceKey)).toBeNull();
    expect(sessionStorage.getItem(`${railKey}:extra`)).toBeNull();
    expect(sessionStorage.getItem(editSessionKey)).toBeNull();
    expect(sessionStorage.getItem(restoredKey)).toBe("1");
    expect(window.__RHIZOME_DESKTOP_VIEW_STATE__).toBeUndefined();
  });

  it.each(["/another/worktree", "/repo/specs", null, undefined])(
    "ignores a payload when the active worktree is %s",
    (vaultPath) => {
      window.__RHIZOME_DESKTOP_VIEW_STATE__ = {
        worktree: "/repo/Specs",
        entries: { [railKey]: "outline" },
      };

      restoreDesktopViewState(vaultPath);

      expect(sessionStorage.getItem(railKey)).toBeNull();
      expect(sessionStorage.getItem(restoredKey)).toBeNull();
    },
  );

  it("discards a reload payload even when a saved key is missing from live state", () => {
    sessionStorage.setItem(restoredKey, "1");
    sessionStorage.setItem(homeKey, "/notes/live");
    window.__RHIZOME_DESKTOP_VIEW_STATE__ = {
      worktree: "/repo/specs",
      entries: { [homeKey]: "/notes/saved", [railKey]: "outline" },
    };

    restoreDesktopViewState("/repo/specs");

    expect(sessionStorage.getItem(homeKey)).toBe("/notes/live");
    expect(sessionStorage.getItem(railKey)).toBeNull();
    expect(window.__RHIZOME_DESKTOP_VIEW_STATE__).toBeUndefined();
  });

  it("replaces stale view keys on return without touching unrelated storage", () => {
    vi.stubGlobal("__RHIZOME_DESKTOP_VIEW_STATE_HOST__", true);
    sessionStorage.setItem(restoredKey, "1");
    sessionStorage.setItem(homeKey, "/notes/stale");
    sessionStorage.setItem(tabsKey, "old tabs");
    sessionStorage.setItem(editSessionKey, "local");

    const { result } = renderHook(useDesktopViewStateReady);

    expect(result.current).toBe(false);
    act(() => {
      window.dispatchEvent(
        new CustomEvent("rhizome:desktop", {
          detail: { command: "view-state", worktree: "/repo/specs", entries: {} },
        }),
      );
    });
    restoreDesktopViewState("/repo/specs");

    expect(sessionStorage.getItem(homeKey)).toBeNull();
    expect(sessionStorage.getItem(tabsKey)).toBeNull();
    expect(sessionStorage.getItem(editSessionKey)).toBe("local");
  });

  it("keeps live storage without requesting a replacement on reload", () => {
    vi.stubGlobal("__RHIZOME_DESKTOP_VIEW_STATE_HOST__", true);
    vi.stubGlobal("performance", { getEntriesByType: () => [{ type: "reload" }], now: () => 0 });
    sessionStorage.setItem(restoredKey, "1");
    sessionStorage.setItem(homeKey, "/notes/live");

    const { result } = renderHook(useDesktopViewStateReady);

    expect(result.current).toBe(true);
    expect(sessionStorage.getItem(homeKey)).toBe("/notes/live");
  });

  it("leaves browser storage alone", () => {
    delete window.__RHIZOME_DESKTOP__;
    sessionStorage.setItem(railKey, "info");
    window.__RHIZOME_DESKTOP_VIEW_STATE__ = {
      worktree: "/repo/specs",
      entries: { [homeKey]: "/notes/spec", [railKey]: "outline" },
    };

    restoreDesktopViewState("/repo/specs");
    const { result } = renderHook(() => useDesktopViewState("/notes"));

    expect(result.current).toBeUndefined();
    expect(sessionStorage.getItem(homeKey)).toBeNull();
    expect(sessionStorage.getItem(railKey)).toBe("info");
    expect(sessionStorage.getItem(restoredKey)).toBeNull();
  });

  it("reports empty state explicitly and keeps the same snapshot when allowlisted entries stay the same", async () => {
    sessionStorage.setItem(editSessionKey, "other-tab");

    const { result, rerender } = renderHook((location) => useDesktopViewState(location), {
      initialProps: "/notes",
    });

    expect(result.current).toEqual({});

    const emptyTitle = desktopTitle({
      section: "notes",
      search: "",
      location: "/notes",
      viewState: result.current,
    });

    expect(parseDesktopTitle(emptyTitle)).toMatchObject({ location: "/notes", viewState: {} });

    await act(async () => {
      sessionStorage.setItem(railKey, "outline");
      notifyDesktopViewState(railKey);
    });
    const state = result.current;
    expect(state).toEqual({ [railKey]: "outline" });

    await act(async () => {
      sessionStorage.setItem(editSessionKey, "new-tab");
      notifyDesktopViewState(editSessionKey);
    });
    rerender("/notes/spec");
    expect(result.current).toBe(state);
  });

  it("keeps more than 32 allowlisted entries and prioritizes core and recently touched entries under the budget", async () => {
    for (let index = 0; index < 36; index++)
      sessionStorage.setItem(`${transientPrefix}${index}`, '{"search":"draft"}');

    const core = {
      [tabsKey]: '{"v":3,"tabs":[]}',
      [homeKey]: "/notes/spec",
      [railKey]: "graph",
      [sequenceKey]: "4",
    };

    for (const [key, value] of Object.entries(core)) sessionStorage.setItem(key, value);

    const activeDisclosure = `${disclosurePrefix}docs/active.md`;
    sessionStorage.setItem(activeDisclosure, "true");

    const { result } = renderHook(() => useDesktopViewState("/notes"));

    await act(async () => {
      notifyDesktopViewState(activeDisclosure);
    });

    const viewState = result.current ?? {};
    expect(viewState).toMatchObject({ ...core, [activeDisclosure]: "true" });
    expect(Object.keys(viewState).length).toBeGreaterThan(32);

    const title = desktopTitle({ section: "notes", search: "", location: "/notes", viewState });
    expect(title.length).toBeLessThanOrEqual(4096);
    expect(parseDesktopTitle(title)).toMatchObject({
      location: "/notes",
      viewState: expect.objectContaining({ ...core, [activeDisclosure]: "true" }),
    });

    // Even when older transient entries overflow the 4,096 UTF-16 budget, a newly touched disclosure wins.
    for (let index = 36; index < 120; index++)
      sessionStorage.setItem(`${transientPrefix}${index}`, '{"search":"stale-filter-value"}');
    const newerDisclosure = `${disclosurePrefix}docs/z-latest.md`;
    sessionStorage.setItem(newerDisclosure, "true");

    await act(async () => {
      notifyDesktopViewState(newerDisclosure);
    });

    const saturatedTitle = desktopTitle({
      section: "notes",
      search: "",
      location: "/notes",
      viewState: result.current,
    });

    expect(saturatedTitle.length).toBeLessThanOrEqual(4096);
    expect(parseDesktopTitle(saturatedTitle)).toMatchObject({
      location: "/notes",
      viewState: expect.objectContaining({ ...core, [newerDisclosure]: "true" }),
    });
  });

  it("preserves consecutive ASCII spaces through WebKit document.title normalization", () => {
    const tabsValue = JSON.stringify({
      v: 3,
      tabs: [
        { kind: "note", path: "docs/Two  spaces.md", title: "Two   spaces  note" },
        { kind: "note", path: "docs/slash\\  spaces.md", title: "Backslash  spaces" },
      ],
    });

    const title = desktopTitle({
      section: "notes",
      search: "two  spaces",
      location: "/notes?note=docs%2FTwo%20%20spaces.md#a  b",
      viewState: { [tabsKey]: tabsValue },
    });

    expect(title).not.toMatch(/ {2,}/);
    const normalized = normalizeWebKitTitle(title);
    expect(normalized).toBe(title);
    expect(parseDesktopTitle(normalized)).toEqual({
      v: 1,
      section: "notes",
      search: "two  spaces",
      location: "/notes?note=docs%2FTwo%20%20spaces.md#a  b",
      viewState: { [tabsKey]: tabsValue },
    });
  });

  it("compacts large tab lists to stay within Chromium's 4,096 UTF-16 code-unit title limit", () => {
    const thirtyTabs = JSON.stringify({
      v: 3,
      tabs: Array.from({ length: 30 }, (_, index) => ({
        kind: "note",
        path: `docs/architecture/section-${String(index + 1).padStart(2, "0")}/long-note-name-${index + 1}.md`,
        title: `Architecture Section ${index + 1} Detailed Design Note Title With Extra Context`,
      })),
    });

    const unshrunkLength = `rhizome-desktop:${JSON.stringify({
      v: 1,
      section: "notes",
      search: "",
      location: "/notes?note=docs%2Farchitecture%2Fsection-01%2Flong-note-name-1.md",
      viewState: { [tabsKey]: thirtyTabs },
    })}`.length;

    expect(unshrunkLength).toBeGreaterThan(4096);

    const title = desktopTitle({
      section: "notes",
      search: "",
      location: "/notes?note=docs%2Farchitecture%2Fsection-01%2Flong-note-name-1.md",
      viewState: {
        [tabsKey]: thirtyTabs,
        [homeKey]: "/notes/spec",
        [railKey]: "outline",
      },
    });

    expect(title.length).toBeLessThanOrEqual(4096);
    const parsed = parseDesktopTitle(title);
    expect(parsed.section).toBe("notes");
    expect(parsed.location).toBe(
      "/notes?note=docs%2Farchitecture%2Fsection-01%2Flong-note-name-1.md",
    );
    const savedViewState = parseViewState(parsed);
    expect(savedViewState.get(homeKey)).toBe("/notes/spec");
    expect(savedViewState.get(railKey)).toBe("outline");

    const restoredTabs = parseStoredTabsArray(savedViewState.get(tabsKey) ?? "");

    expect(restoredTabs).toHaveLength(30);
    expect(restoredTabs[0]).toEqual({
      kind: "note",
      path: "docs/architecture/section-01/long-note-name-1.md",
    });

    // Even when 60 notes exceed the budget, Home, rail, search sequence, and the active disclosure
    // are reserved ahead of tab compaction so none of them are crowded out.
    const sixtyTabs = JSON.stringify({
      v: 3,
      tabs: Array.from({ length: 60 }, (_, index) => ({
        kind: "note",
        path: `docs/very-deep-folder/subsystem/note-entry-${String(index + 1).padStart(3, "0")}.md`,
        title: `Subsystem Note Entry ${index + 1}`,
      })),
    });

    const activePath = "docs/very-deep-folder/subsystem/note-entry-001.md";
    const activeDisclosure = `${disclosurePrefix}docs/active.md`;

    const trimmedTitle = desktopTitle({
      section: "notes",
      search: "",
      location: `/notes?note=${encodeURIComponent(activePath)}`,
      viewState: {
        [tabsKey]: sixtyTabs,
        [homeKey]: "/notes/spec",
        [railKey]: "outline",
        [sequenceKey]: "7",
        [activeDisclosure]: "true",
      },
    });

    expect(trimmedTitle.length).toBeLessThanOrEqual(4096);
    const trimmedViewState = parseViewState(parseDesktopTitle(trimmedTitle));
    expect(trimmedViewState.get(homeKey)).toBe("/notes/spec");
    expect(trimmedViewState.get(railKey)).toBe("outline");
    expect(trimmedViewState.get(sequenceKey)).toBe("7");
    expect(trimmedViewState.get(activeDisclosure)).toBe("true");

    const trimmedTabs = parseStoredTabsArray(trimmedViewState.get(tabsKey) ?? "");

    expect(trimmedTabs.length).toBeGreaterThan(10);
    expect(trimmedTabs[0]?.path).toBe(activePath);
    expect(trimmedTabs.at(-1)?.path).toBe("docs/very-deep-folder/subsystem/note-entry-060.md");
  });

  it("keeps saved viewState identical when background task items arrive", () => {
    const sixteenTabs = JSON.stringify({
      v: 3,
      tabs: Array.from({ length: 16 }, (_, index) => ({
        kind: "note",
        path: `docs/architecture/note-${String(index + 1).padStart(2, "0")}.md`,
        title: `Architecture Note ${index + 1}`,
      })),
    });

    const activeDisclosure = `${disclosurePrefix}docs/architecture/note-01.md`;

    const viewState = {
      [tabsKey]: sixteenTabs,
      [homeKey]: "/notes/spec",
      [railKey]: "outline",
      [sequenceKey]: "3",
      [activeDisclosure]: "true",
    };

    const beforeTitle = desktopTitle({
      section: "notes",
      search: "",
      location: "/notes?note=docs%2Farchitecture%2Fnote-01.md",
      viewState,
    });

    const taskText = "a".repeat(115);

    const tasks = {
      needs: 12,
      items: Array.from({ length: 12 }, (_, index) => ({
        id: String(index),
        task: "review",
        state: "due" as const,
        name: taskText,
        text: taskText,
      })),
    };

    const afterTitle = desktopTitle({
      section: "notes",
      search: "",
      location: "/notes?note=docs%2Farchitecture%2Fnote-01.md",
      viewState,
      tasks,
    });

    expect(beforeTitle.length).toBeLessThanOrEqual(4096);
    expect(afterTitle.length).toBeLessThanOrEqual(4096);

    const beforeParsed = parseDesktopTitle(beforeTitle);
    const afterParsed = parseDesktopTitle(afterTitle);

    expect(afterParsed.viewState).toEqual(beforeParsed.viewState);
    expect(parseStoredTabsArray(parseViewState(afterParsed).get(tabsKey) ?? "")).toHaveLength(16);
    expect(afterParsed.tasks).toMatchObject({ needs: 12 });
  });

  it("bounds UTF-16 and UTF-8 title size and skips entries that would crowd out smaller ones", () => {
    const fitsValue = "😀".repeat(800);
    const tooLargeKey = `${transientPrefix}too-large`;
    const malformedKey = `${transientPrefix}malformed`;
    const fitsKey = `${transientPrefix}fits`;
    const smallKey = `${disclosurePrefix}docs/a.md`;
    sessionStorage.setItem(tooLargeKey, "x".repeat(4000));
    sessionStorage.setItem(malformedKey, String.fromCharCode(0xd800));
    sessionStorage.setItem(fitsKey, fitsValue);
    sessionStorage.setItem(smallKey, "true");
    sessionStorage.setItem(homeKey, "/notes/spec");

    const { result } = renderHook(() => useDesktopViewState("/notes"));

    const title = desktopTitle({
      section: "notes",
      search: "",
      location: "/notes",
      viewState: result.current,
    });

    expect(title.length).toBeLessThanOrEqual(4096);
    expect(new TextEncoder().encode(title).length).toBeLessThan(65536);
    expect(parseDesktopTitle(title)).toMatchObject({
      location: "/notes",
      viewState: {
        [homeKey]: "/notes/spec",
        [fitsKey]: fitsValue,
        [smallKey]: "true",
      },
    });
  });
});

describe("Desktop report location", () => {
  it.each(["notes", "//elsewhere.test", "/notes\n", "/notes\x7f", `/${"é".repeat(4096)}`])(
    "omits invalid or oversized locations %j",
    (location) => {
      const title = desktopTitle({ section: "notes", search: "", location });

      expect(parseDesktopTitle(title)).not.toHaveProperty("location");
    },
  );

  it("reports a relative location within the title budget", () => {
    const location = `/${"é".repeat(1500)}a`;
    const title = desktopTitle({ section: "notes", search: "", location });

    expect(title.length).toBeLessThanOrEqual(4096);
    expect(parseDesktopTitle(title)).toMatchObject({ location });
  });

  it("keeps the same saved state when the report revision gains a digit", () => {
    const key = `${transientPrefix}large`;

    const report = {
      section: "notes" as const,
      search: "",
      viewState: { [railKey]: "outline", [key]: "" },
    };

    const emptyValueTitle = desktopTitle(report);
    report.viewState[key] = "a".repeat(3000 - emptyValueTitle.length);

    const before = parseDesktopTitle(
      desktopTitleWithMeta(report, undefined, { revision: 9 }).title,
    );

    const after = parseDesktopTitle(
      desktopTitleWithMeta(report, undefined, { revision: 10 }).title,
    );

    expect(before).toMatchObject({ revision: 9, viewState: report.viewState });
    expect(after).toEqual({ ...before, revision: 10 });
  });

  it("compacts task display text to keep all notification identities within 4,096 UTF-16 units and batches overflow", () => {
    const taskText = "a".repeat(115);

    const fullTasks = {
      needs: 16,
      items: Array.from({ length: 16 }, (_, index) => ({
        id: String(index),
        task: "review",
        state: "due" as const,
        name: taskText,
        text: taskText,
      })),
    };

    const rawLength = `rhizome-desktop:${JSON.stringify({
      v: 1,
      section: "tasks",
      search: "",
      tasks: fullTasks,
    })}`.length;

    expect(rawLength).toBeGreaterThan(4096);

    const fullTitle = desktopTitle({
      section: "tasks",
      search: "",
      location: "/tasks",
      viewState: { [tabsKey]: '{"v":3,"tabs":[]}', [railKey]: "outline" },
      tasks: fullTasks,
    });

    expect(fullTitle.length).toBeLessThanOrEqual(4096);
    expect(new TextEncoder().encode(fullTitle).length).toBeLessThan(65536);

    const parsed = parseDesktopTitle(fullTitle);
    expect(parsed).toMatchObject({
      v: 1,
      section: "tasks",
      search: "",
      location: "/tasks",
      viewState: { [tabsKey]: '{"v":3,"tabs":[]}', [railKey]: "outline" },
      tasks: { needs: 16 },
    });

    const parsedTasks = parsed.tasks;
    expect(isJsonObject(parsedTasks) && Array.isArray(parsedTasks.items)).toBe(true);

    if (isJsonObject(parsedTasks) && Array.isArray(parsedTasks.items)) {
      // Shortening name/text keeps all 16 task notification identities intact.
      expect(parsedTasks.items).toHaveLength(16);
      expect(parsedTasks.items.map((item) => (isJsonObject(item) ? item.id : null))).toEqual(
        Array.from({ length: 16 }, (_, index) => String(index)),
      );
    }

    // When 50 long-ID tasks plus verbose activity items and a full viewState still exceed 4,096
    // units even in minimal form, task identities still fit ahead of activity details and batching
    // with seenTaskKeys delivers every notification identity across consecutive reports.
    const fiftyTasks = {
      needs: 50,
      items: Array.from({ length: 50 }, (_, index) => ({
        id: `task-notification-item-${String(index).padStart(3, "0")}-${"x".repeat(40)}`,
        task: "nightly-architecture-review",
        state: "due" as const,
        name: taskText,
        text: taskText,
      })),
    };

    const verboseActivity = {
      count: 8,
      items: Array.from({ length: 8 }, (_, index) => ({
        id: `indexing-job-${index}-${"a".repeat(80)}`,
        title: `Background indexing pass ${index} ${"b".repeat(70)}`,
        detail: `Processing markdown and ontology projections ${"c".repeat(160)}`,
      })),
    };

    const fullTabs = JSON.stringify({
      v: 3,
      tabs: Array.from({ length: 40 }, (_, index) => ({
        kind: "note",
        path: `docs/section/note-${String(index).padStart(2, "0")}.md`,
      })),
    });

    const seen = new Set<string>();
    let rounds = 0;

    while (rounds < 10) {
      rounds += 1;

      const result = desktopTitleWithMeta(
        {
          section: "notes",
          search: "",
          location: "/notes",
          viewState: { [tabsKey]: fullTabs, [railKey]: "outline" },
          tasks: fiftyTasks,
          activity: verboseActivity,
        },
        seen,
        { initialTasks: true },
      );

      expect(result.title.length).toBeLessThanOrEqual(4096);
      expect(parseDesktopTitle(result.title)).toMatchObject({
        activity: { count: 8 },
        tasks: { needs: 50, initial: true },
      });

      for (const key of result.deliveredTaskKeys) seen.add(key);

      if (!result.hasRemainingUnseenTasks) break;
    }

    expect(seen.size).toBe(50);

    for (const item of fiftyTasks.items) expect(seen.has(desktopTaskKey(item))).toBe(true);

    // An oversized non-tab viewState value that cannot fit the reserved budget omits viewState
    // instead of sending an empty map that would wipe Rust's saved snapshot.
    const oversizedTitle = desktopTitle({
      section: "tasks",
      search: "",
      location: "/tasks",
      viewState: { [`${transientPrefix}huge`]: "x".repeat(3500) },
      tasks: fullTasks,
    });

    expect(oversizedTitle.length).toBeLessThanOrEqual(4096);
    expect(parseDesktopTitle(oversizedTitle)).not.toHaveProperty("viewState");
  });

  it("bounds oversized core search and request fields so the title stays valid within 4,096 UTF-16 units", () => {
    const longSearchTitle = desktopTitle({
      section: "notes",
      search: "a".repeat(4100),
      location: "/notes?search=long",
      viewState: { [railKey]: "outline" },
    });

    expect(longSearchTitle.length).toBeLessThanOrEqual(4096);
    expect(parseDesktopTitle(longSearchTitle)).toEqual({
      v: 1,
      section: "notes",
      search: "a".repeat(500),
      location: "/notes?search=long",
      viewState: { [railKey]: "outline" },
    });

    const hugeRequestTitle = desktopTitle({
      section: "tasks",
      search: " ".repeat(200),
      location: "/tasks",
      viewState: { [railKey]: "outline" },
      request: { n: 1, action: "openTaskWorktree", path: `/${"p".repeat(4200)}` },
    });

    expect(hugeRequestTitle.length).toBeLessThanOrEqual(4096);
    const parsedRequestTitle = parseDesktopTitle(hugeRequestTitle);
    expect(parsedRequestTitle).not.toHaveProperty("request");
    expect(parsedRequestTitle.location).toBe("/tasks");

    // Even a very long search URL leaves guaranteed room for task notification identities.
    const longUrlResult = desktopTitleWithMeta({
      section: "notes",
      search: "a".repeat(500),
      location: `/notes?search=${"q".repeat(3800)}`,
      viewState: { [railKey]: "outline" },
      tasks: {
        needs: 2,
        items: [
          { id: "task-1", task: "review", state: "due", text: "Due now" },
          { id: "task-2", task: "lint", state: "ready", text: "Ready" },
        ],
      },
    });

    expect(longUrlResult.title.length).toBeLessThanOrEqual(4096);
    expect(longUrlResult.deliveredTaskKeys).toHaveLength(2);
    expect(longUrlResult.hasRemainingUnseenTasks).toBe(false);
    expect(parseDesktopTitle(longUrlResult.title)).toMatchObject({
      viewState: { [railKey]: "outline" },
      tasks: { needs: 2 },
    });
  });
});
