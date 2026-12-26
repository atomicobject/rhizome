package agentcode

// The runner sees typed operation outcomes before the script can project them
// away. It sends only bounded read deltas to the host for use on interruption.
// A normal exit uses the final evidence once, including any write outcomes.
const executeRunnerEvidence = `const maxLocalEvidence = 64;
const evidenceByKey = new Map();
let evidenceOmitted = 0;
// Each operation classifies its outcome synchronously, then drains its own
// delta before the caller can resume. Clean reads never allocate a delta.
let activeCheckpoint;

const aliasPattern = /^[_A-Za-z][_A-Za-z0-9]{0,63}$/;
const codePattern = /^[A-Za-z0-9_.-]{1,64}$/;
const statusPattern = /^[a-z0-9_]{1,40}$/;
const reasonPattern = /^[A-Za-z0-9_-]{1,32}$/;
const warningCodePattern = /^[A-Za-z0-9_.:-]{1,48}$/;

let writeRules = [];
function isObj(v) { return Boolean(v) && typeof v === "object" && !Array.isArray(v); }
function nonNegInt(v) { return typeof v === "number" && Number.isInteger(v) && v >= 0 ? v : undefined; }
function cleanToken(v, pattern, fallback = "") { return typeof v === "string" && pattern.test(v) ? v : fallback; }
function isHostOwnedKind(kind) { return kind === "mutation" || kind === "action"; }
function isDryRunObj(v) {
  return isObj(v) && (v.dryRun === true || v.dry_run === true || v.plan === true || v.planned === true ||
    v.planOnly === true || v.apply === false || v.applied === false || v.mode === "plan" || v.mode === "dry_run");
}
// Only a query names its reason here: a script that reads payload.data alone
// would otherwise hide it. Other operations' messages can quote note text.
function queryMessage(op, message) {
  return op === "ontology_query" && typeof message === "string" ? message.slice(0, 400) : undefined;
}
function classifyWriteCall(op, input) {
  for (const rule of writeRules) {
    if (rule.op !== op) continue;
    if (isDryRunObj(input)) return "";
    if (rule.action && (!isObj(input) || input.action !== rule.action)) continue;
    if (rule.apply && (!isObj(input) || input.apply !== true)) continue;
    return rule.mode;
  }
  return "";
}
function eventPriority(kind) { return kind === "mutation" ? 1 : (kind === "failure" || kind === "action" || kind === "recipe_partial") ? 2 : (kind === "coverage" || kind === "files") ? 3 : 4; }
function evidenceEventKey(event) {
  if (event.kind === "files" || event.kind === "warning") return event.kind + ":" + event.op;
  if (event.kind === "mutation") return "mutation:" + event.op + ":" + event.decision + ":" + (event.transactionId || "");
  if (event.kind === "coverage") return "coverage:" + event.op + ":" + (event.alias || "") + ":" + (event.path || []).join(".") + ":" + (event.status || "") + ":" + (event.nextOffset ?? "-") + ":" + (event.remaining ?? 0);
  if (event.kind === "action") return "action:" + event.op + ":" + event.status;
  if (event.kind === "recipe_partial") return "recipe_partial:" + event.op + ":" + (event.exitCode || 0) + ":" + (event.errorCount || 0);
  return "failure:" + event.op + ":" + (event.code || "") + ":" + (event.exitCode || 0) + ":" + (event.mayHaveExecuted ? 1 : 0);
}
function cloneEvidenceEvent(event) {
  const copy = { ...event };
  if (event.path) copy.path = [...event.path];
  if (event.reasons) copy.reasons = { ...event.reasons };
  if (event.codes) copy.codes = [...event.codes];
  return copy;
}
function mergeEvidenceEvent(existing, event) {
  if (event.kind === "files") {
    existing.omitted = (existing.omitted || 0) + (event.omitted || 0);
    existing.deduped = (existing.deduped || 0) + (event.deduped || 0);
    existing.truncated = (existing.truncated || 0) + (event.truncated || 0);
    existing.remaining = (existing.remaining || 0) + (event.remaining || 0);
    if (event.reasons) {
      existing.reasons ??= {};
      for (const [r, n] of Object.entries(event.reasons)) {
        if (!(r in existing.reasons) && Object.keys(existing.reasons).length >= 6) existing.reasons.other = (existing.reasons.other || 0) + n;
        else existing.reasons[r] = (existing.reasons[r] || 0) + n;
      }
    }
    existing.count = (existing.count || 1) + (event.count || 1);
  } else if (event.kind === "warning") {
    existing.count = (existing.count || 1) + (event.count || 1);
    if (event.codes?.length) {
      const merged = new Set([...(existing.codes || []), ...event.codes]);
      existing.codes = Array.from(merged).sort().slice(0, 8);
    }
  } else if (event.kind === "mutation") {
    existing.recoveryPending = Boolean(existing.recoveryPending || event.recoveryPending);
    existing.hasReceipt = Boolean(existing.hasReceipt || event.hasReceipt);
    existing.recoveredCount = Math.max(existing.recoveredCount || 0, event.recoveredCount || 0);
    existing.recoveredTruncated = Boolean(existing.recoveredTruncated || event.recoveredTruncated);
    existing.mayHaveExecuted = Boolean(existing.mayHaveExecuted || event.mayHaveExecuted);
    existing.count = (existing.count || 1) + 1;
  } else {
    existing.message ||= event.message;
    existing.errorCount = (existing.errorCount || 0) + (event.errorCount || 0);
    existing.count = (existing.count || 1) + (event.count || 1);
  }
}
function recordCheckpointDelta(key, event, accepted) {
  if (isHostOwnedKind(event.kind)) return;
  activeCheckpoint ??= { events: new Map(), omitted: 0 };
  if (!accepted) { activeCheckpoint.omitted++; return; }
  const existing = activeCheckpoint.events.get(key);
  if (existing) mergeEvidenceEvent(existing, event);
  else activeCheckpoint.events.set(key, cloneEvidenceEvent(event));
}
function flushReadCheckpoint() {
  if (!activeCheckpoint) return;
  const { events, omitted } = activeCheckpoint;
  activeCheckpoint = undefined;
  const checkpoint = { events: Array.from(events.values()), omitted };
  let line;
  try { line = JSON.stringify({ outcomeEvidence: checkpoint }) + "\n"; }
  catch { return null; }
  if (Buffer.byteLength(line) > diagnosticLimit) {
    line = JSON.stringify({ outcomeEvidence: { omitted: (checkpoint.omitted || 0) + (checkpoint.events?.length || 1), truncated: true } }) + "\n";
  }
  return new Promise(resolve => {
    try { originalWrite(line, () => resolve()); }
    catch { resolve(); }
  });
}
function addEvidenceEvent(event) {
  const key = evidenceEventKey(event);
  const existing = evidenceByKey.get(key);
  if (existing) {
    mergeEvidenceEvent(existing, event);
    recordCheckpointDelta(key, event, true);
    return;
  }
  if (evidenceByKey.size >= maxLocalEvidence) {
    const incomingPriority = eventPriority(event.kind);
    let worstKey, worstPriority = incomingPriority;
    for (const [oldKey, oldEv] of evidenceByKey) {
      const p = eventPriority(oldEv.kind);
      // As in outcomeEvidenceBuffer, evict the newest entry of the lowest priority.
      if (p > incomingPriority && p >= worstPriority) { worstKey = oldKey; worstPriority = p; }
    }
    if (worstKey !== undefined) {
      evidenceByKey.delete(worstKey);
      evidenceByKey.set(key, event);
      recordCheckpointDelta(key, event, true);
    } else {
      recordCheckpointDelta(key, event, false);
    }
    evidenceOmitted++;
    return;
  }
  evidenceByKey.set(key, event);
  recordCheckpointDelta(key, event, true);
}
function extractWarningCodes(list) {
  const codes = new Set();
  for (const item of list) {
    if (isObj(item) && typeof item.code === "string" && warningCodePattern.test(item.code)) {
      codes.add(item.code);
      if (codes.size >= 8) break;
    }
  }
  return codes.size > 0 ? Array.from(codes).sort() : undefined;
}
function recordMutationFromDiagnostic(op, diagnostic) {
  const mut = isObj(diagnostic) && isObj(diagnostic.mutation) ? diagnostic.mutation : null;
  const cur = mut && isObj(mut.current) ? mut.current : null;
  if (!cur || typeof cur.decision !== "string" || !cur.decision) return false;
  addEvidenceEvent({
    op,
    kind: "mutation",
    decision: cur.decision,
    transactionId: typeof cur.transactionId === "string" ? cur.transactionId : undefined,
    recoveryPending: cur.recoveryPending === true,
    hasReceipt: typeof cur.receiptPath === "string" && cur.receiptPath.length > 0,
    recoveredCount: nonNegInt(mut.recoveredCount),
    recoveredTruncated: mut.recoveredTruncated === true,
  });
  return true;
}
function recordRepair(op, payload) {
  const fix = payload.fixExecution;
  if (fix?.appliedTransactions > 0 || fix?.appliedWrites > 0) {
    addEvidenceEvent({ op, kind: "mutation", decision: "committed" });
  } else if (fix?.failed?.length) {
    addEvidenceEvent({ op, kind: "mutation", decision: "uncertain", mayHaveExecuted: true });
  }
}
function recordOutcomeEvidence(op, writeMode, outcome, reportedCode) {
  if (!isObj(outcome)) return;
  if (outcome.ok === false && outcome.diagnostic?.code === "runtime_access_denied") {
    runtimeDenial ??= diagnosticPrefix("runtime_access_denied: " + outcome.diagnostic.message, diagnosticLimit);
    return;
  }
  const payload = isObj(outcome.payload) ? outcome.payload : null;
  const recordedMutation = recordMutationFromDiagnostic(op, outcome.diagnostic);
  if (!recordedMutation && writeMode === "repair") {
    if (payload) recordRepair(op, payload);
  } else if (!recordedMutation && writeMode && outcome.ok === true) {
    if (writeMode === "action") {
      const status = payload?.status;
      if (status === "refused" || status === "error") addEvidenceEvent({ op, kind: "action", status });
      else if (status === "ok") {
        if (!isDryRunObj(payload)) addEvidenceEvent({ op, kind: "mutation", decision: "completed" });
      } else {
        addEvidenceEvent({ op, kind: "mutation", decision: "uncertain", mayHaveExecuted: true });
      }
    } else if (!isDryRunObj(payload)) {
      if (writeMode === "commit") addEvidenceEvent({ op, kind: "mutation", decision: "committed" });
      else addEvidenceEvent({ op, kind: "mutation", decision: "uncertain", mayHaveExecuted: true });
    }
  } else if (writeMode === "action" && outcome.ok === true && (payload?.status === "refused" || payload?.status === "error")) {
    addEvidenceEvent({ op, kind: "action", status: payload.status });
  }

  const gql = op === "ontology_query" ? payload : (op === "query_recipe" && isObj(payload?.result) ? payload.result : null);
  const gqlErrors = Array.isArray(gql?.errors) ? gql.errors.length : 0;
  let handledFailure = false;
  if (op === "query_recipe") {
    const hasData = isObj(gql?.data) && Object.values(gql.data).some(v => v !== null && v !== undefined);
    if (gqlErrors > 0 && hasData) {
      addEvidenceEvent({ op, kind: "recipe_partial", exitCode: nonNegInt(outcome.exitCode) || 1, errorCount: gqlErrors });
      handledFailure = true;
    } else if (payload?.partial === true || gql?.partial === true) {
      addEvidenceEvent({ op, kind: "recipe_partial" });
    }
  }
  if (!handledFailure && (outcome.ok === false || gqlErrors > 0)) {
    const code = cleanToken(outcome.diagnostic?.code, codePattern, gqlErrors > 0 ? "graphql_error" : "operation_failed");
    if (code !== reportedCode) {
      addEvidenceEvent({ op, kind: "failure", code, message: queryMessage(op, gql?.errors?.[0]?.message), exitCode: nonNegInt(outcome.exitCode) || 0, errorCount: gqlErrors });
    }
  }

  const ext = isObj(gql?.extensions) ? gql.extensions : null;
  if (ext) {
    if (isObj(ext.typedRoots)) {
      for (const alias of Object.keys(ext.typedRoots).sort()) {
        const cov = ext.typedRoots[alias];
        if (isObj(cov) && (cov.status !== "complete" || cov.hasMore === true)) {
          addEvidenceEvent({
            op,
            kind: "coverage",
            alias: cleanToken(alias, aliasPattern, "invalid_alias"),
            status: cleanToken(cov.status, statusPattern, "incomplete"),
            returnedCount: nonNegInt(cov.returnedCount),
            nextOffset: nonNegInt(cov.nextOffset),
          });
        }
      }
    }
    if (Array.isArray(ext.truncated) && ext.truncated.length > 0) {
      for (const cut of ext.truncated) {
        const path = Array.isArray(cut?.path) ? cut.path.slice(0, 8).filter(s => typeof s === "string" && aliasPattern.test(s)) : [];
        addEvidenceEvent({ op, kind: "coverage", status: "truncated", path, returnedCount: nonNegInt(cut?.returned) });
      }
    }
    if (Array.isArray(ext.warnings) && ext.warnings.length > 0) {
      addEvidenceEvent({ op, kind: "warning", count: ext.warnings.length, codes: extractWarningCodes(ext.warnings) });
    }
  }
  if (Array.isArray(payload?.warnings) && payload.warnings.length > 0) {
    addEvidenceEvent({ op, kind: "warning", count: payload.warnings.length, codes: extractWarningCodes(payload.warnings) });
  }
  if (Array.isArray(payload?.indexedEnrichment?.warnings) && payload.indexedEnrichment.warnings.length > 0) {
    addEvidenceEvent({ op, kind: "warning", count: payload.indexedEnrichment.warnings.length, codes: extractWarningCodes(payload.indexedEnrichment.warnings) });
  }

  if (op === "semantic_query" && nonNegInt(payload?.remaining) > 0) {
    addEvidenceEvent({ op, kind: "coverage", status: "capped", remaining: payload.remaining });
  }
  if (op === "files" && payload) {
    let omitted = 0, deduped = 0, truncated = 0;
    const reasons = {};
    if (Array.isArray(payload.files)) {
      for (const entry of payload.files) {
        if (!isObj(entry)) continue;
        if (typeof entry.contentOmittedReason === "string" && entry.contentOmittedReason) {
          omitted++;
          if (entry.contentOmittedReason === "deduped") deduped++;
          const r = cleanToken(entry.contentOmittedReason, reasonPattern, "other");
          if (!(r in reasons) && Object.keys(reasons).length >= 6) reasons.other = (reasons.other || 0) + 1;
          else reasons[r] = (reasons[r] || 0) + 1;
        }
        if (entry.contentTruncated === true) truncated++;
      }
    }
    const dedupeHits = nonNegInt(payload.dedupeHits) || 0;
    if (dedupeHits > deduped) deduped = dedupeHits;
    const remaining = nonNegInt(payload.remaining) || 0;
    if (omitted > 0 || deduped > 0 || truncated > 0 || remaining > 0) {
      addEvidenceEvent({
        op,
        kind: "files",
        omitted,
        deduped,
        truncated,
        remaining,
        reasons: Object.keys(reasons).length > 0 ? reasons : undefined,
      });
    }
  } else if (payload && nonNegInt(payload.dedupeHits) > 0) {
    addEvidenceEvent({ op, kind: "files", deduped: payload.dedupeHits });
  }

  if (op === "view" && isObj(payload?.pageInfo) && payload.pageInfo.hasMore === true) {
    const offset = nonNegInt(payload.pageInfo.offset);
    const returned = nonNegInt(payload.pageInfo.returned);
    addEvidenceEvent({
      op,
      kind: "coverage",
      status: "capped",
      returnedCount: returned,
      nextOffset: offset !== undefined && returned !== undefined ? offset + returned : undefined,
    });
  }
  if (payload?.truncated === true) {
    addEvidenceEvent({ op, kind: "coverage", status: "truncated" });
  }
  if (op === "evaluate_batch" && Array.isArray(payload?.items)) {
    let partial = 0;
    for (const item of payload.items) {
      if (isObj(item) && (item.status === "failed" || item.status === "not_started" || item.status === "uncertain")) partial++;
    }
    if (partial > 0) addEvidenceEvent({ op, kind: "coverage", status: "partial", count: partial });
  }
}
function recordRejectionEvidence(op, writeMode, error) {
  const code = cleanToken(error?.code, codePattern, "operation_failed");
  const mayHaveExecuted = error?.details?.mayHaveExecuted === true;
  const outcome = error?.details?.outcome;
  // An oversized reply repeats the transport code in its stripped outcome.
  const exitCode = outcome?.diagnostic?.code === code ? nonNegInt(outcome.exitCode) : undefined;
  addEvidenceEvent({ op, kind: "failure", code, message: queryMessage(op, error?.message), mayHaveExecuted, exitCode });
  // Even a failed read can return partial data. Repairs and moves still need
  // execution details or a receipt, which an oversized reply may omit.
  const completedWrite = (writeMode === "commit" || writeMode === "action") && outcome?.ok === true;
  if (!writeMode || completedWrite) {
    recordOutcomeEvidence(op, writeMode, outcome, code);
    return;
  }
  const recordedMutation = recordMutationFromDiagnostic(op, outcome?.diagnostic);
  if (!recordedMutation && writeMode === "repair" && isObj(outcome?.payload)) {
    recordRepair(op, outcome.payload);
  } else if (!recordedMutation && writeMode && mayHaveExecuted) {
    addEvidenceEvent({ op, kind: "mutation", decision: "uncertain", mayHaveExecuted: true });
  }
}
function exportOutcomeEvidence() {
  if (evidenceByKey.size === 0 && evidenceOmitted === 0) return undefined;
  return { events: Array.from(evidenceByKey.values()), omitted: evidenceOmitted || undefined };
}
`
