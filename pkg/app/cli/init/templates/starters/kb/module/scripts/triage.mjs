#!/usr/bin/env node
/**
 * Read-only triage reports for the kb starter (SPEC-0146 US5). Never writes a vault note: it
 * reads the index through `rzm ontology query` (`similarNodes` for stored vectors) and asks Jev
 * and at most one naming call through lib/model-calls.mjs.
 *
 *   triage.mjs unfiled [--limit N] [--budget USD] [--out FILE] [--json]
 *       Stage A: unfiled assertions -> existing Concepts (blend_30_70 centroids + tiny-Concept
 *       lexical boost, Jev belongs_to_concept, high/medium tiers). Stage B: Concepts with no
 *       Area -> Areas (Jev belongs_to_area). Stage C: the rest -> average-linkage clusters,
 *       Jev coherent/durable, one bounded naming call for new Concepts or Areas.
 *   triage.mjs hygiene (--concept PATH | --since ISO | --by-concept) [--budget USD] [--out FILE] [--json]
 *       Candidate pairs above kind-aware floors, minus already-linked pairs, scored by Jev
 *       (redundant, supersedes, contradicts, resolves_question).
 *
 * Without Jev credentials both commands report embedding-only shortlists marked unscreened and
 * make no model calls. Run from the repository root; $RZM picks the binary.
 */
import { existsSync, lstatSync, mkdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import { claimExcerpt, rzmQuery } from './areas.mjs';
import { isSuperseded, isWithdrawn } from './lib/areas-core.mjs';
import { askedForHelp } from './lib/help.mjs';
import * as core from './lib/triage-core.mjs';

export const PROMPT_VERSION = 'kb-triage-v1';
const JEV = 'jev-latest';
const NAMING = { provider: 'claude', model: 'sonnet', effort: 'low' };
const PAGE = 5000;
const TEXT = 800;

const q = (instructions) => ({ type: 'noul', instructions });
export const QUESTIONS = {
  concept: {
    belongs_to_concept: q('Does this claim belong under this concept? Answer yes when the concept is a main or genuine secondary subject of the claim, so a reader browsing the concept should see it.'),
  },
  area: {
    belongs_to_area: q("Does this concept belong inside this area? Judge by subject matter: yes when the concept's subject is a subtopic of the area's subject, no when the area only mentions it in passing. A vendor, tool, or organization belongs when the area covers what it does or is used for here."),
  },
  cluster: {
    coherent: q('Do these claims share one specific topic that a single concept name could cover?'),
    durable: q('Is this topic durable project knowledge that stays useful for months, rather than ephemeral scheduling, logistics, availability, or meeting chatter?'),
  },
  pair: {
    redundant: q('Do claims A and B state the same thing, so one of them is redundant?'),
    supersedes: q('Does claim A, the newer one, replace or update claim B so that B is no longer current?'),
    contradicts: q('Do claims A and B contradict each other, so both cannot be true at the same time?'),
    resolves_question: q('Does one of the claims answer an open question that the other claim poses?'),
  },
};

const LIGHT = 'nodeId path kbId headline kind status withdrawnAt createdAt updatedAt validFrom memberConcepts { path } supersededBy { notePath } frontmatterSupersededBy connectionsSection { supersededBy { path } }';
const LINKS = 'frontmatterSupersedes frontmatterContradicts frontmatterResolves frontmatterDuplicate frontmatterResolvedBy contradictedBy { notePath } resolvedBy { notePath } duplicatedBy { notePath } connectionsSection { supersedes { path } contradicts { path } duplicate { path } resolves { path } supersededBy { path } contradictedBy { path } resolvedBy { path } }';

async function paged(gql, root, fields) {
  const out = [];
  for (let offset = 0; ; offset += PAGE) {
    const d = await gql(`{ r: ${root}(first: ${PAGE}, offset: ${offset}) { ${fields} } }`);
    out.push(...d.r);
    if (d.r.length < PAGE) return out;
  }
}

async function byPaths(gql, paths, fields) {
  const out = [];
  for (const part of core.chunk([...paths], 150)) {
    const d = await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(part)}}], first: ${part.length}) { ${fields} } }`);
    out.push(...d.r);
  }
  return out;
}

const active = (r) => !isWithdrawn(r) && !isSuperseded(r);

/** Active assertions, Concepts with their active member node ids, and lookups. */
async function readGraph(gql, concept = null) {
  const links = 'linkedAssertions { path } linkingAssertions { path }';
  const rows = concept
    ? (await gql(`{ r: concept(filters: [{field: "path", op: eq, value: ${JSON.stringify(concept)}}], first: 1) { path ${links} } }`)).r
    : await paged(gql, 'concept', `nodeId path kbId name headline abstract aliases ${links}`);
  const paths = (c) => [...new Set([...(c.linkedAssertions ?? []), ...(c.linkingAssertions ?? [])].map((a) => a.path))];
  const assertions = (concept
    ? await byPaths(gql, rows.flatMap(paths), LIGHT)
    : await paged(gql, 'assertion', LIGHT)).filter(active);
  const byPath = new Map(assertions.map((a) => [a.path, a]));
  const concepts = rows.map((c) => {
    const members = paths(c).map((p) => byPath.get(p)).filter(Boolean);
    return { ...c, members, memberCount: members.length };
  });
  return { assertions, byPath, concepts, conceptByPath: new Map(concepts.map((c) => [c.path, c])) };
}

const assertionState = (a, content) => ({ headline: a.headline ?? null, kind: a.kind ?? null, text: claimExcerpt(content, TEXT) ?? a.headline ?? null });

/** Runs group-mode `similarNodes` over every seed and group batch; returns merged per-seed top-K,
 * every raw result for coverage, and any oversized groups whose members were sampled to fit bounds. */
async function groupScores(gql, seeds, groups, topK) {
  const results = [];
  const sampled = new Map();
  for (const seedBatch of core.chunk(seeds, core.SEED_BATCH)) {
    for (const batch of core.planGroupBatches(groups, seedBatch.length)) {
      for (const g of batch) {
        if (g.sampled != null) {
          const prev = sampled.get(g.label);
          const included = prev ? Math.min(prev.included, g.memberNodeIds.length) : g.memberNodeIds.length;
          sampled.set(g.label, { label: g.label, included, total: g.sampled, omitted: g.sampled - included });
        }
      }
      const req = core.similarQuery({
        seedNodeIds: seedBatch,
        groups: batch.map(({ label, memberNodeIds, anchorNodeId, anchorWeight }) => ({ label, memberNodeIds, ...(anchorNodeId ? { anchorNodeId, anchorWeight } : {}) })),
        topK: Math.min(topK, batch.length),
        minScore: -1,
        first: Math.min(core.BOUNDS.first, seedBatch.length * Math.min(topK, batch.length)),
      });
      results.push((await gql(req.query, req.variables)).similarNodes);
    }
  }
  const sampledGroups = [...sampled.values()].sort((a, b) => a.label.localeCompare(b.label));
  return { merged: core.mergeGroupMatches(results, topK), results, sampledGroups };
}

/** Pair-mode `similarNodes` of every node in `ids` against all of `ids`, batched by seeds. */
async function pairScores(gql, ids, { topK, minScore }) {
  if (ids.length > core.BOUNDS.nodes) throw new Error(`${ids.length} nodes exceed the similarNodes cap of ${core.BOUNDS.nodes}; narrow the scope`);
  const k = Math.min(topK, ids.length);
  const per = Math.max(1, Math.min(core.SEED_BATCH, Math.floor(core.BOUNDS.first / k), Math.floor(core.BOUNDS.dots / ids.length)));
  const results = [];
  for (const seedBatch of core.chunk(ids, per)) {
    const req = core.similarQuery({ seedNodeIds: seedBatch, candidateNodeIds: ids, topK: k, minScore, first: Math.min(core.BOUNDS.first, seedBatch.length * k) });
    results.push((await gql(req.query, req.variables)).similarNodes);
  }
  return { pairs: core.mergePairMatches(results), results };
}

function credentialReason(credential) {
  return credential?.hint || credential?.reason || credential?.error || 'Jev credentials are not configured';
}

async function jevScores(caller, stage, items) {
  if (!items.length) return new Map();
  return caller.evaluate({ stage, model: JEV, items, concurrency: 8, budgetMs: 120000 });
}

/** Unfiled triage (Stages A, B, C). `gql` is a GraphQL client and `caller` the model caller;
 * returns the report object. Reads only. */
export async function runUnfiled({ gql, caller, limit = null }) {
  const credential = await caller.checkJevCredentials();
  const screened = !!credential?.configured;
  const { assertions, byPath, concepts, conceptByPath } = await readGraph(gql);
  let unfiled = assertions.filter((a) => !(a.memberConcepts ?? []).length).sort((x, y) => (x.path < y.path ? -1 : 1));
  if (limit) unfiled = unfiled.slice(0, limit);
  const content = new Map((await byPaths(gql, unfiled.map((a) => a.path), 'path content')).map((r) => [r.path, r.content]));
  const byNode = new Map(unfiled.map((a) => [a.nodeId, a]));
  const raw = [];
  const sampledGroups = [];

  // Stage A: blend_30_70 group centroids, tiny-Concept lexical boost, Jev top-5.
  const groups = concepts.map((c) => ({ label: c.path, memberNodeIds: c.members.map((m) => m.nodeId), anchorNodeId: c.nodeId, anchorWeight: core.ANCHOR_WEIGHT }));
  const a = unfiled.length && groups.length ? await groupScores(gql, unfiled.map((x) => x.nodeId), groups, 2 * core.CANDIDATES) : { merged: new Map(), results: [], sampledGroups: [] };
  raw.push(...a.results);
  sampledGroups.push(...a.sampledGroups);
  const shortlist = new Map(unfiled.map((x) => {
    const text = `${x.headline ?? ''} ${content.get(x.path) ?? ''}`;
    const m = a.merged.get(x.nodeId);
    return [x.path, { candidates: core.rankCandidates(m?.matches ?? [], core.lexicalHits(text, concepts)), margin: m?.margin ?? null }];
  }));
  const memberCount = (p) => conceptByPath.get(p)?.memberCount ?? 0;
  const stageA = { proposals: [] };
  const placed = new Set();
  if (screened) {
    const items = [];
    for (const x of unfiled) {
      for (const c of shortlist.get(x.path).candidates) {
        const con = conceptByPath.get(c.concept);
        items.push({ id: `${x.path}\u0000${c.concept}`, state: { claim: assertionState(x, content.get(x.path)), concept: { title: con?.name ?? con?.headline ?? c.concept, description: con?.abstract ?? con?.headline ?? null, aliases: con?.aliases ?? [], examples: (con?.members ?? []).slice(0, 5).map((m) => m.headline).filter(Boolean) } }, questions: QUESTIONS.concept });
      }
    }
    const answers = await jevScores(caller, 'triage-concept', items);
    for (const x of unfiled) {
      const scored = shortlist.get(x.path).candidates.map((c) => ({ ...c, jev: core.prob(answers.get(`${x.path}\u0000${c.concept}`), 'belongs_to_concept') }));
      const p = core.placement(scored, memberCount);
      if (p) { stageA.proposals.push({ assertion: x.path, ...p, margin: shortlist.get(x.path).margin }); placed.add(x.path); }
    }
  } else {
    stageA.shortlists = unfiled.map((x) => ({ assertion: x.path, ...shortlist.get(x.path), unscreened: true }));
  }

  // Stage B: Concepts with no Area -> Area centroids (members of the Area's Concepts, Area note anchor).
  let stageB = null;
  const areas = await gql('{ r: area(first: 2000) { nodeId path title kbId concepts { path } } }').then((d) => d.r).catch(() => []);
  if (areas.length) {
    const attached = new Set(areas.flatMap((ar) => (ar.concepts ?? []).map((c) => c.path)));
    const loose = concepts.filter((c) => !attached.has(c.path));
    const areaGroups = areas.map((ar) => ({ label: ar.path, memberNodeIds: [...new Set((ar.concepts ?? []).flatMap((c) => (conceptByPath.get(c.path)?.members ?? []).map((m) => m.nodeId)))], anchorNodeId: ar.nodeId, anchorWeight: core.ANCHOR_WEIGHT }));
    const b = loose.length ? await groupScores(gql, loose.map((c) => c.nodeId), areaGroups, 3) : { merged: new Map(), results: [], sampledGroups: [] };
    raw.push(...b.results);
    sampledGroups.push(...b.sampledGroups);
    const top = (c) => (b.merged.get(c.nodeId)?.matches ?? []).map((m) => ({ area: m.label, score: m.score }));
    stageB = { proposals: [] };
    if (screened) {
      const areaByPath = new Map(areas.map((ar) => [ar.path, ar]));
      const items = loose.flatMap((c) => top(c).map((t) => ({ id: `${c.path}\u0000${t.area}`, state: { concept: { title: c.name ?? c.headline ?? c.path, description: c.abstract ?? c.headline ?? null, examples: c.members.slice(0, 5).map((m) => m.headline).filter(Boolean) }, area: { title: areaByPath.get(t.area)?.title ?? t.area, concepts: (areaByPath.get(t.area)?.concepts ?? []).slice(0, 12).map((x) => conceptByPath.get(x.path)?.name ?? x.path) } }, questions: QUESTIONS.area })));
      const answers = await jevScores(caller, 'triage-area', items);
      for (const c of loose) {
        const scored = top(c).map((t) => ({ ...t, jev: core.prob(answers.get(`${c.path}\u0000${t.area}`), 'belongs_to_area') })).sort((x, y) => (y.jev ?? -1) - (x.jev ?? -1));
        const best = scored[0] ?? null;
        stageB.proposals.push(best && core.tierOf(best.jev) ? { concept: c.path, area: best.area, jev: best.jev, vectorScore: best.score, tier: core.tierOf(best.jev) } : { concept: c.path, area: null, newArea: true, best: best ? { area: best.area, jev: best.jev } : null });
      }
    } else {
      stageB.shortlists = loose.map((c) => ({ concept: c.path, candidates: top(c), unscreened: true }));
    }
  }

  // Stage C: homeless clusters among the rest (full pairwise matrix for the bounded set so exact average linkage keeps signed scores).
  const rest = unfiled.filter((x) => (screened ? !placed.has(x.path) : !((shortlist.get(x.path).candidates[0]?.score ?? -1) >= core.TIERS.medium)));
  const ids = rest.map((x) => x.nodeId).slice(0, core.BOUNDS.nodes);
  const unclustered = rest.slice(core.BOUNDS.nodes).map((x) => x.path).sort();
  const c = ids.length >= core.CLUSTER.minSize ? await pairScores(gql, ids, { topK: ids.length, minScore: -1.0 }) : { pairs: new Map(), results: [] };
  raw.push(...c.results);
  const { clusters: found, leftover } = core.averageLinkage(ids, c.pairs);
  const clusters = found.map((m, i) => ({ id: `c${i + 1}`, nodes: m, members: m.map((n) => byNode.get(n).path).sort(), cohesion: core.cohesion(m, c.pairs), status: screened ? 'unscored' : 'unscreened' }));
  let naming = null;
  if (screened && clusters.length) {
    const answers = await jevScores(caller, 'triage-cluster', clusters.map((cl) => ({ id: cl.members.join('\u0000'), state: { claims: cl.members.map((p) => assertionState(byPath.get(p), content.get(p)).text) }, questions: QUESTIONS.cluster })));
    for (const cl of clusters) {
      const ans = answers.get(cl.members.join('\u0000'));
      cl.coherent = core.prob(ans, 'coherent');
      cl.durable = core.prob(ans, 'durable');
      cl.status = core.vetCluster(cl);
    }
    const vetted = clusters.filter((cl) => cl.status === 'vetted').sort((x, y) => y.members.length - x.members.length || y.coherent - x.coherent).slice(0, core.NAME_TOP);
    if (vetted.length) {
      const prompt = namingPrompt(vetted, byPath, concepts);
      const r = await caller.generate({ stage: 'triage-name', ...NAMING, prompt, schema: NAMING_SCHEMA });
      naming = { model: NAMING.model, usd: r.usd ?? null, cached: !!r.cached, usage: r.usage ?? null };
      const byId = new Map((r.output?.clusters ?? []).map((n) => [n.id, n]));
      for (const cl of vetted) {
        const n = byId.get(cl.id);
        if (!n) continue;
        Object.assign(cl, { name: n.name, description: n.description, proposal: n.proposal === 'area' ? 'area' : 'concept', outliers: (n.outliers ?? []).filter((p) => cl.members.includes(p)) });
      }
    }
  }
  for (const cl of clusters) delete cl.nodes;

  const inStatus = (s) => clusters.filter((cl) => cl.status === s).reduce((n, cl) => n + cl.members.length - (cl.outliers?.length ?? 0), 0);
  const total = unfiled.length;
  const coverage = screened
    ? { total, matched: placed.size, proposedNew: inStatus('vetted'), ephemeral: inStatus('ephemeral') }
    : { total, matched: 0, proposedNew: 0, ephemeral: 0, shortlisted: total - rest.length, clustered: clusters.reduce((n, cl) => n + cl.members.length, 0) };
  coverage.singleton = total - coverage.matched - coverage.proposedNew - coverage.ephemeral - unclustered.length;
  if (unclustered.length) coverage.unclustered = unclustered.length;
  const vectors = core.mergeCoverage(raw);
  if (sampledGroups.length) vectors.sampledGroups = sampledGroups;
  return {
    command: 'unfiled',
    readOnly: true,
    unscreened: !screened,
    ...(screened ? {} : { credential: { configured: false, reason: credentialReason(credential) } }),
    coverage,
    vectors,
    spend: caller.spend(),
    naming,
    stageA,
    stageB,
    stageC: { clusters, leftover: leftover.map((n) => byNode.get(n).path).sort(), ...(unclustered.length ? { unclustered, truncated: true } : {}) },
  };
}

export const NAMING_SCHEMA = {
  type: 'object',
  properties: {
    clusters: {
      type: 'array',
      items: {
        type: 'object',
        properties: {
          id: { type: 'string' },
          proposal: { type: 'string', enum: ['concept', 'area'] },
          name: { type: 'string' },
          description: { type: 'string' },
          outliers: { type: 'array', items: { type: 'string' } },
        },
        required: ['id', 'proposal', 'name', 'description', 'outliers'],
      },
    },
  },
  required: ['clusters'],
};

function namingPrompt(clusters, byPath, concepts) {
  const existing = concepts.map((c) => c.name ?? c.headline ?? c.path).filter(Boolean).slice(0, 200);
  return [
    'These clusters of knowledge-base claims have no Concept. For each cluster, propose one new Concept (a specific topic) or, when the cluster spans several topics under one broader region, a new Area.',
    'Give a 2-5 word name, a one-sentence description, and the paths of any claims that do not fit the cluster (outliers). Do not reuse an existing Concept name.',
    '',
    `Existing Concepts: ${existing.join('; ')}`,
    '',
    ...clusters.flatMap((cl) => [`Cluster ${cl.id}:`, ...cl.members.map((p) => `- ${p}: ${byPath.get(p)?.headline ?? ''}`), '']),
  ].join('\n');
}

const newer = (x, y) => String(x.validFrom ?? x.createdAt ?? '') >= String(y.validFrom ?? y.createdAt ?? '');

/** Hygiene report over one explicit scope. `scope` is `{ concept }`, `{ since }`, or
 * `{ byConcept: true }`; `pairCache` is a Map-like of adjudicated pair answers. Reads only. */
export async function runHygiene({ gql, caller, scope = {}, pairCache = new Map() }) {
  if (!scope.concept && !scope.since && !scope.byConcept) throw new Error('hygiene needs an explicit scope: --concept PATH, --since ISO, or --by-concept');
  const credential = await caller.checkJevCredentials();
  const screened = !!credential?.configured;
  const { assertions, concepts, conceptByPath } = await readGraph(gql, scope.concept);
  const sets = [];
  const skippedScopes = [];
  let label;
  if (scope.concept) {
    const con = conceptByPath.get(scope.concept);
    if (!con) throw new Error(`no Concept at ${scope.concept}`);
    sets.push({ scope: con.path, rows: con.members });
    label = `Concept ${con.path}`;
  } else if (scope.since) {
    const since = Date.parse(scope.since);
    if (Number.isNaN(since)) throw new Error(`--since ${scope.since} is not an ISO date`);
    const changed = assertions.filter((x) => Date.parse(x.updatedAt ?? x.createdAt ?? '') >= since);
    const near = new Map(changed.map((x) => [x.path, x]));
    for (const x of changed) for (const m of x.memberConcepts ?? []) for (const r of conceptByPath.get(m.path)?.members ?? []) near.set(r.path, r);
    sets.push({ scope: `since ${scope.since}`, rows: [...near.values()], seeds: changed });
    label = `changed since ${scope.since} (${changed.length}) and their Concept neighbors`;
  } else {
    for (const con of concepts) if (con.memberCount >= 2) sets.push({ scope: con.path, rows: con.members });
    label = `by Concept (${sets.length} Concepts)`;
  }

  const raw = [];
  const candidates = new Map();
  let belowFloor = 0;
  for (const s of sets) {
    if (s.rows.length > core.BOUNDS.nodes) {
      if (!scope.byConcept) throw new Error(`${s.scope} has ${s.rows.length} assertions, over the similarNodes cap of ${core.BOUNDS.nodes}; narrow the scope`);
      skippedScopes.push({ scope: s.scope, reason: `${s.rows.length} assertions exceed ${core.BOUNDS.nodes}` });
      continue;
    }
    const ids = s.rows.map((r) => r.nodeId);
    const seeds = (s.seeds ?? s.rows).map((r) => r.nodeId);
    const k = Math.min(11, ids.length);
    const per = Math.max(1, Math.min(core.SEED_BATCH, Math.floor(core.BOUNDS.first / k)));
    const results = [];
    for (const seedBatch of core.chunk(seeds, per)) {
      const req = core.similarQuery({ seedNodeIds: seedBatch, candidateNodeIds: ids, topK: k, minScore: core.HYGIENE_MIN, first: Math.min(core.BOUNDS.first, seedBatch.length * k) });
      results.push((await gql(req.query, req.variables)).similarNodes);
    }
    raw.push(...results);
    const byNode = new Map(s.rows.map((r) => [r.nodeId, r]));
    for (const [key, cos] of core.mergePairMatches(results)) {
      const [x, y] = core.splitPair(key).map((n) => byNode.get(n));
      if (!x || !y) continue;
      const floor = core.hygieneFloor(x, y);
      if (cos < floor) { belowFloor++; continue; }
      const id = core.pairId(x.path, y.path);
      if (!candidates.has(id) || candidates.get(id).cosine < cos) candidates.set(id, { x, y, cosine: cos, floor });
    }
  }

  const involved = [...new Set([...candidates.values()].flatMap((p) => [p.x.path, p.y.path]))];
  const detail = new Map((await byPaths(gql, involved, `path kbId content ${LINKS}`)).map((r) => [r.path, r]));
  const settled = core.settledPairs([...detail.values()]);
  const pairs = [];
  let skippedSettled = 0;
  for (const [id, p] of candidates) {
    if (settled.has(id)) { skippedSettled++; continue; }
    const [a, b] = newer(p.x, p.y) ? [p.x, p.y] : [p.y, p.x];
    pairs.push({ a: a.path, b: b.path, kinds: [a.kind ?? null, b.kind ?? null], cosine: p.cosine, floor: p.floor, cacheKey: core.pairCacheKey(detail.get(a.path)?.content, detail.get(b.path)?.content), rows: [a, b] });
  }

  if (screened) {
    const todo = new Map();
    for (const p of pairs) {
      const hit = pairCache.get(p.cacheKey);
      if (hit) { p.scores = hit; p.cached = true; continue; }
      if (todo.has(p.cacheKey)) continue;
      const [a, b] = p.rows;
      todo.set(p.cacheKey, { id: p.cacheKey, state: { A: { ...assertionState(a, detail.get(a.path)?.content), date: a.validFrom ?? a.createdAt ?? null }, B: { ...assertionState(b, detail.get(b.path)?.content), date: b.validFrom ?? b.createdAt ?? null } }, questions: QUESTIONS.pair });
    }
    const answers = await jevScores(caller, 'triage-hygiene', [...todo.values()]);
    const expectedKeys = Object.keys(QUESTIONS.pair);
    for (const p of pairs) {
      if (p.cached) continue;
      const ans = answers.get(p.cacheKey);
      if (!ans) { p.unscored = true; continue; }
      const scores = Object.fromEntries(expectedKeys.map((k) => [k, core.prob(ans, k)]));
      if (!expectedKeys.every((k) => typeof scores[k] === 'number')) { p.unscored = true; continue; }
      p.scores = scores;
      pairCache.set(p.cacheKey, p.scores);
    }
    for (const p of pairs) Object.assign(p, p.scores ? core.hygieneIssues(p.scores) : { issues: [], priority: 0 });
    pairs.sort((x, y) => y.priority - x.priority || y.cosine - x.cosine);
  } else {
    pairs.sort((x, y) => y.cosine - x.cosine);
    for (const p of pairs) p.unscreened = true;
  }
  const unscoredPairs = pairs.filter((p) => p.unscored).length;
  for (const p of pairs) delete p.rows;
  return {
    command: 'hygiene',
    readOnly: true,
    scope: label,
    unscreened: !screened,
    ...(unscoredPairs ? { unscoredPairs } : {}),
    ...(screened ? {} : { credential: { configured: false, reason: credentialReason(credential) } }),
    pairs,
    skippedSettled,
    belowFloor,
    skippedScopes,
    vectors: core.mergeCoverage(raw),
    spend: caller.spend(),
  };
}

/** Vault note folders `--out` may not write into: the report is read-only. */

function loadJson(file) {
  try { return JSON.parse(readFileSync(file, 'utf8')); } catch { return {}; }
}

/** Resolves symlinks on the deepest existing ancestor so a symlink at an allowed path cannot escape into a vault note. */
function resolveReal(target) {
  let cur = resolve(target);
  const tail = [];
  while (!existsSync(cur)) {
    const parent = dirname(cur);
    if (parent === cur) break;
    tail.unshift(cur.slice(parent.length).replace(/^[\\/]+/, ''));
    cur = parent;
  }
  const base = existsSync(cur) ? realpathSync(cur) : cur;
  return tail.length ? join(base, ...tail) : base;
}

/** Read-only triage reports may only write outside the vault or under its ignored .rhizome/state/ report directory. */
export function assertSafeOutPath(root, outPath) {
  const absRoot = resolve(root);
  const absOut = resolve(absRoot, outPath);
  try {
    if (lstatSync(absOut).isSymbolicLink()) {
      throw new Error(`--out ${outPath} is a symlink; triage reports are read-only — write to a regular file outside the vault or under .rhizome/state/`);
    }
  } catch (err) {
    if (err.code !== 'ENOENT') throw err;
  }
  const realRoot = resolveReal(absRoot);
  const realOut = resolveReal(absOut);
  const rel = relative(realRoot, realOut);
  const outside = rel === '..' || rel.startsWith(`..${sep}`) || isAbsolute(rel);
  if (outside) return realOut;
  const stateDir = join(realRoot, '.rhizome', 'state');
  const relState = relative(stateDir, realOut);
  const inState = relState !== '' && relState !== '..' && !relState.startsWith(`..${sep}`) && !isAbsolute(relState);
  if (inState) return realOut;
  throw new Error(`--out ${outPath} is inside the vault; triage reports are read-only — write outside the vault or under .rhizome/state/`);
}

async function main() {
  if (askedForHelp(import.meta.url)) return;
  const { positionals, values } = parseArgs({
    allowPositionals: true,
    options: { limit: { type: 'string' }, budget: { type: 'string' }, out: { type: 'string' }, json: { type: 'boolean' }, concept: { type: 'string' }, since: { type: 'string' }, 'by-concept': { type: 'boolean' } },
  });
  const command = positionals[0];
  if (command !== 'unfiled' && command !== 'hygiene') throw new Error('usage: triage.mjs unfiled [--limit N] | hygiene (--concept PATH | --since ISO | --by-concept) [--budget USD] [--out FILE] [--json]');
  if (command === 'hygiene' && !values.concept && !values.since && !values['by-concept']) throw new Error('hygiene needs an explicit scope: --concept PATH, --since ISO, or --by-concept');
  const root = process.cwd();
  const vault = process.env.RZM_TASK_MAIN_CHECKOUT || root;
  const safeOut = values.out ? (assertSafeOutPath(vault, resolve(root, values.out)), assertSafeOutPath(root, values.out)) : null;
  // Loaded here so the exported runners and their tests never need it.
  const { makeModelCaller, parseBudget, resolveRzm, rzmModelClients } = await import('./lib/model-calls.mjs');
  const rzm = resolveRzm(root);
  process.stderr.write(`using rzm: ${rzm}\n`);
  const gql = rzmQuery(vault, rzm);
  const cacheDir = join(root, '.rhizome', 'state', 'kb-triage');
  const budgetUsd = parseBudget(values.budget, 0.5);
  const caller = makeModelCaller({
    clients: rzmModelClients(rzm, { cwd: vault }),
    cacheDir,
    budgetUsd,
    promptVersion: PROMPT_VERSION,
    progress: (line) => process.stderr.write(`${line}\n`),
  });
  let report;
  if (command === 'unfiled') {
    report = await runUnfiled({ gql, caller, limit: values.limit ? Number(values.limit) : null });
  } else {
    const file = join(cacheDir, 'hygiene-pairs.json');
    const pairCache = new Map(Object.entries(loadJson(file)));
    report = await runHygiene({ gql, caller, scope: { concept: values.concept, since: values.since, byConcept: values['by-concept'] }, pairCache });
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, JSON.stringify(Object.fromEntries(pairCache)));
  }
  const text = values.json ? `${JSON.stringify(report, null, 2)}\n` : command === 'unfiled' ? core.unfiledMarkdown(report) : core.hygieneMarkdown(report);
  if (safeOut) {
    mkdirSync(dirname(safeOut), { recursive: true });
    writeFileSync(safeOut, text);
    process.stderr.write(`wrote ${values.out}${report.unscreened ? ' (unscreened)' : ''}, spend $${(report.spend?.usd ?? 0).toFixed(4)}\n`);
  } else process.stdout.write(text);
}

const isMain = process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href;
if (isMain) {
  main().catch((err) => {
    process.stderr.write(`${err.message}\n`);
    process.exitCode = 1;
  });
}
