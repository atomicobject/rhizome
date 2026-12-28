// Replays bug paths that a TLA+ model of useOntologyEditSession found
// (OntologyEditSession.tla). Each test is one model path, one step per model
// action, against the real hook. Each asserts the rule the model broke, so it
// fails today; `it.fails` keeps the suite green until the hook is fixed.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { beforeEach, describe, expect, it } from "vitest";

import type { OntologyEditOp, OntologyEditSessionResponse } from "../api/types";
import { jsonReply, withFakeFetch, type FakeFetchRequest } from "../test/fakeFetch";
import { operationKey } from "./editing/editSessionState";
import { OntologyEditSessionProvider, useOntologyEditSession } from "./useOntologyEditSession";

const http = withFakeFetch();

const TAB = "model-test";

const NOW = "2026-12-06T00:00:00Z";

type Action = "create" | "stage" | "preview" | "commit";

type Fate = "land" | "loseReply" | "drop";

type Session = { revision: number; ops: OntologyEditOp[]; stageReceipts: Map<string, Response> };

type CommitReceipt = { submission: string; response: OntologyEditSessionResponse };

type RequestBody = {
  sessionId?: string;
  requestId?: string;
  expectedRevision?: number;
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
      status: session.ops.length > 0 ? "dirty" : "clean",
      ops: structuredClone(session.ops),
      baseFingerprints: {},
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
    const session = { revision: 1, ops: body.ops ?? [], stageReceipts: new Map() };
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

    if (!body.ops?.length) return refused("ops are required");
    const session = this.ensure(id, body.snapshot);

    if (!session) return refused(`edit session "${id}" not found`);
    const receipt = session.stageReceipts.get(body.requestId);

    if (receipt) return receipt.clone();

    if (body.expectedRevision && body.expectedRevision !== session.revision) {
      return refused(
        `edit session revision changed: expected ${body.expectedRevision}, current ${session.revision}`,
      );
    }

    const next = new Map(body.replace ? [] : session.ops.map((op) => [operationKey(op), op]));

    for (const op of body.ops) next.set(operationKey(op), op);
    session.ops = [...next.values()];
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

    if (body.expectedRevision && body.expectedRevision !== session.revision) {
      return refused(
        `edit session revision changed: expected ${body.expectedRevision}, current ${session.revision}`,
      );
    }

    const written = session.ops.filter(
      (op) => this.vault.get(operationKey(op)) !== (op.markdown ?? op.value),
    );

    for (const op of written) this.vault.set(operationKey(op), op.markdown ?? op.value);
    const submission = `${id}|${body.expectedRevision}|${sorted(session.ops)}`;
    session.ops = [];
    session.revision += 1;

    const response = this.view(id, session, {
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

  // NewestEditShown: outside a restore, the editor shows the newest edit the
  // user made unless the server refused it or the user discarded it.
  // Bug: a restore whose request fails leaves sessionRef null, so the backed-up
  // edit is hidden and Save has no session to commit.
  it.fails("shows a backed-up edit after a reload whose restore request fails", async () => {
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
  it.fails("can still save after a Save request never reached the server", async () => {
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
    expect(server.vault.has("field-x")).toBe(true);
  });

  // NoStaleRevisionRefusal: the server never refuses an edit or a Save
  // because the client sent a revision it should have known was out of date.
  // Bug: a commit that landed but lost its reply leaves serverRevisionRef one
  // behind, so the edit typed during that Save is refused and rolled back.
  it.fails("keeps an edit typed during a Save whose reply is lost", async () => {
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
  });

  // SaveWritesWhatYouSaw: a Save that reports success wrote the value the
  // editor showed when the user pressed Save.
  // Bug: after a reload, the restore adopts the in-flight Save and shows the
  // edit typed during it as staged, but the server never received that edit
  // and transportDirty stays false, so the next Save commits nothing.
  it.fails("writes an edit typed during a Save that a reload interrupted", async () => {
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
});
