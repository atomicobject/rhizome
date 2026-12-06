import { QueryClient, QueryClientProvider, type QueryKey } from "@tanstack/react-query";
import { act, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { queryKeys } from "../api/queryKeys";
import { withFakeEventSource } from "../test/fakeEventSource";

import { VaultInvalidationBridge } from "./VaultInvalidationBridge";

// Replays bug paths a TLA+ model of this bridge found, one model step per act().
// Each `it.fails` reproduces a bug: flip it to `it` with the fix.
describe("VaultInvalidationBridge model bug paths", () => {
  const sources = withFakeEventSource();

  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  const globalGraphKey = queryKeys.graph.global({ notesOnly: true });

  function mount() {
    const client = new QueryClient();
    client.setQueryData(queryKeys.ontology.summary(), { types: [] });
    client.setQueryData(globalGraphKey, { nodes: [], edges: [] });
    client.setQueryData(queryKeys.validation(), { status: "ok" });
    const invalidate = vi.spyOn(client, "invalidateQueries");
    render(
      <QueryClientProvider client={client}>
        <VaultInvalidationBridge />
      </QueryClientProvider>,
    );

    const graphCalls = () =>
      invalidate.mock.calls.filter(([filters]) => filters?.queryKey?.[1] === "graph").length;

    return {
      source: sources.latest(),
      isInvalidated: (key: QueryKey) => client.getQueryState(key)?.isInvalidated === true,
      graphCalls,
      otherCalls: () => invalidate.mock.calls.length - graphCalls(),
    };
  }

  // OutageEndsInFullRefresh, IndexChangeReachesQueries: the bridge counts the
  // first "open" as page load even when an outage came first.
  it.fails("refreshes everything when the first open follows a dropped first attempt", () => {
    const { source, isInvalidated } = mount();

    act(() => source.error()); // the connection drops; the browser retries this source
    // the server changes the index; nobody is subscribed, so the event is lost
    act(() => source.open()); // the stream opens

    expect(isInvalidated(queryKeys.ontology.summary())).toBe(true);
    expect(isInvalidated(globalGraphKey)).toBe(true);
    expect(isInvalidated(queryKeys.validation())).toBe(true);
  });

  it.fails("refreshes everything when a reopened source is the first to open", () => {
    const { source, isInvalidated } = mount();

    act(() => source.fail()); // the server refuses the stream; the browser gives up
    // the server changes the index; nobody is subscribed, so the event is lost
    act(() => vi.advanceTimersByTime(3000)); // the 3 s reopen timer fires
    act(() => sources.latest().open()); // the stream opens

    expect(isInvalidated(queryKeys.ontology.summary())).toBe(true);
    expect(isInvalidated(globalGraphKey)).toBe(true);
    expect(isInvalidated(queryKeys.validation())).toBe(true);
  });

  // NoRedundantIndexRefetch: the reconnect refresh leaves indexPending set.
  it.fails("does not refetch the index for events the reconnect refresh covered", () => {
    const { source, otherCalls } = mount();

    act(() => source.open()); // the stream opens
    act(() => source.emit("", "index.changed")); // an index event arrives: refetch, window
    act(() => source.emit("", "node.changed")); // an index event arrives: pending
    act(() => source.error()); // the connection drops
    act(() => source.open()); // the stream reopens: refresh all
    const afterReconnect = otherCalls();
    act(() => vi.advanceTimersByTime(750)); // the 750 ms window closes

    expect(otherCalls()).toBe(afterReconnect);
  });

  // NoRedundantGraphRefresh: the leftover window refetch re-arms the graph timer.
  it.fails("does not refresh the graph for events the reconnect refresh covered", () => {
    const { source, graphCalls } = mount();

    act(() => source.open()); // the stream opens
    act(() => source.emit("", "index.changed")); // an index event arrives: refetch, window
    act(() => source.emit("", "node.changed")); // an index event arrives: pending
    act(() => source.error()); // the connection drops
    act(() => source.open()); // the stream reopens: refresh all, graph timer cleared
    act(() => vi.advanceTimersByTime(750)); // the window closes with a refetch
    act(() => vi.advanceTimersByTime(750)); // the window closes
    act(() => vi.advanceTimersByTime(5000)); // the 5 s graph timer fires

    expect(graphCalls()).toBe(0);
  });

  // NoRedundantGraphRefresh, second path: the graph timer fires inside a window
  // whose pending refetch then re-arms it.
  it.fails("does not refresh the graph twice for one window's events", () => {
    const { source, graphCalls } = mount();

    act(() => source.open()); // the stream opens
    act(() => source.emit("", "index.changed")); // t=0 refetch; window to 750, graph to 5000
    act(() => vi.advanceTimersByTime(750)); // the window closes
    act(() => vi.advanceTimersByTime(3550));
    act(() => source.emit("", "index.changed")); // t=4300 refetch; window to 5050
    act(() => vi.advanceTimersByTime(300));
    act(() => source.emit("", "node.changed")); // t=4600 inside the window: pending
    act(() => vi.advanceTimersByTime(400)); // t=5000 the graph timer fires
    expect(graphCalls()).toBe(1);
    act(() => vi.advanceTimersByTime(50)); // t=5050 the window closes with a refetch
    act(() => vi.advanceTimersByTime(750)); // t=5800 the window closes
    act(() => vi.advanceTimersByTime(5000)); // t=10050 the graph timer fires

    expect(graphCalls()).toBe(1);
  });
});
