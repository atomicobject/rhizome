import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { OntologyEditOp, OntologyEditSessionResponse } from "../api/types";
import { STAGE_OPS_MESSAGE, STAGE_RESULT_MESSAGE } from "../lib/customViewMessages";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { isServiceRequest, runServiceRequest, viewRequest } from "../views/viewBridge";
import { readStoredSnapshot } from "./editing/editSessionState";
import { OntologyEditSessionProvider, useOntologyEditSession } from "./useOntologyEditSession";

const http = withFakeFetch();

const NOW = "2026-12-28T00:00:00Z";

function sessionResponse(
  overrides: Partial<OntologyEditSessionResponse> = {},
): OntologyEditSessionResponse {
  return {
    sessionId: "edit-1",
    revision: 1,
    status: "dirty",
    ops: [],
    baseFingerprints: {},
    baseDocuments: [],
    hasUncommittedChanges: true,
    createdAt: NOW,
    updatedAt: NOW,
    ...overrides,
  };
}

function wrapper({ children }: PropsWithChildren) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });

  return (
    <QueryClientProvider client={client}>
      <OntologyEditSessionProvider vaultKey="/batch-vault">{children}</OntologyEditSessionProvider>
    </QueryClientProvider>
  );
}

describe("useOntologyEditSession distinct ID-less batches", () => {
  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  it("sends both ID-less setFrontmatter ops from a custom-view stage and recovers them after a lost create reply", async () => {
    const ops: OntologyEditOp[] = [
      { kind: "setFrontmatter", path: "p.md", property: "status", value: "draft" },
      { kind: "setFrontmatter", path: "p.md", property: "color", value: "red" },
    ];

    let createdSessionId = "";
    let createdRequestId = "";
    let serverOps: OntologyEditOp[] = [];

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      createdSessionId = parsed.sessionId;
      createdRequestId = parsed.requestId;
      serverOps = parsed.ops;

      // Simulate the server accepting create while the HTTP reply is lost.
      throw new TypeError("Failed to fetch");
    });

    const first = renderHook(() => useOntologyEditSession(), { wrapper });

    const parsedRequest = viewRequest(
      { type: STAGE_OPS_MESSAGE, requestId: "view-stage-1", ops },
      [],
    );

    expect(parsedRequest && isServiceRequest(parsedRequest)).toBe(true);
    const reply = vi.fn();
    let stageSettled!: Promise<void>;
    await act(async () => {
      if (parsedRequest && isServiceRequest(parsedRequest)) {
        runServiceRequest(
          parsedRequest,
          {
            session: first.result.current.session,
            readLifecycle: first.result.current.readLifecycle,
            onOpenNote: vi.fn(),
            onStageOps: (batch) => {
              const pending = first.result.current.stageOps(batch);
              stageSettled = pending.then(
                () => undefined,
                () => undefined,
              );

              return pending.then(() => undefined);
            },
          },
          reply,
        );
      }

      await stageSettled;
    });
    await waitFor(() => expect(reply).toHaveBeenCalledTimes(1));

    expect(reply).toHaveBeenCalledWith(
      expect.objectContaining({ type: STAGE_RESULT_MESSAGE, requestId: "view-stage-1" }),
    );
    expect(serverOps).toHaveLength(2);
    expect(serverOps.map((op) => [op.property, op.value])).toEqual([
      ["status", "draft"],
      ["color", "red"],
    ]);
    expect(new Set(serverOps.map((op) => op.id)).size).toBe(2);
    expect(readStoredSnapshot("/batch-vault")?.ops).toEqual(serverOps);
    first.unmount();

    const api = `/api/v1/edit-sessions/${createdSessionId}`;
    http.json("POST", `${api}/preview`, {
      ...sessionResponse({
        sessionId: createdSessionId,
        revision: 1,
        createRequestId: createdRequestId,
        sessionWitness: "witness-1",
        ops: serverOps,
      }),
    });
    http.json("POST", `${api}/commit`, {
      ...sessionResponse({
        sessionId: createdSessionId,
        revision: 2,
        committedWitness: "witness-1",
        sessionWitness: "witness-2",
        outcome: "committed",
        ops: [],
        hasUncommittedChanges: false,
      }),
    });

    const reloaded = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(reloaded.result.current.busy).toBe(false));

    expect(reloaded.result.current.error).toBeNull();
    expect(reloaded.result.current.unacknowledged).toBe(false);
    expect(reloaded.result.current.session?.ops).toEqual(serverOps);

    await act(async () => {
      await reloaded.result.current.commit();
    });

    const commitBody = JSON.parse(http.requests("POST", `${api}/commit`)[0]?.body || "{}");
    expect(commitBody.snapshot.ops).toEqual(serverOps);
    expect(reloaded.result.current.session).toBeNull();
  });

  it("sends two ID-less addEmbeddedNode ops on one collection and retains both across repair overlap", async () => {
    const ops: OntologyEditOp[] = [
      {
        kind: "addEmbeddedNode",
        path: "specs/spec.md#Stories",
        collection: "stories",
        heading: "Story A",
        body: "status:: TODO",
        blockId: "story-a",
      },
      {
        kind: "addEmbeddedNode",
        path: "specs/spec.md#Stories",
        collection: "stories",
        heading: "Story B",
        body: "status:: TODO",
        blockId: "story-b",
      },
    ];

    let attempt = 0;
    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      attempt += 1;
      const parsed = JSON.parse(body || "{}");

      if (attempt === 1) {
        return jsonReply({ error: "A repair is applying.", code: "REPAIR_MANUAL_OVERLAP" }, 503);
      }

      return jsonReply(
        sessionResponse({
          sessionId: parsed.sessionId,
          revision: 1,
          createRequestId: parsed.requestId,
          sessionWitness: "w1",
          ops: parsed.ops,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await expect(result.current.stageOps(ops)).rejects.toMatchObject({
        code: "REPAIR_MANUAL_OVERLAP",
      });
    });

    expect(result.current.session?.ops).toHaveLength(2);
    expect(result.current.session?.ops?.map((op) => op.heading)).toEqual(["Story A", "Story B"]);

    const sessionId = result.current.session!.sessionId;
    http.json("POST", `/api/v1/edit-sessions/${sessionId}/preview`, {
      ...sessionResponse({
        sessionId,
        revision: 1,
        status: "clean",
        sessionWitness: "w0",
        ops: [],
        hasUncommittedChanges: false,
      }),
    });
    http.on("POST", `/api/v1/edit-sessions/${sessionId}/stage`, ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      return jsonReply(
        sessionResponse({
          sessionId,
          revision: 2,
          sessionWitness: "w2",
          ops: parsed.ops,
        }),
      );
    });
    http.json("POST", `/api/v1/edit-sessions/${sessionId}/commit`, {
      ...sessionResponse({
        sessionId,
        revision: 3,
        committedWitness: "w2",
        sessionWitness: "w3",
        outcome: "committed",
        ops: [],
        hasUncommittedChanges: false,
      }),
    });

    await act(async () => {
      await result.current.commit();
    });

    const flushed = JSON.parse(
      http.requests("POST", `/api/v1/edit-sessions/${sessionId}/stage`)[0]?.body || "{}",
    );

    expect(flushed.ops.map((op: OntologyEditOp) => [op.heading, op.blockId])).toEqual([
      ["Story A", "story-a"],
      ["Story B", "story-b"],
    ]);
    expect(result.current.session).toBeNull();
  });

  it("keeps stable IDs when a queued ID-less batch retries after an earlier refused create", async () => {
    const bad: OntologyEditOp = {
      id: "bad-cell",
      kind: "setField",
      path: "notes/bad.md",
      field: "status",
      value: "invalid",
    };

    const frontmatterBatch: OntologyEditOp[] = [
      { kind: "setFrontmatter", path: "p.md", property: "status", value: "draft" },
      { kind: "setFrontmatter", path: "p.md", property: "color", value: "red" },
    ];

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.id === bad.id)) {
        return jsonReply({ error: "invalid edit", code: "BAD_REQUEST" }, 400);
      }

      return jsonReply(
        sessionResponse({
          sessionId: parsed.sessionId,
          revision: 1,
          createRequestId: parsed.requestId,
          sessionWitness: "w1",
          ops: parsed.ops,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      const first = result.current.stageOps([bad]);
      const second = result.current.stageOps(frontmatterBatch);
      await expect(first).rejects.toThrow("invalid edit");
      await second;
    });

    const creates = http
      .requests("POST", "/api/v1/edit-sessions")
      .map((req) => JSON.parse(req.body || "{}"));

    expect(creates).toHaveLength(2);
    expect(creates[1].ops.map((op: OntologyEditOp) => [op.property, op.value])).toEqual([
      ["status", "draft"],
      ["color", "red"],
    ]);
    expect(result.current.session?.ops).toEqual(creates[1].ops);
    expect(result.current.unacknowledged).toBe(false);
  });

  it("keeps a concurrent ID-less setFrontmatter staged during Save and publishes mixed batches in order", async () => {
    const initial: OntologyEditOp[] = [
      { kind: "setField", path: "p.md", field: "state", value: "one" },
      { kind: "setFrontmatter", path: "p.md", property: "state", value: "two" },
      { kind: "setField", path: "p.md", field: "state", value: "three" },
    ];

    const duringCommit: OntologyEditOp = {
      kind: "setFrontmatter",
      path: "p.md",
      property: "color",
      value: "red",
    };

    const commitReply = deferredReply<OntologyEditSessionResponse>();

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      return jsonReply(
        sessionResponse({
          sessionId: parsed.sessionId,
          revision: 1,
          createRequestId: parsed.requestId,
          sessionWitness: "w1",
          ops: parsed.ops,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps(initial);
    });

    const created = JSON.parse(http.requests("POST", "/api/v1/edit-sessions")[0]?.body || "{}");
    expect(created.ops.map((op: OntologyEditOp) => [op.kind, op.value])).toEqual([
      ["setFrontmatter", "two"],
      ["setField", "three"],
    ]);

    const sessionId = created.sessionId;
    http.on("POST", `/api/v1/edit-sessions/${sessionId}/commit`, () => commitReply.promise);
    http.on("POST", `/api/v1/edit-sessions/${sessionId}/stage`, ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      return jsonReply(
        sessionResponse({
          sessionId,
          revision: 3,
          sessionWitness: "w3",
          ops: parsed.ops,
        }),
      );
    });

    let committing!: Promise<OntologyEditSessionResponse | null>;
    let followUp!: Promise<OntologyEditSessionResponse | null>;
    act(() => {
      committing = result.current.commit();
      followUp = result.current.stageOps([duringCommit]);
    });

    await act(async () => {
      commitReply.resolve(
        sessionResponse({
          sessionId,
          revision: 2,
          committedWitness: "w1",
          sessionWitness: "w2",
          outcome: "committed",
          ops: [],
          hasUncommittedChanges: false,
        }),
      );
      await committing;
      await followUp;
    });

    expect(result.current.session?.ops).toHaveLength(1);
    expect(result.current.session?.ops?.[0]).toMatchObject({
      kind: "setFrontmatter",
      path: "p.md",
      property: "color",
      value: "red",
    });
  });

  it("keeps unchanged edit order across an unrelated refusal and commits that order", async () => {
    const fieldAliases: OntologyEditOp = {
      kind: "setField",
      path: "p.md",
      field: "aliases",
      values: ["a"],
    };

    const aliasB: OntologyEditOp = { kind: "appendAlias", path: "p.md", value: "b" };

    const badOther: OntologyEditOp = {
      kind: "setField",
      path: "other.md",
      field: "x",
      value: "bad",
    };

    const goodOther: OntologyEditOp = {
      kind: "setField",
      path: "other.md",
      field: "x",
      value: "good",
    };

    let revision = 0;
    let serverOps: OntologyEditOp[] = [];
    let sessionId = "";

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      sessionId = parsed.sessionId;
      revision = 1;
      serverOps = parsed.ops;

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          createRequestId: parsed.requestId,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([fieldAliases, aliasB]);
    });

    const api = `/api/v1/edit-sessions/${sessionId}`;
    http.on("POST", `${api}/stage`, ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "bad")) {
        return jsonReply({ error: "invalid", code: "BAD_REQUEST" }, 400);
      }

      serverOps = parsed.replace ? parsed.ops : [...serverOps, ...parsed.ops];
      revision += 1;

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });
    http.json("POST", `${api}/commit`, {
      ...sessionResponse({
        sessionId,
        revision: 3,
        committedWitness: "w2",
        sessionWitness: "w3",
        outcome: "committed",
        ops: [],
        hasUncommittedChanges: false,
      }),
    });

    await act(async () => {
      await expect(result.current.stageOps([badOther])).rejects.toThrow("invalid");
    });

    expect(result.current.session?.ops?.map((op) => op.kind)).toEqual(["setField", "appendAlias"]);

    await act(async () => {
      await result.current.stageOps([goodOther]);
      await result.current.commit();
    });

    const committed = JSON.parse(http.requests("POST", `${api}/commit`)[0]?.body || "{}");
    expect(committed.snapshot.ops.map((op: OntologyEditOp) => op.kind)).toEqual([
      "setField",
      "appendAlias",
      "setField",
    ]);
  });

  it("keeps unchanged edit order when replacing a later explicit-ID frontmatter edit is refused", async () => {
    const fieldAliases: OntologyEditOp = {
      kind: "setField",
      path: "p.md",
      field: "aliases",
      values: ["a"],
    };

    const fmInitial: OntologyEditOp = {
      id: "F",
      kind: "setFrontmatter",
      path: "p.md",
      property: "aliases",
      values: ["b"],
    };

    const fmRefused: OntologyEditOp = { ...fmInitial, values: ["bad"] };

    let revision = 0;
    let serverOps: OntologyEditOp[] = [];
    let sessionId = "";

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      sessionId = parsed.sessionId;
      revision = 1;
      serverOps = parsed.ops;

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          createRequestId: parsed.requestId,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([fieldAliases, fmInitial]);
    });

    const api = `/api/v1/edit-sessions/${sessionId}`;
    http.on("POST", `${api}/stage`, () =>
      jsonReply({ error: "invalid frontmatter", code: "BAD_REQUEST" }, 400),
    );
    http.json("POST", `${api}/commit`, {
      ...sessionResponse({
        sessionId,
        revision: 2,
        committedWitness: "w1",
        sessionWitness: "w2",
        outcome: "committed",
        ops: [],
        hasUncommittedChanges: false,
      }),
    });

    await act(async () => {
      await expect(result.current.stageOps([fmRefused])).rejects.toThrow("invalid frontmatter");
    });

    expect(result.current.session?.ops?.map((op) => op.kind)).toEqual([
      "setField",
      "setFrontmatter",
    ]);

    await act(async () => {
      await result.current.commit();
    });

    const committed = JSON.parse(http.requests("POST", `${api}/commit`)[0]?.body || "{}");
    expect(committed.snapshot.ops.map((op: OntologyEditOp) => op.kind)).toEqual([
      "setField",
      "setFrontmatter",
    ]);
  });

  it("reuses the staged ID when revising an ID-less narrative or repeating an ID-less deleteNode", async () => {
    const firstNarrative: OntologyEditOp = {
      kind: "setNarrative",
      path: "p.md#Story",
      rangeStart: 0,
      rangeEnd: 8,
      previousMarkdown: "Original",
      markdown: "Draft 1",
    };

    const revisedNarrative: OntologyEditOp = {
      ...firstNarrative,
      markdown: "Draft 2",
    };

    const deleteOp: OntologyEditOp = { kind: "deleteNode", path: "p.md#^story-a" };

    let revision = 0;
    let serverOps: OntologyEditOp[] = [];
    let sessionId = "";

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      sessionId = parsed.sessionId;
      revision = 1;
      serverOps = parsed.ops.map((op: OntologyEditOp) => ({
        ...op,
        nodeId: op.path,
        structuralFingerprint: "fp-1",
      }));

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          createRequestId: parsed.requestId,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([firstNarrative, deleteOp]);
    });

    const api = `/api/v1/edit-sessions/${sessionId}`;
    http.on("POST", `${api}/stage`, ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      const byId = new Map(serverOps.map((op) => [op.id, op]));

      for (const op of parsed.ops) byId.set(op.id, op);
      serverOps = [...byId.values()];
      revision += 1;

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });

    await act(async () => {
      await result.current.stageOps([revisedNarrative]);
      await result.current.stageOps([deleteOp]);
    });

    const stageRequests = http
      .requests("POST", `${api}/stage`)
      .map((req) => JSON.parse(req.body || "{}"));

    expect(stageRequests[0].ops[0].id).toBe(result.current.session?.ops?.[0].id);
    expect(stageRequests[1].ops[0].id).toBe(result.current.session?.ops?.[1].id);
    expect(result.current.session?.ops).toHaveLength(2);
    expect(result.current.session?.ops?.[0]).toMatchObject({ markdown: "Draft 2" });
  });

  it("drops the provisional ID when a queued repeat matches an accepted addition after a blocking delete is refused", async () => {
    const addStoryA: OntologyEditOp = {
      kind: "addEmbeddedNode",
      path: "specs/spec.md#Stories",
      collection: "stories",
      heading: "Story A",
      body: "status:: TODO",
      blockId: "story-a",
    };

    const invalidDelete: OntologyEditOp = {
      kind: "deleteNode",
      path: "specs/spec.md#^missing",
    };

    let revision = 0;
    let serverOps: OntologyEditOp[] = [];
    let sessionId = "";

    http.on("POST", "/api/v1/edit-sessions", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      sessionId = parsed.sessionId;
      revision = 1;
      serverOps = parsed.ops.map((op: OntologyEditOp) => ({
        ...op,
        nodeId: "specs/spec.md#Stories",
        structuralFingerprint: "fp-stories",
      }));

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          createRequestId: parsed.requestId,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([addStoryA]);
    });

    const acceptedAdd = result.current.session!.ops![0];
    const api = `/api/v1/edit-sessions/${sessionId}`;

    http.on("POST", `${api}/stage`, ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.kind === "deleteNode")) {
        return jsonReply({ error: "missing node", code: "BAD_REQUEST" }, 400);
      }

      const byId = new Map((parsed.replace ? [] : serverOps).map((op) => [op.id, op]));

      for (const op of parsed.ops) byId.set(op.id, op);
      serverOps = [...byId.values()];
      revision += 1;

      return jsonReply(
        sessionResponse({
          sessionId,
          revision,
          sessionWitness: `w${revision}`,
          ops: serverOps,
        }),
      );
    });
    http.json("POST", `${api}/commit`, {
      ...sessionResponse({
        sessionId,
        revision: 3,
        committedWitness: "w2",
        sessionWitness: "w3",
        outcome: "committed",
        ops: [],
        hasUncommittedChanges: false,
      }),
    });

    await act(async () => {
      const refusedDelete = result.current.stageOps([invalidDelete]);
      const repeatAdd = result.current.stageOps([addStoryA]);
      await expect(refusedDelete).rejects.toThrow("missing node");
      await repeatAdd;
    });

    expect(result.current.unacknowledged).toBe(false);
    expect(result.current.session?.ops).toEqual([acceptedAdd]);

    await act(async () => {
      await result.current.commit();
    });

    const committed = JSON.parse(http.requests("POST", `${api}/commit`)[0]?.body || "{}");
    expect(committed.snapshot.ops).toEqual([acceptedAdd]);
    expect(result.current.session).toBeNull();
  });
});
