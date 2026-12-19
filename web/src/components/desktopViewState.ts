import { useEffect, useMemo, useState, useSyncExternalStore } from "react";

import { isJsonObject, isPlainObject, isString } from "../api/parse";
import type { OmarchyPalette } from "../lib/desktopTheme";

declare global {
  interface Window {
    /** Set by Rhizome Desktop's content view initialization script. */
    __RHIZOME_DESKTOP__?: boolean;
    __RHIZOME_DESKTOP_TASK_ACK__?: boolean;
    /** Set by Rhizome Desktop when it serves live view state on demand. */
    __RHIZOME_DESKTOP_VIEW_STATE_HOST__?: boolean;
    /** The chrome theme current when Rhizome Desktop opened the window. */
    __RHIZOME_DESKTOP_THEME__?: string;
    __RHIZOME_DESKTOP_OMARCHY__?: OmarchyPalette;
    __RHIZOME_DESKTOP_VIEW_STATE__?: { worktree: string; entries: Record<string, string> };
  }
}

type SavedViewStatePayload = {
  worktree: string;
  entries: Record<string, string>;
};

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

const VIEW_STATE_REQUEST_TITLE = "rhizome-desktop:view-state";

const VIEW_STATE_HANDSHAKE_TIMEOUT_MS = 1500;

// With the Unicode flag, a valid surrogate pair is one code point outside this range.
export const loneSurrogate = /[\ud800-\udfff]/u;

/** The app marks its content view with an initialization script. */
export function inDesktop(): boolean {
  return window.__RHIZOME_DESKTOP__ === true;
}

export function smallCoreKeyPriority(key: string): number {
  return SMALL_CORE_VIEW_STATE_KEYS.findIndex((rule) =>
    "prefix" in rule ? key.startsWith(rule.prefix) : key === rule.key,
  );
}

export function isTabsViewStateKey(key: string): boolean {
  return key.startsWith(TABS_VIEW_STATE_PREFIX);
}

export function isAllowlistedViewStateKey(key: string): boolean {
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

let pendingHostViewState: SavedViewStatePayload | undefined;

function readViewStateCommand(event: Event): SavedViewStatePayload | null {
  const detail: unknown = event instanceof CustomEvent ? event.detail : null;

  if (
    !isJsonObject(detail) ||
    detail.command !== "view-state" ||
    !isString(detail.worktree) ||
    !isJsonObject(detail.entries)
  ) {
    return null;
  }

  const entries: Array<[string, string]> = [];

  for (const [key, value] of Object.entries(detail.entries)) {
    if (isAllowlistedViewStateKey(key) && isString(value)) entries.push([key, value]);
  }

  return { worktree: detail.worktree, entries: Object.fromEntries(entries) };
}

// A return to a running vault reuses its origin, but another window may
// have left a newer view there. A reload keeps this document's live tabs.
function reloadWithLiveState(): boolean {
  try {
    const navigation = performance.getEntriesByType?.("navigation")[0];

    return (
      !!navigation &&
      "type" in navigation &&
      navigation.type === "reload" &&
      window.sessionStorage.getItem(RESTORED_KEY) !== null
    );
  } catch {
    return true;
  }
}

export function useDesktopViewStateReady(): boolean {
  const [ready, setReady] = useState(
    () =>
      !inDesktop() || window.__RHIZOME_DESKTOP_VIEW_STATE_HOST__ !== true || reloadWithLiveState(),
  );

  useEffect(() => {
    if (ready) return;

    let settled = false;

    const finish = () => {
      if (settled) return;
      settled = true;
      window.clearTimeout(timer);
      window.removeEventListener("rhizome:desktop", onEvent);
      setReady(true);
    };

    const onEvent = (event: Event) => {
      const payload = readViewStateCommand(event);

      if (!payload) return;
      pendingHostViewState = payload;
      finish();
    };

    const timer = window.setTimeout(finish, VIEW_STATE_HANDSHAKE_TIMEOUT_MS);
    window.addEventListener("rhizome:desktop", onEvent);
    document.title = VIEW_STATE_REQUEST_TITLE;

    return () => {
      settled = true;
      window.clearTimeout(timer);
      window.removeEventListener("rhizome:desktop", onEvent);
    };
  }, [ready]);

  return ready;
}

export function restoreDesktopViewState(vaultPath: string | null | undefined): void {
  if (!inDesktop()) return;
  const payload: unknown = pendingHostViewState ?? window.__RHIZOME_DESKTOP_VIEW_STATE__;

  if (!isPlainObject(payload) || !isString(payload.worktree) || !isPlainObject(payload.entries))
    return;

  const matches = vaultPath && normalizeWorktree(vaultPath) === normalizeWorktree(payload.worktree);

  try {
    const storage = window.sessionStorage;

    if (!pendingHostViewState && storage.getItem(RESTORED_KEY) !== null) {
      delete window.__RHIZOME_DESKTOP_VIEW_STATE__;

      return;
    }

    if (!matches) return;
    storage.setItem(RESTORED_KEY, "1");

    if (pendingHostViewState) {
      for (const key of Object.keys(storage)) {
        if (isAllowlistedViewStateKey(key) && !Object.hasOwn(payload.entries, key)) {
          storage.removeItem(key);
          notifyDesktopViewState(key);
        }
      }
    }

    for (const [key, value] of Object.entries(payload.entries)) {
      if (
        isAllowlistedViewStateKey(key) &&
        isString(value) &&
        (pendingHostViewState || storage.getItem(key) === null)
      ) {
        storage.setItem(key, value);
        notifyDesktopViewState(key);
      }
    }
  } catch {
    // Session storage is optional in restricted webviews.
  }

  if (matches) {
    pendingHostViewState = undefined;
    delete window.__RHIZOME_DESKTOP_VIEW_STATE__;
  }
}

const viewStateListeners = new Set<() => void>();

const touchedViewStateKeys = new Map<string, number>();

let viewStateTouchSequence = 0;

let viewStateVersion = 0;

let viewStateNotificationPending = false;

let lastViewState: Record<string, string> | undefined;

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

function readDesktopViewState(): Record<string, string> | undefined {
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

export function useDesktopViewState(locationKey: string): Record<string, string> | undefined {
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
