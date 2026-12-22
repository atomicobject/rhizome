import { afterEach, describe, expect, it, vi } from "vitest";

import { withFakeEventSource } from "../test/fakeEventSource";
import { openReconnectingEventSource, settleStreams } from "./eventStream";

describe("streams across pages", () => {
  const sources = withFakeEventSource();
  const otherPage = new BroadcastChannel("rhizome-event-streams");
  const heard: unknown[] = [];
  otherPage.addEventListener("message", ({ data }) => heard.push(data));

  function show(state: DocumentVisibilityState) {
    vi.spyOn(document, "visibilityState", "get").mockReturnValue(state);
    document.dispatchEvent(new Event("visibilitychange"));
  }

  afterEach(() => {
    vi.restoreAllMocks();
    heard.length = 0;
  });

  it("closes a hidden page's stream for another page, and catches up when shown", async () => {
    const setup = vi.fn();
    const stop = openReconnectingEventSource("/events", setup);
    const stream = sources.latest();

    show("hidden");
    // Alone, it keeps its stream, which keeps the server from idling.
    await vi.waitFor(() => expect(heard).toContain("hidden"));
    expect(stream.closed).toBe(false);

    otherPage.postMessage("shown");
    await vi.waitFor(() => expect(stream.closed).toBe(true));
    expect(sources.instances).toHaveLength(1);

    show("visible");
    expect(sources.instances).toHaveLength(2);
    expect(setup).toHaveBeenLastCalledWith(sources.latest(), true, true);
    stop();
    expect(sources.latest().closed).toBe(true);
  });

  it("keeps a hidden page's busy stream", async () => {
    let busy = true;

    const stop = openReconnectingEventSource(
      "/events",
      () => {},
      () => busy,
    );

    const idle = openReconnectingEventSource("/other", () => {});
    const [busyStream, idleStream] = sources.instances;

    show("hidden");
    otherPage.postMessage("shown");
    await vi.waitFor(() => expect(idleStream.closed).toBe(true));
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

  it("takes over when the page holding the streams leaves, unless a lower claim wins", async () => {
    const setup = vi.fn();
    const stop = openReconnectingEventSource("/events", setup);
    show("hidden");
    otherPage.postMessage("hidden");
    await vi.waitFor(() => expect(sources.latest().closed).toBe(true));

    otherPage.postMessage("left");
    await vi.waitFor(() => expect(sources.instances).toHaveLength(2), 3_000);
    expect(setup).toHaveBeenLastCalledWith(sources.latest(), true, true);
    await vi.waitFor(() => expect(heard.at(-1)).toMatch(/^claim/));

    otherPage.postMessage("claim 1");
    otherPage.postMessage("left");
    otherPage.postMessage("claim ");
    await vi.waitFor(() => expect(sources.latest().closed).toBe(true));
    await new Promise((resolve) => setTimeout(resolve, 1_100));
    expect(sources.instances).toHaveLength(2);
    stop();
  });

  it("says when the page holding the streams leaves", async () => {
    const stop = openReconnectingEventSource("/events", () => {});
    await vi.waitFor(() => expect(heard).toEqual(["shown"]));
    window.dispatchEvent(new Event("pagehide"));
    // A page that navigates away hides after `pagehide`, and must not say so.
    show("hidden");
    otherPage.postMessage("shown");
    await vi.waitFor(() => expect(sources.latest().closed).toBe(true));
    expect(heard).toEqual(["shown", "left"]);

    show("visible");
    show("hidden");
    otherPage.postMessage("shown");
    await vi.waitFor(() => expect(sources.latest().closed).toBe(true));
    heard.length = 0;
    // It holds none now, so nobody needs to take over.
    window.dispatchEvent(new Event("pagehide"));
    show("visible");
    await vi.waitFor(() => expect(heard).toEqual(["shown"]));
    stop();
  });

  it("keeps a shown page's stream, and tells a hidden page to close its own", async () => {
    const stop = openReconnectingEventSource("/events", () => {});
    await vi.waitFor(() => expect(heard).toEqual(["shown"]));

    otherPage.postMessage("hidden");
    await vi.waitFor(() => expect(heard).toEqual(["shown", "shown"]));
    expect(sources.latest().closed).toBe(false);
    stop();
  });
});
