import { useEffect, useEffectEvent, useSyncExternalStore } from "react";

import { isBoolean, isJsonObject, isString } from "../api/parse";
import type { ValidationHealth } from "../api/types";
import { DESKTOP_THEME_KEY } from "../lib/appearanceSettings";
import { applyDesktopTheme, isDesktopTheme, type DesktopTheme } from "../lib/desktopTheme";
import { THEMES } from "../lib/themes";

export { desktopTaskKey, desktopTitle, desktopTitleWithMeta } from "./desktopTitle";

export {
  inDesktop,
  notifyDesktopViewState,
  restoreDesktopViewState,
  useDesktopViewState,
  useDesktopViewStateReady,
} from "./desktopViewState";

// Rhizome Desktop draws the workspace header in its native toolbar (SPEC-0119).
// The page has no native permissions: it reports its state through the
// document title, and the app sends it commands as `rhizome:desktop` events.

export const SECTIONS = ["notes", "ontology", "explorer", "agent", "tasks", "graphql"] as const;

const DESKTOP_COMMAND_EVENT = "rhizome:desktop";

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
  /** Turns Select for chat on or off, from the toolbar button. */
  | { command: "pick" }
  /** Gives the custom view on screen the whole window, or returns it. */
  | { command: "full-window" }
  /** The chat settings changed in the app's Settings, so the page reads them again. */
  | { command: "agent-settings" }
  | { command: "agent-recheck" };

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
  /** Select for chat; absent where the page offers no picking. */
  pick?: { on: boolean; disabled: boolean };
  /** Whether a custom view has the whole window; absent unless one is on screen. */
  fullWindow?: boolean;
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
    command === "pick" ||
    command === "full-window" ||
    command === "agent-settings" ||
    command === "agent-recheck"
  )
    return { command };

  if (command === "task") return isString(detail.task) ? { command, task: detail.task } : null;

  if (command === "sidebar")
    return isBoolean(detail.collapsed) ? { command, collapsed: detail.collapsed } : null;

  return null;
}

const presetNames = THEMES.map((preset) => preset.id);

function applyThemeCommand(event: Event): boolean {
  const detail: unknown = event instanceof CustomEvent ? event.detail : null;

  if (!isJsonObject(detail) || detail.command !== "theme") return false;

  if (isDesktopTheme(detail, presetNames)) {
    applyDesktopTheme(document.documentElement, detail);
    rememberTheme(detail);
  }

  return true;
}

/** Stamped, so a reload paints this theme only when it is newer than the one
 * the window opened with. */
function rememberTheme(choice: DesktopTheme) {
  try {
    const omarchy = choice.theme === "omarchy" ? choice.omarchy : undefined;

    localStorage.setItem(
      DESKTOP_THEME_KEY,
      JSON.stringify({ theme: choice.theme, omarchy, at: Date.now() }),
    );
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

    window.addEventListener(DESKTOP_COMMAND_EVENT, listener);

    return () => window.removeEventListener(DESKTOP_COMMAND_EVENT, listener);
  }, []);
}

export function whenDesktopReceivesTaskBatch(revision: number, received: () => void) {
  const stop = () => window.removeEventListener(DESKTOP_COMMAND_EVENT, listener);

  const listener = (event: Event) => {
    const detail: unknown = event instanceof CustomEvent ? event.detail : null;

    if (
      !isJsonObject(detail) ||
      detail.command !== "task-batch-received" ||
      detail.revision !== revision
    )
      return;

    stop();
    received();
  };

  window.addEventListener(DESKTOP_COMMAND_EVENT, listener);

  return stop;
}
