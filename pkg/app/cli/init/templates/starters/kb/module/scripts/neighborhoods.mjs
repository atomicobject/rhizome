#!/usr/bin/env node
/**
 * Neighborhood upkeep for the kb starter (SPEC-0146 US2, US3). Reads the index through
 * `rzm ontology query`, shares eligibility and freshness with Atlas and the agent read through
 * lib/neighborhoods-core.mjs, and calls Jev and models only through lib/model-calls.mjs.
 *
 *   neighborhoods.mjs propose-split --concept PATH [--concept PATH ...] [--force] [--budget USD] [--out FILE]
 *                         Ward-clusters dense concept(s) from stored vectors, names and summarizes
 *                         each cluster, and prints (or writes to FILE and FILE.md) a proposal.
 *   neighborhoods.mjs propose-split --apply --from FILE [--concept PATH]
 *                         Writes neighborhoods/ verbatim from a reviewed proposal JSON at zero
 *                         model calls after checking the live index, refusing on any conflict.
 *                         Plain --apply without --from re-proposes against the live index and warns.
 *   neighborhoods.mjs attach [--concept PATH] [--apply] [--budget USD]
 *                         prunes stale member ids, then attaches unassigned claims to accepted
 *                         neighborhoods by the two-band rule; rejections are remembered so an
 *                         immediate rerun changes nothing
 *   neighborhoods.mjs check
 *                         the weekly task's model-free check: {needed, summary, context}
 *   neighborhoods.mjs packet [--top K] [--neighborhood PATH]
 *                         one bounded packet per neighborhood to refresh, with full member prose
 *   neighborhoods.mjs apply --neighborhood PATH --input FILE|JSON [--rewrite]
 *                         writes {summary, findings} and stamps the note, refusing failing findings
 *   neighborhoods.mjs verify [--concept PATH] [--neighborhood PATH] [--full] [--baseline FILE]
 *                         concept, member and citation checks; exits 1 on an error or failing finding.
 *                         --baseline takes an earlier verify report, saved to FILE: only failures it
 *                         does not have count
 *
 * Run from the repository root. A scheduled run sits in a detached checkout, so queries and the
 * state under .rhizome/state/ go to $RZM_TASK_MAIN_CHECKOUT when it is set. $RZM picks the
 * binary. `--stdin` merges a JSON object from stdin into the options (module actions).
 */
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import { claimExcerpt, rzmQuery } from './areas.mjs';
import { DEFAULT_TOP, REWRITE_AFTER_PATCHES, SCORE_THRESHOLD, linksUnchecked, parseAreaBody, pickClaims, readCitedRows, resolveTargets, restrictedInSummary, verifyFindings } from './lib/areas-core.mjs';
import { findingFailures, judge } from './lib/baseline.mjs';
import { askedForHelp } from './lib/help.mjs';
import { makeModelCaller, parseBudget, resolveRzm, rzmModelClients } from './lib/model-calls.mjs';
import * as core from './lib/neighborhoods-core.mjs';
import { assertWritableBySourceOwnership } from './lib/source-ownership.mjs';

/** Packets stay under about 8,000 tokens; they carry full claim prose. */
export const PACKET_BYTES = 32000;
export const REJECTIONS = '.rhizome/state/kb-neighborhood-rejections.json';
export const MODEL_CACHE = '.rhizome/state/kb-model-cache';
const PROMPT_VERSION = 'neighborhoods-v1';
const WITH_NODE = `nodeId ${core.MEMBER_SELECTION}`;
const SIMILAR_RESULT = 'unembeddedCount unembeddedNodeIds truncated provider model dimensions seedCount candidateCount';
const SEED_BATCH = 2000;
const PAIR_FIRST_MAX = 50000;

const sha = (v) => createHash('sha256').update(typeof v === 'string' ? v : JSON.stringify(v)).digest('hex');
const plural = (n, noun) => `${n} ${noun}${n === 1 ? '' : 's'}`;
const round2 = (n) => Math.round(n * 100) / 100;
const base = (p) => String(p ?? '').replace(/\.md$/i, '').split('/').pop();
/** A client neighborhood whose text links to a claim its readers may not see, or in a way that cannot be checked. */
const TEXT_PROBLEM = (reason) => ({ text: reason === 'restricted' ? 'In the summary' : 'In the summary or findings', ok: false, problems: [{ target: null, reason }], citations: [] });
const noul = (instructions) => ({ type: 'noul', instructions });

// ---------------------------------------------------------------- ranking (check, packet)

/** Ranks every neighborhood for the weekly refresh. Failing findings and client-withheld text
 * are hard triggers. */
export function rank(cities) {
  return cities.flatMap((c) => c.neighborhoods.map((n) => {
    const signals = {
      rot: n.failingFindings,
      restricted: n.clientWithheld ? 1 : 0,
      missing: n.summary ? 0 : 1,
      membership: n.membershipStale ? 1 : 0,
      churn: n.summarizedAt ? Math.min(1, (n.newSince + n.editedMembers) / Math.max(n.memberCount, 1)) : 0,
      patches: n.patches,
      retired: n.retiredMembers,
    };
    const hard = signals.rot > 0 || signals.restricted > 0;
    const score = (hard ? 10 : 0) + 2 * signals.missing + 1.5 * signals.membership + 3 * signals.churn + 0.25 * signals.patches;
    return { path: n.path, title: n.title, concept: c.concept, score: round2(score), hard, signals };
  })).sort((x, y) => y.score - x.score || (x.path < y.path ? -1 : 1));
}

const fmt = (n) => (Number.isInteger(n) ? String(n) : n.toFixed(2));

/** The task check: model-free, one paged note read and one batched concept read. */
export async function check(gql, { stateRoot = null } = {}) {
  const { cities, orphans } = await core.readAllCities(gql);
  if (!cities.length && !orphans.length) return { needed: false, summary: 'no Neighborhood notes yet' };
  const ranked = rank(cities);
  const due = ranked.filter((r) => r.score >= SCORE_THRESHOLD);
  const stale = cities.flatMap((c) => c.warnings);
  const errors = [...orphans.map((o) => `${o.path}: concept ${o.concept ?? '(none)'} does not resolve`), ...cities.flatMap(errorLines)];
  const proposals = cities.filter((c) => c.unassignedCount >= core.UNASSIGNED_PROPOSAL).map((c) => `- ${c.concept}: ${c.unassignedCount} unassigned claims; new neighborhood proposal for a person`);
  let unattached = 0;
  const unassignedAll = cities.flatMap((c) => (c.errors.duplicates.length || c.errors.ambiguous.length ? [] : c.unassigned.filter((r) => r.kbId).map((r) => ({ city: c, r }))));
  if (unassignedAll.length) {
    const state = stateRoot ? readJson(join(stateRoot, REJECTIONS), { version: 1, entries: {} }) : { version: 1, entries: {} };
    const content = await readProse(gql, unassignedAll.map((x) => x.r.path));
    const hashes = new Map(cities.map((c) => [c.concept, sha(c.neighborhoods.map((n) => n.kbId).sort().join('\n'))]));
    for (const { city, r } of unassignedAll) {
      const key = `${sha(content.get(r.path)?.content ?? '')}:${hashes.get(city.concept)}`;
      if (!state.entries[key]) unattached++;
    }
  }
  const context = [
    `Ranked neighborhoods (threshold ${SCORE_THRESHOLD}):`,
    ...ranked.map((r, i) => `${i + 1}. ${r.title} (${r.path}) score ${fmt(r.score)}${r.hard ? ' HARD' : ''}: ${Object.entries(r.signals).map(([k, v]) => `${k} ${fmt(v)}`).join(', ')}`),
    ...cities.map((c) => `${c.concept}: ${c.eligibleCount} eligible, ${c.unassignedCount} unassigned`),
    ...(unattached ? ['', `Unassigned claims without cached decision (attach --apply checks them): ${unattached}`] : []),
    ...(stale.length ? ['', 'Stale member ids (attach --apply prunes them):', ...stale.map((s) => `- ${s.path}: ${s.staleMembers.join(', ')}`)] : []),
    ...(errors.length ? ['', 'Errors for a person (verify fails):', ...errors.map((e) => `- ${e}`)] : []),
    ...(proposals.length ? ['', 'Proposals for a person:', ...proposals] : []),
  ].join('\n');
  if (!due.length && !stale.length && !unattached) return { needed: false, summary: `no neighborhood scores ${SCORE_THRESHOLD} or more`, context };
  const missing = due.filter((r) => r.signals.missing).length;
  const parts = [
    ...(missing ? [`${plural(missing, 'neighborhood')} with no summary yet`] : []),
    ...(due.length > missing ? [`${plural(due.length - missing, 'summarized neighborhood')} to refresh`] : []),
    ...(unattached ? [`${plural(unattached, 'unassigned claim')} to attach`] : []),
    ...(stale.length ? [`${plural(stale.length, 'neighborhood')} with stale member ids`] : []),
  ];
  const hard = due.filter((r) => r.hard).length;
  return { needed: true, summary: `${parts.join(' and ')}${hard ? `, ${hard} with failing or withheld text` : ''}`, context };
}

function errorLines(city) {
  return [
    ...city.errors.duplicates.map((d) => `${d.kbId} is in more than one neighborhood of ${city.concept}: ${d.neighborhoods.join(', ')}`),
    ...city.errors.ambiguous.map((id) => `${id} names more than one assertion in ${city.concept}`),
  ];
}

// ---------------------------------------------------------------- verify

/** kbIds that name more than one assertion anywhere in the vault. */
async function ambiguousIds(gql, ids) {
  const out = new Set();
  for (let i = 0; i < ids.length; i += 150) {
    const chunk = ids.slice(i, i + 150);
    const d = await gql(`{ r: assertion(filters: [{field: "kbId", op: in, values: ${JSON.stringify(chunk)}}], first: 5000) { path kbId } }`);
    const paths = new Map();
    for (const r of d.r) (paths.get(r.kbId) ?? paths.set(r.kbId, new Set()).get(r.kbId)).add(r.path);
    for (const [id, set] of paths) if (set.size > 1) out.add(id);
  }
  return out;
}

/** Concept resolution, unique kbIds and within-concept disjointness are errors; stale member ids
 * are warnings; findings fail through the shared verifier. Lists only failing neighborhoods and
 * findings unless `full`. */
export async function verify(gql, { concept, neighborhood, full = false } = {}) {
  let { notes, cities, orphans } = await core.readAllCities(gql, { concept });
  if (neighborhood) {
    const note = notes.find((n) => n.path === neighborhood);
    if (!note) throw new Error(`no Neighborhood note at ${neighborhood}`);
    cities = cities.filter((c) => c.concept === note.concept).map((c) => ({ ...c, neighborhoods: c.neighborhoods.filter((n) => n.path === neighborhood), warnings: c.warnings.filter((w) => w.path === neighborhood) }));
    orphans = orphans.filter((o) => o.path === neighborhood);
  } else if (concept && !cities.length && !orphans.length) throw new Error(`no Neighborhood notes for ${concept}`);
  const errors = orphans.map((o) => ({ reason: 'concept-unresolved', path: o.path, concept: o.concept }));
  for (const c of cities) {
    for (const d of c.errors.duplicates) if (!neighborhood || d.neighborhoods.includes(neighborhood)) errors.push({ reason: 'duplicate-member', concept: c.concept, ...d });
  }
  const scoped = new Set(cities.flatMap((c) => c.neighborhoods.map((n) => n.path)));
  const ids = [...new Set(notes.filter((n) => scoped.has(n.path)).flatMap((n) => n.members))].sort();
  for (const id of await ambiguousIds(gql, ids)) errors.push({ reason: 'ambiguous-member', kbId: id, neighborhoods: notes.filter((n) => scoped.has(n.path) && n.members.includes(id)).map((n) => n.path) });
  const warnings = cities.flatMap((c) => c.warnings.map((w) => ({ reason: 'stale-members', ...w })));
  const report = cities.flatMap((c) => c.neighborhoods.map((n) => ({ path: n.path, title: n.title, concept: c.concept, findings: [...n.findings, ...(n.textProblem ? [TEXT_PROBLEM(n.textProblem)] : [])] })));
  const failing = report.reduce((k, n) => k + n.findings.filter((f) => !f.ok).length, 0);
  const shown = full ? report : report.map((n) => ({ ...n, findings: n.findings.filter((f) => !f.ok) })).filter((n) => n.findings.length);
  return { ok: !errors.length && failing === 0, errors, warnings, failing, neighborhoods: shown };
}

// ---------------------------------------------------------------- packet

/** Full prose, kind, confidence and validFrom for claims, by path. */
async function readProse(gql, paths) {
  const out = new Map();
  for (let i = 0; i < paths.length; i += 150) {
    const chunk = paths.slice(i, i + 150);
    const d = await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(chunk)}}], first: ${chunk.length}) { path kbId headline kind confidence validFrom provenanceSource content } }`);
    for (const r of d.r) out.set(r.path, { ...r, prose: claimExcerpt(r.content, Infinity) });
  }
  return out;
}

/** One bounded packet per neighborhood to refresh: every one with no summary, plus the top K
 * others at or above the threshold. Client neighborhoods never see restricted claims. */
export async function packets(gql, { top = DEFAULT_TOP, neighborhood } = {}) {
  const { cities } = await core.readAllCities(gql);
  const ranked = rank(cities);
  const where = new Map(cities.flatMap((c) => c.neighborhoods.map((n) => [n.path, { n, city: c }])));
  let selected;
  if (neighborhood) {
    const hit = where.get(neighborhood);
    if (!hit) throw new Error(`no Neighborhood note at ${neighborhood}`);
    selected = [{ path: neighborhood, mode: !hit.n.summary || hit.n.clientWithheld || hit.n.patches >= REWRITE_AFTER_PATCHES ? 'rewrite' : 'patch' }];
  } else {
    const missing = ranked.filter((r) => r.signals.missing).map((r) => ({ path: r.path, mode: 'rewrite' }));
    const due = ranked.filter((r) => !r.signals.missing && r.score >= SCORE_THRESHOLD).slice(0, top)
      .map((r) => ({ path: r.path, mode: where.get(r.path).n.patches >= REWRITE_AFTER_PATCHES || where.get(r.path).n.clientWithheld ? 'rewrite' : 'patch' }));
    selected = [...missing, ...due];
  }
  const out = [];
  for (const pick of selected) {
    const { n, city } = where.get(pick.path);
    const rewrite = pick.mode === 'rewrite';
    const members = new Set(n.memberPaths);
    const client = n.audience === 'client';
    const rows = city.rows.filter((r) => members.has(r.path) && !(client && core.isRestricted(r)));
    const { claims, selection } = pickClaims(rows, { concepts: [city.concept] }, { since: rewrite ? null : n.summarizedAt, limit: 40 });
    const prose = await readProse(gql, claims.map((r) => r.path));
    const packet = {
      neighborhood: { path: n.path, kbId: n.kbId, title: n.title, concept: city.concept, audience: n.audience },
      mode: pick.mode,
      stats: { members: n.memberCount, restricted: n.restrictedCount, kinds: n.kinds, confidence: n.confidence, newSince: n.newSince, editedMembers: n.editedMembers, membershipStale: n.membershipStale, tooBig: n.tooBig },
      text: rewrite ? null : { summary: n.summary, findings: n.findings.map((f) => f.text) },
      failingFindings: n.findings.filter((f) => !f.ok && !f.withheld),
      selection,
      claims: claims.map((r, i) => [prose.get(r.path), i < (selection.changed ?? 0)]).filter(([c]) => c).map(([c, changed]) => ({
        id: c.kbId, path: c.path, headline: c.headline ?? null, kind: c.kind ?? null, confidence: c.confidence ?? null, validFrom: c.validFrom ?? null, source: c.provenanceSource ?? null, prose: c.prose, ...(changed ? { changed: true } : {}),
      })),
    };
    while (JSON.stringify(packet).length > PACKET_BYTES && packet.claims.length) packet.claims.pop();
    packet.claimsIncluded = packet.claims.length;
    out.push(packet);
  }
  return { selected, packets: out };
}

// ---------------------------------------------------------------- note writing

const FRONT = /^---\n([\s\S]*?)\n---(?:\n|$)/;

/** Sets frontmatter keys, leaving every other line as authored. Arrays become block lists. */
export function setFrontmatter(text, values) {
  const m = FRONT.exec(text);
  if (!m) throw new Error('the neighborhood note has no frontmatter');
  const lines = m[1].split('\n');
  for (const [key, value] of Object.entries(values)) {
    const at = lines.findIndex((l) => l.startsWith(`${key}:`));
    if (value === null) {
      if (at < 0) continue;
      let end = at + 1;
      while (end < lines.length && /^(\s|-(\s|$))/.test(lines[end])) end++;
      lines.splice(at, end - at);
      continue;
    }
    const rendered = !Array.isArray(value) ? [`${key}: ${typeof value === 'string' ? JSON.stringify(value) : value}`]
      : value.length ? [`${key}:`, ...value.map((v) => `  - ${JSON.stringify(v)}`)] : [`${key}: []`];
    if (at < 0) { lines.push(...rendered); continue; }
    let end = at + 1;
    while (end < lines.length && /^(\s|-(\s|$))/.test(lines[end])) end++;
    lines.splice(at, end - at, ...rendered);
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

function notePath(root, rel) {
  const baseDir = resolve(root);
  const file = resolve(baseDir, rel);
  if (!file.startsWith(baseDir + sep) || !/^neighborhoods\/.+\.md$/.test(rel)) throw new Error(`${rel} is not a Neighborhood note under neighborhoods/`);
  assertWritableBySourceOwnership(baseDir, rel);
  return file;
}

function writeAtomic(file, text) {
  mkdirSync(dirname(file), { recursive: true });
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, text);
  renameSync(tmp, file);
}

const bullets = (items) => items.map((t) => `- ${t}`).join('\n');
const cleanFindings = (findings) => (findings ?? []).map((f) => (typeof f === 'string' ? f : f.text)).map((t) => String(t ?? '').replace(/\s+/g, ' ').trim()).filter(Boolean);

/** Writes an agent's summary and findings to a Neighborhood note after verifying the findings
 * against its live members. Sets summarizedAt, and patches or rewrittenAt. Never touches
 * concept, members or audience. */
export async function apply(root, gql, { neighborhood, summary, findings, rewrite = false, now = new Date().toISOString() }) {
  if (!neighborhood) throw new Error('--neighborhood is required');
  if (!summary?.trim()) throw new Error('summary is required');
  const items = cleanFindings(findings);
  if (!items.length) throw new Error('at least one finding is required');
  const file = notePath(root, neighborhood);
  const current = (await core.readNeighborhoodNotes(gql)).find((n) => n.path === neighborhood);
  if (!current) throw new Error(`no Neighborhood note at ${neighborhood} in the index`);
  if (!current.concept) throw new Error(`${neighborhood} has no resolved concept; fix it before writing text`);
  const city = await core.readConceptNeighborhoods(gql, current.concept);
  const live = city.neighborhoods.find((n) => n.path === neighborhood);
  const members = new Set(live?.memberPaths ?? []);
  const draft = { ...current, summarizedAt: now, findings: parseAreaBody(`## Findings\n\n${bullets(items)}\n`).findings };
  draft.resolved = await resolveTargets(gql, [draft]);
  draft.cited = [...new Set(Object.values(draft.resolved).filter(Boolean))];
  const checks = verifyFindings(draft, null, await readCitedRows(gql, draft.cited), undefined, { isMember: (r) => members.has(r.path) });
  const restricted = current.audience === 'client' ? await restrictedInSummary(gql, neighborhood, summary) : [];
  const failing = [...checks.filter((c) => !c.ok), ...(restricted.length ? [{ text: summary, ok: false, problems: restricted.map((path) => ({ target: path, path, reason: 'restricted' })), citations: [] }] : [])];
  if (failing.length) return { ok: false, refused: 'findings fail verification', findings: failing };

  let text = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
  text = setFrontmatter(text, rewrite ? { summarizedAt: now, rewrittenAt: now, patches: 0 } : { summarizedAt: now, patches: current.patches + 1 });
  text = setSection(text, 'Summary', summary.trim());
  text = setSection(text, 'Findings', bullets(items));
  if (current.audience === 'client' && linksUnchecked(parseAreaBody(text), text)) return { ok: false, refused: 'findings fail verification', findings: [TEXT_PROBLEM('not-wikilink')] };
  writeAtomic(file, text);
  return { ok: true, neighborhood, summarizedAt: now, mode: rewrite ? 'rewrite' : 'patch', findings: items.length };
}

// ---------------------------------------------------------------- similarity

/** One seed batch of the complete cosine matrix for a city (US3 split). */
const pairQuery = (seeds, n) => `query Pairs($seeds: [String!], $candidates: [String!]) { s: similarNodes(seedNodeIds: $seeds, candidateNodeIds: $candidates, topK: ${Math.max(1, n)}, minScore: -1.0, first: ${Math.min(PAIR_FIRST_MAX, Math.max(1, seeds * n))}) { matches { seedNodeId targetNodeId score } ${SIMILAR_RESULT} } }`;
/** Each seed's on-read group centroids, ranked for all groups so callers can filter by product before taking top-2. */
const groupQuery = (seeds, k) => `query Groups($seeds: [String!], $groups: [SimilarityGroupInput!]) { s: similarNodes(seedNodeIds: $seeds, groups: $groups, topK: ${k}, minScore: -1.0, first: ${Math.min(50000, Math.max(1, seeds * k))}) { matches { seedNodeId groupLabel score margin } ${SIMILAR_RESULT} } }`;

async function pairMatches(gql, nodeIds) {
  const n = nodeIds.length;
  const vectors = { provider: null, model: null, dimensions: null };
  if (!n) return { results: [], vectors };
  const batchSize = Math.max(1, Math.min(SEED_BATCH, Math.floor(PAIR_FIRST_MAX / n)));
  const results = [];
  for (let i = 0; i < n; i += batchSize) {
    const batch = nodeIds.slice(i, i + batchSize);
    const { s } = await gql(pairQuery(batch.length, n), { seeds: batch, candidates: nodeIds });
    for (const k of ['provider', 'model', 'dimensions']) {
      if (s[k] == null) continue;
      if (vectors[k] != null && vectors[k] !== s[k]) throw new Error(`similarNodes batches disagree on ${k}: ${vectors[k]} vs ${s[k]}`);
      vectors[k] = s[k];
    }
    results.push(s);
  }
  return { results, vectors };
}

async function groupMatches(gql, seeds, groups) {
  const bySeed = new Map();
  let unembedded = [];
  const k = Math.max(2, groups.length);
  const batchSize = Math.max(1, Math.min(SEED_BATCH, Math.floor(50000 / k)));
  for (let i = 0; i < seeds.length; i += batchSize) {
    const chunk = seeds.slice(i, i + batchSize);
    const { s } = await gql(groupQuery(chunk.length, k), { seeds: chunk, groups });
    if (s.truncated) throw new Error('similarNodes truncated a group read; narrow the concept');
    unembedded = [...unembedded, ...(s.unembeddedNodeIds ?? [])];
    for (const m of s.matches) (bySeed.get(m.seedNodeId) ?? bySeed.set(m.seedNodeId, []).get(m.seedNodeId)).push(m);
  }
  for (const list of bySeed.values()) list.sort((a, b) => b.score - a.score || (a.groupLabel < b.groupLabel ? -1 : 1));
  return { bySeed, unembedded: new Set(unembedded) };
}

// ---------------------------------------------------------------- attach

function readJson(file, fallback) {
  try { return JSON.parse(readFileSync(file, 'utf8')); } catch { return fallback; }
}

async function checkJev(caller) {
  if (!caller) return { jev: false, jevUnavailable: null };
  try {
    const cred = await caller.checkJevCredentials();
    if (cred?.configured) return { jev: true, jevUnavailable: null };
    return { jev: false, jevUnavailable: cred?.hint || cred?.reason || cred?.error || 'Jev credentials are not configured' };
  } catch (err) {
    return { jev: false, jevUnavailable: err?.message || 'Jev credential check failed' };
  }
}

const BELONGS = noul('Does the claim fit the neighborhood: the same topic or subtopic as its title, summary and sample claims, so a reader of the neighborhood would expect to find it there?');

/** Prunes stale member ids, then attaches unassigned eligible claims of split concepts (US3):
 * below the floor stays unassigned; at or above the auto band with a clear margin attaches; the
 * gray band asks Jev about the top two and attaches at 0.55 or more, or stays unassigned without
 * Jev. Each decision not to attach is remembered by (claim content, concept neighborhood set),
 * so a claim is reconsidered only when its text or the concept's neighborhoods change. */
export async function attach(root, gql, { concept, apply: write = false, caller = null, stateRoot = root, now = new Date().toISOString() } = {}) {
  const { cities } = await core.readAllCities(gql, { concept, memberSelection: WITH_NODE });
  if (concept && !cities.length) throw new Error(`${concept} has no neighborhoods yet; run propose-split first`);
  const stateFile = join(stateRoot, REJECTIONS);
  const state = readJson(stateFile, { version: 1, entries: {} });
  const { jev, jevUnavailable } = await checkJev(caller);
  const membersOf = new Map(cities.flatMap((c) => c.notes.map((n) => [n.path, n.members])));
  const beforeText = new Map();
  if (write) {
    for (const c of cities) {
      for (const n of c.notes) {
        if (typeof n.content === 'string') beforeText.set(n.path, n.content.replace(/\r\n?/g, '\n'));
        else {
          const f = notePath(root, n.path);
          if (existsSync(f)) beforeText.set(n.path, readFileSync(f, 'utf8').replace(/\r\n?/g, '\n'));
        }
      }
    }
  }
  const touched = new Set();
  const clearedSummary = new Set();
  const report = [];
  for (const city of cities) {
    const entry = { concept: city.concept, pruned: [], attached: [], rejected: [], remembered: 0, unembedded: [], unscreened: [] };
    report.push(entry);
    if (city.errors.duplicates.length || city.errors.ambiguous.length) { entry.skipped = 'member errors; run verify and fix them first'; continue; }
    const notes = new Map(city.notes.map((n) => [n.path, n]));
    const rowsByKbId = new Map(city.rows.filter((r) => r.kbId).map((r) => [r.kbId, r]));
    for (const n of city.neighborhoods) {
      if (!n.staleMembers.length) continue;
      const drop = new Set(n.staleMembers);
      membersOf.set(n.path, membersOf.get(n.path).filter((id) => !drop.has(id)));
      entry.pruned.push({ neighborhood: n.path, removed: n.staleMembers });
      touched.add(n.path);
      // If pruning removes a restricted member or touches a client-withheld neighborhood, clear its old summary so tainted prose cannot reappear before refresh.
      if (n.audience === 'client' && (n.clientWithheld || n.staleMembers.some((id) => core.isRestricted(rowsByKbId.get(id))))) {
        clearedSummary.add(n.path);
      }
    }
    const setHash = sha(city.neighborhoods.map((n) => n.kbId).sort().join('\n'));
    const rawCandidates = city.unassigned.filter((r) => r.kbId && r.nodeId);
    const vaultAmbiguous = rawCandidates.length ? await ambiguousIds(gql, [...new Set(rawCandidates.map((r) => r.kbId))]) : new Set();
    if (vaultAmbiguous.size) entry.ambiguous = [...vaultAmbiguous].sort();
    const candidates = rawCandidates.filter((r) => !vaultAmbiguous.has(r.kbId));
    const content = await readProse(gql, candidates.map((r) => r.path));
    const keyOf = (r) => `${sha(content.get(r.path)?.content ?? '')}:${setHash}`;
    const todo = candidates.filter((r) => { const e = state.entries[keyOf(r)]; return !e || (e.reason === 'gray-unscreened' && jev); });
    entry.remembered = candidates.length - todo.length;
    const rowsByPath = new Map(city.rows.map((r) => [r.path, r]));
    const byLabel = new Map(city.neighborhoods.map((n) => [n.kbId, n]));
    // Frozen for the batch: accepted members only; a client centroid leaves restricted claims out.
    const groups = city.neighborhoods.map((n) => ({
      label: n.kbId,
      memberNodeIds: n.memberPaths.map((p) => rowsByPath.get(p)).filter((r) => r?.nodeId && !(n.audience === 'client' && core.isRestricted(r))).map((r) => r.nodeId),
    })).filter((g) => g.memberNodeIds.length);
    if (!todo.length || !groups.length) continue;
    let bySeed;
    // Without stored vectors the concept still gets its pruning; attachment waits for a later run.
    try { ({ bySeed } = await groupMatches(gql, todo.map((r) => r.nodeId), groups)); } catch (err) { entry.vectorError = err.message; continue; }
    const reject = (r, reason, extra = {}) => {
      state.entries[keyOf(r)] = { kbId: r.kbId, concept: city.concept, reason, at: now };
      entry.rejected.push({ kbId: r.kbId, reason, ...extra });
    };
    const attachTo = (r, n, extra) => {
      membersOf.set(n.path, [...membersOf.get(n.path), r.kbId]);
      touched.add(n.path);
      entry.attached.push({ kbId: r.kbId, neighborhood: n.path, ...extra });
    };
    const gray = [];
    for (const r of todo) {
      const rawTop = bySeed.get(r.nodeId);
      if (!rawTop?.length) { entry.unembedded.push(r.kbId); continue; }
      // Filter product-compatible groups before picking the top two and computing margin.
      const compat = rawTop.filter((m) => core.inProducts(r, byLabel.get(m.groupLabel).products));
      if (!compat.length) { reject(r, 'product-scope', { score: round2(rawTop[0].score), margin: null }); continue; }
      const margin = compat.length >= 2 ? compat[0].score - compat[1].score : null;
      const best = { ...compat[0], margin };
      const extra = { score: round2(best.score), margin: margin === null ? null : round2(margin) };
      const band = core.attachBand(best);
      if (band === 'attach') attachTo(r, byLabel.get(best.groupLabel), { ...extra, via: 'cosine' });
      else if (band === 'below') reject(r, 'below-floor', extra);
      else if (!jev) { reject(r, 'gray-unscreened', extra); entry.unscreened.push(r.kbId); }
      else gray.push({ r, top: compat.slice(0, 2), extra });
    }
    if (gray.length) {
      const items = gray.flatMap(({ r, top }) => top.map((m) => {
        const n = byLabel.get(m.groupLabel);
        const note = notes.get(n.path);
        const sample = n.memberPaths.slice(0, 12).map((p) => rowsByPath.get(p)).filter((x) => x && !(n.audience === 'client' && core.isRestricted(x))).map((x) => x.headline).filter(Boolean);
        return { id: `${r.kbId}|${m.groupLabel}`, state: { neighborhood: { title: n.title, summary: note.summary, sampleClaims: sample }, claim: { headline: r.headline ?? null, prose: content.get(r.path)?.prose ?? null } }, questions: { belongs_to_neighborhood: BELONGS } };
      }));
      const answers = await caller.evaluate({ stage: 'attach', items });
      for (const { r, top, extra } of gray) {
        const scored = top.map((m) => ({ m, p: answers.get(`${r.kbId}|${m.groupLabel}`)?.belongs_to_neighborhood?.noul })).filter((x) => typeof x.p === 'number');
        if (scored.length < top.length) continue; // unanswered: decided on a later run
        const pick = scored.filter((x) => x.p >= core.ATTACH.jev).sort((a, b) => b.p - a.p || b.m.score - a.m.score)[0];
        if (pick) attachTo(r, byLabel.get(pick.m.groupLabel), { ...extra, via: 'jev', jev: round2(pick.p) });
        else reject(r, 'jev-no', { ...extra, jev: round2(Math.max(...scored.map((x) => x.p))) });
      }
    }
  }
  const before = new Map(cities.flatMap((c) => c.notes.map((n) => [n.path, n.members])));
  const changes = [...touched].sort().map((path) => ({ path, members: [...new Set(membersOf.get(path))].sort() }))
    .filter((c) => JSON.stringify(c.members) !== JSON.stringify(before.get(c.path)));
  if (write) {
    // Re-read every target file before writing any of them so overlapping or unindexed edits cannot be silently overwritten.
    const planned = changes.map((c) => {
      const file = notePath(root, c.path);
      const text = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
      const expected = beforeText.get(c.path);
      if (expected != null && text !== expected) {
        throw new Error(`concurrent edit in ${c.path}; rerun attach after re-indexing`);
      }
      return { c, file, text };
    });
    for (const { c, file, text: rawText } of planned) {
      let text = rawText;
      const fm = { members: c.members, membershipUpdatedAt: now };
      if (clearedSummary.has(c.path)) {
        fm.summarizedAt = null;
        text = setSection(setSection(text, 'Summary', ''), 'Findings', '');
      }
      writeAtomic(file, setFrontmatter(text, fm));
    }
    writeAtomic(stateFile, `${JSON.stringify(state, null, 1)}\n`);
  }
  return { applied: write, jev, ...(jevUnavailable ? { jevUnavailable } : {}), changed: changes.map((c) => c.path), concepts: report, ...(caller ? { spend: caller.spend() } : {}) };
}

// ---------------------------------------------------------------- propose-split

const slugify = (s) => String(s ?? '').toLowerCase().normalize('NFKD').replace(/[̀-ͯ]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 60);

const COHERENT = noul('Does this claim belong with the other claims in the group: the same topic or subtopic, not an outlier that only shares words?');
const GROUNDED = noul('Is every statement in the finding directly supported by the cited claims, keeping their hedging (hypotheses and guesses stay hedged)?');
const NAME_SCHEMA = {
  type: 'object',
  properties: {
    title: { type: 'string', description: '2 to 5 words naming the shared subtopic' },
    summary: { type: 'string', description: '2 to 4 sentences synthesizing facts, goals, decisions, risks and open questions together' },
    findings: { type: 'array', items: { type: 'string' }, description: '3 to 5 one-sentence findings, each citing claims by their [[assertions/...]] link' },
  },
  required: ['title', 'summary', 'findings'],
};

function namePrompt(conceptName, claims) {
  return [
    `These claims form one neighborhood of the knowledge-base concept "${conceptName}". Name the neighborhood and summarize it.`,
    '- title: 2 to 5 plain words naming what the claims share.',
    '- summary: 2 to 4 sentences synthesizing the facts, goals, decisions, risks and open questions together. Keep hypothesis and guess hedging: never state a hypothesis or guess as fact.',
    '- findings: 3 to 5 sentences. Each cites one or more of the claims below by its exact link, such as [[assertions/a-1]], and says only what those claims support.',
    '',
    ...claims.map((c) => `### ${c.link}\nkind: ${c.kind ?? 'unknown'} · confidence: ${c.confidence ?? 'unknown'} · validFrom: ${c.validFrom ?? 'unknown'}\n${c.headline ?? ''}\n\n${c.prose ?? ''}\n`),
  ].join('\n');
}

const linkOf = (path) => `[[${String(path).replace(/\.md$/i, '')}]]`;

/** Keeps findings whose every citation names a member of `allowed` (paths). */
function citedMembers(findings, allowed) {
  const byStem = new Map();
  for (const p of allowed) { byStem.set(p.replace(/\.md$/i, ''), p); byStem.set(base(p), byStem.has(base(p)) ? null : p); }
  return findings.map((text) => {
    const targets = parseAreaBody(`## Findings\n\n- ${text}\n`).findings[0]?.targets ?? [];
    const paths = targets.map((t) => byStem.get(t.replace(/\.md$/i, '')) ?? null);
    return { text, paths, ok: targets.length > 0 && paths.every(Boolean) };
  });
}

function proposalMarkdown(p) {
  const warningSummary = p.warningCount ? `; ${plural(p.warningCount, 'warning')}` : '';
  const lines = [`# Neighborhood proposal: ${p.concept}`, '', `${p.eligible} eligible claims, ${p.embedded} embedded; ${p.neighborhoods.length} neighborhoods; ${p.unassigned.length} left unassigned${warningSummary}.`, ''];
  if (p.jevUnavailable) lines.push(`> Jev unavailable (${p.jevUnavailable}); coherence and grounding were not screened.`, '');
  for (const n of p.neighborhoods) {
    lines.push(`## ${n.title} (${n.members.length})`, '', `\`${n.id}\` → \`${n.path}\``, '');
    if (n.warnings?.length) lines.push(`Warnings: ${n.warnings.join(', ')}`, '');
    lines.push(n.summary ?? '_No summary drafted._', '', ...n.findings.map((f) => `- ${f}`), '');
    if (n.outliers.length) lines.push(`Outliers moved to unassigned: ${n.outliers.join(', ')}`, '');
    lines.push(`Members: ${n.members.join(', ')}`, '');
  }
  if (p.unembedded.length) lines.push(`Unembedded (left unassigned): ${p.unembedded.join(', ')}`, '');
  return `${lines.join('\n')}\n`;
}

function noteText({ id, title, concept, members, audience, summary, findings, now }) {
  const front = [`id: ${id}`, `title: ${JSON.stringify(title)}`, `concept: ${JSON.stringify(linkOf(concept))}`, 'members:', ...members.map((m) => `  - ${JSON.stringify(m)}`), `audience: ${audience}`, `membershipUpdatedAt: ${JSON.stringify(now)}`];
  if (summary) front.push(`summarizedAt: ${JSON.stringify(now)}`, `rewrittenAt: ${JSON.stringify(now)}`, 'patches: 0');
  const body = summary ? `\n## Summary\n\n${summary}\n\n## Findings\n\n${bullets(findings)}\n` : '\n## Summary\n\n## Findings\n';
  return `---\n${front.join('\n')}\n---\n${body}`;
}

/** Applies a previously written proposal JSON verbatim at zero model calls after verifying
 * against the live index that nothing drifted and no target file exists. */
async function applyProposalFrom(root, gql, { concept = null, from }) {
  const proposal = JSON.parse(readFileSync(resolve(from), 'utf8'));
  if (Array.isArray(proposal)) throw new Error(`--from applies to a single concept only (${from} contains an array)`);
  if (!proposal || typeof proposal !== 'object' || typeof proposal.concept !== 'string' || !proposal.concept || !Array.isArray(proposal.neighborhoods)) {
    throw new Error(`invalid proposal file ${from}: expected an object with concept and neighborhoods`);
  }
  const targetConcept = concept || proposal.concept;
  const conflicts = [];
  // Stamping notes with the proposal's time lets the usual freshness check flag members edited
  // or newly restricted since review (and withhold a client summary), instead of hiding them.
  const proposedAt = proposal.proposedAt;
  if (typeof proposedAt !== 'string' || Number.isNaN(Date.parse(proposedAt))) conflicts.push('proposal has no proposedAt; rerun propose-split --out to make a new proposal');
  if (concept && proposal.concept !== concept) {
    conflicts.push(`concept mismatch: proposal is for ${proposal.concept}, --concept is ${concept}`);
  }
  let city = null;
  try {
    city = await core.readConceptNeighborhoods(gql, targetConcept);
  } catch (err) {
    conflicts.push(err.message);
  }
  if (!proposal.neighborhoods.length) conflicts.push('proposal contains no neighborhoods');

  let liveConceptId = null;
  const unassignedByKbId = new Map();
  if (city) {
    if (city.split) conflicts.push(`${targetConcept} already has ${plural(city.neighborhoods.length, 'neighborhood')}`);
    liveConceptId = core.conceptStableId(city.conceptRow);
    if (proposal.conceptId !== liveConceptId) {
      conflicts.push(`conceptId mismatch: proposal has ${proposal.conceptId ?? '(none)'}, live concept has ${liveConceptId}`);
    }
    if (city.errors.ambiguous.length) {
      conflicts.push(`ambiguous kbIds in ${targetConcept}: ${city.errors.ambiguous.join(', ')}`);
    }
    const allMemberIds = [...new Set(proposal.neighborhoods.flatMap((n) => (Array.isArray(n?.members) ? n.members : [])).filter((id) => typeof id === 'string' && id))];
    const vaultAmbiguous = allMemberIds.length ? await ambiguousIds(gql, allMemberIds) : new Set();
    if (vaultAmbiguous.size) conflicts.push(`ambiguous kbIds in the vault: ${[...vaultAmbiguous].sort().join(', ')}`);
    const localAmbiguous = new Set(city.errors.ambiguous);
    for (const r of city.unassigned) {
      if (r.kbId && !localAmbiguous.has(r.kbId) && !vaultAmbiguous.has(r.kbId)) unassignedByKbId.set(r.kbId, r);
    }
  }

  const digestChecks = [];
  const seenPaths = new Set();
  const seenIds = new Set();
  const seenMembers = new Map();
  const planned = [];
  for (const [i, n] of proposal.neighborhoods.entries()) {
    const label = n?.path || n?.id || `neighborhood #${i + 1}`;
    let file = null;
    if (!n?.path || typeof n.path !== 'string') {
      conflicts.push(`${label}: missing path`);
    } else {
      const dir = `neighborhoods/${base(targetConcept)}/`;
      if (!n.path.startsWith(dir) || !/^[a-z0-9-]+\.md$/.test(n.path.slice(dir.length))) conflicts.push(`${label}: path must be ${dir}<slug>.md`);
      if (seenPaths.has(n.path)) conflicts.push(`duplicate target path in proposal: ${n.path}`);
      seenPaths.add(n.path);
      try {
        file = notePath(root, n.path);
        if (existsSync(file)) conflicts.push(`target file already exists: ${n.path}`);
      } catch (err) {
        conflicts.push(err.message);
      }
    }
    if (!n?.id || typeof n.id !== 'string') {
      conflicts.push(`${label}: missing id`);
    } else if (seenIds.has(n.id)) {
      conflicts.push(`duplicate neighborhood id in proposal: ${n.id}`);
    } else {
      seenIds.add(n.id);
    }
    if (!n?.title || typeof n.title !== 'string' || !n.title.trim()) {
      conflicts.push(`${label}: missing title`);
    }
    const members = Array.isArray(n?.members) ? n.members.filter((m) => typeof m === 'string' && m) : [];
    if (!members.length || members.length !== (n?.members?.length ?? 0)) {
      conflicts.push(`${label}: members must be a non-empty list of kbIds`);
    }
    const localSeen = new Set();
    const memberRows = [];
    for (const kbId of members) {
      if (localSeen.has(kbId)) {
        conflicts.push(`${label}: duplicate member ${kbId}`);
        continue;
      }
      localSeen.add(kbId);
      if (seenMembers.has(kbId)) {
        conflicts.push(`member ${kbId} appears in more than one neighborhood (${seenMembers.get(kbId)}, ${label})`);
        continue;
      }
      seenMembers.set(kbId, label);
      if (city) {
        const row = unassignedByKbId.get(kbId);
        if (!row) conflicts.push(`${label}: member ${kbId} is not an eligible unassigned claim of ${targetConcept}`);
        else memberRows.push(row);
      }
    }
    if (city && memberRows.length) {
      // Summaries are drafted from visible claims only, so a claim restricted since review could
      // have shaped client prose; refuse rather than rely on updatedAt to withhold it.
      const wasRestricted = new Set(Array.isArray(n.restrictedMembers) ? n.restrictedMembers : []);
      if (!Array.isArray(n.restrictedMembers)) conflicts.push(`${label}: proposal has no restrictedMembers; rerun propose-split --out to make a new proposal`);
      else for (const r of memberRows) if (core.isRestricted(r) && !wasRestricted.has(r.kbId)) conflicts.push(`${label}: member ${r.kbId} became restricted after review`);
      if (!n.memberDigests || typeof n.memberDigests !== 'object') conflicts.push(`${label}: proposal has no memberDigests; rerun propose-split --out to make a new proposal`);
      else digestChecks.push(...memberRows.map((r) => ({ label, row: r, want: n.memberDigests[r.kbId] })));
      const liveId = await core.neighborhoodId(liveConceptId, memberRows);
      if (liveId !== n.id) {
        conflicts.push(`${label}: neighborhood id mismatch (proposal has ${n.id}, recomputed ${liveId})`);
      }
    }
    try {
      const text = noteText({
        id: n.id, title: n.title, concept: targetConcept, members: [...members].sort(),
        audience: n.audience === 'team' ? 'team' : 'client',
        summary: n.summary == null ? null : String(n.summary), findings: cleanFindings(n.findings), now: proposedAt,
      });
      planned.push({ file, text });
    } catch (err) {
      conflicts.push(`${label}: ${err.message}`);
    }
  }

  // The summary was drafted from each member's content at proposal time; any edit since refuses.
  if (digestChecks.length) {
    const live = await readProse(gql, digestChecks.map((c) => c.row.path));
    // Path is part of the digest: saved findings cite members by path, so a move breaks them.
    for (const { label, row, want } of digestChecks) if (sha(`${row.path}\0${live.get(row.path)?.content ?? ''}`) !== want) conflicts.push(`${label}: member ${row.kbId} was edited or moved after review`);
  }
  if (conflicts.length) {
    throw new Error(`refused to apply proposal ${from} (${plural(conflicts.length, 'conflict')}):\n- ${conflicts.join('\n- ')}`);
  }

  for (const { file, text } of planned) writeAtomic(file, text);
  const result = {
    ...proposal,
    concept: targetConcept,
    applied: true,
    appliedFrom: from,
    spend: { usd: 0, jevTokens: 0, llmInputTokens: 0, llmOutputTokens: 0, calls: 0, cached: 0 },
  };
  return result;
}

/** Proposes a split of one dense concept into neighborhoods (US3): stored-vector Ward clusters,
 * Jev coherence vetting, a model-drafted name, summary and findings from full claim prose, Jev
 * grounding and deterministic citation checks. Writes notes only with `apply`; with `from`,
 * applies a reviewed proposal JSON verbatim without clustering or model calls. */
export async function proposeSplit(root, gql, { concept, apply: write = false, from = null, force = false, caller = null, out = null, now = new Date().toISOString() }) {
  if (from) {
    if (!write) throw new Error('--from requires --apply');
    if (out) throw new Error('--out is not used with --from; the reviewed proposal is the record');
    return applyProposalFrom(root, gql, { concept: concept ?? null, from });
  }
  if (!concept) throw new Error('--concept is required');
  const city = await core.readConceptNeighborhoods(gql, concept, { memberSelection: WITH_NODE });
  if (city.split) throw new Error(`${concept} already has ${plural(city.neighborhoods.length, 'neighborhood')}; attach new claims with attach`);
  if (city.errors.ambiguous.length) throw new Error(`kbIds name more than one claim in ${concept}: ${city.errors.ambiguous.join(', ')}`);
  const pool = city.unassigned.filter((r) => r.kbId && r.nodeId).sort((a, b) => (a.kbId < b.kbId ? -1 : 1));
  const vaultAmbiguous = pool.length ? await ambiguousIds(gql, [...new Set(pool.map((r) => r.kbId))]) : new Set();
  if (vaultAmbiguous.size) throw new Error(`kbIds name more than one claim in the vault: ${[...vaultAmbiguous].sort().join(', ')}`);
  const idless = city.unassigned.filter((r) => !r.kbId || !r.nodeId).map((r) => r.path);
  if (pool.length > core.SPLIT_MAX) throw new Error(`${concept} has ${pool.length} eligible claims; one split handles at most ${core.SPLIT_MAX}. Pre-split the concept into narrower concepts first`);
  if (pool.length <= core.SPLIT_MIN && !force) throw new Error(`${concept} has ${pool.length} eligible claims; a split needs more than ${core.SPLIT_MIN} (pass --force to split anyway)`);
  const byNode = new Map(pool.map((r) => [r.nodeId, r]));
  const nodeIds = pool.map((r) => r.nodeId);
  const { results: pairResults, vectors } = await pairMatches(gql, nodeIds);
  const { kept, unembedded, cos } = core.pairMatrix(nodeIds, pairResults);
  let clusters = core.wardClusters(kept.length, cos).map((c) => c.map((i) => byNode.get(kept[i])));
  const prose = await readProse(gql, pool.map((r) => r.path));
  const conceptName = city.conceptRow.name || base(concept);
  const { jev, jevUnavailable } = await checkJev(caller);

  const outliersOf = new Map();
  if (jev) {
    const items = clusters.flatMap((c, k) => c.map((r) => ({
      id: `${k}|${r.kbId}`,
      state: { group: c.filter((x) => x !== r).slice(0, 25).map((x) => x.headline).filter(Boolean), claim: { headline: r.headline ?? null, prose: prose.get(r.path)?.prose ?? null } },
      questions: { coherent: COHERENT },
    })));
    const answers = await caller.evaluate({ stage: 'split-coherence', items });
    clusters = clusters.map((c, k) => {
      // Fail closed on missing Jev answers so unchecked claims never enter a Jev-vetted proposal.
      const out_ = c.filter((r) => (answers.get(`${k}|${r.kbId}`)?.coherent?.noul ?? 0) < core.ATTACH.jev);
      outliersOf.set(k, out_.map((r) => r.kbId));
      return c.filter((r) => !out_.includes(r));
    });
  }

  const conceptId = core.conceptStableId(city.conceptRow);
  const slugs = new Set();
  const neighborhoods = [];
  for (const [k, c] of clusters.entries()) {
    if (!c.length) continue;
    // A client neighborhood is named and summarized only from claims a client may read.
    const visible = c.filter((r) => !core.isRestricted(r));
    const fallbackTitle = `${conceptName} ${k + 1}`;
    let title = fallbackTitle;
    let summary = null;
    let findings = [];
    const dropped = [];
    const warnings = [];
    if (!visible.length) warnings.push('no-visible-claims');
    if (caller && visible.length) {
      const claims = visible.map((r) => ({ link: linkOf(r.path), ...prose.get(r.path) }));
      const { output } = await caller.generate({ stage: 'split-name', prompt: namePrompt(conceptName, claims), schema: NAME_SCHEMA });
      title = String(output?.title ?? '').trim() || fallbackTitle;
      summary = String(output?.summary ?? '').trim() || null;
      let checked = citedMembers(cleanFindings(output?.findings), visible.map((r) => r.path));
      dropped.push(...checked.filter((f) => !f.ok).map((f) => ({ text: f.text, reason: 'citation' })));
      checked = checked.filter((f) => f.ok);
      if (jev && checked.length) {
        const answers = await caller.evaluate({ stage: 'split-grounding', items: checked.map((f, i) => ({ id: String(i), state: { finding: f.text, citedClaims: f.paths.map((p) => prose.get(p)?.prose ?? '') }, questions: { grounded: GROUNDED } })) });
        const grounded = (i) => (answers.get(String(i))?.grounded?.noul ?? 0) >= core.ATTACH.jev;
        dropped.push(...checked.filter((_, i) => !grounded(i)).map((f) => ({ text: f.text, reason: 'grounding' })));
        checked = checked.filter((_, i) => grounded(i));
      }
      findings = checked.map((f) => f.text);
      if (!findings.length) {
        if (summary) warnings.push('summary-withheld');
        summary = null;
      }
    }
    if (title === fallbackTitle) warnings.push('unnamed');
    const id = await core.neighborhoodId(conceptId, c);
    let slug = slugify(title) || id;
    while (slugs.has(slug)) slug = `${slug}-${id.slice(5, 9)}`;
    slugs.add(slug);
    neighborhoods.push({ id, title, path: `neighborhoods/${base(concept)}/${slug}.md`, members: c.map((r) => r.kbId).sort(), restricted: c.length - visible.length, restrictedMembers: c.filter(core.isRestricted).map((r) => r.kbId).sort(), memberDigests: Object.fromEntries(c.map((r) => [r.kbId, sha(`${r.path}\0${prose.get(r.path)?.content ?? ''}`)])), summary, findings, dropped, outliers: outliersOf.get(k) ?? [], warnings });
  }
  const assignedIds = new Set(neighborhoods.flatMap((n) => n.members));
  const warningCount = neighborhoods.reduce((sum, n) => sum + n.warnings.length, 0);
  const proposal = {
    concept, conceptId, proposedAt: now, eligible: city.eligibleCount, embedded: kept.length,
    unembedded: unembedded.map((id) => byNode.get(id).kbId),
    unassigned: [...pool.filter((r) => !assignedIds.has(r.kbId)).map((r) => r.kbId), ...idless],
    vectors,
    jev,
    ...(jevUnavailable ? { jevUnavailable } : {}),
    warningCount,
    neighborhoods,
    ...(caller ? { spend: caller.spend() } : {}),
    applied: false,
  };
  if (write) {
    for (const n of neighborhoods) {
      const file = notePath(root, n.path);
      if (existsSync(file)) throw new Error(`${n.path} already exists; nothing was written past it`);
      writeAtomic(file, noteText({ ...n, concept, audience: 'client', now }));
    }
    proposal.applied = true;
  }
  if (out) {
    writeAtomic(resolve(out), `${JSON.stringify(proposal, null, 2)}\n`);
    writeAtomic(resolve(`${out.replace(/\.json$/i, '')}.md`), proposalMarkdown(proposal));
  }
  return proposal;
}

// ---------------------------------------------------------------- CLI

function readStdin() {
  try { return readFileSync(0, 'utf8'); } catch { return ''; }
}

const USAGE = 'usage: neighborhoods.mjs <propose-split|attach|check|packet|apply|verify> [--concept PATH] [--neighborhood PATH] [--apply] [--from FILE] [--force] [--budget USD] [--out FILE] [--top K] [--input FILE|JSON] [--rewrite] [--full] [--baseline FILE]';

/** One line per error and failing finding of a verify report. */
export const verifyFailures = (report) => [
  ...report.errors.map((e) => `${e.reason}: ${[e.path, e.concept, e.kbId, ...(e.neighborhoods ?? [])].filter(Boolean).join(' ')}`),
  ...findingFailures(report.neighborhoods),
];

const COMMANDS = new Set(['check', 'verify', 'packet', 'apply', 'attach', 'propose-split']);

const isMain = process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;
if (isMain && !askedForHelp(import.meta.url)) {
  try {
    const { positionals, values } = parseArgs({
      allowPositionals: true,
      options: {
        concept: { type: 'string', multiple: true }, neighborhood: { type: 'string' }, apply: { type: 'boolean' }, from: { type: 'string' }, force: { type: 'boolean' }, budget: { type: 'string' }, out: { type: 'string' },
        top: { type: 'string' }, input: { type: 'string' }, baseline: { type: 'string' }, rewrite: { type: 'boolean' }, full: { type: 'boolean' }, stdin: { type: 'boolean' },
      },
    });
    const opts = { ...(values.stdin ? JSON.parse(readStdin() || '{}') : {}), ...values };
    const concepts = opts.concept == null ? [] : Array.isArray(opts.concept) ? opts.concept : [opts.concept];
    const root = process.cwd();
    const main = process.env.RZM_TASK_MAIN_CHECKOUT || root;
    const command = positionals[0];
    if (!COMMANDS.has(command)) throw new Error(USAGE);
    const rzm = resolveRzm(root);
    process.stderr.write(`using rzm: ${rzm}\n`);
    // Detached preflight `check` reads the main checkout; commands in a prompt worktree read the edited checkout.
    const gql = rzmQuery(command === 'check' ? main : root, rzm);
    const modelCaller = () => makeModelCaller({
      clients: rzmModelClients(rzm, { cwd: root }),
      cacheDir: join(main, MODEL_CACHE),
      budgetUsd: parseBudget(opts.budget, null),
      promptVersion: PROMPT_VERSION,
      progress: (line) => process.stderr.write(`${line}\n`),
    });
    let out;
    if (command === 'check') out = await check(gql, { stateRoot: main });
    else if (command === 'verify') {
      if (concepts.length > 1) throw new Error('verify accepts at most one --concept');
      const judged = judge(await verify(gql, { concept: concepts[0], neighborhood: opts.neighborhood, full: Boolean(opts.full) }), verifyFailures, opts.baseline);
      out = judged.report;
      if (!out.ok) process.exitCode = 1;
      if (!out.ok || opts.baseline) process.stderr.write(judged.summary);
    } else if (command === 'packet') out = await packets(gql, { top: opts.top ? Number(opts.top) : DEFAULT_TOP, neighborhood: opts.neighborhood });
    else if (command === 'apply') {
      const raw = String(opts.input ?? '').trim();
      if (!raw) throw new Error('--input <file or JSON> is required');
      const input = JSON.parse(raw.startsWith('{') ? raw : readFileSync(resolve(raw), 'utf8'));
      out = await apply(root, gql, { neighborhood: opts.neighborhood ?? input.neighborhood, summary: input.summary, findings: input.findings, rewrite: Boolean(opts.rewrite ?? input.rewrite) });
      if (!out.ok) process.exitCode = 1;
    } else if (command === 'attach') {
      if (concepts.length > 1) throw new Error('attach accepts at most one --concept');
      out = await attach(root, gql, { concept: concepts[0], apply: Boolean(opts.apply), caller: modelCaller(), stateRoot: main });
    } else if (command === 'propose-split') {
      if (opts.from) {
        if (concepts.length > 1) throw new Error('--from applies to a single concept only');
        out = await proposeSplit(root, gql, {
          concept: concepts[0],
          apply: Boolean(opts.apply),
          from: opts.from,
          force: Boolean(opts.force),
          caller: null,
          out: opts.out ?? null,
        });
      } else {
        if (!concepts.length) throw new Error('--concept is required');
        if (opts.apply) {
          process.stderr.write('warning: propose-split --apply without --from re-proposes against the live index and may drift or spend; prefer --out <file> then --apply --from <file>\n');
        }
        const caller = modelCaller();
        if (concepts.length === 1) {
          out = await proposeSplit(root, gql, {
            concept: concepts[0],
            apply: Boolean(opts.apply),
            force: Boolean(opts.force),
            caller,
            out: opts.out ?? null,
          });
        } else {
          const results = [];
          for (const concept of concepts) {
            results.push(await proposeSplit(root, gql, {
              concept,
              apply: Boolean(opts.apply),
              force: Boolean(opts.force),
              caller,
              out: null,
            }));
          }
          out = results;
          if (opts.out) {
            writeAtomic(resolve(opts.out), `${JSON.stringify(results, null, 2)}\n`);
            writeAtomic(resolve(`${opts.out.replace(/\.json$/i, '')}.md`), results.map(proposalMarkdown).join('\n'));
          }
        }
      }
    } else throw new Error(USAGE);
    process.stdout.write(`${JSON.stringify(out, null, command === 'check' ? 0 : 2)}\n`);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exitCode = 1;
  }
}
