import { isJsonObject, isString, type JsonObject } from "../api/parse";
import type {
  DesktopActivity,
  DesktopActivityItem,
  DesktopReport,
  DesktopTaskItem,
  DesktopTasks,
} from "./desktopHost";
import {
  isAllowlistedViewStateKey,
  isTabsViewStateKey,
  loneSurrogate,
  smallCoreKeyPriority,
} from "./desktopViewState";

const LOCATION_BYTE_LIMIT = 8192;

// Matches desktop/src-tauri/src/page.rs SEARCH_LIMIT (Unicode scalar values).
const SEARCH_CHAR_LIMIT = 500;

// Chromium (WebView2 on Windows) truncates document.title at 4,096 UTF-16 code units.
const TITLE_UTF16_LIMIT = 4096;

// Reserve a fixed, task-independent ceiling for core toolbar + location + viewState
// so background task/activity refreshes never shrink or discard saved view state,
// while always leaving room for optional task/activity details within 4,096 units.
const VIEW_STATE_TITLE_UTF16_LIMIT = 3000;

// Reserve space ahead of the tab list for recently touched disclosure/transient keys.
const EXTRA_RESERVE_UTF16 = 512;

const TITLE_BYTE_LIMIT = 64 * 1024;

const TASK_COMPACTION_STAGES: ReadonlyArray<readonly [nameLimit: number, textLimit: number]> = [
  [60, 60],
  [32, 24],
  [24, 0],
  [0, 0],
];

const utf8 = new TextEncoder();

type DesktopWireTaskItem = Omit<DesktopTaskItem, "text"> & { text?: string };

type DesktopWireTasks = { needs: number; items: DesktopWireTaskItem[]; initial?: boolean };

type DesktopTitlePayload = Omit<DesktopReport, "location" | "viewState" | "tasks"> & {
  v: 1;
  revision?: number;
  location?: string;
  viewState?: Record<string, string>;
  tasks?: DesktopWireTasks;
};

export type DesktopTitleResult = {
  title: string;
  deliveredTaskKeys: string[];
  hasRemainingUnseenTasks: boolean;
};

/** Stable notification identity matching desktop/src-tauri/src/inbox.rs `Seen`. */
export function desktopTaskKey(item: Pick<DesktopTaskItem, "id" | "state">): string {
  return `${item.id}\0${item.state}`;
}

function boundedLocation(location: string | undefined): string | undefined {
  if (!location?.startsWith("/") || location.startsWith("//") || loneSurrogate.test(location))
    return undefined;

  for (let index = 0; index < location.length; index++) {
    const char = location.charCodeAt(index);

    if (char < 32 || char === 127) return undefined;
  }

  return utf8.encode(location).length <= LOCATION_BYTE_LIMIT ? location : undefined;
}

// HTML's document.title setter collapses runs of ASCII spaces in WebKit.
// Compact JSON emits spaces only inside string literals, so escaping the
// second and later spaces in any run makes document.title lossless.
function encodeDesktopTitle(value: DesktopTitlePayload): string {
  const json = JSON.stringify(value).replace(
    / {2,}/g,
    (run) => ` ${"\\u0020".repeat(run.length - 1)}`,
  );

  return `rhizome-desktop:${json}`;
}

function fitsTitleBudget(title: string): boolean {
  return title.length <= TITLE_UTF16_LIMIT && utf8.encode(title).length < TITLE_BYTE_LIMIT;
}

function fitsViewStateBudget(title: string): boolean {
  return (
    title.length <= VIEW_STATE_TITLE_UTF16_LIMIT && utf8.encode(title).length < TITLE_BYTE_LIMIT
  );
}

function activeNoteFromLocation(location: string | undefined): string | null {
  if (!location) return null;

  try {
    return new URL(location, "http://127.0.0.1").searchParams.get("note");
  } catch {
    return null;
  }
}

function shrinkTabsValue(
  raw: string,
  location: string | undefined,
  fits: (candidate: string) => boolean,
): string | null {
  let parsed: unknown;

  try {
    parsed = JSON.parse(raw);
  } catch {
    return null;
  }

  if (!isJsonObject(parsed) || !Array.isArray(parsed.tabs)) return null;
  const version = parsed.v;
  const rawTabs = parsed.tabs.filter(isJsonObject);

  // Titles reload from the server, so dropping them first preserves the full tab list.
  const withoutTitles = rawTabs.map((tab) => {
    if (tab.kind !== "note" || !("title" in tab)) return tab;
    const copy = { ...tab };
    delete copy.title;

    return copy;
  });

  const compact = JSON.stringify({ v: version, tabs: withoutTitles });

  if (fits(compact)) return compact;

  const activeNote = activeNoteFromLocation(location);
  const kept: JsonObject[] = [];

  // Keep the active note tab and any non-note page tab first, then fill with the newest tabs.
  const ordered = [
    ...withoutTitles.filter((tab) => tab.kind !== "note"),
    ...withoutTitles.filter((tab) => tab.kind === "note" && tab.path === activeNote),
    ...withoutTitles.filter((tab) => tab.kind === "note" && tab.path !== activeNote).reverse(),
  ];

  const orderIndex = new Map(withoutTitles.map((tab, index) => [tab, index]));

  for (const tab of ordered) {
    const candidateTabs = [...kept, tab].sort(
      (a, b) => (orderIndex.get(a) ?? 0) - (orderIndex.get(b) ?? 0),
    );

    const candidate = JSON.stringify({ v: version, tabs: candidateTabs });

    if (fits(candidate)) kept.push(tab);
  }

  if (kept.length === 0) return null;
  kept.sort((a, b) => (orderIndex.get(a) ?? 0) - (orderIndex.get(b) ?? 0));

  return JSON.stringify({ v: version, tabs: kept });
}

function fitViewState(
  viewBasePayload: DesktopTitlePayload,
  validLocation: string | undefined,
  viewState: NonNullable<DesktopReport["viewState"]>,
): DesktopReport["viewState"] {
  const rawEntries = Object.entries(viewState).filter(
    ([key, value]) =>
      isAllowlistedViewStateKey(key) &&
      isString(value) &&
      !loneSurrogate.test(key) &&
      !loneSurrogate.test(value),
  );

  if (rawEntries.length === 0) {
    const emptyTitle = encodeDesktopTitle({ ...viewBasePayload, viewState: {} });

    return fitsViewStateBudget(emptyTitle) ? {} : undefined;
  }

  const smallCoreEntries = rawEntries
    .filter(([key]) => smallCoreKeyPriority(key) >= 0)
    .sort(([a], [b]) => smallCoreKeyPriority(a) - smallCoreKeyPriority(b));

  const tabsEntries = rawEntries.filter(([key]) => isTabsViewStateKey(key));

  const extraEntries = rawEntries.filter(
    ([key]) => smallCoreKeyPriority(key) < 0 && !isTabsViewStateKey(key),
  );

  const included = new Map<string, string>();
  let bestTitle = encodeDesktopTitle(viewBasePayload);

  const candidateTitle = (key: string, value: string) =>
    encodeDesktopTitle({
      ...viewBasePayload,
      viewState: Object.fromEntries([...included, [key, value]]),
    });

  const tryInclude = (key: string, value: string, maxLength?: number): boolean => {
    const candidate = candidateTitle(key, value);

    if (!fitsViewStateBudget(candidate)) return false;

    if (maxLength !== undefined && candidate.length > maxLength) return false;

    included.set(key, value);
    bestTitle = candidate;

    return true;
  };

  // 1. Small fixed core entries first (Home, rail, search sequence).
  for (const [key, value] of smallCoreEntries) tryInclude(key, value);

  // 2. Reserve a bounded slice for the most recently touched disclosure/transient keys
  //    before filling the remaining budget with note tabs.
  const extraReserveCeiling = bestTitle.length + EXTRA_RESERVE_UTF16;
  const deferredExtras: Array<[string, string]> = [];

  for (const [key, value] of extraEntries) {
    if (!tryInclude(key, value, extraReserveCeiling)) deferredExtras.push([key, value]);
  }

  // 3. Fit note tabs (shrinking cached titles / oldest tabs if needed).
  for (const [key, value] of tabsEntries) {
    if (tryInclude(key, value)) continue;

    const shrunk = shrinkTabsValue(value, validLocation, (trimmed) =>
      fitsViewStateBudget(candidateTitle(key, trimmed)),
    );

    if (shrunk !== null) tryInclude(key, shrunk);
  }

  // 4. Fill remaining viewState budget with any deferred disclosure/transient entries.
  for (const [key, value] of deferredExtras) tryInclude(key, value);

  return included.size > 0 ? Object.fromEntries(included) : undefined;
}

function fitActivityItems(
  payload: DesktopTitlePayload,
  activity: DesktopActivity,
): DesktopActivity {
  const items: DesktopActivityItem[] = [];

  for (const item of activity.items) {
    const candidate: DesktopActivity = { count: activity.count, items: [...items, item] };

    if (!fitsTitleBudget(encodeDesktopTitle({ ...payload, activity: candidate }))) break;
    items.push(item);
  }

  return { count: activity.count, items };
}

function shortenChars(text: string, limit: number): string {
  const chars = Array.from(text);

  return chars.length > limit ? `${chars.slice(0, Math.max(0, limit - 1)).join("")}…` : text;
}

function compactTaskItem(
  item: DesktopTaskItem,
  nameLimit: number,
  textLimit: number,
): DesktopWireTaskItem {
  const compacted: DesktopWireTaskItem = {
    id: item.id,
    task: item.task,
    state: item.state,
  };

  if (nameLimit > 0 && item.name !== undefined) compacted.name = shortenChars(item.name, nameLimit);

  if (textLimit > 0 && item.text) compacted.text = shortenChars(item.text, textLimit);

  return compacted;
}

type FittedTasksResult = {
  tasks: DesktopWireTasks;
  deliveredTaskKeys: string[];
  hasRemainingUnseenTasks: boolean;
};

function fitTaskItems(
  payload: DesktopTitlePayload,
  tasks: DesktopTasks,
  seenTaskKeys?: ReadonlySet<string>,
  initial?: boolean,
): FittedTasksResult {
  const buildTasks = (items: DesktopWireTaskItem[]): DesktopWireTasks =>
    initial ? { needs: tasks.needs, items, initial: true } : { needs: tasks.needs, items };

  const fits = (items: DesktopWireTaskItem[]) =>
    fitsTitleBudget(encodeDesktopTitle({ ...payload, tasks: buildTasks(items) }));

  if (fits(tasks.items)) {
    return {
      tasks: buildTasks(tasks.items),
      deliveredTaskKeys: tasks.items.map(desktopTaskKey),
      hasRemainingUnseenTasks: false,
    };
  }

  // Shorten display text and names first so every task's notification identity still arrives.
  for (const [nameLimit, textLimit] of TASK_COMPACTION_STAGES) {
    const compacted = tasks.items.map((item) => compactTaskItem(item, nameLimit, textLimit));

    if (fits(compacted)) {
      return {
        tasks: buildTasks(compacted),
        deliveredTaskKeys: tasks.items.map(desktopTaskKey),
        hasRemainingUnseenTasks: false,
      };
    }
  }

  // If even minimal identities overflow, prioritize unseen items so every new notification
  // reaches Inbox::Seen::fresh across batched reports without shrinking viewState.
  const ordered = seenTaskKeys
    ? [
        ...tasks.items.filter((item) => !seenTaskKeys.has(desktopTaskKey(item))),
        ...tasks.items.filter((item) => seenTaskKeys.has(desktopTaskKey(item))),
      ]
    : tasks.items;

  const kept: DesktopWireTaskItem[] = [];
  const deliveredKeys = new Set<string>();

  for (const item of ordered) {
    const minimal = compactTaskItem(item, 0, 0);

    if (!fits([...kept, minimal])) continue;
    kept.push(minimal);
    deliveredKeys.add(desktopTaskKey(item));
  }

  const hasRemainingUnseenTasks = ordered.some((item) => {
    const key = desktopTaskKey(item);

    return !deliveredKeys.has(key) && !(seenTaskKeys?.has(key) ?? false);
  });

  return {
    tasks: buildTasks(kept),
    deliveredTaskKeys: [...deliveredKeys],
    hasRemainingUnseenTasks,
  };
}

function boundedSearch(search: string): string {
  const chars = Array.from(search);

  return chars.length <= SEARCH_CHAR_LIMIT ? search : chars.slice(0, SEARCH_CHAR_LIMIT).join("");
}

function fitCorePayload(
  coreToolbar: Omit<DesktopReport, "location" | "viewState" | "tasks" | "activity">,
  revision: number | undefined,
): DesktopTitlePayload {
  const search = boundedSearch(coreToolbar.search);
  // WebKit only observes the first 1,000 code units of the title.
  const candidate: DesktopTitlePayload = { v: 1, revision, ...coreToolbar, search };

  if (fitsViewStateBudget(encodeDesktopTitle(candidate))) return candidate;

  const { request: _droppedRequest, ...withoutRequest } = candidate;

  if (fitsViewStateBudget(encodeDesktopTitle(withoutRequest))) return withoutRequest;

  const chars = Array.from(search);

  while (chars.length > 0) {
    chars.pop();
    const trimmed: DesktopTitlePayload = { ...withoutRequest, search: chars.join("") };

    if (fitsViewStateBudget(encodeDesktopTitle(trimmed))) return trimmed;
  }

  return { ...withoutRequest, search: "" };
}

export function desktopTitleWithMeta(
  report: DesktopReport,
  seenTaskKeys?: ReadonlySet<string>,
  options?: { initialTasks?: boolean; revision?: number },
): DesktopTitleResult {
  const { location, viewState, tasks, activity, ...coreToolbar } = report;
  const revision = options?.revision;

  // Reserve a fixed width so revision growth cannot evict stored tabs or settings.
  let payload = fitCorePayload(
    coreToolbar,
    revision === undefined ? undefined : Number.MAX_SAFE_INTEGER,
  );

  const validLocation = boundedLocation(location);

  if (validLocation !== undefined) {
    const withLocation: DesktopTitlePayload = { ...payload, location: validLocation };

    // Keep core + location within VIEW_STATE_TITLE_UTF16_LIMIT so optional task
    // notification identities always have a guaranteed share of the 4,096-unit budget.
    if (fitsViewStateBudget(encodeDesktopTitle(withLocation))) payload = withLocation;
  }

  // Compute viewState against a task- and activity-independent ceiling so background
  // refreshes cannot evict unchanged tabs or settings.
  if (viewState !== undefined) {
    const fittedViewState = fitViewState(payload, validLocation, viewState);

    if (fittedViewState !== undefined) payload = { ...payload, viewState: fittedViewState };
  }

  // Reserve lightweight count summaries for both activity and tasks before filling detail items.
  let hasActivity = false;

  if (activity !== undefined) {
    const withActivity: DesktopTitlePayload = {
      ...payload,
      activity: { count: activity.count, items: [] },
    };

    if (fitsTitleBudget(encodeDesktopTitle(withActivity))) {
      payload = withActivity;
      hasActivity = true;
    }
  }

  let hasTasks = false;

  if (tasks !== undefined) {
    const summaryTasks: DesktopWireTasks = options?.initialTasks
      ? { needs: tasks.needs, items: [], initial: true }
      : { needs: tasks.needs, items: [] };

    const withTasks: DesktopTitlePayload = { ...payload, tasks: summaryTasks };

    if (fitsTitleBudget(encodeDesktopTitle(withTasks))) {
      payload = withTasks;
      hasTasks = true;
    }
  }

  // Fit task notification identities ahead of activity details so verbose activity items
  // can never starve task delivery.
  let deliveredTaskKeys: string[] = [];
  let hasRemainingUnseenTasks = false;

  if (hasTasks && tasks !== undefined) {
    const fittedTasks = fitTaskItems(payload, tasks, seenTaskKeys, options?.initialTasks);
    payload = { ...payload, tasks: fittedTasks.tasks };
    deliveredTaskKeys = fittedTasks.deliveredTaskKeys;
    hasRemainingUnseenTasks = fittedTasks.hasRemainingUnseenTasks;
  }

  if (hasActivity && activity !== undefined) {
    payload = { ...payload, activity: fitActivityItems(payload, activity) };
  }

  return {
    title: encodeDesktopTitle({ ...payload, revision }),
    deliveredTaskKeys,
    hasRemainingUnseenTasks,
  };
}

export function desktopTitle(report: DesktopReport, seenTaskKeys?: ReadonlySet<string>): string {
  return desktopTitleWithMeta(report, seenTaskKeys).title;
}
