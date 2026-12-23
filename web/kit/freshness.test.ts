import { QueryClient, QueryObserver, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { queryKeys } from "../src/api/queryKeys";
import { GENERATION_MESSAGE, VAULT_EVENT_MESSAGE } from "../src/lib/customViewMessages";
import { getIndexProgress } from "../src/query/indexProgress";
import { withFakeEventSource } from "../src/test/fakeEventSource";
import { recordResponse, shareResponse } from "./coverage";
import { EVENT_COALESCE_MS, EVENT_MAX_WAIT_MS, connectFreshness, kitQueryKeys } from "./freshness";
import { createFrameGeneration } from "./generation";

const events = withFakeEventSource();

const keys = {
  graphql: ["graphql", "query Specs { specs { title } }", {}],
  viewOwn: ["my-view", "rows"],
  groups: kitQueryKeys.displayGroups(),
  typeDoc: kitQueryKeys.typeDoc("Spec"),
  envelope: kitQueryKeys.validationEnvelope(),
  summaries: queryKeys.validationScopeSummaries(4, [{ kind: "type", key: "Spec" }]),
} satisfies Record<string, QueryKey>;

type KeyName = keyof typeof keys;

let client: QueryClient;

let stop: () => void = () => undefined;

beforeEach(() => {
  vi.useFakeTimers();
  client = new QueryClient();

  for (const key of Object.values(keys)) client.setQueryData(key, { cached: true });
});

afterEach(() => {
  stop();
  vi.useRealTimers();
});

function invalidated(): KeyName[] {
  const names: KeyName[] = ["graphql", "viewOwn", "groups", "typeDoc", "envelope", "summaries"];

  return names.filter((name) => client.getQueryState(keys[name])?.isInvalidated);
}

function settle() {
  vi.advanceTimersByTime(EVENT_COALESCE_MS);
}

describe("standalone pages", () => {
  it("open one stream and refresh queries by event class", () => {
    stop = connectFreshness(client, { hosted: false });
    expect(events.instances).toHaveLength(1);
    const stream = events.latest();

    stream.emit("", "index.changed");
    stream.emit("", "node.changed");
    expect(invalidated()).toEqual([]);
    settle();
    expect(invalidated()).toEqual(["graphql", "viewOwn", "groups"]);
  });

  it("follow index progress without refreshing anything", () => {
    const refresh = vi.spyOn(client, "invalidateQueries");
    stop = connectFreshness(client, { hosted: false });
    events
      .latest()
      .emit(JSON.stringify({ data: { revision: 3, state: "running" } }), "index.progress");
    settle();
    expect(getIndexProgress()?.revision).toBe(3);
    expect(refresh).not.toHaveBeenCalled();
    expect(invalidated()).toEqual([]);
  });

  it("refresh type documentation on schema changes and summaries on validation changes", () => {
    stop = connectFreshness(client, { hosted: false });
    events.latest().emit("", "schema.invalidated");
    settle();
    expect(invalidated()).toEqual(["graphql", "viewOwn", "groups", "typeDoc"]);

    client.clear();

    for (const key of Object.values(keys)) client.setQueryData(key, { cached: true });
    events.latest().emit("", "validation.invalidated");
    settle();
    // Summaries are immutable per generation; the envelope selects new keys.
    expect(invalidated()).toEqual(["groups", "envelope"]);
  });

  it("coalesce a burst into one refresh and refresh everything after a reconnect", () => {
    const refresh = vi.spyOn(client, "invalidateQueries");
    stop = connectFreshness(client, { hosted: false });
    const stream = events.latest();

    stream.open();
    stream.emit("", "index.invalidated");
    stream.emit("", "index.changed");
    stream.emit("", "index.invalidated");
    settle();
    expect(refresh).toHaveBeenCalledTimes(1);

    stream.open();
    settle();
    expect(refresh).toHaveBeenLastCalledWith();
    expect(invalidated()).toEqual(Object.keys(keys));
  });
});

it("refresh the view catalog and other data when another view's folder changes", () => {
  const catalog = ["group-views", "catalog"];
  client.setQueryData(catalog, { cached: true });
  stop = connectFreshness(client, { hosted: false, origin: "bundled" });
  events
    .latest()
    .emit(
      JSON.stringify({ id: "v-1", kind: "views.changed", data: { folder: "x" } }),
      "views.changed",
    );
  settle();
  expect(client.getQueryState(catalog)?.isInvalidated).toBe(true);
  expect(invalidated()).toEqual(["graphql", "viewOwn", "groups"]);
});

describe("event bursts", () => {
  it("refresh once per flush even when it covers data and validation", () => {
    const refresh = vi.spyOn(client, "invalidateQueries");
    stop = connectFreshness(client, { hosted: false });
    events.latest().emit("", "node.changed");
    events.latest().emit("", "validate.changed");
    settle();
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(invalidated()).toEqual(["graphql", "viewOwn", "groups", "envelope"]);
  });

  it("wait for a quiet gap, but refresh a long burst at least every max wait", () => {
    const refresh = vi.spyOn(client, "invalidateQueries");
    stop = connectFreshness(client, { hosted: false });
    const steady = EVENT_COALESCE_MS - 50;

    // A refresh cancels in-flight fetches, so each event in a steady burst
    // must not restart them.
    for (let elapsed = 0; elapsed < EVENT_MAX_WAIT_MS - steady; elapsed += steady) {
      events.latest().emit("", "node.changed");
      vi.advanceTimersByTime(steady);
    }

    expect(refresh).not.toHaveBeenCalled();
    events.latest().emit("", "node.changed");
    vi.advanceTimersByTime(steady);
    expect(refresh).toHaveBeenCalledTimes(1);

    events.latest().emit("", "node.changed");
    settle();
    expect(refresh).toHaveBeenCalledTimes(2);
  });
});

describe("hosted frames", () => {
  const forward = (message: { type: string; event?: unknown; data?: unknown }, source: Window) =>
    window.dispatchEvent(
      new MessageEvent("message", { source, origin: window.location.origin, data: message }),
    );

  it("open no stream and accept events only from the hosting workspace", () => {
    stop = connectFreshness(client, { hosted: true });
    expect(events.instances).toHaveLength(0);

    const stranger = document.createElement("iframe");
    document.body.append(stranger);
    forward({ type: VAULT_EVENT_MESSAGE, event: "schema.invalidated" }, stranger.contentWindow!);
    window.dispatchEvent(
      new MessageEvent("message", {
        source: window.parent,
        origin: "https://elsewhere.example",
        data: { type: VAULT_EVENT_MESSAGE, event: "schema.invalidated" },
      }),
    );
    forward({ type: VAULT_EVENT_MESSAGE, event: 7 }, window.parent);
    settle();
    expect(invalidated()).toEqual([]);

    forward({ type: VAULT_EVENT_MESSAGE, event: "validate.changed" }, window.parent);
    settle();
    expect(invalidated()).toEqual(["groups", "envelope"]);
    stranger.remove();
  });

  it("reload only for a change to their own repository folder", () => {
    const reload = vi.fn();

    const changed = (folder: string) =>
      forward(
        {
          type: VAULT_EVENT_MESSAGE,
          event: "views.changed",
          data: JSON.stringify({ id: "g-1", kind: "views.changed", data: { folder } }),
        },
        window.parent,
      );

    stop = connectFreshness(client, {
      hosted: true,
      origin: "repository",
      folder: "board",
      reload,
    });
    changed("other");
    changed("board/nested");
    forward({ type: VAULT_EVENT_MESSAGE, event: "views.changed", data: "not json" }, window.parent);
    expect(reload).not.toHaveBeenCalled();
    changed("board/");
    expect(reload).toHaveBeenCalledTimes(1);
    stop();

    stop = connectFreshness(client, { hosted: true, origin: "bundled", folder: "board", reload });
    changed("board");
    expect(reload).toHaveBeenCalledTimes(1);
  });
});

it.each(["node.changed", "index.changed"])(
  "refreshes count-dependent type colours on %s",
  (event) => {
    const key = queryKeys.ontology.summary();
    client.setQueryData(key, { types: [] });
    stop = connectFreshness(client, { hosted: false });
    events.latest().emit("", event);
    settle();
    expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  },
);

describe("events that name their index generation", () => {
  const forward = (message: {
    type: string;
    event?: string;
    data?: string;
    generation?: string;
    validationGeneration?: string;
  }) =>
    window.dispatchEvent(
      new MessageEvent("message", {
        source: window.parent,
        origin: window.location.origin,
        data: message,
      }),
    );

  it("move the frame's generation instead of refreshing by class", () => {
    const generation = createFrameGeneration();
    stop = connectFreshness(client, { hosted: false, generation });
    events
      .latest()
      .emit(JSON.stringify({ id: "e-1", kind: "node.changed", generation: "G1" }), "node.changed");
    settle();

    expect(generation.current()).toBe("G1");
    expect(invalidated()).toEqual([]);
    generation.stop();
  });

  it("refresh by class when they name the current generation, as a page's own edit does", () => {
    const generation = createFrameGeneration();
    generation.set("G1");
    stop = connectFreshness(client, { hosted: false, generation });
    events
      .latest()
      .emit(JSON.stringify({ id: "e-1", kind: "node.changed", generation: "G1" }), "node.changed");
    settle();

    expect(invalidated()).toEqual(["graphql", "viewOwn", "groups"]);
    generation.stop();
  });

  it("take the generation a host parsed, or the one it posts after a reconnect", () => {
    const generation = createFrameGeneration();
    stop = connectFreshness(client, { hosted: true, generation });
    forward({ type: VAULT_EVENT_MESSAGE, event: "index.changed", generation: "G2" });
    expect(generation.current()).toBe("G2");

    forward({ type: GENERATION_MESSAGE, generation: "G3" });
    expect(generation.current()).toBe("G3");
    settle();
    expect(invalidated()).toEqual([]);
    generation.stop();
  });

  it("scopes validate.changed with unchanged generation and new validationGeneration to validation queries only", async () => {
    const generation = createFrameGeneration();
    generation.set("G1");
    generation.setValidation("V1");
    settle();

    const scopedClient = new QueryClient({
      defaultOptions: {
        queries: { staleTime: Infinity, retry: false, structuralSharing: shareResponse },
      },
    });

    scopedClient.setQueryData(keys.envelope, { snapshot: { generation: 1 } });
    scopedClient.setQueryData(keys.groups, { groups: [] });
    scopedClient.setQueryData(keys.typeDoc, { name: "Spec" });
    scopedClient.setQueryData(keys.summaries, { scopes: {} });

    let contentFetches = 0;

    const contentQuery = new QueryObserver(scopedClient, {
      queryKey: keys.graphql,
      queryFn: async () => {
        contentFetches += 1;
        const data = { specs: [{ title: "A" }] };
        recordResponse(data, { generation: "G1" });

        return data;
      },
    });

    let plainFetches = 0;

    const plainQuery = new QueryObserver(scopedClient, {
      queryKey: keys.viewOwn,
      queryFn: async () => {
        plainFetches += 1;

        return { rows: [] };
      },
    });

    let issueCountFetches = 0;
    let activeValGen = "V1";

    const issueCountQuery = new QueryObserver(scopedClient, {
      queryKey: ["graphql", "query IssueCount { validation { issueCount } }", {}],
      queryFn: async () => {
        issueCountFetches += 1;
        const data = { validation: { issueCount: issueCountFetches } };
        recordResponse(data, { generation: "G1", validationGeneration: activeValGen });

        return data;
      },
    });

    const unsub1 = contentQuery.subscribe(() => undefined);
    const unsub2 = plainQuery.subscribe(() => undefined);
    const unsub3 = issueCountQuery.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(0);

    expect(contentFetches).toBe(1);
    expect(plainFetches).toBe(1);
    expect(issueCountFetches).toBe(1);

    stop = connectFreshness(scopedClient, { hosted: false, generation });
    activeValGen = "V2";
    events.latest().emit(
      JSON.stringify({
        id: "val-1",
        kind: "validate.changed",
        generation: "G1",
        validationGeneration: "V2",
      }),
      "validate.changed",
    );
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    expect(generation.current()).toBe("G1");
    expect(generation.currentValidation()).toBe("V2");
    expect(scopedClient.getQueryState(keys.envelope)?.isInvalidated).toBe(true);
    expect(scopedClient.getQueryState(keys.groups)?.isInvalidated).toBe(true);
    expect(scopedClient.getQueryState(keys.graphql)?.isInvalidated).toBe(false);
    expect(scopedClient.getQueryState(keys.viewOwn)?.isInvalidated).toBe(false);
    expect(scopedClient.getQueryState(keys.typeDoc)?.isInvalidated).toBe(false);
    expect(scopedClient.getQueryState(keys.summaries)?.isInvalidated).toBe(false);
    expect(issueCountFetches).toBe(2);
    expect(contentFetches).toBe(1);
    expect(plainFetches).toBe(1);

    unsub1();
    unsub2();
    unsub3();
    scopedClient.clear();
    generation.stop();
  });

  it("handles hosted validate.changed with validationGeneration without moving unchanged content generation", () => {
    const generation = createFrameGeneration();
    generation.set("G1");
    settle();

    stop = connectFreshness(client, { hosted: true, generation });
    forward({
      type: VAULT_EVENT_MESSAGE,
      event: "validate.changed",
      generation: "G1",
      validationGeneration: "V4",
    });
    settle();

    expect(generation.current()).toBe("G1");
    expect(generation.currentValidation()).toBe("V4");
    expect(invalidated()).toEqual(["groups", "envelope"]);
    generation.stop();
  });

  it("does not move an unset content generation on validate.changed", () => {
    const generation = createFrameGeneration();
    stop = connectFreshness(client, { hosted: false, generation });
    events.latest().emit(
      JSON.stringify({
        id: "val-2",
        kind: "validation.invalidated",
        generation: "G1",
        data: { validationGeneration: "V2" },
      }),
      "validation.invalidated",
    );
    settle();

    expect(generation.current()).toBeUndefined();
    expect(generation.currentValidation()).toBe("V2");
    expect(invalidated()).toEqual(["groups", "envelope"]);
    generation.stop();
  });
});
