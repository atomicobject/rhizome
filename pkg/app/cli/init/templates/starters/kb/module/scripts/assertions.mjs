#!/usr/bin/env node
/**
 * Validated, idempotent, atomic batch mutator for Markdown `Assertion` notes in the kb starter.
 *
 *   assertions.mjs apply --input <file.jsonl|file.json> [--apply] [--json]
 *   assertions.mjs apply --from-triage <unfiled-report.json> [--min-score <0..1>] [--apply] [--json]
 *
 * Dry run by default: validates every op against the filesystem and KB Assertion schema before
 * writing anything, prints a per-op planned diff summary and totals line, and writes atomically
 * per file only with `--apply`. Preserves untouched frontmatter lines and body bytes verbatim.
 *
 * Plain Node 22.0+ with zero third-party packages and zero `rzm` dependency.
 */
import { randomBytes } from 'node:crypto';
import { existsSync, lstatSync, mkdirSync, readdirSync, readFileSync, realpathSync, renameSync, unlinkSync, writeFileSync } from 'node:fs';
import { dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import { safeLocalPath } from './lib/locators-core.mjs';
import { findUnquotedColon, parseModelYaml, splitFlowItems, stripInlineComment } from './lib/model-yaml.mjs';
import { resolveRecordProductScope } from './lib/modeling-core.mjs';
import { assertWritableBySourceOwnership } from './lib/source-ownership.mjs';

/** Allowed lowercase `Assertion.status` values recognized across KB views and curation scripts. */
export const ALLOWED_STATUSES = Object.freeze([
  'active',
  'open',
  'draft',
  'resolved',
  'closed',
  'mitigated',
  'answered',
  'accepted',
  'retired',
  'done',
  'withdrawn',
  'retracted',
  'superseded',
  'archived',
]);
const ALLOWED_STATUS_SET = new Set(ALLOWED_STATUSES);

/** Map-shaped frontmatter `connections.<predicate>` keys projected by `ontology/assertions.graphql`. */
export const ALLOWED_CONNECTION_PREDICATES = Object.freeze([
  'supports',
  'refines',
  'depends-on',
  'contradicts',
  'supersedes',
  'resolves',
  'relates-to',
  'corroborated-by',
  'supported-by',
  'superseded-by',
  'resolved-by',
]);
const ALLOWED_PREDICATE_SET = new Set(ALLOWED_CONNECTION_PREDICATES);

/** Predicates whose target is a `Source` note rather than an `Assertion` note. */
export const SOURCE_CONNECTION_PREDICATES = Object.freeze(new Set(['corroborated-by']));

const OP_KEYS = new Set(['assertion', 'addConcepts', 'removeConcepts', 'status', 'addConnections']);
const CONN_KEYS = new Set(['predicate', 'target']);

const ASSERTION_PATH_RE = /^(?:products\/[A-Za-z0-9_-]+\/)?assertions\/.+\.md$/;
const CONCEPT_PATH_RE = /^(?:products\/[A-Za-z0-9_-]+\/)?concepts\/.+\.md$/;
const SOURCE_PATH_RE = /^(?:products\/[A-Za-z0-9_-]+\/)?sources\/.+\.md$/;
const RAW_SOURCE_RE = /(?:^|\/)sources\/_raw\//;

const USAGE = 'usage: assertions.mjs apply (--input <file.jsonl|json> | --from-triage <report.json> [--min-score <0..1>]) [--apply] [--json]';

// ---------------------------------------------------------------- input parsing

function isPlainObject(v) {
  return v !== null && typeof v === 'object' && !Array.isArray(v);
}

/** Parses a JSON array, single JSON object, or JSONL file into an array of raw op objects. */
export function parseOpsText(text, sourceLabel = 'input') {
  const clean = String(text ?? '').replace(/^\uFEFF/, '');
  const trimmed = clean.trim();
  if (!trimmed) return [];

  if (trimmed.startsWith('[')) {
    let parsed;
    try {
      parsed = JSON.parse(trimmed);
    } catch (err) {
      throw new Error(`${sourceLabel}: invalid JSON array (${err.message})`);
    }
    if (!Array.isArray(parsed)) throw new Error(`${sourceLabel}: expected a JSON array of operations`);
    return parsed;
  }

  // Try single JSON object first (only when the entire file parses as one value).
  if (trimmed.startsWith('{')) {
    try {
      const single = JSON.parse(trimmed);
      if (isPlainObject(single)) {
        if ((single.command === 'unfiled' || single.command === 'hygiene') && single.assertion === undefined) {
          throw new Error(`${sourceLabel}: looks like a triage report (${single.command}); pass it with --from-triage instead of --input`);
        }
        return [single];
      }
      throw new Error(`${sourceLabel}: expected JSON object(s), got ${typeof single}`);
    } catch (err) {
      if (err.message.startsWith(`${sourceLabel}:`)) throw err;
      // Fall through to JSONL parsing for multi-line NDJSON.
    }
  }

  const ops = [];
  const lines = clean.split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].trim();
    if (!line) continue;
    let obj;
    try {
      obj = JSON.parse(line);
    } catch (err) {
      throw new Error(`${sourceLabel} line ${i + 1}: invalid JSON (${err.message})`);
    }
    ops.push(obj);
  }
  return ops;
}

/** Parses a numeric score threshold in [0, 1]. */
export function parseMinScore(raw, fallback = 0.8) {
  if (raw === undefined || raw === null) return fallback;
  const s = String(raw).trim();
  if (!s) throw new RangeError('--min-score cannot be empty');
  const n = Number(s);
  if (!Number.isFinite(n) || n < 0 || n > 1) {
    throw new RangeError(`--min-score must be a number between 0 and 1 (got ${JSON.stringify(raw)})`);
  }
  return n;
}

/** Converts a screened `triage.mjs unfiled --json` report into assertion concept-link ops. */
export function opsFromTriageReport(report, { minScore = 0.8 } = {}) {
  const threshold = parseMinScore(minScore, 0.8);
  if (!isPlainObject(report)) {
    throw new Error('triage report must be a JSON object');
  }
  if (report.command === 'hygiene') {
    throw new Error('triage hygiene reports cannot be applied directly; confirm each pair against sources and pass explicit ops via --input');
  }
  if (report.command !== 'unfiled') {
    throw new Error(`unsupported triage report command ${JSON.stringify(report.command ?? null)}; expected "unfiled"`);
  }
  if (report.unscreened) {
    throw new Error('unscreened triage reports cannot be applied directly; configure Jev or review and pass explicit ops via --input');
  }
  if (!Array.isArray(report.stageA?.proposals)) {
    throw new Error('triage unfiled report is missing stageA.proposals');
  }

  const ops = [];
  let skipped = 0;
  let reviewFlagged = 0;
  for (const proposal of report.stageA.proposals) {
    if (!isPlainObject(proposal)) {
      ops.push(proposal);
      continue;
    }
    const candidates = [proposal.primary, ...(Array.isArray(proposal.also) ? proposal.also : [])];
    const selected = candidates.filter((c) => isPlainObject(c) && typeof c.concept === 'string' && typeof c.jev === 'number' && c.jev >= threshold);
    if (!selected.length) {
      skipped++;
      continue;
    }
    for (const c of selected) {
      if (c.review) reviewFlagged++;
    }
    ops.push({
      assertion: proposal.assertion,
      addConcepts: selected.map((c) => c.concept),
    });
  }
  return { ops, skipped, reviewFlagged, minScore: threshold };
}

// ---------------------------------------------------------------- filesystem + frontmatter helpers

function stripWikilink(raw) {
  const s = String(raw ?? '').trim();
  const unwrapped = s.startsWith('[[') && s.endsWith(']]') ? s.slice(2, -2) : s;
  return unwrapped.split('|')[0].split('#')[0].trim().replace(/\\/g, '/').replace(/^\.\//, '');
}

function normalizeNotePath(raw, base) {
  const s0 = String(raw ?? '').trim();
  const wasWiki = s0.startsWith('[[') && s0.endsWith(']]');
  let s = stripWikilink(s0);
  if (!s) return '';
  if (!s.endsWith('.md')) {
    const tail = s.split('/').pop() ?? '';
    if (wasWiki || !/\.[A-Za-z0-9]+$/.test(tail) || (base && safeLocalPath(`${s}.md`) && existsSync(join(base, `${s}.md`)))) {
      s = `${s}.md`;
    }
  }
  return s;
}

function splitFrontmatter(raw) {
  const bom = raw.startsWith('\uFEFF') ? '\uFEFF' : '';
  const text = bom ? raw.slice(1) : raw;
  const match = /^---(\r?\n)([\s\S]*?)(\r?\n)---(\r?\n|$)/.exec(text);
  if (!match) {
    const empty = /^---(\r?\n)---(\r?\n|$)/.exec(text);
    if (!empty) return null;
    return { bom, eol: empty[1], open: `---${empty[1]}`, yaml: '', close: `---${empty[2]}`, body: text.slice(empty[0].length), empty: true };
  }
  return { bom, eol: match[1], open: `---${match[1]}`, yaml: match[2], close: `${match[3]}---${match[4]}`, body: text.slice(match[0].length), empty: false };
}

function reconstructFrontmatter(parts, lines) {
  const yaml = lines.join(parts.eol);
  if (parts.empty) {
    if (!yaml) return `${parts.bom}${parts.open}${parts.close}${parts.body}`;
    return `${parts.bom}${parts.open}${yaml}${parts.eol}${parts.close}${parts.body}`;
  }
  return `${parts.bom}${parts.open}${yaml}${parts.close}${parts.body}`;
}

function readRegisteredProducts(realRoot) {
  const set = new Set();
  try {
    const text = readFileSync(join(realRoot, '.kb', 'config', 'vault.md'), 'utf8');
    const parts = splitFrontmatter(text);
    if (parts?.yaml) {
      const fm = parseModelYaml(parts.yaml, { preserveUnsafeIntegersAsText: true });
      if (Array.isArray(fm.products)) {
        for (const p of fm.products) if (typeof p === 'string' && p.trim()) set.add(p.trim());
      }
    }
  } catch { /* optional */ }
  try {
    for (const entry of readdirSync(join(realRoot, 'products'), { withFileTypes: true })) {
      if (entry.isDirectory() && !entry.isSymbolicLink()) set.add(entry.name);
    }
  } catch { /* optional */ }
  return [...set].sort();
}

function inspectVaultFile(realRoot, relPath) {
  if (!safeLocalPath(relPath)) {
    return { ok: false, code: 'invalid_path', message: `invalid vault-relative path "${relPath}"` };
  }
  let cur = realRoot;
  for (const seg of relPath.split('/')) {
    cur = join(cur, seg);
    let st;
    try {
      st = lstatSync(cur);
    } catch (err) {
      if (err?.code === 'ENOENT') {
        return { ok: false, code: 'not_found', message: `file does not exist: ${relPath}` };
      }
      return { ok: false, code: 'read_error', message: `cannot inspect ${relPath}: ${err.message}` };
    }
    if (st.isSymbolicLink()) {
      return { ok: false, code: 'symlink_refused', message: `symlinks are not allowed: ${relPath}` };
    }
  }
  let st;
  try {
    st = lstatSync(cur);
  } catch (err) {
    return { ok: false, code: 'read_error', message: `cannot inspect ${relPath}: ${err.message}` };
  }
  if (!st.isFile()) {
    return { ok: false, code: 'not_a_file', message: `not a regular file: ${relPath}` };
  }
  const relCheck = relative(realRoot, cur);
  if (relCheck === '..' || relCheck.startsWith(`..${sep}`) || isAbsolute(relCheck)) {
    return { ok: false, code: 'path_escape', message: `path escapes vault root: ${relPath}` };
  }
  let raw;
  try {
    raw = readFileSync(cur, 'utf8');
  } catch (err) {
    return { ok: false, code: 'read_error', message: `cannot read ${relPath}: ${err.message}` };
  }
  const parts = splitFrontmatter(raw);
  let fm = {};
  if (parts) {
    if (parts.yaml.trimStart().startsWith('{')) {
      return { ok: false, code: 'unsupported_frontmatter', message: `${relPath}: top-level flow-mapping frontmatter is not supported` };
    }
    try {
      fm = parts.yaml.trim() ? parseModelYaml(parts.yaml, { preserveUnsafeIntegersAsText: true }) : {};
    } catch (err) {
      return { ok: false, code: 'invalid_frontmatter', message: `${relPath}: invalid YAML frontmatter (${err.message})` };
    }
  }
  const kbId = typeof fm.id === 'string' && fm.id.trim() ? fm.id.trim() : null;
  const declaredType = fm.type !== undefined && fm.type !== null && String(fm.type).trim() !== '' ? String(fm.type).trim().toLowerCase() : null;
  return { ok: true, abs: cur, rel: relPath, raw, parts, fm, kbId, declaredType };
}

function productScopesCompatible(sourceScope, targetScope) {
  if (sourceScope.kind !== 'product' || targetScope.kind !== 'product') return true;
  return sourceScope.products.some((p) => targetScope.products.includes(p));
}

function conceptWikilink(conceptPath) {
  return `[[${conceptPath.replace(/\.md$/i, '')}]]`;
}

function entryMatchesTarget(rawEntry, targetPath, targetInfo) {
  const cleaned = stripWikilink(rawEntry);
  if (!cleaned) return false;
  const targetNoExt = targetPath.replace(/\.md$/i, '');
  if (cleaned === targetPath || cleaned === targetNoExt) return true;
  if (targetInfo?.kbId && cleaned === targetInfo.kbId) return true;
  if (!cleaned.includes('/')) {
    const targetStem = targetNoExt.split('/').pop();
    if (cleaned.replace(/\.md$/i, '').toLowerCase() === targetStem.toLowerCase()) return true;
  }
  return false;
}

function connectionRefValue(targetPath, targetInfo) {
  return targetInfo?.kbId ?? targetPath;
}

// ---------------------------------------------------------------- minimal textual frontmatter editor

function detectBlockScalar(afterColonRaw) {
  const stripped = stripInlineComment(afterColonRaw).trim();
  return /^[|>][+-]?\d*[+-]?$/.test(stripped);
}

function parseKeyName(rawKey) {
  const k = rawKey.trim();
  if (k.startsWith('"') && k.endsWith('"')) {
    try { return JSON.parse(k); } catch { return k; }
  }
  if (k.startsWith("'") && k.endsWith("'")) {
    return k.slice(1, -1).replace(/''/g, "'");
  }
  return k;
}

function scanEntries(lines, targetIndent = 0, from = 0, to = lines.length) {
  const entries = [];
  let blockScalarParentIndent = null;
  for (let i = from; i < to; i++) {
    const line = lines[i];
    const trimmed = line.trim();
    const indent = line.length - line.trimStart().length;
    if (blockScalarParentIndent !== null) {
      if (trimmed === '' || indent > blockScalarParentIndent) continue;
      blockScalarParentIndent = null;
    }
    if (!trimmed || trimmed.startsWith('#')) continue;
    if (indent < targetIndent) break;
    if (indent === targetIndent && !(trimmed === '-' || trimmed.startsWith('- '))) {
      const colonIdx = findUnquotedColon(trimmed);
      if (colonIdx !== -1) {
        const rawKey = trimmed.slice(0, colonIdx).trim();
        const key = parseKeyName(rawKey);
        const valueRaw = trimmed.slice(colonIdx + 1).trim();
        entries.push({ key, rawKey, start: i, end: to, valueRaw });
        if (detectBlockScalar(valueRaw)) blockScalarParentIndent = targetIndent;
        continue;
      }
    }
    const colonIdx = findUnquotedColon(trimmed);
    if (colonIdx !== -1 && detectBlockScalar(trimmed.slice(colonIdx + 1))) {
      blockScalarParentIndent = trimmed.startsWith('- ') ? indent + 2 : indent;
    } else if (/^-\s+[|>][+-]?\d*[+-]?$/.test(stripInlineComment(trimmed).trim())) {
      blockScalarParentIndent = indent;
    }
  }
  for (let idx = 0; idx < entries.length; idx++) {
    let end = idx + 1 < entries.length ? entries[idx + 1].start : to;
    while (end > entries[idx].start + 1) {
      const prev = lines[end - 1];
      const t = prev.trim();
      const ind = prev.length - prev.trimStart().length;
      if (t === '' || (t.startsWith('#') && ind <= targetIndent)) end--;
      else break;
    }
    entries[idx].end = end;
  }
  return entries;
}

function splitTrailingComment(raw) {
  const without = stripInlineComment(raw);
  const tail = raw.slice(without.length);
  return {
    value: without.trim(),
    comment: tail.trimStart().startsWith('#') ? tail : '',
  };
}

function parseYamlScalar(rawToken) {
  return parseModelYaml(`v: ${rawToken}`, { preserveUnsafeIntegersAsText: true }).v;
}

function preferDoubleQuotes(lines) {
  return lines.some((l) => /^(?:id|type|headline|kind|status|confidence):\s*"/.test(l));
}

function isYamlNull(v) {
  return v === '' || v === 'null' || v === 'Null' || v === 'NULL' || v === '~';
}

function editStatusInLines(lines, newStatus, quoteNew) {
  const entries = scanEntries(lines, 0, 0, lines.length);
  const entry = entries.find((e) => e.key === 'status');
  const defaultRendered = quoteNew ? JSON.stringify(newStatus) : newStatus;
  if (!entry) {
    lines.push(`status: ${defaultRendered}`);
    return;
  }
  if (entry.end === entry.start + 1) {
    const { value, comment } = splitTrailingComment(entry.valueRaw);
    let rendered = defaultRendered;
    if (value.startsWith('"') && value.endsWith('"')) rendered = JSON.stringify(newStatus);
    else if (value.startsWith("'") && value.endsWith("'")) rendered = `'${newStatus}'`;
    else if (!isYamlNull(value)) rendered = newStatus;
    lines[entry.start] = `${entry.rawKey}: ${rendered}${comment}`;
    return;
  }
  lines.splice(entry.start, entry.end - entry.start, `${entry.rawKey}: ${defaultRendered}`);
}

function editListEntry(lines, entry, { indentStr, defaultItemIndent, keepFn, additions }) {
  const { value, comment } = splitTrailingComment(entry.valueRaw);

  // Inline flow list: `key: [...]`
  if (entry.end === entry.start + 1 && value.startsWith('[') && value.endsWith(']')) {
    const inner = value.slice(1, -1).trim();
    const rawItems = inner ? splitFlowItems(inner) : [];
    const kept = [];
    for (const tok of rawItems) {
      const parsed = parseYamlScalar(tok);
      if (keepFn(parsed)) kept.push(tok);
    }
    for (const add of additions) kept.push(JSON.stringify(add));
    lines[entry.start] = `${indentStr}${entry.rawKey}: [${kept.join(', ')}]${comment}`;
    return;
  }

  // Empty/null key: `key:` or `key: null` with no body lines.
  if (entry.end === entry.start + 1 && isYamlNull(value)) {
    if (!additions.length) return;
    lines.splice(
      entry.start,
      1,
      `${indentStr}${entry.rawKey}:${comment}`,
      ...additions.map((a) => `${defaultItemIndent}- ${JSON.stringify(a)}`),
    );
    return;
  }

  // Block sequence under `key:`.
  if (isYamlNull(value)) {
    let itemIndent = defaultItemIndent;
    let sawItem = false;
    const keptLines = [lines[entry.start]];
    let remainingItems = 0;
    let lastItemOutIdx = 0;
    for (let i = entry.start + 1; i < entry.end; i++) {
      const line = lines[i];
      const m = /^([ \t]*)-\s+(.*)$/.exec(line);
      if (m) {
        if (!sawItem) {
          itemIndent = m[1];
          sawItem = true;
        }
        const parsed = parseYamlScalar(m[2]);
        if (keepFn(parsed)) {
          keptLines.push(line);
          remainingItems++;
          lastItemOutIdx = keptLines.length - 1;
        }
      } else {
        keptLines.push(line);
      }
    }
    if (remainingItems === 0 && additions.length === 0) {
      lines.splice(entry.start, entry.end - entry.start, `${indentStr}${entry.rawKey}: []${comment}`);
      return;
    }
    const insertAfter = remainingItems > 0 ? lastItemOutIdx : keptLines.length - 1;
    const addedLines = additions.map((a) => `${itemIndent}- ${JSON.stringify(a)}`);
    keptLines.splice(insertAfter + 1, 0, ...addedLines);
    lines.splice(entry.start, entry.end - entry.start, ...keptLines);
    return;
  }

  // Legacy bare scalar string (e.g., `supports: "a-1"`).
  const parsed = parseYamlScalar(value);
  const kept = typeof parsed === 'string' && keepFn(parsed) ? [parsed] : [];
  const all = [...kept, ...additions];
  if (!all.length) {
    lines.splice(entry.start, entry.end - entry.start, `${indentStr}${entry.rawKey}: []${comment}`);
    return;
  }
  lines.splice(
    entry.start,
    entry.end - entry.start,
    `${indentStr}${entry.rawKey}:${comment}`,
    ...all.map((v) => `${defaultItemIndent}- ${JSON.stringify(v)}`),
  );
}

function editConceptsInLines(lines, { removals, additions }) {
  if (!removals.length && !additions.length) return;
  const entries = scanEntries(lines, 0, 0, lines.length);
  const entry = entries.find((e) => e.key === 'concepts');
  const keepFn = (val) => typeof val !== 'string' || !removals.some((r) => entryMatchesTarget(val, r.path, r.info));
  if (!entry) {
    if (!additions.length) return;
    lines.push('concepts:', ...additions.map((a) => `  - ${JSON.stringify(a)}`));
    return;
  }
  editListEntry(lines, entry, { indentStr: '', defaultItemIndent: '  ', keepFn, additions });
}

function renderConnectionsBlock(predMap, baseIndent = 2) {
  const pad = ' '.repeat(baseIndent);
  const itemPad = ' '.repeat(baseIndent + 2);
  const out = [];
  for (const [pred, refs] of predMap) {
    if (!refs.length) {
      out.push(`${pad}${pred}: []`);
      continue;
    }
    out.push(`${pad}${pred}:`);
    for (const ref of refs) out.push(`${itemPad}- ${JSON.stringify(ref)}`);
  }
  return out;
}

function detectChildIndent(lines, start, end, fallback = 2) {
  for (let i = start + 1; i < end; i++) {
    const t = lines[i].trim();
    if (!t || t.startsWith('#')) continue;
    return lines[i].length - lines[i].trimStart().length;
  }
  return fallback;
}

function editConnectionsInLines(lines, fmConnections, additionsByPred) {
  if (!additionsByPred.size) return;
  const entries = scanEntries(lines, 0, 0, lines.length);
  const entry = entries.find((e) => e.key === 'connections');
  if (!entry) {
    lines.push('connections:', ...renderConnectionsBlock(additionsByPred, 2));
    return;
  }
  const { value, comment } = splitTrailingComment(entry.valueRaw);

  // Empty/null or inline flow map: rewrite just the `connections:` block in canonical map shape.
  if ((entry.end === entry.start + 1 && isYamlNull(value)) || (value.startsWith('{') && value.endsWith('}'))) {
    const merged = new Map();
    if (isPlainObject(fmConnections)) {
      for (const [k, rawVal] of Object.entries(fmConnections)) {
        const list = Array.isArray(rawVal) ? rawVal.filter((v) => typeof v === 'string') : typeof rawVal === 'string' ? [rawVal] : [];
        merged.set(k, [...list]);
      }
    }
    for (const [pred, refs] of additionsByPred) {
      const cur = merged.get(pred) ?? [];
      merged.set(pred, [...cur, ...refs]);
    }
    lines.splice(entry.start, entry.end - entry.start, `${entry.rawKey}:${comment}`, ...renderConnectionsBlock(merged, 2));
    return;
  }

  // Block map under `connections:`: edit existing predicate keys in place, append new keys at block end.
  const childIndent = detectChildIndent(lines, entry.start, entry.end);
  const childPad = ' '.repeat(childIndent);
  const itemPad = ' '.repeat(childIndent + 2);
  const childEntries = scanEntries(lines, childIndent, entry.start + 1, entry.end);
  const existingByPred = new Map(childEntries.map((ce) => [ce.key, ce]));

  const existingTargets = [...additionsByPred.entries()]
    .filter(([pred]) => existingByPred.has(pred))
    .sort(([a], [b]) => existingByPred.get(b).start - existingByPred.get(a).start);
  for (const [pred, refs] of existingTargets) {
    editListEntry(lines, existingByPred.get(pred), {
      indentStr: childPad,
      defaultItemIndent: itemPad,
      keepFn: () => true,
      additions: refs,
    });
  }

  const newPreds = new Map([...additionsByPred.entries()].filter(([pred]) => !existingByPred.has(pred)));
  if (newPreds.size) {
    const refreshed = scanEntries(lines, 0, 0, lines.length).find((e) => e.key === 'connections');
    lines.splice(refreshed.end, 0, ...renderConnectionsBlock(newPreds, childIndent));
  }
}

// ---------------------------------------------------------------- atomic file writer

function writeAtomic(file, text) {
  mkdirSync(dirname(file), { recursive: true });
  const tmp = `${file}.${process.pid}.${randomBytes(4).toString('hex')}.tmp`;
  try {
    writeFileSync(tmp, text, 'utf8');
    renameSync(tmp, file);
  } catch (err) {
    try { unlinkSync(tmp); } catch { /* ignore cleanup failure */ }
    throw err;
  }
}

// ---------------------------------------------------------------- validation + planning + apply

/**
 * Validates and plans (and with `apply: true`, atomically applies) a batch of Markdown `Assertion`
 * frontmatter mutation ops. Fails closed on any validation error across the batch without writing.
 */
export function applyAssertions(root, rawOps, { apply = false } = {}) {
  const realRoot = realpathSync(resolve(root));
  const registeredProducts = readRegisteredProducts(realRoot);
  const ops = Array.isArray(rawOps) ? rawOps : [];
  const errors = [];
  const addErr = (index, assertion, field, code, message) => {
    errors.push({ index, assertion: assertion ?? null, field, code, message });
  };

  const fileCache = new Map();
  const inspectCached = (rel) => {
    if (!fileCache.has(rel)) fileCache.set(rel, inspectVaultFile(realRoot, rel));
    return fileCache.get(rel);
  };

  const ownershipChecked = new Map();
  const checkOwnership = (rel) => {
    if (!ownershipChecked.has(rel)) {
      try {
        assertWritableBySourceOwnership(realRoot, rel);
        ownershipChecked.set(rel, null);
      } catch (err) {
        ownershipChecked.set(rel, err);
      }
    }
    return ownershipChecked.get(rel);
  };

  const validatedOps = [];
  const batchStatusByAssertion = new Map();
  const batchAddedConceptsByAssertion = new Map();
  const batchRemovedConceptsByAssertion = new Map();

  for (let i = 0; i < ops.length; i++) {
    const raw = ops[i];
    if (!isPlainObject(raw)) {
      addErr(i, null, 'op', 'invalid_op', `op #${i + 1} must be a JSON object`);
      continue;
    }

    const assertionRaw = typeof raw.assertion === 'string' ? raw.assertion.trim() : '';
    const assertionPath = assertionRaw ? normalizeNotePath(assertionRaw, realRoot) : '';

    for (const k of Object.keys(raw)) {
      if (!OP_KEYS.has(k)) {
        addErr(i, assertionPath || null, k, 'unknown_field', `op #${i + 1}: unknown field "${k}"`);
      }
    }

    if (!assertionRaw) {
      addErr(i, null, 'assertion', 'missing_assertion', `op #${i + 1}: "assertion" must be a non-empty string path`);
    }

    const hasAddConcepts = raw.addConcepts !== undefined;
    const hasRemoveConcepts = raw.removeConcepts !== undefined;
    const hasStatus = raw.status !== undefined;
    const hasAddConnections = raw.addConnections !== undefined;
    if (!hasAddConcepts && !hasRemoveConcepts && !hasStatus && !hasAddConnections) {
      addErr(i, assertionPath || null, 'op', 'empty_op', `op #${i + 1}: must specify at least one of addConcepts, removeConcepts, status, or addConnections`);
    }

    // Validate target assertion file.
    let assertionFile = null;
    let assertionScope = null;
    if (assertionRaw) {
      if (!safeLocalPath(assertionPath)) {
        addErr(i, assertionPath, 'assertion', 'invalid_path', `op #${i + 1}: invalid assertion path "${assertionRaw}"`);
      } else if (!ASSERTION_PATH_RE.test(assertionPath)) {
        addErr(i, assertionPath, 'assertion', 'not_assertion_path', `op #${i + 1}: "${assertionPath}" is not an Assertion path under assertions/`);
      } else {
        const info = inspectCached(assertionPath);
        if (!info.ok) {
          addErr(i, assertionPath, 'assertion', info.code, `op #${i + 1}: ${info.message}`);
        } else if (!info.parts) {
          addErr(i, assertionPath, 'assertion', 'missing_frontmatter', `op #${i + 1}: ${assertionPath} has no YAML frontmatter`);
        } else if (info.declaredType && info.declaredType !== 'assertion') {
          addErr(i, assertionPath, 'assertion', 'not_assertion_type', `op #${i + 1}: ${assertionPath} has frontmatter type "${info.declaredType}", expected "assertion"`);
        } else {
          assertionFile = info;
          assertionScope = resolveRecordProductScope({ notePath: assertionPath, products: info.fm.products }, registeredProducts);

          const ownErr = checkOwnership(assertionPath);
          if (ownErr) {
            addErr(i, assertionPath, 'assertion', ownErr.code ?? 'kb_source_owned', `op #${i + 1}: ${ownErr.message}`);
          }

          // Check duplicate top-level keys for any frontmatter key this op touches.
          const topEntries = scanEntries(info.parts.yaml ? info.parts.yaml.split(info.parts.eol) : [], 0);
          const checkNoDupKey = (key, field) => {
            if (topEntries.filter((e) => e.key === key).length > 1) {
              addErr(i, assertionPath, field, 'duplicate_frontmatter_key', `op #${i + 1}: ${assertionPath} declares duplicate frontmatter key "${key}"`);
            }
          };
          if (hasStatus) checkNoDupKey('status', 'status');
          if (hasAddConcepts || hasRemoveConcepts) {
            checkNoDupKey('concepts', 'concepts');
            if (info.fm.concepts !== undefined && info.fm.concepts !== null) {
              if (!Array.isArray(info.fm.concepts) || !info.fm.concepts.every((v) => typeof v === 'string')) {
                addErr(i, assertionPath, 'concepts', 'invalid_concepts_shape', `op #${i + 1}: ${assertionPath} has non-list frontmatter "concepts"`);
              }
            }
          }
          if (hasAddConnections) {
            checkNoDupKey('connections', 'addConnections');
            if (info.fm.connections !== undefined && info.fm.connections !== null && !isPlainObject(info.fm.connections)) {
              const shape = Array.isArray(info.fm.connections) ? 'sequence' : typeof info.fm.connections;
              addErr(i, assertionPath, 'addConnections', 'unsupported_connections_shape', `op #${i + 1}: ${assertionPath} uses unsupported ${shape}-shaped frontmatter "connections"; expected map shape`);
            } else if (isPlainObject(info.fm.connections)) {
              const fmLines = info.parts.yaml ? info.parts.yaml.split(info.parts.eol) : [];
              const connEntry = topEntries.find((e) => e.key === 'connections');
              if (connEntry && !splitTrailingComment(connEntry.valueRaw).value.startsWith('{') && connEntry.end > connEntry.start + 1) {
                const childIndent = detectChildIndent(fmLines, connEntry.start, connEntry.end);
                const subEntries = scanEntries(fmLines, childIndent, connEntry.start + 1, connEntry.end);
                const seenSub = new Set();
                for (const se of subEntries) {
                  if (seenSub.has(se.key)) {
                    addErr(i, assertionPath, 'addConnections', 'duplicate_connection_key', `op #${i + 1}: ${assertionPath} declares duplicate connections.${se.key} key`);
                  }
                  seenSub.add(se.key);
                }
              }
            }
          }
        }
      }
    }

    // Validate status.
    let status = null;
    if (hasStatus) {
      if (typeof raw.status !== 'string' || !raw.status.trim()) {
        addErr(i, assertionPath || null, 'status', 'invalid_status', `op #${i + 1}: "status" must be a non-empty string`);
      } else if (!ALLOWED_STATUS_SET.has(raw.status)) {
        addErr(i, assertionPath || null, 'status', 'invalid_status', `op #${i + 1}: status "${raw.status}" is not allowed (allowed: ${ALLOWED_STATUSES.join(', ')})`);
      } else {
        status = raw.status;
        if (assertionPath) {
          const prev = batchStatusByAssertion.get(assertionPath);
          if (prev && prev !== status) {
            addErr(i, assertionPath, 'status', 'conflicting_status', `op #${i + 1}: conflicting status "${status}" for ${assertionPath} (earlier op set "${prev}")`);
          } else {
            batchStatusByAssertion.set(assertionPath, status);
          }
        }
      }
    }

    // Validate addConcepts and removeConcepts.
    const validateConceptList = (list, field, checkProductScope) => {
      const resolved = [];
      if (!Array.isArray(list)) {
        addErr(i, assertionPath || null, field, 'invalid_field_type', `op #${i + 1}: "${field}" must be an array of concept paths`);
        return resolved;
      }
      const seen = new Set();
      for (const item of list) {
        if (typeof item !== 'string' || !item.trim()) {
          addErr(i, assertionPath || null, field, 'invalid_concept', `op #${i + 1}: ${field} entries must be non-empty strings`);
          continue;
        }
        const conceptPath = normalizeNotePath(item, realRoot);
        if (!safeLocalPath(conceptPath)) {
          addErr(i, assertionPath || null, field, 'invalid_path', `op #${i + 1}: invalid concept path "${item}"`);
          continue;
        }
        if (!CONCEPT_PATH_RE.test(conceptPath)) {
          addErr(i, assertionPath || null, field, 'not_concept_path', `op #${i + 1}: "${conceptPath}" is not a Concept path under concepts/`);
          continue;
        }
        const info = inspectCached(conceptPath);
        if (!info.ok) {
          addErr(i, assertionPath || null, field, info.code, `op #${i + 1}: target concept ${info.message}`);
          continue;
        }
        if (info.declaredType && info.declaredType !== 'concept') {
          addErr(i, assertionPath || null, field, 'not_concept_type', `op #${i + 1}: ${conceptPath} has frontmatter type "${info.declaredType}", expected "concept"`);
          continue;
        }
        if (checkProductScope && assertionScope) {
          const targetScope = resolveRecordProductScope({ notePath: conceptPath, products: info.fm.products }, registeredProducts);
          if (!productScopesCompatible(assertionScope, targetScope)) {
            addErr(
              i,
              assertionPath,
              field,
              'product_scope_leak',
              `op #${i + 1}: product-scope leak: ${assertionPath} (${assertionScope.products.join(', ')}) cannot link ${conceptPath} (${targetScope.products.join(', ')})`,
            );
            continue;
          }
        }
        if (!seen.has(conceptPath)) {
          seen.add(conceptPath);
          resolved.push({ path: conceptPath, info });
        }
      }
      return resolved;
    };

    const addConcepts = hasAddConcepts ? validateConceptList(raw.addConcepts, 'addConcepts', true) : [];
    const removeConcepts = hasRemoveConcepts ? validateConceptList(raw.removeConcepts, 'removeConcepts', false) : [];

    // Check add vs remove conflicts within op and across batch.
    if (assertionPath) {
      const addedSet = batchAddedConceptsByAssertion.get(assertionPath) ?? new Set();
      const removedSet = batchRemovedConceptsByAssertion.get(assertionPath) ?? new Set();
      batchAddedConceptsByAssertion.set(assertionPath, addedSet);
      batchRemovedConceptsByAssertion.set(assertionPath, removedSet);
      const localAdd = new Set(addConcepts.map((c) => c.path));
      const localRem = new Set(removeConcepts.map((c) => c.path));
      for (const c of addConcepts) {
        if (localRem.has(c.path) || removedSet.has(c.path)) {
          addErr(i, assertionPath, 'addConcepts', 'conflicting_concept_ops', `op #${i + 1}: cannot both add and remove concept ${c.path} on ${assertionPath}`);
        }
      }
      for (const c of removeConcepts) {
        if (!localAdd.has(c.path) && addedSet.has(c.path)) {
          addErr(i, assertionPath, 'removeConcepts', 'conflicting_concept_ops', `op #${i + 1}: cannot both add and remove concept ${c.path} on ${assertionPath}`);
        }
      }
      for (const c of addConcepts) addedSet.add(c.path);
      for (const c of removeConcepts) removedSet.add(c.path);
    }

    // Validate addConnections.
    const addConnections = [];
    if (hasAddConnections) {
      if (!Array.isArray(raw.addConnections)) {
        addErr(i, assertionPath || null, 'addConnections', 'invalid_field_type', `op #${i + 1}: "addConnections" must be an array of {predicate, target}`);
      } else {
        const seenConn = new Set();
        for (const conn of raw.addConnections) {
          if (!isPlainObject(conn)) {
            addErr(i, assertionPath || null, 'addConnections', 'invalid_connection', `op #${i + 1}: each addConnections entry must be an object {predicate, target}`);
            continue;
          }
          for (const k of Object.keys(conn)) {
            if (!CONN_KEYS.has(k)) {
              addErr(i, assertionPath || null, 'addConnections', 'unknown_field', `op #${i + 1}: unknown connection field "${k}"`);
            }
          }
          const pred = typeof conn.predicate === 'string' ? conn.predicate.trim() : '';
          const targetRaw = typeof conn.target === 'string' ? conn.target.trim() : '';
          if (!pred || !ALLOWED_PREDICATE_SET.has(pred)) {
            addErr(
              i,
              assertionPath || null,
              'addConnections',
              'invalid_predicate',
              `op #${i + 1}: predicate ${JSON.stringify(conn.predicate ?? null)} is not allowed (allowed: ${ALLOWED_CONNECTION_PREDICATES.join(', ')})`,
            );
            continue;
          }
          if (!targetRaw) {
            addErr(i, assertionPath || null, 'addConnections', 'missing_target', `op #${i + 1}: connection "${pred}" target must be a non-empty string`);
            continue;
          }
          const targetPath = normalizeNotePath(targetRaw, realRoot);
          if (!safeLocalPath(targetPath)) {
            addErr(i, assertionPath || null, 'addConnections', 'invalid_path', `op #${i + 1}: invalid connection target path "${targetRaw}"`);
            continue;
          }
          const expectsSource = SOURCE_CONNECTION_PREDICATES.has(pred);
          if (expectsSource) {
            if (!SOURCE_PATH_RE.test(targetPath) || RAW_SOURCE_RE.test(targetPath)) {
              addErr(i, assertionPath || null, 'addConnections', 'not_source_path', `op #${i + 1}: "${pred}" target "${targetPath}" must be a Source note under sources/ (not sources/_raw/)`);
              continue;
            }
          } else if (!ASSERTION_PATH_RE.test(targetPath)) {
            addErr(i, assertionPath || null, 'addConnections', 'not_assertion_path', `op #${i + 1}: "${pred}" target "${targetPath}" must be an Assertion note under assertions/`);
            continue;
          }
          if (assertionPath && targetPath === assertionPath) {
            addErr(i, assertionPath, 'addConnections', 'self_connection', `op #${i + 1}: assertion cannot connect "${pred}" to itself (${assertionPath})`);
            continue;
          }
          const targetInfo = inspectCached(targetPath);
          if (!targetInfo.ok) {
            addErr(i, assertionPath || null, 'addConnections', targetInfo.code, `op #${i + 1}: connection target ${targetInfo.message}`);
            continue;
          }
          const expectedType = expectsSource ? 'source' : 'assertion';
          if (targetInfo.declaredType && targetInfo.declaredType !== expectedType) {
            addErr(i, assertionPath || null, 'addConnections', 'wrong_target_type', `op #${i + 1}: ${targetPath} has frontmatter type "${targetInfo.declaredType}", expected "${expectedType}"`);
            continue;
          }
          if (assertionFile && isPlainObject(assertionFile.fm.connections)) {
            const existingPredVal = assertionFile.fm.connections[pred];
            if (
              existingPredVal !== undefined &&
              existingPredVal !== null &&
              typeof existingPredVal !== 'string' &&
              !(Array.isArray(existingPredVal) && existingPredVal.every((v) => typeof v === 'string'))
            ) {
              addErr(i, assertionPath, 'addConnections', 'invalid_connection_value', `op #${i + 1}: ${assertionPath} has non-string/list value under connections.${pred}`);
              continue;
            }
          }
          if (assertionScope) {
            const targetScope = resolveRecordProductScope({ notePath: targetPath, products: targetInfo.fm.products }, registeredProducts);
            if (!productScopesCompatible(assertionScope, targetScope)) {
              addErr(
                i,
                assertionPath,
                'addConnections',
                'product_scope_leak',
                `op #${i + 1}: product-scope leak: ${assertionPath} (${assertionScope.products.join(', ')}) cannot connect "${pred}" to ${targetPath} (${targetScope.products.join(', ')})`,
              );
              continue;
            }
          }
          const dedupKey = `${pred}\0${targetPath}`;
          if (!seenConn.has(dedupKey)) {
            seenConn.add(dedupKey);
            addConnections.push({ predicate: pred, targetPath, targetInfo });
          }
        }
      }
    }

    validatedOps.push({
      index: i,
      assertionPath,
      assertionFile,
      addConcepts,
      removeConcepts,
      status,
      addConnections,
    });
  }

  const emptyTotals = {
    ops: ops.length,
    changedOps: 0,
    unchangedOps: 0,
    filesChanged: 0,
    filesWritten: 0,
    conceptsAdded: 0,
    conceptsRemoved: 0,
    statusesChanged: 0,
    connectionsAdded: 0,
  };

  if (errors.length) {
    return { ok: false, applied: false, errors, ops: [], files: [], totals: emptyTotals };
  }

  // Plan cumulative edits per assertion file (preserving exact untouched frontmatter and body bytes).
  const stateByFile = new Map();
  const getState = (assertionPath, fileInfo) => {
    let st = stateByFile.get(assertionPath);
    if (!st) {
      const lines = fileInfo.parts.empty ? [] : fileInfo.parts.yaml.split(fileInfo.parts.eol);
      const concepts = Array.isArray(fileInfo.fm.concepts) ? [...fileInfo.fm.concepts] : [];
      const connections = new Map();
      if (isPlainObject(fileInfo.fm.connections)) {
        for (const [k, v] of Object.entries(fileInfo.fm.connections)) {
          const list = Array.isArray(v) ? v.filter((x) => typeof x === 'string') : typeof v === 'string' ? [v] : [];
          connections.set(k, [...list]);
        }
      }
      st = {
        fileInfo,
        lines,
        quoteNew: preferDoubleQuotes(lines),
        status: typeof fileInfo.fm.status === 'string' ? fileInfo.fm.status : null,
        concepts,
        connections,
        changes: [],
      };
      stateByFile.set(assertionPath, st);
    }
    return st;
  };

  const opReports = [];
  const totals = { ...emptyTotals };

  for (const op of validatedOps) {
    const st = getState(op.assertionPath, op.assertionFile);
    const changes = [];

    // 1. Concepts: compute effective removals and additions against live file state.
    const effectiveRemovals = [];
    for (const c of op.removeConcepts) {
      if (st.concepts.some((existing) => entryMatchesTarget(existing, c.path, c.info))) {
        effectiveRemovals.push(c);
        st.concepts = st.concepts.filter((existing) => !entryMatchesTarget(existing, c.path, c.info));
        changes.push(`-concept ${conceptWikilink(c.path)}`);
        totals.conceptsRemoved++;
      }
    }
    const effectiveConceptAdds = [];
    for (const c of op.addConcepts) {
      if (!st.concepts.some((existing) => entryMatchesTarget(existing, c.path, c.info))) {
        const link = conceptWikilink(c.path);
        effectiveConceptAdds.push(link);
        st.concepts.push(link);
        changes.push(`+concept ${link}`);
        totals.conceptsAdded++;
      }
    }
    if (effectiveRemovals.length || effectiveConceptAdds.length) {
      editConceptsInLines(st.lines, { removals: effectiveRemovals, additions: effectiveConceptAdds });
    }

    // 2. Status: edit only when the target status differs.
    if (op.status !== null && st.status !== op.status) {
      const prev = st.status ?? '(unset)';
      editStatusInLines(st.lines, op.status, st.quoteNew);
      st.status = op.status;
      changes.push(`status ${prev} -> ${op.status}`);
      totals.statusesChanged++;
    }

    // 3. Connections: append only entries not already declared under that predicate.
    const additionsByPred = new Map();
    for (const conn of op.addConnections) {
      const existing = st.connections.get(conn.predicate) ?? [];
      if (!existing.some((rawRef) => entryMatchesTarget(rawRef, conn.targetPath, conn.targetInfo))) {
        const refVal = connectionRefValue(conn.targetPath, conn.targetInfo);
        existing.push(refVal);
        st.connections.set(conn.predicate, existing);
        const list = additionsByPred.get(conn.predicate) ?? [];
        list.push(refVal);
        additionsByPred.set(conn.predicate, list);
        changes.push(`+connection ${conn.predicate} ${refVal}`);
        totals.connectionsAdded++;
      }
    }
    if (additionsByPred.size) {
      const currentConnectionsObj = Object.fromEntries([...st.connections.entries()].map(([k, v]) => [k, v.slice(0, v.length - (additionsByPred.get(k)?.length ?? 0))]));
      editConnectionsInLines(st.lines, currentConnectionsObj, additionsByPred);
    }

    st.changes.push(...changes);
    const changed = changes.length > 0;
    if (changed) totals.changedOps++;
    else totals.unchangedOps++;
    opReports.push({ index: op.index, assertion: op.assertionPath, changed, changes });
  }

  // Build final text per file and round-trip verify edited frontmatter before writing anything.
  const plannedWrites = [];
  const fileReports = [];
  for (const [assertionPath, st] of stateByFile) {
    const nextText = reconstructFrontmatter(st.fileInfo.parts, st.lines);
    const changed = nextText !== st.fileInfo.raw;
    if (changed) {
      const reparsed = splitFrontmatter(nextText);
      try {
        if (!reparsed) throw new Error('lost frontmatter fences');
        parseModelYaml(reparsed.yaml, { preserveUnsafeIntegersAsText: true });
      } catch (err) {
        addErr(null, assertionPath, 'frontmatter', 'roundtrip_parse_failed', `${assertionPath}: planned frontmatter failed YAML verification (${err.message}); nothing was written`);
        continue;
      }
      plannedWrites.push({ assertionPath, abs: st.fileInfo.abs, nextText });
    }
    fileReports.push({ assertion: assertionPath, changed, changes: st.changes });
  }

  if (errors.length) {
    return { ok: false, applied: false, errors, ops: [], files: [], totals: emptyTotals };
  }

  totals.filesChanged = plannedWrites.length;
  if (apply) {
    for (const w of plannedWrites) {
      writeAtomic(w.abs, w.nextText);
      totals.filesWritten++;
    }
  }

  return {
    ok: true,
    applied: Boolean(apply),
    errors: [],
    ops: opReports,
    files: fileReports,
    totals,
  };
}

// ---------------------------------------------------------------- formatting + CLI

const plural = (n, singular, pluralForm = `${singular}s`) => `${n} ${n === 1 ? singular : pluralForm}`;

export function formatSummary(result, { triage = null } = {}) {
  const lines = [];
  if (!result.ok) {
    for (const err of result.errors) lines.push(`ERROR [${err.code}] ${err.message}`);
    lines.push(`Validation failed: ${plural(result.errors.length, 'problem')}; nothing was written.`);
    return `${lines.join('\n')}\n`;
  }
  const tag = result.applied ? 'applied' : 'dry-run';
  for (const op of result.ops) {
    const detail = op.changed ? op.changes.join(', ') : 'no-op';
    lines.push(`[${tag}] #${op.index + 1} ${op.assertion}: ${detail}`);
  }
  if (triage?.reviewFlagged) {
    const verb = triage.reviewFlagged === 1 ? 'targets' : 'target';
    lines.push(`Note: ${plural(triage.reviewFlagged, 'concept link')} ${verb} tiny Concepts (<= 3 members) flagged for review in triage output.`);
  }
  const t = result.totals;
  const fileVerb = result.applied
    ? `${plural(t.filesChanged, 'file')} changed (${t.filesWritten} written)`
    : `${plural(t.filesChanged, 'file')} would change (0 written)`;
  const hint = !result.applied && t.filesChanged > 0 ? ' Re-run with --apply to write.' : '';
  lines.push(
    `Totals (${tag}): ${plural(t.ops, 'op')} (${t.changedOps} changed, ${t.unchangedOps} no-op), ${fileVerb}; ` +
      `+${plural(t.conceptsAdded, 'concept')}, -${plural(t.conceptsRemoved, 'concept')}, ${plural(t.statusesChanged, 'status', 'statuses')}, +${plural(t.connectionsAdded, 'connection')}.${hint}`,
  );
  return `${lines.join('\n')}\n`;
}

function main() {
  const { positionals, values } = parseArgs({
    allowPositionals: true,
    options: {
      input: { type: 'string' },
      'from-triage': { type: 'string' },
      'min-score': { type: 'string' },
      apply: { type: 'boolean' },
      json: { type: 'boolean' },
    },
  });
  const command = positionals[0];
  if (command !== 'apply') throw new Error(USAGE);
  const inputPath = values.input?.trim() ?? '';
  const triagePath = values['from-triage']?.trim() ?? '';
  if (Boolean(inputPath) === Boolean(triagePath)) {
    throw new Error(`pass exactly one of --input or --from-triage\n${USAGE}`);
  }
  if (values['min-score'] !== undefined && !triagePath) {
    throw new Error('--min-score is only valid with --from-triage');
  }

  const root = process.cwd();
  let ops;
  let triageMeta = null;
  if (inputPath) {
    const rawText = readFileSync(resolve(root, inputPath), 'utf8');
    ops = parseOpsText(rawText, inputPath);
  } else {
    const rawReport = JSON.parse(readFileSync(resolve(root, triagePath), 'utf8'));
    const converted = opsFromTriageReport(rawReport, { minScore: values['min-score'] });
    ops = converted.ops;
    triageMeta = { skipped: converted.skipped, reviewFlagged: converted.reviewFlagged, minScore: converted.minScore };
  }

  const result = applyAssertions(root, ops, { apply: Boolean(values.apply) });
  if (triageMeta) result.triage = triageMeta;

  if (values.json) {
    process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
  } else {
    const text = formatSummary(result, { triage: triageMeta });
    (result.ok ? process.stdout : process.stderr).write(text);
  }
  if (!result.ok) process.exitCode = 1;
}

const isMain = (() => {
  if (!process.argv[1]) return false;
  try {
    return import.meta.url === pathToFileURL(realpathSync(resolve(process.argv[1]))).href;
  } catch {
    return import.meta.url === pathToFileURL(resolve(process.argv[1])).href;
  }
})();
if (isMain) {
  try {
    main();
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exitCode = 1;
  }
}
