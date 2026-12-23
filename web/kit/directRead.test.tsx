import { QueryClient, QueryObserver, useQuery } from "@tanstack/react-query";
import { act, render, screen } from "@testing-library/react";
import { useEffect, useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

import { HOLD_POLL_MS, holdIndexQueries, observeIndexEvent } from "../src/query/indexHold";
import { jsonReply, withFakeFetch } from "../src/test/fakeFetch";
import { graphql } from "./index";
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
  http.on("GET", "/api/v1/status", () => jsonReply({}));
  http.on("POST", "/api/v1/graphql", () => {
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

// Whether a direct read has answered is kept for the page's life, so this test
// comes before any other lets one answer.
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

it("does not fail a query's direct read that nothing awaits yet", async () => {
  const failed = vi.fn();
  process.on("unhandledRejection", failed);

  const queryFn = async () => {
    const [first, second] = [readSpecs(), readSpecs()];

    return [await first, await second];
  };

  const observer = new QueryObserver(client, { queryKey: ["specs"], queryFn });
  const close = observer.subscribe(() => undefined);
  await settle(100);
  await publish();
  expect(observer.getCurrentResult().data).toEqual(["42 specs", "42 specs"]);
  vi.useRealTimers();
  await new Promise((resolve) => setTimeout(resolve, 10));
  process.off("unhandledRejection", failed);
  expect(failed).not.toHaveBeenCalled();
  close();
});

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
