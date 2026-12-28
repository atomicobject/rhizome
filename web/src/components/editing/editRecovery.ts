import { hashKey } from "@tanstack/react-query";
import {
  ApiError,
  commitOntologyEditSession,
  stageOntologyEditSession,
} from "../../api/publicClient";
import type { OntologyEditOp, OntologyEditSessionResponse } from "../../api/types";
import {
  editCommitSucceeded,
  operationKey,
  rebaseCommittedFieldWitnesses,
  remapCommittedEditOps,
  toSnapshot,
  type AcceptedEditSession,
  type PendingCommitSubmission,
  type PendingStage,
} from "./editSessionState";

export function checkpoint(session: OntologyEditSessionResponse): AcceptedEditSession {
  const snapshot = toSnapshot(session);

  if (!snapshot) throw new Error("Missing edit session");

  return { snapshot, witness: session.sessionWitness };
}

export function sameEdits(a: OntologyEditOp[] = [], b: OntologyEditOp[] = []) {
  return hashKey(a) === hashKey(b);
}

export function sameBases(
  a: OntologyEditSessionResponse["baseDocuments"] = [],
  b: OntologyEditSessionResponse["baseDocuments"] = [],
) {
  return (
    a.length === b.length &&
    a.every((base, i) => base.notePath === b[i].notePath && base.fingerprint === b[i].fingerprint)
  );
}

export function refusedEdit(cause: unknown) {
  return (
    cause instanceof ApiError &&
    cause.status >= 400 &&
    cause.status < 500 &&
    cause.status !== 408 &&
    cause.status !== 429 &&
    !isDivergence(cause)
  );
}

export function matchesCreate(request: PendingStage, next: OntologyEditSessionResponse) {
  if (next.revision !== 1) return false;

  if (next.createRequestId) return next.createRequestId === request.requestId;

  if (next.sessionWitness || request.ops.length !== next.ops?.length) return false;

  return request.ops.every((sent, index) => {
    const received = next.ops![index];

    const canonical = {
      ...sent,
      id: sent.id || received.id,
      nodeId: sent.nodeId || received.nodeId,
      structuralFingerprint: sent.structuralFingerprint || received.structuralFingerprint,
    };

    return hashKey([legacyOperation(canonical)]) === hashKey([legacyOperation(received)]);
  });
}

function legacyOperation(op: OntologyEditOp) {
  const field = (value: OntologyEditOp["fieldValue"]) => {
    if (value?.kind === "scalar") return { kind: value.kind, scalar: value.scalar };

    if (value?.kind === "list") return { kind: value.kind, items: value.items ?? [] };

    if (value?.kind === "unset") return { kind: value.kind };
  };

  const expected = op.expected;

  const wire = Object.fromEntries(
    Object.entries(op).filter(
      ([, v]) => v !== "" && v !== 0 && !(Array.isArray(v) && v.length === 0),
    ),
  );

  return {
    ...wire,
    fieldValue: field(op.fieldValue),
    expected: expected && {
      field: field(expected.field),
      rowRevision: expected.rowRevision,
      sourceHash: expected.sourceHash || undefined,
      sourceContent: expected.sourceContent || undefined,
    },
  };
}

export function isRepairOverlap(cause: unknown) {
  return (
    cause instanceof ApiError && cause.status === 503 && cause.code === "REPAIR_MANUAL_OVERLAP"
  );
}

export function isDivergence(cause: unknown) {
  return (
    cause instanceof ApiError &&
    /^edit session (revision changed|witness changed: current revision|".+" already exists)/.test(
      cause.message,
    )
  );
}

export function revisionOf(accepted: AcceptedEditSession) {
  const revision = accepted.snapshot.revision;

  if (!revision || revision < 1 || !Number.isSafeInteger(revision))
    throw new Error("Waiting for the server to confirm the edit revision.");

  return revision;
}

export async function sendStage(accepted: AcceptedEditSession, stage: PendingStage) {
  const { snapshot, witness } = accepted;
  const { requestId, ops, replace } = stage;

  const request = {
    requestId,
    ops,
    replace,
    expectedRevision: revisionOf(accepted),
    expectedWitness: witness,
  };

  const id = snapshot.sessionId!;
  let next: OntologyEditSessionResponse;

  try {
    next = await stageOntologyEditSession(id, request);
  } catch (error) {
    if (isDivergence(error) || isRepairOverlap(error)) throw error;
    next = await stageOntologyEditSession(id, { ...request, snapshot });
  }

  if (
    witness &&
    (!next.sessionWitness ||
      next.sessionId !== id ||
      next.revision !== request.expectedRevision + 1)
  )
    throw new Error("The server did not confirm this stage.");

  return next;
}

export async function sendCommit(submission: PendingCommitSubmission) {
  const { snapshot, expectedWitness, expectedRevision, requestId } = submission;

  if (!expectedRevision || !snapshot.sessionId || snapshot.revision !== expectedRevision)
    throw new Error("The saved draft has no confirmed revision.");

  const next = await commitOntologyEditSession(snapshot.sessionId, snapshot, {
    requestId,
    expectedRevision,
    expectedWitness,
  });

  if (
    editCommitSucceeded(next) &&
    expectedWitness &&
    (next.committedWitness !== expectedWitness ||
      next.sessionId !== snapshot.sessionId ||
      next.revision !== expectedRevision + 1 ||
      !next.sessionWitness ||
      (next.outcome !== "committed" && next.outcome !== "unchanged") ||
      next.hasUncommittedChanges)
  )
    throw new Error("The server did not confirm this Save.");

  return next;
}

export function saveBoundary(
  ops: OntologyEditOp[],
  boundary: Map<string, number>,
  draft: OntologyEditOp[],
  revisions: Map<string, number>,
) {
  const live = new Map(draft.map((op) => [operationKey(op), op]));

  return ops.flatMap((op) => {
    const key = operationKey(op);
    const current = live.get(key);

    if ((revisions.get(key) ?? 0) <= (boundary.get(key) ?? 0)) return current ? [current] : [];

    if (!current || current.expected?.rowRevision !== op.expected?.rowRevision) return [op];
    const { path, nodeId, structuralFingerprint, expected } = current;

    return [{ ...op, path, nodeId, structuralFingerprint, expected }];
  });
}

export function remainingEdits(
  ops: OntologyEditOp[],
  revisions: Map<string, number>,
  submission: PendingCommitSubmission,
  next: OntologyEditSessionResponse,
) {
  const boundary = new Map(Object.entries(submission.boundaryRevisions));

  const newer = ops.filter((op) => {
    const key = operationKey(op);

    return !boundary.has(key) || (revisions.get(key) ?? 0) > boundary.get(key)!;
  });

  for (const [key, revision] of boundary) {
    if ((revisions.get(key) ?? 0) <= revision) revisions.delete(key);
  }

  return remapCommittedEditOps(
    rebaseCommittedFieldWitnesses(newer, submission.boundaryOps),
    next.refLineage ?? [],
  );
}
