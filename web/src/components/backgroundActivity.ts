// Unified background activity store for non-blocking, in-progress work
// (indexing, starter setup, and custom experiences). Blocking or actionable
// failures stay in their own banners; routine work reports here and renders
// in the top-bar ActivityIndicator (and Desktop toolbar) without shifting
// page layout.
import { useEffect, useSyncExternalStore } from "react";

export type BackgroundActivitySource = "index" | "starter" | "experience";

export type BackgroundActivity = {
  id: string;
  title: string;
  detail?: string;
  source?: BackgroundActivitySource;
};

type ActivityInput = Omit<BackgroundActivity, "id">;

const entries = new Map<string, BackgroundActivity>();

const listeners = new Set<() => void>();

let snapshot: readonly BackgroundActivity[] = [];

function publish() {
  snapshot = Array.from(entries.values());

  for (const listener of listeners) listener();
}

export function setBackgroundActivity(id: string, activity: ActivityInput | null) {
  if (!activity) {
    if (!entries.has(id)) return;
    entries.delete(id);
    publish();

    return;
  }

  const next: BackgroundActivity = { id, title: activity.title };

  if (activity.detail) next.detail = activity.detail;

  if (activity.source) next.source = activity.source;

  const existing = entries.get(id);

  if (
    existing &&
    existing.title === next.title &&
    existing.detail === next.detail &&
    existing.source === next.source
  ) {
    return;
  }

  entries.set(id, next);
  publish();
}

export function clearBackgroundActivitiesByPrefix(prefix: string) {
  let changed = false;

  for (const key of entries.keys()) {
    if (key.startsWith(prefix)) {
      entries.delete(key);
      changed = true;
    }
  }

  if (changed) publish();
}

export function clearAllBackgroundActivities() {
  if (entries.size === 0) return;
  entries.clear();
  publish();
}

export function getBackgroundActivities(): readonly BackgroundActivity[] {
  return snapshot;
}

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => {
    listeners.delete(listener);
  };
}

export function useBackgroundActivities(): readonly BackgroundActivity[] {
  return useSyncExternalStore(subscribe, getBackgroundActivities, getBackgroundActivities);
}

/** Reports one background activity while active, clearing it when null or on unmount. */
export function useReportBackgroundActivity(id: string, activity: ActivityInput | null) {
  const title = activity?.title;
  const detail = activity?.detail;
  const source = activity?.source;

  useEffect(() => {
    if (!title) {
      setBackgroundActivity(id, null);

      return;
    }

    setBackgroundActivity(id, { title, detail, source });

    return () => setBackgroundActivity(id, null);
  }, [id, title, detail, source]);
}
