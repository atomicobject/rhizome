import { keepPreviousData, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "../api/client";
import { createAppQueryClient } from "../api/queryClient";
import {
  BESIDE_PAGE,
  HOLD_POLL_MS,
  NOTE_READ,
  holdIndexRead,
  observeIndexEvent,
} from "../query/indexHold";
import { recordIndexProgress, resetIndexProgress } from "../query/indexProgress";
import { jsonReply, withFakeFetch } from "../test/fakeFetch";
import { INDEXING_DELAY_MS, IndexingNote, IndexingPage, IndexingSection } from "./IndexingCover";

const http = withFakeFetch();

const refuse = () =>
  Promise.reject(
    new ApiError("not now", { status: 503, url: "/read", code: "INDEX_INITIALIZING" }),
  );

const firstAnswers = () => ({
  a: (): Promise<string> => refuse(),
  b: async () => "content b",
  beside: refuse,
  c: refuse,
  off: refuse,
});

let answers = firstAnswers();

function Reader({ name, options }: { name: keyof typeof answers; options?: object }) {
  const { data } = useQuery({
    queryKey: ["read", name],
    queryFn: () => answers[name](),
    ...options,
  });

  return <p>{data ?? `loading ${name}`}</p>;
}

const covers = () => screen.queryAllByTestId("indexing-display");

const wait = (ms = 0) => act(() => vi.advanceTimersByTimeAsync(ms));

const publishIndex = () => act(async () => void observeIndexEvent({ event: "index.changed" }));

function renderPages(ui: React.ReactElement) {
  const client = createAppQueryClient();

  return render(ui, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
}

beforeEach(() => {
  vi.useFakeTimers();
  answers = firstAnswers();
  http.on("GET", "/api/v1/status", () => jsonReply({}));
});

afterEach(() => {
  act(resetIndexProgress);
  vi.useRealTimers();
});

describe("a page whose query waits on the index", () => {
  it("covers only itself, and fills in when the index publishes", async () => {
    renderPages(
      <>
        <button type="button">Navigation</button>
        <IndexingPage>
          <Reader name="a" />
        </IndexingPage>
        <IndexingPage>
          <Reader name="b" />
        </IndexingPage>
      </>,
    );
    await wait(INDEXING_DELAY_MS + 10);
    expect(covers()).toHaveLength(1);
    expect(screen.getByText("loading a").closest("[inert]")).not.toBeNull();
    expect(screen.getByText("content b").closest("[inert]")).toBeNull();
    expect(screen.getByRole("button", { name: "Navigation" })).toBeVisible();

    answers.a = async () => "content a";
    await publishIndex();
    await wait();
    expect(covers()).toHaveLength(0);
    expect(screen.getByText("content a").closest("[inert]")).toBeNull();
  });

  it("hides the page's own loading text during a first index", async () => {
    http.on("GET", "/api/v1/status", () => jsonReply({ indexState: "initializing" }));
    renderPages(
      <IndexingPage>
        <Reader name="a" />
      </IndexingPage>,
    );
    await wait(INDEXING_DELAY_MS);
    expect(covers()[0]).toHaveClass("indexing-opaque");

    http.on("GET", "/api/v1/status", () => jsonReply({ indexState: "ready" }));
    await publishIndex();
    await wait(HOLD_POLL_MS);
    expect(covers()[0]).not.toHaveClass("indexing-opaque");
  });

  it("shows nothing for a short wait", async () => {
    renderPages(
      <IndexingPage>
        <Reader name="a" />
      </IndexingPage>,
    );
    await wait(INDEXING_DELAY_MS - 50);
    answers.a = async () => "content a";
    await publishIndex();
    await wait(INDEXING_DELAY_MS);
    expect(screen.getByText("content a")).toBeVisible();
    expect(covers()).toHaveLength(0);
  });

  it("leaves content on screen while it refreshes, and other reads beside the page", async () => {
    answers.a = async () => "content a";

    const page = (name: "a" | "c") => (
      <IndexingPage>
        <Reader name={name} options={{ placeholderData: keepPreviousData, staleTime: 0 }} />
        <Reader name="beside" options={{ meta: BESIDE_PAGE }} />
        <Reader name="off" options={{ enabled: false }} />
      </IndexingPage>
    );

    const { rerender, unmount } = renderPages(page("a"));
    await wait();
    rerender(page("c"));
    await wait(2 * INDEXING_DELAY_MS);
    expect(screen.getByText("content a")).toBeVisible();
    expect(covers()).toHaveLength(0);
    unmount();
  });

  it("leaves the page readable around a section that waits", async () => {
    renderPages(
      <IndexingPage>
        <Reader name="b" />
        <IndexingSection>
          <Reader name="a" />
        </IndexingSection>
      </IndexingPage>,
    );
    await wait(INDEXING_DELAY_MS + 10);
    expect(covers()).toHaveLength(1);
    expect(screen.getByText("loading a").closest("[inert]")).not.toBeNull();
    expect(screen.getByText("content b").closest("[inert]")).toBeNull();
  });

  it("names the step, the counts, and the time, for sight and for assistive technology", async () => {
    vi.setSystemTime("2026-01-01T00:01:05Z");
    renderPages(
      <IndexingPage>
        <Reader name="a" />
      </IndexingPage>,
    );
    await wait(INDEXING_DELAY_MS);
    expect(screen.getByRole("status")).toHaveTextContent("Indexing your notes");
    expect(screen.getByRole("progressbar")).not.toHaveAttribute("aria-valuenow");

    act(() =>
      recordIndexProgress({
        revision: 1,
        state: "running",
        step: "records",
        label: "Updating records",
        done: 12_345,
        total: 77_687,
        percent: 27.9,
        startedAt: "2026-01-01T00:00:00Z",
      }),
    );
    expect(screen.getByRole("status")).toHaveTextContent("Updating records");
    const bar = screen.getByRole("progressbar");
    expect(bar).toHaveAttribute("aria-valuenow", "28");
    expect(bar).toHaveAttribute("aria-valuetext", "12,345 of 77,687");
    expect(screen.getByText("12,345 of 77,687")).toBeVisible();
    expect(screen.getByText("1:05 elapsed")).toBeVisible();
    await wait(2000);
    expect(screen.getByText("1:07 elapsed")).toBeVisible();
  });

  it("shows a failed index and retries it", async () => {
    http.on("POST", "/api/v1/index/retry", () =>
      jsonReply({ error: "the runtime is starting", code: "INDEX_INITIALIZING" }, 503),
    );
    renderPages(
      <IndexingPage>
        <Reader name="a" />
      </IndexingPage>,
    );
    act(() => recordIndexProgress({ revision: 1, state: "failed", error: "disk is full" }));
    await wait(INDEXING_DELAY_MS);
    expect(screen.getByRole("alert")).toHaveTextContent("Your notes could not be indexed");
    expect(screen.getByText("disk is full")).not.toBeVisible();
    fireEvent.click(screen.getByText("Details"));
    expect(screen.getByText("disk is full")).toBeVisible();
    expect(screen.queryByRole("progressbar")).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await wait();
    expect(screen.getByRole("alert")).toHaveTextContent("The retry did not start.");
    expect(screen.getByText("the runtime is starting")).toBeInTheDocument();

    http.on("POST", "/api/v1/index/retry", () => jsonReply({ accepted: true }, 202));
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await wait();
    expect(screen.getByRole("button", { name: "Retrying…" })).toBeDisabled();

    answers.a = async () => "content a";
    act(() => recordIndexProgress({ revision: 2, state: "running" }));
    act(() => recordIndexProgress({ revision: 3, state: "idle" }));
    await wait();
    expect(covers()).toHaveLength(0);
    expect(screen.getByText("content a")).toBeVisible();
  });
});

it("replaces a note's loading state only while a note waits on the index", async () => {
  renderPages(<IndexingNote>Loading note…</IndexingNote>);
  await wait(2 * INDEXING_DELAY_MS);
  expect(screen.getByText("Loading note…")).toBeVisible();

  const controller = new AbortController();
  const read = holdIndexRead(refuse, NOTE_READ, () => controller.signal).catch(() => undefined);
  await wait(INDEXING_DELAY_MS);
  expect(screen.queryByText("Loading note…")).toBeNull();
  expect(covers()).toHaveLength(1);
  controller.abort();
  await act(() => read);
  expect(screen.getByText("Loading note…")).toBeVisible();
});
