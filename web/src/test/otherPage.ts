import { afterAll, afterEach, beforeAll, vi } from "vitest";

import { FakeLocks, settleLocks } from "./fakeLocks";

function setVisibility(state: DocumentVisibilityState) {
  vi.spyOn(document, "visibilityState", "get").mockReturnValue(state);
  document.dispatchEvent(new Event("visibilitychange"));
}

/**
 * Runs the file's tests as one page of the vault beside another: `hide` hides
 * this page while the other is shown, `hideAll` with no other page shown.
 */
export function withOtherPage() {
  const locks = new FakeLocks();
  const other = locks.page();

  beforeAll(() =>
    Object.defineProperty(navigator, "locks", { configurable: true, value: locks.page() }),
  );
  afterAll(() => Reflect.deleteProperty(navigator, "locks"));

  const page = {
    async hideAll() {
      setVisibility("hidden");
      await settleLocks(locks);
    },
    async hide() {
      setVisibility("hidden");

      const taken = other.request(
        "rhizome-event-streams",
        { steal: true },
        () => new Promise(() => {}),
      );

      taken.catch(() => {});
      await settleLocks(locks);
    },
    async show() {
      setVisibility("visible");
      await settleLocks(locks);
    },
    /** The other page closes, crashes or navigates away. */
    async otherLeaves() {
      other.leave();
      await settleLocks(locks);
    },
  };

  afterEach(async () => {
    await page.show();
    vi.restoreAllMocks();
  });

  return page;
}
