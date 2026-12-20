// @vitest-environment node

import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  recordResponse,
  responseGeneration,
  responseValidationGeneration,
  shareResponse,
  stampGeneration,
} from "./coverage";
import {
  EVENT_COALESCE_MS,
  EVENT_MAX_WAIT_MS,
  createFrameGeneration,
  type FrameGeneration,
} from "./generation";

type Request = {
  key: string;
  answer: (generation: string, validationGeneration?: string) => void;
};

let client: QueryClient;

let frame: FrameGeneration;

let requests: Request[];

let stops: Array<() => void>;

beforeEach(() => {
  vi.useFakeTimers();
  client = new QueryClient({
    defaultOptions: {
      queries: { staleTime: Infinity, retry: false, structuralSharing: shareResponse },
    },
  });
  frame = createFrameGeneration();
  requests = [];
  stops = [frame.attach(client), frame.stop];
});

afterEach(() => {
  for (const stop of stops) stop();
  client.clear();
  vi.useRealTimers();
});

// A server read that the test answers, at a generation it names.
function serverRead(key: string) {
  return new Promise<{
    data: { key: string };
    generation: string;
    validationGeneration?: string;
  }>((resolve) => {
    requests.push({
      key,
      answer: (generation, validationGeneration) => {
        const data = { key };
        recordResponse(
          data,
          validationGeneration === undefined
            ? { generation }
            : { generation, validationGeneration },
        );
        resolve(
          validationGeneration === undefined
            ? { data, generation }
            : { data, generation, validationGeneration },
        );
      },
    });
  });
}

/** Mount a visible query that reads through the frame's rule. */
function watch(key: string) {
  const observer = new QueryObserver(client, {
    queryKey: [key],
    queryFn: ({ signal }) => frame.read(() => serverRead(key), signal),
  });

  stops.push(observer.subscribe(() => undefined));

  return observer;
}

const pending = (key?: string) => requests.filter((request) => !key || request.key === key);

async function answer(key: string, generation: string, validationGeneration?: string) {
  const index = requests.findIndex((request) => request.key === key);
  const [request] = requests.splice(index, 1);
  request.answer(generation, validationGeneration);
  await vi.advanceTimersByTimeAsync(0);
}

const shown = (observer: { getCurrentResult: () => { data?: unknown } }) =>
  responseGeneration(observer.getCurrentResult().data);

const settle = () => vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

describe("the frame generation rule", () => {
  it("applies a response that arrives before its event, and the event changes nothing", async () => {
    const page = watch("a");
    await answer("a", "G1");
    frame.set("G1");
    await settle();

    expect(shown(page)).toBe("G1");
    expect(frame.current()).toBe("G1");
    expect(pending()).toHaveLength(0);
  });

  it("drops a response older than an event that arrived while it was out, and reads once more", async () => {
    frame.set("G0");
    await settle();
    const page = watch("a");
    frame.set("G1");
    await answer("a", "G0");

    expect(shown(page)).toBeUndefined();
    expect(pending()).toHaveLength(0);
    await settle();
    expect(pending("a")).toHaveLength(1);
    await answer("a", "G1");
    await settle();

    expect(shown(page)).toBe("G1");
    expect(pending()).toHaveLength(0);
  });

  it("refetches a sibling read at G0 once when a G1 response arrives before the G1 event", async () => {
    frame.set("G0");
    await settle();
    const sibling = watch("sibling");
    await answer("sibling", "G0");
    const page = watch("a");
    await answer("a", "G1");

    expect(frame.current()).toBe("G1");
    await settle();
    expect(pending("sibling")).toHaveLength(1);
    await answer("sibling", "G1");
    frame.set("G1");
    await settle();

    expect(shown(sibling)).toBe("G1");
    expect(shown(page)).toBe("G1");
    expect(pending()).toHaveLength(0);
  });

  it("refetches once a query without a generation that was in flight when the generation moved", async () => {
    const replies: Array<(data: { rows: string }) => void> = [];

    const observer = new QueryObserver(client, {
      queryKey: ["plain"],
      queryFn: () => new Promise<{ rows: string }>((resolve) => replies.push(resolve)),
    });

    stops.push(observer.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    frame.set("G1");
    replies[0]({ rows: "before G1" });
    await settle();
    expect(replies).toHaveLength(2);

    replies[1]({ rows: "after G1" });
    await settle();
    await settle();
    expect(replies).toHaveLength(2);
    expect(observer.getCurrentResult().data).toEqual({ rows: "after G1" });
  });

  it("applies two concurrent G1 responses with no refetch", async () => {
    frame.set("G0");
    await settle();
    const first = watch("a");
    const second = watch("b");
    await answer("a", "G1");
    await answer("b", "G1");
    await settle();

    expect([shown(first), shown(second)]).toEqual(["G1", "G1"]);
    expect(pending()).toHaveLength(0);
  });

  it("leaves the generation alone after a forced apply and checks that query once more", async () => {
    frame.set("G0");
    await settle();
    const page = watch("a");
    frame.set("G1");
    await answer("a", "G0");
    await settle();
    // The read after the drop applies whatever it gets.
    await answer("a", "G2");

    expect(shown(page)).toBe("G2");
    expect(frame.current()).toBe("G1");
    await settle();
    expect(pending("a")).toHaveLength(1);
    await answer("a", "G2");

    expect(frame.current()).toBe("G2");
    await settle();
    expect(pending()).toHaveLength(0);
  });

  it("renders a cold query under a steady write burst within the maximum wait", async () => {
    frame.set("G0");
    await settle();
    const page = watch("a");
    let generation = 0;
    const started = Date.now();

    // A write every 50 ms, each answered at the newest generation only after
    // the next write lands, so every first response is stale.
    while (shown(page) === undefined && Date.now() - started < 5 * EVENT_MAX_WAIT_MS) {
      generation += 1;
      frame.set(`G${generation}`);
      await vi.advanceTimersByTimeAsync(50);

      for (const request of pending("a")) await answer(request.key, `G${generation - 1}`);
    }

    expect(shown(page)).toBeDefined();
    expect(Date.now() - started).toBeLessThanOrEqual(EVENT_MAX_WAIT_MS + 100);
  });

  it("shows the final generation in every visible query after a burst stops", async () => {
    frame.set("G0");
    await settle();
    const pages = ["a", "b", "c"].map(watch);

    for (const key of ["a", "b", "c"]) await answer(key, "G0");

    for (let generation = 1; generation <= 12; generation += 1) {
      frame.set(`G${generation}`);
      await vi.advanceTimersByTimeAsync(40);

      // The server answers at whatever generation it had when the read began.
      for (const request of pending()) await answer(request.key, `G${generation - 1}`);
    }

    // Every remaining read, and the checks they lead to, answer at G12.
    for (let round = 0; round < 10; round += 1) {
      await settle();

      for (const request of pending()) await answer(request.key, "G12");
    }

    expect(pages.map(shown)).toEqual(["G12", "G12", "G12"]);
    await settle();
    expect(pending()).toHaveLength(0);
  });

  it("leaves a hidden query alone until it is shown, then refetches it once if it is behind", async () => {
    frame.set("G0");
    await settle();
    const page = watch("a");
    await answer("a", "G0");
    const hidden = new QueryObserver(client, { queryKey: ["hidden"] });
    client.setQueryData(["hidden"], () => {
      const data = { key: "hidden" };
      recordResponse(data, { generation: "G0" });

      return data;
    });

    frame.set("G1");
    await settle();
    expect(pending().map(({ key }) => key)).toEqual(["a"]);
    await answer("a", "G1");

    hidden.setOptions({
      queryKey: ["hidden"],
      queryFn: ({ signal }) => frame.read(() => serverRead("hidden"), signal),
    });
    stops.push(hidden.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    expect(pending().map(({ key }) => key)).toEqual(["hidden"]);
    expect(shown(page)).toBe("G1");
  });

  it("issues no reads when a page is shown again at an unchanged generation", async () => {
    frame.set("G0");
    await settle();

    const observer = new QueryObserver(client, {
      queryKey: ["a"],
      queryFn: ({ signal }) => frame.read(() => serverRead("a"), signal),
    });

    const hide = observer.subscribe(() => undefined);
    await answer("a", "G0");
    hide();
    stops.push(observer.subscribe(() => undefined));
    await settle();

    expect(pending()).toHaveLength(0);
  });

  it("inherits generation for composite queries returning objects or arrays without redundant refetches", async () => {
    let objectFetches = 0;

    const objectComposite = new QueryObserver(client, {
      queryKey: ["composite-object"],
      queryFn: async ({ signal }) => {
        objectFetches += 1;

        const [a, b] = await Promise.all([
          frame.read(() => serverRead("obj-a"), signal),
          frame.read(() => serverRead("obj-b"), signal),
        ]);

        return { a, b };
      },
    });

    stops.push(objectComposite.subscribe(() => undefined));

    let arrayFetches = 0;

    const arrayComposite = new QueryObserver(client, {
      queryKey: ["composite-array"],
      queryFn: async ({ signal }) => {
        arrayFetches += 1;

        const [a, b] = await Promise.all([
          frame.read(() => serverRead("arr-a"), signal),
          frame.read(() => serverRead("arr-b"), signal),
        ]);

        return [a, b];
      },
    });

    stops.push(arrayComposite.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    await answer("obj-a", "G1");
    await answer("obj-b", "G1");
    await answer("arr-a", "G1");
    await answer("arr-b", "G1");
    await settle();

    expect(shown(objectComposite)).toBe("G1");
    expect(shown(arrayComposite)).toBe("G1");
    expect(objectFetches).toBe(1);
    expect(arrayFetches).toBe(1);
    expect(pending()).toHaveLength(0);

    // The same generation arriving later triggers zero refetches.
    frame.set("G1");
    await settle();
    expect(objectFetches).toBe(1);
    expect(arrayFetches).toBe(1);
    expect(pending()).toHaveLength(0);
  });

  it("does not self-race on mount when a composite query transforms graphql output without stampGeneration", async () => {
    let fetches = 0;

    const observer = new QueryObserver(client, {
      queryKey: ["transformed"],
      queryFn: async ({ signal }) => {
        fetches += 1;
        const raw = await frame.read(() => serverRead("raw"), signal);

        return `transformed:${raw.key}`;
      },
    });

    stops.push(observer.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    await answer("raw", "G1");
    await settle();
    await settle();

    expect(frame.current()).toBe("G1");
    expect(observer.getCurrentResult().data).toBe("transformed:raw");
    expect(fetches).toBe(1);
    expect(pending()).toHaveLength(0);
  });

  it("returns undefined for mixed-generation composites and converges cleanly", async () => {
    const a0 = { key: "a" };
    const b1 = { key: "b" };
    recordResponse(a0, { generation: "G0" });
    recordResponse(b1, { generation: "G1" });
    expect(responseGeneration({ a: a0, b: b1 })).toBeUndefined();
    expect(responseGeneration([a0, b1])).toBeUndefined();

    // Depth-2 nesting and cycles are handled safely.
    const nested = { group: { a: a0, b: a0 } };
    expect(responseGeneration(nested)).toBe("G0");

    type Cyclic = { item: { key: string }; self?: Cyclic };

    const cyclic: Cyclic = { item: b1 };
    cyclic.self = cyclic;
    expect(responseGeneration(cyclic)).toBe("G1");

    // Live mixed-generation composite converges when the generation moves mid-fetch.
    frame.set("G0");
    await settle();

    let fetches = 0;

    const observer = new QueryObserver(client, {
      queryKey: ["mixed-live"],
      queryFn: async ({ signal }) => {
        fetches += 1;
        const a = await frame.read(() => serverRead("mix-a"), signal);
        const b = await frame.read(() => serverRead("mix-b"), signal);

        return { a, b };
      },
    });

    stops.push(observer.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    // First read finishes at G0; then G1 arrives before the second read finishes.
    await answer("mix-a", "G0");
    frame.set("G1");
    await answer("mix-b", "G1");

    expect(shown(observer)).toBeUndefined();
    await settle();
    expect(fetches).toBe(2);

    await answer("mix-a", "G1");
    await answer("mix-b", "G1");
    await settle();

    expect(shown(observer)).toBe("G1");
    expect(fetches).toBe(2);
    expect(pending()).toHaveLength(0);
  });

  it("supports stampGeneration for strings, descriptors, and source results", () => {
    const fromString = stampGeneration({ total: 3 }, "G1");
    expect(responseGeneration(fromString)).toBe("G1");
    expect(responseValidationGeneration(fromString)).toBeUndefined();

    const fromDescriptor = stampGeneration(
      { total: 5 },
      { generation: "G2", validationGeneration: "V2" },
    );

    expect(responseGeneration(fromDescriptor)).toBe("G2");
    expect(responseValidationGeneration(fromDescriptor)).toBe("V2");

    const sourceA = { items: [1] };
    const sourceB = { issueCount: 2 };
    recordResponse(sourceA, { generation: "G3" });
    recordResponse(sourceB, { generation: "G3", validationGeneration: "V3" });

    const fromArray = stampGeneration({ count: 1, issues: 2 }, [sourceA, sourceB]);
    expect(responseGeneration(fromArray)).toBe("G3");
    expect(responseValidationGeneration(fromArray)).toBe("V3");

    const fromObject = stampGeneration({ count: 1, issues: 2 }, { sourceA, sourceB });
    expect(responseGeneration(fromObject)).toBe("G3");
    expect(responseValidationGeneration(fromObject)).toBe("V3");

    const sourceC = { items: [2] };
    recordResponse(sourceC, { generation: "G4" });
    const fromMixed = stampGeneration({ count: 2 }, [sourceA, sourceC]);
    expect(responseGeneration(fromMixed)).toBeUndefined();

    // Structural sharing preserves validationGeneration and updates composite generations.
    const prev = { a: sourceA, b: sourceB };
    const nextA = { items: [1] };
    const nextB = { issueCount: 2 };
    recordResponse(nextA, { generation: "G5" });
    recordResponse(nextB, { generation: "G5", validationGeneration: "V5" });
    const shared = shareResponse(prev, { a: nextA, b: nextB });
    expect(shared).toBe(prev);
    expect(responseGeneration(shared)).toBe("G5");
    expect(responseValidationGeneration(shared)).toBe("V5");
  });

  it("refetches only validation-dependent queries when setValidation moves", async () => {
    frame.set("G1");
    await settle();

    const contentOnly = watch("content");
    const withValidation = watch("issues");

    let plainFetches = 0;

    const plain = new QueryObserver(client, {
      queryKey: ["plain-data"],
      queryFn: async () => {
        plainFetches += 1;

        return { ok: true };
      },
    });

    stops.push(plain.subscribe(() => undefined));

    const compositeWithValidation = new QueryObserver(client, {
      queryKey: ["composite-val"],
      queryFn: async ({ signal }) => {
        const [c, v] = await Promise.all([
          frame.read(() => serverRead("comp-c"), signal),
          frame.read(() => serverRead("comp-v"), signal),
        ]);

        return { c, v };
      },
    });

    stops.push(compositeWithValidation.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    await answer("content", "G1");
    await answer("issues", "G1", "V1");
    await answer("comp-c", "G1");
    await answer("comp-v", "G1", "V1");
    await settle();

    expect(frame.current()).toBe("G1");
    expect(frame.currentValidation()).toBe("V1");
    expect(responseValidationGeneration(contentOnly.getCurrentResult().data)).toBeUndefined();
    expect(responseValidationGeneration(withValidation.getCurrentResult().data)).toBe("V1");
    expect(responseValidationGeneration(compositeWithValidation.getCurrentResult().data)).toBe(
      "V1",
    );
    expect(plainFetches).toBe(1);

    // Moving validation generation refetches ONLY queries carrying validationGeneration !== V2.
    frame.setValidation("V2");
    await settle();

    expect(
      pending()
        .map(({ key }) => key)
        .sort(),
    ).toEqual(["comp-c", "comp-v", "issues"]);
    expect(pending("content")).toHaveLength(0);
    expect(plainFetches).toBe(1);

    await answer("issues", "G1", "V2");
    await answer("comp-c", "G1");
    await answer("comp-v", "G1", "V2");
    await settle();

    expect(responseValidationGeneration(withValidation.getCurrentResult().data)).toBe("V2");
    expect(responseValidationGeneration(compositeWithValidation.getCurrentResult().data)).toBe(
      "V2",
    );
    expect(pending()).toHaveLength(0);
    expect(plainFetches).toBe(1);
  });

  it("drops an in-flight response whose validationGeneration is stale without affecting content reads", async () => {
    frame.set("G1");
    frame.setValidation("V1");
    await settle();

    const content = watch("content");
    const issues = watch("issues");
    await vi.advanceTimersByTimeAsync(0);

    frame.setValidation("V2");

    // Content-only read is NOT dropped when validation moves.
    await answer("content", "G1");
    expect(shown(content)).toBe("G1");

    // Validation-bearing read at V1 IS dropped and re-read at V2.
    await answer("issues", "G1", "V1");
    expect(responseValidationGeneration(issues.getCurrentResult().data)).toBeUndefined();

    await settle();
    expect(pending().map(({ key }) => key)).toEqual(["issues"]);
    await answer("issues", "G1", "V2");
    await settle();

    expect(responseValidationGeneration(issues.getCurrentResult().data)).toBe("V2");
    expect(pending()).toHaveLength(0);
  });

  it("refetches a composite query that settled with conflicting validation generations", async () => {
    // S5: Composite reads answered at V1 and V2 must not stay mounted with mixed data.
    const composite = new QueryObserver(client, {
      queryKey: ["composite-mixed-v"],
      queryFn: async ({ signal }) => {
        const [a, b] = await Promise.all([
          frame.read(() => serverRead("mix-a"), signal),
          frame.read(() => serverRead("mix-b"), signal),
        ]);

        return { a, b };
      },
    });

    stops.push(composite.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    // First read settles at V1; second read observes V2 while currentValidation is V1,
    // drops once, then returns V2 so the composite settles with mixed { V1, V2 }.
    await answer("mix-a", "G1", "V1");
    await answer("mix-b", "G1", "V2");
    await settle();
    expect(pending().map(({ key }) => key)).toEqual(["mix-b"]);

    await answer("mix-b", "G1", "V2");
    // Now composite settled with mixed { a: V1, b: V2 }; must schedule a converging refetch
    // even before any external validate.changed event arrives.
    await settle();

    expect(
      pending()
        .map(({ key }) => key)
        .sort(),
    ).toEqual(["mix-a", "mix-b"]);

    await answer("mix-a", "G1", "V2");
    await answer("mix-b", "G1", "V2");
    await settle();

    expect(responseValidationGeneration(composite.getCurrentResult().data)).toBe("V2");
    expect(pending()).toHaveLength(0);
  });

  it("preserves validation conflict flags through shareResponse on equal-payload refetches", async () => {
    // S5 follow-up: After an initial V0 mount, a validation refresh that returns
    // equal payloads at mixed V1 and V2 must preserve the conflict flag through
    // shareResponse and schedule a converging refetch.
    const composite = new QueryObserver(client, {
      queryKey: ["composite-equal-mixed-v"],
      queryFn: async ({ signal }) => {
        const [a, b] = await Promise.all([
          frame.read(() => serverRead("eq-a"), signal),
          frame.read(() => serverRead("eq-b"), signal),
        ]);

        return { a, b };
      },
    });

    stops.push(composite.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    await answer("eq-a", "G1", "V0");
    await answer("eq-b", "G1", "V0");
    await settle();
    expect(responseValidationGeneration(composite.getCurrentResult().data)).toBe("V0");

    // Validation moves to V1, triggering a refetch whose payloads equal the V0 data.
    frame.setValidation("V1");
    await settle();
    expect(
      pending()
        .map(({ key }) => key)
        .sort(),
    ).toEqual(["eq-a", "eq-b"]);

    // eq-a answers V1, eq-b answers V2 (moving currentValidation to V2);
    // composite settles with equal payload shapes { a: V1, b: V2 }.
    await answer("eq-a", "G1", "V1");
    await answer("eq-b", "G1", "V2");
    await settle();

    // shareResponse must retain the conflict flag so the query schedules a converging refetch.
    expect(
      pending()
        .map(({ key }) => key)
        .sort(),
    ).toEqual(["eq-a", "eq-b"]);

    await answer("eq-a", "G1", "V2");
    await answer("eq-b", "G1", "V2");
    await settle();

    expect(responseValidationGeneration(composite.getCurrentResult().data)).toBe("V2");
    expect(pending()).toHaveLength(0);
  });

  it("does not loop indefinitely when a validation-triggered refresh fails", async () => {
    // S6: A failed refresh retains stale stamped data and must not reschedule itself.
    let attempts = 0;

    const observer = new QueryObserver(client, {
      queryKey: ["failing-refresh"],
      queryFn: async ({ signal }) => {
        attempts += 1;

        if (attempts > 1) throw new Error("server unavailable");

        return frame.read(() => serverRead("fail-v"), signal);
      },
    });

    stops.push(observer.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);

    await answer("fail-v", "G1", "V1");
    await settle();
    expect(attempts).toBe(1);
    expect(responseValidationGeneration(observer.getCurrentResult().data)).toBe("V1");

    frame.setValidation("V2");
    await settle();
    await vi.advanceTimersByTimeAsync(1000);

    expect(attempts).toBe(2);
    expect(observer.getCurrentResult().isError).toBe(true);
  });

  it("withholds inherited generation when an array exceeds the inspection limit", () => {
    // S9: 32 G1 items followed by a 33rd G2 item must not inherit G1.
    const items: Array<{ idx: number }> = [];

    for (let i = 0; i < 32; i += 1) {
      const item = { idx: i };
      recordResponse(item, { generation: "G1", validationGeneration: "V1" });
      items.push(item);
    }

    const tail = { idx: 32 };
    recordResponse(tail, { generation: "G2", validationGeneration: "V2" });
    items.push(tail);

    expect(responseGeneration(items)).toBeUndefined();
    expect(responseValidationGeneration(items)).toBeUndefined();
  });

  it("flushes isolated committed content immediately from idle without being postponed by a validation burst", async () => {
    frame.set("G0");
    frame.setValidation("V0");
    await settle();

    const content = watch("content");
    const issues = watch("issues");
    await vi.advanceTimersByTimeAsync(0);
    await answer("content", "G0");
    await answer("issues", "G0", "V0");
    await settle();

    // Idle > EVENT_COALESCE_MS, then a committed edit arrives alongside a validation burst.
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);
    frame.set("G1");
    frame.setValidation("V1");
    await vi.advanceTimersByTimeAsync(0);

    // Content starts fetching on the leading edge without waiting for EVENT_COALESCE_MS.
    expect(pending("content")).toHaveLength(1);
    expect(pending("issues")).toHaveLength(1);

    await answer("content", "G1");
    expect(shown(content)).toBe("G1");

    // Ongoing validation burst coalesces on its own channel and converges after stopping.
    await answer("issues", "G1", "V1");
    await vi.advanceTimersByTimeAsync(50);
    frame.setValidation("V2");
    await vi.advanceTimersByTimeAsync(50);
    frame.setValidation("V3");
    await vi.advanceTimersByTimeAsync(50);
    expect(pending("content")).toHaveLength(0);
    expect(pending("issues")).toHaveLength(0);

    await settle();
    expect(pending("issues")).toHaveLength(1);
    expect(pending("content")).toHaveLength(0);
    await answer("issues", "G1", "V3");
    await settle();

    expect(shown(content)).toBe("G1");
    expect(responseValidationGeneration(issues.getCurrentResult().data)).toBe("V3");
    expect(pending()).toHaveLength(0);
  });

  it("prevents a validation burst from postponing a coalesced content refetch or stale-read retry", async () => {
    frame.set("G0");
    frame.setValidation("V0");
    await settle();

    const content = watch("content");
    await vi.advanceTimersByTimeAsync(0);
    await answer("content", "G0");
    await settle();

    // Move content to G1 (leading flush starts refetch), then move to G2 before G1 answers
    // so content drops G1 and waits on the content coalesce window.
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);
    frame.set("G1");
    await vi.advanceTimersByTimeAsync(0);
    expect(pending("content")).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(20);
    frame.set("G2");
    await answer("content", "G1");
    expect(pending("content")).toHaveLength(0);

    // Fire a validation burst every 50 ms across the content coalesce window.
    for (let step = 1; step <= 3; step += 1) {
      await vi.advanceTimersByTimeAsync(50);
      frame.setValidation(`V${step}`);
    }

    // Content still flushes at EVENT_COALESCE_MS (150 ms) after G2, unpostponed by validation.
    expect(pending("content")).toHaveLength(1);
    await answer("content", "G2");
    expect(shown(content)).toBe("G2");
    await settle();
    expect(pending()).toHaveLength(0);
  });

  it("coalesces rapid content bursts after a leading-edge flush and respects max wait", async () => {
    frame.set("G0");
    await settle();

    const page = watch("a");
    await vi.advanceTimersByTimeAsync(0);
    await answer("a", "G0");
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    // Leading-edge flush for G1, answered quickly before the burst continues.
    frame.set("G1");
    await vi.advanceTimersByTimeAsync(0);
    expect(pending("a")).toHaveLength(1);
    await answer("a", "G1");
    expect(shown(page)).toBe("G1");

    // Rapid burst G2..G6 spaced 50 ms apart coalesces into one refetch after quiet.
    for (let g = 2; g <= 6; g += 1) {
      await vi.advanceTimersByTimeAsync(50);
      frame.set(`G${g}`);
      expect(pending("a")).toHaveLength(0);
    }

    await settle();
    expect(pending("a")).toHaveLength(1);
    await answer("a", "G6");
    expect(shown(page)).toBe("G6");

    // A sustained burst past EVENT_MAX_WAIT_MS still flushes on time and finishes at the last write.
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);
    frame.set("G7");
    await vi.advanceTimersByTimeAsync(0);
    await answer("a", "G7");

    let flushes = 0;

    for (let g = 8; g <= 32; g += 1) {
      await vi.advanceTimersByTimeAsync(50);
      frame.set(`G${g}`);

      if (pending("a").length > 0) {
        flushes += 1;
        await answer("a", `G${g}`);
      }
    }

    expect(flushes).toBeGreaterThanOrEqual(1);
    await settle();

    for (const request of pending("a")) await answer(request.key, "G32");
    await settle();

    expect(shown(page)).toBe("G32");
    expect(pending()).toHaveLength(0);
  });

  it("handles aborted stale waits, rejected content refetches, and reuse after stop", async () => {
    frame.set("G0");
    await settle();

    // 1. Aborting while waiting on nextBatch rejects without issuing a second fetch.
    const controller = new AbortController();
    let reads = 0;

    let releaseFirst = () => undefined;

    const readPromise = frame.read(async () => {
      reads += 1;

      if (reads === 1) {
        await new Promise<void>((resolve) => {
          releaseFirst = () => {
            resolve();

            return undefined;
          };
        });
      }

      return { data: { ok: true }, generation: "G0" };
    }, controller.signal);

    frame.set("G1");
    await vi.advanceTimersByTimeAsync(0);
    releaseFirst();
    await vi.advanceTimersByTimeAsync(0);
    controller.abort(new DOMException("Cancelled", "AbortError"));

    await expect(readPromise).rejects.toMatchObject({ name: "AbortError" });
    await settle();
    expect(reads).toBe(1);

    // 2. A failing content refetch does not retry in a loop.
    let attempts = 0;

    const failing = new QueryObserver(client, {
      queryKey: ["failing-content"],
      queryFn: async ({ signal }) => {
        attempts += 1;

        if (attempts > 1) throw new Error("network failure");

        return frame.read(() => serverRead("fail-c"), signal);
      },
    });

    stops.push(failing.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);
    await answer("fail-c", "G1");
    await settle();

    frame.set("G2");
    await vi.advanceTimersByTimeAsync(EVENT_MAX_WAIT_MS);
    expect(attempts).toBe(2);
    expect(failing.getCurrentResult().isError).toBe(true);

    // 3. stop() cancels pending flushes without permanently poisoning the instance.
    const recoverable = watch("rec");
    await vi.advanceTimersByTimeAsync(0);
    await answer("rec", "G2");
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    frame.set("G3");
    frame.stop();
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);
    expect(pending("rec")).toHaveLength(0);

    frame.set("G4");
    await vi.advanceTimersByTimeAsync(0);
    expect(pending("rec")).toHaveLength(1);
    await answer("rec", "G4");
    expect(shown(recoverable)).toBe("G4");
  });

  it("refreshes content immediately on resync even when validation moves in the same turn", async () => {
    frame.set("G0");
    frame.setValidation("V0");
    await settle();

    const content = watch("content");
    const issues = watch("issues");
    await vi.advanceTimersByTimeAsync(0);
    await answer("content", "G0");
    await answer("issues", "G0", "V0");
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    // Resync announces both new content and validation generations together.
    frame.set("G2");
    frame.setValidation("V2");
    await vi.advanceTimersByTimeAsync(0);

    expect(pending("content")).toHaveLength(1);
    await answer("content", "G2");
    expect(shown(content)).toBe("G2");

    await settle();

    for (const request of pending("issues")) await answer(request.key, "G2", "V2");
    await settle();

    expect(responseValidationGeneration(issues.getCurrentResult().data)).toBe("V2");
    expect(pending()).toHaveLength(0);
  });

  it("wakes a validation-stale retry immediately when committed content advances during a validation burst", async () => {
    // S1: A mixed content+validation query waiting on validationChannel remains
    // fetching when G1 arrives; waking it on the content flush keeps validation
    // bursts from postponing committed content while preserving the single-retry rule.
    frame.set("G0");
    frame.setValidation("V0");
    await settle();

    const mixed = watch("mixed");
    await vi.advanceTimersByTimeAsync(0);

    // V1 moves while the mixed query is in flight, so (G0, V0) drops into validationChannel.wait().
    frame.setValidation("V1");
    await answer("mixed", "G0", "V0");
    expect(shown(mixed)).toBeUndefined();
    expect(pending("mixed")).toHaveLength(0);

    // Wait > EVENT_COALESCE_MS from the last content flush while keeping validation busy.
    await vi.advanceTimersByTimeAsync(60);
    frame.setValidation("V2");
    await vi.advanceTimersByTimeAsync(60);
    frame.setValidation("V3");
    await vi.advanceTimersByTimeAsync(60);
    expect(pending("mixed")).toHaveLength(0);

    // Committed content G1 arrives alongside continuing validation churn.
    frame.set("G1");
    frame.setValidation("V4");
    await vi.advanceTimersByTimeAsync(0);

    // Mixed retry wakes on the content flush immediately without waiting for V4's debounce.
    expect(pending("mixed")).toHaveLength(1);
    await answer("mixed", "G1", "V3");
    expect(shown(mixed)).toBe("G1");

    // Validation still converges to V4 once the validation burst stops.
    await settle();
    expect(pending("mixed")).toHaveLength(1);
    await answer("mixed", "G1", "V4");
    await settle();

    expect(shown(mixed)).toBe("G1");
    expect(responseValidationGeneration(mixed.getCurrentResult().data)).toBe("V4");
    expect(pending()).toHaveLength(0);
  });

  it("gives content priority when validation advances before a behind-content G1 mixed response arrives", async () => {
    // S1 follow-up: A mixed content+validation query (like group records selecting
    // issueCount) refreshes from G0 to G1; V1 arrives before the G1/V0 response
    // returns, followed by a validation burst V2..V5. Its single retry must wait
    // on the content channel so validation churn cannot leave G0 visible for 1 s.
    frame.set("G0");
    frame.setValidation("V0");
    await settle();

    const mixed = watch("mixed-g1");
    await vi.advanceTimersByTimeAsync(0);
    await answer("mixed-g1", "G0", "V0");
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    // G1 triggers a leading-edge refresh for the behind mixed query.
    frame.set("G1");
    await vi.advanceTimersByTimeAsync(0);
    expect(pending("mixed-g1")).toHaveLength(1);

    // Validation advances to V1 while the G1 fetch is still in flight; G1/V0 arrives and drops.
    await vi.advanceTimersByTimeAsync(20);
    frame.setValidation("V1");
    await answer("mixed-g1", "G1", "V0");
    expect(shown(mixed)).toBe("G0");
    expect(pending("mixed-g1")).toHaveLength(0);

    // Sustained validation burst every 50 ms must not postpone the content-priority retry.
    for (let step = 2; step <= 4; step += 1) {
      await vi.advanceTimersByTimeAsync(50);
      frame.setValidation(`V${step}`);
    }

    // Retry fires at EVENT_COALESCE_MS (150 ms) after drop instead of waiting up to 1,000 ms.
    expect(pending("mixed-g1")).toHaveLength(1);
    await answer("mixed-g1", "G1", "V3");
    expect(shown(mixed)).toBe("G1");

    // Validation still converges to V4 once the validation burst stops.
    await settle();
    expect(pending("mixed-g1")).toHaveLength(1);
    await answer("mixed-g1", "G1", "V4");
    await settle();

    expect(shown(mixed)).toBe("G1");
    expect(responseValidationGeneration(mixed.getCurrentResult().data)).toBe("V4");
    expect(pending()).toHaveLength(0);
  });

  it("gives content priority when validation starts a behind-content fetch across overlapping timers", async () => {
    // S1 overlapping timers: G1 settles at 0 ms, V1 arrives at 10 ms (timer at 160 ms),
    // G2 arrives at 40 ms (timer at 190 ms). Validation initiates the mixed fetch at 160 ms
    // while it is already behind G2, content skips it at 190 ms, V2 lands at 200 ms, and
    // G2/V1 returns at 210 ms; its retry must stay on the content channel despite V3..V5.
    frame.set("G0");
    frame.setValidation("V0");
    await settle();

    const mixed = watch("overlap");
    await vi.advanceTimersByTimeAsync(0);
    await answer("overlap", "G0", "V0");
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    // t = 0: G1 flushes on the leading edge and settles at (G1, V0).
    frame.set("G1");
    await vi.advanceTimersByTimeAsync(0);
    await answer("overlap", "G1", "V0");
    expect(shown(mixed)).toBe("G1");

    // t = 10: V1 schedules validation timer for t = 160.
    await vi.advanceTimersByTimeAsync(10);
    frame.setValidation("V1");

    // t = 40: G2 schedules content timer for t = 190 (inside G1's 150 ms burst window).
    await vi.advanceTimersByTimeAsync(30);
    frame.set("G2");

    // t = 160: validation timer fires first and starts the behind-content mixed fetch.
    await vi.advanceTimersByTimeAsync(120);
    expect(pending("overlap")).toHaveLength(1);

    // t = 190: content timer fires while mixed is fetching, then t = 200: V2 arrives.
    await vi.advanceTimersByTimeAsync(40);
    frame.setValidation("V2");

    // t = 210: G2/V1 arrives and drops as validation-stale, waiting on the content channel.
    await vi.advanceTimersByTimeAsync(10);
    await answer("overlap", "G2", "V1");
    expect(shown(mixed)).toBe("G1");
    expect(pending("overlap")).toHaveLength(0);

    // Sustained validation burst V3..V5 every 50 ms must not postpone the G2 retry past 360 ms.
    for (let step = 3; step <= 5; step += 1) {
      await vi.advanceTimersByTimeAsync(50);
      frame.setValidation(`V${step}`);
    }

    expect(pending("overlap")).toHaveLength(1);
    await answer("overlap", "G2", "V4");
    expect(shown(mixed)).toBe("G2");

    // Validation still converges to V5 after the burst stops.
    await settle();
    expect(pending("overlap")).toHaveLength(1);
    await answer("overlap", "G2", "V5");
    await settle();

    expect(shown(mixed)).toBe("G2");
    expect(responseValidationGeneration(mixed.getCurrentResult().data)).toBe("V5");
    expect(pending()).toHaveLength(0);
  });

  it("retries a failed pre-move racing fetch once for the new generation without looping on repeated failure", async () => {
    // S2: A G0-stamped query already fetching when G1 arrives misses the leading
    // flush; if that pre-G1 fetch rejects, it catches up once for G1 and stops if G1 also fails.
    frame.set("G0");
    await settle();

    let attempts = 0;

    let rejectPreMove: ((error: Error) => void) | undefined;

    let shouldFailCatchUp = false;

    const observer = new QueryObserver(client, {
      queryKey: ["racing-reject"],
      queryFn: async ({ signal }) => {
        attempts += 1;

        if (attempts === 1) return frame.read(() => serverRead("race-r"), signal);

        if (attempts === 2) {
          return new Promise<never>((_, reject) => {
            rejectPreMove = reject;
          });
        }

        if (shouldFailCatchUp) throw new Error("still unavailable");

        return frame.read(() => serverRead("race-r"), signal);
      },
    });

    stops.push(observer.subscribe(() => undefined));
    await vi.advanceTimersByTimeAsync(0);
    await answer("race-r", "G0");
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);

    // Start a pre-G1 refetch, then move to G1 (leading flush runs while fetch is in flight).
    void observer.refetch();
    await vi.advanceTimersByTimeAsync(0);
    expect(attempts).toBe(2);

    frame.set("G1");
    await vi.advanceTimersByTimeAsync(0);

    // Pre-G1 fetch rejects -> schedules one catch-up for G1.
    rejectPreMove?.(new Error("transient pre-G1 failure"));
    await settle();
    expect(attempts).toBe(3);
    expect(pending("race-r")).toHaveLength(1);
    await answer("race-r", "G1");
    expect(shown(observer)).toBe("G1");

    // If the catch-up itself rejects, it must NOT loop (even when options update on re-render).
    await vi.advanceTimersByTimeAsync(EVENT_COALESCE_MS);
    attempts = 1;
    shouldFailCatchUp = true;
    void observer.refetch();
    await vi.advanceTimersByTimeAsync(0);
    frame.set("G2");
    await vi.advanceTimersByTimeAsync(0);
    rejectPreMove?.(new Error("pre-G2 failure"));
    await settle();
    expect(attempts).toBe(3);

    observer.setOptions({
      queryKey: ["racing-reject"],
      queryFn: async () => {
        attempts += 1;
        throw new Error("should not loop");
      },
    });
    await vi.advanceTimersByTimeAsync(EVENT_MAX_WAIT_MS);
    expect(attempts).toBe(3);
    expect(observer.getCurrentResult().isError).toBe(true);
  });
});
