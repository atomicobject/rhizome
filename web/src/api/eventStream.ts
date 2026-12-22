import { isCallable } from "./parse";

const RECONNECT_DELAY_MS = 3_000;

/** `EventSource.CLOSED`; test doubles do not define the static constants. */
export const EVENT_SOURCE_CLOSED = 2;

/** The part of an open stream that its page's visibility drives. */
type PageStream = { settle: () => void; resume: () => void };

const pageStreams = new Set<PageStream>();

/** How long hidden pages wait for a shown page before one takes over from a page that left. */
const TAKE_OVER_DELAY_MS = 1_000;

/** What this page posts to claim the streams; among several claims the lowest wins. */
const claim = `claim ${Math.random()}`;

let pages: BroadcastChannel | undefined;

/** This page is hidden and leaves the streams to another page. */
let yielded = false;

const pageState = () => (document.visibilityState === "hidden" ? "hidden" : "shown");

const announce = () => pages?.postMessage(pageState());

function takeStreams() {
  yielded = false;

  for (const stream of pageStreams) stream.resume();
}

/** Reopens busy streams, and closes the others if the page yielded. Call it when one starts or stops being busy. */
export function settleStreams() {
  for (const stream of pageStreams) stream.settle();
}

/**
 * A browser allows a server six HTTP/1.1 connections across all its tabs, and
 * a stream holds one for as long as it is open: a few tabs in the background
 * would leave none for reading, and every page would hang. So a hidden page
 * gives its streams up once another page is shown, or opens hidden after it.
 * One page always keeps its streams, which also keep the server from idling:
 * when that page leaves and none is shown, one hidden page takes over.
 */
function joinPages() {
  if (pages || typeof BroadcastChannel === "undefined") return;
  pages = new BroadcastChannel("rhizome-event-streams");
  let takeOver: ReturnType<typeof setTimeout> | undefined;
  let left = false;

  pages.addEventListener("message", ({ data }: MessageEvent<string>) => {
    if (pageState() === "shown") {
      // Answer, so that the page that just hid, opened hidden or claimed the streams releases them.
      if (data !== "shown") announce();

      return;
    }

    if (data === "left") {
      clearTimeout(takeOver);
      takeOver = setTimeout(() => {
        if (pageState() === "shown") return;
        takeStreams();
        pages?.postMessage(claim);
      }, TAKE_OVER_DELAY_MS);
    } else if (data === "hidden" || data === "shown" || data < claim) {
      clearTimeout(takeOver);
      yielded = true;
      settleStreams();
    }
  });

  document.addEventListener("visibilitychange", () => {
    if (pageState() === "shown") {
      left = false;
      takeStreams();
    }

    // A page that navigates away hides after it left; saying so would stop the takeover.
    if (!left) announce();
  });

  window.addEventListener("pagehide", () => {
    left = true;

    if (!yielded && pageStreams.size > 0) pages?.postMessage("left");
  });
}

/**
 * Opens an EventSource that reopens after the browser gives up on it. Browsers
 * retry network errors on their own but close for good on an HTTP error, which
 * is what a proxy answers while the Rhizome server restarts. `setup` wires each
 * new source; `reconnected` is true for every source after the first, and
 * `resumed` for one opened after a hidden page gave the stream up. A hidden
 * page's stream may close until the page is shown again, unless `busy` says it
 * is still needed; call `settleStreams` when that changes.
 */
export function openReconnectingEventSource(
  url: string | (() => string),
  setup: (source: EventSource, reconnected: boolean, resumed: boolean) => void,
  busy: () => boolean = () => false,
): () => void {
  let current: EventSource | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  const connect = (reconnected: boolean, resumed = false) => {
    const source = new EventSource(isCallable(url) ? url() : url);
    current = source;
    source.addEventListener?.("error", () => {
      if (stopped || source !== current || source.readyState !== EVENT_SOURCE_CLOSED) return;
      // ponytail: fixed delay, matching the browser's own retry; back off if a
      // long outage ever makes the polling noticeable.
      timer = setTimeout(() => connect(true), RECONNECT_DELAY_MS);
    });
    setup(source, reconnected, resumed);
  };

  const close = () => {
    clearTimeout(timer);
    current?.close();
    current = null;
  };

  const resume = () => {
    if (!current) connect(true, true);
  };

  const pageStream: PageStream = {
    resume,
    settle: () => {
      if (busy()) resume();
      else if (yielded) close();
    },
  };

  joinPages();
  pageStreams.add(pageStream);
  yielded = false;
  connect(false);
  announce();

  return () => {
    stopped = true;
    pageStreams.delete(pageStream);
    close();
  };
}
