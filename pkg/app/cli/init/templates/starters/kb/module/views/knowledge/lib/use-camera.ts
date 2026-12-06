// Tiny React binding for the framework-free camera controller in ./camera.ts.
import { useEffect, useRef, type RefObject } from "react";
import { attachCamera, type CameraHandlers } from "./camera.ts";

export type { CameraHandlers, CameraSource } from "./camera.ts";

/**
 * Attach the shared canvas camera controller to `ref` while `enabled` is true.
 * Callers may pass inline handler objects; live callbacks are read through a ref.
 */
export function useCamera(
  ref: RefObject<HTMLElement | null>,
  handlers: CameraHandlers,
  enabled = true,
): void {
  const live = useRef(handlers);
  live.current = handlers;

  useEffect(() => {
    const el = ref.current;

    if (!el || !enabled) return;

    return attachCamera(el, {
      zoomAt: (x, y, factor, source) => live.current.zoomAt(x, y, factor, source),
      panBy: (dx, dy, source) => live.current.panBy(dx, dy, source),
      fit: () => live.current.fit(),
      stepOut: () => (live.current.stepOut ? live.current.stepOut() : false),
      click: (event) => live.current.click?.(event),
    });
  }, [ref, enabled]);
}
