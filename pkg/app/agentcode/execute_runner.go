package agentcode

const executeRunner = `import { format } from "node:util";
import { PassThrough, Writable } from "node:stream";
import { EventEmitter } from "node:events";

const diagnostics = [];
let runtimeDenial;
let diagnosticBytes = 0;
const diagnosticLimit = 65536;
const originalWrite = process.stdout.write.bind(process.stdout);
function diagnosticPrefix(text, limit) {
  if (Buffer.byteLength(text) <= limit) return text;
  const bytes = Buffer.alloc(limit);
  const written = bytes.write(text);
  return bytes.toString("utf8", 0, written);
}
function addDiagnostic(level, values) {
  let text;
  try { text = level + ": " + format(...values); } catch { text = level + ": [unprintable diagnostic]"; }
  const remaining = diagnosticLimit - diagnosticBytes;
  if (remaining <= 0) return;
  text = diagnosticPrefix(text, remaining);
  diagnostics.push(text); diagnosticBytes += Buffer.byteLength(text);
}
Object.defineProperty(globalThis, "console", { value: Object.freeze({
  log: (...values) => addDiagnostic("log", values), warn: (...values) => addDiagnostic("warn", values),
  error: (...values) => addDiagnostic("error", values), info: (...values) => addDiagnostic("info", values),
  debug: (...values) => addDiagnostic("debug", values),
}), writable: false, configurable: false });
process.stdout.write = (value, encoding, callback) => {
  addDiagnostic("stdout", [Buffer.isBuffer(value) ? value.toString("utf8") : value]);
  const done = typeof encoding === "function" ? encoding : callback;
  if (typeof done === "function") queueMicrotask(done);
  return true;
};

function errorRecord(error, fallback) {
  if (error && typeof error === "object" && typeof error.code === "string") {
    return { code: error.code, message: String(error.message || fallback), details: error.details ?? {} };
  }
  return { code: fallback, message: String(error?.message || error || fallback), details: {} };
}
let unhandledError;
process.on("unhandledRejection", error => { unhandledError ??= errorRecord(error, "unhandled_rejection"); });

const maxLocalEvidence = 64;
const evidenceByKey = new Map();
let evidenceOmitted = 0;

let writeRules = [];
function isObj(v) { return Boolean(v) && typeof v === "object" && !Array.isArray(v); }
function nonNegInt(v) { return typeof v === "number" && Number.isInteger(v) && v >= 0 ? v : undefined; }
function isDryRunObj(v) {
  return isObj(v) && (v.dryRun === true || v.dry_run === true || v.plan === true || v.planned === true ||
    v.planOnly === true || v.apply === false || v.applied === false || v.mode === "plan" || v.mode === "dry_run");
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
function addEvidenceEvent(event) {
  let key;
  if (event.kind === "files" || event.kind === "warning") key = event.kind + ":" + event.op;
  else if (event.kind === "mutation") key = "mutation:" + event.op + ":" + event.decision + ":" + (event.transactionId || "");
  else if (event.kind === "coverage") key = "coverage:" + event.op + ":" + (event.alias || "") + ":" + (event.path || []).join(".") + ":" + (event.status || "") + ":" + (event.nextOffset ?? "-") + ":" + (event.remaining ?? 0);
  else if (event.kind === "action") key = "action:" + event.op + ":" + event.status;
  else if (event.kind === "recipe_partial") key = "recipe_partial:" + event.op + ":" + (event.exitCode || 0) + ":" + (event.errorCount || 0);
  else key = "failure:" + event.op + ":" + (event.code || "") + ":" + (event.exitCode || 0) + ":" + (event.mayHaveExecuted ? 1 : 0);

  const existing = evidenceByKey.get(key);
  if (existing) {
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
      existing.errorCount = (existing.errorCount || 0) + (event.errorCount || 0);
      existing.count = (existing.count || 1) + (event.count || 1);
    }
    return;
  }
  if (evidenceByKey.size >= maxLocalEvidence) {
    const incomingPriority = eventPriority(event.kind);
    let worstKey, worstPriority = incomingPriority;
    for (const [oldKey, oldEv] of evidenceByKey) {
      const p = eventPriority(oldEv.kind);
      if (p > worstPriority) { worstKey = oldKey; worstPriority = p; }
    }
    if (worstKey !== undefined) {
      evidenceByKey.delete(worstKey);
      evidenceByKey.set(key, event);
    }
    evidenceOmitted++;
    return;
  }
  evidenceByKey.set(key, event);
}
function extractWarningCodes(list) {
  const codes = new Set();
  for (const item of list) {
    if (isObj(item) && typeof item.code === "string" && item.code) {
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
function recordOutcomeEvidence(op, writeMode, outcome) {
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
    const code = typeof outcome.diagnostic?.code === "string" && outcome.diagnostic.code
      ? outcome.diagnostic.code
      : (gqlErrors > 0 ? "graphql_error" : "operation_failed");
    addEvidenceEvent({ op, kind: "failure", code, exitCode: nonNegInt(outcome.exitCode) || 0, errorCount: gqlErrors });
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
            alias,
            status: typeof cov.status === "string" && cov.status ? cov.status : "incomplete",
            returnedCount: nonNegInt(cov.returnedCount),
            nextOffset: nonNegInt(cov.nextOffset),
          });
        }
      }
    }
    if (Array.isArray(ext.truncated) && ext.truncated.length > 0) {
      for (const cut of ext.truncated) {
        const path = Array.isArray(cut?.path) ? cut.path.slice(0, 8).filter(s => typeof s === "string" && /^[_A-Za-z][_A-Za-z0-9]{0,63}$/.test(s)) : [];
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
          const r = entry.contentOmittedReason;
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
  const code = typeof error?.code === "string" && error.code ? error.code : "operation_failed";
  const mayHaveExecuted = error?.details?.mayHaveExecuted === true;
  addEvidenceEvent({ op, kind: "failure", code, mayHaveExecuted });
  const outcome = error?.details?.outcome;
  // A rejected call can carry a completed action, including a refusal.
  if (writeMode === "action" && outcome?.ok === true) {
    recordOutcomeEvidence(op, writeMode, outcome);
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
async function emit(value) {
  if (runtimeDenial) {
    // Spill summaries preview the last diagnostics. Keep the denial there even after noisy scripts.
    const logLimit = diagnosticLimit - Buffer.byteLength(runtimeDenial);
    while (diagnosticBytes > logLimit) {
      const last = diagnostics.pop();
      diagnosticBytes -= Buffer.byteLength(last);
      if (diagnosticBytes < logLimit) diagnostics.push(diagnosticPrefix(last, logLimit - diagnosticBytes));
    }
    diagnostics.push(runtimeDenial);
  }
  const outcomeEvidence = exportOutcomeEvidence();
  let output;
  try { output = JSON.stringify({ executionResult: { ...value, diagnostics, ...(outcomeEvidence ? { outcomeEvidence } : {}) } }) + "\n"; }
  catch {
    // Discard the non-serializable user error, keeping observed outcomes.
    const error = {code:"execution_result_encoding_failed", message:"could not encode execution result"};
    output = JSON.stringify({executionResult:{ok:false,result:null,error,diagnostics,outcomeEvidence}}) + "\n";
  }
  await new Promise((resolve, reject) => originalWrite(output, error => error ? reject(error) : resolve()));
  process.exit(0);
}
let client, sdk, envelope;
try {
  const responses = new PassThrough();
  const connection = new EventEmitter();
  connection.stdout = responses;
  connection.stderr = new PassThrough();
  connection.stdin = new Writable({ write: (chunk, encoding, done) => originalWrite(chunk, encoding, done) });
  connection.kill = () => { process.stdin.destroy(); connection.emit("close", null, "cancelled"); };
  process.stdin.once("end", () => { responses.end(); connection.emit("close", 0, null); });
  process.stdin.once("error", error => connection.emit("error", error));
  const config = await new Promise((resolve, reject) => {
    let initial = Buffer.alloc(0);
    const readConfig = chunk => {
      initial = Buffer.concat([initial, chunk]);
      const end = initial.indexOf(10);
      if (end < 0) return;
      process.stdin.removeListener("data", readConfig);
      process.stdin.on("data", data => responses.write(data));
      try { resolve(JSON.parse(initial.subarray(0, end).toString("utf8"))); }
      catch (error) { reject(error); }
      if (end + 1 < initial.length) responses.write(initial.subarray(end + 1));
    };
    process.stdin.on("data", readConfig);
    process.stdin.once("end", () => reject(new Error("execution input ended before configuration")));
  });
  writeRules = Array.isArray(config.writeRules) ? config.writeRules : [];
  const moduleURL = "data:text/javascript;base64," + Buffer.from(config.module, "utf8").toString("base64");
  sdk = await import(moduleURL);
  const pendingCalls = new Set(), unobservedFailures = new Map();
  let nextCallOrder = 0;
  let acceptingCalls = true, lateCallError;
  const rzm = {};
  for (const operation of config.operations) {
    const method = operation.replace(/_([a-z])/g, (_, letter) => letter.toUpperCase());
    rzm[method] = (...args) => {
      if (!acceptingCalls) {
        const error = new sdk.CodeModeError("execution_finished", "await Rhizome operations before returning from the script", { mayHaveExecuted: false });
        lateCallError ??= errorRecord(error, "execution_finished");
        return Promise.reject(error);
      }
      const activeClient = client ??= sdk.createManagedClient({ sessionId: config.sessionId }, connection);
      const writeMode = classifyWriteCall(operation, args[0]);
      const promise = activeClient[method](...args);
      const record = { order: nextCallOrder++, observed: false };
      const observe = () => { record.observed = true; unobservedFailures.delete(record.order); };
      const tracked = Object.freeze({
        then: (...values) => { observe(); return promise.then(...values); },
        catch: (...values) => { observe(); return promise.catch(...values); },
        finally: (...values) => { observe(); return promise.finally(...values); },
      });
      pendingCalls.add(record);
      record.wait = promise.then(outcome => {
        pendingCalls.delete(record);
        recordOutcomeEvidence(operation, writeMode, outcome);
        if (!record.observed && outcome && outcome.ok === false) {
          unobservedFailures.set(record.order, { code: "unawaited_operation_failed", message: "an unawaited Rhizome operation returned a failed outcome", details: { outcome, mayHaveExecuted: true } });
        }
      }, error => {
        pendingCalls.delete(record);
        recordRejectionEvidence(operation, writeMode, error);
        if (!record.observed) {
          unobservedFailures.set(record.order, { code: "unawaited_operation_failed", message: "an unawaited Rhizome operation failed", details: { cause: errorRecord(error, "operation_failed"), mayHaveExecuted: true } });
        }
      });
      return tracked;
    };
  }
  Object.freeze(rzm);
  originalWrite('{"executionReady":true}\n');
  const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
  let value, executionError;
  try { value = await new AsyncFunction("rzm", "input", config.code)(rzm, config.input ?? null); }
  catch (error) { executionError = errorRecord(error, "script_failed"); }
  finally { acceptingCalls = false; }
  await Promise.all(Array.from(pendingCalls, record => record.wait));
  executionError ??= lateCallError;
  if (!executionError) {
    let firstFailureOrder = Infinity;
    for (const [order, failure] of unobservedFailures) {
      if (order < firstFailureOrder) { firstFailureOrder = order; executionError = failure; }
    }
  }
  if (executionError) envelope = { ok: false, result: null, error: executionError };
  else {
    let encoded;
    try { encoded = value === undefined ? "null" : JSON.stringify(value); }
    catch (error) { envelope = { ok: false, result: null, error: errorRecord(error, "result_not_json_serializable") }; encoded = null; }
    if (encoded !== null) {
      if (encoded === undefined) envelope = { ok: false, result: null, error: { code: "result_not_json_serializable", message: "script result cannot be represented as JSON", details: {} } };
      else if (Buffer.byteLength(encoded) > 1048576) envelope = { ok: false, result: null, error: { code: "result_limit_exceeded", message: "script result exceeds 1048576 bytes", details: {} } };
      else envelope = { ok: true, result: JSON.parse(encoded), error: null };
    }
  }
} catch (error) {
  envelope = { ok: false, result: null, error: errorRecord(error, "execution_setup_failed") };
}
if (client) {
  try { await client.close(); }
  catch (error) {
    addDiagnostic("close", [error?.message || error]);
    if (!envelope || envelope.ok) envelope = { ok: false, result: null, error: errorRecord(error, "client_cleanup_failed") };
    else if (envelope.error) {
      const details = envelope.error.details;
      envelope.error.details = details && typeof details === "object" && !Array.isArray(details)
        ? { ...details, cleanup: errorRecord(error, "client_cleanup_failed") }
        : { original: details, cleanup: errorRecord(error, "client_cleanup_failed") };
    }
  }
}
await new Promise(resolve => setImmediate(resolve));
if (unhandledError && envelope?.ok) envelope = { ok: false, result: null, error: unhandledError };
await emit(envelope || { ok: false, result: null, error: { code: "execution_setup_failed", message: "execution did not produce a result", details: {} } });`
