import { QueryClient, QueryObserver, useQuery } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { useEffect, useState, type ReactElement } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import {
  HOLD_POLL_MS,
  holdIndexQueries,
  observeIndexEvent,
  showDirectReadPage,
} from "../src/query/indexHold";
import { graphQLRequestBody, jsonReply, withFakeFetch } from "../src/test/fakeFetch";
import { graphql } from "./index";
import { readNodes } from "./read-nodes";
import { ViewRoot } from "./viewRoot";

const http = withFakeFetch();

let ready: boolean;

let reads: number;

let client: QueryClient;

beforeEach(() => {
  vi.useFakeTimers();
  ready = false;
  reads = 0;
  client = holdIndexQueries(new QueryClient());
  showDirectReadPage("", []);
  http.on("GET", "/api/v1/status", () => jsonReply({}));
  http.on("POST", "/api/v1/graphql", (request) => {
    if (graphQLRequestBody(request).query?.includes("missing"))
      return jsonReply({ errors: [{ message: "no such field" }] });
    reads += 1;

    return ready
      ? jsonReply({ data: { specs: "42 specs" } })
      : jsonReply({ code: "INDEX_INITIALIZING", error: "index is initializing" }, 503);
  });
});

afterEach(() => {
  vi.useRealTimers();
});

const readSpecs = async () => (await graphql<{ specs: string }>("{ specs }")).specs;

const settle = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms));

async function publish() {
  ready = true;
  observeIndexEvent({ event: "index.changed" });
  await settle();
}

it("covers a view that reads in an effect until it has something to show", async () => {
  function Specs() {
    const [specs, setSpecs] = useState<string>();
    useEffect(() => void readSpecs().then(setSpecs), []);

    return <p>{specs ?? "loading"}</p>;
  }

  render(
    <ViewRoot queryClient={client}>
      <Specs />
    </ViewRoot>,
  );
  await settle(1_000);
  expect(screen.getByTestId("indexing-display")).toBeVisible();
  await publish();
  expect(screen.getByText("42 specs")).toBeVisible();
  expect(screen.queryByTestId("indexing-display")).toBeNull();
});

it("leaves content usable while a direct read refreshes it", async () => {
  function Page() {
    const { data } = useQuery({ queryKey: ["specs"], initialData: "old", queryFn: readSpecs });
    useQuery({ queryKey: ["other"], queryFn: () => new Promise<string>(() => undefined) });

    return <p>{data}</p>;
  }

  render(
    <ViewRoot queryClient={client}>
      <Page />
    </ViewRoot>,
  );
  await settle(1_000);
  expect(reads).toBe(1);
  expect(screen.getByText("old")).toBeVisible();
  expect(screen.queryByTestId("indexing-display")).toBeNull();
});

it("waits for the page on screen only", async () => {
  function Specs() {
    const [specs, setSpecs] = useState<string>();
    useEffect(() => void readSpecs().then(setSpecs), []);

    return <p>{specs ?? "loading"}</p>;
  }

  const cover = () => screen.queryByTestId("indexing-display");

  const show = async (page: string, content: ReactElement) => {
    showDirectReadPage(page, ["first", "help", "second"]);
    view.rerender(<ViewRoot queryClient={client}>{content}</ViewRoot>);
    await settle(1_000);
  };

  const view = render(<ViewRoot queryClient={client}>{null}</ViewRoot>);
  await show("first", <Specs key="first" />);
  expect(cover()).toBeVisible();
  await show("help", <button>Help</button>);
  expect(cover()).toBeNull();
  await publish();
  ready = false;
  await show("second", <Specs key="second" />);
  expect(cover()).toBeVisible();
  await publish();
  expect(cover()).toBeNull();
});

it("covers a page whose query waits on a query of its own", async () => {
  function Page() {
    const { data } = useQuery({
      queryKey: ["evidence"],
      queryFn: async ({ client: queries }) => {
        await Promise.resolve();

        return queries.fetchQuery({ queryKey: ["inventory"], queryFn: readSpecs });
      },
    });

    return <p>{data ?? "loading"}</p>;
  }

  render(
    <ViewRoot queryClient={client}>
      <Page />
    </ViewRoot>,
  );
  await settle(1_000);
  expect(screen.getByTestId("indexing-display")).toBeVisible();
  await publish();
  expect(screen.getByText("42 specs")).toBeVisible();
  expect(screen.queryByTestId("indexing-display")).toBeNull();
});

it("does not read again for a page that closes as the index publishes", async () => {
  const observer = new QueryObserver(client, { queryKey: ["specs"], queryFn: readSpecs });
  const close = observer.subscribe(() => undefined);
  await settle();
  observeIndexEvent({ event: "index.changed" });
  close();
  await settle();
  expect(reads).toBe(1);
});

// After an await, a direct read no longer knows its query, so it only stops
// covering the failure.
it.each([
  ["first", true],
  ["after an await", false],
])("shows a failure beside a direct read held %s", async (_, ends) => {
  function Page() {
    const { error } = useQuery({
      queryKey: ["specs"],
      retry: false,
      queryFn: async () => {
        if (!ends) await Promise.resolve();

        return Promise.all([readSpecs(), graphql("{ missing }")]);
      },
    });

    return <p>{error?.message ?? "loading"}</p>;
  }

  render(
    <ViewRoot queryClient={client}>
      <Page />
    </ViewRoot>,
  );
  await settle(1_000);
  expect(screen.getByText("no such field")).toBeVisible();
  expect(screen.queryByTestId("indexing-display")).toBeNull();
  await settle(3 * HOLD_POLL_MS);

  if (ends) expect(reads).toBe(1);
  await publish();
});

it("stops a held direct read when its own signal aborts", async () => {
  const own = new AbortController();

  const observer = new QueryObserver(client, {
    queryKey: ["nodes"],
    retry: false,
    queryFn: () => readNodes(["a.md"], "path", { signal: own.signal }),
  });

  const close = observer.subscribe(() => undefined);
  await settle();
  own.abort();
  await settle();
  expect(observer.getCurrentResult().fetchStatus).toBe("idle");
  close();
});

// Vitest fails the run on an unhandled rejection.
it.each(["publishes", "closes"])(
  "leaves no unhandled failure when a query awaits held reads in turn and %s",
  async (end) => {
    const queryFn = async () => {
      const [first, second] = [graphql("{ specs }"), graphql("{ specs }")];

      return [await first, await second];
    };

    const observer = new QueryObserver(client, { queryKey: ["specs"], queryFn });
    const close = observer.subscribe(() => undefined);
    await settle(100);

    if (end === "closes") close();
    await publish();
    expect(reads).toBe(end === "closes" ? 2 : 4);
    expect(observer.getCurrentResult().isSuccess).toBe(end === "publishes");
    close();
  },
);

it.each(["before", "after"])(
  "stops a direct read whose query's page closed %s the refusal",
  async (when) => {
    const observer = new QueryObserver(client, { queryKey: ["specs"], queryFn: readSpecs });
    const close = observer.subscribe(() => undefined);

    if (when === "after") await settle();
    close();
    await settle();
    expect(reads).toBe(1);
    await publish();
    await settle(3 * HOLD_POLL_MS);
    expect(reads).toBe(1);
  },
);
