#!/usr/bin/env node
/**
 * Area upkeep for the kb starter (SPEC-0145 US4, US5). Reads only the index, through
 * `rzm ontology query`, and shares its logic with the views through lib/areas-core.mjs.
 *
 *   areas.mjs check                     the weekly task's model-free check: prints
 *                                       {needed, summary, context} with the ranked areas
 *   areas.mjs packet [--top K] [--area PATH]
 *                                       one bounded packet per area to refresh, leaves first
 *   areas.mjs verify [--area PATH]      checks every finding's citations; exits 1 on a failure
 *   areas.mjs apply --area PATH --input FILE|JSON [--rewrite]
 *                                       writes {summary, findings} to the note and stamps it,
 *                                       refusing findings that fail verification
 *
 * Run from the repository root. A scheduled check runs in a detached checkout, so queries go
 * to $RZM_TASK_MAIN_CHECKOUT's vault when it is set. $RZM picks the binary (default `rzm`).
 * `--stdin` merges a JSON object from stdin into the options (module actions).
 */
import { spawnSync } from 'node:child_process';
import { readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import * as core from './lib/areas-core.mjs';

/** Packets stay under about 4,000 tokens. */
export const PACKET_BYTES = 16000;
const RESTRICTED = new Set(core.RESTRICTED);

/** A GraphQL client over `rzm ontology query`, returning `data` or throwing its errors. */
export function rzmQuery(root, rzm = process.env.RZM || 'rzm') {
  return async (query) => {
    const r = spawnSync(rzm, ['ontology', 'query', '--query', query], { cwd: root, encoding: 'utf8', maxBuffer: 256 << 20 });
    if (r.error) throw new Error(`could not run ${rzm}: ${r.error.message}`);
    let payload;
    try { payload = JSON.parse(r.stdout); } catch { throw new Error(`rzm ontology query exited ${r.status}: ${(r.stderr || r.stdout).trim().split('\n')[0]}`); }
    if (payload.errors?.length) throw new Error(payload.errors.map((e) => e.message).join('; '));
    return payload.data;
  };
}

async function readAreas(gql) {
  const data = await gql(`{ area(first: 1000) { ${core.AREA_SELECTION} } }`);
  return data.area.map(core.areaFromRow);
}

async function readCited(gql, paths) {
  if (!paths.length) return [];
  return (await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(paths)}}], first: ${paths.length}) { ${core.CITED_SELECTION} } }`)).r;
}

/** Areas, cited rows and the live outline with its ranking. */
export async function loadOutline(gql) {
  const areas = await readAreas(gql);
  if (!areas.length) return { areas, outline: null, ranked: [] };
  const { calls } = core.outlineCalls(areas);
  const cited = [...new Set(areas.flatMap((a) => a.cited))];
  let counts;
  try {
    counts = await gql(`{ ${calls.join('\n')} }`);
  } catch (err) {
    if (/groupCounts/.test(err.message)) throw new Error(`this Rhizome build has no groupCounts read (SPEC-0145); update Rhizome (${err.message.split('; ')[0]})`);
    throw err;
  }
  const outline = core.computeOutline(areas, counts, await readCited(gql, cited));
  return { areas, outline, ranked: core.scoreAreas(outline) };
}

const fmt = (n) => (Number.isInteger(n) ? String(n) : n.toFixed(2));

/** The task check (SPEC-0127 US4): one JSON object, needed only when an area scores at or
 * above the threshold. */
export async function check(gql) {
  const { outline, ranked } = await loadOutline(gql);
  if (!outline) return { needed: false, summary: 'no Area notes yet' };
  const due = ranked.filter((r) => r.score >= core.SCORE_THRESHOLD);
  const lines = ranked.map((r, i) => `${i + 1}. ${r.title} (${r.path}) score ${fmt(r.score)}${r.hard ? ' HARD' : ''}: ${Object.entries(r.signals).map(([k, v]) => `${k} ${fmt(v)}`).join(', ')}`);
  const proposals = core.structureProposals(outline, ranked).map((p) => `- ${p.detail}`);
  const notes = outline.truncated.length ? [`Counts are lower bounds: ${outline.truncated.join(', ')} hit the group limit.`] : [];
  const context = [`Ranked areas (threshold ${core.SCORE_THRESHOLD}):`, ...lines, ...(proposals.length ? ['', 'Structure proposals for a person:', ...proposals] : []), ...notes].join('\n');
  if (!due.length) return { needed: false, summary: `no area scores ${core.SCORE_THRESHOLD} or more`, context };
  const failing = due.filter((r) => r.hard).length;
  return { needed: true, summary: `${due.length} area${due.length === 1 ? '' : 's'} to refresh${failing ? `, ${failing} with failing findings` : ''}`, context };
}

/** The citations of every finding (US4), from the index. `ok` is false when any fails. */
export async function verify(gql, { area } = {}) {
  const areas = await readAreas(gql);
  const tree = core.buildTree(areas);
  const chosen = area ? areas.filter((a) => a.path === area) : areas;
  if (area && !chosen.length) throw new Error(`no Area note at ${area}`);
  const cited = await readCited(gql, [...new Set(chosen.flatMap((a) => a.cited))]);
  const member = core.membership(tree);
  const report = chosen.map((a) => ({ path: a.path, title: a.title, findings: core.verifyFindings(a, tree, cited, member) }));
  const failing = report.reduce((n, a) => n + a.findings.filter((f) => !f.ok).length, 0);
  return { ok: failing === 0, failing, areas: report };
}

const later = (x, y) => !!x && Date.parse(x) > Date.parse(y);
const clip = (s, n) => (s && s.length > n ? `${s.slice(0, n - 1)}…` : s ?? null);

/** Member rows of one area (own and descendants' concepts, exact domain tags): light fields. */
async function memberRows(gql, areas, path) {
  const tree = core.buildTree(areas);
  const scope = [path, ...tree.descendants(path)].map((p) => tree.byPath.get(p));
  const concepts = [...new Set(scope.flatMap((a) => a.concepts))];
  const domains = [...new Set(scope.flatMap((a) => a.domains))];
  const light = 'path createdAt updatedAt sensitivity';
  const rows = new Map();
  if (concepts.length) {
    const d = await gql(`{ c: concept(filters: [{field: "path", op: in, values: ${JSON.stringify(concepts)}}], first: ${concepts.length}) { linkedAssertions { ${light} } linkingAssertions { ${light} } } }`);
    for (const c of d.c) for (const a of [...c.linkedAssertions, ...c.linkingAssertions]) rows.set(a.path, a);
  }
  for (const tag of domains) {
    for (let offset = 0; ; offset += 5000) {
      const d = await gql(`{ t: assertion(property: {name: "tags", value: ${JSON.stringify(tag)}}, first: 5000, offset: ${offset}) { ${light} } }`);
      for (const a of d.t) rows.set(a.path, a);
      if (d.t.length < 5000) break;
    }
  }
  return [...rows.values()];
}

/** Share of the top semantic hits for the summary that are members; null when semantic
 * search is unavailable. */
async function misfit(gql, tree, area) {
  if (!area.summary) return null;
  try {
    const d = await gql(`{ s: assertion(semantic: [${JSON.stringify(area.summary.slice(0, 500))}], first: 20) { path tags concepts { path } } }`);
    if (!d.s.length) return null;
    const member = core.membership(tree);
    const hits = d.s.filter((r) => member(r.concepts.map((c) => c.path).sort(), [...r.tags].sort()).areas.has(area.path)).length;
    return Math.round((1 - hits / d.s.length) * 100) / 100;
  } catch {
    return null;
  }
}

/** One bounded packet per selected area, leaves first, plus structure proposals. */
export async function packets(gql, { top = core.DEFAULT_TOP, area } = {}) {
  const { areas, outline, ranked } = await loadOutline(gql);
  if (!outline) return { selected: [], packets: [], proposals: [] };
  const selected = area ? [{ path: area, mode: 'patch' }] : core.selectRefresh(outline, ranked, top);
  const byPath = new Map(outline.areas.map((a) => [a.path, a]));
  const notes = new Map(areas.map((a) => [a.path, a]));
  const tree = core.buildTree(areas);
  const out = [];
  for (const pick of selected) {
    const a = byPath.get(pick.path);
    if (!a) throw new Error(`no Area note at ${pick.path}`);
    const rewrite = pick.mode === 'rewrite' || !a.summarizedAt;
    const changed = (r) => rewrite || later(r.createdAt, a.summarizedAt) || later(r.updatedAt, a.summarizedAt);
    const stamp = (r) => (r.updatedAt ?? '') > (r.createdAt ?? '') ? r.updatedAt : r.createdAt ?? '';
    const rows = (await memberRows(gql, areas, a.path))
      .filter((r) => changed(r) && !(a.audience === 'client' && RESTRICTED.has(r.sensitivity ?? '')))
      .sort((x, y) => (stamp(y) < stamp(x) ? -1 : stamp(y) > stamp(x) ? 1 : x.path < y.path ? -1 : 1))
      .slice(0, core.PACKET_CLAIMS);
    const claims = rows.length ? (await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(rows.map((r) => r.path))}}], first: ${rows.length}) { path kbId headline kind confidence createdAt } }`)).r : [];
    const packet = {
      area: { path: a.path, title: a.title, parent: a.parent, depth: a.depth, audience: a.audience },
      mode: rewrite ? 'rewrite' : 'patch',
      ...(pick.quiet ? { quiet: true } : {}),
      stats: {
        members: a.members, restricted: a.restricted, kinds: a.kinds, confidence: a.confidence, risks: a.risks, decisions: a.decisions,
        tooBig: a.tooBig, since: a.since, related: a.related.map((r) => ({ title: byPath.get(r.path)?.title, shared: r.shared })),
      },
      text: { summary: a.summary, findings: a.findings.map((f) => f.text) },
      failingFindings: a.findings.filter((f) => !f.ok),
      claims: claims.map((c) => ({ id: c.kbId, path: c.path, headline: clip(c.headline, 200), kind: c.kind, confidence: c.confidence })),
      children: a.children.map((p) => ({ path: p, title: byPath.get(p).title, summary: clip(byPath.get(p).summary, 600), members: byPath.get(p).members })),
      semanticMisfit: await misfit(gql, tree, notes.get(a.path)),
    };
    while (JSON.stringify(packet).length > PACKET_BYTES && packet.claims.length) packet.claims.pop();
    packet.claimsIncluded = packet.claims.length;
    out.push(packet);
  }
  return { selected, packets: out, proposals: core.structureProposals(outline, ranked), truncated: outline.truncated };
}

const FRONT = /^---\n([\s\S]*?)\n---(?:\n|$)/;

/** Sets frontmatter keys line by line, leaving every other line as authored. */
function setFrontmatter(text, values) {
  const m = FRONT.exec(text);
  if (!m) throw new Error('the area note has no frontmatter');
  let lines = m[1].split('\n');
  for (const [key, value] of Object.entries(values)) {
    const line = `${key}: ${typeof value === 'string' ? JSON.stringify(value) : value}`;
    const at = lines.findIndex((l) => l.startsWith(`${key}:`));
    if (at >= 0) lines[at] = line;
    else lines.push(line);
  }
  return `---\n${lines.join('\n')}\n---\n${text.slice(m[0].length)}`;
}

/** Replaces (or appends) one `## Heading` section's body. */
function setSection(text, heading, body) {
  const lines = text.split('\n');
  const start = lines.findIndex((l) => new RegExp(`^##\\s+${heading}\\s*$`, 'i').test(l));
  const block = [`## ${heading}`, '', ...body.split('\n'), ''];
  if (start < 0) return `${text.replace(/\n*$/, '\n\n')}${block.join('\n')}`;
  let end = lines.findIndex((l, i) => i > start && /^#{1,2}\s/.test(l));
  if (end < 0) end = lines.length;
  return [...lines.slice(0, start), ...block, ...lines.slice(end)].join('\n').replace(/\n{3,}/g, '\n\n').replace(/\n*$/, '\n');
}

/** Writes an agent's summary and findings to an Area note (US5), after verifying the new
 * findings against the index. Sets summarizedAt, and patches or rewrittenAt. Never touches
 * parent, concepts or domains. */
export async function apply(root, gql, { area, summary, findings, rewrite = false, now = new Date().toISOString() }) {
  if (!area) throw new Error('--area is required');
  if (!summary?.trim()) throw new Error('summary is required');
  const items = (findings ?? []).map((f) => (typeof f === 'string' ? f : f.text)).map((t) => t.replace(/\s+/g, ' ').trim()).filter(Boolean);
  if (!items.length) throw new Error('at least one finding is required');
  const base = resolve(root);
  const file = resolve(base, area);
  if (!file.startsWith(base + sep) || !/^areas\/.+\.md$/.test(area)) throw new Error(`${area} is not an Area note under areas/`);
  const areas = await readAreas(gql);
  const current = areas.find((a) => a.path === area);
  if (!current) throw new Error(`no Area note at ${area} in the index`);

  const draft = { ...current, summarizedAt: now, findings: core.parseAreaBody(`## Findings\n\n${items.map((t) => `- ${t}`).join('\n')}\n`).findings };
  const targets = [...new Set(draft.findings.flatMap((f) => f.targets))];
  const refs = targets.map((t) => (t.includes('/') && !t.endsWith('.md') ? `${t}.md` : t));
  const resolved = refs.length ? await gql(`{ ${refs.map((r, i) => `r${i}: resolve(ref: ${JSON.stringify(r)}) { found path resolvedType }`).join(' ')} }`) : {};
  draft.cited = refs.map((_, i) => resolved[`r${i}`]).filter((r) => r?.found && r.resolvedType === 'Assertion').map((r) => r.path);
  const tree = core.buildTree(areas.map((a) => (a.path === area ? draft : a)));
  const checks = core.verifyFindings(draft, tree, await readCited(gql, draft.cited));
  const failing = checks.filter((c) => !c.ok);
  if (failing.length) return { ok: false, refused: 'findings fail verification', findings: failing };

  let text = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
  text = setFrontmatter(text, rewrite ? { summarizedAt: now, rewrittenAt: now, patches: 0 } : { summarizedAt: now, patches: current.patches + 1 });
  text = setSection(text, 'Summary', summary.trim());
  text = setSection(text, 'Findings', items.map((t) => `- ${t}`).join('\n'));
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, text);
  renameSync(tmp, file);
  return { ok: true, area, summarizedAt: now, mode: rewrite ? 'rewrite' : 'patch', findings: items.length };
}

function readStdin() {
  try { return readFileSync(0, 'utf8'); } catch { return ''; }
}

const isMain = process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;
if (isMain) {
  const { positionals, values } = parseArgs({
    allowPositionals: true,
    options: { top: { type: 'string' }, area: { type: 'string' }, input: { type: 'string' }, rewrite: { type: 'boolean' }, stdin: { type: 'boolean' } },
  });
  const opts = { ...(values.stdin ? JSON.parse(readStdin() || '{}') : {}), ...values };
  const root = process.cwd();
  const gql = rzmQuery(process.env.RZM_TASK_MAIN_CHECKOUT || root);
  const command = positionals[0];
  try {
    let out;
    if (command === 'check') out = await check(gql);
    else if (command === 'packet') out = await packets(gql, { top: opts.top ? Number(opts.top) : core.DEFAULT_TOP, area: opts.area });
    else if (command === 'verify') {
      out = await verify(gql, { area: opts.area });
      if (!out.ok) {
        process.exitCode = 1;
        process.stderr.write(`${out.failing} finding${out.failing === 1 ? '' : 's'} fail: ${out.areas.filter((a) => a.findings.some((f) => !f.ok)).map((a) => a.path).join(', ')}\n`);
      }
    } else if (command === 'apply') {
      const raw = String(opts.input ?? '').trim();
      if (!raw) throw new Error('--input <file or JSON> is required');
      const input = JSON.parse(raw.startsWith('{') ? raw : readFileSync(join(root, raw), 'utf8'));
      out = await apply(root, gql, { area: opts.area ?? input.area, summary: input.summary, findings: input.findings, rewrite: Boolean(opts.rewrite ?? input.rewrite) });
      if (!out.ok) process.exitCode = 1;
    } else throw new Error('usage: areas.mjs <check|packet|verify|apply> [--top K] [--area PATH] [--input FILE|JSON] [--rewrite]');
    process.stdout.write(`${JSON.stringify(out, null, command === 'check' ? 0 : 2)}\n`);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exitCode = 1;
  }
}
