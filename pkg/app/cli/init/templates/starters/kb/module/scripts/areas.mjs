#!/usr/bin/env node
/**
 * Area upkeep for the kb starter (SPEC-0145 US4, US5). Reads only the index, through
 * `rzm ontology query`, and shares its logic with the views through lib/areas-core.mjs.
 *
 *   areas.mjs check                     the weekly task's model-free check: prints
 *                                       {needed, summary, context} with the ranked areas
 *   areas.mjs packet [--top K] [--area PATH]
 *                                       one bounded packet per area to refresh, leaves first:
 *                                       every area with no summary, plus the top K others
 *   areas.mjs verify [--area PATH] [--full] [--baseline FILE]
 *                                       checks every finding's citations; exits 1 on a failure.
 *                                       Prints only failing findings unless --full. --baseline
 *                                       takes an earlier verify report, saved to FILE: only
 *                                       failures it does not have count
 *   areas.mjs apply --area PATH --input FILE|JSON [--rewrite]
 *                                       writes {summary, findings} to the note and stamps it,
 *                                       refusing findings that fail verification
 *   areas.mjs structure                 one bounded packet for deciding structure: the area tree,
 *                                       and the concepts and domain tags no area holds
 *   areas.mjs evolve --input FILE|JSON  applies one batch of area creations, updates and merges,
 *                                       or refuses it whole; exits 1 on a refusal. See
 *                                       lib/areas-evolve.mjs for the shape
 *
 * Run from the repository root. A scheduled check runs in a detached checkout with no index, so
 * `check` alone reads $RZM_TASK_MAIN_CHECKOUT's vault when it is set; the rest read the notes they edit. $RZM picks the binary (default `rzm`).
 * `--stdin` merges a JSON object from stdin into the options (module actions).
 */
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import * as core from './lib/areas-core.mjs';
import { areaPaths, areasUnindexed, evolve, writeAtomic } from './lib/areas-evolve.mjs';
import { findingFailures, judge } from './lib/baseline.mjs';
import { askedForHelp } from './lib/help.mjs';
import { resolveRzm } from './lib/model-calls.mjs';
import { assertWritableBySourceOwnership } from './lib/source-ownership.mjs';

/** Packets stay under about 4,000 tokens. */
export const PACKET_BYTES = 16000;
const RESTRICTED = new Set(core.RESTRICTED);

const TRANSIENT_QUERY_ERROR = /context canceled|yielded to an external priority/i;
const MUTATION_QUERY = /^(?:\s|#[^\n]*\n)*mutation\b/i;

/** A GraphQL client over `rzm ontology query`, returning `data` or throwing its errors.
 * Retries read queries once when the error matches a transient context cancellation or
 * external-priority yield. */
export function rzmQuery(root, rzm = resolveRzm(root)) {
  const runOnce = (args) => {
    const r = spawnSync(rzm, args, { cwd: root, encoding: 'utf8', maxBuffer: 256 << 20 });
    if (r.error) throw new Error(`could not run ${rzm}: ${r.error.message}`);
    let payload;
    try {
      payload = JSON.parse(r.stdout);
    } catch {
      const err = new Error(`rzm ontology query exited ${r.status}: ${(r.stderr || r.stdout).trim().split('\n')[0]}`);
      err.rawOutput = `${r.stderr || ''}\n${r.stdout || ''}`;
      throw err;
    }
    if (payload.errors?.length) throw new Error(payload.errors.map((e) => e.message).join('; '));
    return payload.data;
  };
  return async (query, variables) => {
    const args = ['ontology', 'query', '--query', query, ...(variables ? ['--variables-json', JSON.stringify(variables)] : [])];
    const isRead = !MUTATION_QUERY.test(String(query ?? ''));
    try {
      return runOnce(args);
    } catch (err) {
      if (!isRead || !TRANSIENT_QUERY_ERROR.test(`${err.message}\n${err.rawOutput ?? ''}`)) throw err;
      return runOnce(args);
    }
  };
}

const fmt = (n) => (Number.isInteger(n) ? String(n) : n.toFixed(2));

/** The task check (SPEC-0127 US4): one JSON object, needed when an area is due
 * (`core.scoreAreas`), or when enough topics with claims sit in no area: two to start a tree, one after
 * that. Size and overlap never trigger it, because keeping them can be a deliberate choice that
 * would then start a paid run every week. Neither does a KB whose Areas the index can't see: no run
 * could place a topic there. */
export async function check(gql, root) {
  const { areas, outline, ranked } = await core.readAreaOutline(gql);
  if (root && !areas.length) {
    const onDisk = areaPaths(root).length;
    const unseen = areasUnindexed(root) ?? (onDisk ? `${plural(onDisk, 'note')} under areas/ but none in the index; run \`rzm index\`, and if they are still missing check notes.excludes and the ignore rules` : null);
    if (unseen) return { needed: false, summary: unseen };
  }
  const unplaced = await core.readUnplaced(gql, areas);
  const ready = unplaced.topics.filter((t) => t.claims >= core.MIN_PLACE_CLAIMS);
  const topics = ready.length ? [`In no area, with ${core.MIN_PLACE_CLAIMS} or more claims:`, ...ready.slice(0, 20).map((t) => `- ${t.title} (${t.concept ?? t.domain}): ${plural(t.claims, 'claim')}`), ...(ready.length > 20 ? [`- and ${ready.length - 20} more`] : [])] : [];
  if (!outline) return ready.length < 2 ? { needed: false, summary: 'no Area notes yet' } : { needed: true, summary: `no Area notes yet; ${plural(ready.length, 'topic')} ready to group`, context: topics.join('\n') };
  const due = ranked.filter((r) => r.due);
  const lines = ranked.map((r, i) => `${i + 1}. ${r.title} (${r.path}) score ${fmt(r.score)}${r.hard ? ' HARD' : ''}: ${Object.entries(r.signals).map(([k, v]) => `${k} ${fmt(v)}`).join(', ')}`);
  const proposals = core.structureProposals(outline, ranked).map((p) => `- ${p.detail}`);
  const truncated = [...outline.truncated, ...unplaced.truncated];
  const notes = truncated.length ? [`Counts are lower bounds: ${truncated.join(', ')} hit the group limit.`] : [];
  const context = [`Ranked areas (due at ${core.SCORE_THRESHOLD}, before overlap):`, ...lines, ...(topics.length ? ['', ...topics] : []), ...(proposals.length ? ['', 'Structure to review:', ...proposals] : []), ...notes].join('\n');
  if (!due.length && !ready.length) return { needed: false, summary: 'no area is due for a refresh', context };
  const failing = due.filter((r) => r.hard).length;
  const fresh = due.filter((r) => r.signals.missing).length;
  const parts = [
    ...(fresh ? [`${plural(fresh, 'area')} with no summary yet (all included, outside --top)`] : []),
    ...(due.length > fresh ? [`${plural(due.length - fresh, 'summarized area')} to refresh (--top caps these)`] : []),
  ];
  const text = `${parts.join(' and ')}${failing ? `, ${failing} with failing findings` : ''}`;
  return { needed: true, summary: [text, ready.length ? `${plural(ready.length, 'topic')} in no area` : ''].filter(Boolean).join('; '), context };
}

/** One bounded packet for deciding structure. Works with no Area notes. */
export async function structure(gql) {
  const { areas, outline, ranked } = await core.readAreaOutline(gql);
  const { topics, total, truncated } = await core.readUnplaced(gql, areas);
  const packet = {
    total: outline?.total ?? total,
    unfiled: outline?.unfiled ?? total,
    counted: core.LIVE_COUNTED,
    // Largest first, so a trim drops the smallest.
    areas: (outline?.areas ?? []).map((a) => ({
      path: a.path, title: a.title, parent: a.parent, audience: a.audience, products: a.products, concepts: a.concepts, domains: a.domains,
      members: a.members, direct: a.direct, ...(a.tooBig ? { tooBig: true } : {}),
    })).sort((x, y) => y.members - x.members || (x.path < y.path ? -1 : 1)),
    // 200 is more than fits, and keeps the trim below cheap on a KB with thousands of concepts.
    unplaced: topics.slice(0, 200).map((t) => ({ ...t, ...(t.headline ? { headline: clip(t.headline, 200) } : {}) })),
    proposals: outline ? core.structureProposals(outline, ranked) : [],
    lowerBounds: [...(outline?.truncated ?? []), ...truncated],
    omitted: { unplaced: Math.max(0, topics.length - 200), areaTopics: 0, proposals: 0, areas: 0 },
  };
  const cut = (key, list, keep) => list.length > keep && (list.pop(), packet.omitted[key]++, true);
  const cutWidest = () => {
    const width = (a) => a.concepts.length + a.domains.length;
    const a = packet.areas.reduce((x, y) => (width(y) > (x ? width(x) : 0) ? y : x), null);
    if (!a) return false;
    const list = a.concepts.length ? a.concepts : a.domains;
    const gone = list.splice(Math.floor(list.length / 2)).length;
    packet.omitted.areaTopics += gone;
    a.topicsOmitted = (a.topicsOmitted ?? 0) + gone;
    return true;
  };
  // In this order: the tree and the biggest unplaced topics matter most, so they go last.
  const trims = [() => cut('unplaced', packet.unplaced, 20), () => cut('proposals', packet.proposals, 10), cutWidest, () => cut('proposals', packet.proposals, 0), () => cut('areas', packet.areas, 0), () => cut('unplaced', packet.unplaced, 0)];
  while (Buffer.byteLength(JSON.stringify(packet)) > PACKET_BYTES && trims.some((trim) => trim()));
  return packet;
}

const plural = (n, noun) => `${n} ${noun}${n === 1 ? '' : 's'}`;

/** The citations of every finding (US4), from the index. `ok` is false when any fails. Lists
 * only the areas and findings that fail, unless `full`. */
export async function verify(gql, { area, full = false } = {}) {
  const areas = await core.readAreaNotes(gql);
  const tree = core.buildTree(areas);
  const chosen = area ? areas.filter((a) => a.path === area) : areas;
  if (area && !chosen.length) throw new Error(`no Area note at ${area}`);
  const [cited, resolved] = await Promise.all([
    core.readCitedRows(gql, [...new Set(chosen.flatMap((a) => [...a.cited, ...a.links]))]),
    core.resolveTargets(gql, chosen),
  ]);
  const member = core.membership(tree);
  const report = (await core.resolveRestricted(gql, chosen.map((a) => ({ ...a, resolved })), cited)).map((a) => {
    const findings = core.verifyFindings(a, tree, cited, member);
    const known = new Set(findings.flatMap((f) => f.problems.filter((p) => p.reason === 'restricted').map((p) => p.path)));
    const { ours, outside } = core.restrictedLinks(a, cited);
    const extra = [['In the summary', ours.filter((path) => !known.has(path))], ['Outside the summary and findings, so only a person can fix it', outside]]
      .filter(([, paths]) => paths.length)
      .map(([text, paths]) => ({ text, ok: false, problems: paths.map((path) => ({ target: path, path, reason: 'restricted' })), citations: [] }));
    return { path: a.path, title: a.title, findings: [...findings, ...extra, ...(a.unchecked ? [UNCHECKED] : [])] };
  });
  const failing = report.reduce((n, a) => n + a.findings.filter((f) => !f.ok).length, 0);
  const areasOut = full ? report : report.map((a) => ({ ...a, findings: a.findings.filter((f) => !f.ok) })).filter((a) => a.findings.length);
  return { ok: failing === 0, failing, areas: areasOut };
}

/** A client area's text that links to a note other than by wikilink. */
const UNCHECKED = { text: 'In the summary or findings', ok: false, problems: [{ target: null, reason: 'not-wikilink' }], citations: [] };

const clip = (s, n) => (s && s.length > n ? `${s.slice(0, n - 1)}…` : s ?? null);

/** Member rows of one area (own and descendants' concepts, exact domain tags), with the light
 * fields claim selection reads, and the concepts and domains in scope. */
async function memberRows(gql, areas, path) {
  const tree = core.buildTree(areas);
  const scope = [path, ...tree.descendants(path)].map((p) => tree.byPath.get(p));
  const concepts = [...new Set(scope.flatMap((a) => a.concepts))];
  const domains = [...new Set(scope.flatMap((a) => a.domains))];
  const light = 'path kind confidence createdAt updatedAt sensitivity status withdrawnAt tags memberConcepts { path } supersededBy { notePath } frontmatterSupersededBy connectionsSection { supersededBy { path } }';
  const rows = new Map();
  if (concepts.length) {
    const d = await gql(`{ c: concept(filters: [{field: "path", op: in, values: ${JSON.stringify(concepts)}}], first: ${concepts.length}) { linkedAssertions { ${light} } linkingAssertions { ${light} } } }`);
    for (const c of d.c) for (const a of [...c.linkedAssertions, ...c.linkingAssertions]) rows.set(a.path, a);
  }
  if (domains.length) {
    const domainValues = [...new Set(domains.flatMap((tag) => [tag, `#${tag}`]))];
    for (let offset = 0; ; offset += 5000) {
      const d = await gql(`{ t: assertion(filters: [{field: "tags", op: in, values: ${JSON.stringify(domainValues)}}], first: 5000, offset: ${offset}) { ${light} } }`);
      for (const a of d.t) if (core.hasExactDomainTag(a.tags, domains)) rows.set(a.path, a);
      if (d.t.length < 5000) break;
    }
  }
  return { rows: [...rows.values()], concepts, domains };
}

/** The first ~200 characters of a claim's prose: no frontmatter, headings, `## Sources` or
 * `## Connections`, with wikilinks reduced to their text. */
export function claimExcerpt(content, n = 200) {
  const body = String(content ?? '').replace(/^\uFEFF/, '').replace(/\r\n?/g, '\n').replace(/^---\n[\s\S]*?\n---(?:\n|$)/, '');
  const kept = [];
  let skip = false;
  for (const line of body.split('\n')) {
    const h = /^(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line);
    if (h) { if (h[1].length <= 2) skip = /^(sources|connections)$/i.test(h[2]); continue; }
    if (!skip) kept.push(line);
  }
  const text = kept.join(' ').replace(/\[\[(?:[^\]|]*\|)?([^\]]*)\]\]/g, '$1').replace(/\s+/g, ' ').trim();
  return clip(text, n) || null;
}

/** Share of the top semantic hits for the summary that are members; null when semantic
 * search is unavailable. */
async function misfit(gql, tree, area) {
  if (!area.summary) return null;
  try {
    const d = await gql(`{ s: assertion(semantic: [${JSON.stringify(area.summary.slice(0, 500))}], first: 20) { path tags memberConcepts { path } } }`);
    if (!d.s.length) return null;
    const member = core.membership(tree);
    const hits = d.s.filter((r) => member((r.memberConcepts ?? []).map((c) => c.path).sort(), [...(r.tags ?? [])].sort()).areas.has(area.path)).length;
    return Math.round((1 - hits / d.s.length) * 100) / 100;
  } catch {
    return null;
  }
}

/** One bounded packet per selected area, leaves first, plus structure to review. */
export async function packets(gql, { top = core.DEFAULT_TOP, area } = {}) {
  const { areas, outline, ranked } = await core.readAreaOutline(gql);
  if (!outline) return { selected: [], packets: [], proposals: [] };
  const byPath = new Map(outline.areas.map((a) => [a.path, a]));
  const target = byPath.get(area);
  const selected = area
    ? [{ path: area, mode: !target?.summarizedAt || target.patches >= core.REWRITE_AFTER_PATCHES ? 'rewrite' : 'patch' }]
    : core.selectRefresh(outline, ranked, top);
  const notes = new Map(areas.map((a) => [a.path, a]));
  const tree = core.buildTree(areas);
  const out = [];
  for (const pick of selected) {
    const a = byPath.get(pick.path);
    if (!a) throw new Error(`no Area note at ${pick.path}`);
    // Old text can carry a claim restricted since it was written: write it afresh, and show it to no one.
    if (a.citesRestricted) pick.mode = 'rewrite';
    const rewrite = pick.mode === 'rewrite' || !a.summarizedAt;
    const members = await memberRows(gql, areas, a.path);
    // Superseded and withdrawn claims can't be cited (verify refuses them), so they never enter a packet.
    const eligible = members.rows.filter((r) => !(a.audience === 'client' && RESTRICTED.has(r.sensitivity ?? '')) && !core.isWithdrawn(r) && !core.isSuperseded(r));
    const { claims: chosen, selection } = core.pickClaims(eligible, members, { since: rewrite ? null : a.summarizedAt });
    const detail = chosen.length ? (await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(chosen.map((r) => r.path))}}], first: ${chosen.length}) { path kbId headline kind confidence validFrom provenanceSource content } }`)).r : [];
    const byClaim = new Map(detail.map((c) => [c.path, c]));
    const visibleChildren = a.children.filter((p) => a.audience !== 'client' || byPath.get(p).audience !== 'team');
    const fresh = visibleChildren.filter((p) => selected.some((s) => s.path === p)).map((p) => byPath.get(p).title);
    const withheld = (c) => a.audience === 'client' && !!c.summary && (c.citable === 0 || c.citesRestricted);
    const redactFinding = (f) => {
      if (a.audience !== 'client') return f;
      const restrictedTargets = new Set(f.problems.filter((p) => p.reason === 'restricted').map((p) => p.target));
      if (!restrictedTargets.size && !a.citesRestricted) return f;
      return {
        ...f,
        ...(a.citesRestricted ? { text: null } : {}),
        citations: f.citations.map((c) => (restrictedTargets.has(c.target) ? { ...c, headline: null } : c)),
      };
    };
    const packet = {
      area: { path: a.path, title: a.title, parent: a.parent, depth: a.depth, audience: a.audience },
      mode: rewrite ? 'rewrite' : 'patch',
      ...(pick.quiet ? { quiet: true } : {}),
      stats: {
        members: a.members, restricted: a.restricted, kinds: a.kinds, confidence: a.confidence, risks: a.risks, decisions: a.decisions,
        tooBig: a.tooBig, since: a.since, related: a.related.map((r) => ({ title: byPath.get(r.path)?.title, shared: r.shared })),
      },
      text: a.citesRestricted ? { summary: null, findings: [], withheld: 'it cites, or may cite, claims this audience cannot see; write new text from the claims here' } : { summary: a.summary, findings: a.findings.map((f) => f.text) },
      failingFindings: a.findings.filter((f) => !f.ok).map(redactFinding),
      selection,
      claims: chosen.map((r, i) => [byClaim.get(r.path), i < (selection.changed ?? 0)]).filter(([c]) => c).map(([c, changed]) => ({
        id: c.kbId, path: c.path, headline: clip(c.headline, 200), kind: c.kind, confidence: c.confidence, validFrom: c.validFrom ?? null, source: c.provenanceSource ?? null, excerpt: claimExcerpt(c.content), ...(changed ? { changed: true } : {}),
      })),
      children: visibleChildren.map((p) => ({ path: p, title: byPath.get(p).title, ...(withheld(byPath.get(p)) ? { summary: null, summaryWithheld: 'it may rest on claims this audience cannot see; refresh the child first, or leave it out' } : { summary: clip(byPath.get(p).summary, 600) }), members: byPath.get(p).members })),
      ...(fresh.length ? { childrenNote: `${fresh.join(', ')} ${fresh.length === 1 ? 'is' : 'are'} refreshed earlier in this run: summarize from the summaries you just applied for ${fresh.length === 1 ? 'it' : 'them'}, not the summary shown here.` } : {}),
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
  let end = lines.findIndex((l, i) => i > start && (/^#{1,2}\s/.test(l) || core.isUnderlined(lines, i)));
  if (end < 0) end = lines.length;
  return [...lines.slice(0, start), ...block, ...lines.slice(end)].join('\n').replace(/\n{3,}/g, '\n\n').replace(/\n*$/, '\n');
}

/** Writes an agent's summary and findings to an Area note (US5), after verifying the new
 * findings against the index. Sets summarizedAt, and patches or rewrittenAt. Text only: `evolve`
 * changes parent, concepts and domains. */
export async function apply(root, gql, { area, summary, findings, rewrite = false, now = new Date().toISOString() }) {
  if (!area) throw new Error('--area is required');
  if (!summary?.trim()) throw new Error('summary is required');
  const items = (findings ?? []).map((f) => (typeof f === 'string' ? f : f.text)).map((t) => t.replace(/\s+/g, ' ').trim()).filter(Boolean);
  if (!items.length) throw new Error('at least one finding is required');
  const base = resolve(root);
  const file = resolve(base, area);
  if (!file.startsWith(base + sep) || !/^areas\/.+\.md$/.test(area)) throw new Error(`${area} is not an Area note under areas/`);
  assertWritableBySourceOwnership(base, area);
  const areas = await core.readAreaNotes(gql);
  const current = areas.find((a) => a.path === area);
  if (!current) throw new Error(`no Area note at ${area} in the index`);

  const draft = { ...current, summarizedAt: now, findings: core.parseAreaBody(`## Findings\n\n${items.map((t) => `- ${t}`).join('\n')}\n`).findings };
  const resolved = await core.resolveTargets(gql, [draft]);
  draft.resolved = resolved;
  draft.cited = [...new Set(Object.values(resolved).filter(Boolean))];
  const tree = core.buildTree(areas.map((a) => (a.path === area ? draft : a)));
  const checks = core.verifyFindings(draft, tree, await core.readCitedRows(gql, draft.cited));
  const quoted = await core.resolveText(gql, { ...draft, summary, findings: [], resolved: {} });
  const { ours } = core.restrictedLinks({ ...quoted, links: Object.values(quoted.resolved) }, await core.readCitedRows(gql, [...new Set(Object.values(quoted.resolved).filter(Boolean))]));
  const inSummary = ours.length ? [{ text: summary, ok: false, problems: ours.map((path) => ({ target: path, path, reason: 'restricted' })), citations: [] }] : [];
  const failing = [...checks.filter((c) => !c.ok), ...inSummary];
  if (failing.length) return { ok: false, refused: 'findings fail verification', findings: failing };

  let text = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
  text = setFrontmatter(text, rewrite ? { summarizedAt: now, rewrittenAt: now, patches: 0 } : { summarizedAt: now, patches: current.patches + 1 });
  text = setSection(text, 'Summary', summary.trim());
  text = setSection(text, 'Findings', items.map((t) => `- ${t}`).join('\n'));
  if (current.audience === 'client' && core.linksUnchecked(core.parseAreaBody(text), text)) return { ok: false, refused: 'findings fail verification', findings: [UNCHECKED] };
  writeAtomic(file, text);
  return { ok: true, area, summarizedAt: now, mode: rewrite ? 'rewrite' : 'patch', findings: items.length };
}

function readStdin() {
  try { return readFileSync(0, 'utf8'); } catch { return ''; }
}

function readInput(value) {
  if (value && typeof value === 'object') return value;
  const raw = String(value ?? '').trim();
  if (!raw) throw new Error('--input <file or JSON> is required');
  return JSON.parse(raw.startsWith('{') ? raw : readFileSync(resolve(raw), 'utf8'));
}

const isMain = process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;
if (isMain && !askedForHelp(import.meta.url)) {
  try {
    const { positionals, values } = parseArgs({
      allowPositionals: true,
      options: { top: { type: 'string' }, area: { type: 'string' }, input: { type: 'string' }, baseline: { type: 'string' }, rewrite: { type: 'boolean' }, full: { type: 'boolean' }, stdin: { type: 'boolean' } },
    });
    const opts = { ...(values.stdin ? JSON.parse(readStdin() || '{}') : {}), ...values };
    const root = process.cwd();
    const command = positionals[0];
    const checked = (command === 'check' && process.env.RZM_TASK_MAIN_CHECKOUT) || root;
    const gql = rzmQuery(checked);
    let out;
    if (command === 'check') out = await check(gql, checked);
    else if (command === 'packet') out = await packets(gql, { top: opts.top ? Number(opts.top) : core.DEFAULT_TOP, area: opts.area });
    else if (command === 'verify') {
      const judged = judge(await verify(gql, { area: opts.area, full: Boolean(opts.full) }), (report) => findingFailures(report.areas), opts.baseline);
      out = judged.report;
      if (!out.ok) process.exitCode = 1;
      if (!out.ok || opts.baseline) process.stderr.write(judged.summary);
    } else if (command === 'apply') {
      const input = readInput(opts.input);
      out = await apply(root, gql, { area: opts.area ?? input.area, summary: input.summary, findings: input.findings, rewrite: Boolean(opts.rewrite ?? input.rewrite) });
      if (!out.ok) process.exitCode = 1;
    } else if (command === 'structure') out = await structure(gql);
    else if (command === 'evolve') {
      out = await evolve(root, gql, readInput(opts.input));
      if (!out.ok) process.exitCode = 1;
    } else throw new Error('usage: areas.mjs <check|packet|verify|apply|structure|evolve> [--top K] [--area PATH] [--input FILE|JSON] [--rewrite] [--full] [--baseline FILE]');
    process.stdout.write(`${JSON.stringify(out, null, ['check', 'structure'].includes(command) ? 0 : 2)}\n`);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exitCode = 1;
  }
}
