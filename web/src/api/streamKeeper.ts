const LOCK_NAME = "rhizome-event-streams";

/** `navigator.locks.request`; the lock is held until `granted`'s promise settles. */
export type RequestLock = (
  name: string,
  options: LockOptions,
  granted: () => Promise<void>,
) => Promise<void>;

/**
 * Decides which pages keep their event streams: every shown page, and one page
 * when all are hidden. That one holds a Web Lock. A page takes the lock from
 * its holder when shown, so the holder is the page shown last, and every page
 * also waits in line for it. The browser releases the lock of a page that
 * closes or dies, so the next in line takes over. A page left for another
 * address may live on, frozen, for the Back button, so it has to `leave`.
 */
export function joinStreamKeepers(
  request: RequestLock,
  isShown: () => boolean,
  changed: () => void,
) {
  let held = 0;
  let refused = false;
  let stay = new AbortController();

  /** Holds the lock until another page takes it: true then, false if this page left or was refused. */
  const hold = async (options: LockOptions, { signal }: AbortController) => {
    let granted = false;
    let release = () => {};

    try {
      await request(LOCK_NAME, options, () => {
        granted = true;
        held += 1;
        changed();

        return new Promise((resolve) => {
          release = resolve;

          if (signal.aborted) release();
          signal.addEventListener("abort", release);
        });
      });
    } catch {
      if (!granted && !signal.aborted) refused = true;
    }

    signal.removeEventListener("abort", release);

    if (granted) held -= 1;
    changed();

    return granted && !signal.aborted;
  };

  const waitInLine = async () => {
    const here = stay;

    while (await hold({ signal: here.signal }, here));
  };

  void waitInLine();

  return {
    /** A page the browser refuses the lock keeps its streams, as if alone. */
    keeps: () => refused || isShown() || held > 0,
    /**
     * Call when the page is shown, also when it opens shown. Takes the lock even
     * if it seems held: news that another page took it may still be on its way.
     */
    take: () => void hold({ steal: true }, stay),
    leave: () => stay.abort(),
    /** Call when the browser brings back a page that left. */
    rejoin: () => {
      stay = new AbortController();
      void waitInLine();
    },
  };
}
