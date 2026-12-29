import { hashKey } from "@tanstack/react-query";
import {
  decodeJson,
  isCallable,
  isFiniteNumber,
  isJsonObject,
  isString,
  isStringArray,
  type JsonValue,
} from "../../api/parse";
import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  OntologyEditSessionSnapshot,
} from "../../api/types";
import { editorDraftOwner } from "./draftStorage";

export { clearPersistedEditorDrafts } from "./draftStorage";

/** A missing optional outcome succeeds only when the returned session is clean. */
export function editCommitSucceeded(session: OntologyEditSessionResponse) {
  return (
    session.outcome === "committed" ||
    session.outcome === "unchanged" ||
    (!session.outcome && !session.hasUncommittedChanges && session.status !== "conflicted")
  );
}

const STORAGE_KEY_PREFIX = "rhizome:ontology-edit-session:";

function storageKey(vaultKey: string | null): string | null {
  const owner = editorDraftOwner(vaultKey);

  return owner ? `${STORAGE_KEY_PREFIX}${encodeURIComponent(owner.vaultKey)}:${owner.tabID}` : null;
}

export function toSnapshot(
  session: OntologyEditSessionResponse | StoredEditSnapshot | null,
): OntologyEditSessionSnapshot | undefined {
  if (!session?.sessionId) return undefined;

  return {
    version: 3,
    revision: session.revision || 0,
    sessionId: session.sessionId,
    ops: session.ops || [],
    baseFingerprints: session.baseFingerprints || {},
    baseDocuments: session.baseDocuments || baseDocumentsFromOps(session.ops || []),
  };
}

export function baseDocumentsFromOps(ops: OntologyEditOp[]) {
  const documents = new Map<string, { notePath: string; fingerprint: string; content: string }>();

  for (const op of ops) {
    const fingerprint = op.expected?.sourceHash;
    const content = op.expected?.sourceContent;
    const notePath = op.path.split("#", 1)[0] || op.path;

    if (!fingerprint || content === undefined || documents.has(notePath)) continue;
    documents.set(notePath, { notePath, fingerprint, content });
  }

  return [...documents.values()];
}

export function mergeBaseDocuments(
  existing: OntologyEditSessionResponse["baseDocuments"] = [],
  ops: OntologyEditOp[],
) {
  const merged = new Map((existing || []).map((document) => [document.notePath, document]));

  for (const document of baseDocumentsFromOps(ops)) {
    if (!merged.has(document.notePath)) merged.set(document.notePath, document);
  }

  return [...merged.values()];
}

const FIELD_EDIT_KINDS = new Set(["setField", "setLinkField", "setRootMetadataList"]);

function isFieldEdit(op: OntologyEditOp): boolean {
  return FIELD_EDIT_KINDS.has(op.kind);
}

function notePathOf(op: OntologyEditOp): string {
  return op.path.split("#", 1)[0] || op.path;
}

function explicitId(op: OntologyEditOp): string {
  return op.id?.trim() || "";
}

function replaceableKey(op: OntologyEditOp): string | null {
  const id = explicitId(op);

  if (id) return id;

  if (isFieldEdit(op) || op.kind === "setSource") return operationKey(op);

  return null;
}

function mayWriteSameField(other: OntologyEditOp, op: OntologyEditOp): boolean {
  if (notePathOf(other) !== notePathOf(op)) return false;

  if (isFieldEdit(op) && isFieldEdit(other)) {
    if (other.nodeId && op.nodeId && other.nodeId !== op.nodeId) return false;

    if (
      other.structuralFingerprint &&
      op.structuralFingerprint &&
      other.structuralFingerprint !== op.structuralFingerprint
    )
      return false;

    return (
      (other.kind === "setRootMetadataList") !== (op.kind === "setRootMetadataList") ||
      (other.field || "").trim().toLowerCase() === (op.field || "").trim().toLowerCase()
    );
  }

  if (isFieldEdit(op)) {
    return (
      other.kind === "setFrontmatter" ||
      other.kind === "setSource" ||
      other.kind === "appendAlias" ||
      other.kind === "rewriteBrokenLink"
    );
  }

  if (op.kind === "setFrontmatter") {
    const property = (op.property || op.field || "").trim().toLowerCase();
    const otherProperty = (other.property || other.field || "").trim().toLowerCase();

    return (
      isFieldEdit(other) ||
      other.kind === "setSource" ||
      (other.kind === "setFrontmatter" && property === otherProperty)
    );
  }

  return other.kind === "setSource";
}

export function operationKey(op: OntologyEditOp): string {
  const id = explicitId(op);

  if (id) return id;

  return [op.kind, op.path, op.nodeId || "", op.field || op.property || op.collection || ""].join(
    ":",
  );
}

export function identifyFieldEdit(op: OntologyEditOp): OntologyEditOp {
  if (explicitId(op) || !isFieldEdit(op)) return op;

  return { ...op, id: operationKey(op) };
}

type CompactOptions = {
  reorder?: (op: OntologyEditOp) => boolean;
};

function shouldReorder(op: OntologyEditOp, options?: CompactOptions): boolean {
  return options?.reorder ? options.reorder(op) : true;
}

/** A newer replacement starts from the field value this submitted boundary saved. */
export function rebaseCommittedFieldWitnesses(ops: OntologyEditOp[], submitted: OntologyEditOp[]) {
  return ops.map((op) => {
    const expected = op.expected;

    if (expected?.rowRevision !== undefined) return op;

    if (!expected?.field || !["setField", "setLinkField", "setRootMetadataList"].includes(op.kind))
      return op;

    const saved = submitted.find(
      (base) =>
        base.kind === op.kind &&
        base.path === op.path &&
        base.nodeId === op.nodeId &&
        base.structuralFingerprint === op.structuralFingerprint &&
        base.field === op.field,
    );

    const notePath = op.path.split("#", 1)[0];
    const needsOffsetProof = !op.structuralFingerprint && (op.nodeId || op.path).includes("#item-");

    const retired =
      !needsOffsetProof &&
      expected.sourceHash &&
      submitted.some(
        (base) =>
          base.expected?.sourceHash === expected.sourceHash &&
          base.expected?.sourceContent === expected.sourceContent &&
          base.path.split("#", 1)[0] === notePath,
      );

    if (!saved && !retired) return op;
    const field = saved ? committedFieldValue(saved) : expected.field;

    return { ...op, expected: retired ? { field } : { ...expected, field } };
  });
}

function committedFieldValue(saved: OntologyEditOp) {
  return (
    saved.fieldValue ??
    (saved.kind === "setLinkField" ||
    saved.kind === "setRootMetadataList" ||
    saved.values !== undefined
      ? { kind: "list" as const, items: saved.values ?? [] }
      : { kind: "scalar" as const, scalar: saved.value ?? "" })
  );
}

/** Retarget only strong field refs whose survival a successful commit verified. */
export function remapCommittedEditOps(
  ops: OntologyEditOp[],
  lineage: NonNullable<OntologyEditSessionResponse["refLineage"]>,
) {
  return ops.map((op) => {
    if ((op.kind !== "setField" && op.kind !== "setLinkField") || !op.structuralFingerprint)
      return op;

    if (op.expected?.rowRevision !== undefined) return op;
    let mapped = op;

    for (const { original, preview } of lineage) {
      const originalPath = original.fragment
        ? `${original.notePath}#${original.fragment}`
        : original.notePath;

      if (
        mapped.path !== originalPath ||
        (mapped.nodeId ?? "") !== (original.nodeId ?? "") ||
        mapped.structuralFingerprint !== original.structuralFingerprint ||
        !preview.structuralFingerprint ||
        preview.notePath !== original.notePath ||
        preview.kind !== original.kind
      )
        continue;

      if (mapped === op) mapped = { ...op };
      // Keep the local revision key stable even when an authored kit op omitted its ID.
      mapped.id ||= operationKey(op);
      mapped.path = preview.fragment ? `${preview.notePath}#${preview.fragment}` : preview.notePath;
      mapped.nodeId = preview.nodeId;
      mapped.structuralFingerprint = preview.structuralFingerprint;
    }

    return mapped;
  });
}

export function compactOperations(
  current: OntologyEditOp[],
  incoming: OntologyEditOp[],
  options?: CompactOptions,
) {
  const out: OntologyEditOp[] = [];
  const positions = new Map<string, number>();

  const apply = (op: OntologyEditOp, allowReorder: boolean) => {
    const key = replaceableKey(op);

    if (key === null) {
      out.push(op);

      return;
    }

    const index = positions.get(key);

    if (index === undefined) {
      positions.set(key, out.length);
      out.push(op);

      return;
    }

    if (!allowReorder || !shouldReorder(op, options)) {
      out[index] = op;

      return;
    }

    let last = out.length - 1;

    while (last > index && !mayWriteSameField(out[last], op)) last--;

    for (let i = index; i < last; i++) {
      out[i] = out[i + 1];
      const movedKey = replaceableKey(out[i]);

      if (movedKey !== null) positions.set(movedKey, i);
    }

    out[last] = op;
    positions.set(key, last);
  };

  for (const op of current) apply(op, false);

  for (const op of incoming) apply(op, true);

  return out;
}

export function consolidateSourceOperations(
  current: OntologyEditOp[],
  incoming: OntologyEditOp[],
  baseDocuments: OntologyEditSessionResponse["baseDocuments"],
  assignOpID?: (index: number, op: OntologyEditOp) => string,
) {
  let nextCurrent = current;
  const targets = new Map<string, OntologyEditOp>();

  for (const op of current) {
    const key = replaceableKey(op);

    if (key !== null) targets.set(key, op);
  }

  const normalized = incoming.map((op, index) => {
    if (op.kind !== "setSource") {
      const next = keepReplacedTarget(targets, op, () =>
        assignOpID ? assignOpID(index, op) : newEditRequestID("op"),
      );

      const key = replaceableKey(next);

      if (key !== null) {
        targets.delete(key);
        targets.set(key, next);
      }

      return next;
    }

    const notePath = notePathOf(op);
    nextCurrent = nextCurrent.filter((candidate) => {
      if (notePathOf(candidate) !== notePath) return true;
      const key = replaceableKey(candidate);

      if (key !== null) targets.delete(key);

      return false;
    });
    const base = baseDocuments?.find((document) => document.notePath === notePath);

    if (!base) return op;

    return {
      ...op,
      previousMarkdown: base.content,
      expected: { ...op.expected, sourceHash: base.fingerprint, sourceContent: base.content },
    };
  });

  return { current: nextCurrent, incoming: normalized };
}

function sameFieldTarget(a: OntologyEditOp, b: OntologyEditOp) {
  if (a.kind !== b.kind || a.field !== b.field || a.path !== b.path) return false;

  if (a.expected?.rowRevision !== b.expected?.rowRevision) return false;

  if (!a.path.includes("#") && !a.nodeId?.includes("#") && !b.nodeId?.includes("#")) return true;

  if (a.nodeId !== b.nodeId) return false;

  if (a.path.includes("#^") || a.nodeId?.includes("#^")) return true;

  if (a.structuralFingerprint || b.structuralFingerprint)
    return a.structuralFingerprint === b.structuralFingerprint;

  return Boolean(
    a.expected?.sourceHash &&
    a.expected.sourceHash === b.expected?.sourceHash &&
    a.expected.sourceContent !== undefined &&
    a.expected.sourceContent === b.expected?.sourceContent,
  );
}

function sameNormalizedNarrative(a?: string, b?: string): boolean {
  const norm = (value?: string) => (value ?? "").replaceAll("\r\n", "\n").trim();
  const left = norm(a);

  return left !== "" && left === norm(b);
}

function sameExpectedSource(
  a?: OntologyEditOp["expected"],
  b?: OntologyEditOp["expected"],
): boolean {
  return Boolean(
    a?.sourceHash &&
    a.sourceHash === b?.sourceHash &&
    a.sourceContent !== undefined &&
    a.sourceContent === b?.sourceContent,
  );
}

function sameNonFieldTarget(old: OntologyEditOp, op: OntologyEditOp): boolean {
  if (old.kind !== op.kind) return false;

  if (op.kind === "setNarrative") {
    return (
      old.path === op.path &&
      (!op.nodeId || old.nodeId === op.nodeId) &&
      (!op.structuralFingerprint ||
        !old.structuralFingerprint ||
        old.structuralFingerprint === op.structuralFingerprint) &&
      old.rangeStart === op.rangeStart &&
      old.rangeEnd === op.rangeEnd &&
      (sameNormalizedNarrative(op.previousMarkdown, old.previousMarkdown) ||
        sameNormalizedNarrative(op.previousMarkdown, old.markdown))
    );
  }

  if (op.kind === "deleteNode") {
    if (old.path !== op.path || (op.nodeId && old.nodeId !== op.nodeId)) return false;

    if (op.structuralFingerprint && old.structuralFingerprint)
      return op.structuralFingerprint === old.structuralFingerprint;

    if (!op.structuralFingerprint && (op.nodeId || op.path).includes("#item-"))
      return sameExpectedSource(old.expected, op.expected);

    return true;
  }

  if (op.kind === "ensureBlockID") {
    if (
      notePathOf(old) !== notePathOf(op) ||
      (old.blockId || "") !== (op.blockId || "") ||
      (old.nodeId || "") !== (op.nodeId || "")
    )
      return false;

    if (op.structuralFingerprint || old.structuralFingerprint) {
      if (op.structuralFingerprint && old.structuralFingerprint)
        return op.structuralFingerprint === old.structuralFingerprint;

      return sameExpectedSource(old.expected, op.expected);
    }

    return old.path === op.path;
  }

  if (op.nodeId && old.nodeId !== op.nodeId) return false;

  if (op.structuralFingerprint && old.structuralFingerprint !== op.structuralFingerprint)
    return false;

  const comparable = (candidate: OntologyEditOp) => ({
    ...candidate,
    id: undefined,
    nodeId: op.nodeId ? candidate.nodeId : undefined,
    structuralFingerprint: op.structuralFingerprint ? candidate.structuralFingerprint : undefined,
  });

  return hashKey([comparable(old)]) === hashKey([comparable(op)]);
}

function mayReverseNonFieldOp(other: OntologyEditOp, op: OntologyEditOp): boolean {
  if (notePathOf(other) !== notePathOf(op)) return false;

  if (other.kind === "setSource") return true;

  switch (op.kind) {
    case "addEmbeddedNode":
      return other.kind === "deleteNode" || other.kind === "setBlockID";
    case "deleteNode":
      return (
        other.kind === "addEmbeddedNode" ||
        other.kind === "setBlockID" ||
        other.kind === "ensureBlockID"
      );
    case "rewriteBrokenLink":
      return (
        other.kind === "rewriteBrokenLink" ||
        isFieldEdit(other) ||
        other.kind === "setFrontmatter" ||
        other.kind === "setNarrative" ||
        other.kind === "insertNarrative" ||
        other.kind === "addEmbeddedNode" ||
        other.kind === "addSectionScaffold"
      );
    case "reorderCollection":
      return (
        (other.kind === "reorderCollection" &&
          (other.collection || "") === (op.collection || "")) ||
        other.kind === "addEmbeddedNode" ||
        other.kind === "deleteNode"
      );
    case "setFrontmatter": {
      if (mayWriteSameField(other, op) || other.kind === "rewriteBrokenLink") return true;

      if (other.kind !== "appendAlias") return false;
      const property = (op.property || op.field || "").trim().toLowerCase();

      return property === "aliases" || property === "alias";
    }

    case "appendAlias":
      return isFieldEdit(other) || other.kind === "setFrontmatter";
    case "setNarrative":
    case "insertNarrative":
      return other.kind === "rewriteBrokenLink";
    case "ensureBlockID":
      return other.kind === "setBlockID";
    case "setBlockID":
      return other.kind === "setBlockID" || other.kind === "ensureBlockID";
    default:
      return false;
  }
}

function findMatchingNonFieldTarget(
  targets: Map<string, OntologyEditOp>,
  op: OntologyEditOp,
): OntologyEditOp | undefined {
  const ordered = [...targets.values()];

  for (let i = ordered.length - 1; i >= 0; i--) {
    const candidate = ordered[i];

    if (sameNonFieldTarget(candidate, op)) return candidate;

    if (mayReverseNonFieldOp(candidate, op)) return undefined;
  }

  return undefined;
}

function keepReplacedTarget(
  targets: Map<string, OntologyEditOp>,
  op: OntologyEditOp,
  nextOpID: () => string,
): OntologyEditOp {
  if (isFieldEdit(op)) {
    let replaced = targets.get(operationKey(op));
    // A different sibling can occupy the same preview offset. Reuse a field
    // only if the target agrees, including edits saved under older IDs.
    const collision = replaced && !sameFieldTarget(replaced, op);

    if (collision || (!replaced && !op.id))
      replaced = [...targets.values()].find((old) => sameFieldTarget(old, op));

    if (!replaced)
      return collision ? { ...op, id: newEditRequestID("field") } : identifyFieldEdit(op);

    return {
      ...op,
      id: operationKey(replaced),
      path: replaced.path,
      nodeId: replaced.nodeId,
      structuralFingerprint: replaced.structuralFingerprint,
      expected: replaced.expected ?? op.expected,
    };
  }

  const id = explicitId(op);

  if (!id) {
    const replaced = findMatchingNonFieldTarget(targets, op);

    if (!replaced) return { ...op, id: nextOpID() };

    const merged: OntologyEditOp = {
      ...op,
      id: operationKey(replaced),
      path: replaced.path,
      nodeId: replaced.nodeId,
      structuralFingerprint: replaced.structuralFingerprint,
      expected: replaced.expected ?? op.expected,
    };

    if (op.kind === "setNarrative" && replaced.previousMarkdown) {
      merged.previousMarkdown = replaced.previousMarkdown;
    }

    if (op.kind === "deleteNode") {
      merged.collection = replaced.collection;
    }

    return merged;
  }

  const replaced = targets.get(id);

  if (!replaced || replaced.kind !== op.kind || notePathOf(replaced) !== notePathOf(op)) return op;

  return {
    ...op,
    path: replaced.path,
    nodeId: replaced.nodeId,
    structuralFingerprint: replaced.structuralFingerprint,
    expected: replaced.expected ?? op.expected,
  };
}

export function cloneOps(ops: OntologyEditOp[]): OntologyEditOp[] {
  return ops.map((op) => ({
    ...op,
    values: op.values ? [...op.values] : undefined,
    orderedFragments: op.orderedFragments ? [...op.orderedFragments] : undefined,
  }));
}

export function newEditRequestID(prefix: string) {
  const suffix = isCallable(globalThis.crypto?.randomUUID)
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(16).slice(2)}`;

  return `${prefix}-${suffix}`;
}

export function newEditSessionID() {
  return isCallable(globalThis.crypto?.randomUUID) ? crypto.randomUUID() : `edit-${Date.now()}`;
}

const OP_STRING_FIELDS = [
  "nodeId",
  "structuralFingerprint",
  "field",
  "collection",
  "value",
  "markdown",
  "previousMarkdown",
  "heading",
  "body",
  "blockId",
  "oldTarget",
  "newTarget",
  "property",
  "level",
] as const;

const OP_NUMBER_FIELDS = ["rangeStart", "rangeEnd"] as const;

const OP_STRING_ARRAY_FIELDS = ["values", "orderedFragments"] as const;

function isEditOp(v: JsonValue): v is OntologyEditOp {
  if (!isJsonObject(v) || !isString(v.kind) || !isString(v.path)) return false;

  return (
    OP_STRING_FIELDS.every((key) => v[key] === undefined || isString(v[key])) &&
    OP_NUMBER_FIELDS.every((key) => v[key] === undefined || isFiniteNumber(v[key])) &&
    OP_STRING_ARRAY_FIELDS.every((key) => v[key] === undefined || isStringArray(v[key]))
  );
}

function isFingerprintMap(v: JsonValue): v is Record<string, string> {
  return isJsonObject(v) && Object.values(v).every(isString);
}

function isBaseDocument(v: JsonValue): boolean {
  return isJsonObject(v) && isString(v.notePath) && isString(v.fingerprint) && isString(v.content);
}

export type AcceptedEditSession = {
  snapshot: OntologyEditSessionSnapshot;
  witness?: string;
};

export type PendingStage = {
  requestId: string;
  ops: OntologyEditOp[];
  replace?: boolean;
  revisions: Record<string, number>;
};

export type PendingCommitSubmission = {
  expectedWitness?: string;
  requestId: string;
  expectedRevision: number;
  snapshot: OntologyEditSessionSnapshot;
  boundaryOps: OntologyEditOp[];
  boundaryRevisions: Record<string, number>;
};

function isNumberMap(v: JsonValue): v is Record<string, number> {
  return isJsonObject(v) && Object.values(v).every(isFiniteNumber);
}

function isPendingCommitSubmission(v: unknown): v is PendingCommitSubmission {
  return (
    isJsonObject(v) &&
    isString(v.requestId) &&
    isFiniteNumber(v.expectedRevision) &&
    (v.expectedWitness === undefined || isString(v.expectedWitness)) &&
    isStoredSnapshot(v.snapshot) &&
    Array.isArray(v.boundaryOps) &&
    v.boundaryOps.every(isEditOp) &&
    isNumberMap(v.boundaryRevisions)
  );
}

/** Snapshot we previously wrote to localStorage; re-validated because the tab may be stale. */
export type StoredEditSnapshot = OntologyEditSessionSnapshot & {
  acknowledgedItemKeys?: string[];
  accepted?: AcceptedEditSession | null;
  pendingStage?: PendingStage;
  pendingCommitRequestId?: string;
  pendingCommit?: PendingCommitSubmission;
  localRevisions?: Record<string, number>;
};

function isStoredSnapshot(v: unknown): v is StoredEditSnapshot {
  return (
    isJsonObject(v) &&
    isString(v.sessionId) &&
    (v.version === undefined || (isFiniteNumber(v.version) && v.version <= 3)) &&
    (v.revision === undefined || isFiniteNumber(v.revision)) &&
    (v.accepted === undefined ||
      v.accepted === null ||
      (isJsonObject(v.accepted) &&
        isStoredSnapshot(v.accepted.snapshot) &&
        v.accepted.snapshot.sessionId === v.sessionId &&
        (v.accepted.witness === undefined || isString(v.accepted.witness)))) &&
    (v.pendingStage === undefined ||
      (isJsonObject(v.pendingStage) &&
        isString(v.pendingStage.requestId) &&
        Array.isArray(v.pendingStage.ops) &&
        v.pendingStage.ops.every(isEditOp) &&
        (v.pendingStage.replace === undefined || typeof v.pendingStage.replace === "boolean") &&
        isNumberMap(v.pendingStage.revisions))) &&
    (v.pendingCommitRequestId === undefined || isString(v.pendingCommitRequestId)) &&
    (v.pendingCommit === undefined || isPendingCommitSubmission(v.pendingCommit)) &&
    (v.localRevisions === undefined || isNumberMap(v.localRevisions)) &&
    (v.acknowledgedItemKeys === undefined || isStringArray(v.acknowledgedItemKeys)) &&
    (v.ops === undefined || (Array.isArray(v.ops) && v.ops.every(isEditOp))) &&
    (v.baseFingerprints === undefined || isFingerprintMap(v.baseFingerprints)) &&
    (v.baseDocuments === undefined ||
      (Array.isArray(v.baseDocuments) && v.baseDocuments.every(isBaseDocument)))
  );
}

export function readStoredSnapshot(vaultKey: string | null): StoredEditSnapshot | null {
  try {
    const key = storageKey(vaultKey);

    if (!key) return null;
    const parsed = decodeJson(window.localStorage.getItem(key), isStoredSnapshot);

    if (!parsed?.sessionId) return null;

    return {
      version: parsed.version,
      revision: parsed.revision,
      sessionId: parsed.sessionId,
      ops: parsed.ops || [],
      baseFingerprints: parsed.baseFingerprints || {},
      baseDocuments: parsed.baseDocuments || [],
      pendingCommitRequestId: parsed.pendingCommitRequestId,
      pendingCommit: parsed.pendingCommit,
      accepted: parsed.accepted,
      pendingStage: parsed.pendingStage,
      localRevisions: parsed.localRevisions || {},
      acknowledgedItemKeys: parsed.acknowledgedItemKeys,
    };
  } catch {
    return null;
  }
}

export function persistSnapshot(
  vaultKey: string | null,
  session: OntologyEditSessionResponse | null,
  pendingCommit?: PendingCommitSubmission,
  localRevisions: Record<string, number> = {},
  acknowledgedItems?: WeakSet<OntologyEditOp>,
  accepted?: AcceptedEditSession | null,
  pendingStage?: PendingStage,
): string | null {
  if (typeof window === "undefined") return null;

  try {
    const key = storageKey(vaultKey);

    if (!key) {
      return "Browser storage unavailable; edits remain active for this tab.";
    }

    if (!session?.sessionId || !session.hasUncommittedChanges) {
      window.localStorage.removeItem(key);

      return null;
    }

    window.localStorage.setItem(
      key,
      JSON.stringify({
        version: 3,
        revision: session.revision || 0,
        sessionId: session.sessionId,
        ops: session.ops || [],
        baseFingerprints: session.baseFingerprints || {},
        baseDocuments: session.baseDocuments || baseDocumentsFromOps(session.ops || []),
        pendingCommit,
        accepted,
        pendingStage,
        localRevisions,
        acknowledgedItemKeys: session.ops
          ?.filter((op) => acknowledgedItems?.has(op))
          .map(operationKey),
      }),
    );

    return null;
  } catch {
    return "Browser storage unavailable; edits remain active for this tab.";
  }
}
