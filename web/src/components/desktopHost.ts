import { useEffect, useEffectEvent, useMemo, useSyncExternalStore } from "react";

import { isBoolean, isJsonObject, isPlainObject, isString, type JsonObject } from "../api/parse";
import type { ValidationHealth } from "../api/types";
import { applyTheme } from "../lib/appearance";
import { DESKTOP_THEME_KEY } from "../lib/appearanceSettings";
import { isThemeName, type ThemeName } from "../lib/themes";

declare global {
  interface Window {
    /** Set by Rhizome Desktop's content view initialization script. */
    __RHIZOME_DESKTOP__?: boolean;
    /** The chrome theme current when Rhizome Desktop opened the window. */
    __RHIZOME_DESKTOP_THEME__?: string;
    __RHIZOME_DESKTOP_VIEW_STATE__?: { worktree: string; entries: Record<string, string> };
  }
}

// Rhizome Desktop draws the workspace header in its native toolbar (SPEC-0119).
// The page has no native permissions: it reports its state through the
// document title, and the app sends it commands as `rhizome:desktop` events.

export const SECTIONS = ["notes", "ontology", "explorer", "agent", "tasks", "graphql"] as const;

export type Section = (typeof SECTIONS)[number];

export type DesktopCommand =
  | { command: "section"; section: Section }
  | { command: "search"; query: string }
  | { command: "issues" }
  | { command: "shortcuts" }
  | { command: "find" }
  | { command: "sidebar"; collapsed: boolean }
  /** Toggles the right pane, from the toolbar button. */
  | { command: "pane" }
  /** Shows the right pane on Chat, or hides it when Chat shows (⌥⌘B). */
  | { command: "chat" }
  /** Opens a task's page, after a click on its notification. */
  | { command: "task"; task: string }
  /** Toggles the floating background activity popover from the toolbar indicator. */
  | { command: "activity" }
  /** The chat settings changed in the app's Settings, so the page reads them again. */
  | { command: "agent-settings" };

/** One active background process reported to the Desktop toolbar. */
export type DesktopActivityItem = {
  id: string;
  title: string;
  detail?: string;
};

export type DesktopActivity = { count: number; items: DesktopActivityItem[] };

/** A task item that needs the person, for the Dock badge and notifications. */
export type DesktopTaskItem = {
  id: string;
  task: string;
  name?: string;
  state: "due" | "ready" | "needs-attention";
  /** The item's summary or reason, shortened. */
  text: string;
};

export type DesktopTasks = { needs: number; items: DesktopTaskItem[] };

export type DesktopReport = {
  section: Section;
  search: string;
  location?: string;
  viewState?: Record<string, string>;
  issues?: number | null;
  health?: ValidationHealth;
  /** The workbench sidebar's state, once the app has sent its stored choice. */
  sidebarCollapsed?: boolean;
  /** How many times the page itself toggled it, sent with `sidebarCollapsed`. */
  sidebarToggles?: number;
  /** The right pane's state; absent where a section has no right pane. */
  paneCollapsed?: boolean;
  /** The page's latest Tasks request; the app acts on each new `n` once. */
  request?: NumberedRequest;
  /** The repository's open task items that need the person, unsnoozed. */
  tasks?: DesktopTasks;
  /** Non-blocking background processes active in the workspace (indexing and starter setup). */
  activity?: DesktopActivity;
};

/** What the Tasks page may ask the app to do. The app validates both. */
export type DesktopRequest =
  | { action: "openTaskWorktree"; path: string }
  | { action: "startTask"; item: string }
  | { action: "openRepositorySettings" };

type NumberedRequest = DesktopRequest & { n: number };

let latestRequest: NumberedRequest | undefined;

const requestListeners = new Set<() => void>();

/** Asks Rhizome Desktop to act; the next title report carries the request. */
export function requestDesktop(request: DesktopRequest) {
  latestRequest = { ...request, n: (latestRequest?.n ?? 0) + 1 };

  for (const listener of requestListeners) listener();
}

function subscribeRequests(listener: () => void) {
  requestListeners.add(listener);

  return () => {
    requestListeners.delete(listener);
  };
}

export function useDesktopRequest(): NumberedRequest | undefined {
  return useSyncExternalStore(subscribeRequests, () => latestRequest);
}

// Small core keys are reserved ahead of the variable-length tab list so long
// tab sets never crowd out Home, rail, or search-sequence state.
const SMALL_CORE_VIEW_STATE_KEYS = [
  { prefix: "rhizome:notes:home:v1:" },
  { key: "rhizome:notes:right-rail:tab:v1" },
  { key: "rhizome:notes:search-tab-sequence" },
] as const;

const TABS_VIEW_STATE_PREFIX = "rhizome:notes:tabs:v3:";

const EXTRA_VIEW_STATE_KEYS = [
  { prefix: "rhizome:view:transient:v3:" },
  { prefix: "rhizome:ontology-properties:details:v1:" },
  { prefix: "rhizome:ontology-properties:empty:v1:" },
] as const;

const RESTORED_KEY = "__rhizome_desktop_restored__";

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

const utf8 = new TextEncoder();

// With the Unicode flag, a valid surrogate pair is one code point outside this range.
const loneSurrogate = /[\ud800-\udfff]/u;

function smallCoreKeyPriority(key: string): number {
  return SMALL_CORE_VIEW_STATE_KEYS.findIndex((rule) =>
    "prefix" in rule ? key.startsWith(rule.prefix) : key === rule.key,
  );
}

function isTabsViewStateKey(key: string): boolean {
  return key.startsWith(TABS_VIEW_STATE_PREFIX);
}

function isAllowlistedViewStateKey(key: string): boolean {
  return (
    smallCoreKeyPriority(key) >= 0 ||
    isTabsViewStateKey(key) ||
    EXTRA_VIEW_STATE_KEYS.some((rule) => key.startsWith(rule.prefix))
  );
}

function normalizeWorktree(path: string): string {
  const slashes = path.replaceAll("\\", "/");
  const trimmed = slashes.replace(/\/+$/, "");
  const normalized = trimmed || (slashes.startsWith("/") ? "/" : "");

  return /^[a-z]:(?:\/|$)/i.test(normalized) ? normalized.toLowerCase() : normalized;
}

export function restoreDesktopViewState(vaultPath: string | null | undefined): void {
  if (!inDesktop()) return;
  const payload: unknown = window.__RHIZOME_DESKTOP_VIEW_STATE__;

  if (!isPlainObject(payload) || !isString(payload.worktree) || !isPlainObject(payload.entries))
    return;

  const matches = vaultPath && normalizeWorktree(vaultPath) === normalizeWorktree(payload.worktree);

  try {
    const storage = window.sessionStorage;

    if (storage.getItem(RESTORED_KEY) !== null) {
      delete window.__RHIZOME_DESKTOP_VIEW_STATE__;

      return;
    }

    if (!matches) return;
    storage.setItem(RESTORED_KEY, "1");

    for (const [key, value] of Object.entries(payload.entries)) {
      if (isAllowlistedViewStateKey(key) && isString(value) && storage.getItem(key) === null) {
        storage.setItem(key, value);
        notifyDesktopViewState(key);
      }
    }
  } catch {
    // Session storage is optional in restricted webviews.
  }

  if (matches) delete window.__RHIZOME_DESKTOP_VIEW_STATE__;
}

const viewStateListeners = new Set<() => void>();

const touchedViewStateKeys = new Map<string, number>();

let viewStateTouchSequence = 0;

let viewStateVersion = 0;

let viewStateNotificationPending = false;

let lastViewState: DesktopReport["viewState"];

let lastViewStateJson: string | undefined;

export function notifyDesktopViewState(key?: string): void {
  if (!inDesktop()) return;

  if (key && isAllowlistedViewStateKey(key))
    touchedViewStateKeys.set(key, ++viewStateTouchSequence);

  if (viewStateNotificationPending) return;
  viewStateNotificationPending = true;

  // A view can migrate its stored state during render. Notify after React leaves that render.
  queueMicrotask(() => {
    viewStateNotificationPending = false;
    viewStateVersion++;

    for (const listener of viewStateListeners) listener();
  });
}

function subscribeViewState(listener: () => void) {
  viewStateListeners.add(listener);

  return () => {
    viewStateListeners.delete(listener);
  };
}

function readDesktopViewState(): DesktopReport["viewState"] {
  try {
    const storage = window.sessionStorage;
    const keys: Array<{ key: string; core: number; touched: number }> = [];

    for (let index = 0; index < storage.length; index++) {
      const key = storage.key(index);

      if (key === null || !isAllowlistedViewStateKey(key)) continue;
      keys.push({
        key,
        core: smallCoreKeyPriority(key),
        touched: touchedViewStateKeys.get(key) ?? 0,
      });
    }

    keys.sort((a, b) => {
      const aCore = a.core >= 0 ? a.core : Number.POSITIVE_INFINITY;
      const bCore = b.core >= 0 ? b.core : Number.POSITIVE_INFINITY;

      if (aCore !== bCore) return aCore - bCore;

      const aTabs = isTabsViewStateKey(a.key) ? 0 : 1;
      const bTabs = isTabsViewStateKey(b.key) ? 0 : 1;

      if (aTabs !== bTabs) return aTabs - bTabs;

      if (a.touched !== b.touched) return b.touched - a.touched;

      return a.key.localeCompare(b.key);
    });

    const entries: Array<[string, string]> = [];

    for (const { key } of keys) {
      const value = storage.getItem(key);

      if (value === null || loneSurrogate.test(key) || loneSurrogate.test(value)) continue;
      entries.push([key, value]);
    }

    return Object.fromEntries(entries);
  } catch {
    return undefined;
  }
}

export function useDesktopViewState(locationKey: string): DesktopReport["viewState"] {
  const version = useSyncExternalStore(subscribeViewState, () => viewStateVersion);

  return useMemo(() => {
    if (!inDesktop()) return undefined;
    const viewState = readDesktopViewState();
    const json = viewState === undefined ? undefined : JSON.stringify(viewState);

    if (json !== lastViewStateJson) {
      lastViewState = viewState;
      lastViewStateJson = json;
    }

    return lastViewState;
  }, [locationKey, version]);
}

/** The app marks its content view with an initialization script. */
export function inDesktop(): boolean {
  return window.__RHIZOME_DESKTOP__ === true;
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

type DesktopTitlePayload = Omit<DesktopReport, "location" | "viewState"> & {
  v: 1;
  location?: string;
  viewState?: Record<string, string>;
};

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

function fitTaskItems(payload: DesktopTitlePayload, tasks: DesktopTasks): DesktopTasks {
  const items: DesktopTaskItem[] = [];

  for (const item of tasks.items) {
    const candidate: DesktopTasks = { needs: tasks.needs, items: [...items, item] };

    if (!fitsTitleBudget(encodeDesktopTitle({ ...payload, tasks: candidate }))) break;
    items.push(item);
  }

  return { needs: tasks.needs, items };
}

function boundedSearch(search: string): string {
  const chars = Array.from(search);

  return chars.length <= SEARCH_CHAR_LIMIT ? search : chars.slice(0, SEARCH_CHAR_LIMIT).join("");
}

function fitCorePayload(
  coreToolbar: Omit<DesktopReport, "location" | "viewState" | "tasks" | "activity">,
): DesktopTitlePayload {
  const search = boundedSearch(coreToolbar.search);
  const candidate: DesktopTitlePayload = { v: 1, ...coreToolbar, search };

  if (fitsTitleBudget(encodeDesktopTitle(candidate))) return candidate;

  const { request: _droppedRequest, ...withoutRequest } = candidate;

  if (fitsTitleBudget(encodeDesktopTitle(withoutRequest))) return withoutRequest;

  const chars = Array.from(search);

  while (chars.length > 0) {
    chars.pop();
    const trimmed: DesktopTitlePayload = { ...withoutRequest, search: chars.join("") };

    if (fitsTitleBudget(encodeDesktopTitle(trimmed))) return trimmed;
  }

  return { ...withoutRequest, search: "" };
}

export function desktopTitle(report: DesktopReport): string {
  const { location, viewState, tasks, activity, ...coreToolbar } = report;
  let payload = fitCorePayload(coreToolbar);

  const validLocation = boundedLocation(location);

  if (validLocation !== undefined) {
    const withLocation: DesktopTitlePayload = { ...payload, location: validLocation };

    if (fitsTitleBudget(encodeDesktopTitle(withLocation))) payload = withLocation;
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
    const withTasks: DesktopTitlePayload = { ...payload, tasks: { needs: tasks.needs, items: [] } };

    if (fitsTitleBudget(encodeDesktopTitle(withTasks))) {
      payload = withTasks;
      hasTasks = true;
    }
  }

  if (hasActivity && activity !== undefined) {
    payload = { ...payload, activity: fitActivityItems(payload, activity) };
  }

  if (hasTasks && tasks !== undefined) {
    payload = { ...payload, tasks: fitTaskItems(payload, tasks) };
  }

  return encodeDesktopTitle(payload);
}

function readCommand(event: Event): DesktopCommand | null {
  const detail: unknown = event instanceof CustomEvent ? event.detail : null;

  if (!isJsonObject(detail)) return null;
  const { command } = detail;

  if (command === "section") {
    const section = SECTIONS.find((name) => name === detail.section);

    return section ? { command, section } : null;
  }

  if (command === "search") return isString(detail.query) ? { command, query: detail.query } : null;

  if (
    command === "issues" ||
    command === "shortcuts" ||
    command === "find" ||
    command === "pane" ||
    command === "chat" ||
    command === "activity" ||
    command === "agent-settings"
  )
    return { command };

  if (command === "task") return isString(detail.task) ? { command, task: detail.task } : null;

  if (command === "sidebar")
    return isBoolean(detail.collapsed) ? { command, collapsed: detail.collapsed } : null;

  return null;
}

/** The app's theme command: the chrome theme its settings hold. The page
 * applies it itself, so components never see it. */
function applyThemeCommand(event: Event): boolean {
  const detail: unknown = event instanceof CustomEvent ? event.detail : null;

  if (!isJsonObject(detail) || detail.command !== "theme") return false;

  if (isString(detail.theme) && isThemeName(detail.theme)) {
    applyTheme(detail.theme);
    rememberTheme(detail.theme);
  }

  return true;
}

/** Stamped, so a reload paints this theme only when it is newer than the one
 * the window opened with. */
function rememberTheme(theme: ThemeName) {
  try {
    localStorage.setItem(DESKTOP_THEME_KEY, JSON.stringify({ theme, at: Date.now() }));
  } catch {
    // Without storage, a reload paints the window's theme until the app sends its own.
  }
}

/** Calls `handle` for each command the app sends the page. */
export function useDesktopCommands(handle: (command: DesktopCommand) => void) {
  const onCommand = useEffectEvent(handle);

  useEffect(() => {
    const listener = (event: Event) => {
      if (applyThemeCommand(event)) return;

      const command = readCommand(event);

      if (command) onCommand(command);
    };

    window.addEventListener("rhizome:desktop", listener);

    return () => window.removeEventListener("rhizome:desktop", listener);
  }, []);
}
