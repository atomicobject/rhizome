import { describe, expect, it, vi } from "vitest";

import { withFakeEventSource } from "../test/fakeEventSource";
import { FakeLocks, settleLocks } from "../test/fakeLocks";
import { withOtherPage } from "../test/otherPage";
import { openReconnectingEventSource, settleStreams } from "./eventStream";

describe("streams across pages", () => {
  const sources = withFakeEventSource();
  const page = withOtherPage();

  it("closes a hidden page's stream while another page has some, and catches up when shown", async () => {
    const setup = vi.fn();
    const stop = openReconnectingEventSource("/events", setup);
    const stream = sources.latest();
    await page.show();

    await page.hideAll();
    expect(stream.closed).toBe(false);

    await page.hide();
    expect(stream.closed).toBe(true);
    expect(sources.instances).toHaveLength(1);

    await page.show();
    expect(sources.instances).toHaveLength(2);
    expect(setup).toHaveBeenLastCalledWith(sources.latest(), true, true);
    stop();
    expect(sources.latest().closed).toBe(true);
  });

  it("tells a stream first opened before the others are back that the page was away", async () => {
    const setup = vi.fn();
    const stops = [openReconnectingEventSource("/events", () => {})];
    await page.hide();
    await page.show();
    const reopened = sources.latest();

    // What it follows was read while the page could not hear of changes to it.
    stops.push(openReconnectingEventSource("/note", setup));
    expect(setup).toHaveBeenLastCalledWith(sources.latest(), false, true);

    reopened.open();
    stops.push(openReconnectingEventSource("/note", setup));
    expect(setup).toHaveBeenLastCalledWith(sources.latest(), false, false);

    for (const stop of stops) stop();
  });

  it("takes over when the page that kept the streams leaves", async () => {
    const stop = openReconnectingEventSource("/events", () => {});
    await page.show();
    await page.hide();
    expect(sources.latest().closed).toBe(true);

    await page.otherLeaves();
    expect(sources.instances).toHaveLength(2);
    expect(sources.latest().closed).toBe(false);
    stop();
  });

  it("closes even a busy stream when left for another address, and reopens it on Back", async () => {
    const setup = vi.fn();
    const stop = openReconnectingEventSource("/events", setup, () => true);
    await page.show();

    window.dispatchEvent(new Event("pagehide"));
    expect(sources.latest().closed).toBe(true);

    window.dispatchEvent(Object.assign(new Event("pageshow"), { persisted: true }));
    expect(setup).toHaveBeenLastCalledWith(sources.latest(), true, true);
    expect(sources.latest().closed).toBe(false);
    stop();
  });

  it("keeps a hidden page's busy stream, and reopens one that turns busy", async () => {
    let busy = true;

    const stop = openReconnectingEventSource(
      "/events",
      () => {},
      () => busy,
    );

    const idle = openReconnectingEventSource("/other", () => {});
    const [busyStream, idleStream] = sources.instances;

    await page.hide();
    expect(idleStream.closed).toBe(true);
    expect(busyStream.closed).toBe(false);

    busy = false;
    settleStreams();
    expect(busyStream.closed).toBe(true);

    busy = true;
    settleStreams();
    expect(sources.latest()).toMatchObject({ url: "/events", closed: false });
    stop();
    idle();
  });
});

describe("pages hidden at the same moment", () => {
  const sources = withFakeEventSource();

  it("leaves exactly one with its stream", async () => {
    const locks = new FakeLocks();
    const stops: (() => void)[] = [];

    for (const url of ["/first", "/second"]) {
      Object.defineProperty(navigator, "locks", { configurable: true, value: locks.page() });
      vi.resetModules();
      const page = await import("./eventStream");
      stops.push(page.openReconnectingEventSource(url, () => {}));
    }

    await settleLocks(locks);
    // One event hides both, as minimizing two windows together does.
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    document.dispatchEvent(new Event("visibilitychange"));
    await settleLocks(locks);

    expect(sources.instances.filter((source) => !source.closed)).toHaveLength(1);
    visibility.mockRestore();
    Reflect.deleteProperty(navigator, "locks");

    for (const stop of stops) stop();
  });
});
