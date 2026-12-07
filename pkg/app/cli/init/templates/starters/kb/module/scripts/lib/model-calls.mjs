/**
 * The kb starter's Jev and LLM client (SPEC-0146 US3, US5). Every call goes through
 * `rzm agent evaluate-batch` or `rzm agent generate`, behind clients tests replace with fakes.
 * Successful results are cached by content (stage, prompt version, model and input) under
 * `cacheDir`, so a rerun over unchanged input costs nothing; failures are never cached. Spend is
 * tracked in tokens and dollars, and `budgetUsd` stops new paid calls once reached.
 *
 * Kept separate from the compounding starter's client on purpose: starters never import each
 * other, and these cache keys and prompt versions are the kb starter's own.
 */
import { spawn } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

/** Published per-million-token prices. Codex runs may bill a subscription; cost is the API equivalent. */
export const PRICES = {
  'claude-opus-5-5': { input: 4, write5m: 5, read: 0.2, output: 20 },
  'claude-sonnet-5-5': { input: 2, write5m: 2.5, read: 0.1, output: 10 },
  'claude-haiku-5-5': { input: 0.1, write5m: 0.125, read: 0.01, output: 0.5 },
  'gpt-6-luna': { input: 0.1, read: 0.01, output: 0.5 },
  'gpt-6.1-sol': { input: 2, read: 0.1, output: 10 },
  'gpt-6.1-terra': { input: 1, read: 0.05, output: 5 },
  'jev-latest': { input: 0.042, read: 0.042, output: 0 },
};

/** Jev items per `evaluate-batch` request. */
export const JEV_BATCH = 100;
const CALL_TIMEOUT_MS = 30 * 60 * 1000;

// Claude reports uncached input, cache reads and cache writes separately; Codex input includes its reads.
const inputIncludesReads = (model) => Boolean(model?.startsWith('gpt-'));

/** Conservative price lookup for pre-call budget reservation. */
function priceFor(model) {
  if (PRICES[model]) return PRICES[model];
  if (typeof model === 'string') {
    if (model.includes('opus')) return PRICES['claude-opus-5-5'];
    if (model.includes('haiku')) return PRICES['claude-haiku-5-5'];
    if (model.includes('sonnet')) return PRICES['claude-sonnet-5-5'];
    if (model.includes('jev')) return PRICES['jev-latest'];
  }
  return PRICES['claude-sonnet-5-5'];
}

/** Conservative upper-bound dollar estimate for one Jev item before sending it. */
export function estimateJevItemUsd(item, model = 'jev-latest') {
  const p = priceFor(model);
  const chars = JSON.stringify({ state: item?.state ?? null, questions: item?.questions ?? null }).length;
  const estTokens = Math.ceil(chars / 2.5) + 150;
  return (estTokens * p.input) / 1e6;
}

/** Conservative upper-bound dollar estimate for one structured LLM call before sending it. */
export function estimateGenerateUsd(prompt, model = 'sonnet') {
  const p = priceFor(model);
  const estIn = Math.ceil(String(prompt ?? '').length / 2.5) + 300;
  const estOut = 2000;
  return (estIn * p.input + estOut * p.output) / 1e6;
}
/** Dollar cost of one call's usage; null when the model has no known price and no reported cost. */
export function costOf(model, usage = {}) {
  const p = PRICES[model];
  if (!p) return usage.costUsd ?? null;
  const read = usage.cachedInputTokens ?? 0;
  const write = usage.cacheWriteInputTokens ?? 0;
  const fresh = inputIncludesReads(model) ? (usage.inputTokens ?? 0) - read : (usage.inputTokens ?? 0);
  return (fresh * p.input + write * (p.write5m ?? p.input) + read * p.read + (usage.outputTokens ?? 0) * p.output) / 1e6;
}

/** Codex structured output needs strict schemas: every property required, no extras. Optional
 * fields become nullable, and `dropNulls` removes the nulls so both providers return one shape. */
export function strictSchema(s) {
  if (Array.isArray(s)) return s.map(strictSchema);
  if (!s || typeof s !== 'object') return s;
  const out = {};
  for (const [k, v] of Object.entries(s)) if (k !== 'minItems' && k !== 'maxItems') out[k] = strictSchema(v);
  if (out.type === 'object' && out.properties) {
    const required = new Set(s.required ?? []);
    for (const [k, v] of Object.entries(out.properties)) {
      if (required.has(k)) continue;
      if (v.enum) v.enum = [...v.enum, null];
      else if (v.type) v.type = [v.type, 'null'];
    }
    out.required = Object.keys(out.properties);
    out.additionalProperties = false;
  }
  return out;
}

export const dropNulls = (v) => (Array.isArray(v)
  ? v.map(dropNulls)
  : v && typeof v === 'object' ? Object.fromEntries(Object.entries(v).filter(([, x]) => x !== null).map(([k, x]) => [k, dropNulls(x)])) : v);

/** $RZM, else the repository's bin/rzm, else `rzm` on PATH. */
export function resolveRzm(root) {
  return process.env.RZM || (root && existsSync(join(root, 'bin/rzm')) ? join(root, 'bin/rzm') : 'rzm');
}

/** The real clients: one `rzm` subprocess per call. */
export function rzmModelClients(rzm = 'rzm', { cwd } = {}) {
  const run = (args, input = '') => new Promise((done, fail) => {
    const child = spawn(rzm, args, { cwd, stdio: ['pipe', 'pipe', 'pipe'] });
    let out = '';
    let err = '';
    const timer = setTimeout(() => child.kill('SIGKILL'), CALL_TIMEOUT_MS);
    child.stdout.on('data', (d) => (out += d));
    child.stderr.on('data', (d) => (err += d));
    child.on('error', (e) => { clearTimeout(timer); fail(e); });
    // The CLI may close its input before reading it all; its reply still counts.
    child.stdin.on('error', (e) => { if (e.code !== 'EPIPE' && e.code !== 'EOF') child.kill('SIGKILL'); });
    child.on('close', (code) => { clearTimeout(timer); done({ code, out, err: code === null ? 'timed out' : err }); });
    child.stdin.end(input);
  });
  const parse = (r, what) => {
    if (r.code === 0) return JSON.parse(r.out.trim().split('\n').pop());
    let detail = (r.err || r.out).trim();
    try { detail = JSON.parse(detail.split('\n').pop()).error ?? detail; } catch {}
    throw new Error(`${what}: ${(typeof detail === 'string' ? detail : JSON.stringify(detail)).slice(-500)}`);
  };
  return {
    /** `{configured, source, reason?, hint?}` for Jev's TypeSafe access, without evaluating anything. */
    checkJevCredentials: async () => parse(await run(['agent', 'evaluate-batch', '--check-credentials']), 'evaluate-batch --check-credentials'),
    evaluateBatch: async (request) => parse(await run(['agent', 'evaluate-batch'], JSON.stringify(request)), 'evaluate-batch'),
    async generate({ provider, model, effort, prompt, schema }) {
      const args = ['agent', 'generate'];
      for (const [flag, v] of [['--provider', provider], ['--model', model], ['--effort', effort]]) if (v) args.push(flag, v);
      const dir = schema ? mkdtempSync(join(tmpdir(), 'kb-schema-')) : null;
      try {
        if (dir) {
          writeFileSync(join(dir, 'schema.json'), JSON.stringify(schema), { mode: 0o600 });
          args.push('--schema', join(dir, 'schema.json'));
        }
        return parse(await run(args, prompt), 'generate');
      } finally {
        if (dir) rmSync(dir, { recursive: true, force: true });
      }
    },
  };
}

/** Thrown when a paid call would start after `budgetUsd` is spent. */
export class BudgetExceeded extends Error {}

const sha = (v) => createHash('sha256').update(JSON.stringify(v)).digest('hex');

/** Parses an optional CLI/stdin budget value, preserving 0 and rejecting empty, negative, or non-finite inputs. */
export function parseBudget(raw, fallback = null) {
  if (raw === undefined || raw === null) return fallback;
  if (typeof raw === 'string' && raw.trim() === '') throw new RangeError('--budget requires a non-negative number');
  const n = Number(raw);
  if (!Number.isFinite(n) || n < 0) throw new RangeError(`--budget must be a non-negative finite number (got ${raw})`);
  return n;
}

/** A caller bound to one run's cache, budget and spend. */
export function makeModelCaller({ clients, cacheDir, budgetUsd = null, promptVersion = 'v1', progress = null }) {
  if (budgetUsd !== null && (typeof budgetUsd !== 'number' || !Number.isFinite(budgetUsd) || budgetUsd < 0)) {
    throw new RangeError(`budgetUsd must be a non-negative finite number (got ${budgetUsd})`);
  }
  const emit = typeof progress === 'function' ? progress : progress ? (line) => process.stderr.write(`${line}\n`) : null;
  const spend = { usd: 0, jevTokens: 0, llmInputTokens: 0, llmOutputTokens: 0, calls: 0, cached: 0 };
  const file = (key) => join(cacheDir, `${key}.json`);
  const cacheGet = (key) => {
    if (!cacheDir) return null;
    try { return JSON.parse(readFileSync(file(key), 'utf8')); } catch { return null; }
  };
  const cachePut = (key, value) => {
    if (!cacheDir) return;
    mkdirSync(cacheDir, { recursive: true });
    const tmp = `${file(key)}.${process.pid}.tmp`;
    writeFileSync(tmp, JSON.stringify(value));
    renameSync(tmp, file(key));
  };
  const guard = (reserveUsd = 0) => {
    if (budgetUsd === null) return;
    if (spend.usd >= budgetUsd || spend.usd + reserveUsd > budgetUsd) {
      throw new BudgetExceeded(`budget $${budgetUsd} would be exceeded ($${spend.usd.toFixed(4)} spent, ~$${reserveUsd.toFixed(4)} estimated)`);
    }
  };

  /** Jev items `{id, state, questions}`; resolves to a Map of id → answers for the items that
   * succeeded. A 401/402/403 throws: the credential is missing or refused. */
  async function evaluate({ stage, model = 'jev-latest', items, concurrency = 8, budgetMs = 60000 }) {
    const out = new Map();
    const todo = [];
    for (const item of items) {
      const key = sha({ kind: 'jev', stage, promptVersion, model, state: item.state, questions: item.questions });
      const hit = cacheGet(key);
      if (hit) { out.set(item.id, hit.answers); spend.cached++; } else todo.push({ ...item, key });
    }
    let batch = 0;
    for (let k = 0; k < todo.length; ) {
      const firstEst = estimateJevItemUsd(todo[k], model);
      guard(firstEst);
      const chunk = [todo[k]];
      let est = firstEst;
      while (chunk.length < JEV_BATCH && k + chunk.length < todo.length) {
        const nextEst = estimateJevItemUsd(todo[k + chunk.length], model);
        if (budgetUsd !== null && spend.usd + est + nextEst > budgetUsd) break;
        chunk.push(todo[k + chunk.length]);
        est += nextEst;
      }
      k += chunk.length;
      batch++;
      const res = await clients.evaluateBatch({ items: chunk.map((t) => ({ id: t.id, model, state: t.state, questions: t.questions })), concurrency, budgetMs });
      const tokens = (res.usage?.input_tokens ?? 0) + (res.usage?.output_tokens ?? 0);
      spend.calls++;
      spend.jevTokens += tokens;
      spend.usd += costOf(model, { inputTokens: res.usage?.input_tokens ?? 0, outputTokens: res.usage?.output_tokens ?? 0 }) ?? 0;
      const byId = new Map((res.items ?? []).map((it) => [it.id, it]));
      for (const t of chunk) {
        const it = byId.get(t.id);
        if ([401, 402, 403].includes(it?.statusCode)) throw new Error(`Jev refused the request (HTTP ${it.statusCode}); set up the TypeSafe credential for Rhizome`);
        if (it?.status === 'succeeded' && it.response?.answers) {
          out.set(t.id, it.response.answers);
          cachePut(t.key, { stage, answers: it.response.answers });
        }
      }
      if (emit) emit(`[${stage}] jev batch ${batch} (${chunk.length} items), ${spend.calls} calls, ${spend.cached} cached, $${spend.usd.toFixed(4)}`);
    }
    return out;
  }

  /** One structured LLM call; resolves to `{output, usage, usd, cached}`. */
  async function generate({ stage, provider = 'claude', model = 'sonnet', effort = 'low', prompt, schema }) {
    const key = sha({ kind: 'llm', stage, promptVersion, provider, model, effort, prompt, schema });
    const hit = cacheGet(key);
    if (hit) {
      spend.cached++;
      if (emit) emit(`[${stage}] generate ${hit.model || model} (cached), ${spend.calls} calls, ${spend.cached} cached, $${spend.usd.toFixed(4)}`);
      return { output: hit.output, usage: hit.usage, usd: 0, cached: true };
    }
    guard(estimateGenerateUsd(prompt, model));
    const r = await clients.generate({ provider, model, effort, prompt, schema: provider === 'codex' && schema ? strictSchema(schema) : schema });
    const usage = r.usage ?? {};
    const usd = Math.max(costOf(r.model || model, usage) ?? 0, usage.costUsd ?? 0);
    const output = provider === 'codex' ? dropNulls(r.output) : r.output;
    spend.calls++;
    spend.usd += usd;
    spend.llmInputTokens += (usage.inputTokens ?? 0) + (inputIncludesReads(r.model || model) ? 0 : (usage.cachedInputTokens ?? 0)) + (usage.cacheWriteInputTokens ?? 0);
    spend.llmOutputTokens += usage.outputTokens ?? 0;
    cachePut(key, { stage, model: r.model || model, output, usage });
    if (emit) emit(`[${stage}] generate ${r.model || model}, ${spend.calls} calls, ${spend.cached} cached, $${spend.usd.toFixed(4)}`);
    return { output, usage, usd, cached: false };
  }

  return {
    checkJevCredentials: () => clients.checkJevCredentials(),
    evaluate,
    generate,
    spend: () => ({ ...spend, usd: Math.round(spend.usd * 1e6) / 1e6 }),
  };
}
