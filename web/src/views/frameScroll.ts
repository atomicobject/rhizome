// Back to a framed view returns to where it was scrolled. Leaving a view's
// tab, or showing Problems or a note in its place, removes its frame, so the
// page Back returns to is a new document at the top. The host remembers each
// view's scroll per workspace URL and, after a browser Back or Forward to that
// URL, scrolls the new frame there once its content is tall enough. A frame is
// same-origin, so the host reads and sets its scroll directly.

/** The most scroll positions kept; the oldest go first. */
const KEPT = 100;

/** How long a restore waits for the content to grow tall enough. */
const RESTORE_MS = 8_000;

const offsets = new Map<string, number>();

const here = () => `${window.location.pathname}${window.location.search}`;

const keyOf = (view: string, url = here()) => `${view}\n${url}`;

// The URL a browser Back or Forward reached; the app's own location changes
// dispatch untrusted popstate events, which are not history traversal.
let traversed: string | null = null;

window.addEventListener("popstate", (event) => {
  traversed = event.isTrusted ? here() : null;
});

function remember(key: string, offset: number) {
  offsets.delete(key);
  offsets.set(key, offset);

  if (offsets.size > KEPT) offsets.delete(offsets.keys().next().value ?? "");
}

/** The offset to restore for `view` here, only right after Back or Forward reached this URL. */
export function restoredOffset(view: string): number | null {
  return traversed === here() ? (offsets.get(keyOf(view)) ?? null) : null;
}

/**
 * Follows a loaded frame's scroll for `view` and, after Back or Forward,
 * restores it. A person's own scroll, key, or pointer ends a pending restore.
 */
export function trackFrameScroll(frame: Window, view: string) {
  let target = restoredOffset(view);
  let observer: ResizeObserver | null = null;
  const started = Date.now();
  const scroller = () => frame.document.scrollingElement ?? frame.document.documentElement;

  const stop = () => {
    target = null;
    observer?.disconnect();
  };

  const settle = () => {
    if (target === null) return;

    if (Date.now() - started > RESTORE_MS) return stop();
    const element = scroller();
    element.scrollTop = target;

    // Reached; until then each growth of the content tries again.
    if (Math.abs(element.scrollTop - target) <= 1) stop();
  };

  // Created in the frame's realm, so it goes with the frame's document.
  // SAFETY: a same-origin frame's window is a full Window global, ResizeObserver included.
  const Observer = (frame as Window & typeof globalThis).ResizeObserver;

  if (target !== null && Observer && frame.document.body) {
    observer = new Observer(settle);
    observer.observe(frame.document.body);
  }

  settle();

  frame.addEventListener(
    "scroll",
    () => {
      // A restore's own scrolling, while the content is still short, is not the reader's.
      if (target === null) remember(keyOf(view), scroller().scrollTop);
    },
    { passive: true },
  );

  for (const type of ["wheel", "keydown", "pointerdown", "touchstart"])
    frame.addEventListener(type, stop, { passive: true });
}
