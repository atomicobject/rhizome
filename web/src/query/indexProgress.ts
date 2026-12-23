// The server's one record of running index work, as this page last heard it from
// an `index.progress` event or `/api/v1/status`. It changes no query's data.
import { useSyncExternalStore } from "react";

import type { StatusResponse } from "../api/types";

export type IndexProgress = NonNullable<StatusResponse["indexProgress"]>;

let current: IndexProgress | null = null;

const listeners = new Set<() => void>();

function publish(next: IndexProgress | null) {
  current = next;

  for (const listener of listeners) listener();
}

/** Keep `next` unless the page already has a later record. */
export function recordIndexProgress(next: IndexProgress | null | undefined) {
  if (!next || (current && next.revision <= current.revision)) return;
  publish(next);
}

/** Forget the record: events were lost, and a new server numbers its own. */
export function resetIndexProgress() {
  if (current) publish(null);
}

export const getIndexProgress = () => current;

export function subscribeIndexProgress(listener: () => void) {
  listeners.add(listener);

  return () => {
    listeners.delete(listener);
  };
}

export const useIndexProgress = () =>
  useSyncExternalStore(subscribeIndexProgress, getIndexProgress, getIndexProgress);
