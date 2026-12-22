import { isCallable } from "./parse";

const RECONNECT_DELAY_MS = 3_000;

/** `EventSource.CLOSED`; test doubles do not define the static constants. */
const CLOSED = 2;

/** The part of an open stream that its page's visibility drives. */
type PageStream = { release: () => void; resume: () => void };

const pageStreams = new Set<PageStream>();

let pages: BroadcastChannel | undefined;

const pageState = () => (document.visibilityState === "hidden" ? "hidden" : "shown");

const announce = () => pages?.postMessage(pageState());

/**
 * A browser allows a server six HTTP/1.1 connections across all its tabs, and
 * a stream holds one for as long as it is open: a few tabs in the background
 * would leave none for reading, and every page would hang. So a hidden page
 * gives its streams up once another page is shown, or opens hidden after it.
 * One page always keeps its streams, which also keep the server from idling.
 */
function joinPages() {
  if (pages || typeof BroadcastChannel === "undefined") return;
  pages = new BroadcastChannel("rhizome-event-streams");

  pages.addEventListener("message", ({ data }: MessageEvent) => {
    if (pageState() === "hidden") for (const stream of pageStreams) stream.release();
    // A shown page answers, so that the page that just hid or opened hidden releases too.
    else if (data === "hidden") announce();
  });

  document.addEventListener("visibilitychange", () => {
    announce();

    if (pageState() === "shown") for (const stream of pageStreams) stream.resume();
  });
}

/**
 * Opens an EventSource that reopens after the browser gives up on it. Browsers
 * retry network errors on their own but close for good on an HTTP error, which
 * is what a proxy answers while the Rhizome server restarts. `setup` wires each
 * new source; `reconnected` is true for every source after the first. A hidden
 * page's stream may close until the page is shown again, unless `busy` says it
 * is still needed.
 */
export function openReconnectingEventSource(
  url: string | (() => string),
  setup: (source: EventSource, reconnected: boolean) => void,
  busy: () => boolean = () => false,
): () => void {
  let current: EventSource | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  const connect = (reconnected: boolean) => {
    const source = new EventSource(isCallable(url) ? url() : url);
    current = source;
    source.addEventListener?.("error", () => {
      if (stopped || source !== current || source.readyState !== CLOSED) return;
      // ponytail: fixed delay, matching the browser's own retry; back off if a
      // long outage ever makes the polling noticeable.
      timer = setTimeout(() => connect(true), RECONNECT_DELAY_MS);
    });
    setup(source, reconnected);
  };

  const close = () => {
    clearTimeout(timer);
    current?.close();
    current = null;
  };

  const pageStream: PageStream = {
    release: () => {
      if (!busy()) close();
    },
    resume: () => {
      if (!current) connect(true);
    },
  };

  joinPages();
  pageStreams.add(pageStream);
  connect(false);
  announce();

  return () => {
    stopped = true;
    pageStreams.delete(pageStream);
    close();
  };
}
