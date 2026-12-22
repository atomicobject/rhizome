import { isCallable } from "./parse";
import { joinStreamKeepers } from "./streamKeeper";

const RECONNECT_DELAY_MS = 3_000;

/** `EventSource.CLOSED`; test doubles do not define the static constants. */
export const EVENT_SOURCE_CLOSED = 2;

/** Per open stream: opens or closes it to match whether the page needs it now. */
const settlers = new Set<() => void>();

let joined = false;

let keepsStreams = () => true;

/** The streams, by settler, that went without for a time and have not opened since. */
const catchingUp = new Set<() => void>();

/** The page was left for another address; the browser may keep it, frozen, for the Back button. */
let left = false;

/**
 * Closes the streams this page does not need and reopens those it does. Call
 * it when a stream starts or stops being busy.
 */
export function settleStreams() {
  for (const settle of settlers) settle();
}

/**
 * A browser allows a server six HTTP/1.1 connections across all its tabs, and
 * a stream holds one for as long as it is open: a few tabs in the background
 * would leave none for reading, and every page would hang. So a hidden page
 * gives its streams up while another page keeps some. One page always does,
 * since they also keep the server from idling. Without Web Locks (an old
 * browser, or plain HTTP to another host) every page keeps its streams.
 */
function joinPages() {
  if (joined) return;
  joined = true;

  if (!navigator.locks) return;
  const isShown = () => document.visibilityState !== "hidden";

  const keepers = joinStreamKeepers(
    (name, options, granted) => navigator.locks.request(name, options, granted),
    isShown,
    settleStreams,
  );

  keepsStreams = keepers.keeps;

  if (isShown()) keepers.take();

  document.addEventListener("visibilitychange", () => {
    if (isShown()) keepers.take();
    settleStreams();
  });
  window.addEventListener("pagehide", () => {
    left = true;
    keepers.leave();
    settleStreams();
  });
  window.addEventListener("pageshow", ({ persisted }) => {
    if (!persisted) return;
    left = false;
    keepers.rejoin();

    if (isShown()) keepers.take();
    settleStreams();
  });
}

/**
 * Opens an EventSource that reopens after the browser gives up on it. Browsers
 * retry network errors on their own but close for good on an HTTP error, which
 * is what a proxy answers while the Rhizome server restarts. `setup` wires each
 * new source; `reconnected` is true for every source after the first, and
 * `resumed` for one opened after a hidden page went without, and for a new one
 * opened before the page's other streams are back from that. A hidden page's
 * stream may stay closed until the page is shown, unless `busy` says it is
 * still needed; call `settleStreams` when that changes.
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

    if (resumed) catchingUp.add(settle);
    source.addEventListener?.("open", () => catchingUp.delete(settle));
    source.addEventListener?.("error", () => {
      if (stopped || source !== current || source.readyState !== EVENT_SOURCE_CLOSED) return;
      // ponytail: fixed delay, matching the browser's own retry; back off if a
      // long outage ever makes the polling noticeable.
      timer = setTimeout(() => connect(true), RECONNECT_DELAY_MS);
    });
    setup(source, reconnected, resumed || (!reconnected && catchingUp.size > 0));
  };

  const close = () => {
    clearTimeout(timer);
    catchingUp.delete(settle);
    current?.close();
    current = null;
  };

  const isNeeded = () => !left && (keepsStreams() || busy());

  const settle = () => {
    if (!isNeeded()) close();
    else if (!current) connect(true, true);
  };

  joinPages();
  settlers.add(settle);

  if (isNeeded()) connect(false);

  return () => {
    stopped = true;
    settlers.delete(settle);
    close();
  };
}
