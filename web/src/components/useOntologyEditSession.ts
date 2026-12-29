import {
  INITIAL_EDIT_READ_LIFECYCLE,
  type EditReadLifecycle,
  forgetCommittedStagedReads,
} from "../staging/stagedQuery";
import { changeSummary } from "../staging/stagedState";
import { useQueryClient } from "@tanstack/react-query";
import {
  createContext,
  createElement,
  type PropsWithChildren,
  useCallback,
  useContext,
  useEffect,
  useEffectEvent,
  useMemo,
  useRef,
  useState,
} from "react";

import {
  ApiError,
  createOntologyEditSession,
  deleteOntologyEditSession,
  previewOntologyEditSession,
} from "../api/publicClient";
import { queryKeys } from "../api/queryKeys";
import type { NodeWorkspace, OntologyEditOp, OntologyEditSessionResponse } from "../api/types";
import {
  cloneOps,
  editCommitSucceeded,
  compactOperations,
  consolidateSourceOperations,
  mergeBaseDocuments,
  identifyFieldEdit,
  newEditRequestID,
  newEditSessionID,
  operationKey,
  persistSnapshot,
  readStoredSnapshot,
  type AcceptedEditSession,
  type PendingStage,
  toSnapshot,
  type PendingCommitSubmission,
} from "./editing/editSessionState";
import {
  checkpoint,
  isRepairOverlap,
  matchesCreate,
  refusedEdit,
  isDivergence,
  remainingEdits,
  revisionOf,
  sameEdits,
  sameBases,
  saveBoundary,
  sendCommit,
  sendStage,
} from "./editing/editRecovery";
import { clearPersistedEditorDraft, EDITOR_REJECTED_EVENT } from "./editing/draftStorage";

type StageBase = {
  ops: OntologyEditOp[];
  revisions: Map<string, number>;
};

function useOntologyEditSessionState(vaultKey: string | null) {
  const queryClient = useQueryClient();
  const [session, setSession] = useState<OntologyEditSessionResponse | null>(null);
  const [editing, setEditing] = useState(false);
  const [pendingCount, setPendingCount] = useState(0);

  const [restoring, setRestoring] = useState(() =>
    Boolean(readStoredSnapshot(vaultKey)?.sessionId),
  );

  const [restoredVaultKey, setRestoredVaultKey] = useState(vaultKey);
  const restoringRef = useRef(restoring);
  const [saving, setSaving] = useState(false);
  // Discard deletes the whole session, so edits made while it runs are refused
  // rather than queued behind it and then wiped.
  const discardsRef = useRef(0);

  const [readLifecycle, setReadLifecycle] = useState<EditReadLifecycle>(
    INITIAL_EDIT_READ_LIFECYCLE,
  );

  const [error, setError] = useState<string | null>(null);
  const [warnings, setWarnings] = useState<string[]>([]);
  const [storageWarning, setStorageWarning] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const sessionRef = useRef<OntologyEditSessionResponse | null>(null);
  const localOpsRef = useRef<OntologyEditOp[]>([]);
  const acknowledgedItems = useRef(new WeakSet<OntologyEditOp>());
  const localRevisionsRef = useRef(new Map<string, number>());
  const acceptedRevisionsRef = useRef(new Map<string, number>());
  const localRevisionClockRef = useRef(0);
  const refusals = useRef(0);
  const accepted = useRef<AcceptedEditSession | null>(null);
  const pendingStage = useRef<PendingStage | undefined>(undefined);
  const needsPreview = useRef(false);
  const transportDirtyRef = useRef(false);
  // Workspaces the last save returned, built from the written files. The index
  // catches up asynchronously, so panes apply these instead of re-reading.
  const [savedWorkspaces, setSavedWorkspaces] = useState<NodeWorkspace[]>(NO_WORKSPACES);
  // Rendered mirror of transportDirtyRef: local edits the server rows do not reflect yet.
  const [transportDirty, setTransportDirty] = useState(false);
  const pendingCommitRef = useRef<PendingCommitSubmission | undefined>(undefined);
  const actionChainRef = useRef<Promise<StageBase | void>>(Promise.resolve());
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;

    return () => {
      mountedRef.current = false;
    };
  }, []);

  const beginOperation = useCallback(() => {
    if (mountedRef.current) setPendingCount((count) => count + 1);
  }, []);

  const finishOperation = useCallback(() => {
    if (mountedRef.current) setPendingCount((count) => Math.max(0, count - 1));
  }, []);

  const applySession = useCallback(
    (next: OntologyEditSessionResponse | null) => {
      sessionRef.current = next;

      if (next === null) {
        accepted.current = null;
        pendingStage.current = undefined;
        needsPreview.current = false;
        transportDirtyRef.current = false;
        setTransportDirty(false);
      }

      if (!mountedRef.current) return;
      setSession(next);
      setStorageWarning(
        persistSnapshot(
          vaultKey,
          next,
          pendingCommitRef.current,
          Object.fromEntries(localRevisionsRef.current),
          acknowledgedItems.current,
          accepted.current,
          pendingStage.current,
        ),
      );
    },
    [vaultKey],
  );

  const applyServerSession = useCallback(
    (next: OntologyEditSessionResponse) => {
      accepted.current = checkpoint(next);
      needsPreview.current = false;
      const localOps = localOpsRef.current;
      const dirty = !sameEdits(next.ops, localOps);

      for (const op of localOps) {
        if (op.nodeId?.includes("#item-") && op.structuralFingerprint && next.ops?.includes(op))
          acknowledgedItems.current.add(op);
      }

      transportDirtyRef.current = dirty;
      setTransportDirty(dirty);
      applySession(
        dirty
          ? {
              ...next,
              readSnapshot: accepted.current.snapshot,
              ops: localOps,
              hasUncommittedChanges: true,
              status: next.status === "conflicted" ? next.status : "dirty",
              baseDocuments: mergeBaseDocuments(next.baseDocuments, localOps),
            }
          : next,
      );
    },
    [applySession],
  );

  const acknowledgeServerSession = useCallback(
    (next: OntologyEditSessionResponse, submittedRevisions: Map<string, number>) => {
      const before = localOpsRef.current;
      let anonymousRevision = -1;

      for (const op of before) {
        if (!op.id)
          anonymousRevision = Math.max(
            anonymousRevision,
            submittedRevisions.get(operationKey(op)) ?? -1,
          );
      }

      let through = anonymousRevision;

      if (next.sessionWitness) {
        for (const revision of submittedRevisions.values()) through = Math.max(through, revision);
      }

      const prior = new Map(accepted.current?.snapshot.ops?.map((op) => [operationKey(op), op]));
      const authoritative = new Map((next.ops || []).map((op) => [operationKey(op), op]));
      localOpsRef.current = localOpsRef.current.flatMap((op) => {
        const key = operationKey(op);
        const submittedRevision = submittedRevisions.get(key);
        const localRevision = localRevisionsRef.current.get(key) || 0;

        // Undo through a preview address can retire an earlier ID. Follow the
        // server's result for that exact accepted edit, never a newer draft.
        const original = prior.get(key);
        const stillAccepted = original && localRevision <= through && sameEdits([original], [op]);

        if (submittedRevision === undefined && !acknowledgedItems.current.has(op) && !stillAccepted)
          return [op];

        if (submittedRevision !== undefined && localRevision > submittedRevision) return [op];

        const canonical =
          authoritative.get(key) ??
          (!next.sessionWitness
            ? authoritative.get(operationKey({ ...op, id: undefined }))
            : undefined);

        if (canonical) return [canonical];
        localRevisionsRef.current.delete(key);

        return [];
      });
      const byKey = new Map(localOpsRef.current.map((op) => [operationKey(op), op]));

      if (anonymousRevision >= 0) {
        const canonical = (next.ops || []).filter(
          (op) => byKey.has(operationKey(op)) || !prior.has(operationKey(op)),
        );

        localOpsRef.current = compactOperations(canonical, localOpsRef.current, {
          reorder: (op) => {
            const key = operationKey(op);
            const submittedRevision = submittedRevisions.get(key);

            return (
              submittedRevision !== undefined &&
              (localRevisionsRef.current.get(key) || 0) > submittedRevision
            );
          },
        });
      }

      applyServerSession(next);
    },
    [applyServerSession],
  );

  const stage = useCallback(
    async (request: PendingStage) => {
      const base = accepted.current;

      if (!base) throw new Error("No confirmed edit session");
      pendingStage.current = request;
      applySession(sessionRef.current);
      let next: OntologyEditSessionResponse;

      try {
        next = await sendStage(base, request);
      } catch (error) {
        if (refusedEdit(error) || isRepairOverlap(error)) {
          pendingStage.current = undefined;
          applySession(sessionRef.current);
        }

        throw error;
      }

      pendingStage.current = undefined;
      const submittedRevisions = new Map(Object.entries(request.revisions));

      for (const [key, revision] of submittedRevisions) {
        acceptedRevisionsRef.current.set(key, revision);
      }

      acknowledgeServerSession(next, submittedRevisions);

      return next;
    },
    [acknowledgeServerSession, applySession],
  );

  const create = useCallback(
    async (ops: OntologyEditOp[], revisions: Map<string, number>) => {
      const current = sessionRef.current;

      if (!current) throw new Error("Edit session was cleared before staging");
      const requestId = newEditRequestID("create");
      pendingStage.current = { requestId, ops, revisions: Object.fromEntries(revisions) };
      applySession(current);
      let next: OntologyEditSessionResponse;

      try {
        next = await createOntologyEditSession(ops, current.sessionId, requestId);
      } catch (error) {
        if (isRepairOverlap(error)) {
          pendingStage.current = undefined;
          applySession(sessionRef.current);
        }

        throw error;
      }

      pendingStage.current = undefined;

      for (const [key, revision] of revisions) {
        acceptedRevisionsRef.current.set(key, revision);
      }

      acknowledgeServerSession(next, revisions);

      return next;
    },
    [acknowledgeServerSession, applySession],
  );

  const adoptCommit = useCallback(
    (
      submission: PendingCommitSubmission,
      next: OntologyEditSessionResponse,
      followUp: "new" | "current",
    ) => {
      pendingCommitRef.current = undefined;
      setWarnings(next.warnings || []);
      setError(next.outcome === "failed" ? "Couldn't save. Your changes are still staged." : null);

      if (!editCommitSucceeded(next)) {
        applySession({
          ...sessionRef.current,
          ...next,
          ops: localOpsRef.current,
          hasUncommittedChanges: true,
          revision: transportDirtyRef.current ? undefined : submission.expectedRevision,
          baseDocuments: submission.snapshot.baseDocuments,
          sessionWitness: submission.expectedWitness,
        });
        needsPreview.current = followUp === "new";
        setReadLifecycle((before) => ({
          ...before,
          outcome: next.outcome === "conflicted" ? "conflicted" : "failed",
        }));

        return sessionRef.current;
      }

      const remaining = remainingEdits(
        localOpsRef.current,
        localRevisionsRef.current,
        submission,
        next,
      );

      for (const [key, revision] of Object.entries(submission.boundaryRevisions)) {
        if ((localRevisionsRef.current.get(key) || 0) <= revision) {
          acceptedRevisionsRef.current.delete(key);
        }
      }

      localOpsRef.current = remaining;
      setReadLifecycle((before) => ({
        revision: before.revision + 1,
        outcome: "saved",
        savedSession: { ...next, ops: submission.boundaryOps },
      }));
      forgetCommittedStagedReads(queryClient);

      if (!remaining.length) {
        setSavedWorkspaces(next.workspaces ?? NO_WORKSPACES);
        applySession(null);
        setNotice("Saved");

        return next;
      }

      accepted.current =
        followUp === "new"
          ? null
          : checkpoint({ ...next, ops: [], baseDocuments: [], baseFingerprints: {} });
      needsPreview.current = false;
      transportDirtyRef.current = true;
      setTransportDirty(true);

      const draft: OntologyEditSessionResponse = {
        sessionId: followUp === "new" ? newEditSessionID() : next.sessionId,
        createdAt: next.createdAt,
        updatedAt: next.updatedAt,
        status: "dirty",
        ops: remaining,
        hasUncommittedChanges: true,
        baseDocuments: mergeBaseDocuments([], remaining),
      };

      applySession(draft);
      setNotice("Saved earlier changes");

      return draft;
    },
    [applySession, queryClient],
  );

  const reconcile = useCallback(
    async (id: string, cancelled: () => boolean = () => false) => {
      const base = accepted.current;

      const next = await previewOntologyEditSession(
        id,
        base?.snapshot ?? {
          version: 3,
          sessionId: id,
          ops: [],
          baseDocuments: [],
        },
      );

      if (cancelled()) return null;

      if (base?.witness && !next.sessionWitness) throw new Error("Missing edit session witness");
      const outstanding = pendingStage.current;

      if (outstanding && !base) {
        if (next.sessionId === id && matchesCreate(outstanding, next)) {
          pendingStage.current = undefined;
          acknowledgeServerSession(next, new Map(Object.entries(outstanding.revisions)));

          return next;
        }

        if (!next.ops?.length) pendingStage.current = undefined;
      }

      if (outstanding && base) {
        let reply: OntologyEditSessionResponse;

        try {
          reply = await sendStage(base, outstanding);
        } catch (error) {
          if (cancelled()) return null;

          if (
            refusedEdit(error) &&
            next.sessionWitness === base.witness &&
            next.revision === base.snapshot.revision
          ) {
            if (outstanding.ops.every(isPendingClick)) {
              const refused = new Map(Object.entries(outstanding.revisions));
              localOpsRef.current = localOpsRef.current.filter((op) => {
                const key = operationKey(op);

                return !refused.has(key) || localRevisionsRef.current.get(key) !== refused.get(key);
              });
            }

            pendingStage.current = undefined;
            applyServerSession(next);
          }

          throw error;
        }

        if (cancelled()) return null;

        if (
          base.witness
            ? next.sessionWitness !== base.witness && reply.sessionWitness !== next.sessionWitness
            : next.revision !== base.snapshot.revision &&
              (next.revision !== reply.revision || !sameEdits(next.ops, reply.ops))
        )
          throw new Error(
            "Another page changed this draft. Your local changes are still backed up.",
          );
        pendingStage.current = undefined;
        acknowledgeServerSession(reply, new Map(Object.entries(outstanding.revisions)));

        return reply;
      }

      if (
        (base?.witness && !sameBases(next.baseDocuments, base.snapshot.baseDocuments)) ||
        (!sameEdits(next.ops, base?.snapshot.ops) && !sameEdits(next.ops, localOpsRef.current))
      )
        throw new Error("Another page changed this draft. Your local changes are still backed up.");
      applyServerSession(next);

      return next;
    },
    [acknowledgeServerSession, applyServerSession],
  );

  const resumeClicks = useEffectEvent((clicks: OntologyEditOp[]) => {
    for (const click of clicks) void stageOps([click]).catch(() => undefined);
  });

  useEffect(() => {
    let cancelled = false;
    acceptedRevisionsRef.current.clear();
    const snapshot = readStoredSnapshot(vaultKey);

    if (!snapshot?.sessionId) {
      restoringRef.current = false;
      setRestoring(false);
      setRestoredVaultKey(vaultKey);

      return () => {
        cancelled = true;
      };
    }

    restoringRef.current = true;
    setRestoring(true);
    const { sessionId } = snapshot;
    const legacy = snapshot.accepted === undefined;
    const submittedKeys = new Set(snapshot.pendingStage?.ops.map(operationKey));
    localOpsRef.current = legacy
      ? snapshot.ops || []
      : (snapshot.ops || []).map((op) =>
          submittedKeys.has(operationKey(op)) ? op : identifyFieldEdit(op),
        );
    localRevisionsRef.current = new Map(Object.entries(snapshot.localRevisions || {}));
    localRevisionClockRef.current = Math.max(0, ...localRevisionsRef.current.values());
    pendingCommitRef.current =
      snapshot.pendingCommit ||
      (snapshot.pendingCommitRequestId
        ? {
            requestId: snapshot.pendingCommitRequestId,
            expectedRevision: snapshot.revision || 0,
            snapshot,
            boundaryOps: cloneOps(snapshot.ops || []),
            boundaryRevisions: Object.fromEntries(localRevisionsRef.current),
          }
        : undefined);

    if (!pendingCommitRef.current?.expectedRevision) pendingCommitRef.current = undefined;
    const pending = localOpsRef.current.filter(isPendingClick);
    const known = new Set(snapshot.acknowledgedItemKeys);

    for (const op of localOpsRef.current) {
      if (known.has(operationKey(op))) acknowledgedItems.current.add(op);
    }

    const verified = localOpsRef.current.filter((op) => !pending.includes(op));
    accepted.current =
      legacy && snapshot.revision
        ? { snapshot: toSnapshot({ ...snapshot, ops: verified })! }
        : (snapshot.accepted ?? null);
    pendingStage.current = snapshot.pendingStage;
    needsPreview.current = true;
    const now = new Date().toISOString();

    const backup: OntologyEditSessionResponse = {
      sessionId,
      status: "dirty",
      ops: localOpsRef.current,
      hasUncommittedChanges: true,
      createdAt: now,
      updatedAt: now,
      baseDocuments: mergeBaseDocuments(snapshot.baseDocuments, localOpsRef.current),
    };

    sessionRef.current = backup;
    setSession(backup);
    transportDirtyRef.current = true;
    setTransportDirty(true);
    setEditing(true);
    beginOperation();

    const restored = actionChainRef.current
      .catch(() => undefined)
      .then(async () => {
        const stopped = () => cancelled || !mountedRef.current;

        if (stopped()) return;
        const submission = pendingCommitRef.current;

        if (submission) {
          const result = await sendCommit(submission);

          if (!stopped()) adoptCommit(submission, result, "new");

          return;
        }

        const next = legacy
          ? await previewOntologyEditSession(sessionId, toSnapshot({ ...snapshot, ops: verified }))
          : await reconcile(sessionId, stopped);

        if (!next || stopped()) return;

        if (legacy) {
          const advanced = (next.revision ?? 0) > (snapshot.revision ?? 0);
          localOpsRef.current = localOpsRef.current.filter(
            (op) => !pending.includes(op) && !(advanced && known.has(operationKey(op))),
          );

          if (advanced && pending.length)
            localOpsRef.current = compactOperations(next.ops || [], localOpsRef.current, {
              reorder: () => false,
            });
          applyServerSession(next);
          resumeClicks(pending);
        } else {
          const clicks = localOpsRef.current.filter(
            (op) => pending.includes(op) && isPendingClick(op),
          );

          if (clicks.length) {
            localOpsRef.current = localOpsRef.current.filter((op) => !clicks.includes(op));
            resumeClicks(clicks);
          }
        }

        setError(null);
        setWarnings(next.warnings || []);
      })
      .catch((err) => {
        if (mountedRef.current && !cancelled) {
          if (isDivergence(err) || commitRefused(err)) {
            pendingCommitRef.current = undefined;
            pendingStage.current = undefined;
            applySession(sessionRef.current);
          }

          setError(err instanceof Error ? err.message : "Failed to restore edits");
        }
      })
      .finally(() => {
        finishOperation();

        if (cancelled || !mountedRef.current) return;
        restoringRef.current = false;
        setRestoring(false);
        setRestoredVaultKey(vaultKey);
      });

    actionChainRef.current = settled(restored);

    return () => {
      cancelled = true;
    };
  }, [
    adoptCommit,
    applyServerSession,
    applySession,
    beginOperation,
    finishOperation,
    reconcile,
    vaultKey,
  ]);

  const stageOps = useCallback(
    async (ops: OntologyEditOp[], options: { replace?: boolean } = {}) => {
      if (ops.length === 0) return sessionRef.current;

      if (discardsRef.current > 0) {
        setError(DISCARD_IN_FLIGHT);
        throw new Error(DISCARD_IN_FLIGHT);
      }

      setSavedWorkspaces(NO_WORKSPACES);
      const previous = sessionRef.current;
      const fallbackIds = new Map<number, string>();

      const assignOpID = (index: number) => {
        let id = fallbackIds.get(index);

        if (!id) {
          id = newEditRequestID("op");
          fallbackIds.set(index, id);
        }

        return id;
      };

      let base: StageBase = {
        ops: localOpsRef.current,
        revisions: new Map(localRevisionsRef.current),
      };

      const prepare = () => {
        const { current, incoming } = consolidateSourceOperations(
          options.replace ? [] : base.ops,
          ops,
          previous?.baseDocuments,
          assignOpID,
        );

        for (let i = 0; i < incoming.length; i++) {
          if (incoming[i].id && !fallbackIds.has(i)) fallbackIds.set(i, incoming[i].id!);
        }

        return {
          incoming,
          optimisticOps: options.replace ? incoming : compactOperations(current, incoming),
        };
      };

      let { incoming, optimisticOps } = prepare();
      const sourceConsolidated = incoming.some((op) => op.kind === "setSource");
      localOpsRef.current = optimisticOps;

      const ownRevisions = new Map<string, number>();

      for (const op of incoming) {
        const key = operationKey(op);
        localRevisionClockRef.current += 1;
        ownRevisions.set(key, localRevisionClockRef.current);
        localRevisionsRef.current.set(key, localRevisionClockRef.current);
      }

      const stagedRevision = (key: string) => ownRevisions.get(key) ?? base.revisions.get(key);

      // The server refused these edits, so retrying cannot help. Put back what
      // they replaced, unless a newer local edit already did, so the rest of
      // the session still saves and the edited controls show the saved value.
      const rollBack = () => {
        refusals.current++;

        const superseded = (key: string) =>
          localRevisionsRef.current.get(key) !== stagedRevision(key);

        const afterKeys = new Set(optimisticOps.map(operationKey));

        const keys = new Set([
          ...incoming.map(operationKey),
          ...base.ops.map(operationKey).filter((key) => !afterKeys.has(key)),
        ]);

        const retained = localOpsRef.current.filter((op) => {
          const key = operationKey(op);

          return !keys.has(key) || superseded(key);
        });

        const laterSources = retained.filter(
          (op) => op.kind === "setSource" && superseded(operationKey(op)),
        );

        const stillPresent = new Set(retained.map(operationKey));

        const before = base.ops.filter((op) => {
          const key = operationKey(op);

          return stillPresent.has(key) || (keys.has(key) && !superseded(key));
        });

        const restored = compactOperations(
          consolidateSourceOperations(before, laterSources, previous?.baseDocuments).current,
          retained,
          { reorder: (op) => superseded(operationKey(op)) },
        );

        for (const key of keys) {
          if (superseded(key)) continue;
          const revision = base.revisions.get(key);

          if (revision === undefined) localRevisionsRef.current.delete(key);
          else localRevisionsRef.current.set(key, revision);
          clearPersistedEditorDraft(vaultKey, key);
          window.dispatchEvent(
            new CustomEvent(EDITOR_REJECTED_EVENT, { detail: { operationTarget: key } }),
          );
        }

        localOpsRef.current = restored;
        const current = sessionRef.current;

        applySession(
          restored.length === 0 && !previous?.sessionId
            ? null
            : current && {
                ...current,
                ops: restored,
                hasUncommittedChanges: restored.length > 0,
              },
        );
      };

      const optimisticSessionID = previous?.sessionId || newEditSessionID();
      const now = new Date().toISOString();
      applySession({
        ...previous,
        sessionId: optimisticSessionID,
        status: "dirty",
        readSnapshot: previous?.revision ? accepted.current?.snapshot : undefined,
        ops: optimisticOps,
        hasUncommittedChanges: true,
        baseDocuments: mergeBaseDocuments(previous?.baseDocuments, optimisticOps),
        createdAt: previous?.createdAt || now,
        updatedAt: now,
      });
      beginOperation();

      let submitting = false;
      let recovery: StageBase | undefined;

      const pending = actionChainRef.current
        .catch(() => undefined)
        .then(async (restored) => {
          // A queued edit needs the restored draft for both rollback and whole-file staging.
          if (restored) {
            const previousIncoming = incoming;
            base = restored;
            ({ incoming, optimisticOps } = prepare());

            const prevOwnRevisions = new Map(ownRevisions);
            const nextKeys = new Set(incoming.map(operationKey));
            let remapped = false;

            for (let i = 0; i < incoming.length; i++) {
              const oldKey = operationKey(previousIncoming[i]);
              const newKey = operationKey(incoming[i]);

              if (oldKey === newKey) continue;
              remapped = true;
              const rev = prevOwnRevisions.get(oldKey);

              if (rev === undefined) continue;

              if (!nextKeys.has(oldKey)) ownRevisions.delete(oldKey);
              ownRevisions.set(newKey, Math.max(ownRevisions.get(newKey) ?? 0, rev));

              if (localRevisionsRef.current.get(oldKey) === rev) {
                localRevisionsRef.current.delete(oldKey);
                localOpsRef.current = localOpsRef.current.filter(
                  (op) => operationKey(op) !== oldKey,
                );
              }

              if ((localRevisionsRef.current.get(newKey) ?? 0) <= rev) {
                localRevisionsRef.current.set(newKey, rev);
                localOpsRef.current = compactOperations(localOpsRef.current, [incoming[i]]);
              }
            }

            if (remapped && sessionRef.current) {
              applySession({
                ...sessionRef.current,
                ops: localOpsRef.current,
                hasUncommittedChanges: localOpsRef.current.length > 0,
              });
            }

            recovery = {
              ops: optimisticOps,
              revisions: new Map([...base.revisions, ...ownRevisions]),
            };
          }

          if (!mountedRef.current && previous?.sessionId) return null;

          if (pendingCommitRef.current) {
            transportDirtyRef.current = true;
            setTransportDirty(true);

            return sessionRef.current;
          }

          const canReplace = options.replace && accepted.current?.witness && !pendingStage.current;

          if (needsPreview.current && sessionRef.current && !canReplace)
            await reconcile(sessionRef.current.sessionId);

          if (pendingStage.current && accepted.current?.witness) {
            try {
              await stage(pendingStage.current);
            } catch (error) {
              if (!refusedEdit(error)) throw error;
            }
          }

          const pendingByKey = new Map(localOpsRef.current.map((op) => [operationKey(op), op]));
          const batch = !previous?.sessionId || sourceConsolidated ? optimisticOps : incoming;

          const submittedRevisions = new Map(
            batch.map((op) => [operationKey(op), stagedRevision(operationKey(op)) || 0]),
          );

          const transportOps = batch.map((op) => {
            const pending = pendingByKey.get(operationKey(op));

            // A save ahead of this queued stage already rebound its local op.
            // New reader input arrives with its own current strong reference.
            if (!pending || pending.expected?.rowRevision !== op.expected?.rowRevision) return op;

            const rebound = {
              ...op,
              path: pending.path,
              nodeId: pending.nodeId,
              structuralFingerprint: pending.structuralFingerprint,
            };

            if (pending.expected) rebound.expected = pending.expected;

            return rebound;
          });

          let next: OntologyEditSessionResponse;
          let sentRevisions = submittedRevisions;

          submitting = true;

          if (!accepted.current) {
            const stagedRevisions = new Map([...base.revisions, ...ownRevisions]);

            const batch = saveBoundary(
              optimisticOps,
              stagedRevisions,
              localOpsRef.current,
              localRevisionsRef.current,
            );

            sentRevisions = stagedRevisions;
            next = await create(batch, stagedRevisions);
          } else {
            next = await stage({
              requestId: newEditRequestID("stage"),
              ops: transportOps,
              replace: options.replace || sourceConsolidated,
              revisions: Object.fromEntries(submittedRevisions),
            });
          }

          if (recovery) {
            const unsent = optimisticOps.filter((op) => {
              const key = operationKey(op);

              return (
                pendingByKey.has(key) &&
                !sentRevisions.has(key) &&
                !acknowledgedItems.current.has(op) &&
                acceptedRevisionsRef.current.get(key) !== stagedRevision(key)
              );
            });

            recovery.ops = compactOperations(next.ops || [], unsent, { reorder: () => false });
          }

          setError(null);
          setWarnings(next.warnings || []);

          return next;
        })
        .catch((err) => {
          if (submitting && (refusedEdit(err) || (options.replace && isDivergence(err)))) {
            pendingStage.current = undefined;

            if (isDivergence(err)) needsPreview.current = true;

            recovery = base;
            rollBack();

            if (needsPreview.current && sessionRef.current)
              applySession({ ...sessionRef.current, revision: undefined });
            setError(`Couldn't stage ${describeOps(incoming)}: ${err.message}`);
            throw err;
          }

          if (isDivergence(err)) pendingStage.current = undefined;

          if (isDivergence(err) || !accepted.current) needsPreview.current = true;

          if (needsPreview.current && sessionRef.current)
            applySession({ ...sessionRef.current, revision: undefined });
          transportDirtyRef.current = true;
          setTransportDirty(true);
          setError(err instanceof Error ? err.message : "Failed to stage edits");
          throw err;
        })
        .finally(finishOperation);

      const nextBase = (): StageBase | undefined =>
        actionChainRef.current === chain ? undefined : recovery;

      const chain = pending.then(nextBase, nextBase);
      actionChainRef.current = chain;

      return pending;
    },
    [
      acknowledgeServerSession,
      applySession,
      beginOperation,
      create,
      finishOperation,
      reconcile,
      stage,
      vaultKey,
    ],
  );

  const preview = useCallback(async () => {
    if (!sessionRef.current?.sessionId) return null;
    beginOperation();

    const pending = actionChainRef.current
      .catch(() => undefined)
      .then(async () => {
        const currentSession = sessionRef.current;

        if (!currentSession?.sessionId) return null;

        if (pendingCommitRef.current) return currentSession;
        const next = await reconcile(currentSession.sessionId);

        if (!next) return null;
        setError(null);
        setWarnings(next.warnings || []);

        return next;
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : "Failed to preview edits");

        return sessionRef.current;
      })
      .finally(finishOperation);

    actionChainRef.current = settled(pending);

    return pending;
  }, [beginOperation, finishOperation, reconcile]);

  const commit = useCallback(async () => {
    if (!sessionRef.current?.sessionId) return null;
    const refusedBeforeSave = refusals.current;
    const boundaryOps = cloneOps(localOpsRef.current);

    const boundaryRevisions = Object.fromEntries(
      boundaryOps.map((op) => [
        operationKey(op),
        localRevisionsRef.current.get(operationKey(op)) || 0,
      ]),
    );

    setSaving(true);
    beginOperation();

    const pending = actionChainRef.current
      .catch(() => undefined)
      .then(async () => {
        const currentSession = sessionRef.current;

        if (!currentSession?.sessionId || !mountedRef.current) return null;

        if (refusedBeforeSave !== refusals.current) return null;
        let submission = pendingCommitRef.current;

        if (!submission) {
          if (needsPreview.current) await reconcile(currentSession.sessionId);

          if (pendingStage.current && accepted.current?.witness) await stage(pendingStage.current);
          const atBoundary = new Map(Object.entries(boundaryRevisions));

          const ops = saveBoundary(
            boundaryOps,
            atBoundary,
            localOpsRef.current,
            localRevisionsRef.current,
          );

          if (!accepted.current) {
            if (!ops.length) return null;
            await create(ops, atBoundary);
          } else if (transportDirtyRef.current && !sameEdits(ops, accepted.current.snapshot.ops)) {
            if (!ops.length) throw new Error("The saved edits changed while waiting to Save.");
            await stage({
              requestId: newEditRequestID("flush"),
              ops,
              replace: true,
              revisions: boundaryRevisions,
            });
          }

          const confirmed = accepted.current;

          if (!confirmed) throw new Error("Missing edit session");

          for (const op of confirmed.snapshot.ops ?? []) {
            const key = operationKey(op);

            if (!atBoundary.has(key)) atBoundary.set(key, 0);
          }

          submission = {
            requestId: newEditRequestID("commit"),
            expectedRevision: revisionOf(confirmed),
            expectedWitness: confirmed.witness,
            snapshot: confirmed.snapshot,
            boundaryOps: confirmed.snapshot.ops ?? [],
            boundaryRevisions: Object.fromEntries(atBoundary),
          };
          pendingCommitRef.current = submission;
          applySession(sessionRef.current);
        }

        const next = await sendCommit(submission);
        const visibleResult = adoptCommit(submission, next, "current");
        void queryClient.invalidateQueries({ queryKey: queryKeys.all });

        return visibleResult;
      })
      .catch((err) => {
        if (commitRefused(err) || isRepairOverlap(err)) {
          pendingCommitRef.current = undefined;

          if (!accepted.current) needsPreview.current = true;
          applySession(sessionRef.current);
        } else if (isDivergence(err) || (!accepted.current && !pendingCommitRef.current)) {
          needsPreview.current = true;

          if (isDivergence(err)) {
            pendingStage.current = undefined;
            pendingCommitRef.current = undefined;
          }

          if (sessionRef.current) applySession({ ...sessionRef.current, revision: undefined });
        }

        const reason = err instanceof Error ? err.message : "the server did not respond";
        setError(`Couldn't save: ${reason}. Your changes are still staged.`);
        setReadLifecycle((before) => ({ ...before, outcome: "failed" }));

        return sessionRef.current;
      })
      .finally(() => {
        setSaving(false);
        finishOperation();
      });

    actionChainRef.current = settled(pending);

    return pending;
  }, [
    adoptCommit,
    applySession,
    beginOperation,
    create,
    finishOperation,
    queryClient,
    reconcile,
    stage,
  ]);

  const discard = useCallback(async () => {
    beginOperation();
    discardsRef.current += 1;

    const pending = actionChainRef.current
      .catch(() => undefined)
      .then(async () => {
        const currentSession = sessionRef.current;

        if (currentSession?.sessionId) {
          try {
            await deleteOntologyEditSession(currentSession.sessionId);
          } catch (err) {
            setWarnings([
              err instanceof Error
                ? `Local edits were cleared, but the server session could not be removed: ${err.message}`
                : "Local edits were cleared, but the server session could not be removed.",
            ]);
          }
        }

        setSavedWorkspaces(NO_WORKSPACES);
        setReadLifecycle((before) => ({
          revision: before.revision + 1,
          outcome: "discarded",
          savedSession: null,
        }));
        applySession(null);
        localOpsRef.current = [];
        localRevisionsRef.current.clear();
        acceptedRevisionsRef.current.clear();
        pendingCommitRef.current = undefined;
        setError((current) => (current === DISCARD_IN_FLIGHT ? current : null));
      })
      .finally(() => {
        discardsRef.current -= 1;
        finishOperation();
      });

    actionChainRef.current = settled(pending);

    return pending;
  }, [applySession, beginOperation, finishOperation]);

  const replaceOps = useCallback(
    async (nextOps: OntologyEditOp[]) => {
      if (nextOps.length === 0) {
        await discard();

        return null;
      }

      return stageOps(nextOps, { replace: true });
    },
    [discard, stageOps],
  );

  const summary = useMemo(() => changeSummary(session), [session]);

  const startEditing = useCallback(() => {
    setNotice(null);
    setEditing(true);
  }, []);

  const stopEditing = useCallback(() => setEditing(false), []);

  const busy =
    restoredVaultKey !== vaultKey || pendingCount > 0 || restoringRef.current || restoring;

  /** Local edits the server has not accepted, e.g. after a failed stage request. */
  const unacknowledged = transportDirty && Boolean(session?.hasUncommittedChanges);

  const allWarnings = useMemo(
    () => (storageWarning ? [...warnings, storageWarning] : warnings),
    [storageWarning, warnings],
  );

  // One stable controller per state change, so context consumers and the props
  // they pass down change only when the session does.
  return useMemo(
    () => ({
      vaultKey,
      session,
      editing,
      busy,
      savedWorkspaces,
      readLifecycle,
      unacknowledged,
      saving,
      error,
      warnings: allWarnings,
      notice,
      summary,
      stageOps,
      replaceOps,
      preview,
      commit,
      discard,
      startEditing,
      stopEditing,
    }),
    [
      allWarnings,
      busy,
      commit,
      discard,
      editing,
      error,
      notice,
      preview,
      readLifecycle,
      replaceOps,
      savedWorkspaces,
      saving,
      session,
      stageOps,
      startEditing,
      stopEditing,
      summary,
      unacknowledged,
      vaultKey,
    ],
  );
}

function commitRefused(cause: unknown) {
  return cause instanceof ApiError && cause.status === 400 && cause.code === "EDIT_COMMIT_REFUSED";
}

function isPendingClick(op: OntologyEditOp) {
  return !op.structuralFingerprint && (op.nodeId || op.path).includes("#item-");
}

const NO_WORKSPACES: NodeWorkspace[] = [];

const DISCARD_IN_FLIGHT = "Discard was in progress, so the latest edit was not staged.";

function settled<T>(operation: Promise<T>): Promise<void> {
  return operation.then(
    () => undefined,
    () => undefined,
  );
}

function describeOps(ops: OntologyEditOp[]) {
  const fields = [...new Set(ops.flatMap((op) => (op.field ? [op.field] : [])))];

  return fields.length > 0 ? `the change to ${fields.join(", ")}` : "this change";
}

type OntologyEditSessionController = ReturnType<typeof useOntologyEditSessionState>;

const OntologyEditSessionContext = createContext<OntologyEditSessionController | null>(null);

export function OntologyEditSessionProvider({
  vaultKey,
  children,
}: PropsWithChildren<{ vaultKey: string | null }>) {
  const controller = useOntologyEditSessionState(vaultKey);

  return createElement(OntologyEditSessionContext.Provider, { value: controller }, children);
}

/**
 * The active edit session for staged reads, or null outside the provider
 * (tests and isolated renders read committed state).
 */
export function useActiveEditSession() {
  const session = useContext(OntologyEditSessionContext)?.session;

  return session?.revision ? session : null;
}

export function useOntologyEditSession() {
  const controller = useContext(OntologyEditSessionContext);

  if (!controller) {
    throw new Error("useOntologyEditSession requires OntologyEditSessionProvider");
  }

  return controller;
}
