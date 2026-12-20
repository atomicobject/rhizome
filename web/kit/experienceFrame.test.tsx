import { act, screen } from "@testing-library/react";
import { Suspense, lazy, useState, useSyncExternalStore, type ReactElement } from "react";
import { describe, expect, it, vi } from "vitest";

import {
  CLOSE_PAGE_MESSAGE,
  LOCATION_ACCEPTED_MESSAGE,
  LOCATION_RENDERED_MESSAGE,
  PHASE_MESSAGE,
  RESUME_MESSAGE,
  SUSPEND_MESSAGE,
  VAULT_EVENT_MESSAGE,
} from "../src/lib/customViewMessages";
import { graphQLRequestBody, jsonReply } from "../src/test/fakeFetch";
import type { ViewParamDeclaration } from "../src/views/params";
import { useActionQuery } from "./actions";
import { RETAINED_PAGES, markReady } from "./experienceFrame";
import { Subject, record, withExperienceFrame } from "./experienceFrameHarness";
import { useDisplayGroups, useGraphQL, useValidationSummaries } from "./index";
import type { ViewModule } from "./startView";
import { getViewInvocation, useViewActive, useViewContext } from "./viewContext";
import { getViewParams, useViewParams } from "./viewParams";

const { http, start, host, locate, sent } = withExperienceFrame();

describe("per-page bindings", () => {
  it("keeps each hidden page on its own location when it re-renders", async () => {
    const tick = { value: 0, listeners: new Set<() => void>() };

    function Ticking() {
      useSyncExternalStore(
        (listener) => {
          tick.listeners.add(listener);

          return () => tick.listeners.delete(listener);
        },
        () => tick.value,
      );

      return <Subject />;
    }

    start({ record: Ticking });
    await locate("tab-1", "n-1", { view: "record", context: record("a.md") });
    await locate("tab-2", "n-2", { view: "record", context: record("b.md") });
    await act(async () => {
      tick.value += 1;

      for (const listener of tick.listeners) listener();
    });

    expect(screen.getByTestId("page-tab-1").textContent).toContain("a.md");
    expect(screen.getByTestId("page-tab-2").textContent).toContain("b.md");
    // Imperative getters read the page on screen.
    expect(getViewInvocation().context).toEqual(record("b.md"));
  });

  it("answers every location and reports its paint and phases with the page's navigation", async () => {
    function Ready() {
      markReady();

      return <Subject />;
    }

    start({ record: Ready });
    await locate("tab-1", "n-1", { view: "record", context: record("a.md") });
    await act(() => new Promise((resolve) => requestAnimationFrame(resolve)));

    expect(sent(LOCATION_ACCEPTED_MESSAGE)).toEqual([
      { type: LOCATION_ACCEPTED_MESSAGE, tabId: "tab-1", navigationId: "n-1" },
    ]);
    expect(sent(LOCATION_RENDERED_MESSAGE)).toMatchObject([
      { tabId: "tab-1", navigationId: "n-1" },
    ]);
    const phases = ["module-loaded", "first-render", "data-ready"];
    expect(sent(PHASE_MESSAGE)).toHaveLength(phases.length);
    expect(sent(PHASE_MESSAGE)).toEqual(
      expect.arrayContaining(
        phases.map((phase) =>
          expect.objectContaining({ phase, tabId: "tab-1", navigationId: "n-1" }),
        ),
      ),
    );
  });

  it("drops a slow page's module when its tab moves on before it loads", async () => {
    let finish: (module: ViewModule) => void = () => undefined;
    const slow = new Promise<ViewModule>((resolve) => (finish = resolve));

    start({ fast: Subject }, { slow: () => slow });
    await locate("tab-1", "n-1", { view: "slow" });
    await locate("tab-1", "n-2", { view: "fast", context: record("b.md") });
    await act(async () => finish({ default: () => <p>slow page</p> }));
    await act(() => new Promise((resolve) => requestAnimationFrame(resolve)));

    expect(screen.queryByText("slow page")).toBeNull();
    expect(screen.getByTestId("page-tab-1").textContent).toContain("b.md");
    expect(
      sent(LOCATION_RENDERED_MESSAGE).map(
        (message) => message.type === LOCATION_RENDERED_MESSAGE && message.navigationId,
      ),
    ).toEqual(["n-2"]);
  });
});

describe("activation and replacement", () => {
  const declarations: ViewParamDeclaration[] = [
    { name: "tab", kind: "string", default: "facts" },
    { name: "record", kind: "string", identity: true },
  ];

  function Counter() {
    const [count, setCount] = useState(0);
    const params = useViewParams();

    return (
      <button type="button" onClick={() => setCount(count + 1)}>
        {count} {String(params.tab)} {String(params.record ?? "")}
      </button>
    );
  }

  it("updates a page in place for a UI param and replaces it for an identity param", async () => {
    start({ list: Counter });
    await locate("tab-1", "n-1", { view: "list", declarations, params: { record: "a" } });
    await act(async () => screen.getByRole("button").click());
    expect(screen.getByRole("button").textContent).toBe("1 facts a");

    await locate("tab-1", "n-1", {
      view: "list",
      declarations,
      params: { record: "a", tab: "body" },
    });
    expect(screen.getByRole("button").textContent).toBe("1 body a");
    expect(getViewParams()).toEqual({ record: "a", tab: "body" });

    await locate("tab-1", "n-2", { view: "list", declarations, params: { record: "b" } });
    expect(screen.getByRole("button").textContent).toBe("0 facts b");
  });

  it("resets the error boundary when a page is replaced", async () => {
    function Fragile() {
      const context = useViewContext();

      if (context.kind === "node" && context.ref.notePath === "broken.md") throw new Error("boom");

      return <Subject />;
    }

    vi.spyOn(console, "error").mockImplementation(() => undefined);
    start({ record: Fragile });
    await locate("tab-1", "n-1", { view: "record", context: record("broken.md") });
    expect(screen.getByRole("alert").textContent).toContain("boom");

    await locate("tab-1", "n-2", { view: "record", context: record("fine.md") });
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByTestId("page-tab-1").textContent).toContain("fine.md");
  });

  it("saves a page's scroll when it is hidden and restores it when shown", async () => {
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => undefined);
    start({ record: Subject });
    await locate("tab-1", "n-1", { view: "record", context: record("a.md") });
    document.documentElement.scrollTop = 420;
    await locate("tab-2", "n-2", { view: "record", context: record("b.md") });
    expect(scrollTo).toHaveBeenLastCalledWith(0, 0);

    document.documentElement.scrollTop = 30;
    await locate("tab-1", "n-1", { view: "record", context: record("a.md") });
    expect(scrollTo).toHaveBeenLastCalledWith(0, 420);
    await locate("tab-2", "n-2", { view: "record", context: record("b.md") });
    expect(scrollTo).toHaveBeenLastCalledWith(0, 30);

    // Another record in the same tab is a new page, so it starts at the top.
    await locate("tab-2", "n-3", { view: "record", context: record("c.md") });
    expect(scrollTo).toHaveBeenLastCalledWith(0, 0);
  });

  it(`keeps at most ${RETAINED_PAGES} hidden pages and drops the least recently shown`, async () => {
    const { frame } = start({ record: Subject });

    for (let tab = 0; tab <= RETAINED_PAGES + 1; tab += 1)
      await locate(`tab-${tab}`, `n-${tab}`, { view: "record", context: record(`${tab}.md`) });

    expect(frame.state().pages).toHaveLength(RETAINED_PAGES + 1);
    expect(screen.queryByTestId("page-tab-0")).toBeNull();
    expect(screen.getByTestId("page-tab-1")).toBeTruthy();

    await host({ type: CLOSE_PAGE_MESSAGE, tabId: "tab-1" });
    expect(screen.queryByTestId("page-tab-1")).toBeNull();
  });
});

describe("hidden pages and suspended frames", () => {
  function Polling({ label }: { label: string }) {
    const active = useViewActive();
    const { data } = useActionQuery<string>("module/status", { label });

    return (
      <p data-testid={label}>
        {active ? "active" : "idle"} {data ?? ""}
      </p>
    );
  }

  it("stop action polling while hidden or suspended, and report useViewActive", async () => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "setInterval", "clearTimeout", "clearInterval", "Date"],
    });
    http.on("POST", "/api/v1/actions/module/status", () =>
      jsonReply({ status: "ok", result: "up" }),
    );

    const { generation } = start({
      a: () => <Polling label="a" />,
      b: () => <Polling label="b" />,
    });

    await locate("tab-a", "n-a", { view: "a" });
    await act(() => vi.advanceTimersByTimeAsync(10));
    await locate("tab-b", "n-b", { view: "b" });
    await act(() => vi.advanceTimersByTimeAsync(10));

    expect(screen.getByTestId("a").textContent).toContain("idle");
    expect(screen.getByTestId("b").textContent).toContain("active");
    const before = http.count("POST", "/api/v1/actions/module/status");
    await act(() => vi.advanceTimersByTimeAsync(15_000));
    // Only the shown page polled.
    expect(http.count("POST", "/api/v1/actions/module/status")).toBe(before + 1);

    await host({ type: SUSPEND_MESSAGE });
    expect(screen.getByTestId("b").textContent).toContain("idle");
    await act(() => vi.advanceTimersByTimeAsync(45_000));
    expect(http.count("POST", "/api/v1/actions/module/status")).toBe(before + 1);

    await host({ type: RESUME_MESSAGE, generation: "G1" });
    expect(screen.getByTestId("b").textContent).toContain("active");
    expect(generation.current()).toBe("G1");

    // A location for a suspended frame shows it again.
    await host({ type: SUSPEND_MESSAGE });
    await locate("tab-a", "n-a", { view: "a" });
    expect(screen.getByTestId("a").textContent).toContain("active");
  });
});

describe("reads in retained pages", () => {
  function Reading({ label, testId = label }: { label: string; testId?: string }) {
    const { data } = useGraphQL<{ label: string }>(`{ label(name: "${label}") }`);

    return <p data-testid={testId}>{data?.label ?? "…"}</p>;
  }

  const reads = (label: string) =>
    http
      .requests("POST", "/api/v1/graphql")
      .filter((request) => (graphQLRequestBody(request).query ?? "").includes(`"${label}"`)).length;

  it("refetch a hidden page only when it is shown behind the generation, and never at the same one", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let generationNow = "G0";

    http.on("POST", "/api/v1/graphql", () =>
      jsonReply({ data: { label: generationNow }, extensions: { generation: generationNow } }),
    );
    start({ a: () => <Reading label="a" />, b: () => <Reading label="b" /> });
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    await locate("tab-b", "n-b", { view: "b" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect([reads("a"), reads("b")]).toEqual([1, 1]);

    // Back to a retained tab at the same generation: no read.
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect([reads("a"), reads("b")]).toEqual([1, 1]);

    // A write while A shows refreshes A once; hidden B waits.
    generationNow = "G1";
    await host({ type: VAULT_EVENT_MESSAGE, event: "node.changed", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect([reads("a"), reads("b")]).toEqual([2, 1]);
    expect(screen.getByTestId("a").textContent).toBe("G1");

    // Shown again, B is behind and refetches once.
    await locate("tab-b", "n-b", { view: "b", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect([reads("a"), reads("b")]).toEqual([2, 2]);
    expect(screen.getByTestId("b").textContent).toBe("G1");
  });

  it("refreshes validation envelope and display groups when resuming after a validation-only update", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let health = "stale";
    let issueCount = 2;

    http.on("GET", "/api/v2/validate", () =>
      jsonReply({
        health,
        generation: issueCount,
        snapshot: { generation: issueCount },
      }),
    );
    http.on("GET", "/api/v1/display-groups", () =>
      jsonReply({
        groups: [
          {
            name: "Delivery",
            members: [
              {
                name: "Spec",
                kind: "type",
                label: "Spec",
                pluralLabel: "Specs",
                count: 1,
                issueCount,
                implementors: [],
                children: [],
              },
            ],
          },
        ],
      }),
    );

    const noScopes: Parameters<typeof useValidationSummaries>[0] = [];

    function BriefingLike() {
      const validation = useValidationSummaries(noScopes);
      const { groups } = useDisplayGroups();

      return (
        <p data-testid="briefing">
          {validation.health ?? "…"}:{groups?.[0]?.members[0]?.issueCount ?? "…"}
        </p>
      );
    }

    start({ briefing: BriefingLike });
    await locate("tab-home", "n-1", { view: "briefing", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(200));

    expect(screen.getByTestId("briefing").textContent).toBe("stale:2");
    expect(http.count("GET", "/api/v2/validate")).toBe(1);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(1);

    // Suspend while validation completes without moving the content generation.
    await host({ type: SUSPEND_MESSAGE });
    health = "current_clean";
    issueCount = 0;

    // Resuming with the new validation generation refreshes both validation-backed reads.
    await host({ type: RESUME_MESSAGE, generation: "G1", validationGeneration: "V2" });
    await act(() => vi.advanceTimersByTimeAsync(200));

    expect(screen.getByTestId("briefing").textContent).toBe("current_clean:0");
    expect(http.count("GET", "/api/v2/validate")).toBe(2);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(2);

    // Resuming again at the same generation and validationGeneration performs no extra reads.
    await host({ type: SUSPEND_MESSAGE });
    await host({ type: RESUME_MESSAGE, generation: "G1", validationGeneration: "V2" });
    await act(() => vi.advanceTimersByTimeAsync(200));

    expect(http.count("GET", "/api/v2/validate")).toBe(2);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(2);
  });

  it("retries validation envelope and display groups when a resume refetch is cancelled by suspend", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let health = "stale";
    let issueCount = 2;
    let blockNextRefresh = false;

    const hangUntilAborted = (signal: AbortSignal | null) =>
      new Promise<Response>((_, reject) => {
        const abort = () => reject(new DOMException("Aborted", "AbortError"));

        if (signal?.aborted) abort();
        else signal?.addEventListener("abort", abort, { once: true });
      });

    http.on("GET", "/api/v2/validate", (request) => {
      if (blockNextRefresh) return hangUntilAborted(request.signal);

      return jsonReply({
        health,
        generation: issueCount,
        snapshot: { generation: issueCount },
      });
    });
    http.on("GET", "/api/v1/display-groups", (request) => {
      if (blockNextRefresh) return hangUntilAborted(request.signal);

      return jsonReply({
        groups: [
          {
            name: "Delivery",
            members: [
              {
                name: "Spec",
                kind: "type",
                label: "Spec",
                pluralLabel: "Specs",
                count: 1,
                issueCount,
                implementors: [],
                children: [],
              },
            ],
          },
        ],
      });
    });

    const noScopes: Parameters<typeof useValidationSummaries>[0] = [];

    function BriefingLike() {
      const validation = useValidationSummaries(noScopes);
      const { groups } = useDisplayGroups();

      return (
        <p data-testid="briefing">
          {validation.health ?? "…"}:{groups?.[0]?.members[0]?.issueCount ?? "…"}
        </p>
      );
    }

    start({ briefing: BriefingLike });
    await locate("tab-home", "n-1", { view: "briefing", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(200));

    expect(screen.getByTestId("briefing").textContent).toBe("stale:2");
    expect(http.count("GET", "/api/v2/validate")).toBe(1);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(1);

    // Suspend while validation moves to V2, then resume and suspend again before the refetches finish.
    await host({ type: SUSPEND_MESSAGE });
    health = "current_clean";
    issueCount = 0;
    blockNextRefresh = true;

    await host({ type: RESUME_MESSAGE, generation: "G1", validationGeneration: "V2" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect(http.count("GET", "/api/v2/validate")).toBe(2);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(2);
    expect(screen.getByTestId("briefing").textContent).toBe("stale:2");

    // Leaving mid-refetch cancels both reads and reverts TanStack to the prior V1 data.
    await host({ type: SUSPEND_MESSAGE });
    blockNextRefresh = false;

    // Returning at the same V2 must still refetch both queries instead of treating V2 as settled.
    await host({ type: RESUME_MESSAGE, generation: "G1", validationGeneration: "V2" });
    await act(() => vi.advanceTimersByTimeAsync(200));

    expect(screen.getByTestId("briefing").textContent).toBe("current_clean:0");
    expect(http.count("GET", "/api/v2/validate")).toBe(3);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(3);

    // Once settled at V2, resuming at V2 again performs no extra reads.
    await host({ type: SUSPEND_MESSAGE });
    await host({ type: RESUME_MESSAGE, generation: "G1", validationGeneration: "V2" });
    await act(() => vi.advanceTimersByTimeAsync(200));

    expect(http.count("GET", "/api/v2/validate")).toBe(3);
    expect(http.count("GET", "/api/v1/display-groups")).toBe(3);
  });

  it("refreshes active content immediately despite validation bursts and catches up shown or resumed tabs without waiting for EVENT_COALESCE_MS", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let generationNow = "G0";
    let validationNow = "V0";

    http.on("POST", "/api/v1/graphql", () =>
      jsonReply({
        data: { label: generationNow },
        extensions: { generation: generationNow, validationGeneration: validationNow },
      }),
    );

    start({ a: () => <Reading label="a" />, b: () => <Reading label="b" /> });
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    await locate("tab-b", "n-b", { view: "b" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect([reads("a"), reads("b")]).toEqual([1, 1]);

    // Committed edit arrives alongside a validation burst: active tab A refreshes immediately (< 150 ms),
    // while hidden tab B stays idle.
    generationNow = "G1";
    await host({ type: VAULT_EVENT_MESSAGE, event: "node.changed", generation: "G1" });
    validationNow = "V1";
    await host({
      type: VAULT_EVENT_MESSAGE,
      event: "validation.invalidated",
      generation: "G1",
      validationGeneration: "V1",
    });
    await act(() => vi.advanceTimersByTimeAsync(20));

    expect([reads("a"), reads("b")]).toEqual([2, 1]);
    expect(screen.getByTestId("a").textContent).toBe("G1");

    // Switching to behind hidden tab B catches it up immediately after commit (well before 150 ms).
    await locate("tab-b", "n-b", { view: "b", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(10));
    expect([reads("a"), reads("b")]).toEqual([2, 2]);
    expect(screen.getByTestId("b").textContent).toBe("G1");

    // Switching back to up-to-date tab A issues no extra reads.
    await locate("tab-a", "n-a", { view: "a", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(10));
    expect([reads("a"), reads("b")]).toEqual([2, 2]);

    // Resuming a suspended frame with a new content generation and validation burst refreshes immediately.
    await host({ type: SUSPEND_MESSAGE });
    generationNow = "G2";
    validationNow = "V2";
    await host({ type: RESUME_MESSAGE, generation: "G2", validationGeneration: "V2" });
    await host({
      type: VAULT_EVENT_MESSAGE,
      event: "validate.changed",
      generation: "G2",
      validationGeneration: "V3",
    });
    await act(() => vi.advanceTimersByTimeAsync(10));

    expect([reads("a"), reads("b")]).toEqual([3, 2]);
    expect(screen.getByTestId("a").textContent).toBe("G2");
  });

  it("refreshes a stale cached shared query once a newly opened page's async module settles", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let generationNow = "G0";
    let resolveDelayed: (module: ViewModule) => void = () => undefined;
    const delayed = new Promise<ViewModule>((resolve) => (resolveDelayed = resolve));

    http.on("POST", "/api/v1/graphql", () =>
      jsonReply({ data: { label: generationNow }, extensions: { generation: generationNow } }),
    );

    start(
      { a: () => <Reading label="shared" />, other: () => <Reading label="other" /> },
      { delayed: () => delayed },
    );
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect(reads("shared")).toBe(1);

    // Hide tab A (shared query now has no active observer) and advance generation to G1.
    await locate("tab-other", "n-other", { view: "other" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    generationNow = "G1";
    await host({ type: VAULT_EVENT_MESSAGE, event: "node.changed", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect(reads("shared")).toBe(1);

    // Open a tab whose module imports asynchronously and mounts the stale cached shared query.
    await locate("tab-c", "n-c", { view: "delayed", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(250));
    await act(async () =>
      resolveDelayed({ default: () => <Reading label="shared" testId="delayed-shared" /> }),
    );
    await act(() => vi.advanceTimersByTimeAsync(10));

    expect(reads("shared")).toBe(2);
    expect(screen.getByTestId("delayed-shared").textContent).toBe("G1");
  });

  it("defers reactivating the prior tab when resuming directly onto a different tab", async () => {
    // S3: Host posts RESUME_MESSAGE with destination tabId before LOCATION_MESSAGE arrives;
    // previously active tab A must not refetch or abort while waiting for tab B's location.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let generationNow = "G0";
    let aborted = 0;

    http.on("POST", "/api/v1/graphql", (request) => {
      request.signal?.addEventListener("abort", () => {
        aborted += 1;
      });

      return jsonReply({
        data: { label: generationNow },
        extensions: { generation: generationNow },
      });
    });

    start({ a: () => <Reading label="a" />, b: () => <Reading label="b" /> });
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    await locate("tab-b", "n-b", { view: "b" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    await locate("tab-a", "n-a", { view: "a", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect([reads("a"), reads("b")]).toEqual([1, 1]);

    await host({ type: SUSPEND_MESSAGE });
    generationNow = "G1";
    await host({ type: RESUME_MESSAGE, tabId: "tab-b", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(20));

    // Tab A stays suspended with zero reads and zero aborts until Tab B's location arrives.
    expect([reads("a"), reads("b")]).toEqual([1, 1]);
    expect(aborted).toBe(0);

    await locate("tab-b", "n-b", { view: "b", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(10));

    expect([reads("a"), reads("b")]).toEqual([1, 2]);
    expect(aborted).toBe(0);
    expect(screen.getByTestId("b").textContent).toBe("G1");
  });

  it("refreshes a behind cached query when a nested React.lazy Suspense child mounts later", async () => {
    // S4: Views like Explore load subviews through nested Suspense after the page commits.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    let generationNow = "G0";
    let resolveChild: (module: { default: () => ReactElement }) => void = () => undefined;

    const LazyChild = lazy(
      () =>
        new Promise<{ default: () => ReactElement }>((resolve) => {
          resolveChild = resolve;
        }),
    );

    function ParentWithLazyChild() {
      return (
        <Suspense fallback={<p>loading child</p>}>
          <LazyChild />
        </Suspense>
      );
    }

    http.on("POST", "/api/v1/graphql", () =>
      jsonReply({ data: { label: generationNow }, extensions: { generation: generationNow } }),
    );

    start({
      seed: () => <Reading label="lazy-shared" testId="seed-shared" />,
      other: () => <Reading label="other" />,
      explore: ParentWithLazyChild,
    });

    await locate("tab-seed", "n-seed", { view: "seed", generation: "G0" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect(reads("lazy-shared")).toBe(1);

    await locate("tab-other", "n-other", { view: "other" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    generationNow = "G1";
    await host({ type: VAULT_EVENT_MESSAGE, event: "node.changed", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(200));
    expect(reads("lazy-shared")).toBe(1);

    // Mount Explore page first; its nested lazy child resolves later and reuses the stale cache entry.
    await locate("tab-explore", "n-explore", { view: "explore", generation: "G1" });
    await act(() => vi.advanceTimersByTimeAsync(250));
    expect(reads("lazy-shared")).toBe(1);

    await act(async () =>
      resolveChild({ default: () => <Reading label="lazy-shared" testId="lazy-child" /> }),
    );
    await act(() => vi.advanceTimersByTimeAsync(10));

    expect(reads("lazy-shared")).toBe(2);
    expect(screen.getByTestId("lazy-child").textContent).toBe("G1");
  });
});
