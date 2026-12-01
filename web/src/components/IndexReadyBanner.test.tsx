import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import type { StatusResponse } from "../api/types";
import { withFakeEventSource } from "../test/fakeEventSource";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { clearAllBackgroundActivities, getBackgroundActivities } from "./backgroundActivity";
import { IndexReadyBanner } from "./IndexReadyBanner";

function makeStatus(state: StatusResponse["indexState"]): StatusResponse {
  return {
    generation: "e.1.s.v.g.c",
    vaultName: "test",
    vaultPath: "/tmp/test",
    embeddings: false,
    codeIndex: false,
    validation: {
      status: "never_ran",
      health: "never_checked",
      generation: 0,
      publishedGeneration: 0,
    },
    updatedAt: new Date().toISOString(),
    ready: true,
    indexState: state,
  };
}

describe("IndexReadyBanner", () => {
  const http = withFakeFetch();
  const sources = withFakeEventSource();
  let statusCalls = 0;

  beforeEach(() => {
    statusCalls = 0;
    clearAllBackgroundActivities();
  });

  afterEach(() => {
    clearAllBackgroundActivities();
  });

  function statusReplies(...states: StatusResponse["indexState"][]) {
    http.on("GET", "/api/v1/status", () => {
      const next = (states.length > 1 ? states.shift() : states[0]) ?? "ready";
      statusCalls += 1;

      return jsonReply(makeStatus(next));
    });
  }

  it("renders nothing while status has not resolved", () => {
    const pending = deferredReply<StatusResponse>();
    http.on("GET", "/api/v1/status", () => pending.promise);

    const { container } = render(<IndexReadyBanner />);
    expect(container.firstChild).toBeNull();

    pending.resolve(makeStatus("ready"));
  });

  it("hides when the initial status is already ready", async () => {
    statusReplies("ready");

    render(<IndexReadyBanner />);

    await waitFor(() => expect(statusCalls).toBe(1));
    expect(screen.queryByTestId("index-ready-banner")).toBeNull();
  });

  it("reports activity during initialization without rendering a banner and clears on index.changed -> ready", async () => {
    statusReplies("initializing", "ready");

    render(<IndexReadyBanner />);

    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(1));
    expect(getBackgroundActivities()[0]).toMatchObject({
      id: "index",
      title: "Indexing",
      detail: expect.stringContaining("Preparing index…"),
    });
    expect(screen.queryByTestId("index-ready-banner")).toBeNull();

    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const source = sources.latest();
    expect(source.url).toBe("/api/v1/events");

    await act(async () => {
      source.emit("", "index.changed");
    });

    await waitFor(() => {
      expect(getBackgroundActivities()).toHaveLength(0);
    });
    expect(statusCalls).toBe(2);
  });

  it("ignores a stale initializing reply that arrives after a newer ready one", async () => {
    const first = deferredReply<StatusResponse>();
    const second = deferredReply<StatusResponse>();

    const replies = [
      Promise.resolve(jsonReply(makeStatus("initializing"))),
      first.promise,
      second.promise,
    ];

    http.on("GET", "/api/v1/status", () => replies.shift() ?? jsonReply(makeStatus("ready")));

    render(<IndexReadyBanner />);
    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(1));
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const source = sources.latest();

    await act(async () => {
      source.emit("", "index.changed");
      source.emit("", "index.changed");
    });
    await act(async () => second.resolve(makeStatus("ready")));
    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(0));

    await act(async () => first.resolve(makeStatus("initializing")));
    expect(getBackgroundActivities()).toHaveLength(0);
    expect(sources.instances).toHaveLength(1);
  });

  it("applies an earlier ready reply when the newer refresh fails", async () => {
    const first = deferredReply<StatusResponse>();
    const second = deferredReply<StatusResponse>();

    const replies = [
      Promise.resolve(jsonReply(makeStatus("initializing"))),
      first.promise,
      second.promise,
    ];

    http.on("GET", "/api/v1/status", () => replies.shift() ?? jsonReply(makeStatus("ready")));

    render(<IndexReadyBanner />);
    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(1));
    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const source = sources.latest();

    await act(async () => {
      source.emit("", "index.changed");
      source.emit("", "index.changed");
    });
    await act(async () => second.reject(new Error("status unavailable")));
    await act(async () => first.resolve(makeStatus("ready")));
    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(0));
  });

  it("shows a startup index failure banner instead of endless preparation", async () => {
    http.on("GET", "/api/v1/status", () =>
      jsonReply({
        ...makeStatus("initializing"),
        indexError: "database newer than this rhizome build",
      }),
    );

    render(<IndexReadyBanner />);

    const banner = await screen.findByRole("alert");
    expect(banner.textContent).toContain("Index unavailable");
    expect(banner.textContent).toContain("database newer than this rhizome build");
    expect(getBackgroundActivities()).toHaveLength(0);
  });

  it("closes the EventSource and clears activity when the component unmounts", async () => {
    statusReplies("initializing");

    const { unmount } = render(<IndexReadyBanner />);
    await waitFor(() => expect(getBackgroundActivities()).toHaveLength(1));

    await waitFor(() => expect(sources.instances).toHaveLength(1));
    const source = sources.latest();

    unmount();
    expect(source.closed).toBe(true);
    expect(getBackgroundActivities()).toHaveLength(0);
  });
});
