// @vitest-environment node

import { describe, expect, it, vi } from "vitest";
import type { ApiError } from "./client";
import {
  MissingChildNodeError,
  SchemaUnavailableError,
  executePublicView,
  fetchJSON,
  getFolderGraph,
  getGlobalGraph,
  getLocalGraph,
  getNodeIdentityWorkspace,
  getNodeWorkspace,
  getNodeWorkspaceGraph,
  getNoteFolders,
  getOntologyAtlas,
  getOntologySummary,
  getOntologyType,
  getPublicValidate,
  getPublicView,
  getStatus,
  getSuggestions,
  getTree,
  listPublicViewFieldCandidates,
  listPublicViews,
  previewOntologyEditSession,
  publicOntologyListItemRef,
  publicWorkspaceRef,
  queryPublicGraphQLOperation,
  savePublicView,
  searchNotes,
  searchPaths,
} from "./client";
import { PUBLIC_LOCAL_GRAPH_QUERY, PUBLIC_NODE_DETAIL_QUERY } from "./graphql/operations";

function publicWorkspaceResponse(ref: string) {
  return {
    data: {
      node: {
        ref: { ref, kind: "NOTE", notePath: ref, path: ref },
        nodeId: `note:${ref}`,
        nodeKind: "NOTE",
        path: ref,
        title: "Spec",
        locator: {
          sourceLocator: ref,
          status: "linkable",
          exists: true,
          requiresFix: false,
        },
        content: "# Spec\n",
        localGraph: { nodes: [], edges: [], truncated: false },
      },
    },
  };
}

describe("api client", () => {
  it("keeps native record locators ahead of structural fingerprints", () => {
    for (const fragment of ["record:v1:key", "record-pos:v1:revision:position"]) {
      expect(
        publicWorkspaceRef({
          notePath: "model.yaml",
          kind: "EMBEDDED",
          fragment,
          structuralFingerprint: "fingerprint",
        }),
      ).toBe(`model.yaml#${fragment}`);
    }
  });
  it("uses canonical structural identity for ontology list items", () => {
    expect(
      publicOntologyListItemRef({
        path: "docs/spec.md#item-11146",
        ref: {
          notePath: "docs/spec.md",
          fragment: "item-11146",
          nodeId: "docs/spec.md#item-11146",
          kind: "EMBEDDED",
          structuralFingerprint: "criterion-fingerprint",
        },
      }),
    ).toBe("docs/spec.md#struct:criterion-fingerprint");
  });

  it("throws on non-ok responses", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
        status: 503,
      }),
    );

    await expect(fetchJSON("/api/status")).rejects.toThrow("Request failed: 503");
  });

  it.each([200, 400])("preserves cancellation while reading a %i response body", async (status) => {
    let bodyController!: ReadableStreamDefaultController<Uint8Array>;

    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        bodyController = controller;
      },
    });

    const response = new Response(body, {
      status,
      headers: { "content-type": "application/json" },
    });

    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(response));
    const pending = fetchJSON("/api/v1/ontology/types/Person");
    const cancellation = new DOMException("The operation was aborted.", "AbortError");

    bodyController.error(cancellation);

    await expect(pending).rejects.toBe(cancellation);
  });

  it.each([
    [200, "application/json"],
    [400, "application/json"],
    [200, "text/html"],
    [502, "text/html"],
  ])(
    "preserves a custom abort reason during a pending %i %s body read",
    async (status, contentType) => {
      const controller = new AbortController();
      const cancellation = new Error("route changed");

      const body = new ReadableStream<Uint8Array>({
        start(bodyController) {
          controller.signal.addEventListener(
            "abort",
            () => {
              bodyController.error(controller.signal.reason);
            },
            { once: true },
          );
        },
      });

      const response = new Response(body, {
        status,
        headers: { "content-type": contentType },
      });

      const fetchMock = vi.fn().mockResolvedValue(response);

      vi.stubGlobal("fetch", fetchMock);
      const pending = fetchJSON("/api/status", { signal: controller.signal });
      const rejected = expect(pending).rejects.toBe(cancellation);

      await vi.waitFor(() => expect(response.bodyUsed).toBe(true));
      controller.abort(cancellation);

      await rejected;
      expect(fetchMock).toHaveBeenCalledTimes(1);
    },
  );

  it.each([
    [200, "Error", "Invalid JSON response"],
    [400, "ApiError", "Invalid JSON error response"],
  ])("still reports malformed JSON in a %i response", async (status, name, message) => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValue(
          new Response("{", { status, headers: { "content-type": "application/json" } }),
        ),
    );

    await expect(fetchJSON("/api/status")).rejects.toMatchObject({
      name,
      message: `${message} from /api/status`,
    });
  });

  // The query layer holds a read the index cannot answer (indexHold.ts).
  it.each([
    ["GET", "INDEX_INITIALIZING"],
    ["POST", "INDEX_INITIALIZING"],
    ["GET", "UPSTREAM_DOWN"],
  ])("reports a refused %s with %s at once", async (method, code) => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ error: "not now", code }), {
        status: 503,
        headers: { "content-type": "application/json", "retry-after": "5" },
      }),
    );

    vi.stubGlobal("fetch", fetchMock);
    await expect(fetchJSON("/api/v1/status", { method })).rejects.toMatchObject({
      status: 503,
      code,
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("preserves public API error codes and details", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
        status: 400,
        headers: new Headers({ "content-type": "application/json" }),
        json: vi.fn().mockResolvedValue({
          error: "view failed",
          code: "invalid_request",
          details: { field: "done", op: "contains" },
        }),
      }),
    );

    await expect(fetchJSON("/api/v1/views/action-items.open/execute")).rejects.toMatchObject({
      name: "ApiError",
      message: "view failed",
      status: 400,
      code: "invalid_request",
      details: { field: "done", op: "contains" },
    } satisfies Partial<ApiError>);
  });

  it("returns conflict payloads for edit session preview", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 409,
      json: vi.fn().mockResolvedValue({
        sessionId: "sess-1",
        status: "conflicted",
        conflicts: [{ kind: "collection_drift" }],
      }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await expect(previewOntologyEditSession("sess-1")).resolves.toMatchObject({
      sessionId: "sess-1",
      status: "conflicted",
      conflicts: [{ kind: "collection_drift" }],
    });
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/edit-sessions/sess-1/preview",
      expect.objectContaining({ method: "POST" }),
    );
  });

  it("rejects html fallback responses before JSON parsing", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        headers: new Headers({ "content-type": "text/html" }),
        text: vi.fn().mockResolvedValue("<!doctype html><div>app shell</div>"),
        json: vi.fn(),
      }),
    );

    await expect(fetchJSON("/api/agent/settings")).rejects.toThrow(
      "Expected JSON from /api/agent/settings, but received text/html",
    );
  });

  it("posts typed public GraphQL operations through the v1 endpoint", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ data: { node: null } }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await queryPublicGraphQLOperation<{ node: null }>(
      "query Test($ref: String!) { node(ref: $ref) { title } }",
      { ref: "docs/spec.md" },
      "Test",
    );

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          query: "query Test($ref: String!) { node(ref: $ref) { title } }",
          variables: { ref: "docs/spec.md" },
          operationName: "Test",
        }),
      }),
    );
  });

  it("injects edit-session snapshots into public read requests", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ data: { node: null } }),
    });

    vi.stubGlobal("fetch", fetchMock);

    const editSession = {
      sessionId: "sess-1",
      status: "dirty" as const,
      revision: 1,
      ops: [
        {
          kind: "setField",
          path: "docs/spec.md",
          field: "status",
          value: "active",
        },
      ],
      baseFingerprints: { "docs/spec.md": "base-fp" },
      baseDocuments: [{ notePath: "docs/spec.md", fingerprint: "base-fp", content: "# Before" }],
      hasUncommittedChanges: true,
      createdAt: "2026-05-06T00:00:00Z",
      updatedAt: "2026-05-06T00:00:01Z",
    };

    await queryPublicGraphQLOperation<{ node: null }>(
      'query Test { node(ref: "docs/spec.md") { title } }',
      undefined,
      "Test",
      { editSession },
    );
    await executePublicView(
      "specs.default",
      { search: "active" },
      {
        editSession,
      },
    );

    const readRequest = {
      sessionId: "sess-1",
      snapshot: {
        version: 3,
        revision: 1,
        sessionId: "sess-1",
        ops: [{ kind: "setField", path: "docs/spec.md", field: "status", value: "active" }],
        baseFingerprints: { "docs/spec.md": "base-fp" },
        baseDocuments: [{ notePath: "docs/spec.md", fingerprint: "base-fp", content: "# Before" }],
      },
    };

    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      "/api/v1/graphql",
      expect.objectContaining({
        body: JSON.stringify({
          query: 'query Test { node(ref: "docs/spec.md") { title } }',
          operationName: "Test",
          editSession: readRequest,
        }),
      }),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      "/api/v1/views/specs.default/execute",
      expect.objectContaining({
        body: JSON.stringify({
          search: "active",
          editSession: readRequest,
        }),
      }),
    );
    await listPublicViewFieldCandidates("specs.default", "owner", {
      editSession,
      limit: 50,
    });
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      "/api/v1/views/specs.default/field-candidates?field=owner&limit=50",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ editSession: readRequest }),
      }),
    );
  });

  it.each([
    [
      "unacknowledged",
      {
        sessionId: "sess-local",
        status: "dirty" as const,
        revision: undefined,
        hasUncommittedChanges: true,
      },
      undefined,
    ],
    [
      "conflicted",
      {
        sessionId: "sess-conflicted",
        status: "conflicted" as const,
        revision: 3,
        hasUncommittedChanges: true,
      },
      {
        sessionId: "sess-conflicted",
        snapshot: {
          version: 3,
          revision: 3,
          sessionId: "sess-conflicted",
          ops: [{ kind: "setField", path: "docs/spec.md", field: "summary", value: "Draft" }],
          baseFingerprints: { "docs/spec.md": "base-fp" },
          baseDocuments: [],
        },
      },
    ],
    [
      "clean",
      {
        sessionId: "sess-clean",
        status: "clean" as const,
        revision: 1,
        hasUncommittedChanges: false,
      },
      undefined,
    ],
  ])(
    "sends the appropriate %s edit overlay on public GraphQL reads",
    async (_name, state, expectedOverlay) => {
      const fetchMock = vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ data: { node: null } }), {
          headers: { "content-type": "application/json" },
        }),
      );

      vi.stubGlobal("fetch", fetchMock);

      const editSession = {
        ...state,
        ops: [{ kind: "setField", path: "docs/spec.md", field: "summary", value: "Draft" }],
        baseFingerprints: { "docs/spec.md": "base-fp" },
        createdAt: "2026-05-06T00:00:00Z",
        updatedAt: "2026-05-06T00:00:01Z",
      };

      await queryPublicGraphQLOperation<{ node: null }>(
        'query Test { node(ref: "docs/spec.md") { title } }',
        undefined,
        "Test",
        { editSession },
      );

      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [, init] = fetchMock.mock.calls[0];

      const expectedBody = {
        query: 'query Test { node(ref: "docs/spec.md") { title } }',
        operationName: "Test",
      };

      const expectedRequest = expectedOverlay
        ? { ...expectedBody, editSession: expectedOverlay }
        : expectedBody;

      expect(JSON.parse(init.body)).toEqual(expectedRequest);
      expect(editSession.ops).toHaveLength(1);
    },
  );

  it("routes generic helpers to public endpoints", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ data: { notes: [] } }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await getStatus();
    await getPublicValidate();
    await getTree("docs", 25);
    await getSuggestions("spe", 7);
    await searchPaths("spec", 9);
    await searchNotes("spec", { type: "Spec", limit: 11 });
    await getOntologySummary();
    await getOntologyType("Spec");
    await getOntologyType("Spec", { notes: "none" });
    await getOntologyAtlas();
    await getFolderGraph();
    await getNoteFolders();
    await getGlobalGraph({ notesOnly: true });
    await getLocalGraph("docs/spec.md", 25, { diagnostics: true });

    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      "/api/v1/status",
      "/api/v2/validate",
      "/api/v1/files/tree?limit=25&path=docs",
      "/api/v1/suggest?q=spe&limit=7",
      "/api/v1/search?q=spec&limit=9",
      "/api/v1/search/notes?q=spec&limit=11&offset=0&type=Spec",
      "/api/v1/ontology/summary",
      "/api/v1/ontology/types/Spec",
      "/api/v1/ontology/types/Spec?notes=none",
      "/api/v1/ontology/atlas",
      "/api/v1/graphs/folders",
      "/api/v1/graphs/folders?notesOnly=true",
      "/api/v1/graphs/global?notesOnly=true",
      "/api/v1/graphs/local?limit=25&path=docs%2Fspec.md&diagnostics=true",
    ]);

    // The page retries a read the index cannot answer, so the server need not wait it out.
    for (const [, init] of fetchMock.mock.calls) {
      expect(init.method).toBeUndefined();
      expect(init.headers.get("Prefer")).toBe("wait=1");
    }
  });

  it("posts staged edit session snapshot on metadata-only ontology type reads", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ count: 2 }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await getOntologyType("Spec", {
      notes: "none",
      editSession: {
        sessionId: "sess-1",
        revision: 3,
        status: "dirty",
        hasUncommittedChanges: true,
        ops: [],
        baseFingerprints: {},
        baseDocuments: [],
      },
    });

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/ontology/types/Spec?notes=none",
      expect.objectContaining({
        method: "POST",
        body: expect.stringContaining('"sessionId":"sess-1"'),
      }),
    );
  });

  it("routes configured view helpers through public v1 endpoints", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ views: [] }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await listPublicViews();
    await getPublicView("view/with space");
    await executePublicView("view/with space", {
      search: "ready",
      page: { first: 25 },
    });

    expect(fetchMock).toHaveBeenNthCalledWith(1, "/api/v1/views", expect.anything());
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      "/api/v1/views/view%2Fwith%20space",
      expect.anything(),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      3,
      "/api/v1/views/view%2Fwith%20space/execute",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          search: "ready",
          page: { first: 25 },
        }),
      }),
    );
  });

  it("posts a view save with its state and definition fingerprint", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ id: "ip ideas", path: "views/ip.yaml", created: false }),
    });

    vi.stubGlobal("fetch", fetchMock);

    const body = {
      definitionFingerprint: "fp-1",
      state: {
        variant: "kanban",
        filters: [{ field: "owner", op: "eq", value: "people/drew.md" }],
        sort: [{ field: "title", direction: "desc" }],
        laneField: "priority",
      },
    };

    await expect(savePublicView("ip ideas", body)).resolves.toEqual({
      id: "ip ideas",
      path: "views/ip.yaml",
      created: false,
    });
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/views/ip%20ideas/save",
      expect.objectContaining({ method: "POST", body: JSON.stringify(body) }),
    );
  });

  it("rejects a view save against a changed file with a 409 ApiError, once", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: false,
      status: 409,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({ error: "view file changed", code: "conflict" }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await expect(
      savePublicView("ip-ideas", { definitionFingerprint: "stale", state: { variant: "table" } }),
    ).rejects.toMatchObject({
      name: "ApiError",
      status: 409,
      message: "view file changed",
    } satisfies Partial<ApiError>);
    // A write is not replayed.
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it.each([
    [
      "global graph",
      (signal: AbortSignal) => getGlobalGraph({}, { signal }),
      "/api/v1/graphs/global",
      undefined,
    ],
    ["views", (signal: AbortSignal) => listPublicViews({ signal }), "/api/v1/views", undefined],
    [
      "validation",
      (signal: AbortSignal) => getPublicValidate({ signal }),
      "/api/v2/validate",
      undefined,
    ],
    [
      "view execution",
      (signal: AbortSignal) => executePublicView("planning.backlog", {}, { signal }),
      "/api/v1/views/planning.backlog/execute",
      "POST",
    ],
  ])("forwards cancellation through %s reads", async (_name, read, url, method) => {
    const fetchMock = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ views: [] }), {
        headers: { "content-type": "application/json" },
      }),
    );

    vi.stubGlobal("fetch", fetchMock);
    const controller = new AbortController();

    await read(controller.signal);

    const expectedInit: RequestInit = { signal: controller.signal };

    if (method) expectedInit.method = method;

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledWith(url, expect.objectContaining(expectedInit));
  });

  it("routes full node workspace reads through public GraphQL", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue(publicWorkspaceResponse("docs/spec.md")),
    });

    vi.stubGlobal("fetch", fetchMock);

    const workspace = await getNodeWorkspace("docs/spec.md");

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          query: PUBLIC_NODE_DETAIL_QUERY,
          variables: { ref: "docs/spec.md" },
          operationName: "PublicNodeDetail",
        }),
      }),
    );
    expect(workspace.node.title).toBe("Spec");
    expect(workspace.content.rendered?.rendered).toContain("# Spec");
  });

  it("reads a note without its date when the vault's schema refuses the date", async () => {
    vi.resetModules();
    const client = await import("./client");

    const refusal = {
      data: null,
      errors: [
        {
          message: 'Cannot query field "updatedAt" on type "NoteNode".',
          extensions: { code: "GRAPHQL_VALIDATION_FAILED" },
        },
      ],
    };

    const fetchMock = vi.fn(async (_url: string, init: RequestInit) =>
      Response.json(
        String(init.body).includes("updatedAt") ? refusal : publicWorkspaceResponse("a.md"),
      ),
    );

    vi.stubGlobal("fetch", fetchMock);

    await expect(client.getNodeWorkspace("a.md")).resolves.toMatchObject({ requestedRef: "a.md" });
    expect(fetchMock).toHaveBeenCalledTimes(2);

    await client.getNodeWorkspace("a.md");
    expect(fetchMock).toHaveBeenCalledTimes(3);
  });

  it("reads a note whose path holds # by its serialized reference", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue(publicWorkspaceResponse("r.html#d.html")),
    });

    vi.stubGlobal("fetch", fetchMock);

    await getNodeWorkspace({ notePath: "r.html#d.html", kind: "NOTE" });

    const body = JSON.parse(fetchMock.mock.calls[0][1].body);

    expect(body.variables).toEqual({
      ref: JSON.stringify({ notePath: "r.html#d.html", kind: "NOTE" }),
    });
  });

  it("normalizes structured workspace refs for public GraphQL", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi
        .fn()
        .mockResolvedValueOnce(publicWorkspaceResponse("docs/spec.md"))
        .mockResolvedValueOnce(publicWorkspaceResponse("docs/spec.md#^story-a")),
    });

    vi.stubGlobal("fetch", fetchMock);

    await getNodeWorkspace("docs/spec.md");
    await getNodeWorkspace({
      notePath: "docs/spec.md",
      fragment: "^story-a",
      nodeId: "story-a",
      kind: "EMBEDDED",
      structuralFingerprint: "abc123",
    });

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        method: "POST",
        body: expect.stringContaining('"ref":"docs/spec.md"'),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        method: "POST",
        body: expect.stringContaining('"ref":"docs/spec.md#^story-a"'),
      }),
    );
  });

  it.each([
    ["docs/spec.md#pre-party-logistics-387", "docs/spec.md#pre-party-logistics-387"],
    ["section-387", "docs/spec.md#node:section-387"],
  ])("routes a section node ID %s through public GraphQL", async (nodeId, expectedRef) => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue(publicWorkspaceResponse(expectedRef)),
    });

    vi.stubGlobal("fetch", fetchMock);

    await getNodeWorkspace({ notePath: "docs/spec.md", nodeId, kind: "SECTION" });

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        body: JSON.stringify({
          query: PUBLIC_NODE_DETAIL_QUERY,
          variables: { ref: expectedRef },
          operationName: "PublicNodeDetail",
        }),
      }),
    );
  });

  it("uses structural identity for an unanchored embedded workspace ref", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue(publicWorkspaceResponse("docs/spec.md#struct:abc123")),
    });

    vi.stubGlobal("fetch", fetchMock);

    await getNodeWorkspace({
      notePath: "docs/spec.md",
      fragment: "item-11146",
      nodeId: "docs/spec.md#item-11146",
      kind: "EMBEDDED",
      structuralFingerprint: "abc123",
    });

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        body: expect.stringContaining('"ref":"docs/spec.md#struct:abc123"'),
      }),
    );
  });

  it("routes node workspace graph reads through public GraphQL", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({
        data: {
          node: {
            ref: {
              ref: "docs/spec.md",
              kind: "NOTE",
              notePath: "docs/spec.md",
              path: "docs/spec.md",
            },
            nodeId: "docs/spec.md",
            nodeKind: "NOTE",
            path: "docs/spec.md",
            title: "Spec",
            resolvedType: "ProductSpec",
            content: "# Spec",
            locator: {
              sourceLocator: "docs/spec.md",
              status: "ok",
              wikilink: "[[docs/spec|Spec]]",
              exists: true,
              requiresFix: false,
              linkTarget: null,
            },
            localGraph: {
              nodes: [
                {
                  id: "docs/spec.md",
                  ref: {
                    ref: "docs/spec.md",
                    kind: "NOTE",
                    notePath: "docs/spec.md",
                  },
                  nodeKind: "NOTE",
                  title: "Spec",
                  typeName: "ProductSpec",
                  path: "docs/spec.md",
                  notePath: "docs/spec.md",
                  sourceLocator: "docs/spec.md",
                },
              ],
              edges: [],
              truncated: false,
            },
          },
        },
      }),
    });

    vi.stubGlobal("fetch", fetchMock);

    const graph = await getNodeWorkspaceGraph({
      notePath: "docs/spec.md",
      kind: "EMBEDDED",
      nodeId: "story-a",
      structuralFingerprint: "abc123",
    });

    expect(fetchMock).toHaveBeenCalledWith(
      "/api/v1/graphql",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          query: PUBLIC_LOCAL_GRAPH_QUERY,
          variables: {
            ref: "docs/spec.md#struct:abc123",
            nodeLimit: 500,
            edgeLimit: 1000,
          },
          operationName: "PublicLocalGraph",
        }),
      }),
    );
    expect(graph.nodes?.map((node) => node.id)).toEqual(["docs/spec.md"]);
    expect(graph.views?.localGraph?.nodeIds).toEqual(["docs/spec.md"]);
  });

  it("routes child record lookup errors with a valid parent note through MissingChildNodeError", async () => {
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      headers: new Headers({ "content-type": "application/json" }),
      json: vi.fn().mockResolvedValue({
        data: {
          node: null,
          note: {
            ref: "model/coverage.yaml",
            title: "Coverage",
            resolvedType: "CoverageFile",
            format: "yaml",
            sourceCapabilities: ["source_reading", "structural_reading"],
          },
        },
        errors: [
          {
            message: "record_locator_stale: record no longer matches locator",
          },
        ],
      }),
    });

    vi.stubGlobal("fetch", fetchMock);

    await expect(
      getNodeIdentityWorkspace("model/coverage.yaml#record:v1:stale", "model/coverage.yaml"),
    ).rejects.toBeInstanceOf(MissingChildNodeError);
  });

  it("preserves plain errors when neither node nor parent note resolves and surfaces SchemaUnavailableError", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        headers: new Headers({ "content-type": "application/json" }),
        json: vi.fn().mockResolvedValue({
          data: { node: null, note: null },
          errors: [{ message: "record_locator_unresolved: file not found" }],
        }),
      }),
    );

    await expect(
      getNodeIdentityWorkspace("model/missing.yaml#record:v1:abc", "model/missing.yaml"),
    ).rejects.toThrow("record_locator_unresolved: file not found");

    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        headers: new Headers({ "content-type": "application/json" }),
        json: vi.fn().mockResolvedValue({
          data: { node: null, note: null },
          errors: [{ message: "ontology query schema is unavailable" }],
        }),
      }),
    );

    await expect(
      getNodeIdentityWorkspace("notes/plain.md", "notes/plain.md"),
    ).rejects.toBeInstanceOf(SchemaUnavailableError);
  });
});
