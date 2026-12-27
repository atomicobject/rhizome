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
// A wrong method name fails as a plain TypeError, so name the real methods.
function explainMissingMethod(error, script, missing, methods) {
  if (!(error instanceof TypeError)) return error;
  const name = Array.from(missing).findLast(name => new RegExp("(^|\\W)" + name + " is not a function").test(error.message) || error.message.startsWith("Cannot read properties of undefined") && new RegExp("\\.\\s*" + name + "\\s*[.[]").test(script));
  if (name === undefined) return error;
  const words = value => value.split(/(?=[A-Z])/).map(word => word.toLowerCase());
  const asked = words(name);
  const shared = method => words(method).filter(word => asked.some(other => word.startsWith(other) || other.startsWith(word))).length;
  const closest = methods.filter(shared).sort((a, b) => shared(b) - shared(a) || a.length - b.length).slice(0, 3);
  return new TypeError(error.message + ". rzm has no " + name + "; " + (closest.length ? "closest: " + closest.join(", ") : "its methods are " + methods.join(", ")));
}
let unhandledError;
process.on("unhandledRejection", error => { unhandledError ??= errorRecord(error, "unhandled_rejection"); });

` + executeRunnerEvidence + `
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
      const activeClient = client ??= sdk.createManagedClient({ sessionId: config.sessionId, timeoutMs: config.callTimeoutMs }, connection);
      const writeMode = classifyWriteCall(operation, args[0]);
      const promise = activeClient[method](...args).then(outcome => {
        recordOutcomeEvidence(operation, writeMode, outcome);
        const flushed = flushReadCheckpoint();
        return flushed ? flushed.then(() => outcome) : outcome;
      }, error => {
        recordRejectionEvidence(operation, writeMode, error);
        const flushed = flushReadCheckpoint();
        if (flushed) return flushed.then(() => { throw error; });
        throw error;
      });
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
        if (!record.observed && outcome && outcome.ok === false) {
          unobservedFailures.set(record.order, { code: "unawaited_operation_failed", message: "an unawaited Rhizome operation returned a failed outcome", details: { outcome, mayHaveExecuted: true } });
        }
      }, error => {
        pendingCalls.delete(record);
        if (!record.observed) {
          unobservedFailures.set(record.order, { code: "unawaited_operation_failed", message: "an unawaited Rhizome operation failed", details: { cause: errorRecord(error, "operation_failed"), mayHaveExecuted: true } });
        }
      });
      return tracked;
    };
  }
  // A query string is the common shape, and graphql and query the common names for it.
  const ontologyQuery = rzm.ontologyQuery;
  if (ontologyQuery) rzm.ontologyQuery = rzm.graphql = rzm.query = (input, ...options) => ontologyQuery(typeof input === "string" ? { query: input } : input, ...options);
  // semanticQuery takes a list, and one text is the common first guess.
  const semanticQuery = rzm.semanticQuery;
  if (semanticQuery) rzm.semanticQuery = (input, ...options) => {
    if (typeof input === "string") input = { queries: [input] };
    else if (typeof input?.query === "string" && input.queries === undefined) {
      const { query, ...rest } = input;
      input = { ...rest, queries: [query] };
    }
    return semanticQuery(input, ...options);
  };
  // An absent method still reads as undefined, so a script can test for one.
  const missingMethods = new Set();
  const api = new Proxy(Object.freeze(rzm), { get(methods, name) {
    if (typeof name === "string" && /^\w+$/.test(name) && !(name in methods)) missingMethods.add(name);
    return methods[name];
  } });
  globalThis.rhizome = api;
  originalWrite('{"executionReady":true}\n');
  const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
  let value, executionError;
  try { value = await new AsyncFunction("rzm", "input", config.code)(api, config.input ?? null); }
  catch (error) { executionError = errorRecord(explainMissingMethod(error, config.code, missingMethods, Object.keys(rzm)), "script_failed"); }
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
