#!/usr/bin/env node
/**
 * Validated, idempotent, atomic batch mutator for Markdown `Assertion` notes in the kb starter.
 *
 *   assertions.mjs apply --input <file.jsonl|file.json> [--apply] [--json]
 *   assertions.mjs apply --from-triage <unfiled-report.json> [--min-score <0..1>] [--apply] [--json]
 *
 * Prints what it would change. --apply writes it. Each operation is a JSON object:
 *   { "assertion": PATH, "addConcepts": [PATH], "removeConcepts": [PATH], "status": STATUS,
 *     "addConnections": [{ "predicate": PREDICATE, "target": PATH }] }
 * `kb-graph.mjs schema` lists the statuses and connection predicates.
 */
import { randomBytes } from 'node:crypto';
import { chmodSync, existsSync, lstatSync, readdirSync, readFileSync, realpathSync, renameSync, unlinkSync, writeFileSync } from 'node:fs';
import { isAbsolute, join, posix, relative, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { isDeepStrictEqual, parseArgs } from 'node:util';
import { safeLocalPath } from './lib/locators-core.mjs';
import { askedForHelp } from './lib/help.mjs';
import { findFlowMappingColon, findUnquotedColon, parseModelYaml, splitFlowItems, stripInlineComment } from './lib/model-yaml.mjs';
import { resolveRecordProductScope } from './lib/modeling-core.mjs';
import { assertWritableBySourceOwnership } from './lib/source-ownership.mjs';

export const ALLOWED_STATUSES = Object.freeze([
  'active', 'open', 'draft', 'resolved', 'closed', 'mitigated', 'answered',
  'accepted', 'retired', 'done', 'withdrawn', 'retracted', 'superseded', 'archived',
]);
export const ALLOWED_CONNECTION_PREDICATES = Object.freeze([
  'supports', 'refines', 'depends-on', 'contradicts', 'supersedes', 'resolves',
  'duplicate', 'relates-to', 'corroborated-by', 'supported-by', 'superseded-by', 'resolved-by',
]);
export const SOURCE_CONNECTION_PREDICATES = Object.freeze(new Set(['corroborated-by']));

const STATUS_SET = new Set(ALLOWED_STATUSES);
const PREDICATE_SET = new Set(ALLOWED_CONNECTION_PREDICATES);
const OP_KEYS = new Set(['assertion', 'addConcepts', 'removeConcepts', 'status', 'addConnections']);
const CONN_KEYS = new Set(['predicate', 'target']);
const RAW_SOURCE_RE = /(?:^|\/)sources\/_raw\//;
export const TARGET_KIND = {
  assertion: { re: /^(?:products\/[A-Za-z0-9_-]+\/)?assertions\/.+\.md$/, badPath: 'not_assertion_path', badType: 'not_assertion_type' },
  concept: { re: /^(?:products\/[A-Za-z0-9_-]+\/)?concepts\/.+\.md$/, badPath: 'not_concept_path', badType: 'not_concept_type' },
  source: { re: /^(?:products\/[A-Za-z0-9_-]+\/)?sources\/.+\.md$/, badPath: 'not_source_path', badType: 'wrong_target_type', allow: (p) => !RAW_SOURCE_RE.test(p) },
};
const SKIP_DIRS = new Set(['.git', '.rhizome', 'node_modules']);
const USAGE = 'usage: assertions.mjs apply (--input <file.jsonl|json> | --from-triage <report.json> [--min-score <0..1>]) [--apply] [--json]';

const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
const isYamlNull = (v) => v === '' || v === 'null' || v === 'Null' || v === 'NULL' || v === '~';
const stripMd = (p) => p.replace(/\.md$/i, '');
export const conceptLink = (p) => `[[${stripMd(p)}]]`;
const isBlockScalar = (raw) => /^[|>][+-]?\d*[+-]?$/.test(stripInlineComment(raw).trim());
export const scopesMatch = (a, b) => a.kind !== 'product' || b.kind !== 'product' || a.products.some((p) => b.products.includes(p));
const parseYaml = (y) => (y.trim() ? parseModelYaml(y, { preserveUnsafeIntegersAsText: true }) : {});
const emptyTotals = (ops = 0) => ({
  ops, changedOps: 0, unchangedOps: 0, filesChanged: 0, filesWritten: 0,
  conceptsAdded: 0, conceptsRemoved: 0, statusesChanged: 0, connectionsAdded: 0,
});

// ---------------------------------------------------------------- input parsing

export function parseOpsText(text, sourceLabel = 'input') {
  const clean = String(text ?? '').replace(/^\uFEFF/, '');
  const trimmed = clean.trim();
  if (!trimmed) return [];
  if (trimmed.startsWith('[') || trimmed.startsWith('{')) {
    let parsed;
    try { parsed = JSON.parse(trimmed); } catch (err) {
      if (trimmed.startsWith('[')) throw new Error(`${sourceLabel}: invalid JSON array (${err.message})`);
    }
    if (parsed !== undefined) {
      if (Array.isArray(parsed)) return parsed;
      if (!isObj(parsed)) throw new Error(`${sourceLabel}: expected JSON object(s)`);
      if ((parsed.command === 'unfiled' || parsed.command === 'hygiene') && parsed.assertion === undefined) {
        throw new Error(`${sourceLabel}: triage report (${parsed.command}) requires --from-triage`);
      }
      return [parsed];
    }
  }
  return clean.split(/\r?\n/).flatMap((rawLine, idx) => {
    const line = rawLine.trim();
    if (!line) return [];
    try { return [JSON.parse(line)]; } catch (err) { throw new Error(`${sourceLabel} line ${idx + 1}: invalid JSON (${err.message})`); }
  });
}

export function parseMinScore(raw, fallback = 0.8) {
  if (raw === undefined || raw === null) return fallback;
  const s = String(raw).trim();
  const n = s ? Number(s) : NaN;
  if (!Number.isFinite(n) || n < 0 || n > 1) throw new RangeError(`--min-score must be in [0, 1] (got ${JSON.stringify(raw)})`);
  return n;
}

export function opsFromTriageReport(report, { minScore = 0.8 } = {}) {
  const threshold = parseMinScore(minScore, 0.8);
  if (!isObj(report)) throw new Error('triage report must be a JSON object');
  if (report.command === 'hygiene') throw new Error('triage hygiene reports cannot be applied directly; use --input');
  if (report.command !== 'unfiled') throw new Error(`unsupported triage command ${JSON.stringify(report.command ?? null)}`);
  if (report.unscreened !== false) throw new Error('triage report must have unscreened: false; use --input');
  if (!Array.isArray(report.stageA?.proposals)) throw new Error('triage unfiled report is missing stageA.proposals');

  const ops = [];
  let skipped = 0;
  let reviewFlagged = 0;
  for (const [idx, p] of report.stageA.proposals.entries()) {
    if (!isObj(p)) throw new Error(`proposal #${idx + 1} must be an object`);
    if (p.also !== undefined && !Array.isArray(p.also)) throw new Error(`proposal #${idx + 1}: "also" must be an array`);
    const candidates = [p.primary, ...(p.also ?? [])];
    for (const c of candidates) {
      if (!isObj(c) || typeof c.concept !== 'string' || !c.concept.trim()) throw new Error(`proposal #${idx + 1}: missing concept`);
      if (typeof c.jev !== 'number' || !Number.isFinite(c.jev) || c.jev < 0 || c.jev > 1) {
        throw new RangeError(`proposal #${idx + 1}: jev score must be in [0, 1] (got ${JSON.stringify(c.jev)})`);
      }
    }
    const selected = candidates.filter((c) => c.jev >= threshold);
    if (!selected.length) { skipped++; continue; }
    for (const c of selected) if (c.review) reviewFlagged++;
    ops.push({ assertion: p.assertion, addConcepts: selected.map((c) => c.concept) });
  }
  return { ops, skipped, reviewFlagged, minScore: threshold };
}

// ---------------------------------------------------------------- paths, files, and link resolution

export function canonicalizeNotePath(raw, realRoot) {
  const s0 = String(raw ?? '').trim();
  const wasWiki = s0.startsWith('[[') && s0.endsWith(']]');
  let s = (wasWiki ? s0.slice(2, -2) : s0).split('|')[0].split('#')[0].trim().replace(/\\/g, '/');
  if (!s || !safeLocalPath(s)) return null;
  s = posix.normalize(s).replace(/\/+$/, '');
  if (!s || s === '.' || !safeLocalPath(s)) return null;
  if (!s.endsWith('.md')) {
    const tail = s.split('/').pop() ?? '';
    if (wasWiki || !/\.[A-Za-z0-9]+$/.test(tail) || (realRoot && existsSync(join(realRoot, `${s}.md`)))) s = `${s}.md`;
  }
  return s;
}

function splitFrontmatter(raw) {
  const bom = raw.startsWith('\uFEFF') ? '\uFEFF' : '';
  const text = bom ? raw.slice(1) : raw;
  const empty = /^---(\r?\n)---(\r?\n|$)/.exec(text);
  const m = empty ?? /^---(\r?\n)([\s\S]*?)(\r?\n)---(\r?\n|$)/.exec(text);
  if (!m) return null;
  return {
    bom, eol: m[1], open: `---${m[1]}`, yaml: empty ? '' : m[2],
    close: empty ? `---${m[2]}` : `${m[3]}---${m[4]}`, body: text.slice(m[0].length), empty: Boolean(empty),
    mixedEol: /\r(?!\n)/.test(m[0]) || (m[0].includes('\r\n') && m[0].replace(/\r\n/g, '').includes('\n')),
  };
}

export function readVaultFile(realRoot, relPath) {
  if (!safeLocalPath(relPath)) return { ok: false, code: 'invalid_path', message: `invalid path "${relPath}"` };
  let cur = realRoot;
  let st = null;
  for (const seg of relPath.split('/')) {
    cur = join(cur, seg);
    try { st = lstatSync(cur); } catch (err) {
      return err?.code === 'ENOENT'
        ? { ok: false, code: 'not_found', message: `file does not exist: ${relPath}` }
        : { ok: false, code: 'read_error', message: `cannot inspect ${relPath}: ${err.message}` };
    }
    if (st.isSymbolicLink()) return { ok: false, code: 'symlink_refused', message: `symlinks are not allowed: ${relPath}` };
  }
  if (!st?.isFile()) return { ok: false, code: 'not_a_file', message: `not a regular file: ${relPath}` };
  const abs = realpathSync.native(cur);
  const relCheck = relative(realRoot, abs);
  if (!relCheck || relCheck === '..' || relCheck.startsWith(`..${sep}`) || isAbsolute(relCheck)) {
    return { ok: false, code: 'path_escape', message: `path escapes vault root: ${relPath}` };
  }
  try { return { ok: true, abs, rel: relCheck.split(sep).join('/'), mode: st.mode & 0o777, bytes: readFileSync(abs) }; }
  catch (err) { return { ok: false, code: 'read_error', message: `cannot read ${relPath}: ${err.message}` }; }
}

export function inspectVaultFile(realRoot, relPath) {
  const file = readVaultFile(realRoot, relPath);
  if (!file.ok) return file;
  const raw = file.bytes.toString('utf8');
  const parts = splitFrontmatter(raw);
  let fm = {};
  if (parts) {
    if (parts.yaml.trimStart().startsWith('{')) return { ok: false, code: 'unsupported_frontmatter', message: `${file.rel}: flow-mapping frontmatter unsupported` };
    try { fm = parseYaml(parts.yaml); } catch (err) { return { ok: false, code: 'invalid_frontmatter', message: `${file.rel}: invalid YAML (${err.message})` }; }
  }
  return {
    ...file, raw, parts, fm,
    kbId: typeof fm.id === 'string' && fm.id.trim() ? fm.id.trim() : null,
    declaredType: fm.type != null && String(fm.type).trim() !== '' ? String(fm.type).trim().toLowerCase() : null,
  };
}

export function readRegisteredProducts(realRoot) {
  const set = new Set();
  try {
    const parts = splitFrontmatter(readFileSync(join(realRoot, '.kb', 'config', 'vault.md'), 'utf8'));
    for (const p of (parts ? parseYaml(parts.yaml).products : null) ?? []) if (typeof p === 'string' && p.trim()) set.add(p.trim());
  } catch { /* optional */ }
  try {
    for (const e of readdirSync(join(realRoot, 'products'), { withFileTypes: true })) if (e.isDirectory() && !e.isSymbolicLink()) set.add(e.name);
  } catch { /* optional */ }
  return [...set].sort();
}

export function buildVaultNoteIndex(realRoot) {
  const byPath = new Map();
  const byStem = new Map();
  const byAlias = new Map();
  const push = (map, k, v) => { const list = map.get(k); if (list) list.push(v); else map.set(k, [v]); };
  const walk = (dir, prefix) => {
    let entries;
    try { entries = readdirSync(dir, { withFileTypes: true }); } catch { return; }
    for (const e of entries) {
      if (e.isSymbolicLink()) continue;
      const rel = prefix ? `${prefix}/${e.name}` : e.name;
      if (e.isDirectory()) { if (!SKIP_DIRS.has(e.name) && !RAW_SOURCE_RE.test(`${rel}/`)) walk(join(dir, e.name), rel); }
      else if (e.isFile() && e.name.toLowerCase().endsWith('.md')) {
        push(byPath, stripMd(rel).toLowerCase(), rel);
        push(byStem, stripMd(posix.basename(rel)).toLowerCase(), rel);
        // Rhizome resolves a bare wikilink by frontmatter alias when no filename matches.
        try {
          const parts = splitFrontmatter(readFileSync(join(dir, e.name), 'utf8'));
          const aliases = parts ? parseYaml(parts.yaml).aliases : null;
          for (const alias of Array.isArray(aliases) ? aliases : typeof aliases === 'string' ? [aliases] : []) {
            if (typeof alias === 'string' && alias.trim()) push(byAlias, alias.trim().toLowerCase(), rel);
          }
        } catch { /* unreadable frontmatter carries no aliases */ }
      }
    }
  };
  walk(realRoot, '');
  for (const map of [byPath, byStem]) for (const list of map.values()) list.sort();
  for (const [k, list] of byAlias) byAlias.set(k, [...new Set(list)].sort());
  return { byPath, byStem, byAlias };
}

function bestMatch(map, key, needle, keyOf) {
  const list = map.get(key);
  if (!list?.length || list.length === 1) return list ?? [];
  const exact = list.filter((p) => keyOf(p) === needle);
  return exact.length ? exact : list;
}

const matchStem = (idx, raw) => {
  const stem = stripMd(raw);
  const hits = bestMatch(idx.byStem, stem.toLowerCase(), stem, (p) => stripMd(posix.basename(p)));
  // Aliases only when no filename matches.
  return hits.length ? hits : (idx.byAlias.get(stem.toLowerCase()) ?? []);
};

export function extractLinks(raw) {
  const s = String(raw ?? '').trim();
  const links = [];
  let fullMatch = false;
  for (const m of s.matchAll(/\[\[([^\r\n\]]+)\]\]|\[([^\r\n\]]*)\]\((\s*<[^\r\n<>]+>(?:[^\r\n()]|\([^\r\n()]*\))*|(?:[^\r\n()]|\([^\r\n()]*\))+)\)/g)) {
    let link = null;
    if (m[1] !== undefined) {
      const target = m[1].split('|')[0].split('#')[0].trim().replace(/\\/g, '/');
      if (target) link = { kind: 'wikilink', target };
    } else {
      const d = m[3].trim();
      const d0 = d.startsWith('<') ? (d.indexOf('>') === -1 ? '' : d.slice(1, d.indexOf('>'))) : d.split(/\s+/)[0];
      if (d0 && !/^[a-z][a-z\d+.-]*:/i.test(d0)) {
        let target = d0.split('#')[0].trim();
        try { target = decodeURIComponent(target); } catch { /* keep raw */ }
        if (target) link = { kind: 'mdlink', target: target.replace(/\\/g, '/') };
      }
    }
    if (link) { links.push(link); if (m[0] === s) fullMatch = true; }
  }
  return { standalone: fullMatch && links.length === 1, links };
}

export function resolveLink(link, fromPath, idx) {
  const matchPath = (raw) => {
    const n = posix.normalize(raw).replace(/^\.\//, '');
    if (!n || n === '.' || n.startsWith('..') || !safeLocalPath(n)) return [];
    const hasMd = n.toLowerCase().endsWith('.md');
    const noExt = stripMd(n);
    return bestMatch(idx.byPath, noExt.toLowerCase(), hasMd ? n : noExt, (p) => (hasMd ? p : stripMd(p)));
  };
  const t = link.target;
  let hits;
  if (link.kind === 'mdlink') {
    hits = t.startsWith('/') ? matchPath(t.slice(1)) : matchPath(posix.join(posix.dirname(fromPath), t));
    if (!hits.length && !t.startsWith('/') && !t.startsWith('./') && !t.startsWith('../')) hits = matchPath(t);
    if (!hits.length && !t.includes('/')) hits = matchStem(idx, t);
  } else {
    const clean = t.replace(/^\/+/, '');
    hits = clean.startsWith('../') ? matchPath(posix.join(posix.dirname(fromPath), clean))
      : clean.includes('/') ? matchPath(clean) : matchStem(idx, clean);
  }
  return hits.length === 1 ? { status: 'resolved', path: hits[0], candidates: hits }
    : hits.length > 1 ? { status: 'ambiguous', path: null, candidates: hits }
    : { status: 'unresolved', path: null, candidates: [] };
}

export function resolveConceptEntry(raw, fromPath, idx) {
  const { standalone, links } = extractLinks(raw);
  if (!links.length) return { status: 'not_a_link', path: null, candidates: [] };
  if (standalone) return resolveLink(links[0], fromPath, idx);
  return { status: 'ambiguous', path: null, candidates: [...new Set(links.flatMap((l) => resolveLink(l, fromPath, idx).candidates))].sort() };
}

function connectionMatchesTarget(raw, targetPath, targetInfo, fromPath, idx) {
  const s = String(raw ?? '').trim();
  if (!s) return false;
  const { standalone, links } = extractLinks(s);
  if (standalone) return (targetInfo?.kbId && links[0].target === targetInfo.kbId) || resolveLink(links[0], fromPath, idx).path === targetPath;
  const norm = s.replace(/\\/g, '/').replace(/^\.\//, '');
  if (norm === targetPath || norm === stripMd(targetPath) || (targetInfo?.kbId && norm === targetInfo.kbId)) return true;
  if (norm.includes('/')) return false;
  const hits = matchStem(idx, norm);
  return hits.length === 1 && hits[0] === targetPath;
}

// ---------------------------------------------------------------- minimal textual frontmatter patcher

function parseKey(raw) {
  const k = raw.trim();
  if (k.startsWith('"') && k.endsWith('"')) { try { return JSON.parse(k); } catch { return k; } }
  return k.startsWith("'") && k.endsWith("'") ? k.slice(1, -1).replace(/''/g, "'") : k;
}

export function splitComment(raw) {
  const without = stripInlineComment(raw);
  const tail = raw.slice(without.length);
  return { value: without.trim(), comment: tail.trimStart().startsWith('#') ? tail : '' };
}

export function scanSpans(lines, from, to, { targetIndent = 0, kind = 'map' } = {}) {
  let indent = kind === 'map' ? targetIndent : null;
  let indentStr;
  let blockParent = null;
  const spans = [];
  for (let i = from; i < to; i++) {
    const line = lines[i];
    const trimmed = line.trim();
    const ind = line.length - line.trimStart().length;
    if (blockParent !== null) { if (trimmed === '' || ind > blockParent) continue; blockParent = null; }
    if (!trimmed || trimmed.startsWith('#')) continue;
    const isSeq = trimmed === '-' || trimmed.startsWith('- ');
    if (kind === 'seq') {
      if (indent === null) { if (!isSeq) break; indent = ind; indentStr = line.slice(0, ind); }
      else if (ind < indent) break;
      if (ind === indent && isSeq) { spans.push({ start: i, end: to }); if (isBlockScalar(trimmed.slice(2))) blockParent = indent; }
      continue;
    }
    if (ind < indent) break;
    const colon = findUnquotedColon(trimmed);
    if (ind === indent && !isSeq && colon !== -1) {
      const rawKey = trimmed.slice(0, colon).trim();
      const valueRaw = trimmed.slice(colon + 1).trim();
      spans.push({ key: parseKey(rawKey), rawKey, valueRaw, start: i, end: to });
      if (isBlockScalar(valueRaw)) blockParent = indent;
    } else if (colon !== -1 && isBlockScalar(trimmed.slice(colon + 1))) blockParent = isSeq ? ind + 2 : ind;
    else if (isSeq && isBlockScalar(trimmed.slice(2))) blockParent = ind;
  }
  for (let i = 0; i < spans.length; i++) {
    let end = spans[i + 1]?.start ?? to;
    while (end > spans[i].start + 1) {
      const prev = lines[end - 1];
      const t = prev.trim();
      if (t === '' || (t.startsWith('#') && prev.length - prev.trimStart().length <= indent)) end--;
      else break;
    }
    spans[i].end = end;
  }
  return { indentStr, spans };
}

const childIndentOf = (lines, start, end) => {
  for (let i = start + 1; i < end; i++) if (lines[i].trim() && !lines[i].trim().startsWith('#')) return lines[i].length - lines[i].trimStart().length;
  return 2;
};

function findDuplicateKeys(lines, topKeys, checkConns) {
  const topSpans = scanSpans(lines, 0, lines.length).spans;
  const dupTop = topKeys.filter((k) => topSpans.filter((e) => e.key === k).length > 1);
  const dupConns = [];
  const conn = checkConns ? topSpans.find((e) => e.key === 'connections') : null;
  if (conn) {
    const seen = new Set();
    const record = (k) => { if (seen.has(k)) dupConns.push(k); seen.add(k); };
    const { value } = splitComment(conn.valueRaw);
    if (conn.end === conn.start + 1 && value.startsWith('{') && value.endsWith('}')) {
      const inner = value.slice(1, -1).trim();
      for (const item of inner ? splitFlowItems(inner) : []) {
        const colon = findFlowMappingColon(item);
        if (colon !== -1) record(parseKey(item.slice(0, colon)));
      }
    } else if (conn.end > conn.start + 1) {
      const ci = childIndentOf(lines, conn.start, conn.end);
      for (const se of scanSpans(lines, conn.start + 1, conn.end, { targetIndent: ci }).spans) record(se.key);
    }
  }
  return { dupTop, dupConns };
}

function patchFlowList(rawList, removedOrig, additions) {
  const inner = rawList.slice(1, -1).trim();
  const rawItems = inner ? splitFlowItems(inner) : [];
  const kept = removedOrig ? rawItems.filter((_, idx) => !removedOrig.has(idx)) : rawItems;
  return `[${[...kept, ...additions.map((a) => JSON.stringify(a))].join(', ')}]`;
}

function patchStatusLine(lines, newStatus, quoteNew) {
  const entry = scanSpans(lines, 0, lines.length).spans.find((e) => e.key === 'status');
  const def = quoteNew ? JSON.stringify(newStatus) : newStatus;
  if (!entry) { lines.push(`status: ${def}`); return; }
  if (entry.end === entry.start + 1) {
    const { value, comment } = splitComment(entry.valueRaw);
    const rendered = value.startsWith('"') && value.endsWith('"') ? JSON.stringify(newStatus)
      : value.startsWith("'") && value.endsWith("'") ? `'${newStatus}'`
      : isYamlNull(value) ? def : newStatus;
    lines[entry.start] = `${entry.rawKey}: ${rendered}${comment}`;
    return;
  }
  lines.splice(entry.start, entry.end - entry.start, `${entry.rawKey}: ${def}`);
}

function patchListEntry(lines, entry, { indentStr, defaultItemIndent, origVal, removedOrig, additions }) {
  const { value, comment } = splitComment(entry.valueRaw);
  if (entry.end === entry.start + 1 && value.startsWith('[') && value.endsWith(']')) {
    lines[entry.start] = `${indentStr}${entry.rawKey}: ${patchFlowList(value, removedOrig, additions)}${comment}`;
    return;
  }
  if (entry.end === entry.start + 1 && isYamlNull(value)) {
    if (additions.length) lines.splice(entry.start, 1, `${indentStr}${entry.rawKey}:${comment}`, ...additions.map((a) => `${defaultItemIndent}- ${JSON.stringify(a)}`));
    return;
  }
  if (isYamlNull(value)) {
    const { indentStr: pad = defaultItemIndent, spans: items } = scanSpans(lines, entry.start + 1, entry.end, { kind: 'seq' });
    const kept = [lines[entry.start], ...lines.slice(entry.start + 1, items[0]?.start ?? entry.end)];
    let lastKept = kept.length - 1;
    let remaining = 0;
    for (let k = 0; k < items.length; k++) {
      if (!removedOrig || !removedOrig.has(k)) { kept.push(...lines.slice(items[k].start, items[k].end)); remaining++; lastKept = kept.length - 1; }
      kept.push(...lines.slice(items[k].end, items[k + 1]?.start ?? entry.end));
    }
    if (!remaining && !additions.length) { lines.splice(entry.start, entry.end - entry.start, `${indentStr}${entry.rawKey}: []${comment}`); return; }
    kept.splice(lastKept + 1, 0, ...additions.map((a) => `${pad}- ${JSON.stringify(a)}`));
    lines.splice(entry.start, entry.end - entry.start, ...kept);
    return;
  }
  const all = [...(typeof origVal === 'string' && (!removedOrig || !removedOrig.has(0)) ? [origVal] : []), ...additions];
  const rep = all.length
    ? [`${indentStr}${entry.rawKey}:${comment}`, ...all.map((v) => `${defaultItemIndent}- ${JSON.stringify(v)}`)]
    : [`${indentStr}${entry.rawKey}: []${comment}`];
  lines.splice(entry.start, entry.end - entry.start, ...rep);
}

/** Adds to and removes from (by original index) one top-level frontmatter list. */
export function patchTopList(lines, key, origVal, removedOrig, additions) {
  const entry = scanSpans(lines, 0, lines.length).spans.find((e) => e.key === key);
  if (!entry) lines.push(`${key}:`, ...additions.map((a) => `  - ${JSON.stringify(a)}`));
  else patchListEntry(lines, entry, { indentStr: '', defaultItemIndent: '  ', origVal, removedOrig, additions });
}

const renderConnBlock = (predMap, indent = 2) =>
  [...predMap.entries()].flatMap(([p, refs]) => [`${' '.repeat(indent)}${p}:`, ...refs.map((r) => `${' '.repeat(indent + 2)}- ${JSON.stringify(r)}`)]);

function patchFlowConnections(entry, origConns, additionsByPred) {
  const { value, comment } = splitComment(entry.valueRaw);
  const inner = value.slice(1, -1).trim();
  const touched = new Set();
  const out = [];
  for (const item of inner ? splitFlowItems(inner) : []) {
    const colon = findFlowMappingColon(item);
    const key = colon === -1 ? null : parseKey(item.slice(0, colon));
    const refs = key === null ? null : additionsByPred.get(key);
    if (!refs) { out.push(item); continue; }
    touched.add(key);
    const rawKey = item.slice(0, colon).trim();
    const rawVal = item.slice(colon + 1).trim();
    if (rawVal.startsWith('[') && rawVal.endsWith(']')) out.push(`${rawKey}: ${patchFlowList(rawVal, null, refs)}`);
    else {
      const prev = !isYamlNull(rawVal) && isObj(origConns) && typeof origConns[key] === 'string' ? [origConns[key]] : [];
      out.push(`${rawKey}: [${[...prev, ...refs].map((r) => JSON.stringify(r)).join(', ')}]`);
    }
  }
  for (const [pred, refs] of additionsByPred) if (!touched.has(pred)) out.push(`${pred}: [${refs.map((r) => JSON.stringify(r)).join(', ')}]`);
  return `${entry.rawKey}: {${out.join(', ')}}${comment}`;
}

function patchConnectionsBlock(lines, origConns, additionsByPred) {
  const entry = scanSpans(lines, 0, lines.length).spans.find((e) => e.key === 'connections');
  if (!entry) { lines.push('connections:', ...renderConnBlock(additionsByPred, 2)); return; }
  const { value, comment } = splitComment(entry.valueRaw);
  if (entry.end === entry.start + 1 && value.startsWith('{') && value.endsWith('}')) {
    lines[entry.start] = patchFlowConnections(entry, origConns, additionsByPred);
    return;
  }
  if (entry.end === entry.start + 1 && isYamlNull(value)) {
    lines.splice(entry.start, 1, `${entry.rawKey}:${comment}`, ...renderConnBlock(additionsByPred, 2));
    return;
  }
  const ci = childIndentOf(lines, entry.start, entry.end);
  const existing = new Map(scanSpans(lines, entry.start + 1, entry.end, { targetIndent: ci }).spans.map((ce) => [ce.key, ce]));
  const inPlace = [...additionsByPred.entries()].filter(([p]) => existing.has(p)).sort(([a], [b]) => existing.get(b).start - existing.get(a).start);
  for (const [pred, refs] of inPlace) {
    patchListEntry(lines, existing.get(pred), {
      indentStr: ' '.repeat(ci), defaultItemIndent: ' '.repeat(ci + 2),
      origVal: isObj(origConns) ? origConns[pred] : undefined, removedOrig: null, additions: refs,
    });
  }
  const newPreds = new Map([...additionsByPred.entries()].filter(([p]) => !existing.has(p)));
  if (newPreds.size) {
    const refreshed = scanSpans(lines, 0, lines.length).spans.find((e) => e.key === 'connections');
    lines.splice(refreshed.end, 0, ...renderConnBlock(newPreds, ci));
  }
}

function patchAndVerifyFile(file, original, desired) {
  const conceptsChanged = desired.removedOrig.size > 0 || desired.addedConcepts.length > 0;
  const statusChanged = desired.status !== original.status;
  if (!conceptsChanged && !statusChanged && !desired.addedConns.size) return { ok: true, changed: false, nextText: file.raw };

  const lines = file.parts.empty ? [] : file.parts.yaml.split(file.parts.eol);
  const addedLinks = desired.addedConcepts.map((a) => a.link);
  if (conceptsChanged) patchTopList(lines, 'concepts', file.fm.concepts, desired.removedOrig, addedLinks);
  if (statusChanged) patchStatusLine(lines, desired.status, lines.some((l) => /^(?:id|type|headline|kind|status|confidence):\s*"/.test(l)));
  if (desired.addedConns.size) patchConnectionsBlock(lines, file.fm.connections, desired.addedConns);

  const expectedFm = structuredClone(file.fm);
  if (conceptsChanged) expectedFm.concepts = [...original.concepts.filter((_, k) => !desired.removedOrig.has(k)), ...addedLinks];
  if (statusChanged) expectedFm.status = desired.status;
  if (desired.addedConns.size) {
    const nextConns = isObj(expectedFm.connections) ? expectedFm.connections : {};
    for (const [pred, added] of desired.addedConns) nextConns[pred] = [...(original.connections.get(pred) ?? []), ...added];
    expectedFm.connections = nextConns;
  }
  return assembleAndVerify(file, lines, expectedFm, ['status', 'concepts', 'connections'], desired.addedConns.size > 0);
}

/** The note with its frontmatter lines replaced, refused unless it parses back to exactly
 * `expectedFm` with the body and fences untouched and no duplicate among `topKeys`. */
export function assembleAndVerify(file, lines, expectedFm, topKeys, checkConns = false) {
  const yaml = lines.join(file.parts.eol);
  const nextText = `${file.parts.bom}${file.parts.open}${yaml}${file.parts.empty && yaml ? file.parts.eol : ''}${file.parts.close}${file.parts.body}`;
  const reparsed = splitFrontmatter(nextText);
  if (!reparsed || reparsed.mixedEol || reparsed.body !== file.parts.body) {
    return { ok: false, code: 'roundtrip_verification_failed', message: `${file.rel}: patch altered fences or body` };
  }
  let actualFm;
  try { actualFm = parseYaml(reparsed.yaml); } catch (err) {
    return { ok: false, code: 'roundtrip_parse_failed', message: `${file.rel}: patched YAML failed parse (${err.message})` };
  }
  const rLines = reparsed.empty ? [] : reparsed.yaml.split(reparsed.eol);
  const { dupTop, dupConns } = findDuplicateKeys(rLines, topKeys, checkConns);
  if (dupTop.length || dupConns.length || !isDeepStrictEqual(actualFm, expectedFm)) {
    return { ok: false, code: 'roundtrip_verification_failed', message: `${file.rel}: patched frontmatter mismatch` };
  }
  return { ok: true, changed: nextText !== file.raw, nextText };
}

// ---------------------------------------------------------------- validation, planning, and atomic publish

function validateOps(ops, { realRoot, registeredProducts, inspectCached, addErr }) {
  const resolveTarget = (opIdx, rawPath, kind, field, assertionPath, scope) => {
    const spec = TARGET_KIND[kind];
    const norm = canonicalizeNotePath(rawPath, realRoot);
    if (!norm) { addErr(opIdx, assertionPath ?? rawPath, field, 'invalid_path', `invalid path "${rawPath}"`); return null; }
    if (!spec.re.test(norm) || (spec.allow && !spec.allow(norm))) {
      addErr(opIdx, assertionPath ?? norm, field, spec.badPath, `"${norm}" is not a valid ${kind} path`);
      return null;
    }
    const info = inspectCached(norm);
    if (!info.ok) { addErr(opIdx, assertionPath ?? norm, field, info.code, info.message); return null; }
    if (info.declaredType && info.declaredType !== kind) {
      const code = field === 'addConnections' ? 'wrong_target_type' : spec.badType;
      addErr(opIdx, assertionPath ?? info.rel, field, code, `${info.rel} has type "${info.declaredType}", expected "${kind}"`);
      return null;
    }
    if (scope) {
      const targetScope = resolveRecordProductScope({ notePath: info.rel, products: info.fm.products }, registeredProducts);
      if (!scopesMatch(scope, targetScope)) {
        addErr(opIdx, assertionPath, field, 'product_scope_leak', `product-scope leak: ${assertionPath} -> ${info.rel}`);
        return null;
      }
    }
    return { path: info.rel, info };
  };

  const groups = new Map();
  for (let i = 0; i < ops.length; i++) {
    const raw = ops[i];
    if (!isObj(raw)) { addErr(i, null, 'op', 'invalid_op', 'must be a JSON object'); continue; }
    const assertionRaw = typeof raw.assertion === 'string' ? raw.assertion.trim() : '';
    let assertionPath = assertionRaw ? canonicalizeNotePath(assertionRaw, realRoot) : null;
    const err = (field, code, msg) => addErr(i, assertionPath, field, code, msg);
    for (const k of Object.keys(raw)) if (!OP_KEYS.has(k)) err(k, 'unknown_field', `unknown field "${k}"`);
    if (!assertionRaw) addErr(i, null, 'assertion', 'missing_assertion', '"assertion" must be a non-empty string');
    const touched = { addC: raw.addConcepts !== undefined, remC: raw.removeConcepts !== undefined, status: raw.status !== undefined, addConn: raw.addConnections !== undefined };
    if (!touched.addC && !touched.remC && !touched.status && !touched.addConn) err('op', 'empty_op', 'must specify at least one mutation field');

    let assertionFile = null;
    let assertionScope = null;
    if (assertionRaw) {
      const resolved = resolveTarget(i, assertionRaw, 'assertion', 'assertion', null, null);
      if (resolved) {
        assertionPath = resolved.path;
        if (!resolved.info.parts) err('assertion', 'missing_frontmatter', `${assertionPath} has no YAML frontmatter`);
        else if (resolved.info.parts.mixedEol) err('assertion', 'mixed_line_endings', `${assertionPath} frontmatter has mixed line endings`);
        else {
          assertionFile = resolved.info;
          assertionScope = resolveRecordProductScope({ notePath: assertionPath, products: assertionFile.fm.products }, registeredProducts);
        }
      }
    }

    let status = null;
    if (touched.status) {
      if (typeof raw.status !== 'string' || !STATUS_SET.has(raw.status)) err('status', 'invalid_status', `status ${JSON.stringify(raw.status)} is not allowed`);
      else status = raw.status;
    }

    const parseConcepts = (list, field, scope) => {
      if (!Array.isArray(list)) { err(field, 'invalid_field_type', `"${field}" must be an array`); return []; }
      const out = [];
      const seen = new Set();
      for (const item of list) {
        if (typeof item !== 'string' || !item.trim()) { err(field, 'invalid_concept', `${field} entries must be non-empty strings`); continue; }
        const t = resolveTarget(i, item, 'concept', field, assertionPath, scope);
        if (t && !seen.has(t.path)) { seen.add(t.path); out.push(t); }
      }
      return out;
    };
    const addConcepts = touched.addC ? parseConcepts(raw.addConcepts, 'addConcepts', assertionScope) : [];
    const removeConcepts = touched.remC ? parseConcepts(raw.removeConcepts, 'removeConcepts', null) : [];

    const addConnections = [];
    if (touched.addConn) {
      if (!Array.isArray(raw.addConnections)) err('addConnections', 'invalid_field_type', '"addConnections" must be an array');
      else {
        const seen = new Set();
        for (const conn of raw.addConnections) {
          if (!isObj(conn)) { err('addConnections', 'invalid_connection', 'connection must be {predicate, target}'); continue; }
          for (const k of Object.keys(conn)) if (!CONN_KEYS.has(k)) err('addConnections', 'unknown_field', `unknown connection field "${k}"`);
          const pred = typeof conn.predicate === 'string' ? conn.predicate.trim() : '';
          const targetRaw = typeof conn.target === 'string' ? conn.target.trim() : '';
          if (!pred || !PREDICATE_SET.has(pred)) { err('addConnections', 'invalid_predicate', `predicate ${JSON.stringify(conn.predicate ?? null)} is not allowed`); continue; }
          if (!targetRaw) { err('addConnections', 'missing_target', `connection "${pred}" needs a target`); continue; }
          const t = resolveTarget(i, targetRaw, SOURCE_CONNECTION_PREDICATES.has(pred) ? 'source' : 'assertion', 'addConnections', assertionPath, assertionScope);
          if (!t) continue;
          if (assertionPath && t.path === assertionPath) { err('addConnections', 'self_connection', `cannot connect "${pred}" to itself`); continue; }
          const key = `${pred}\0${t.path}`;
          if (!seen.has(key)) { seen.add(key); addConnections.push({ predicate: pred, targetPath: t.path, targetInfo: t.info }); }
        }
      }
    }

    if (assertionPath) {
      let g = groups.get(assertionPath);
      if (!g) groups.set(assertionPath, (g = { assertionPath, file: assertionFile, ops: [] }));
      if (!g.file && assertionFile) g.file = assertionFile;
      g.ops.push({ index: i, touched, addConcepts, removeConcepts, status, addConnections });
    }
  }
  return groups;
}

function validateFileGroup(group, { realRoot, getVaultIndex, addErr }) {
  const { assertionPath, file, ops: fileOps } = group;
  if (file) {
    const firstIdx = fileOps[0].index;
    try { assertWritableBySourceOwnership(realRoot, assertionPath); }
    catch (err) { addErr(firstIdx, assertionPath, 'assertion', err.code ?? 'kb_source_owned', err.message); }
    const fmLines = file.parts.empty ? [] : file.parts.yaml.split(file.parts.eol);
    const statusOp = fileOps.find((o) => o.touched.status);
    const conceptOp = fileOps.find((o) => o.touched.addC || o.touched.remC);
    const connOp = fileOps.find((o) => o.touched.addConn);
    const checkKeys = [...(statusOp ? ['status'] : []), ...(conceptOp ? ['concepts'] : []), ...(connOp ? ['connections'] : [])];
    const { dupTop, dupConns } = findDuplicateKeys(fmLines, checkKeys, Boolean(connOp && isObj(file.fm.connections)));
    for (const k of dupTop) {
      const idx = k === 'status' ? statusOp.index : k === 'concepts' ? conceptOp.index : connOp.index;
      addErr(idx, assertionPath, k === 'connections' ? 'addConnections' : k, 'duplicate_frontmatter_key', `${assertionPath} has duplicate key "${k}"`);
    }
    if (conceptOp && file.fm.concepts != null && (!Array.isArray(file.fm.concepts) || !file.fm.concepts.every((v) => typeof v === 'string'))) {
      addErr(conceptOp.index, assertionPath, 'concepts', 'invalid_concepts_shape', `${assertionPath} has non-list "concepts"`);
    }
    if (connOp) {
      if (file.fm.connections != null && !isObj(file.fm.connections)) {
        addErr(connOp.index, assertionPath, 'addConnections', 'unsupported_connections_shape', `${assertionPath} has non-map "connections"`);
      } else if (isObj(file.fm.connections)) {
        for (const dup of dupConns) addErr(connOp.index, assertionPath, 'addConnections', 'duplicate_connection_key', `${assertionPath} has duplicate connections.${dup}`);
        for (const op of fileOps) for (const conn of op.addConnections) {
          const cur = file.fm.connections[conn.predicate];
          if (cur != null && typeof cur !== 'string' && !(Array.isArray(cur) && cur.every((v) => typeof v === 'string'))) {
            addErr(op.index, assertionPath, 'addConnections', 'invalid_connection_value', `${assertionPath} has non-string/list connections.${conn.predicate}`);
          }
        }
      }
    }
  }

  let seenStatus = null;
  const added = new Map();
  const removed = new Map();
  const needsConceptIdx = file && Array.isArray(file.fm.concepts) && fileOps.some((o) => o.touched.addC || o.touched.remC);
  group.origResolved = needsConceptIdx
    ? file.fm.concepts.map((raw) => resolveConceptEntry(raw, assertionPath, getVaultIndex()))
    : [];
  for (const op of fileOps) {
    if (op.status !== null) {
      if (seenStatus && seenStatus !== op.status) addErr(op.index, assertionPath, 'status', 'conflicting_status', `conflicting status "${op.status}" vs "${seenStatus}"`);
      else seenStatus = op.status;
    }
    for (const c of op.addConcepts) if (!added.has(c.path)) added.set(c.path, op.index);
    for (const c of op.removeConcepts) {
      if (!removed.has(c.path)) removed.set(c.path, op.index);
      group.origResolved.forEach((res, k) => {
        if (res.status === 'ambiguous' && res.candidates.includes(c.path)) {
          addErr(op.index, assertionPath, 'removeConcepts', 'ambiguous_concept_removal', `${assertionPath} has ambiguous concept link "${file.fm.concepts[k]}" (${res.candidates.join(', ')})`);
        }
      });
    }
  }
  for (const [cPath, addIdx] of added) {
    if (removed.has(cPath)) addErr(Math.max(addIdx, removed.get(cPath)), assertionPath, 'addConcepts', 'conflicting_concept_ops', `cannot both add and remove ${cPath}`);
  }
}

function reduceFileGroup({ assertionPath, file, ops: fileOps, origResolved }, getVaultIndex, totals, opReports) {
  const origConns = new Map(
    Object.entries(isObj(file.fm.connections) ? file.fm.connections : {})
      .flatMap(([k, v]) => (Array.isArray(v) && v.every((x) => typeof x === 'string') ? [[k, v]] : typeof v === 'string' ? [[k, [v]]] : [])),
  );
  const original = {
    status: typeof file.fm.status === 'string' ? file.fm.status : null,
    concepts: Array.isArray(file.fm.concepts) ? file.fm.concepts : [],
    connections: origConns,
  };
  const desired = { status: original.status, removedOrig: new Set(), addedConcepts: [], addedConns: new Map() };
  const hasConcept = (p) =>
    origResolved.some((r, k) => !desired.removedOrig.has(k) && r.status === 'resolved' && r.path === p) ||
    desired.addedConcepts.some((a) => a.path === p);

  for (const op of fileOps) {
    const opChanges = [];
    for (const c of op.removeConcepts) {
      const hits = origResolved.flatMap((r, k) => (!desired.removedOrig.has(k) && r.status === 'resolved' && r.path === c.path ? [k] : []));
      if (hits.length) { for (const k of hits) desired.removedOrig.add(k); opChanges.push(`-concept ${conceptLink(c.path)}`); }
    }
    for (const c of op.addConcepts) {
      if (!hasConcept(c.path)) { const link = conceptLink(c.path); desired.addedConcepts.push({ path: c.path, link }); opChanges.push(`+concept ${link}`); }
    }
    if (op.status !== null && desired.status !== op.status) {
      opChanges.push(`status ${desired.status ?? '(unset)'} -> ${op.status}`);
      desired.status = op.status;
    }
    for (const conn of op.addConnections) {
      const existing = [...(origConns.get(conn.predicate) ?? []), ...(desired.addedConns.get(conn.predicate) ?? [])];
      if (!existing.some((rawRef) => connectionMatchesTarget(rawRef, conn.targetPath, conn.targetInfo, assertionPath, getVaultIndex()))) {
        const refVal = conn.targetInfo.kbId ?? conn.targetPath;
        const list = desired.addedConns.get(conn.predicate) ?? [];
        list.push(refVal);
        desired.addedConns.set(conn.predicate, list);
        opChanges.push(`+connection ${conn.predicate} ${refVal}`);
      }
    }
    if (opChanges.length) totals.changedOps++; else totals.unchangedOps++;
    opReports[op.index] = { index: op.index, assertion: assertionPath, changed: opChanges.length > 0, changes: opChanges };
  }

  const removedPaths = [...new Set([...desired.removedOrig].map((k) => origResolved[k].path))];
  const addedConnChanges = [...desired.addedConns.entries()].flatMap(([pred, list]) => list.map((r) => `+connection ${pred} ${r}`));
  totals.conceptsRemoved += removedPaths.length;
  totals.conceptsAdded += desired.addedConcepts.length;
  if (desired.status !== original.status) totals.statusesChanged++;
  totals.connectionsAdded += addedConnChanges.length;

  const fileChanges = [
    ...removedPaths.map((p) => `-concept ${conceptLink(p)}`),
    ...desired.addedConcepts.map((c) => `+concept ${c.link}`),
    ...(desired.status !== original.status ? [`status ${original.status ?? '(unset)'} -> ${desired.status}`] : []),
    ...addedConnChanges,
  ];
  return { fileChanges, patched: patchAndVerifyFile(file, original, desired) };
}

export function planAssertions(root, rawOps) {
  const realRoot = realpathSync.native(resolve(root));
  const registeredProducts = readRegisteredProducts(realRoot);
  const ops = Array.isArray(rawOps) ? rawOps : [];
  const errors = [];
  const fail = () => ({ ok: false, realRoot, errors, ops: [], files: [], totals: emptyTotals(ops.length), writes: [] });
  const addErr = (index, assertion, field, code, msg) =>
    errors.push({ index, assertion: assertion ?? null, field, code, message: index != null ? `op #${index + 1}: ${msg}` : msg });

  const fileCache = new Map();
  const inspectCached = (rel) => {
    if (!fileCache.has(rel)) {
      const info = inspectVaultFile(realRoot, rel);
      fileCache.set(rel, info);
      if (info.ok && info.rel !== rel) fileCache.set(info.rel, info);
    }
    return fileCache.get(rel);
  };
  let vaultIndex = null;
  const getVaultIndex = () => (vaultIndex ??= buildVaultNoteIndex(realRoot));

  const groups = validateOps(ops, { realRoot, registeredProducts, inspectCached, addErr });
  for (const group of groups.values()) validateFileGroup(group, { realRoot, getVaultIndex, addErr });
  if (errors.length) return fail();

  const opReports = new Array(ops.length);
  const fileReports = [];
  const writes = [];
  const totals = emptyTotals(ops.length);

  for (const group of groups.values()) {
    const { fileChanges, patched } = reduceFileGroup(group, getVaultIndex, totals, opReports);
    if (!patched.ok) { addErr(null, group.assertionPath, 'frontmatter', patched.code, patched.message); continue; }
    if (patched.changed) writes.push({ assertionPath: group.assertionPath, expectedBytes: group.file.bytes, nextText: patched.nextText });
    fileReports.push({ assertion: group.assertionPath, changed: patched.changed, changes: fileChanges });
  }
  if (errors.length) return fail();
  totals.filesChanged = writes.length;
  return { ok: true, realRoot, errors: [], ops: opReports, files: fileReports, totals, writes };
}

function verifyLiveWriteTarget(realRoot, write) {
  const file = readVaultFile(realRoot, write.assertionPath);
  if (!file.ok) return file;
  try { assertWritableBySourceOwnership(realRoot, write.assertionPath); }
  catch (err) { return { ok: false, code: err.code ?? 'kb_source_owned', message: err.message }; }
  if (Buffer.compare(file.bytes, write.expectedBytes) !== 0) {
    return { ok: false, code: 'concurrent_modification', message: `${write.assertionPath}: file changed on disk since planning` };
  }
  return { ok: true, abs: file.abs, mode: file.mode };
}

export function writePlannedAssertions(plan) {
  const fail = (errs, filesWritten = 0) => ({
    ok: false, applied: filesWritten > 0, errors: errs,
    ops: filesWritten ? plan.ops : [], files: filesWritten ? plan.files : [],
    totals: { ...(plan?.totals ?? emptyTotals(0)), filesWritten },
  });
  if (!plan?.ok) return fail(plan?.errors ?? []);

  const verified = [];
  const preErrors = [];
  for (const w of plan.writes) {
    const check = verifyLiveWriteTarget(plan.realRoot, w);
    if (check.ok) verified.push({ w, abs: check.abs, mode: check.mode });
    else preErrors.push({ index: null, assertion: w.assertionPath, field: 'file', code: check.code, message: check.message });
  }
  if (preErrors.length) return fail(preErrors);

  let filesWritten = 0;
  for (const { w, abs, mode } of verified) {
    const tmp = `${abs}.${process.pid}.${randomBytes(4).toString('hex')}.tmp`;
    try {
      writeFileSync(tmp, w.nextText, { encoding: 'utf8', mode });
      chmodSync(tmp, mode);
      const beforeRename = verifyLiveWriteTarget(plan.realRoot, w);
      if (!beforeRename.ok) {
        try { unlinkSync(tmp); } catch { /* ignore */ }
        return fail([{ index: null, assertion: w.assertionPath, field: 'file', code: beforeRename.code, message: beforeRename.message }], filesWritten);
      }
      // The mode may have changed since preflight; publish with the mode seen last.
      chmodSync(tmp, beforeRename.mode);
      renameSync(tmp, beforeRename.abs);
      filesWritten++;
    } catch (err) { try { unlinkSync(tmp); } catch { /* ignore */ } throw err; }
  }
  return { ok: true, applied: true, errors: [], ops: plan.ops, files: plan.files, totals: { ...plan.totals, filesWritten } };
}

export function applyAssertions(root, rawOps, { apply = false } = {}) {
  const plan = planAssertions(root, rawOps);
  if (!plan.ok || !apply) return { ok: plan.ok, applied: false, errors: plan.errors, ops: plan.ops, files: plan.files, totals: plan.totals };
  return writePlannedAssertions(plan);
}

// ---------------------------------------------------------------- formatting + CLI

const plural = (n, singular, pluralForm = `${singular}s`) => `${n} ${n === 1 ? singular : pluralForm}`;

export function formatSummary(result, { triage = null } = {}) {
  const lines = [];
  if (!result.ok) {
    for (const err of result.errors) lines.push(`ERROR [${err.code}] ${err.message}`);
    const written = result.totals?.filesWritten ?? 0;
    lines.push(written > 0
      ? `Apply aborted after writing ${plural(written, 'file')}: ${plural(result.errors.length, 'problem')}.`
      : `Validation failed: ${plural(result.errors.length, 'problem')}; nothing was written.`);
    return `${lines.join('\n')}\n`;
  }
  const tag = result.applied ? 'applied' : 'dry-run';
  for (const op of result.ops) lines.push(`[${tag}] #${op.index + 1} ${op.assertion}: ${op.changed ? op.changes.join(', ') : 'no-op'}`);
  if (triage?.reviewFlagged) {
    lines.push(`Note: ${plural(triage.reviewFlagged, 'concept link')} ${triage.reviewFlagged === 1 ? 'targets' : 'target'} tiny Concepts (<= 3 members) flagged for review in triage output.`);
  }
  const t = result.totals;
  const fileVerb = result.applied ? `${plural(t.filesChanged, 'file')} changed (${t.filesWritten} written)` : `${plural(t.filesChanged, 'file')} would change (0 written)`;
  const hint = !result.applied && t.filesChanged > 0 ? ' Re-run with --apply to write.' : '';
  lines.push(
    `Totals (${tag}): ${plural(t.ops, 'op')} (${t.changedOps} changed, ${t.unchangedOps} no-op), ${fileVerb}; ` +
      `+${plural(t.conceptsAdded, 'concept')}, -${plural(t.conceptsRemoved, 'concept')}, ${plural(t.statusesChanged, 'status', 'statuses')}, +${plural(t.connectionsAdded, 'connection')}.${hint}`,
  );
  return `${lines.join('\n')}\n`;
}

function main() {
  if (askedForHelp(import.meta.url)) return;
  const { positionals, values } = parseArgs({
    allowPositionals: true,
    options: { input: { type: 'string' }, 'from-triage': { type: 'string' }, 'min-score': { type: 'string' }, apply: { type: 'boolean' }, json: { type: 'boolean' } },
  });
  if (positionals[0] !== 'apply') throw new Error(USAGE);
  const inputPath = values.input?.trim() ?? '';
  const triagePath = values['from-triage']?.trim() ?? '';
  if (Boolean(inputPath) === Boolean(triagePath)) throw new Error(`pass exactly one of --input or --from-triage\n${USAGE}`);
  if (values['min-score'] !== undefined && !triagePath) throw new Error('--min-score is only valid with --from-triage');

  const root = process.cwd();
  let ops;
  let triageMeta = null;
  if (inputPath) ops = parseOpsText(readFileSync(resolve(root, inputPath), 'utf8'), inputPath);
  else {
    const converted = opsFromTriageReport(JSON.parse(readFileSync(resolve(root, triagePath), 'utf8')), { minScore: values['min-score'] });
    ops = converted.ops;
    triageMeta = { skipped: converted.skipped, reviewFlagged: converted.reviewFlagged, minScore: converted.minScore };
  }
  const result = applyAssertions(root, ops, { apply: Boolean(values.apply) });
  if (triageMeta) result.triage = triageMeta;
  if (values.json) process.stdout.write(`${JSON.stringify(result, null, 2)}\n`);
  else (result.ok ? process.stdout : process.stderr).write(formatSummary(result, { triage: triageMeta }));
  if (!result.ok) process.exitCode = 1;
}

const isMain = (() => {
  if (!process.argv[1]) return false;
  try { return import.meta.url === pathToFileURL(realpathSync(resolve(process.argv[1]))).href; }
  catch { return import.meta.url === pathToFileURL(resolve(process.argv[1])).href; }
})();
if (isMain) {
  try { main(); }
  catch (err) { process.stderr.write(`${err.message}\n`); process.exitCode = 1; }
}
