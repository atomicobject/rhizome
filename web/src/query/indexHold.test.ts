import { InfiniteQueryObserver, QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "../api/client";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { HOLD_POLL_MS, holdIndexQueries, holdIndexRead, observeIndexEvent } from "./indexHold";
import { getIndexProgress, resetIndexProgress, type IndexProgress } from "./indexProgress";
import { STREAM_RECONNECTED_EVENT } from "./vaultEvents";

const http = withFakeFetch();

const refused = (code = "INDEX_INITIALIZING") =>
  new ApiError("not now", { status: 503, url: "/read", code });

const progress = (revision: number, over: Partial<IndexProgress> = {}): IndexProgress => ({
  revision,
  state: "running",
  step: "records",
  label: "Updating records",
  ...over,
});

const sendProgress = (record: IndexProgress) =>
  observeIndexEvent({ event: "index.progress", data: JSON.stringify({ data: record }) });

const settle = () => vi.advanceTimersByTimeAsync(0);

const reportStatus = (indexProgress?: IndexProgress) =>
  http.on("GET", "/api/v1/status", () => jsonReply({ indexProgress }));

beforeEach(() => {
  vi.useFakeTimers();
  reportStatus();
});

afterEach(() => {
  resetIndexProgress();
  vi.useRealTimers();
});

function heldRead(answer: () => Promise<string>) {
  const read = vi.fn(answer).mockRejectedValueOnce(refused());
  const client = holdIndexQueries(new QueryClient({ defaultOptions: { queries: { retry: 1 } } }));
  const observer = new QueryObserver(client, { queryKey: ["read"], queryFn: read });
  const stop = observer.subscribe(() => undefined);

  return { client, observer, read, stop };
}

describe("a query the index cannot answer yet", () => {
  it("waits through several refusals and reads again on each published index", async () => {
    const { observer, read, stop } = heldRead(async () => "answer");
    read.mockRejectedValueOnce(refused()).mockRejectedValueOnce(refused());

    for (const event of ["index.invalidated", "schema.invalidated", "index.changed"]) {
      await settle();
      expect(observer.getCurrentResult()).toMatchObject({ status: "pending", error: null });
      observeIndexEvent({ event });
    }

    await settle();
    expect(observer.getCurrentResult().data).toBe("answer");
    expect(read).toHaveBeenCalledTimes(4);
    stop();
  });

  it("reads again by itself when no event arrives", async () => {
    const { observer, read, stop } = heldRead(async () => "answer");
    await vi.advanceTimersByTimeAsync(HOLD_POLL_MS - 1);
    expect(read).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(observer.getCurrentResult().data).toBe("answer");
    stop();
  });

  it("reads again when the run moves to another step or ends, not on every count", async () => {
    const { read, stop } = heldRead(async () => {
      throw refused();
    });

    await settle();
    sendProgress(progress(1, { done: 1 }));
    await settle();
    expect(read).toHaveBeenCalledTimes(2);

    for (let done = 2; done < 50; done += 1) sendProgress(progress(done, { done }));
    await settle();
    expect(read).toHaveBeenCalledTimes(2);

    sendProgress(progress(50, { step: "code" }));
    await settle();
    expect(read).toHaveBeenCalledTimes(3);
    sendProgress({ revision: 51, state: "idle" });
    await settle();
    expect(read).toHaveBeenCalledTimes(4);
    stop();
  });

  it("does not miss an index published while the refusal was on its way", async () => {
    let refuse = () => {};

    const read = vi.fn().mockResolvedValue("answer");
    read.mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          refuse = () => reject(refused());
        }),
    );
    const answer = holdIndexRead(read, "read", () => undefined);
    observeIndexEvent({ event: "index.changed" });
    refuse();
    await settle();
    await expect(answer).resolves.toBe("answer");
  });

  it("stops when its last observer leaves", async () => {
    const { client, read, stop } = heldRead(async () => "answer");
    await settle();
    stop();
    await settle();
    observeIndexEvent({ event: "index.changed" });
    await vi.advanceTimersByTimeAsync(3 * HOLD_POLL_MS);
    expect(read).toHaveBeenCalledTimes(1);
    expect(client.getQueryState(["read"])?.fetchStatus).toBe("idle");
  });

  it("stops when its last observer left before the refusal arrived", async () => {
    let refuse = () => {};

    const read = vi.fn(
      () =>
        new Promise((_, reject) => {
          refuse = () => reject(refused());
        }),
    );

    const client = holdIndexQueries(new QueryClient());
    const observer = new QueryObserver(client, { queryKey: ["read"], queryFn: read });
    const stop = observer.subscribe(() => undefined);
    await settle();
    stop();
    refuse();
    await settle();
    observeIndexEvent({ event: "index.changed" });
    await vi.advanceTimersByTimeAsync(3 * HOLD_POLL_MS);
    expect(read).toHaveBeenCalledTimes(1);
    expect(client.getQueryState(["read"])?.fetchStatus).toBe("idle");
  });

  it("holds an infinite query's pages too", async () => {
    const client = holdIndexQueries(new QueryClient());
    const read = vi.fn().mockRejectedValueOnce(refused()).mockResolvedValue("page");

    const observer = new InfiniteQueryObserver(client, {
      queryKey: ["pages"],
      queryFn: read,
      initialPageParam: 0,
      getNextPageParam: () => undefined,
    });

    const stop = observer.subscribe(() => undefined);
    await settle();
    observeIndexEvent({ event: "index.changed" });
    await settle();
    expect(observer.getCurrentResult().data?.pages).toEqual(["page"]);
    stop();
  });

  it("fails on any other refusal, after the retry it always had", async () => {
    const client = holdIndexQueries(
      new QueryClient({ defaultOptions: { queries: { retry: 1, retryDelay: 0 } } }),
    );

    const read = vi.fn().mockRejectedValue(refused("UPSTREAM_DOWN"));
    const failure = client.fetchQuery({ queryKey: ["read"], queryFn: read }).catch(String);
    await settle();
    await settle();
    expect(await failure).toContain("not now");
    expect(read).toHaveBeenCalledTimes(2);
  });
});

it("rejects a held read with the reason it was aborted for", async () => {
  const controller = new AbortController();

  const read = holdIndexRead(
    () => Promise.reject(refused()),
    "note",
    () => controller.signal,
  ).catch(String);

  await settle();
  controller.abort(new Error("another note opened"));
  expect(await read).toContain("another note opened");
  expect(vi.getTimerCount()).toBe(0);
});

describe("the progress record", () => {
  it("keeps the latest record, whichever way it arrives", async () => {
    sendProgress(progress(9, { done: 9 }));
    sendProgress(progress(8, { done: 8 }));
    expect(getIndexProgress()?.done).toBe(9);

    reportStatus(progress(12, { done: 12 }));
    const { stop } = heldRead(async () => "answer");
    await settle();
    expect(getIndexProgress()?.done).toBe(12);
    stop();
  });

  it("starts over after the stream reconnects, since a new server may be answering", () => {
    sendProgress(progress(100));
    observeIndexEvent({ event: STREAM_RECONNECTED_EVENT });
    expect(getIndexProgress()).toBeNull();
    sendProgress(progress(3));
    expect(getIndexProgress()?.revision).toBe(3);
  });

  it("ignores a progress event it cannot read", () => {
    for (const data of [undefined, "", "not json", '{"data":"text"}'])
      expect(observeIndexEvent({ event: "index.progress", data })).toBe(true);
    expect(getIndexProgress()).toBeNull();
  });
});
