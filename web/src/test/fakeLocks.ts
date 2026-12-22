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
  private pages = 0;

  /** `navigator.locks` as one page sees it. */
  page() {
    const page = this.pages++;

    const request: RequestLock = (_name, options, granted) =>
      new Promise((_resolve, reject) => {
        const wanted = { page, grant: () => void granted(), reject };

        if (options.steal) {
          this.robHolder();
          this.grant(wanted);
        } else {
          this.line.push(wanted);
          this.next();
        }
      });

    return { request, leave: () => this.leave(page) };
  }

  /** Tells one page its oldest news; `pick` chooses among the pages that have some. */
  deliver(pick: (count: number) => number = () => 0): boolean {
    const waiting = [...new Set(this.deliveries.map(({ page }) => page))];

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
