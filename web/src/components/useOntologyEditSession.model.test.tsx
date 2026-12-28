// Replays bug paths that a TLA+ model of useOntologyEditSession found
// (OntologyEditSession.tla). Each test is one model path, one step per model
// action, against the real hook.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { beforeEach, describe, expect, it } from "vitest";

import type { OntologyEditOp, OntologyEditSessionResponse } from "../api/types";
import { jsonReply, withFakeFetch, type FakeFetchRequest } from "../test/fakeFetch";
import { baseDocumentsFromOps, operationKey } from "./editing/editSessionState";
import {
  OntologyEditSessionProvider,
  useActiveEditSession,
  useOntologyEditSession,
} from "./useOntologyEditSession";

const http = withFakeFetch();

const TAB = "model-test";

const NOW = "2026-12-06T00:00:00Z";

type Action = "create" | "stage" | "preview" | "commit";

type Fate = "land" | "loseReply" | "drop";

type Session = {
  createRequestId?: string;
  revision: number;
  ops: OntologyEditOp[];
  stageReceipts: Map<string, Response>;
};

type CommitReceipt = { submission: string; response: OntologyEditSessionResponse };

type RequestBody = {
  sessionId?: string;
  requestId?: string;
  expectedRevision?: number;
  expectedWitness?: string;
  replace?: boolean;
  ops?: OntologyEditOp[];
  snapshot?: { revision?: number; ops?: OntologyEditOp[] };
};

function readBody(request: FakeFetchRequest): RequestBody {
  return JSON.parse(request.body || "{}");
}

function setX(value: string): OntologyEditOp {
  return { id: "field-x", kind: "setField", path: "notes/a.md", field: "x", value };
}

function sorted(ops: OntologyEditOp[] = []) {
  return JSON.stringify(ops.map((op) => Object.fromEntries(Object.entries(op).sort())));
}

function viewField(field: string, scalar: string): OntologyEditOp {
  return { kind: "setField", path: "notes/a.md", field, fieldValue: { kind: "scalar", scalar } };
}

function canonicalOp(op: OntologyEditOp): OntologyEditOp {
  const canonical = op.id ? op : { ...op, id: "server-" + operationKey(op) };

  if (!canonical.fieldValue) return canonical;

  return {
    ...canonical,
    value: op.value || undefined,
    structuralFingerprint: op.structuralFingerprint || "canonical",
  };
}

function writtenValue(op: OntologyEditOp) {
  return op.fieldValue?.kind === "scalar" ? op.fieldValue.scalar : (op.markdown ?? op.value);
}

function refused(message: string) {
  return jsonReply({ error: message, code: "BAD_REQUEST" }, 400);
}

/**
 * The edit-session rules from pkg/app/web: a stage or commit with a nonzero
 * expectedRevision must match the session's revision; stage receipts dedupe a
 * retried request id; a commit writes the ops the server session holds (the
 * snapshot only rebuilds a missing session); a commit receipt answers a
 * retried request id whose submission matches.
 */
class EditSessionServer {
  refusedValue?: string;
  readonly vault = new Map<string, string | undefined>();
  private readonly sessions = new Map<string, Session>();
  private readonly commitReceipts = new Map<string, CommitReceipt>();
  private readonly gates = new Map<Action, Promise<Fate>>();
  private readonly cut = new Set<Action>();

  constructor() {
    http.on("POST", "/api/v1/edit-sessions", (request) =>
      this.arrive("create", () => this.create(request)),
    );
  }

  restart() {
    this.sessions.clear();
  }

  otherStage(id: string, ops: OntologyEditOp[]) {
    const session = this.sessions.get(id)!;
    session.revision++;
    session.ops = ops;

    return this.view(id, session);
  }

  /** The next `action` request waits until the test picks its fate. */
  hold(action: Action) {
    let settle!: (fate: Fate) => void;
    this.gates.set(action, new Promise<Fate>((resolve) => (settle = resolve)));

    return {
      land: () => settle("land"),
      loseReply: () => settle("loseReply"),
      drop: () => settle("drop"),
    };
  }

  /** Every later `action` request is lost before it reaches the server. */
  cutOff(action: Action) {
    this.cut.add(action);
  }

  /** Routes for a session the client already holds, e.g. from a backup. */
  serve(id: string) {
    const base = `/api/v1/edit-sessions/${id}`;
    http.on("POST", `${base}/stage`, (request) =>
      this.arrive("stage", () => this.stage(id, request)),
    );
    http.on("POST", `${base}/preview`, (request) =>
      this.arrive("preview", () => this.preview(id, request)),
    );
    http.on("POST", `${base}/commit`, (request) =>
      this.arrive("commit", () => this.commit(id, request)),
    );
  }

  private async arrive(action: Action, apply: () => Response) {
    if (this.cut.has(action)) throw new TypeError("Failed to fetch");
    const gate = this.gates.get(action);
    this.gates.delete(action);
    const fate = gate ? await gate : "land";

    if (fate === "drop") throw new TypeError("Failed to fetch");
    const response = apply();

    if (fate === "loseReply") throw new TypeError("Failed to fetch");

    return response;
  }

  private view(id: string, session: Session, extra: Partial<OntologyEditSessionResponse> = {}) {
    return {
      sessionId: id,
      revision: session.revision,
      createRequestId: session.revision === 1 ? session.createRequestId : undefined,
      sessionWitness: [id, session.revision, sorted(session.ops)].join("|"),
      status: session.ops.length > 0 ? "dirty" : "clean",
      ops: structuredClone(session.ops),
      baseFingerprints: {},
      baseDocuments: baseDocumentsFromOps(session.ops),
      hasUncommittedChanges: session.ops.length > 0,
      createdAt: NOW,
      updatedAt: NOW,
      ...extra,
    } satisfies OntologyEditSessionResponse;
  }

  private create(request: FakeFetchRequest) {
    const body = readBody(request);
    const id = body.sessionId ?? "";

    if (this.sessions.has(id)) return refused(`edit session "${id}" already exists`);

    if (this.refusedValue && body.ops?.some((op) => op.value === this.refusedValue))
      return refused("Please reload");
    const ops = (body.ops ?? []).map(canonicalOp);
    const bases = new Map<string, string>();

    for (const op of ops) {
      const hash = op.expected?.sourceHash;

      if (!hash) continue;

      if (bases.has(op.path) && bases.get(op.path) !== hash)
        return refused("multiple source revisions supplied");
      bases.set(op.path, hash);
    }

    const session = { createRequestId: body.requestId, revision: 1, ops, stageReceipts: new Map() };
    this.sessions.set(id, session);
    this.serve(id);

    return jsonReply(this.view(id, session));
  }

  private ensure(id: string, snapshot?: { revision?: number; ops?: OntologyEditOp[] }) {
    const live = this.sessions.get(id);

    if (live || !snapshot) return live;

    const rebuilt = {
      revision: Math.max(1, snapshot.revision ?? 0),
      ops: snapshot.ops ?? [],
      stageReceipts: new Map(),
    };

    this.sessions.set(id, rebuilt);

    return rebuilt;
  }

  private stage(id: string, request: FakeFetchRequest) {
    const body = readBody(request);

    if (!body.requestId) return refused("guarded stage requires a request ID");

    if (!body.ops?.length) return refused("ops are required");

    if (this.refusedValue && body.ops.some((op) => op.value === this.refusedValue))
      return refused("Please reload");
    const session = this.ensure(id, body.snapshot);

    if (!session) return refused(`edit session "${id}" not found`);
    const receipt = session.stageReceipts.get(body.requestId);

    if (receipt) return receipt.clone();

    if (!body.expectedRevision || body.expectedRevision !== session.revision) {
      return refused(
        `edit session revision changed: expected ${body.expectedRevision}, current ${session.revision}`,
      );
    }

    if (body.expectedWitness !== this.view(id, session).sessionWitness)
      return refused("edit session witness changed");

    const next = new Map(body.replace ? [] : session.ops.map((op) => [operationKey(op), op]));

    for (const op of body.ops.map(canonicalOp)) next.set(operationKey(op), op);
    session.ops = [...next.values()].filter(
      (op) =>
        !this.vault.has(operationKey(op)) || this.vault.get(operationKey(op)) !== writtenValue(op),
    );
    session.revision += 1;
    const response = jsonReply(this.view(id, session));
    session.stageReceipts.set(body.requestId, response.clone());

    return response;
  }

  private preview(id: string, request: FakeFetchRequest) {
    const session = this.ensure(id, readBody(request).snapshot);

    return session ? jsonReply(this.view(id, session)) : refused(`edit session "${id}" not found`);
  }

  private commit(id: string, request: FakeFetchRequest) {
    const body = readBody(request);
    const requestId = body.requestId ?? "";
    const receipt = this.commitReceipts.get(requestId);

    if (receipt) {
      const submission = sorted(body.snapshot?.ops);

      return body.snapshot && receipt.submission !== `${id}|${body.expectedRevision}|${submission}`
        ? refused(`commit request id "${requestId}" was reused for a different submission`)
        : jsonReply(receipt.response);
    }

    const session = this.ensure(id, body.snapshot);

    if (!session) return refused(`edit session "${id}" not found`);

    if (!body.expectedRevision || body.expectedRevision !== session.revision) {
      return refused(
        `edit session revision changed: expected ${body.expectedRevision}, current ${session.revision}`,
      );
    }

    if (
      body.expectedWitness !== this.view(id, session).sessionWitness ||
      sorted(body.snapshot?.ops) !== sorted(session.ops)
    )
      return refused("edit session witness changed");

    const written = session.ops.filter(
      (op) => this.vault.get(operationKey(op)) !== writtenValue(op),
    );

    for (const op of written) this.vault.set(operationKey(op), writtenValue(op));
    const submission = `${id}|${body.expectedRevision}|${sorted(session.ops)}`;
    session.ops = [];
    session.revision += 1;

    const response = this.view(id, session, {
      committedWitness: body.expectedWitness,
      outcome: written.length > 0 ? "committed" : "unchanged",
    });

    this.commitReceipts.set(requestId, { submission, response });

    return jsonReply(response);
  }
}

const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

function wrapper({ children }: PropsWithChildren) {
  return (
    <QueryClientProvider client={client}>
      <OntologyEditSessionProvider vaultKey="/model-vault">{children}</OntologyEditSessionProvider>
    </QueryClientProvider>
  );
}

/** A page load: a fresh provider over the same tab storage. */
function loadPage() {
  return renderHook(() => useOntologyEditSession(), { wrapper });
}

function storedSnapshot() {
  return JSON.parse(
    localStorage.getItem(`rhizome:ontology-edit-session:%2Fmodel-vault:${TAB}`) || "null",
  );
}

async function sendsCommit(count: number) {
  await waitFor(() =>
    expect(http.calls.filter((call) => call.path.endsWith("/commit"))).toHaveLength(count),
  );
}

describe("useOntologyEditSession model paths", () => {
  beforeEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    sessionStorage.setItem("rhizome:ontology-edit-session:tab-id", TAB);
  });

  const field = setX("first");

  const source: OntologyEditOp = {
    id: "source-b",
    kind: "setSource",
    path: "notes/b.md",
    markdown: "second",
    previousMarkdown: "base",
    expected: { sourceHash: "hash", sourceContent: "base" },
  };

  const sameNote: OntologyEditOp = { ...source, id: "source-a", path: field.path };
  const otherField: OntologyEditOp = { ...field, id: "field-b", path: source.path };
  const extra: OntologyEditOp = { ...field, id: "field-c", path: "notes/c.md" };
  const newer = setX("newer");
  const edited: OntologyEditOp = { ...source, markdown: "newer" };

  const cases: [
    name: string,
    before: OntologyEditOp[],
    keep: OntologyEditOp,
    queue: OntologyEditOp[],
    accepted?: OntologyEditOp[],
  ][] = [
    ["save", [field, source], source, []],
    ["reload", [field, source], source, []],
    ["queued field", [field, source], source, [newer], [newer, source]],
    ["queued source", [field, source], source, [edited], [field, edited]],
    ["source then field", [sameNote, field], sameNote, [source], [sameNote, field, source]],
    [
      "intervening edit",
      [sameNote, field],
      sameNote,
      [extra, source],
      [sameNote, field, extra, source],
    ],
    ["refused field on the same note", [sameNote, field], sameNote, [newer]],
    ["refused field on another note", [source, field], source, [newer]],
    ["refused source", [field, otherField], field, [sameNote]],
  ];

  it.each(cases)(
    "keeps the ordered draft after a refused partial discard: %s",
    async (name, before, keep, queue, accepted) => {
      const server = new EditSessionServer();
      let page = loadPage();
      await act(async () => {
        await page.result.current.stageOps(before);
      });
      const api = `/api/v1/edit-sessions/${storedSnapshot().sessionId}`;
      let discardId: string | undefined;
      http.on("POST", api + "/stage", () => refused("structure changed"), {
        when: (request) => {
          const { requestId } = readBody(request);
          discardId ??= requestId;

          return !accepted || requestId === discardId;
        },
      });
      await act(async () => {
        const discard = page.result.current.replaceOps([keep]);
        const pending = queue.map((op) => page.result.current.stageOps([op]));
        await expect(discard).rejects.toThrow("structure changed");

        for (const stage of pending) {
          if (accepted) await stage;
          else await expect(stage).rejects.toThrow("structure changed");
        }
      });
      const draft = accepted ?? before;
      const visible = page.result.current.session?.ops;
      const backup = storedSnapshot().ops;

      if (name === "reload") {
        page.unmount();
        page = loadPage();
        await waitFor(() => expect(page.result.current.busy).toBe(false));
        expect(page.result.current.session?.ops).toEqual(draft);
      }

      if (accepted && queue.at(-1)?.kind === "setSource") {
        const stages = http.requests("POST", api + "/stage").map(readBody);
        expect(stages.at(-1)?.ops).toEqual(draft);
      }

      await act(async () => {
        await page.result.current.commit();
      });

      for (const op of draft)
        expect(server.vault.get(operationKey(op))).toBe(op.markdown ?? op.value);
      expect(visible).toEqual(draft);
      expect(backup).toEqual(draft);
      expect(readBody(http.requests("POST", api + "/commit")[0]).snapshot?.ops).toEqual(draft);
      expect(storedSnapshot()).toBeNull();
    },
  );

  it("restores the full draft when a partial discard hits a revision conflict", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    await act(async () => {
      await page.result.current.stageOps([field, source]);
    });

    const api = `/api/v1/edit-sessions/${storedSnapshot().sessionId}`;
    http.on("POST", api + "/stage", () =>
      refused("edit session revision changed: expected 0, current 1"),
    );

    await act(async () => {
      await expect(page.result.current.replaceOps([source])).rejects.toThrow(
        "edit session revision changed",
      );
    });

    expect(page.result.current.session?.ops).toEqual([field, source]);
    expect(storedSnapshot().ops).toEqual([field, source]);

    await act(async () => {
      await page.result.current.commit();
    });

    for (const op of [field, source]) {
      expect(server.vault.get(operationKey(op))).toBe(op.markdown ?? op.value);
    }

    expect(readBody(http.requests("POST", api + "/commit")[0]).snapshot?.ops).toEqual([
      field,
      source,
    ]);
    expect(storedSnapshot()).toBeNull();
  });

  // NewestEditShown: outside a restore, the editor shows the newest edit the
  // user made unless the server refused it or the user discarded it.
  // Bug: a restore whose request fails leaves sessionRef null, so the backed-up
  // edit is hidden and Save has no session to commit.
  it("shows a backed-up edit after a reload whose restore request fails", async () => {
    const server = new EditSessionServer();
    const page1 = loadPage();
    const create = server.hold("create");

    // 1. UserEdits, 2. StageRuns: the create request is on the wire.
    let staging!: Promise<unknown>;
    act(() => {
      staging = page1.result.current.stageOps([setX("1")]).catch(() => undefined);
    });
    // 3. UserReloads: the page goes away with the create in flight.
    page1.unmount();
    const id = storedSnapshot().sessionId;
    const restore = server.hold("preview");
    server.serve(id);
    // 4. RestoreRuns.
    const page2 = loadPage();
    // 5. OrphanLands: the old page's create reaches the server.
    await act(async () => {
      create.land();
      await staging;
    });
    // 6. RequestDropped, 7. RestoreReplies.
    await act(async () => restore.drop());
    await waitFor(() => expect(page2.result.current.busy).toBe(false));

    expect(storedSnapshot().ops).toEqual([setX("1")]);
    expect(page2.result.current.session?.ops).toEqual([setX("1")]);
  });

  // HeldSaveStaysRetryable: a Save the client holds for retry is one the
  // server can still accept.
  // Bug: a commit that never reached the server stays held with its old
  // expectedRevision. The edit typed during that Save then stages and moves
  // the revision, so every later Save resends a submission the server refuses.
  it("can still save after a Save request never reached the server", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    // 1-4. UserEdits, StageRuns, ServerHandles, StageReplies.
    await act(async () => {
      await page.result.current.stageOps([setX("1")]);
    });
    const commit = server.hold("commit");
    // 5. UserSaves, 6. CommitRuns.
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    // 7. UserEdits while Save is in flight.
    let typed!: Promise<unknown>;
    act(() => {
      typed = page.result.current.stageOps([setX("2")]);
    });
    // 8. RequestDropped, 9. CommitReplies, 10-11. StageRuns, ServerHandles.
    await act(async () => {
      commit.drop();
      await saving;
      await typed;
    });
    expect(server.vault.has("field-x")).toBe(false);

    // The user presses Save again.
    await act(async () => {
      await page.result.current.commit();
    });

    expect(page.result.current.error).toBeNull();
    expect(server.vault.get("field-x")).toBe("1");
    expect(storedSnapshot().ops).toEqual([setX("2")]);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("2");
  });

  // NoStaleRevisionRefusal: the server never refuses an edit or a Save
  // because the client sent a revision it should have known was out of date.
  // Bug: a commit that landed but lost its reply leaves serverRevisionRef one
  // behind, so the edit typed during that Save is refused and rolled back.
  it("keeps an edit typed during a Save whose reply is lost", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    // 1-4. UserEdits, StageRuns, ServerHandles, StageReplies.
    await act(async () => {
      await page.result.current.stageOps([setX("1")]);
    });
    const commit = server.hold("commit");
    // 5. UserSaves, 6. CommitRuns.
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    // 7. UserEdits while Save is in flight.
    let typed!: Promise<unknown>;
    act(() => {
      typed = page.result.current.stageOps([setX("2")]);
    });
    // 8. ServerHandles, 9. ResponseLost, 10. CommitReplies,
    // 11. StageRuns, 12. ServerHandles.
    let staged: unknown;
    await act(async () => {
      commit.loseReply();
      await saving;
      staged = await typed.catch((err: Error) => err);
    });

    expect(server.vault.get("field-x")).toBe("1");
    expect(staged).not.toBeInstanceOf(Error);
    expect(page.result.current.session?.ops).toEqual([setX("2")]);
    server.restart();
    await act(async () => {
      await page.result.current.commit();
    });
    expect(page.result.current.notice).toBe("Saved earlier changes");
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("2");
  });

  // SaveWritesWhatYouSaw: a Save that reports success wrote the value the
  // editor showed when the user pressed Save.
  // Bug: after a reload, the restore adopts the in-flight Save and shows the
  // edit typed during it as staged, but the server never received that edit
  // and transportDirty stays false, so the next Save commits nothing.
  it("writes an edit typed during a Save that a reload interrupted", async () => {
    const server = new EditSessionServer();
    const page1 = loadPage();

    // 1-4. UserEdits, StageRuns, ServerHandles, StageReplies.
    await act(async () => {
      await page1.result.current.stageOps([setX("1")]);
    });
    const orphan = server.hold("commit");
    // 5. UserSaves, 6. CommitRuns.
    act(() => {
      void page1.result.current.commit();
    });
    await sendsCommit(1);
    // 7. UserEdits while Save is in flight.
    act(() => {
      void page1.result.current.stageOps([setX("2")]).catch(() => undefined);
    });
    // 8. UserReloads: the commit request is left on the wire. An unmounted
    // hook would still send its queued stage; a reloaded page never does.
    page1.unmount();
    server.cutOff("stage");
    const restore = server.hold("commit");
    // 9. RestoreRuns: the backup holds the Save, so the restore resends it.
    const page2 = loadPage();
    await sendsCommit(2);
    // 10. OrphanLands.
    await act(async () => orphan.land());
    expect(server.vault.get("field-x")).toBe("1");
    // 11. ServerHandles, 12. RestoreReplies.
    await act(async () => restore.land());
    await waitFor(() => expect(page2.result.current.busy).toBe(false));
    expect(page2.result.current.notice).toBe("Saved earlier changes");
    expect(page2.result.current.session?.ops).toEqual([setX("2")]);

    // 13. UserSaves, 14. CommitRuns, 15. ServerHandles, 16. CommitReplies.
    await act(async () => {
      await page2.result.current.commit();
    });

    expect(page2.result.current.notice).toBe("Saved");
    expect(server.vault.get("field-x")).toBe("2");
  });

  it("keeps the draft through a clean preview, a second reload, and an edit during restore", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const create = server.hold("create");
    act(() => {
      void page.result.current.stageOps([setX("1")]).catch(() => undefined);
    });
    const id = storedSnapshot().sessionId;
    page.unmount();
    server.serve(id);
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    expect(restored.result.current.session?.ops).toEqual([setX("1")]);
    restored.unmount();
    await act(async () => create.drop());
    server.otherStage(id, []);
    const preview = server.hold("preview");
    const again = loadPage();
    const y = { ...setX("2"), id: "field-y", field: "y" };
    let staging!: Promise<unknown>;
    act(() => {
      staging = again.result.current.stageOps([y]);
    });
    expect(storedSnapshot().ops).toEqual([setX("1"), y]);
    await act(async () => {
      preview.land();
      await staging;
    });
    expect(storedSnapshot().ops).toEqual([setX("1"), y]);
    server.restart();
    await act(async () => {
      await again.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("1");
    expect(server.vault.get("field-y")).toBe("2");
  });

  it("does not overwrite another page's stage after a revision refusal", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("first")]);
    });
    server.otherStage(storedSnapshot().sessionId, [setX("other")]);
    await act(async () => {
      await page.result.current.stageOps([setX("mine")]).catch(() => undefined);
    });
    expect(page.result.current.session?.ops).toEqual([setX("mine")]);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(storedSnapshot().ops).toEqual([setX("mine")]);
    expect(page.result.current.notice).toBeNull();
    expect(server.vault.has("field-x")).toBe(false);
  });

  it("does not discard a prototype-named edit from a later Save", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("first")]);
    });
    const commit = server.hold("commit");
    let saved!: Promise<unknown>;
    act(() => {
      saved = page.result.current.commit();
    });
    await sendsCommit(1);

    const edits = ["__proto__", "constructor", "toString"].map((id) => ({
      ...setX("next"),
      field: id,
      id,
    }));

    await act(async () => {
      const stage = page.result.current.stageOps(edits);
      commit.land();
      await saved;
      await stage;
    });
    expect(storedSnapshot().ops).toEqual(edits);
    await act(async () => {
      await page.result.current.commit();
    });

    for (const op of edits) expect(server.vault.get(op.id)).toBe("next");
  });

  it("keeps a restored backup out of active reads when preview refuses it", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("draft")]);
    });
    const id = storedSnapshot().sessionId;
    page.unmount();
    const preview = `/api/v1/edit-sessions/${id}/preview`;
    http.on("POST", preview, () => refused("Unavailable base"));

    const restored = renderHook(
      () => ({ editor: useOntologyEditSession(), active: useActiveEditSession() }),
      { wrapper },
    );

    await waitFor(() => expect(restored.result.current.editor.busy).toBe(false));
    expect(restored.result.current.editor.session?.ops).toEqual([setX("draft")]);
    expect(restored.result.current.editor.error).toContain("Unavailable base");
    expect(restored.result.current.active).toBeNull();
    server.serve(id);
    await act(async () => {
      await restored.result.current.editor.commit();
    });
    expect(server.vault.get("field-x")).toBe("draft");
  });

  it("replays a stage lost after acceptance without reviving a removed edit", async () => {
    const server = new EditSessionServer();
    const y = { ...setX("remove"), id: "field-y", field: "y" };
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("keep"), y]);
    });
    const gate = server.hold("stage");
    let staging!: Promise<unknown>;
    act(() => {
      staging = page.result.current.replaceOps([setX("keep")]).catch(() => undefined);
    });
    await waitFor(() =>
      expect(http.calls.filter((call) => call.path.endsWith("/stage"))).toHaveLength(1),
    );
    const retry = server.hold("stage");
    await act(async () => gate.loseReply());
    await waitFor(() =>
      expect(http.calls.filter((call) => call.path.endsWith("/stage"))).toHaveLength(2),
    );
    await act(async () => {
      retry.drop();
      await staging;
    });
    page.unmount();
    const recovered = loadPage();
    await waitFor(() => expect(recovered.result.current.busy).toBe(false));
    expect(storedSnapshot().ops).toEqual([setX("keep")]);
    await act(async () => {
      await recovered.result.current.commit();
    });
    expect(server.vault.has("field-y")).toBe(false);
    expect(server.vault.get("field-x")).toBe("keep");
  });

  it("keeps the queued Save's new field witness when the earlier Save finishes", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const field = (value: string) => ({
      ...setX(value),
      expected: { field: { kind: "scalar" as const, scalar: "base" } },
    });

    await act(async () => {
      await page.result.current.stageOps([field("1")]);
    });
    const gate = server.hold("commit");
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    await act(async () => {
      const typed = page.result.current.stageOps([field("2")]);
      const queued = page.result.current.commit();
      gate.land();
      await Promise.all([saving, typed, queued]);
    });
    const commits = http.calls.filter((call) => call.path.endsWith("/commit"));
    expect(commits).toHaveLength(2);
    expect(readBody(commits[1]).snapshot?.ops?.[0].expected?.field).toEqual({
      kind: "scalar",
      scalar: "1",
    });
    expect(server.vault.get("field-x")).toBe("2");
  });

  it("keeps a Save pending if a reply lacks the matching committed witness", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("draft")]);
    });
    const id = storedSnapshot().sessionId;
    http.on("POST", `/api/v1/edit-sessions/${id}/commit`, () =>
      jsonReply({
        sessionId: id,
        status: "clean",
        revision: 2,
        outcome: "unchanged",
        sessionWitness: "new",
        committedWitness: "different",
        hasUncommittedChanges: false,
      }),
    );
    await act(async () => {
      await page.result.current.commit();
    });
    expect(page.result.current.notice).toBeNull();
    expect(storedSnapshot().ops).toEqual([setX("draft")]);
    server.serve(id);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("draft");
  });

  it("can Save a canonical field after losing the create reply", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const lost = server.hold("create");
    let create!: Promise<unknown>;
    act(() => {
      create = page.result.current
        .stageOps([{ ...setX("mine"), fieldValue: { kind: "scalar", scalar: "mine" } }])
        .catch(() => undefined);
    });
    await act(async () => {
      lost.loseReply();
      await create;
    });
    page.unmount();
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("mine");
  });

  it("keeps the next edit when an older stage is refused during retry", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("first")]);
    });
    const id = storedSnapshot().sessionId;
    const endpoint = `/api/v1/edit-sessions/${id}/stage`;
    http.on("POST", endpoint, () => {
      throw new TypeError("offline");
    });
    await act(async () => {
      await page.result.current.stageOps([setX("invalid")]).catch(() => undefined);
    });
    server.serve(id);
    server.refusedValue = "invalid";
    await act(async () => {
      await page.result.current.stageOps([setX("corrected")]).catch(() => undefined);
    });
    expect(storedSnapshot().ops).toEqual([setX("corrected")]);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("corrected");
  });

  it("creates only the surviving edits after an earlier create is refused", async () => {
    const server = new EditSessionServer();
    server.refusedValue = "invalid";
    const page = loadPage();
    const y = { ...setX("valid"), id: "field-y", field: "y" };
    await act(async () => {
      await Promise.allSettled([
        page.result.current.stageOps([setX("invalid")]),
        page.result.current.stageOps([y]),
      ]);
    });
    expect(storedSnapshot()?.ops).toEqual([y]);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-y")).toBe("valid");
  });

  it("keeps the accepted read overlay during a new stage and after refusal", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("first")]);
    });
    const gate = server.hold("stage");
    server.refusedValue = "invalid";
    let stage!: Promise<unknown>;
    act(() => {
      stage = page.result.current.stageOps([setX("invalid")]).catch(() => undefined);
    });
    expect(page.result.current.session?.revision).toBe(1);
    await act(async () => {
      gate.land();
      await stage;
    });
    expect(page.result.current.session?.revision).toBe(1);
    expect(page.result.current.session?.ops).toEqual([setX("first")]);
  });

  it("checks a raw click from an interrupted create before Save", async () => {
    const server = new EditSessionServer();
    server.refusedValue = "stale-click";
    const page = loadPage();
    const lost = server.hold("create");

    const click = {
      ...setX("stale-click"),
      id: "click",
      nodeId: "notes/a.md#item-70",
      field: "done",
    };

    let create!: Promise<unknown>;
    act(() => {
      create = page.result.current.stageOps([setX("keep"), click]).catch(() => undefined);
    });
    const id = storedSnapshot().sessionId;
    await act(async () => {
      lost.drop();
      await create;
    });
    page.unmount();
    server.serve(id);
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    expect(restored.result.current.session?.ops).toEqual([setX("keep")]);
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("keep");
  });

  it("recovers a legacy revision-zero Save as draft work before committing", async () => {
    const server = new EditSessionServer();
    const id = "legacy-session";
    const snapshot = { sessionId: id, revision: 0, version: 3, ops: [setX("legacy")] };
    localStorage.setItem(
      `rhizome:ontology-edit-session:%2Fmodel-vault:${TAB}`,
      JSON.stringify({
        ...snapshot,
        pendingCommit: {
          requestId: "unconfirmed",
          expectedRevision: 0,
          snapshot,
          boundaryOps: snapshot.ops,
          boundaryRevisions: { "field-x": 1 },
        },
      }),
    );
    server.serve(id);
    const page = loadPage();
    await waitFor(() => expect(page.result.current.busy).toBe(false));
    expect(server.vault.has("field-x")).toBe(false);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("legacy");
    const commits = http.calls.filter((call) => call.path.endsWith("/commit"));
    expect(commits).toHaveLength(1);
    expect(readBody(commits[0]).expectedRevision).toBe(1);
  });

  it("stages an edit typed during Save recovery in the follow-up session", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("old")]);
    });
    const oldId = storedSnapshot().sessionId;
    const gate = server.hold("commit");
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    await act(async () => {
      gate.loseReply();
      await saving;
    });
    page.unmount();

    const replay = server.hold("commit");
    const restored = loadPage();
    await sendsCommit(2);
    await act(async () => {
      const typing = restored.result.current.stageOps([setX("new")]);
      replay.land();
      await typing;
    });
    expect(restored.result.current.error).toBeNull();
    expect(storedSnapshot().sessionId === oldId).toBe(false);
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("new");
  });

  it("recovers a cleared field when create omits empty values from the reply", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const lost = server.hold("create");
    let create!: Promise<unknown>;
    act(() => {
      create = page.result.current
        .stageOps([{ ...setX(""), fieldValue: { kind: "unset" } }])
        .catch(() => undefined);
    });
    await act(async () => {
      lost.loseReply();
      await create;
    });
    page.unmount();
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(restored.result.current.notice).toBe("Saved");
    expect(storedSnapshot()).toBeNull();
    const commits = http.calls.filter((call) => call.path.endsWith("/commit"));
    expect(commits).toHaveLength(1);
    expect(readBody(commits[0]).snapshot?.ops?.[0].fieldValue).toEqual({ kind: "unset" });
  });

  it("drops a refused raw click when it was the only edit before reload", async () => {
    const server = new EditSessionServer();
    server.refusedValue = "stale-click";
    const page = loadPage();
    const lost = server.hold("create");

    const click = {
      ...setX("stale-click"),
      id: "click",
      nodeId: "notes/a.md#item-70",
      field: "done",
    };

    let create!: Promise<unknown>;
    act(() => {
      create = page.result.current.stageOps([click]).catch(() => undefined);
    });
    const id = storedSnapshot().sessionId;
    await act(async () => {
      lost.drop();
      await create;
    });
    page.unmount();
    server.serve(id);
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    expect(storedSnapshot()).toBeNull();
    expect(restored.result.current.error).toContain("Please reload");
    await act(async () => {
      await restored.result.current.stageOps([setX("valid")]);
      await restored.result.current.commit();
    });
    expect(server.vault.has("click")).toBe(false);
    expect(server.vault.get("field-x")).toBe("valid");
  });

  it("does not report a queued Save when the edit it covered was refused", async () => {
    const server = new EditSessionServer();
    server.refusedValue = "invalid";
    const page = loadPage();
    const y = { ...setX("later"), id: "field-y", field: "y" };
    await act(async () => {
      const first = page.result.current.stageOps([setX("invalid")]).catch(() => undefined);
      const saving = page.result.current.commit();
      const typing = page.result.current.stageOps([y]);
      await Promise.all([first, saving, typing]);
    });
    expect(page.result.current.notice).toBeNull();
    expect(http.calls.filter((call) => call.path.endsWith("/commit"))).toHaveLength(0);
    expect(storedSnapshot().ops).toEqual([y]);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get("field-y")).toBe("later");
  });

  it("saves the latest field edit when a custom view supplies no operation ID", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const field = (scalar: string): OntologyEditOp => ({
      kind: "setField",
      path: "notes/a.md",
      field: "status",
      fieldValue: { kind: "scalar", scalar },
    });

    await act(async () => {
      await page.result.current.stageOps([field("first")]);
      await page.result.current.stageOps([field("latest")]);
    });
    expect(storedSnapshot().ops).toHaveLength(1);
    expect(storedSnapshot().ops[0].fieldValue).toEqual({ kind: "scalar", scalar: "latest" });
    await act(async () => {
      await page.result.current.commit();
    });
    expect([...server.vault.values()]).toEqual(["latest"]);
  });

  it("retains the create identity through another offline Save", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const lost = server.hold("create");
    const field = { ...setX("mine"), fieldValue: { kind: "scalar" as const, scalar: "mine" } };
    let create!: Promise<unknown>;
    act(() => {
      create = page.result.current.stageOps([field]).catch(() => undefined);
    });
    await act(async () => {
      lost.loseReply();
      await create;
    });
    const preview = server.hold("preview");
    await act(async () => {
      const save = page.result.current.commit();
      preview.drop();
      await save;
    });
    page.unmount();
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("mine");
  });

  it("allows removing a missing note after a definitive Save refusal", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const kept = { ...setX("keep"), id: "other", path: "notes/b.md" };
    await act(async () => {
      await page.result.current.stageOps([setX("missing"), kept]);
    });
    const id = storedSnapshot().sessionId;
    http.on("POST", `/api/v1/edit-sessions/${id}/commit`, () =>
      jsonReply({ error: "note not found", code: "EDIT_COMMIT_REFUSED" }, 400),
    );
    await act(async () => {
      await page.result.current.commit();
    });
    server.serve(id);
    await act(async () => {
      await page.result.current.replaceOps([kept]);
      await page.result.current.commit();
    });
    expect(server.vault.has("field-x")).toBe(false);
    expect(server.vault.get("other")).toBe("keep");
  });

  it("keeps an unknown Save outcome when a retry cannot read the receipt", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("first")]);
    });
    const id = storedSnapshot().sessionId;
    const lost = server.hold("commit");
    await act(async () => {
      const saving = page.result.current.commit();
      lost.loseReply();
      await saving;
    });
    const held = storedSnapshot().pendingCommit;
    http.on("POST", `/api/v1/edit-sessions/${id}/commit`, () =>
      refused("read edit commit receipt: unavailable"),
    );
    await act(async () => {
      await page.result.current.commit();
    });
    expect(storedSnapshot().pendingCommit).toEqual(held);
    server.serve(id);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(storedSnapshot()).toBeNull();
  });

  it("starts the follow-up session with consistent source bases after a lost Save", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const first = {
      ...setX("a"),
      expected: {
        field: { kind: "scalar" as const, scalar: "base" },
        sourceHash: "h0",
        sourceContent: "original",
      },
    };

    const owner = {
      ...setX("c"),
      id: "owner",
      field: "owner",
      expected: { field: { kind: "unset" as const }, sourceHash: "h1", sourceContent: "saved" },
    };

    await act(async () => {
      await page.result.current.stageOps([first]);
    });
    const lost = server.hold("commit");
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    await act(async () => {
      const typing = page.result.current.stageOps([{ ...first, value: "b" }, owner]);
      lost.loseReply();
      await Promise.all([saving, typing]);
    });
    page.unmount();
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("field-x")).toBe("b");
    expect(server.vault.get("owner")).toBe("c");

    const create = readBody(
      http.calls.filter((call) => call.path === "/api/v1/edit-sessions").at(-1)!,
    );

    expect(create.ops?.[0].expected?.field).toEqual({ kind: "scalar", scalar: "a" });
    expect(create.ops?.[1].expected).toEqual(owner.expected);
  });

  it("does not restage a custom-view edit after the server prunes a return to disk", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const status = (scalar: string): OntologyEditOp => ({
      kind: "setField",
      path: "notes/a.md",
      field: "status",
      fieldValue: { kind: "scalar", scalar },
    });

    const key = operationKey(status("ready"));
    server.vault.set(key, "ready");
    await act(async () => {
      await page.result.current.stageOps([status("active")]);
      await page.result.current.stageOps([status("ready")]);
    });
    expect(storedSnapshot()).toBeNull();
    expect(page.result.current.session?.hasUncommittedChanges).toBe(false);
    await act(async () => {
      await page.result.current.commit();
    });
    expect(server.vault.get(key)).toBe("ready");
  });

  it("keeps newer typing while an ID-less return to the original field is in flight", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const status = (scalar: string): OntologyEditOp => ({
      kind: "setField",
      path: "notes/a.md",
      field: "status",
      fieldValue: { kind: "scalar", scalar },
    });

    const key = operationKey(status("ready"));
    server.vault.set(key, "ready");
    await act(async () => {
      await page.result.current.stageOps([status("active")]);
    });
    const gate = server.hold("stage");
    let undo!: Promise<unknown>;
    act(() => {
      undo = page.result.current.stageOps([status("ready")]);
    });
    await waitFor(() =>
      expect(http.calls.filter((call) => call.path.endsWith("/stage"))).toHaveLength(1),
    );
    const later = server.hold("stage");
    let typing!: Promise<unknown>;
    act(() => {
      typing = page.result.current.stageOps([status("done")]);
    });
    await act(async () => {
      gate.land();
      await undo;
    });
    expect(storedSnapshot().ops).toHaveLength(1);
    expect(storedSnapshot().ops[0].fieldValue).toEqual({ kind: "scalar", scalar: "done" });
    await act(async () => {
      later.land();
      await typing;
      await page.result.current.commit();
    });
    expect(server.vault.get(key)).toBe("done");
  });

  it("rebases a later HTML list edit on the value confirmed by the Save receipt", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const tags = (tag: string): OntologyEditOp => ({
      id: "tags",
      kind: "setRootMetadataList",
      path: "reports/a.html",
      field: "tags",
      values: [tag],
      fieldValue: { kind: "list", items: [tag] },
      expected: { field: { kind: "list", items: ["before"] } },
    });

    await act(async () => {
      await page.result.current.stageOps([tags("first")]);
    });
    const gate = server.hold("commit");
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    await act(async () => {
      const typed = page.result.current.stageOps([tags("latest")]);
      gate.land();
      await Promise.all([saving, typed]);
    });
    const stages = http.calls.filter((call) => call.path.endsWith("/stage"));
    expect(readBody(stages[0]).ops?.[0].expected?.field).toEqual({
      kind: "list",
      items: ["first"],
    });
  });

  it("keeps the other field's expected value when the same Save changed its source", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const old = { sourceHash: "h0", sourceContent: "original" };

    const first = {
      ...setX("a"),
      expected: { field: { kind: "scalar" as const, scalar: "base" }, ...old },
    };

    const owner = {
      ...setX("b"),
      id: "owner",
      field: "owner",
      expected: { field: { kind: "scalar" as const, scalar: "old-owner" }, ...old },
    };

    const priority = {
      ...setX("c"),
      id: "priority",
      field: "priority",
      expected: { field: { kind: "unset" as const }, sourceHash: "h1", sourceContent: "saved" },
    };

    await act(async () => {
      await page.result.current.stageOps([first]);
    });
    const lost = server.hold("commit");
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    await act(async () => {
      const typing = page.result.current.stageOps([owner]);
      lost.loseReply();
      await Promise.all([saving, typing]);
    });
    page.unmount();
    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    await act(async () => {
      await restored.result.current.stageOps([priority]).catch(() => undefined);
    });
    expect(storedSnapshot().ops).toHaveLength(2);

    const create = readBody(
      http.calls.filter((call) => call.path === "/api/v1/edit-sessions").at(-1)!,
    );

    expect(create.ops?.[0].expected?.field).toEqual(owner.expected.field);
    expect(create.ops?.[1].expected).toEqual(priority.expected);
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("owner")).toBe("b");
    expect(server.vault.get("priority")).toBe("c");
  });

  it("recognizes both source revisions from a Save with two fields on one note", async () => {
    const server = new EditSessionServer();
    const page = loadPage();

    const field = (name: string, value: string, source: string): OntologyEditOp => ({
      id: name,
      kind: "setField",
      path: "notes/a.md",
      field: name,
      value,
      expected: {
        field: { kind: "unset" },
        sourceHash: source,
        sourceContent: source + " content",
      },
    });

    const status = field("status", "active", "original");
    const owner = field("owner", "Pat", "with status");
    await act(async () => {
      await page.result.current.stageOps([status]);
      await page.result.current.stageOps([owner]);
    });

    const lost = server.hold("commit");
    let saving!: Promise<unknown>;
    act(() => {
      saving = page.result.current.commit();
    });
    await sendsCommit(1);
    await act(async () => {
      const typed = page.result.current.stageOps([field("status", "done", "with owner")]);
      lost.loseReply();
      await Promise.all([saving, typed]);
    });
    page.unmount();

    const restored = loadPage();
    await waitFor(() => expect(restored.result.current.busy).toBe(false));
    const priority = field("priority", "high", "saved");
    await act(async () => {
      await restored.result.current.stageOps([priority]);
    });

    const create = readBody(
      http.calls.filter((call) => call.path === "/api/v1/edit-sessions").at(-1)!,
    );

    expect(create.ops?.[0].expected).toEqual({ field: { kind: "scalar", scalar: "active" } });
    expect(create.ops?.[1].expected).toEqual(priority.expected);
    await act(async () => {
      await restored.result.current.commit();
    });
    expect(server.vault.get("status")).toBe("done");
    expect(server.vault.get("owner")).toBe("Pat");
    expect(server.vault.get("priority")).toBe("high");
  });

  it("saves both custom-view fields after one stage and its retry were offline", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    await act(async () => {
      await page.result.current.stageOps([setX("seed")]);
    });
    const id = storedSnapshot().sessionId;
    http.on("POST", `/api/v1/edit-sessions/${id}/stage`, () => {
      throw new TypeError("offline");
    });
    await act(async () => {
      await page.result.current.stageOps([viewField("status", "active")]).catch(() => undefined);
      await page.result.current.stageOps([viewField("owner", "Pat")]).catch(() => undefined);
    });
    expect(storedSnapshot().ops).toHaveLength(3);
    server.serve(id);
    await act(async () => {
      await page.result.current.commit();
    });
    expect([...server.vault.values()].sort()).toEqual(["Pat", "active", "seed"]);
    expect(page.result.current.notice).toBe("Saved");
    expect(storedSnapshot()).toBeNull();
  });

  it("writes both custom-view fields at Save and keeps the later replacement", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const create = server.hold("create");
    let first!: Promise<unknown>;
    act(() => {
      first = page.result.current.stageOps([
        viewField("status", "active"),
        viewField("owner", "Pat"),
      ]);
    });
    await waitFor(() =>
      expect(http.calls.filter((call) => call.path === "/api/v1/edit-sessions")).toHaveLength(1),
    );
    await act(async () => {
      const saved = page.result.current.commit();
      const later = page.result.current.stageOps([viewField("status", "done")]);
      create.land();
      await Promise.all([first, saved, later]);
    });
    expect([...server.vault.values()].sort()).toEqual(["Pat", "active"]);
    expect(storedSnapshot().ops).toHaveLength(1);
    expect(storedSnapshot().ops[0].fieldValue).toEqual({ kind: "scalar", scalar: "done" });
    await act(async () => {
      await page.result.current.commit();
    });
    expect([...server.vault.values()].sort()).toEqual(["Pat", "done"]);
  });

  it("keeps the new row revision when a sibling inherits both the offset and fingerprint", async () => {
    new EditSessionServer();
    const page = loadPage();
    const path = "notes/a.md#item-160";

    const edit = (rowRevision: string, scalar: string) => ({
      ...viewField("priority", scalar),
      id: "field:notes%2Fa.md%23item-160:item-160:priority",
      path,
      nodeId: path,
      structuralFingerprint: "same",
      expected: { rowRevision, field: { kind: "scalar" as const, scalar: "ok" } },
    });

    await act(async () => {
      await page.result.current.stageOps([edit("disk", "urgent")]);
      await page.result.current.stageOps([edit("shown", "low")]);
    });
    const request = readBody(http.calls.filter((call) => call.path.endsWith("/stage")).at(-1)!);
    expect(request.ops?.[0].expected?.rowRevision).toBe("shown");
    expect(storedSnapshot().ops).toHaveLength(2);
  });

  for (const entry of ["kit", "table"]) {
    it(`keeps the ${entry} edit on the sibling that moved into an earlier offset`, async () => {
      const server = new EditSessionServer();
      const page = loadPage();
      const path = "notes/a.md#item-120";

      const id =
        entry === "table"
          ? `field:${encodeURIComponent(path)}:${encodeURIComponent(path)}:status`
          : undefined;

      const previous = {
        ...viewField("status", "active"),
        id,
        path,
        nodeId: path,
        structuralFingerprint: "C",
        expected:
          entry === "table" ? { field: { kind: "scalar" as const, scalar: "queued" } } : undefined,
      };

      const moved = {
        ...viewField("status", "blocked"),
        id,
        path,
        nodeId: path,
        structuralFingerprint: "B",
        expected:
          entry === "table" ? { field: { kind: "scalar" as const, scalar: "ready" } } : undefined,
      };

      await act(async () => {
        await page.result.current.stageOps([previous]);
        await page.result.current.stageOps([setX("lengthen the earlier sibling")]);
        await page.result.current.stageOps([moved]);
        await page.result.current.stageOps([
          { ...moved, fieldValue: { kind: "scalar", scalar: "done" } },
        ]);
      });
      const lastStage = readBody(http.calls.filter((call) => call.path.endsWith("/stage")).at(-1)!);
      expect(lastStage.ops?.[0].structuralFingerprint).toBe("B");
      expect(lastStage.ops?.[0].expected ?? null).toEqual(moved.expected ?? null);
      const changes = storedSnapshot().ops.filter((op: OntologyEditOp) => op.field === "status");
      expect(changes.map((op: OntologyEditOp) => op.structuralFingerprint)).toEqual(["C", "B"]);
      await act(async () => {
        await page.result.current.commit();
      });
      expect(server.vault.get(changes[0].id)).toBe("active");
      expect(server.vault.get(changes[1].id)).toBe("done");
    });
  }

  it("lets a custom view undo a field restored with the old companion ID", async () => {
    const server = new EditSessionServer();
    const page = loadPage();
    const oldID = "op-0123456789abcdef";
    server.vault.set(oldID, "ready");
    await act(async () => {
      await page.result.current.stageOps([{ ...viewField("status", "active"), id: oldID }]);
    });
    page.unmount();
    const reopened = loadPage();
    await waitFor(() => expect(reopened.result.current.busy).toBe(false));
    await act(async () => {
      await reopened.result.current.stageOps([viewField("status", "ready")]);
    });
    expect(reopened.result.current.session?.ops ?? []).toEqual([]);
    expect([...server.vault.values()]).toEqual(["ready"]);
  });

  for (const target of ["shifted item", "renamed section"]) {
    it(`does not revive the old field when the server confirms undo for a ${target}`, async () => {
      const server = new EditSessionServer();
      const page = loadPage();

      const first = {
        ...viewField("status", "active"),
        id: "field:original",
        nodeId: target === "shifted item" ? "notes/a.md#item-50" : "notes/a.md#Old",
        structuralFingerprint: "before",
      };

      const undo = {
        ...viewField("status", "ready"),
        nodeId: target === "shifted item" ? "notes/a.md#item-120" : "notes/a.md#New",
        structuralFingerprint: "preview",
      };

      const kept = setX("keep");
      await act(async () => {
        await page.result.current.stageOps([first, kept]);
      });
      const id = storedSnapshot().sessionId;
      http.on("POST", `/api/v1/edit-sessions/${id}/stage`, () =>
        jsonReply(server.otherStage(id, [kept])),
      );
      await act(async () => {
        await page.result.current.stageOps([undo]);
      });
      expect(storedSnapshot().ops).toEqual([kept]);
      server.serve(id);
      await act(async () => {
        await page.result.current.commit();
      });
      expect([...server.vault.values()]).toEqual(["keep"]);
    });
  }
});
