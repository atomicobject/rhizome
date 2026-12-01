import { useSyncExternalStore } from "react";

// What a request button does when clicked: send its request to Rhizome chat,
// or copy it. Choosing one from any button's menu makes it every button's
// default. The workspace and its view frames share one origin, so they share
// this storage, and a change in one reaches the others as a `storage` event.
const KEY = "rhizome:request-action:v1";

export type RequestAction = "chat" | "copy";

const listeners = new Set<() => void>();

// The choice while browser storage is unavailable, until reload.
let unsaved: RequestAction = "chat";

// Read on every render, so a button mounted after another frame's change sees it.
function read(): RequestAction {
  try {
    return window.localStorage.getItem(KEY) === "copy" ? "copy" : "chat";
  } catch {
    return unsaved;
  }
}

function changed() {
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
  unsaved = action;

  try {
    window.localStorage.setItem(KEY, action);
  } catch {
    // Browser storage is optional.
  }

  changed();
}

export const useRequestAction = () =>
  useSyncExternalStore(subscribe, read, (): RequestAction => "chat");
