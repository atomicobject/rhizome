import { useSyncExternalStore } from "react";

// What a request button does when clicked: send its request to Rhizome chat,
// or copy it. Choosing one from any button's menu makes it every button's
// default. The workspace and its view frames share one origin, so they share
// this storage, and a change in one reaches the others as a `storage` event.
const KEY = "rhizome:request-action:v1";

export type RequestAction = "chat" | "copy";

const listeners = new Set<() => void>();

// The last choice made here, which wins until reload when storage refused it.
let unsaved: RequestAction = "chat";

let stored = true;

// Read on every render, so a button mounted after another frame's change sees it.
function read(): RequestAction {
  if (!stored) return unsaved;

  try {
    return window.localStorage.getItem(KEY) === "copy" ? "copy" : "chat";
  } catch {
    return unsaved;
  }
}

function changed() {
  for (const listener of listeners) listener();
}

// Another frame saved a choice, so storage holds the latest one again.
function storedElsewhere(event: StorageEvent) {
  if (event.key !== KEY) return;
  stored = true;
  changed();
}

function subscribe(listener: () => void) {
  if (listeners.size === 0) window.addEventListener("storage", storedElsewhere);
  listeners.add(listener);

  return () => {
    listeners.delete(listener);

    if (listeners.size === 0) window.removeEventListener("storage", storedElsewhere);
  };
}

export function setRequestAction(action: RequestAction) {
  unsaved = action;

  try {
    window.localStorage.setItem(KEY, action);
    stored = true;
  } catch {
    // Browser storage is optional, or full.
    stored = false;
  }

  changed();
}

export const useRequestAction = () =>
  useSyncExternalStore(subscribe, read, (): RequestAction => "chat");
