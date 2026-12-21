import { useSyncExternalStore } from "react";

import { clampWidth, type PanelRange } from "../shellPanes";

// How wide the open record is, for every list. The workspace and its view
// frames share one origin, so they share this storage, and a change in one
// reaches the others as a `storage` event.
const KEY = "rhizome:ledger:leaf:v1";

export const LEAF_RANGE: PanelRange = { min: 360, max: 760, initial: 460 };

const listeners = new Set<() => void>();

// The last width set here, which wins until reload when storage refuses it.
let unsaved: number | null = null;

function read(): number {
  if (unsaved !== null) return unsaved;

  try {
    const width = Number.parseInt(window.localStorage.getItem(KEY) ?? "", 10);

    return Number.isNaN(width) ? LEAF_RANGE.initial : clampWidth(width, LEAF_RANGE);
  } catch {
    return LEAF_RANGE.initial;
  }
}

function onStorage(event: StorageEvent) {
  if (event.key !== KEY) return;
  unsaved = null;

  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  if (listeners.size === 0) window.addEventListener("storage", onStorage);
  listeners.add(listener);

  return () => {
    listeners.delete(listener);

    if (listeners.size === 0) window.removeEventListener("storage", onStorage);
  };
}

export function setLeafWidth(width: number) {
  const next = clampWidth(width, LEAF_RANGE);

  try {
    window.localStorage.setItem(KEY, String(next));
    unsaved = null;
  } catch {
    // Browser storage is optional, or full.
    unsaved = next;
  }

  for (const listener of listeners) listener();
}

export const useLeafWidth = () => useSyncExternalStore(subscribe, read, () => LEAF_RANGE.initial);
