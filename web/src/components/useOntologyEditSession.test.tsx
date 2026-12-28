import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { OntologyEditOp, OntologyEditSessionResponse } from "../api/types";
import { deferredReply, jsonReply, withFakeFetch } from "../test/fakeFetch";
import { OntologyEditSessionProvider, useOntologyEditSession } from "./useOntologyEditSession";
import { readPersistedEditorDraft, writePersistedEditorDraft } from "./editing/draftStorage";
import { readStoredSnapshot, remapCommittedEditOps } from "./editing/editSessionState";

const http = withFakeFetch();

const repairOverlap = {
  error: "A repair is applying to this note. Retry after it completes.",
  code: "REPAIR_MANUAL_OVERLAP",
  details: { code: "repair_manual_overlap", overlappingPaths: ["notes/a.md"] },
};

function setField(value: string): OntologyEditOp {
  return { kind: "setField", path: "notes/a.md", field: "x", value };
}

function sessionResponse(): OntologyEditSessionResponse {
  return {
    sessionId: "edit-1",
    revision: 1,
    status: "dirty",
    ops: [],
    baseFingerprints: {},
    hasUncommittedChanges: true,
    createdAt: "2026-09-11T00:00:00Z",
    updatedAt: "2026-09-11T00:00:00Z",
  };
}

function wrapper({ children }: PropsWithChildren) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });

  return (
    <QueryClientProvider client={client}>
      <OntologyEditSessionProvider vaultKey="/test-vault">{children}</OntologyEditSessionProvider>
    </QueryClientProvider>
  );
}

describe("useOntologyEditSession", () => {
  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
  });

  it("reports busy while a stored session is being restored", async () => {
    sessionStorage.setItem("rhizome:ontology-edit-session:tab-id", "restore-test");
    localStorage.setItem(
      "rhizome:ontology-edit-session:%2Ftest-vault:restore-test",
      JSON.stringify({
        version: 3,
        sessionId: "edit-1",
        ops: [setField("draft")],
        baseFingerprints: {},
        baseDocuments: [],
      }),
    );
    const restore = deferredReply<ReturnType<typeof sessionResponse>>();
    http.on("POST", "/api/v1/edit-sessions/edit-1/preview", () => restore.promise);

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    expect(result.current.busy).toBe(true);

    await act(async () => {
      restore.resolve(sessionResponse());
    });
    await waitFor(() => expect(result.current.busy).toBe(false));
  });

  it.each([true, false])(
    "restores accepted edits and rechecks a pending item on reload (valid: %s)",
    async (valid) => {
      const accepted = { ...setField("high"), id: "alpha" };

      const click = {
        ...setField("true"),
        field: "done",
        nodeId: "notes/a.md#item-73",
        id: "bravo",
      };

      const canonical = { ...click, structuralFingerprint: "bravo" };
      const api = "/api/v1/edit-sessions/edit-1";
      sessionStorage.setItem("rhizome:ontology-edit-session:tab-id", "reload");
      localStorage.setItem(
        "rhizome:ontology-edit-session:%2Ftest-vault:reload",
        JSON.stringify({ version: 3, sessionId: "edit-1", revision: 1, ops: [accepted, click] }),
      );
      http.on("POST", api + "/preview", ({ body }) => {
        const { snapshot } = JSON.parse(body || "{}");

        return snapshot.ops.length === 1
          ? jsonReply({ ...sessionResponse(), revision: 1, ops: [accepted] })
          : jsonReply({ error: "Unverified item" }, 400);
      });
      http.on("POST", api + "/stage", () =>
        valid
          ? jsonReply({ ...sessionResponse(), revision: 2, ops: [accepted, canonical] })
          : jsonReply({ error: "Please reload" }, 400),
      );
      http.json("POST", api + "/commit", {
        ...sessionResponse(),
        revision: 3,
        outcome: "committed",
        hasUncommittedChanges: false,
      });
      const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
      await waitFor(() => expect(result.current.busy).toBe(false));
      const expected = valid ? [accepted, canonical] : [accepted];
      expect(result.current.session?.ops).toEqual(expected);

      if (!valid) expect(result.current.error).toContain("reload");
      await act(async () => {
        await result.current.commit();
      });
      const saved = http.requests("POST", api + "/commit")[0];
      expect(JSON.parse(saved.body || "{}").snapshot.ops).toEqual(expected);
    },
  );

  it("does not restore an old checkmark when Reopen succeeded before the tab reloaded", async () => {
    const old = {
      ...setField("true"),
      field: "done",
      nodeId: "notes/a.md#item-73",
      id: "bravo",
      structuralFingerprint: "bravo",
    };

    const sibling = { ...setField("blocked"), field: "status", id: "alpha" };

    const reopen = {
      ...setField("false"),
      field: "done",
      nodeId: "notes/a.md#item-91",
      id: "moved",
    };

    const api = "/api/v1/edit-sessions/edit-1";
    sessionStorage.setItem("rhizome:ontology-edit-session:tab-id", "interrupted");
    localStorage.setItem(
      "rhizome:ontology-edit-session:%2Ftest-vault:interrupted",
      JSON.stringify({
        version: 3,
        sessionId: "edit-1",
        revision: 2,
        ops: [old, sibling, reopen],
        acknowledgedItemKeys: ["bravo"],
      }),
    );
    http.json("POST", api + "/preview", { ...sessionResponse(), revision: 3, ops: [sibling] });
    http.on("POST", api + "/stage", ({ body }) => {
      const request = JSON.parse(body || "{}");

      return request.replace
        ? jsonReply({ ...sessionResponse(), revision: 4, ops: request.ops })
        : jsonReply({ error: "Please reload" }, 400);
    });
    http.json("POST", api + "/commit", {
      ...sessionResponse(),
      revision: 5,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(result.current.busy).toBe(false));
    await act(async () => {
      await result.current.commit();
    });
    const saved = http.requests("POST", api + "/commit")[0];
    expect(JSON.parse(saved.body || "{}").snapshot.ops).toEqual([sibling]);
  });

  it("stays busy until every queued edit operation settles", async () => {
    const create = deferredReply<ReturnType<typeof sessionResponse>>();
    const stage = deferredReply<ReturnType<typeof sessionResponse>>();
    http.on("POST", "/api/v1/edit-sessions", () => create.promise);
    http.on("POST", "/api/v1/edit-sessions/edit-1/stage", () => stage.promise);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    let first!: Promise<OntologyEditSessionResponse | null>;
    let second!: Promise<OntologyEditSessionResponse | null>;
    act(() => {
      first = result.current.stageOps([setField("1")]);
      second = result.current.stageOps([setField("2")]);
    });
    expect(result.current.busy).toBe(true);

    await act(async () => {
      create.resolve(sessionResponse());
      await first;
    });
    expect(result.current.busy).toBe(true);

    await act(async () => {
      stage.resolve(sessionResponse());
      await second;
    });
    await waitFor(() => expect(result.current.busy).toBe(false));
    expect(http.count("POST", "/api/v1/edit-sessions")).toBe(1);
    expect(http.count("POST", "/api/v1/edit-sessions/edit-1/stage")).toBe(1);
  });

  it("keeps successful server edits when browser storage throws", async () => {
    http.json("POST", "/api/v1/edit-sessions", sessionResponse());

    const storageSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("denied");
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    await act(async () => {
      await result.current.stageOps([setField("1")]);
    });
    expect(result.current.session?.sessionId).toBe("edit-1");
    expect(result.current.warnings).toContain(
      "Browser storage unavailable; edits remain active for this tab.",
    );
    storageSpy.mockRestore();
  });

  it("persists the first compact operation before the server acknowledges it", async () => {
    sessionStorage.setItem("rhizome:ontology-edit-session:tab-id", "draft-test");
    const create = deferredReply<ReturnType<typeof sessionResponse>>();
    http.on("POST", "/api/v1/edit-sessions", () => create.promise);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    let pending!: Promise<OntologyEditSessionResponse | null>;
    act(() => {
      pending = result.current.stageOps([
        {
          ...setField("draft"),
          id: "field:notes/a.md:x",
          expected: {
            sourceHash: "base-hash",
            sourceContent: "---\nx: old\n---\n",
          },
        },
      ]);
    });

    const stored = JSON.parse(
      localStorage.getItem("rhizome:ontology-edit-session:%2Ftest-vault:draft-test") || "null",
    );

    expect(stored).toMatchObject({
      version: 3,
      ops: [{ id: "field:notes/a.md:x", value: "draft" }],
      baseDocuments: [
        {
          notePath: "notes/a.md",
          fingerprint: "base-hash",
          content: "---\nx: old\n---\n",
        },
      ],
    });

    await act(async () => {
      create.resolve(sessionResponse());
      await pending;
    });
  });

  it("adopts canonical server refs without restaging acknowledged edits on Save", async () => {
    const local = {
      ...setField("blocked"),
      id: "field-status",
      nodeId: "notes/a.md#item-1",
      structuralFingerprint: "preview-fingerprint",
    };

    const canonical = { ...local, structuralFingerprint: "base-fingerprint" };
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [canonical],
    });
    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 2,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    await act(async () => {
      await result.current.stageOps([local]);
    });
    expect(result.current.session?.ops).toEqual([canonical]);

    await act(async () => {
      await result.current.commit();
    });
    expect(http.count("POST", "/api/v1/edit-sessions/edit-1/stage")).toBe(0);
    expect(http.count("POST", "/api/v1/edit-sessions/edit-1/commit")).toBe(1);
  });

  it.each(["reopen", "replace"])(
    "accepts a moved item's %s under its original operation ID",
    async (action) => {
      const first = {
        ...setField(action === "reopen" ? "true" : "high"),
        field: action === "reopen" ? "done" : "priority",
        id: "bravo-73",
        nodeId: "notes/a.md#item-73",
      };

      const canonical = { ...first, structuralFingerprint: "bravo" };
      const sibling = { ...setField("high"), id: "alpha", field: "priority" };

      const moved = {
        ...first,
        id: "bravo-91",
        nodeId: "notes/a.md#item-91",
        value: action === "reopen" ? "false" : "low",
      };

      const remaining = action === "reopen" ? [sibling] : [{ ...canonical, value: "low" }, sibling];
      const api = "/api/v1/edit-sessions";
      const stage = api + "/edit-1/stage";
      http.json("POST", api, { ...sessionResponse(), revision: 1, ops: [canonical] });
      const responses = [[canonical, sibling], remaining];
      http.on("POST", stage, () =>
        jsonReply({
          ...sessionResponse(),
          revision: 4 - responses.length,
          ops: responses.shift(),
        }),
      );
      http.json("POST", api + "/edit-1/commit", {
        ...sessionResponse(),
        revision: 4,
        outcome: "committed",
        hasUncommittedChanges: false,
      });
      const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
      await act(async () => {
        await result.current.stageOps([first]);
        await result.current.stageOps([sibling]);
        await result.current.stageOps([moved]);
      });
      expect(result.current.session?.ops).toEqual(remaining);
      await act(async () => {
        await result.current.commit();
      });
      expect(http.count("POST", stage)).toBe(2);
      expect(http.count("POST", api + "/edit-1/commit")).toBe(1);
    },
  );

  it("restages a failed local operation before Save", async () => {
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [setField("1")],
    });
    const stagePath = "/api/v1/edit-sessions/edit-1/stage";
    http.on("POST", stagePath, () => Promise.reject(new Error("offline")));
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    await act(async () => {
      await result.current.stageOps([setField("1")]);
      await expect(result.current.stageOps([setField("2")])).rejects.toThrow("offline");
    });
    expect(result.current.error).toContain("offline");

    http.on("POST", stagePath, () =>
      jsonReply({ ...sessionResponse(), revision: 2, ops: [setField("2")] }),
    );
    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 3,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    await act(async () => {
      await result.current.commit();
    });

    const flush = http.requests("POST", stagePath).at(-1);
    expect(JSON.parse(flush?.body || "null")).toMatchObject({
      replace: true,
      expectedRevision: 1,
      ops: [{ value: "2" }],
    });
    expect(result.current.session).toBeNull();
  });

  it("saves the first source draft after repair blocks both creation and reload", async () => {
    const api = "/api/v1/edit-sessions";
    const vault = "/test-vault";

    const draft = {
      id: "source:notes%2Fa.md",
      kind: "setSource",
      path: "notes/a.md",
      markdown: "# Note\n\nTyped during repair.\n",
      previousMarkdown: "# Note\n",
      expected: { sourceHash: "original", sourceContent: "# Note\n" },
    } satisfies OntologyEditOp;

    http.json("POST", api, repairOverlap, 503);
    const first = renderHook(() => useOntologyEditSession(), { wrapper });
    writePersistedEditorDraft(vault, draft.id, draft.markdown, draft.expected);
    await act(async () => {
      await expect(first.result.current.stageOps([draft])).rejects.toMatchObject({
        code: repairOverlap.code,
        details: repairOverlap.details,
      });
    });
    expect(first.result.current.unacknowledged).toBe(true);
    expect(readPersistedEditorDraft(vault, draft.id)).toBe(draft.markdown);
    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    const baseDocuments = [{ notePath: draft.path, fingerprint: "original", content: "# Note\n" }];
    expect(readStoredSnapshot(vault)).toMatchObject({ sessionId, ops: [draft], baseDocuments });
    first.unmount();

    http.json("POST", path + "/preview", repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(result.current.busy).toBe(false));
    expect(result.current.error).toContain("repair");
    expect(result.current.session?.ops).toEqual([draft]);
    expect(result.current.unacknowledged).toBe(true);
    expect(readStoredSnapshot(vault)?.ops).toEqual([draft]);

    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision: 1,
      status: "clean",
      ops: [],
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) =>
      jsonReply({
        ...sessionResponse(),
        sessionId,
        revision: 2,
        ops: JSON.parse(body || "{}").ops,
        baseDocuments,
      }),
    );
    http.json("POST", path + "/commit", {
      ...sessionResponse(),
      sessionId,
      revision: 3,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    await act(async () => {
      await result.current.commit();
    });
    const retry = http.requests("POST", path + "/stage").at(-1);
    expect(JSON.parse(retry?.body || "null")).toMatchObject({
      ops: [draft],
      replace: true,
    });
    const saved = http.requests("POST", path + "/commit")[0];
    expect(JSON.parse(saved.body || "{}").snapshot).toMatchObject({
      sessionId,
      ops: [draft],
      baseDocuments,
    });
    expect(result.current.session).toBeNull();
    expect(readStoredSnapshot(vault)).toBeNull();
  });

  it("keeps newer typing and an earlier accepted edit when repair blocks staging", async () => {
    const api = "/api/v1/edit-sessions";
    const stage = api + "/edit-1/stage";
    const kept = { ...setField("kept"), id: "other", path: "notes/b.md" };
    const first = { ...setField("dra"), id: "field-x" };
    const latest = { ...first, value: "draft" };
    const held = deferredReply<typeof repairOverlap>();
    http.json("POST", api, { ...sessionResponse(), revision: 1, ops: [kept] });
    http.on("POST", stage, () =>
      http.count("POST", stage) === 1 ? held.promise : jsonReply(repairOverlap, 503),
    );
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([kept]);
    });

    let pending!: Promise<OntologyEditSessionResponse | null>;
    act(() => {
      pending = result.current.stageOps([first]);
    });
    await waitFor(() => expect(http.count("POST", stage)).toBe(1));
    await act(async () => {
      const newer = result.current.stageOps([latest]);
      held.resolve(repairOverlap, 503);
      await expect(pending).rejects.toMatchObject({ code: repairOverlap.code });
      await expect(newer).rejects.toMatchObject({ code: repairOverlap.code });
    });
    expect(http.count("POST", stage)).toBe(2);
    expect(result.current.session?.ops).toEqual([kept, latest]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([kept, latest]);

    http.on("POST", stage, ({ body }) =>
      jsonReply({ ...sessionResponse(), revision: 2, ops: JSON.parse(body || "{}").ops }),
    );
    http.json("POST", api + "/edit-1/commit", {
      ...sessionResponse(),
      revision: 3,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    await act(async () => {
      await result.current.commit();
    });
    const retry = http.requests("POST", stage).at(-1);
    expect(JSON.parse(retry?.body || "null")).toMatchObject({
      expectedRevision: 1,
      replace: true,
      ops: [kept, latest],
    });
    const saved = http.requests("POST", api + "/edit-1/commit")[0];
    expect(JSON.parse(saved.body || "{}").snapshot.ops).toEqual([kept, latest]);
    expect(result.current.session).toBeNull();
  });

  it("retains a blocked draft and its source when the live session still previews as clean", async () => {
    const api = "/api/v1/edit-sessions";

    const clean = {
      ...sessionResponse(),
      revision: 1,
      status: "clean",
      hasUncommittedChanges: false,
    };

    const draft = {
      ...setField("draft"),
      expected: { sourceHash: "original", sourceContent: "# Original" },
    };

    http.json("POST", api, clean);
    http.json("POST", api + "/edit-1/stage", repairOverlap, 503);
    http.json("POST", api + "/edit-1/preview", clean);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([setField("unchanged")]);
      await expect(result.current.stageOps([draft])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
      await result.current.preview();
    });
    expect(result.current.unacknowledged).toBe(true);
    expect(result.current.session?.status).toBe("dirty");
    expect(readStoredSnapshot("/test-vault")).toMatchObject({
      ops: [draft],
      baseDocuments: [{ notePath: draft.path, fingerprint: "original", content: "# Original" }],
    });
  });

  it("keeps a blocked table-cell field edit across reload and saves via create after release", async () => {
    const api = "/api/v1/edit-sessions";
    const vault = "/test-vault";

    const cellEdit = {
      id: "field:notes/a.md:summary",
      kind: "setField",
      path: "notes/a.md",
      field: "summary",
      value: "Long typed summary",
      fieldValue: { kind: "scalar", scalar: "Long typed summary" },
      expected: { field: { kind: "scalar", scalar: "Original" } },
    } satisfies OntologyEditOp;

    http.json("POST", api, repairOverlap, 503);
    const first = renderHook(() => useOntologyEditSession(), { wrapper });
    writePersistedEditorDraft(vault, cellEdit.id, cellEdit.value);
    await act(async () => {
      await expect(first.result.current.stageOps([cellEdit])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    expect(first.result.current.session?.ops).toEqual([cellEdit]);
    expect(first.result.current.unacknowledged).toBe(true);
    expect(readPersistedEditorDraft(vault, cellEdit.id)).toBe(cellEdit.value);
    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    expect(readStoredSnapshot(vault)).toMatchObject({ sessionId, ops: [cellEdit] });
    first.unmount();

    http.on("POST", path + "/preview", ({ body }) => {
      expect(JSON.parse(body || "{}").snapshot.ops).toEqual([]);

      return jsonReply({
        ...sessionResponse(),
        sessionId,
        revision: 1,
        status: "clean",
        ops: [],
        hasUncommittedChanges: false,
      });
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(result.current.busy).toBe(false));
    expect(result.current.session?.ops).toEqual([cellEdit]);
    expect(result.current.unacknowledged).toBe(true);
    expect(readPersistedEditorDraft(vault, cellEdit.id)).toBe(cellEdit.value);

    http.json("POST", path + "/stage", repairOverlap, 503);
    await act(async () => {
      await result.current.commit();
    });
    expect(result.current.error).toContain("repair");
    expect(result.current.session?.ops).toEqual([cellEdit]);

    const baseDocuments = [{ notePath: cellEdit.path, fingerprint: "fresh", content: "# Fresh\n" }];
    http.on("POST", path + "/stage", ({ body }) =>
      jsonReply({
        ...sessionResponse(),
        sessionId,
        revision: 2,
        ops: JSON.parse(body || "{}").ops,
        baseDocuments,
      }),
    );
    http.json("POST", path + "/commit", {
      ...sessionResponse(),
      sessionId,
      revision: 3,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    await act(async () => {
      await result.current.commit();
    });

    expect(JSON.parse(http.requests("POST", path + "/stage").at(-1)?.body || "{}")).toMatchObject({
      ops: [cellEdit],
      replace: true,
    });
    const saved = http.requests("POST", path + "/commit")[0];
    expect(JSON.parse(saved.body || "{}").snapshot).toMatchObject({
      sessionId,
      ops: [cellEdit],
      baseDocuments,
    });
    expect(result.current.session).toBeNull();
    expect(readStoredSnapshot(vault)).toBeNull();
  });

  it("keeps a blocked setFrontmatter create and saves it once repair releases", async () => {
    const api = "/api/v1/edit-sessions";

    const typeChoice = {
      id: "frontmatter:notes/a.md:type",
      kind: "setFrontmatter",
      path: "notes/a.md",
      property: "type",
      value: "Spec",
    } satisfies OntologyEditOp;

    const later = { ...setField("later"), id: "other", path: "notes/b.md" };

    http.json("POST", api, repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await expect(result.current.stageOps([typeChoice])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    expect(result.current.session?.ops).toEqual([typeChoice]);
    expect(result.current.unacknowledged).toBe(true);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([typeChoice]);
    expect(result.current.error).toContain("repair");

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;

    const baseDocuments = [
      { notePath: typeChoice.path, fingerprint: "fresh-a", content: "# A\n" },
      { notePath: later.path, fingerprint: "fresh-b", content: "# B\n" },
    ];

    let revision = 1;
    let serverOps: OntologyEditOp[] = [];
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision,
      status: "clean",
      ops: serverOps,
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      serverOps = parsed.replace ? parsed.ops : [...serverOps, ...parsed.ops];
      revision += 1;

      return jsonReply({
        ...sessionResponse(),
        sessionId,
        revision,
        ops: serverOps,
        baseDocuments,
      });
    });
    http.json("POST", path + "/commit", {
      ...sessionResponse(),
      sessionId,
      revision: 4,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    await act(async () => {
      await result.current.stageOps([later]);
      await result.current.commit();
    });

    const saved = JSON.parse(http.requests("POST", path + "/commit")[0].body || "{}");
    expect(saved.snapshot.ops).toEqual([typeChoice, later]);
    expect(http.count("POST", path + "/commit")).toBe(1);
    expect(result.current.session).toBeNull();
    expect(readStoredSnapshot("/test-vault")).toBeNull();
  });

  it("does not resend a refused unbacked create when a witnessed edit is queued behind it", async () => {
    const api = "/api/v1/edit-sessions";
    const bad = { ...setField("bad"), id: "bad-cell", path: "notes/bad.md" };

    const good = {
      id: "narrative:notes/good.md",
      kind: "setNarrative",
      path: "notes/good.md",
      rangeStart: 0,
      rangeEnd: 8,
      previousMarkdown: "Original",
      markdown: "Queued narrative draft",
      expected: { sourceHash: "good-hash", sourceContent: "Original" },
    } satisfies OntologyEditOp;

    const firstReply = deferredReply<{ error: string; code: string }>();
    http.on("POST", api, ({ body }) => {
      if (http.count("POST", api) === 1) return firstReply.promise;
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.id === bad.id)) {
        return jsonReply({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      }

      return jsonReply({
        ...sessionResponse(),
        sessionId: parsed.sessionId,
        revision: 1,
        ops: parsed.ops,
        baseDocuments: [{ notePath: good.path, fingerprint: "good-hash", content: "Original" }],
      });
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    let badPending!: Promise<OntologyEditSessionResponse | null>;
    let goodPending!: Promise<OntologyEditSessionResponse | null>;

    act(() => {
      badPending = result.current.stageOps([bad]);
    });
    await waitFor(() => expect(http.count("POST", api)).toBe(1));

    await act(async () => {
      goodPending = result.current.stageOps([good]);
      firstReply.resolve({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      await expect(badPending).rejects.toThrow("invalid bad edit");
      await goodPending;
    });

    expect(http.count("POST", api)).toBe(2);
    expect(JSON.parse(http.requests("POST", api)[1].body || "{}").ops).toEqual([good]);
    expect(result.current.session?.ops).toEqual([good]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([good]);
  });

  it("drops a refused edit before recreating an unaccepted repair-held session for a queued edit", async () => {
    const api = "/api/v1/edit-sessions";
    const held = { ...setField("held"), id: "held-cell", path: "notes/a.md" };
    const bad = { ...setField("bad"), id: "bad-cell", path: "notes/bad.md" };
    const good = { ...setField("good"), id: "good-cell", path: "notes/c.md" };

    http.on("POST", api, ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.id === bad.id)) {
        return jsonReply({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      }

      return jsonReply(repairOverlap, 503);
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await expect(result.current.stageOps([held])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    let revision = 1;
    let serverOps: OntologyEditOp[] = [];
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision,
      status: "clean",
      ops: serverOps,
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.id === bad.id)) {
        return jsonReply({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      }

      serverOps = parsed.replace ? parsed.ops : [...serverOps, ...parsed.ops];
      revision += 1;

      return jsonReply({ ...sessionResponse(), sessionId, revision, ops: serverOps });
    });

    await act(async () => {
      const badPending = result.current.stageOps([bad]);
      const goodPending = result.current.stageOps([good]);
      await expect(badPending).rejects.toThrow("invalid bad edit");
      await goodPending;
    });

    expect(result.current.session?.ops).toEqual([held, good]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([held, good]);
  });

  it("restores the held field value instead of resending a refused same-field replacement", async () => {
    const api = "/api/v1/edit-sessions";
    const held = { ...setField("held"), id: "cell-a", path: "notes/a.md" };
    const bad = { ...held, value: "bad" };
    const good = { ...setField("good"), id: "cell-c", path: "notes/c.md" };

    http.json("POST", api, repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await expect(result.current.stageOps([held])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    let revision = 1;
    let serverOps: OntologyEditOp[] = [];
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision,
      status: "clean",
      ops: serverOps,
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "bad")) {
        return jsonReply({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      }

      serverOps = parsed.replace ? parsed.ops : [...serverOps, ...parsed.ops];
      revision += 1;

      return jsonReply({ ...sessionResponse(), sessionId, revision, ops: serverOps });
    });

    await act(async () => {
      const badPending = result.current.stageOps([bad]);
      const goodPending = result.current.stageOps([good]);
      await expect(badPending).rejects.toThrow("invalid bad edit");
      await goodPending;
    });

    expect(result.current.session?.ops).toEqual([held, good]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([held, good]);
  });

  it("keeps a queued edit when a newer edit to the refused field is also queued behind it", async () => {
    const api = "/api/v1/edit-sessions";
    const held = { ...setField("held"), id: "cell-a", path: "notes/a.md" };
    const bad = { ...held, value: "bad" };
    const newer = { ...held, value: "newer" };
    const good = { ...setField("good"), id: "cell-c", path: "notes/c.md" };

    http.json("POST", api, repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await expect(result.current.stageOps([held])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    let revision = 1;
    let liveOps: OntologyEditOp[] = [];
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision,
      status: "clean",
      ops: liveOps,
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "bad")) {
        return jsonReply({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      }

      const merged = new Map(liveOps.map((op) => [op.id, op]));

      for (const op of parsed.ops) merged.set(op.id, op);
      liveOps = [...merged.values()];
      revision += 1;

      return jsonReply({ ...sessionResponse(), sessionId, revision, ops: liveOps });
    });

    await act(async () => {
      const badPending = result.current.stageOps([bad]);
      const goodPending = result.current.stageOps([good]);
      const newerPending = result.current.stageOps([newer]);
      await expect(badPending).rejects.toThrow("invalid bad edit");
      await goodPending;
      await newerPending;
    });

    expect(result.current.session?.ops).toEqual([newer, good]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([newer, good]);
  });

  it("keeps the held draft and a later edit after two consecutive refusals on the same field", async () => {
    const api = "/api/v1/edit-sessions";
    const held = { ...setField("held"), id: "cell-a", path: "notes/a.md" };
    const bad = { ...held, value: "bad" };
    const good = { ...setField("good"), id: "cell-c", path: "notes/c.md" };

    http.json("POST", api, repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await expect(result.current.stageOps([held])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    let revision = 1;
    let serverOps: OntologyEditOp[] = [];
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision,
      status: "clean",
      ops: serverOps,
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "bad")) {
        return jsonReply({ error: "invalid bad edit", code: "BAD_REQUEST" }, 400);
      }

      serverOps = parsed.replace ? parsed.ops : [...serverOps, ...parsed.ops];
      revision += 1;

      return jsonReply({ ...sessionResponse(), sessionId, revision, ops: serverOps });
    });

    await act(async () => {
      const firstBad = result.current.stageOps([bad]);
      const secondBad = result.current.stageOps([bad]);
      const goodPending = result.current.stageOps([good]);
      await expect(firstBad).rejects.toThrow("invalid bad edit");
      await expect(secondBad).rejects.toThrow("invalid bad edit");
      await goodPending;
    });

    expect(result.current.session?.ops).toEqual([held, good]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([held, good]);
  });

  it("stages a second field edit on the same note after repair updates its source hash", async () => {
    const api = "/api/v1/edit-sessions";
    const vault = "/test-vault";

    const held = {
      ...setField("held-x"),
      id: "field-x",
      expected: { sourceHash: "H0", sourceContent: "# Before repair\n" },
    } satisfies OntologyEditOp;

    const afterRepair = {
      ...setField("new-y"),
      id: "field-y",
      field: "y",
      expected: { sourceHash: "H1", sourceContent: "# After repair\n" },
    } satisfies OntologyEditOp;

    http.json("POST", api, repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    writePersistedEditorDraft(vault, afterRepair.id, "new-y");
    await act(async () => {
      await expect(result.current.stageOps([held])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    let revision = 1;
    let serverOps: OntologyEditOp[] = [];
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision,
      status: "clean",
      ops: serverOps,
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      const hashes = new Set(
        parsed.ops
          .map((op: OntologyEditOp) => op.expected?.sourceHash)
          .filter((hash: string | undefined): hash is string => Boolean(hash)),
      );

      if (!parsed.replace && hashes.size > 1) {
        return jsonReply(
          { error: "multiple source revisions supplied for notes/a.md", code: "BAD_REQUEST" },
          400,
        );
      }

      serverOps = parsed.replace ? parsed.ops : [...serverOps, ...parsed.ops];
      revision += 1;

      return jsonReply({
        ...sessionResponse(),
        sessionId,
        revision,
        ops: serverOps,
        baseDocuments: [{ notePath: held.path, fingerprint: "H0", content: "# Before repair\n" }],
      });
    });

    await act(async () => {
      await result.current.stageOps([afterRepair]);
    });

    expect(http.count("POST", api)).toBe(1);
    expect(result.current.session?.ops).toEqual([held, afterRepair]);
    expect(readPersistedEditorDraft(vault, afterRepair.id)).toBe("new-y");
    expect(readStoredSnapshot(vault)?.ops).toEqual([held, afterRepair]);
  });

  it("reconciles before staging a newer same-note edit when Save hits repair overlap on create", async () => {
    const api = "/api/v1/edit-sessions";
    const vault = "/test-vault";
    const earlier = { ...setField("earlier"), id: "field-earlier", path: "notes/other.md" };

    const held = {
      ...setField("held-x"),
      id: "field-x",
      expected: { sourceHash: "H0", sourceContent: "# Before repair\n" },
    } satisfies OntologyEditOp;

    const afterRepair = {
      ...setField("new-y"),
      id: "field-y",
      field: "y",
      expected: { sourceHash: "H1", sourceContent: "# After repair\n" },
    } satisfies OntologyEditOp;

    const lostCommit = deferredReply<OntologyEditSessionResponse>();
    http.json("POST", api, {
      ...sessionResponse(),
      revision: 1,
      ops: [earlier],
      baseDocuments: [{ notePath: earlier.path, fingerprint: "other-h", content: "# Other\n" }],
    });
    http.on("POST", api + "/edit-1/commit", () => lostCommit.promise);

    const first = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await first.result.current.stageOps([earlier]);
    });

    act(() => {
      void first.result.current.commit();
      void first.result.current.stageOps([held]);
    });
    await waitFor(() => expect(http.count("POST", api + "/edit-1/commit")).toBe(1));
    first.unmount();

    http.json("POST", api + "/edit-1/commit", {
      ...sessionResponse(),
      revision: 2,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    http.on("POST", api, ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      const hashes = new Set(
        parsed.ops
          .map((op: OntologyEditOp) => op.expected?.sourceHash)
          .filter((hash: string | undefined): hash is string => Boolean(hash)),
      );

      if (hashes.size > 1) {
        return jsonReply(
          { error: "multiple source revisions supplied for notes/a.md", code: "BAD_REQUEST" },
          400,
        );
      }

      return jsonReply(repairOverlap, 503);
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(result.current.busy).toBe(false));
    expect(result.current.session?.ops).toEqual([held]);
    const sessionId = result.current.session?.sessionId;
    expect(sessionId).toBeTruthy();

    await act(async () => {
      await result.current.commit();
    });
    expect(result.current.error).toContain("repair");

    const path = api + "/" + sessionId;
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision: 1,
      status: "clean",
      ops: [],
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      return jsonReply({
        ...sessionResponse(),
        sessionId,
        revision: 2,
        ops: parsed.ops,
        baseDocuments: [
          { notePath: afterRepair.path, fingerprint: "H1", content: "# After repair\n" },
        ],
      });
    });

    writePersistedEditorDraft(vault, afterRepair.id, "new-y");
    await act(async () => {
      await result.current.stageOps([afterRepair]);
    });

    expect(http.count("POST", path + "/preview")).toBe(1);
    expect(result.current.session?.ops).toEqual([held, afterRepair]);
    expect(readPersistedEditorDraft(vault, afterRepair.id)).toBe("new-y");
    expect(readStoredSnapshot(vault)?.ops).toEqual([held, afterRepair]);
  });

  it("keeps an edit in another note when an earlier repair-held list-item click became stale", async () => {
    const api = "/api/v1/edit-sessions";
    const vault = "/test-vault";

    const staleClick = {
      ...setField("true"),
      id: "click-item",
      field: "done",
      path: "notes/a.md#item-12",
      nodeId: "notes/a.md#item-12",
    } satisfies OntologyEditOp;

    const otherNoteEdit = {
      ...setField("fresh-draft"),
      id: "field-other",
      path: "notes/b.md",
    } satisfies OntologyEditOp;

    http.json("POST", api, repairOverlap, 503);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    writePersistedEditorDraft(vault, otherNoteEdit.id, "fresh-draft");
    await act(async () => {
      await expect(result.current.stageOps([staleClick])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    const { sessionId } = JSON.parse(http.requests("POST", api)[0].body || "{}");
    const path = api + "/" + sessionId;
    http.json("POST", path + "/preview", {
      ...sessionResponse(),
      sessionId,
      revision: 1,
      status: "clean",
      ops: [],
      hasUncommittedChanges: false,
    });
    http.on("POST", path + "/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.id === staleClick.id)) {
        return jsonReply(
          { error: "This note changed. Please reload it and try again.", code: "BAD_REQUEST" },
          400,
        );
      }

      return jsonReply({
        ...sessionResponse(),
        sessionId,
        revision: 2,
        ops: parsed.ops,
        baseDocuments: [{ notePath: otherNoteEdit.path, fingerprint: "b", content: "# B\n" }],
      });
    });

    await act(async () => {
      await result.current.stageOps([otherNoteEdit]);
    });

    expect(http.count("POST", api)).toBe(1);
    expect(result.current.session?.ops).toEqual([staleClick, otherNoteEdit]);
    expect(readPersistedEditorDraft(vault, otherNoteEdit.id)).toBe("fresh-draft");
    expect(readStoredSnapshot(vault)?.ops).toEqual([staleClick, otherNoteEdit]);
  });

  it("keeps a repair-held draft when a refusal, an accepted edit, and a second refusal queue together", async () => {
    const api = "/api/v1/edit-sessions";
    const seed = { ...setField("seed"), id: "cell-seed", path: "notes/seed.md" };
    const held = { ...setField("held"), id: "cell-a", path: "notes/a.md" };
    const badC = { ...setField("bad-c"), id: "cell-c", path: "notes/c.md" };
    const goodC = { ...setField("good-c"), id: "cell-c", path: "notes/c.md" };
    const badA = { ...held, value: "bad-a" };
    let revision = 1;
    let serverOps: OntologyEditOp[] = [seed];

    http.json("POST", api, {
      ...sessionResponse(),
      sessionId: "edit-1",
      revision,
      ops: serverOps,
      baseDocuments: [{ notePath: seed.path, fingerprint: "seed", content: "# Seed\n" }],
    });
    http.on("POST", api + "/edit-1/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "held")) {
        return jsonReply(repairOverlap, 503);
      }

      if (parsed.ops.some((op: OntologyEditOp) => String(op.value || "").startsWith("bad"))) {
        return jsonReply({ error: "invalid edit", code: "BAD_REQUEST" }, 400);
      }

      const merged = new Map(serverOps.map((op) => [op.id, op]));

      for (const op of parsed.ops) merged.set(op.id, op);
      serverOps = [...merged.values()];
      revision += 1;

      return jsonReply({
        ...sessionResponse(),
        sessionId: "edit-1",
        revision,
        ops: serverOps,
        baseDocuments: [
          { notePath: seed.path, fingerprint: "seed", content: "# Seed\n" },
          { notePath: goodC.path, fingerprint: "c", content: "# C\n" },
        ],
      });
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([seed]);
      await expect(result.current.stageOps([held])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });

    await act(async () => {
      const firstBad = result.current.stageOps([badC]);
      const accepted = result.current.stageOps([goodC]);
      const secondBad = result.current.stageOps([badA]);
      await expect(firstBad).rejects.toThrow("invalid edit");
      await accepted;
      await expect(secondBad).rejects.toThrow("invalid edit");
    });

    expect(result.current.session?.ops).toEqual([seed, goodC, held]);
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([seed, goodC, held]);
  });

  it("does not overwrite a retargeted untick with an earlier accepted tick when a source edit follows a refusal", async () => {
    const api = "/api/v1/edit-sessions";
    const seed = { ...setField("seed"), id: "seed", path: "notes/seed.md" };
    const item = { ...setField("true"), field: "done", nodeId: "notes/a.md#item-73", id: "item" };
    const badC = { ...setField("bad"), id: "c", path: "notes/c.md" };
    const untick = { ...item, id: "item-moved", nodeId: "notes/a.md#item-91", value: "false" };

    const sourceEdit = {
      id: "source:notes/s.md",
      kind: "setSource",
      path: "notes/s.md",
      markdown: "# Updated\n",
      previousMarkdown: "# Original\n",
      expected: { sourceHash: "s-hash", sourceContent: "# Original\n" },
    } satisfies OntologyEditOp;

    let revision = 1;
    let ops: OntologyEditOp[] = [seed];

    http.json("POST", api, { ...sessionResponse(), revision, ops });
    http.on("POST", api + "/edit-1/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "bad")) {
        return jsonReply({ error: "invalid", code: "BAD_REQUEST" }, 400);
      }

      const merged = new Map((parsed.replace ? [] : ops).map((op) => [op.id, op]));

      for (const op of parsed.ops) {
        const canonical =
          op.field === "done"
            ? { ...op, id: "item", nodeId: item.nodeId, structuralFingerprint: "fp" }
            : op;

        merged.set(canonical.id, canonical);
      }

      ops = [...merged.values()];
      revision += 1;

      return jsonReply({ ...sessionResponse(), revision, ops });
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([seed]);
    });

    await act(async () => {
      await Promise.allSettled(
        [[item], [badC], [untick], [sourceEdit]].map((batch) => result.current.stageOps(batch)),
      );
    });

    const last = JSON.parse(http.requests("POST", api + "/edit-1/stage").at(-1)?.body || "{}");

    expect(last.ops.map((op: OntologyEditOp) => [op.id, op.value ?? op.markdown])).toEqual([
      ["seed", "seed"],
      ["item", "false"],
      ["source:notes/s.md", "# Updated\n"],
    ]);
  });

  it("does not overwrite a retargeted untick after reload when a source edit follows a refusal", async () => {
    const api = "/api/v1/edit-sessions";
    const seed = { ...setField("seed"), id: "seed", path: "notes/seed.md" };
    const item = { ...setField("true"), field: "done", nodeId: "notes/a.md#item-73", id: "item" };
    const badC = { ...setField("bad"), id: "c", path: "notes/c.md" };
    const untick = { ...item, id: "item-moved", nodeId: "notes/a.md#item-91", value: "false" };

    const sourceEdit = {
      id: "source:notes/s.md",
      kind: "setSource",
      path: "notes/s.md",
      markdown: "# Updated\n",
      previousMarkdown: "# Original\n",
      expected: { sourceHash: "s-hash", sourceContent: "# Original\n" },
    } satisfies OntologyEditOp;

    let revision = 1;
    let ops: OntologyEditOp[] = [seed];

    http.json("POST", api, { ...sessionResponse(), revision, ops });
    http.on("POST", api + "/edit-1/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");

      if (parsed.ops.some((op: OntologyEditOp) => op.value === "bad")) {
        return jsonReply({ error: "invalid", code: "BAD_REQUEST" }, 400);
      }

      const merged = new Map((parsed.replace ? [] : ops).map((op) => [op.id, op]));

      for (const op of parsed.ops) {
        const canonical =
          op.field === "done"
            ? { ...op, id: "item", nodeId: item.nodeId, structuralFingerprint: "fp" }
            : op;

        merged.set(canonical.id, canonical);
      }

      ops = [...merged.values()];
      revision += 1;

      return jsonReply({ ...sessionResponse(), revision, ops });
    });

    const first = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await first.result.current.stageOps([seed]);
      await first.result.current.stageOps([item]);
    });
    first.unmount();

    http.on("POST", api + "/edit-1/preview", () =>
      jsonReply({ ...sessionResponse(), revision, ops }),
    );
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(result.current.busy).toBe(false));

    await act(async () => {
      await Promise.allSettled(
        [[badC], [untick], [sourceEdit]].map((batch) => result.current.stageOps(batch)),
      );
    });

    const last = JSON.parse(http.requests("POST", api + "/edit-1/stage").at(-1)?.body || "{}");

    expect(last.ops.map((op: OntologyEditOp) => [op.id, op.value ?? op.markdown])).toEqual([
      ["seed", "seed"],
      ["item", "false"],
      ["source:notes/s.md", "# Updated\n"],
    ]);
  });

  it("recovers a mixed accepted and repair-held session across reload after a server restart", async () => {
    const api = "/api/v1/edit-sessions";
    const vault = "/test-vault";
    const opA = { ...setField("accepted"), id: "field-a", path: "notes/a.md" };

    const opB = {
      ...setField("held-cell"),
      id: "field-b",
      path: "notes/b.md",
      expected: { field: { kind: "scalar", scalar: "Original B" } },
    } satisfies OntologyEditOp;

    const baseA = { notePath: opA.path, fingerprint: "base-a", content: "# A\n" };
    const baseB = { notePath: opB.path, fingerprint: "base-b", content: "# B\n" };

    http.json("POST", api, {
      ...sessionResponse(),
      revision: 1,
      ops: [opA],
      baseDocuments: [baseA],
    });
    http.json("POST", api + "/edit-1/stage", repairOverlap, 503);

    const first = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await first.result.current.stageOps([opA]);
      await expect(first.result.current.stageOps([opB])).rejects.toMatchObject({
        code: repairOverlap.code,
      });
    });
    expect(readStoredSnapshot(vault)).toMatchObject({
      sessionId: "edit-1",
      revision: 1,
      ops: [opA, opB],
      baseDocuments: [baseA],
    });
    first.unmount();

    // Server restarted: full snapshot lacks base for notes/b.md, backed snapshot restores opA with baseA.
    let restoredLive = false;
    http.on("POST", api + "/edit-1/preview", ({ body }) => {
      const { snapshot } = JSON.parse(body || "{}");

      const basePaths = new Set(
        (snapshot?.baseDocuments || []).map((doc: { notePath: string }) => doc.notePath),
      );

      const missing = (snapshot?.ops || []).find((op: OntologyEditOp) => !basePaths.has(op.path));

      if (missing) {
        return jsonReply(
          {
            error: `snapshot is missing the verified base for ${missing.path}`,
            code: "BAD_REQUEST",
          },
          400,
        );
      }

      restoredLive = true;

      return jsonReply({
        ...sessionResponse(),
        revision: 1,
        ops: snapshot.ops,
        baseDocuments: snapshot.baseDocuments,
      });
    });

    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await waitFor(() => expect(result.current.busy).toBe(false));
    expect(restoredLive).toBe(true);
    expect(result.current.error).toBeNull();
    expect(result.current.unacknowledged).toBe(true);
    expect(result.current.session?.ops).toEqual([opA, opB]);
    expect(result.current.session?.baseDocuments).toEqual([baseA]);

    http.on("POST", api + "/edit-1/stage", ({ body }) => {
      const parsed = JSON.parse(body || "{}");
      expect(restoredLive).toBe(true);

      return jsonReply({
        ...sessionResponse(),
        revision: 2,
        ops: parsed.ops,
        baseDocuments: [baseA, baseB],
      });
    });
    http.json("POST", api + "/edit-1/commit", {
      ...sessionResponse(),
      revision: 3,
      outcome: "committed",
      hasUncommittedChanges: false,
    });

    await act(async () => {
      await result.current.commit();
    });

    const saved = JSON.parse(http.requests("POST", api + "/edit-1/commit")[0].body || "{}");
    expect(saved.snapshot).toMatchObject({
      sessionId: "edit-1",
      ops: [opA, opB],
      baseDocuments: [baseA, baseB],
    });
    expect(result.current.session).toBeNull();
    expect(readStoredSnapshot(vault)).toBeNull();
  });

  it("keeps edits typed while Save is in flight", async () => {
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [{ ...setField("1"), id: "field-x" }],
    });
    const commit = deferredReply<OntologyEditSessionResponse>();
    http.on("POST", "/api/v1/edit-sessions/edit-1/commit", () => commit.promise);
    http.json("POST", "/api/v1/edit-sessions/edit-1/stage", {
      ...sessionResponse(),
      revision: 3,
      ops: [{ ...setField("2"), id: "field-x" }],
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([{ ...setField("1"), id: "field-x" }]);
    });

    let saving!: Promise<OntologyEditSessionResponse | null>;
    let newer!: Promise<OntologyEditSessionResponse | null>;
    act(() => {
      saving = result.current.commit();
      newer = result.current.stageOps([{ ...setField("2"), id: "field-x" }]);
    });
    await act(async () => {
      commit.resolve({
        ...sessionResponse(),
        revision: 2,
        outcome: "committed",
        hasUncommittedChanges: false,
      });
      await saving;
      await newer;
    });

    expect(result.current.session?.ops).toEqual([{ ...setField("2"), id: "field-x" }]);
    expect(result.current.session?.hasUncommittedChanges).toBe(true);
    expect(
      JSON.parse(
        http.requests("POST", "/api/v1/edit-sessions/edit-1/stage").at(-1)?.body || "null",
      ),
    ).toMatchObject({ expectedRevision: 2 });
  });

  it("does not forget an unacknowledged edit after a later stage succeeds", async () => {
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [{ ...setField("seed"), id: "seed" }],
    });
    const stagePath = "/api/v1/edit-sessions/edit-1/stage";
    let stageAttempt = 0;
    http.on("POST", stagePath, () => {
      stageAttempt++;

      if (stageAttempt <= 2) return Promise.reject(new Error("lost acknowledgement"));

      return jsonReply({
        ...sessionResponse(),
        revision: 2,
        ops: [{ ...setField("b"), id: "field-b" }],
      });
    });
    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 4,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    await act(async () => {
      await result.current.stageOps([{ ...setField("seed"), id: "seed" }]);
      await expect(result.current.stageOps([{ ...setField("a"), id: "field-a" }])).rejects.toThrow(
        "lost acknowledgement",
      );
      await result.current.stageOps([{ ...setField("b"), id: "field-b" }]);
      await result.current.commit();
    });

    const flush = http.requests("POST", stagePath).at(-1);
    expect(JSON.parse(flush?.body || "null")).toMatchObject({
      replace: true,
      ops: [{ id: "seed" }, { id: "field-a" }, { id: "field-b" }],
    });
    expect(result.current.session).toBeNull();
  });

  it("retries the exact committed submission after a lost response while preserving newer edits", async () => {
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [{ ...setField("1"), id: "field-x" }],
    });
    const commitPath = "/api/v1/edit-sessions/edit-1/commit";
    let attempt = 0;
    http.on("POST", commitPath, () => {
      attempt++;

      if (attempt === 1) return Promise.reject(new Error("response lost"));

      return jsonReply({
        ...sessionResponse(),
        revision: 2,
        outcome: "committed",
        hasUncommittedChanges: false,
      });
    });
    http.json("POST", "/api/v1/edit-sessions/edit-1/stage", {
      ...sessionResponse(),
      revision: 3,
      ops: [{ ...setField("2"), id: "field-y", field: "y" }],
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([{ ...setField("1"), id: "field-x" }]);
      await result.current.commit();
      await result.current.stageOps([{ ...setField("2"), id: "field-y", field: "y" }]);
      await result.current.commit();
    });

    const requests = http
      .requests("POST", commitPath)
      .map((request) => JSON.parse(request.body || "null"));

    expect(requests).toHaveLength(2);
    expect(requests[0].requestId).toBe(requests[1].requestId);
    expect(requests[0]).toEqual(requests[1]);
    expect(requests[0].snapshot.ops).toEqual([
      expect.objectContaining({ id: "field-x", value: "1" }),
    ]);
    expect(result.current.session?.ops).toEqual([
      expect.objectContaining({ id: "field-y", value: "2" }),
    ]);
  });

  it("drops an edit the server refuses and keeps the rest savable", async () => {
    const kept = { ...setField("kept"), id: "field-kept" };
    const refused = { ...setField("refused"), id: "field-refused", field: "y" };
    http.json("POST", "/api/v1/edit-sessions", { ...sessionResponse(), revision: 1, ops: [kept] });
    http.on("POST", "/api/v1/edit-sessions/edit-1/stage", () =>
      jsonReply({ error: "missing node: structure changed", code: "BAD_REQUEST" }, 400),
    );
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    writePersistedEditorDraft("/test-vault", refused.id, "refused");
    await act(async () => {
      await result.current.stageOps([kept]);
      await expect(result.current.stageOps([refused])).rejects.toThrow("structure changed");
    });

    expect(result.current.session?.ops).toEqual([kept]);
    expect(readPersistedEditorDraft("/test-vault", refused.id)).toBeNull();
    expect(readStoredSnapshot("/test-vault")?.ops).toEqual([kept]);
    expect(result.current.error).toBe(
      "Couldn't stage the change to y: missing node: structure changed",
    );

    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 2,
      outcome: "committed",
      hasUncommittedChanges: false,
    });
    await act(async () => {
      await result.current.commit();
    });
    // Nothing is left unacknowledged, so Save commits without restaging the refused edit.
    expect(http.count("POST", "/api/v1/edit-sessions/edit-1/stage")).toBe(2);
    expect(result.current.session).toBeNull();
  });

  it("rejects an edit made while Discard is in flight instead of queueing it behind Discard", async () => {
    const first = { ...setField("1"), id: "field-x" };
    const later = { ...setField("2"), id: "field-y", field: "y" };
    http.json("POST", "/api/v1/edit-sessions", { ...sessionResponse(), revision: 1, ops: [first] });
    const deletion = deferredReply<object>();
    http.on("DELETE", "/api/v1/edit-sessions/edit-1", () => deletion.promise);
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    await act(async () => {
      await result.current.stageOps([first]);
    });

    let discarded!: Promise<void>;
    act(() => {
      discarded = result.current.discard();
    });

    await act(async () => {
      await expect(result.current.stageOps([later])).rejects.toThrow("Discard");
    });
    expect(result.current.session?.ops).toEqual([first]);

    await act(async () => {
      deletion.resolve({});
      await discarded;
    });
    expect(result.current.session).toBeNull();
    expect(result.current.error).toMatch(/Discard/);
    expect(http.count("POST", "/api/v1/edit-sessions/edit-1/stage")).toBe(0);
  });

  it("keeps the first edit's target when the same field is edited again", async () => {
    const first = { ...setField("1"), id: "field-x" };
    http.json("POST", "/api/v1/edit-sessions", { ...sessionResponse(), revision: 1, ops: [first] });
    http.json("POST", "/api/v1/edit-sessions/edit-1/stage", {
      ...sessionResponse(),
      revision: 2,
      ops: [{ ...first, value: "2" }],
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });

    await act(async () => {
      await result.current.stageOps([first]);
      // Read from staged state, the second edit carries the preview's identity.
      await result.current.stageOps([
        { ...setField("2"), id: "field-x", structuralFingerprint: "preview", nodeId: "preview" },
      ]);
    });

    const stage = JSON.parse(
      http.requests("POST", "/api/v1/edit-sessions/edit-1/stage")[0]?.body || "null",
    );

    expect(stage.ops[0]).toMatchObject({ value: "2" });
    expect(stage.ops[0].structuralFingerprint).toBeUndefined();
    expect(stage.ops[0].nodeId).toBeUndefined();
  });
});

it.each(["committed", "unchanged", undefined] as const)(
  "finishes saving (%s) and accepts the next edit while authoritative refetches remain pending",
  async (outcome) => {
    localStorage.clear();
    sessionStorage.clear();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    vi.spyOn(client, "invalidateQueries").mockReturnValue(new Promise<void>(() => {}));

    const Wrapper = ({ children }: PropsWithChildren) => (
      <QueryClientProvider client={client}>
        <OntologyEditSessionProvider vaultKey="/queue-test">{children}</OntologyEditSessionProvider>
      </QueryClientProvider>
    );

    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [setField("1")],
    });
    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 2,
      outcome,
      hasUncommittedChanges: false,
    });
    http.json("POST", "/api/v1/edit-sessions/edit-1/stage", {
      ...sessionResponse(),
      revision: 3,
      ops: [setField("2")],
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper: Wrapper });
    await act(async () => {
      await result.current.stageOps([setField("1")]);
    });
    // WHY: awaiting commit inside act flushes React's render and the effect
    // that publishes result.current. Waiting on a plain flag and asserting
    // afterwards raced that flush under load. A commit that waited on the
    // never-settling invalidation would hang here and time out.
    await act(async () => {
      await result.current.commit();
    });
    expect(result.current.saving).toBe(false);
    expect(result.current.busy).toBe(false);
    expect(result.current.readLifecycle).toMatchObject({
      revision: 1,
      outcome: "saved",
      savedSession: { ops: [setField("1")] },
    });
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [setField("2")],
    });
    await act(async () => {
      await result.current.stageOps([setField("2")]);
    });
    expect(result.current.session?.ops).toEqual([setField("2")]);
  },
);

it.each(["failed", "conflicted"] as const)(
  "retains edits when Save reports %s even if the response says clean",
  async (outcome) => {
    localStorage.clear();
    sessionStorage.clear();
    http.json("POST", "/api/v1/edit-sessions", {
      ...sessionResponse(),
      revision: 1,
      ops: [setField("1")],
    });
    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 2,
      outcome,
      status: outcome,
      ops: [setField("1")],
      hasUncommittedChanges: false,
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([setField("1")]);
      await result.current.commit();
    });
    expect(result.current.session?.ops).toEqual([setField("1")]);
    expect(result.current.readLifecycle).toMatchObject({
      revision: 0,
      outcome,
      savedSession: null,
    });
    expect(result.current.saving).toBe(false);
  },
);

it.each([false, true])(
  "remaps a stale embedded follow-up edit after Save (queued during save: %s)",
  async (queued) => {
    localStorage.clear();
    sessionStorage.clear();

    const original = {
      notePath: "notes/a.md",
      fragment: "item-100",
      nodeId: "notes/a.md#item-100",
      kind: "EMBEDDED",
      structuralFingerprint: "before-save",
    };

    // An earlier item also grew during the save, so both the offset and witness changed.
    const preview = {
      ...original,
      fragment: "item-130",
      nodeId: "notes/a.md#item-130",
      structuralFingerprint: "after-save",
    };

    const first: OntologyEditOp = {
      id: "status",
      kind: "setField",
      path: "notes/a.md#item-100",
      nodeId: original.nodeId,
      structuralFingerprint: original.structuralFingerprint,
      field: "status",
      value: "done",
      expected: { field: { kind: "scalar", scalar: "open" } },
    };

    const followup: OntologyEditOp = {
      ...first,
      value: "blocked",
      expected: { field: { kind: "scalar", scalar: "done" } },
    };

    const save = deferredReply<OntologyEditSessionResponse>();
    http.on("POST", "/api/v1/edit-sessions", (request) =>
      jsonReply({ ...sessionResponse(), revision: 1, ops: JSON.parse(request.body || "{}").ops }),
    );
    http.on("POST", "/api/v1/edit-sessions/edit-1/commit", () => save.promise);
    http.on("POST", "/api/v1/edit-sessions/edit-1/stage", (request) =>
      jsonReply({ ...sessionResponse(), revision: 3, ops: JSON.parse(request.body || "{}").ops }),
    );
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([first]);
    });
    let committing!: Promise<OntologyEditSessionResponse | null>;
    let staging!: Promise<OntologyEditSessionResponse | null>;
    act(() => {
      committing = result.current.commit();

      if (queued) staging = result.current.stageOps([followup]);
    });
    await waitFor(() => expect(http.count("POST", "/api/v1/edit-sessions/edit-1/commit")).toBe(1));
    await act(async () => {
      save.resolve({
        ...sessionResponse(),
        revision: 2,
        outcome: "committed",
        hasUncommittedChanges: false,
        refLineage: [{ original, preview }],
      });
      await committing;

      if (queued) await staging;
      else
        await result.current.stageOps(remapCommittedEditOps([followup], [{ original, preview }]));
    });
    const path = queued ? "/api/v1/edit-sessions/edit-1/stage" : "/api/v1/edit-sessions";
    const submitted = JSON.parse(http.requests("POST", path).at(-1)?.body || "{}").ops[0];
    expect(submitted).toEqual({
      ...followup,
      path: "notes/a.md#item-130",
      nodeId: preview.nodeId,
      structuralFingerprint: preview.structuralFingerprint,
    });
    expect(result.current.session?.ops).toEqual([submitted]);
  },
);

it.each([false, true])(
  "maps only held reader refs after canonical adoption (discarded: %s)",
  async (discarded) => {
    localStorage.clear();
    sessionStorage.clear();

    const original = {
      notePath: "notes/a.md",
      fragment: "item-100",
      nodeId: "notes/a.md#item-100",
      kind: "EMBEDDED",
      structuralFingerprint: "original-source",
    };

    const preview = { ...original, structuralFingerprint: "saved-source" };
    const lineage = [{ original, preview }];

    const op: OntologyEditOp = {
      id: "status",
      kind: "setField",
      path: "notes/a.md#item-100",
      nodeId: original.nodeId,
      structuralFingerprint: original.structuralFingerprint,
      field: "status",
      value: "done",
    };

    http.on("POST", "/api/v1/edit-sessions", (request) =>
      jsonReply({
        ...sessionResponse(),
        revision: 1,
        ops: JSON.parse(request.body || "{}").ops,
      }),
    );
    http.on("POST", "/api/v1/edit-sessions/edit-1/stage", (request) =>
      jsonReply({
        ...sessionResponse(),
        revision: 3,
        ops: JSON.parse(request.body || "{}").ops,
      }),
    );
    http.json("POST", "/api/v1/edit-sessions/edit-1/commit", {
      ...sessionResponse(),
      revision: 2,
      outcome: "committed",
      hasUncommittedChanges: false,
      refLineage: lineage,
    });
    const { result } = renderHook(() => useOntologyEditSession(), { wrapper });
    await act(async () => {
      await result.current.stageOps([op]);
      await result.current.commit();

      if (discarded) await result.current.discard();
      // Reader one adopted a fresh query after an external restore. Reader two
      // still holds its saved display snapshot and supplies only that lineage.
      await result.current.stageOps([{ ...op, id: "fresh-reader", value: "fresh edit" }]);
      await result.current.stageOps(
        remapCommittedEditOps([{ ...op, id: "held-reader", value: "held edit" }], lineage),
      );
    });

    const fresh = JSON.parse(http.requests("POST", "/api/v1/edit-sessions").at(-1)?.body || "{}")
      .ops[0];

    expect(fresh.structuralFingerprint).toBe(original.structuralFingerprint);

    const held = JSON.parse(
      http.requests("POST", "/api/v1/edit-sessions/edit-1/stage").at(-1)?.body || "{}",
    ).ops[0];

    expect(held.structuralFingerprint).toBe(preview.structuralFingerprint);
  },
);
