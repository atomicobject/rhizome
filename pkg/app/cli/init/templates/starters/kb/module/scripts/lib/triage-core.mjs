/**
 * Pure logic for `triage.mjs` (SPEC-0146 US5): batching `similarNodes` calls within the US1
 * engine bounds and merging their results, Stage A candidate ranking and tiers, average-linkage
 * clustering for homeless claims, hygiene floors and pair keys, and the report formatters.
 * Nothing here reads the index or calls a model; `triage.mjs` injects both.
 */
import { createHash } from 'node:crypto';

/** US1 engine bounds per `similarNodes` call. */
export const BOUNDS = { nodes: 5000, seeds: 2000, groups: 500, memberRefs: 20000, dots: 2_000_000, first: 50000 };
/** Seeds per call: keeps seeds x topK under the default `first` and leaves node room for groups. */
export const SEED_BATCH = 200;
/** blend_30_70: 30% Concept note + 70% member centroid (COUNCIL-R1 Spike 3, +16.8pp R@3). */
export const ANCHOR_WEIGHT = 0.3;
/** Stage A tiers on Jev `belongs_to_concept`. */
export const TIERS = { high: 0.8, medium: 0.7 };
/** A Concept with this many members or fewer is tiny: lexical boost and a review flag. */
export const TINY = 3;
export const LEXICAL_BOOST = 0.05;
/** Lexical-only tiny Concepts may take at most this many of the top-5 Jev slots. */
export const LEXICAL_SLOTS = 2;
export const CANDIDATES = 5;
/** Stage C: average-linkage merge floor and kept cluster sizes. */
export const CLUSTER = { minCos: 0.68, minSize: 4, maxSize: 20 };
/** Pair-mode floor when fetching the Stage C matrix; unreturned pairs count as 0. */
export const SPARSE_FLOOR = 0.5;
/** Jev gates for a Stage C cluster. */
export const VET = { coherent: 0.5, durable: 0.5 };
/** Naming call covers at most this many vetted clusters. */
export const NAME_TOP = 8;
/** Hygiene kind-aware floors (Spike 2). */
export const FLOORS = { declarative: 0.78, question: 0.74 };
/** A hygiene label is reported as an issue at or above this Jev score. */
export const FLAG = 0.7;
/** Connections that already settle a pair. */
export const SETTLED_EDGES = ['supersedes', 'contradicts', 'duplicate', 'resolves'];

/** The `similarNodes` selection. The only place that names result fields. */
export const SIMILAR_FIELDS = 'matches { seedNodeId targetNodeId groupLabel score margin } unembeddedCount unembeddedNodeIds truncated provider model dimensions seedCount candidateCount';

/** One `similarNodes` request: only the arguments given are sent, so an omitted mode stays omitted. */
export function similarQuery(args) {
  const types = { type: 'String', seedNodeIds: '[String!]', candidateNodeIds: '[String!]', groups: '[SimilarityGroupInput!]', topK: 'Int', minScore: 'Float', first: 'Int' };
  const used = Object.keys(types).filter((k) => args[k] !== undefined);
  const decl = used.map((k) => `$${k}: ${types[k]}`).join(', ');
  const call = used.map((k) => `${k}: $${k}`).join(', ');
  return { query: `query Similar(${decl}) { similarNodes(${call}) { ${SIMILAR_FIELDS} } }`, variables: Object.fromEntries(used.map((k) => [k, args[k]])) };
}

export const chunk = (xs, n) => Array.from({ length: Math.ceil(xs.length / n) }, (_, i) => xs.slice(i * n, i * n + n));

/** Splits groups into call-sized batches for a seed batch of `seedCount` nodes: at most 500
 * groups, 20,000 member references, 5,000 distinct nodes (seeds counted conservatively), and
 * seeds x groups dot products under the cap. A group too large for one call keeps its first
 * members by id and is marked `sampled`. */
export function planGroupBatches(groups, seedCount, bounds = BOUNDS) {
  const room = bounds.nodes - seedCount - 1;
  if (room < 1) throw new Error(`a seed batch of ${seedCount} leaves no room for groups`);
  const maxGroups = Math.min(bounds.groups, Math.floor(bounds.dots / Math.max(seedCount, 1)));
  const batches = [];
  let cur = [];
  let nodes = new Set();
  let refs = 0;
  for (const g0 of groups) {
    let g = g0;
    const cap = Math.min(room, bounds.memberRefs);
    if (g.memberNodeIds.length > cap) g = { ...g, memberNodeIds: [...g.memberNodeIds].sort().slice(0, cap), sampled: g.memberNodeIds.length };
    const add = [...g.memberNodeIds, ...(g.anchorNodeId ? [g.anchorNodeId] : [])].filter((id) => !nodes.has(id));
    if (cur.length && (cur.length + 1 > maxGroups || refs + g.memberNodeIds.length > bounds.memberRefs || nodes.size + new Set(add).size > room)) {
      batches.push(cur);
      cur = [];
      nodes = new Set();
      refs = 0;
    }
    cur.push(g);
    refs += g.memberNodeIds.length;
    for (const id of g.memberNodeIds) nodes.add(id);
    if (g.anchorNodeId) nodes.add(g.anchorNodeId);
  }
  if (cur.length) batches.push(cur);
  return batches;
}

/** Folds call results into one coverage record; mixed models across batches fail loudly. */
export function mergeCoverage(results) {
  const out = { calls: results.length, unembeddedNodeIds: [], truncated: false, provider: null, model: null, dimensions: null };
  const unembedded = new Set();
  for (const r of results) {
    for (const id of r.unembeddedNodeIds ?? []) unembedded.add(id);
    out.truncated ||= !!r.truncated;
    for (const k of ['provider', 'model', 'dimensions']) {
      if (r[k] == null) continue;
      if (out[k] != null && out[k] !== r[k]) throw new Error(`similarNodes batches disagree on ${k}: ${out[k]} vs ${r[k]}`);
      out[k] = r[k];
    }
  }
  out.unembeddedNodeIds = [...unembedded].sort();
  out.unembeddedCount = Math.max(unembedded.size, ...results.map((r) => r.unembeddedCount ?? 0), 0);
  return out;
}

/** Merges group-mode matches from every batch: per seed, the best score per group label, top-K
 * by score (ties by label), and `margin` recomputed across every scorable group seen (null when
 * fewer than two). Per-batch margins are ignored: a batch only sees its own groups. */
export function mergeGroupMatches(results, topK) {
  const bySeed = new Map();
  for (const r of results) {
    for (const m of r.matches ?? []) {
      const per = bySeed.get(m.seedNodeId) ?? new Map();
      if (!per.has(m.groupLabel) || per.get(m.groupLabel) < m.score) per.set(m.groupLabel, m.score);
      bySeed.set(m.seedNodeId, per);
    }
  }
  const out = new Map();
  for (const [seed, per] of bySeed) {
    const all = [...per].map(([label, score]) => ({ label, score })).sort((a, b) => b.score - a.score || (a.label < b.label ? -1 : 1));
    out.set(seed, { matches: all.slice(0, topK), margin: all.length >= 2 ? all[0].score - all[1].score : null, scorable: all.length });
  }
  return out;
}

/** Undirected pair scores from pair-mode results, keyed `a\0b` with a < b. */
export function mergePairMatches(results) {
  const pairs = new Map();
  for (const r of results) {
    for (const m of r.matches ?? []) {
      if (!m.targetNodeId || m.seedNodeId === m.targetNodeId) continue;
      const k = pairId(m.seedNodeId, m.targetNodeId);
      if (!pairs.has(k) || pairs.get(k) < m.score) pairs.set(k, m.score);
    }
  }
  return pairs;
}

export const pairId = (a, b) => (a < b ? `${a}\0${b}` : `${b}\0${a}`);
export const splitPair = (k) => k.split('\0');

const norm = (s) => ` ${String(s ?? '').toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim()} `;

/** The names a Concept answers to: title, name, aliases, and its file slug. */
export function conceptTerms(c) {
  const slug = String(c.path ?? '').split('/').pop().replace(/\.md$/, '').replace(/[-_]+/g, ' ');
  return [...new Set([c.name, c.headline, c.title, ...(c.aliases ?? []), slug].map((t) => norm(t).trim()).filter((t) => t.length >= 3))];
}

/** Tiny Concepts (<= TINY members) whose name, alias, or slug appears as whole words in the text. */
export function lexicalHits(text, concepts) {
  const hay = norm(text);
  return concepts.filter((c) => c.memberCount <= TINY && conceptTerms(c).some((t) => hay.includes(` ${t} `))).map((c) => c.path);
}

/** Stage A's Jev shortlist: vector matches (tiny lexical hits boosted), and lexical-only tiny
 * Concepts guaranteed up to LEXICAL_SLOTS places, so a 0-member Concept is never starved. */
export function rankCandidates(matches, lexical, k = CANDIDATES) {
  const hit = new Set(lexical);
  const vec = matches.map((m) => ({ concept: m.label, vectorScore: m.score, score: m.score + (hit.has(m.label) ? LEXICAL_BOOST : 0), lexical: hit.has(m.label) }));
  vec.sort((a, b) => b.score - a.score || (a.concept < b.concept ? -1 : 1));
  const seen = new Set(vec.map((v) => v.concept));
  const only = lexical.filter((c) => !seen.has(c)).sort().slice(0, LEXICAL_SLOTS).map((c) => ({ concept: c, vectorScore: null, score: null, lexical: true }));
  return [...vec.slice(0, k - only.length), ...only];
}

/** Stage A tier for a Jev score: 'high', 'medium', or null below the medium floor. */
export const tierOf = (p) => (p == null ? null : p >= TIERS.high ? 'high' : p >= TIERS.medium ? 'medium' : null);

/** One Stage A proposal for an assertion from its Jev-scored candidates, or null when none
 * clears the medium floor. Tiny targets get a review flag. */
export function placement(scored, memberCount) {
  const ok = scored.filter((s) => tierOf(s.jev)).sort((a, b) => b.jev - a.jev || (a.concept < b.concept ? -1 : 1));
  if (!ok.length) return null;
  const withTier = ok.map((s) => ({ ...s, tier: tierOf(s.jev), ...(memberCount(s.concept) <= TINY ? { review: 'target Concept has 3 or fewer members' } : {}) }));
  return { primary: withTier[0], also: withTier.slice(1) };
}

/** Average-linkage agglomerative clustering over sparse similarities (unlisted pairs count 0).
 * Repeatedly merges the two clusters with the highest average pairwise cosine while it is at
 * least `minCos` and the merged size stays within `maxSize`. Returns clusters of `minSize` or
 * more, largest first, plus the ids left over. Deterministic: ties break by the smallest ids. */
export function averageLinkage(ids, pairs, { minCos = CLUSTER.minCos, minSize = CLUSTER.minSize, maxSize = CLUSTER.maxSize } = {}) {
  const order = [...ids].sort();
  const members = new Map(order.map((id) => [id, [id]]));
  // sums.get(a).get(b): total similarity between clusters a and b (keyed by their smallest id).
  const sums = new Map(order.map((id) => [id, new Map()]));
  for (const [k, s] of pairs) {
    const [a, b] = splitPair(k);
    if (!sums.has(a) || !sums.has(b) || s === 0) continue;
    sums.get(a).set(b, s);
    sums.get(b).set(a, s);
  }
  // ponytail: O(merges x edges) scan; a heap keyed by average would matter only past ~5k ids.
  for (;;) {
    let best = null;
    for (const [a, row] of sums) {
      for (const [b, s] of row) {
        if (b <= a) continue;
        const na = members.get(a).length;
        const nb = members.get(b).length;
        if (na + nb > maxSize) continue;
        const avg = s / (na * nb);
        if (avg >= minCos && (!best || avg > best.avg || (avg === best.avg && (a < best.a || (a === best.a && b < best.b))))) best = { a, b, avg };
      }
    }
    if (!best) break;
    const { a, b } = best;
    members.set(a, [...members.get(a), ...members.get(b)].sort());
    members.delete(b);
    const rowA = sums.get(a);
    for (const [c, s] of sums.get(b)) {
      if (c === a) continue;
      const v = (rowA.get(c) ?? 0) + s;
      rowA.set(c, v);
      sums.get(c).set(a, v);
      sums.get(c).delete(b);
    }
    rowA.delete(b);
    sums.delete(b);
  }
  const all = [...members.values()];
  const clusters = all.filter((m) => m.length >= minSize).sort((x, y) => y.length - x.length || (x[0] < y[0] ? -1 : 1));
  return { clusters, leftover: all.filter((m) => m.length < minSize).flat().sort() };
}

/** Mean pairwise similarity inside one cluster (unlisted pairs count 0). */
export function cohesion(ids, pairs) {
  let s = 0;
  let n = 0;
  for (let i = 0; i < ids.length; i++) for (let j = i + 1; j < ids.length; j++, n++) s += Math.max(0, pairs.get(pairId(ids[i], ids[j])) ?? 0);
  return n ? s / n : 0;
}

/** Jev gate for a Stage C cluster: 'ephemeral' when not durable (scheduling and logistics
 * chatter), 'incoherent' when not coherent, else 'vetted'. Durability is checked first. */
export function vetCluster({ coherent, durable }) {
  if (durable == null || coherent == null) return 'unscored';
  if (durable < VET.durable) return 'ephemeral';
  if (coherent < VET.coherent) return 'incoherent';
  return 'vetted';
}

const isQuestion = (r) => String(r?.kind ?? '').toLowerCase() === 'question';

/** Hygiene cosine floor for a pair: 0.74 when either side is a question, else 0.78. */
export const hygieneFloor = (a, b) => (isQuestion(a) || isQuestion(b) ? FLOORS.question : FLOORS.declarative);

/** Lowest floor any pair can use: the `minScore` sent to the engine. */
export const HYGIENE_MIN = Math.min(FLOORS.question, FLOORS.declarative);

export const sha256 = (s) => createHash('sha256').update(String(s ?? '')).digest('hex');

/** Order-free cache key for an adjudicated pair: the two content hashes, sorted. */
export function pairCacheKey(aContent, bContent) {
  const [x, y] = [sha256(aContent), sha256(bContent)].sort();
  return `${x}:${y}`;
}

const slugOf = (p) => String(p ?? '').split('/').pop().replace(/\.md$/, '');

/** Pairs already settled by a supersedes, contradicts, duplicate, or resolves connection, in
 * either direction, from Connections links, their reverse fields, and frontmatter connections
 * (logical ids or slugs). Returns a Set of `pairId(pathA, pathB)`. */
export function settledPairs(rows) {
  const byRef = new Map();
  for (const r of rows) {
    byRef.set(r.path, r.path);
    byRef.set(r.path.replace(/\.md$/, ''), r.path);
    if (r.kbId) byRef.set(r.kbId, r.path);
    byRef.set(slugOf(r.path), r.path);
  }
  const resolveRef = (ref) => byRef.get(String(ref).replace(/^\[\[|\]\]$/g, '').split('|')[0].replace(/\.md$/, '')) ?? byRef.get(String(ref)) ?? null;
  const out = new Set();
  const add = (a, b) => { if (a && b && a !== b) out.add(pairId(a, b)); };
  const outFields = ['supersedes', 'contradicts', 'duplicate', 'resolves', 'supersededBy', 'contradictedBy', 'resolvedBy'];
  const fmFields = ['frontmatterSupersedes', 'frontmatterContradicts', 'frontmatterResolves', 'frontmatterDuplicate', 'frontmatterSupersededBy', 'frontmatterResolvedBy'];
  const revFields = ['supersededBy', 'contradictedBy', 'resolvedBy', 'duplicatedBy'];
  for (const r of rows) {
    for (const f of outFields) for (const t of r.connectionsSection?.[f] ?? []) add(r.path, t.path);
    for (const f of fmFields) for (const ref of r[f] ?? []) add(r.path, resolveRef(ref));
    for (const f of revFields) for (const t of Array.isArray(r[f]) ? r[f] : []) add(r.path, t?.notePath);
  }
  return out;
}

const HYGIENE_LABELS = ['redundant', 'supersedes', 'contradicts', 'resolves_question'];

/** Hygiene issues a scored pair raises (labels at or above FLAG) and its priority (top score). */
export function hygieneIssues(scores) {
  const issues = HYGIENE_LABELS.filter((k) => (scores?.[k] ?? 0) >= FLAG).sort((a, b) => scores[b] - scores[a]);
  return { issues, priority: Math.max(0, ...HYGIENE_LABELS.map((k) => scores?.[k] ?? 0)) };
}

/** Probability from a Jev answer, tolerant of the noul envelope or a bare number. */
export function prob(answers, key) {
  const a = answers?.[key];
  if (typeof a === 'number') return a;
  return a?.noul ?? a?.probability ?? a?.p ?? null;
}

const usd = (n) => `$${(n ?? 0).toFixed(4)}`;
const pct = (n, d) => (d ? `${((100 * n) / d).toFixed(1)}%` : '0%');
const wl = (p) => `[[${String(p).replace(/\.md$/, '')}]]`;
const f2 = (n) => (n == null ? 'n/a' : n.toFixed(2));

function costLines(spend) {
  if (!spend) return [];
  return [
    '## Cost',
    '',
    `- Spend: ${usd(spend.usd)} over ${spend.calls ?? 0} calls (${spend.cached ?? 0} cached)`,
    `- Jev tokens: ${spend.jevTokens ?? 0}`,
    `- LLM tokens: ${spend.llmInputTokens ?? 0} in, ${spend.llmOutputTokens ?? 0} out`,
    '',
  ];
}

function vectorLines(v) {
  if (!v) return [];
  const lines = [`Vectors: ${v.provider ?? '?'} ${v.model ?? '?'} (${v.dimensions ?? '?'} dims), ${v.calls} similarNodes calls, ${v.unembeddedCount} unembedded${v.truncated ? ', TRUNCATED' : ''}.`];
  if (v.sampledGroups?.length) {
    const omitted = v.sampledGroups.reduce((s, g) => s + g.omitted, 0);
    const detail = v.sampledGroups.slice(0, 10).map((g) => `${g.label} (${g.included}/${g.total}, ${g.omitted} omitted)`).join(', ');
    const more = v.sampledGroups.length > 10 ? `, and ${v.sampledGroups.length - 10} more` : '';
    lines.push(`Sampled oversized groups (${v.sampledGroups.length}, ${omitted} members omitted): ${detail}${more}.`);
  }
  lines.push('');
  return lines;
}

function screeningLines(r) {
  return r.unscreened ? [`> **Unscreened.** Jev is not configured (${r.credential?.reason ?? 'no credential'}); these are embedding-only shortlists, and no model calls were made.`, ''] : [];
}

/** Markdown for an unfiled triage report. */
export function unfiledMarkdown(r) {
  const c = r.coverage;
  const out = [
    '# Unfiled triage (read-only proposals)',
    '',
    ...screeningLines(r),
    `${c.total} unfiled assertions. Nothing in the vault was changed.`,
    '',
    '## Coverage',
    '',
    `- Matched to existing Concepts: ${c.matched} (${pct(c.matched, c.total)})`,
    `- In proposed new Concepts: ${c.proposedNew} (${pct(c.proposedNew, c.total)})`,
    `- Ephemeral: ${c.ephemeral} (${pct(c.ephemeral, c.total)})`,
    `- Singleton or unplaced: ${c.singleton} (${pct(c.singleton, c.total)})`,
    ...(c.unclustered ? [`- Unclustered (past ${BOUNDS.nodes}-claim Stage C cap): ${c.unclustered} (${pct(c.unclustered, c.total)})`] : []),
    ...(c.shortlisted != null ? [`- Shortlisted (unscreened): ${c.shortlisted}`] : []),
    '',
    ...vectorLines(r.vectors),
    ...costLines(r.spend),
    '## Stage A: existing Concepts',
    '',
  ];
  for (const p of r.stageA.proposals) {
    const t = p.primary;
    out.push(`- ${wl(p.assertion)} -> ${wl(t.concept)} **${t.tier}** (Jev ${f2(t.jev)}, cos ${f2(t.vectorScore)}${t.lexical ? ', lexical' : ''})${t.review ? ` _review: ${t.review}_` : ''}${p.also.length ? `; also ${p.also.map((a) => `${wl(a.concept)} ${f2(a.jev)}`).join(', ')}` : ''}`);
  }
  for (const s of r.stageA.shortlists ?? []) out.push(`- ${wl(s.assertion)} (unscreened): ${s.candidates.map((x) => `${wl(x.concept)} ${f2(x.score)}${x.lexical ? ' lexical' : ''}`).join(', ')}`);
  if (!r.stageA.proposals.length && !(r.stageA.shortlists ?? []).length) out.push('- none');
  out.push('');
  if (r.stageB) {
    out.push('## Stage B: Concepts without an Area', '');
    for (const p of r.stageB.proposals) out.push(`- ${wl(p.concept)} -> ${p.area ? `${wl(p.area)} (Jev ${f2(p.jev)}, cos ${f2(p.vectorScore)})` : `new Area (best ${p.best ? `${wl(p.best.area)} Jev ${f2(p.best.jev)}` : 'none'})`}`);
    for (const s of r.stageB.shortlists ?? []) out.push(`- ${wl(s.concept)} (unscreened): ${s.candidates.map((x) => `${wl(x.area)} ${f2(x.score)}`).join(', ')}`);
    if (!r.stageB.proposals.length && !(r.stageB.shortlists ?? []).length) out.push('- none');
    out.push('');
  }
  out.push('## Stage C: homeless clusters', '');
  for (const cl of r.stageC.clusters) {
    const head = cl.name ? `**${cl.name}** (${cl.proposal ?? 'concept'})${cl.description ? `: ${cl.description}` : ''}` : `cluster ${cl.id}`;
    out.push(`### ${head}`, '', `${cl.status}, ${cl.members.length} members, cohesion ${f2(cl.cohesion)}${cl.coherent != null ? `, coherent ${f2(cl.coherent)}, durable ${f2(cl.durable)}` : ''}`, '');
    for (const m of cl.members) out.push(`- ${wl(m)}${cl.outliers?.includes(m) ? ' _(outlier)_' : ''}`);
    out.push('');
  }
  if (!r.stageC.clusters.length) out.push('- none', '');
  if (r.stageC.unclustered?.length) {
    const sample = r.stageC.unclustered.slice(0, 20).map(wl).join(', ');
    const more = r.stageC.unclustered.length > 20 ? `, and ${r.stageC.unclustered.length - 20} more` : '';
    out.push(`### Unclustered past ${BOUNDS.nodes}-claim cap (${r.stageC.unclustered.length})`, '', `${sample}${more}`, '');
  }
  return out.join('\n');
}

/** Markdown for a hygiene report. */
export function hygieneMarkdown(r) {
  const out = [
    '# Hygiene (read-only proposals)',
    '',
    ...screeningLines(r),
    `Scope: ${r.scope}. ${r.pairs.length} candidate pairs (${r.skippedSettled} already linked, ${r.belowFloor} below kind floors${r.unscoredPairs ? `, ${r.unscoredPairs} unscored` : ''}). Nothing in the vault was changed.`,
    '',
    ...vectorLines(r.vectors),
    ...costLines(r.spend),
    ...(r.skippedScopes?.length ? ['Skipped scopes:', ...r.skippedScopes.map((s) => `- ${s.scope}: ${s.reason}`), ''] : []),
    '## Pairs',
    '',
  ];
  for (const p of r.pairs) {
    const tag = p.unscored ? 'unscored' : p.issues?.length ? `**${p.issues.join(', ')}**` : r.unscreened ? 'unscreened' : 'no issue';
    const scores = p.scores ? ` (${Object.entries(p.scores).map(([k, v]) => `${k} ${f2(v)}`).join(', ')})` : '';
    out.push(`- ${tag}: ${wl(p.a)} / ${wl(p.b)} cos ${f2(p.cosine)} floor ${f2(p.floor)}${scores}${p.cached ? ' cached' : ''}`);
  }
  if (!r.pairs.length) out.push('- none');
  return `${out.join('\n')}\n`;
}
