// @vitest-environment node

import { describe, expect, it, vi } from "vitest";

import { FakeLocks, flushPromises, settleLocks } from "../test/fakeLocks";
import { joinStreamKeepers } from "./streamKeeper";

type Page = ReturnType<typeof openPage>;

/** A repeatable sequence of numbers below `count`. */
function randomFrom(seed: number) {
  let state = seed;

  return (count: number) => {
    state = (state * 48_271) % 2_147_483_647;

    return state % count;
  };
}

function openPage(locks: FakeLocks, opensShown: boolean) {
  const lock = locks.page();
  let shown = opensShown;

  const keeper = joinStreamKeepers(
    lock.request,
    () => shown,
    () => {},
  );

  const show = () => {
    shown = true;
    keeper.take();
  };

  if (shown) show();

  return {
    isShown: () => shown,
    keeps: keeper.keeps,
    show,
    hide: () => {
      shown = false;
    },
    close: lock.leave,
    /** The page goes to another address, and stays frozen for the Back button. */
    navigateAway: async () => {
      keeper.leave();
      shown = false;
      await flushPromises();
      lock.freeze();
    },
    comeBack: () => {
      lock.thaw();
      keeper.rejoin();
      show();
    },
  };
}

describe("joinStreamKeepers", () => {
  it("leaves one hidden page keeping its streams, whatever the pages do in whatever order", async () => {
    for (let seed = 1; seed <= 100; seed++) {
      const random = randomFrom(seed);
      const locks = new FakeLocks();
      const pages: Page[] = [];
      const left: Page[] = [];
      let lastShown: Page | undefined;
      const anyPage = () => pages.at(random(pages.length));

      const open = (shown: boolean) => {
        const page = openPage(locks, shown);
        pages.push(page);

        if (shown) lastShown = page;
      };

      open(true);
      open(random(2) === 0);

      const steps = [
        () => open(true),
        () => open(false),
        // Closing and dying look the same from here.
        () => pages.splice(random(pages.length), 1)[0]?.close(),
        async () => {
          const [page] = pages.splice(random(pages.length), 1);

          if (page) left.push(page);
          await page?.navigateAway();
        },
        () => {
          const page = left.pop();

          if (!page) return;
          page.comeBack();
          pages.push(page);
          lastShown = page;
        },
        () => {
          for (const page of pages) page.hide();
        },
        () => anyPage()?.hide(),
        () => {
          const page = anyPage();

          if (!page) return;
          page.show();
          lastShown = page;
        },
      ];

      for (let step = 0; step < 12; step++) {
        await steps[random(steps.length)]();

        // News of earlier steps may arrive now or after later ones.
        for (let news = random(3); news > 0; news--) {
          locks.deliver(random);
          await Promise.resolve();
          await Promise.resolve();
        }
      }

      await settleLocks(locks);
      const kept = pages.filter((page) => page.keeps());
      const shown = pages.filter((page) => page.isShown());

      expect(kept, `seed ${seed}`).toEqual(expect.arrayContaining(shown));
      expect(kept.length - shown.length, `seed ${seed}`).toBeLessThanOrEqual(1);

      if (pages.length > 0 && shown.length === 0) expect(kept, `seed ${seed}`).toHaveLength(1);

      // The page shown last holds the lock, so no hidden page keeps streams too.
      if (lastShown && shown.includes(lastShown)) expect(kept, `seed ${seed}`).toEqual(shown);
    }
  });

  it("keeps the streams when the browser refuses the lock", async () => {
    const changed = vi.fn();
    const request = () => Promise.reject(new DOMException("No", "SecurityError"));
    const keeper = joinStreamKeepers(request, () => false, changed);
    expect(keeper.keeps()).toBe(false);
    await vi.waitFor(() => expect(changed).toHaveBeenCalled());
    expect(keeper.keeps()).toBe(true);
  });
});
