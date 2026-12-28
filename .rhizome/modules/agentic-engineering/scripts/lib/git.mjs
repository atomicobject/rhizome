// Shared helpers for the agentic-engineering read actions: Git, gh, the graph, and the action protocol.
// Actions run in the repository root with their input JSON on stdin; stdout carries one JSON value,
// and exit 2 with a stderr line is a refusal.

import { execFileSync, spawn } from 'node:child_process';
import { mkdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

/** Folders the delivery records live in; the starter's templates install them here in every repository. */
export const EFFORTS_DIR = 'docs/efforts';
export const SPECS_DIR = 'docs/specs';

export class Refused extends Error {}

/**
 * True when the module at metaUrl is the script Node was started with. Node resolves import.meta.url
 * through symbolic links and leaves process.argv[1] as typed, so compare real paths.
 */
export function isMain(metaUrl) {
  try {
    return Boolean(process.argv[1]) && metaUrl === pathToFileURL(realpathSync(process.argv[1])).href;
  } catch {
    return false;
  }
}

/** Read the action input from stdin (empty when run by hand). */
export function readInput() {
  try {
    const text = readFileSync(0, 'utf8').trim();
    return text ? JSON.parse(text) : {};
  } catch {
    return {};
  }
}

/** Run an action's main function and print its result or refusal. */
export async function runAction(main) {
  try {
    process.stdout.write(`${JSON.stringify(await main(readInput()))}\n`);
  } catch (error) {
    process.stderr.write(`${error instanceof Error ? error.message : String(error)}\n`);
    process.exit(error instanceof Refused ? 2 : 1);
  }
}

/** Run git synchronously; returns stdout as a string (or Buffer with `raw`). Throws on failure. */
export function git(root, args, { input, raw = false } = {}) {
  const out = execFileSync('git', args, { cwd: root, input, maxBuffer: 256 * 1024 * 1024, stdio: ['pipe', 'pipe', 'pipe'] });
  return raw ? out : out.toString('utf8');
}

/** True when root is inside a Git work tree. */
export function isGitRepo(root) {
  try {
    return git(root, ['rev-parse', '--is-inside-work-tree']).trim() === 'true';
  } catch {
    return false;
  }
}

/**
 * The default branch: origin's HEAD when set, else origin/main, origin/master, main, or master.
 * @returns {{ name: string, ref: string, tip: string } | null}
 */
export function defaultBranch(root) {
  const tryRef = ref => {
    try {
      return git(root, ['rev-parse', '--verify', '--quiet', `${ref}^{commit}`]).trim() || null;
    } catch {
      return null;
    }
  };
  let originHead = null;
  try {
    originHead = git(root, ['symbolic-ref', '--quiet', '--short', 'refs/remotes/origin/HEAD']).trim();
  } catch {}
  for (const ref of [originHead, 'origin/main', 'origin/master', 'main', 'master'].filter(Boolean)) {
    const tip = tryRef(ref);
    if (tip) return { name: ref.replace(/^origin\//, ''), ref, tip };
  }
  return null;
}

/**
 * Read objects with one `git cat-file --batch`. Names may be shas or `<rev>:<path>`.
 * @returns {Map<string, { sha: string, type: string, data: Buffer } | null>}
 */
export function catFile(root, names) {
  const out = new Map();
  const unique = [...new Set(names)];
  if (!unique.length) return out;
  const buf = git(root, ['cat-file', '--batch'], { input: `${unique.join('\n')}\n`, raw: true });
  let pos = 0;
  for (const name of unique) {
    const nl = buf.indexOf(10, pos);
    const header = buf.subarray(pos, nl).toString('utf8');
    pos = nl + 1;
    // `<sha> <type> <size>`, or `<name> missing` where the name may contain spaces.
    const m = header.match(/^([0-9a-f]{40,64}) (\S+) (\d+)$/);
    if (!m) {
      out.set(name, null);
      continue;
    }
    const [, sha, type, size] = m;
    const n = Number(size);
    out.set(name, { sha, type, data: buf.subarray(pos, pos + n) });
    pos += n + 1;
  }
  return out;
}

/** Entries of a raw tree object: { mode, name, sha }. */
export function parseTree(data) {
  const entries = [];
  let pos = 0;
  while (pos < data.length) {
    const space = data.indexOf(32, pos);
    const nul = data.indexOf(0, space);
    entries.push({ mode: data.subarray(pos, space).toString(), name: data.subarray(space + 1, nul).toString('utf8'), sha: data.subarray(nul + 1, nul + 21).toString('hex') });
    pos = nul + 21;
  }
  return entries;
}

/** Run a command asynchronously with a timeout; resolves { code, out, err, missing }. */
export function run(cmd, args, { cwd, timeoutMs = 15000 } = {}) {
  return new Promise(resolve => {
    let out = '';
    let err = '';
    let child;
    try {
      child = spawn(cmd, args, { cwd, stdio: ['ignore', 'pipe', 'pipe'] });
    } catch {
      resolve({ code: null, out, err, missing: true });
      return;
    }
    const timer = setTimeout(() => child.kill('SIGKILL'), timeoutMs);
    child.stdout.on('data', d => (out += d));
    child.stderr.on('data', d => (err += d));
    child.on('error', e => {
      clearTimeout(timer);
      resolve({ code: null, out, err: String(e.message), missing: /** @type {any} */ (e).code === 'ENOENT' });
    });
    child.on('close', code => {
      clearTimeout(timer);
      resolve({ code, out, err: code === null ? `timed out after ${timeoutMs / 1000} s` : err, missing: false });
    });
  });
}

/** Last non-empty line of a message. */
export const lastLine = text => String(text ?? '').trim().split('\n').filter(Boolean).pop()?.trim() ?? '';

const GRAPH_CODE = `const [graph, user, ...extra] = await Promise.all([
  rzm.ontologyQuery({ query: input.query }),
  rzm.currentUser({ action: 'validate' }).catch(error => ({ ok: false, error: String(error?.message ?? error) })),
  ...input.extra.map(query => rzm.ontologyQuery({ query }).catch(error => ({ ok: false, error: String(error?.message ?? error) }))),
]);
return { graph, user, extra };`;

/**
 * One ontology query result: its data and typed-root coverage, or why it was not read. A record that lacks a
 * required field adds an error below its root and fails the call, yet every row is there: `incomplete` says so.
 */
function queryResult(r) {
  const errors = r?.payload?.errors ?? r?.diagnostic?.errors ?? [];
  const failed = errors.find(e => !(e.path?.length > 1));
  if (r?.payload?.data && !failed && (r.ok || errors.length)) {
    const incomplete = errors.length ? `${errors.length} ${errors.length === 1 ? 'value is' : 'values are'} missing or invalid in the records read: ${errors[0].message}` : null;
    return { data: r.payload.data, typedRoots: r.payload.extensions?.typedRoots ?? {}, reason: null, incomplete };
  }
  return { data: null, typedRoots: {}, reason: `graph query: ${(failed ?? errors[0])?.message || lastLine(r?.stderr) || r?.error || 'failed'}`, incomplete: null };
}

/**
 * One code-mode call through the Rhizome runtime for this repository (RZM names the binary that runs the
 * action): a GraphQL query, optional extra queries that may fail on their own, and the configured current
 * user. Never throws; each `reason` says why that query was not read, and `incomplete` what its rows lack.
 * @param {string} root @param {string} query @param {string[]} [extra]
 * @returns {Promise<{ data: any, typedRoots: Record<string, any>, user: any, reason: string | null, incomplete: string | null,
 *   extra: { data: any, typedRoots: Record<string, any>, reason: string | null, incomplete: string | null }[] }>}
 */
export async function graphRead(root, query, extra = []) {
  const bin = process.env.RZM || 'rzm';
  const r = await run(bin, ['agent', 'code', 'execute', '--timeout', '60s', '--input', JSON.stringify({ query, extra }), '--code', GRAPH_CODE], { cwd: root, timeoutMs: 70000 });
  const unread = reason => ({ data: null, typedRoots: {}, reason, incomplete: null });
  const fail = reason => ({ ...unread(reason), user: null, extra: extra.map(() => unread(reason)) });
  if (r.missing) return fail(`${bin} not found`);
  let body;
  try {
    body = JSON.parse(r.out);
  } catch {
    return fail(`code mode: ${lastLine(r.err) || `exit ${r.code}`}`);
  }
  const removeSpill = () => {
    if (!body.spilled || !body.outputFile) return;
    try { rmSync(body.outputFile, { force: true }); } catch {}
  };
  if (!body.ok) {
    let message = body.error?.message;
    if (body.spilled && body.outputFile) {
      try {
        const spilled = JSON.parse(readFileSync(body.outputFile, 'utf8'));
        message = spilled?.error?.message || message;
      } catch {} finally {
        removeSpill();
      }
    }
    return fail(`code mode: ${message ?? 'failed'}`);
  }
  let result = body.result;
  if (body.spilled && body.outputFile) {
    // A large result is written to a file and stdout carries only a summary naming it.
    try {
      const spilled = JSON.parse(readFileSync(body.outputFile, 'utf8'));
      result = spilled && typeof spilled === 'object' && Object.hasOwn(spilled, 'ok') && Object.hasOwn(spilled, 'result') ? spilled.result : spilled;
    } catch (error) {
      return fail(`code mode: spilled result not read: ${error.message}`);
    } finally {
      removeSpill();
    }
  }
  const { graph, user, extra: extraResults = [] } = result ?? {};
  const who = user?.ok ? user.payload : { configured: false, found: false, error: user?.diagnostic?.error || lastLine(user?.stderr) || user?.error || 'current user not read' };
  return { ...queryResult(graph), user: who, extra: extra.map((_, i) => queryResult(extraResults[i])) };
}

/** A small JSON cache under .rhizome/cache, which `rzm init`'s .rhizome/.gitignore keeps out of Git. */
export function cache(root, name) {
  const dir = join(root, '.rhizome', 'cache', 'agentic-engineering');
  const file = join(dir, `${name}.json`);
  let data = {};
  try {
    data = JSON.parse(readFileSync(file, 'utf8'));
  } catch {}
  return {
    data,
    save(next) {
      try {
        mkdirSync(dir, { recursive: true });
        writeFileSync(file, JSON.stringify(next));
      } catch {}
    },
  };
}
