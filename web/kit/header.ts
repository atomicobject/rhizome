// A view's additions to the workspace header above it (SET_HEADER_MESSAGE): a
// subtitle in the title's info tip, a few actions, and a switch before the
// header's own tools. The workspace draws them and sends a person's choice back here, where
// the view's own handler runs. In an experience frame each page sets its own.
import { useEffect, useRef, useSyncExternalStore } from "react";

import { isPlainObject, isString } from "../src/api/parse";
import {
  HEADER_ACTION_MESSAGE,
  HEADER_SHOWN_MESSAGE,
  SET_HEADER_MESSAGE,
  type ViewHeaderAction,
  type ViewHeaderChrome,
  type ViewHeaderSwitch,
} from "../src/lib/customViewMessages";
import { embedded } from "./editSession";
import { pageStamp, usePageBinding, type PageBinding } from "./pageBinding";

export type { HeaderIcon } from "../src/lib/customViewMessages";

export type ViewHeaderActionInput = ViewHeaderAction & { onSelect: () => void };

export type ViewHeaderSwitchInput = ViewHeaderSwitch & { onChange: (value: string) => void };

export type ViewHeaderInput = {
  /** Text in the title's info tip, such as the product a knowledge base covers. */
  subtitle?: string;
  /** Up to four quiet buttons at the end of the line; `place: "tabs"` puts one first. */
  actions?: ViewHeaderActionInput[];
  /** A segmented switch before the header's tools, such as how to read the page. */
  switch?: ViewHeaderSwitchInput;
  /**
   * True on a page that itself links to the note its record is in. The
   * workspace then drops the line above the page that does the same.
   */
  parent?: boolean;
};

// The latest input and the host's answer, per page: its tab in an experience frame, else "".
const inputs = new Map<string, () => ViewHeaderInput | null>();

const shown = new Map<string, boolean>();

const listeners = new Set<() => void>();

const pageKey = (page: PageBinding | null) => page?.tabId ?? "";

function onHostMessage(event: MessageEvent) {
  if (event.origin !== window.location.origin || event.source !== window.parent) return;
  const data: unknown = event.data;

  if (!isPlainObject(data)) return;
  const key = isString(data.tabId) ? data.tabId : "";

  if (data.type === HEADER_SHOWN_MESSAGE) {
    shown.set(key, data.shown === true);

    for (const listener of listeners) listener();

    return;
  }

  if (data.type !== HEADER_ACTION_MESSAGE || !isString(data.id)) return;
  const input = inputs.get(key)?.();

  if (input?.switch?.id === data.id && isString(data.value)) input.switch.onChange(data.value);
  else input?.actions?.find((action) => action.id === data.id)?.onSelect();
}

if (embedded) window.addEventListener("message", onHostMessage);

/** The input without its handlers, as the host takes it. */
function chrome(input: ViewHeaderInput | null): ViewHeaderChrome | null {
  if (!input) return null;
  const header: ViewHeaderChrome = {};

  if (input.subtitle) header.subtitle = input.subtitle;

  if (input.actions?.length)
    header.actions = input.actions.map(({ onSelect: _onSelect, ...action }) => action);

  if (input.switch) {
    const { onChange: _onChange, ...control } = input.switch;
    header.switch = control;
  }

  if (input.parent) header.parent = true;

  return header;
}

// Never a tail call (see customViewMessages.ts): WebKit would name the host as the sender.
const post = (page: PageBinding | null, header: ViewHeaderChrome | null) => {
  window.parent.postMessage(
    { type: SET_HEADER_MESSAGE, header, ...pageStamp(page) },
    window.location.origin,
  );
};

/** Whether the workspace header shows what the view set. */
export type ViewHeaderState = { shown: boolean };

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => {
    listeners.delete(listener);
  };
}

/**
 * Add a subtitle, actions, or a switch to the workspace header above this
 * view; null removes them. A note's presentation shows them in the note's
 * control row: the subtitle after its type, the actions after its views.
 * In a sidebar panel the panel's title row is the header: the subtitle is the
 * one number it keeps while collapsed ("6 to decide"), and the title actions
 * are its icon buttons while open. A panel that calls this keeps running while
 * collapsed, so its number stays current; any other panel pauses.
 * Returns `shown`: false on a standalone page, and in a panel on versions
 * before this, so the view can draw those controls itself. Labels and values
 * must come from the vault, never sample text.
 */
export function useViewHeader(input: ViewHeaderInput | null): ViewHeaderState {
  const page = usePageBinding();
  const key = pageKey(page);
  const navigation = page?.navigationId;
  const pageRef = useRef(page);
  pageRef.current = page;
  const latest = useRef(input);
  latest.current = input;
  const json = JSON.stringify(chrome(input));

  useEffect(() => {
    if (!embedded) return;
    inputs.set(key, () => latest.current);
    post(pageRef.current, JSON.parse(json));
  }, [json, key, navigation]);

  // Removed once the page's view goes, not before each change.
  useEffect(() => {
    if (!embedded) return;
    const stamp = pageRef.current;

    return () => {
      inputs.delete(key);
      post(stamp, null);
    };
  }, [key, navigation]);

  const answer = useSyncExternalStore(subscribe, () => shown.get(key));

  // Until the workspace answers, a framed view assumes its header shows.
  return { shown: embedded && answer !== false };
}
