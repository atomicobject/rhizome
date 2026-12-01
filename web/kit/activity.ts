// Background activity reporting for custom views and experiences.
// Reports non-blocking in-progress work into Rhizome's top-bar activity
// indicator without shifting page layout.
import { useEffect } from "react";

import { ACTIVITY_MESSAGE, type ViewActivity } from "../src/lib/customViewMessages";
import { embedded } from "./editSession";
import { activePageBinding, pageStamp, usePageBinding } from "./pageBinding";

export type { ViewActivity };

/**
 * Report (or clear, with `null`) a background activity to the Rhizome host.
 * No-op when the view runs standalone outside the workspace shell.
 */
export function reportActivity(id: string, activity: ViewActivity | null): void {
  if (!embedded || !id.trim()) return;

  window.parent.postMessage(
    { type: ACTIVITY_MESSAGE, id, activity, ...pageStamp(activePageBinding()) },
    window.location.origin,
  );
}

/**
 * Report a background activity while a component is mounted and `activity` is
 * non-null; clears it automatically when `activity` becomes `null` or on unmount.
 */
export function useBackgroundActivity(id: string, activity: ViewActivity | null): void {
  const page = usePageBinding();
  const title = activity?.title;
  const detail = activity?.detail;

  useEffect(() => {
    if (!embedded || !id.trim()) return;

    const post = (next: ViewActivity | null) => {
      window.parent.postMessage(
        { type: ACTIVITY_MESSAGE, id, activity: next, ...pageStamp(page) },
        window.location.origin,
      );
    };

    if (!title) {
      post(null);

      return;
    }

    post(detail ? { title, detail } : { title });

    return () => post(null);
  }, [id, title, detail, page]);
}
