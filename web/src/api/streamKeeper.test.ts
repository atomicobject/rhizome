// @vitest-environment node

import { describe, expect, it, vi } from "vitest";

import { FakeLocks, settleLocks } from "../test/fakeLocks";
import { joinStreamKeepers } from "./streamKeeper";

type Page = { shown: boolean; keeps: () => boolean; take: () => void; leave: () => void };

/** A repeatable sequence of numbers below `count`. */
function randomFrom(seed: number) {
  let state = seed;

  return (count: number) => {
    state = (state * 48_271) % 2_147_483_647;

    return state % count;
  };
}

function openPage(locks: FakeLocks, shown: boolean): Page {
  const lock = locks.page();

  const page: Page = { shown, keeps: () => true, take: () => {}, leave: lock.leave };

  const keeper = joinStreamKeepers(
    lock.request,
    () => page.shown,
    () => {},
  );

  Object.assign(page, keeper);

  if (shown) page.take();

  return page;
}

describe("joinStreamKeepers", () => {
  it("leaves one hidden page keeping its streams, whatever the pages do in whatever order", async () => {
    for (let seed = 1; seed <= 400; seed++) {
      const random = randomFrom(seed);
      const locks = new FakeLocks();
      const pages = [openPage(locks, true), openPage(locks, random(2) === 0)];
      let lastShown = pages.findLast((page) => page.shown);

      const open = (shown: boolean) => {
        const page = openPage(locks, shown);
        pages.push(page);

        if (shown) lastShown = page;
      };

      const steps = [
        () => open(true),
        () => open(false),
        // Closing, navigating away and dying look the same from here.
        () => pages.splice(random(pages.length), 1)[0]?.leave(),
        () => pages.splice(random(pages.length), 1)[0]?.leave(),
        () => {
          for (const page of pages) page.shown = false;
        },
        () => {
          const page = pages.at(random(pages.length));

          if (page) page.shown = false;
        },
        () => {
          const page = pages.at(random(pages.length));

          if (!page) return;
          page.shown = true;
          page.take();
          lastShown = page;
        },
      ];

      for (let step = 0; step < 12; step++) {
        steps[random(steps.length)]();

        // News of earlier steps may arrive now or after later ones.
        for (let news = random(3); news > 0; news--) {
          locks.deliver(random);
          await Promise.resolve();
          await Promise.resolve();
        }
      }

      await settleLocks(locks);
      const kept = pages.filter((page) => page.keeps());
      const shown = pages.filter((page) => page.shown);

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
