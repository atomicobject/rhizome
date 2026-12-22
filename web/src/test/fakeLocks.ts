import type { RequestLock } from "../api/streamKeeper";

type Request = { page: number; grant: () => void; reject: (error: Error) => void };

type Delivery = { page: number; run: () => void };

/**
 * One Web Lock shared by several pages. What the browser would tell a page
 * waits in `deliveries` until `deliver` runs it, so a test picks the order;
 * each page still hears its own news in order.
 */
export class FakeLocks {
  private holder: Request | undefined;
  private line: Request[] = [];
  private deliveries: Delivery[] = [];
  private frozen = new Set<number>();
  private pages = 0;

  /** `navigator.locks` as one page sees it. */
  page() {
    const page = this.pages++;

    const request: RequestLock = (_name, options, granted) =>
      new Promise((resolve, reject) => {
        options.signal?.throwIfAborted();

        const wanted: Request = {
          page,
          grant: () =>
            void granted().then(() => {
              resolve();
              this.release(wanted);
            }),
          reject,
        };

        options.signal?.addEventListener("abort", () => {
          if (!this.line.includes(wanted)) return;
          this.line = this.line.filter((request) => request !== wanted);
          reject(new DOMException("Left the line", "AbortError"));
        });

        if (options.steal) {
          this.robHolder();
          this.grant(wanted);
        } else {
          this.line.push(wanted);
          this.next();
        }
      });

    return {
      request,
      leave: () => this.leave(page),
      /**
       * Kept for the Back button: its code stops, but its locks stay. It still
       * hears what the browser had told it by then.
       */
      freeze: () => {
        const news = this.deliveries.filter((delivery) => delivery.page === page);
        this.deliveries = this.deliveries.filter((delivery) => delivery.page !== page);

        for (const delivery of news) delivery.run();
        this.frozen.add(page);
      },
      thaw: () => void this.frozen.delete(page),
    };
  }

  /** Tells one page its oldest news; `pick` chooses among the pages that have some. */
  deliver(pick: (count: number) => number = () => 0): boolean {
    const pages = new Set(this.deliveries.map(({ page }) => page));
    const waiting = [...pages].filter((page) => !this.frozen.has(page));

    if (waiting.length === 0) return false;
    const page = waiting[pick(waiting.length)];
    const at = this.deliveries.findIndex((delivery) => delivery.page === page);
    const [delivery] = this.deliveries.splice(at, 1);
    delivery.run();

    return true;
  }

  /** The page is gone: it hears nothing more, and its lock is released. */
  private leave(page: number) {
    this.deliveries = this.deliveries.filter((delivery) => delivery.page !== page);
    this.line = this.line.filter((request) => request.page !== page);

    if (this.holder?.page === page) this.holder = undefined;
    this.next();
  }

  private release(request: Request) {
    if (this.holder !== request) return;
    this.holder = undefined;
    this.next();
  }

  private robHolder() {
    const robbed = this.holder;

    if (!robbed) return;
    this.deliveries.push({
      page: robbed.page,
      run: () => robbed.reject(new DOMException("The lock was stolen", "AbortError")),
    });
  }

  private next() {
    if (this.holder) return;
    const [first, ...rest] = this.line;

    if (!first) return;
    this.line = rest;
    this.grant(first);
  }

  private grant(request: Request) {
    this.holder = request;
    this.deliveries.push({ page: request.page, run: request.grant });
  }
}

/** Lets promise callbacks run between two deliveries. */
export const flushPromises = () => new Promise<void>((resolve) => setTimeout(resolve, 0));

/** Delivers everything the browser still has to say. */
export async function settleLocks(locks: FakeLocks) {
  do await flushPromises();
  while (locks.deliver());
}
