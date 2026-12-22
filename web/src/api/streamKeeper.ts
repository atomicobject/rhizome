const LOCK_NAME = "rhizome-event-streams";

/** `navigator.locks.request`; the lock is held until `granted`'s promise settles. */
export type RequestLock = (
  name: string,
  options: LockOptions,
  granted: () => Promise<never>,
) => Promise<never>;

/**
 * Decides which pages keep their event streams: every shown page, and one page
 * when all are hidden. That one holds a Web Lock. A page takes the lock from
 * its holder when shown, so the holder is the page shown last, and every page
 * also waits in line for it. The browser releases the lock of a page that
 * closes, navigates away or dies, so the next in line takes over.
 */
export function joinStreamKeepers(
  request: RequestLock,
  isShown: () => boolean,
  changed: () => void,
) {
  let held = 0;
  let refused = false;

  /** Holds the lock until another page takes it. False if it was never granted. */
  const hold = async (options: LockOptions) => {
    let granted = false;

    try {
      await request(LOCK_NAME, options, () => {
        granted = true;
        held += 1;
        changed();

        return new Promise(() => {});
      });
    } catch {
      if (granted) held -= 1;
      else refused = true;
      changed();
    }

    return granted;
  };

  const waitInLine = async () => {
    while (await hold({}));
  };

  void waitInLine();

  return {
    /** A page the browser refuses the lock keeps its streams, as if alone. */
    keeps: () => refused || isShown() || held > 0,
    /**
     * Call when the page is shown, also when it opens shown. Takes the lock even
     * if it seems held: news that another page took it may still be on its way.
     */
    take: () => void hold({ steal: true }),
  };
}
