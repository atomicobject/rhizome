import { useSyncExternalStore } from "react";

// What a request button does when clicked: send its request to Rhizome chat,
// or copy it. Choosing one from any button's menu makes it every button's
// default. The workspace and its view frames share one origin, so they share
// this storage, and a change in one reaches the others as a `storage` event.
const KEY = "rhizome:request-action:v1";

export type RequestAction = "chat" | "copy";

const listeners = new Set<() => void>();

function read(): RequestAction {
  try {
    return window.localStorage.getItem(KEY) === "copy" ? "copy" : "chat";
  } catch {
    // Browser storage is optional; requests go to chat.
    return "chat";
  }
}

let current: RequestAction | null = null;

const snapshot = () => (current ??= read());

function changed() {
  current = read();

  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  if (listeners.size === 0) window.addEventListener("storage", changed);
  listeners.add(listener);

  return () => {
    listeners.delete(listener);

    if (listeners.size === 0) window.removeEventListener("storage", changed);
  };
}

export function setRequestAction(action: RequestAction) {
  try {
    window.localStorage.setItem(KEY, action);
  } catch {
    // Browser storage is optional; the choice lasts until reload.
  }

  current = action;

  for (const listener of listeners) listener();
}

export const useRequestAction = () =>
  useSyncExternalStore(subscribe, snapshot, (): RequestAction => "chat");
