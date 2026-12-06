/** Area logic for the kb starter (SPEC-0145 US3–US5), shared by the views (`outline.ts`), the
 * maintenance script (`scripts/areas.mjs`) and the code-mode read (`scripts/reads/areas.js`), so
 * all three agree. Pure and I/O-free: callers run the GraphQL text built here and pass the
 * results back in.
 *
 * Membership: an assertion belongs to an area when it links or is linked by one of the area's
 * concepts (`Assertion.memberConcepts`, both directions) or carries one of its `domains` tags exactly.
 * An area counts its own members plus its descendants' as distinct records. Findings links
 * never feed membership: they are read only by `verifyFindings`.
 *
 * Counts come from `groupCounts` SET groups keyed by [memberConcepts, tags]. A record lands in exactly
 * one SET group, so summing the groups an area contains counts each record once.
 */

/** @typedef {{ values: string[][], count: number }} Group */
/** @typedef {{ total: number, truncated: boolean, groups: Group[] }} GroupCounts */
/** @typedef {{ text: string, targets: string[] }} Finding */
/** @typedef {{ path: string, id: string, title: string, parent: string | null, concepts: string[], domains: string[], summarizedAt: string | null, rewrittenAt: string | null, patches: number, pin: { x: number, y: number } | null, audience: 'client' | 'team', summary: string | null, findings: Finding[], cited: string[] }} AreaNote */
/** @typedef {{ path: string, kbId?: string | null, headline?: string | null, createdAt?: string | null, updatedAt?: string | null, status?: string | null, withdrawnAt?: string | null, sensitivity?: string | null, tags?: string[], memberConcepts?: { path: string }[], supersededBy?: unknown[], frontmatterSupersededBy?: string[] | null, connectionsSection?: { supersededBy?: { path: string }[] } | null }} CitedRow */

export const TOO_BIG_MEMBERS = 1500;
export const TOO_BIG_CONCEPTS = 12;
export const RESTRICTED = ['team-only', 'leadership'];
/** An area whose score reaches this needs its text refreshed. */
export const SCORE_THRESHOLD = 1;
/** After this many patches an area is rewritten from primary evidence. */
export const REWRITE_AFTER_PATCHES = 4;
/** Areas the weekly task refreshes by default. */
export const DEFAULT_TOP = 5;
export const PACKET_CLAIMS = 30;
export const GROUP_MAX = 10000;

/** The group keys membership reads: a record's concept paths and its tags, each as a set. */
export const MEMBERSHIP = [{ field: 'memberConcepts', mode: 'SET' }, { field: 'tags', mode: 'SET' }];

/** One `groupCounts` call as GraphQL text (an aliased root, so calls batch in one request). */
export function groupCountsCall(alias, keys, { filters = [], first = GROUP_MAX } = {}) {
  const key = (k) => `{field: ${JSON.stringify(k.field)}${k.mode ? `, mode: ${k.mode}` : ''}${k.bucket ? `, bucket: ${k.bucket}` : ''}}`;
  const filter = (f) => `{field: ${JSON.stringify(f.field)}, op: ${f.op}, value: ${JSON.stringify(f.value)}}`;
  const by = keys.map(key).join(', ');
  const where = filters.length ? `, filters: [${filters.map(filter).join(', ')}]` : '';
  return `${alias}: groupCounts(type: "Assertion", by: [${by}]${where}, first: ${first}) { total truncated groups { values count } }`;
}

/** The outline's grouped-count calls: membership, breakdowns, the time series and, when an
 * area has been summarized, one `since` call for claims created after the earliest
 * `summarizedAt`, by day and source. `computeOutline` gives each area the days after its own
 * `summarizedAt`. `from` is that earliest stamp, or null. */
/** A product scope adds the record's `products` set as each call's last key, so groups for
 * other products can be dropped while shared records (no products) stay in every scope. */
export const PRODUCTS = { field: 'products', mode: 'SET' };

export function outlineCalls(areas, { bucket = 'MONTH', product = '' } = {}) {
  const scoped = (keys) => (product ? [...keys, PRODUCTS] : keys);
  const calls = [
    groupCountsCall('members', scoped(MEMBERSHIP)),
    groupCountsCall('byKind', scoped([...MEMBERSHIP, { field: 'kind' }])),
    groupCountsCall('byConfidence', scoped([...MEMBERSHIP, { field: 'confidence' }])),
    groupCountsCall('bySensitivity', scoped([...MEMBERSHIP, { field: 'sensitivity' }])),
    groupCountsCall('byPeriod', scoped([...MEMBERSHIP, { field: 'createdTime', bucket }])),
  ];
  const from = sinceFrom(areas);
  if (from) calls.push(groupCountsCall('since', scoped([...MEMBERSHIP, { field: 'createdTime', bucket: 'DAY' }, { field: 'provenanceSource' }]), { filters: [{ field: 'createdTime', op: 'gt', value: from }] }));
  return { calls, from };
}

/** Whether a group from a product-scoped call belongs to `product` (its last key is the
 * record's products set; an empty set is shared). */
export function inProduct(group, product) {
  if (!product) return true;
  const products = group.values[group.values.length - 1] ?? [];
  return products.length === 0 || products.includes(product);
}

export const AREA_SELECTION = 'path title kbId parent { path } concepts { path } domains summarizedAt rewrittenAt patches pinX pinY audience content findingsSection { citedAssertions { path } }';
export const CITED_SELECTION = 'path kbId headline kind confidence createdAt updatedAt status withdrawnAt sensitivity tags memberConcepts { path } supersededBy { notePath } frontmatterSupersededBy connectionsSection { supersededBy { path } }';
export const CLAIM_SELECTION = 'path kbId headline kind confidence createdAt updatedAt sensitivity provenanceSource tags memberConcepts { path }';

const stem = (p) => String(p ?? '').replace(/\.md$/i, '');
const base = (p) => stem(p).split('/').pop();
const tagName = (t) => String(t).replace(/^#/, '');

/** Splits an Area body into its summary text and findings with their wikilink targets. */
export function parseAreaBody(markdown) {
  const body = String(markdown ?? '').replace(/^﻿/, '').replace(/\r\n?/g, '\n').replace(/^---\n[\s\S]*?\n---(?:\n|$)/, '');
  const sections = {};
  let current = null;
  for (const line of body.split('\n')) {
    const h = /^##\s+(.+?)\s*#*\s*$/.exec(line);
    if (h) { current = h[1].trim().toLowerCase(); sections[current] = []; continue; }
    if (/^#\s/.test(line)) { current = null; continue; }
    if (current) sections[current].push(line);
  }
  const summary = (sections.summary ?? []).join('\n').trim() || null;
  const findings = [];
  for (const line of sections.findings ?? []) {
    const item = /^\s*[-*+]\s+(.*)$/.exec(line);
    if (item) findings.push({ text: item[1].trim(), targets: [] });
    else if (findings.length && line.trim()) findings[findings.length - 1].text += ` ${line.trim()}`;
  }
  for (const f of findings) f.targets = [...new Set([...f.text.matchAll(/\[\[([^\]|#^]+)/g)].map((m) => m[1].trim()))];
  return { summary, findings };
}

/** Normalizes one `area` row (AREA_SELECTION) into an AreaNote. */
export function areaFromRow(row) {
  const { summary, findings } = parseAreaBody(row.content);
  const pin = Number.isFinite(row.pinX) && Number.isFinite(row.pinY) ? { x: clamp01(row.pinX), y: clamp01(row.pinY) } : null;
  return {
    path: row.path,
    id: row.kbId || base(row.path),
    title: row.title || base(row.path),
    parent: row.parent?.path ?? null,
    concepts: (row.concepts ?? []).map((c) => c.path).sort(),
    domains: (row.domains ?? []).map(tagName).sort(),
    summarizedAt: row.summarizedAt || null,
    rewrittenAt: row.rewrittenAt || null,
    patches: Number.isInteger(row.patches) ? row.patches : 0,
    pin,
    audience: row.audience === 'team' ? 'team' : 'client',
    summary,
    findings,
    cited: (row.findingsSection?.citedAssertions ?? []).map((a) => a.path),
  };
}

const clamp01 = (n) => Math.min(1, Math.max(0, n));

/** The area tree. A parent that is not an area, or a cycle, makes the area top-level here
 * (validation reports the cycle; this keeps every read finite). */
export function buildTree(areas) {
  const byPath = new Map(areas.map((a) => [a.path, a]));
  const parentOf = new Map();
  for (const a of areas) {
    let p = a.parent && byPath.has(a.parent) ? a.parent : null;
    const seen = new Set([a.path]);
    for (let q = p; q; q = byPath.get(q)?.parent ?? null) {
      if (seen.has(q)) { p = null; break; }
      seen.add(q);
      if (!byPath.has(q)) break;
    }
    parentOf.set(a.path, p);
  }
  const children = new Map(areas.map((a) => [a.path, []]));
  for (const a of areas) if (parentOf.get(a.path)) children.get(parentOf.get(a.path)).push(a.path);
  for (const list of children.values()) list.sort();
  const depth = new Map();
  const depthOf = (p) => depth.get(p) ?? (depth.set(p, parentOf.get(p) ? depthOf(parentOf.get(p)) + 1 : 0), depth.get(p));
  for (const a of areas) depthOf(a.path);
  const ancestors = (p) => { const out = []; for (let q = parentOf.get(p); q; q = parentOf.get(q)) out.push(q); return out; };
  const descendants = (p) => children.get(p).flatMap((c) => [c, ...descendants(c)]);
  const roots = areas.filter((a) => !parentOf.get(a.path)).map((a) => a.path).sort();
  return { byPath, parentOf, children, depth, roots, ancestors, descendants };
}

/** Matcher for a record's concept paths and tags: the areas it matches directly, every area
 * containing it (direct matches plus their ancestors), and its display home. */
export function membership(tree) {
  const byConcept = new Map();
  const byTag = new Map();
  for (const a of tree.byPath.values()) {
    for (const c of a.concepts) (byConcept.get(c) ?? byConcept.set(c, []).get(c)).push(a.path);
    for (const d of a.domains) (byTag.get(d) ?? byTag.set(d, []).get(d)).push(a.path);
  }
  const cache = new Map();
  return (concepts = [], tags = []) => {
    const key = `${concepts.join('\u0000')}\u0001${tags.join('\u0000')}`;
    let hit = cache.get(key);
    if (!hit) {
      const direct = new Set([...concepts.flatMap((c) => byConcept.get(c) ?? []), ...tags.map(tagName).flatMap((t) => byTag.get(t) ?? [])]);
      const all = new Set(direct);
      for (const p of direct) for (const q of tree.ancestors(p)) all.add(q);
      let home = null;
      for (const p of direct) if (!home || tree.depth.get(p) > tree.depth.get(home) || (tree.depth.get(p) === tree.depth.get(home) && idOf(tree, p) < idOf(tree, home))) home = p;
      hit = { areas: all, direct, home };
      cache.set(key, hit);
    }
    return hit;
  };
}

const idOf = (tree, p) => tree.byPath.get(p).id;

/** The area a view draws a record in once: the deepest area containing it, ties broken by
 * the lowest area id. Null for an unfiled record. */
export function displayHome(tree, concepts, tags) {
  return membership(tree)(concepts, tags).home;
}

/** The earliest `summarizedAt` (by time), where the one `since` call starts; null when no
 * area has been summarized. */
export function sinceFrom(areas) {
  const stamps = areas.map((a) => a.summarizedAt).filter((at) => at && !Number.isNaN(Date.parse(at)));
  return stamps.length ? stamps.reduce((x, y) => (Date.parse(y) < Date.parse(x) ? y : x)) : null;
}

/** The authored calendar day of date or datetime text, as `groupCounts` DAY buckets read it. */
const day = (at) => String(at ?? '').slice(0, 10);

export const isWithdrawn = (r) => !!r.withdrawnAt || ['withdrawn', 'retracted'].includes(String(r.status ?? '').toLowerCase());
export const isSuperseded = (r) => !!(r.supersededBy?.length || r.frontmatterSupersededBy?.length || r.connectionsSection?.supersededBy?.length);
const after = (a, b) => !!a && !!b && Date.parse(a) > Date.parse(b);

/** Checks each finding's citations (US4). A problem is one of: `uncited`, `unresolved`,
 * `not-member`, `withdrawn`, `superseded`, `edited` (updated after summarizedAt), or
 * `restricted` (team-only or leadership in a client area). */
export function verifyFindings(area, tree, citedRows, member = membership(tree)) {
  const rows = citedRows.filter((r) => area.cited.includes(r.path));
  const find = (target) => {
    const t = stem(target);
    return rows.find((r) => stem(r.path) === t) ?? rows.find((r) => base(r.path) === t.split('/').pop()) ?? null;
  };
  return area.findings.map((finding) => {
    const problems = [];
    if (!finding.targets.length) problems.push({ target: null, reason: 'uncited' });
    for (const target of finding.targets) {
      const row = find(target);
      if (!row) { problems.push({ target, reason: 'unresolved' }); continue; }
      const at = { target, path: row.path };
      if (!member((row.memberConcepts ?? []).map((c) => c.path).sort(), (row.tags ?? []).map(tagName).sort()).areas.has(area.path)) problems.push({ ...at, reason: 'not-member' });
      if (isWithdrawn(row)) problems.push({ ...at, reason: 'withdrawn' });
      if (isSuperseded(row)) problems.push({ ...at, reason: 'superseded' });
      if (after(row.updatedAt, area.summarizedAt)) problems.push({ ...at, reason: 'edited' });
      if (area.audience === 'client' && RESTRICTED.includes(row.sensitivity ?? '')) problems.push({ ...at, reason: 'restricted' });
    }
    const citations = finding.targets.map((target) => { const row = find(target); return { target, path: row?.path ?? null, headline: row?.headline ?? null }; });
    return { text: finding.text, ok: problems.length === 0, problems, citations };
  });
}

const add = (map, key, n) => map.set(key, (map.get(key) ?? 0) + n);

/** Live per-area facts from the outline's grouped counts (US3).
 * `counts` holds the `outlineCalls` results by alias; `cited` the CITED_SELECTION rows. */
export function computeOutline(areas, counts, cited = [], { product = '' } = {}) {
  const tree = buildTree(areas);
  const member = membership(tree);
  const per = new Map(areas.map((a) => [a.path, { members: 0, direct: 0, kinds: new Map(), confidence: new Map(), restricted: 0, periods: new Map(), shared: new Map() }]));
  let unfiled = 0;
  const each = (result, fn) => { for (const g of result?.groups ?? []) { if (!inProduct(g, product)) continue; const m = member(g.values[0] ?? [], g.values[1] ?? []); fn(g, m); } };
  let total = 0;
  each(counts.members, (g, m) => {
    total += g.count;
    if (!m.areas.size) unfiled += g.count;
    const list = [...m.areas];
    for (const p of list) {
      const s = per.get(p);
      s.members += g.count;
      if (m.direct.has(p)) s.direct += g.count;
      for (const q of list) if (q !== p) add(s.shared, q, g.count);
    }
  });
  const value = (g) => g.values[2]?.[0] ?? '';
  each(counts.byKind, (g, m) => { for (const p of m.areas) add(per.get(p).kinds, value(g), g.count); });
  each(counts.byConfidence, (g, m) => { for (const p of m.areas) add(per.get(p).confidence, value(g), g.count); });
  each(counts.bySensitivity, (g, m) => { for (const p of m.areas) if (RESTRICTED.includes(value(g))) per.get(p).restricted += g.count; });
  each(counts.byPeriod, (g, m) => { for (const p of m.areas) add(per.get(p).periods, value(g), g.count); });

  // Day-granular: a group counts for an area when its day falls after the summary's day, so
  // claims created later on the summary's own day wait for the next summary.
  const since = new Map();
  for (const a of areas) {
    if (!a.summarizedAt) continue;
    let claims = 0;
    const sources = new Set();
    each(counts.since, (g, m) => {
      if (!m.areas.has(a.path) || (g.values[2]?.[0] ?? '') <= day(a.summarizedAt)) return;
      claims += g.count;
      if (g.values[3]?.[0]) sources.add(g.values[3][0]);
    });
    since.set(a.path, { claims, sources: sources.size, truncated: !counts.since || counts.since.truncated });
  }

  const truncated = Object.entries(counts).filter(([, r]) => r?.truncated).map(([k]) => k);
  const related = (p) => {
    const kin = new Set([p, ...tree.ancestors(p), ...tree.descendants(p)]);
    return [...per.get(p).shared].filter(([q]) => !kin.has(q)).sort((x, y) => y[1] - x[1] || (x[0] < y[0] ? -1 : 1)).slice(0, 5).map(([path, shared]) => ({ path, shared }));
  };
  const rows = areas.map((a) => {
    const s = per.get(a.path);
    const findings = verifyFindings(a, tree, cited, member);
    const citedRows = cited.filter((r) => a.cited.includes(r.path));
    const sum = since.get(a.path);
    return {
      path: a.path, id: a.id, title: a.title, parent: tree.parentOf.get(a.path), depth: tree.depth.get(a.path),
      children: tree.children.get(a.path), concepts: a.concepts, domains: a.domains, audience: a.audience, pin: a.pin,
      summary: a.summary, summarizedAt: a.summarizedAt, rewrittenAt: a.rewrittenAt, patches: a.patches,
      members: s.members, direct: s.direct, restricted: s.restricted,
      kinds: Object.fromEntries(s.kinds), confidence: Object.fromEntries(s.confidence), periods: Object.fromEntries([...s.periods].sort()),
      risks: s.kinds.get('risk') ?? 0, decisions: s.kinds.get('decision') ?? 0,
      related: related(a.path),
      tooBig: s.members > TOO_BIG_MEMBERS || a.concepts.length > TOO_BIG_CONCEPTS,
      since: sum ? {
        claims: sum.claims, sources: sum.sources, partial: sum.truncated,
        edited: citedRows.filter((r) => after(r.updatedAt, a.summarizedAt)).map((r) => r.path),
        superseded: citedRows.filter(isSuperseded).map((r) => r.path),
        withdrawn: citedRows.filter(isWithdrawn).map((r) => r.path),
      } : null,
      findings,
      failing: findings.filter((f) => !f.ok).length,
    };
  });
  return { areas: rows, total, unfiled, truncated, roots: tree.roots };
}

/** Every Area note, through `gql(query) → data` (a code-mode, CLI or kit client). */
export async function readAreaNotes(gql) {
  return (await gql(`{ area(first: 1000) { ${AREA_SELECTION} } }`)).area.map(areaFromRow);
}

/** The CITED_SELECTION rows for these assertion paths. */
export async function readCitedRows(gql, paths) {
  if (!paths.length) return [];
  return (await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(paths)}}], first: ${paths.length}) { ${CITED_SELECTION} } }`)).r;
}

/** Areas, the live outline and its ranking, in three requests. `outline` is null with no areas. */
export async function readAreaOutline(gql) {
  const areas = await readAreaNotes(gql);
  if (!areas.length) return { areas, outline: null, ranked: [] };
  let counts;
  try {
    counts = await gql(`{ ${outlineCalls(areas).calls.join('\n')} }`);
  } catch (err) {
    if (/groupCounts/.test(err.message)) throw new Error(`this Rhizome build has no groupCounts read (SPEC-0145); update Rhizome (${err.message.split('; ')[0]})`);
    throw err;
  }
  const outline = computeOutline(areas, counts, await readCitedRows(gql, [...new Set(areas.flatMap((a) => a.cited))]));
  return { areas, outline, ranked: scoreAreas(outline) };
}

/** The badge a view shows beside an area's summary. */
export function badge(area, locale = 'en-US') {
  if (!area.summarizedAt || !area.summary) return 'Not summarized yet';
  const day = new Date(area.summarizedAt).toLocaleDateString(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' });
  const n = area.since?.claims ?? 0;
  return `Summarized ${day}, ${n} newer claim${n === 1 ? '' : 's'}`;
}

/** Ranks areas for the weekly refresh (US5). Each signal is reported; a failing finding is a
 * hard trigger. Top-level areas weigh more because more people read them. */
export function scoreAreas(outline) {
  const byPath = new Map(outline.areas.map((a) => [a.path, a]));
  const unfiledShare = outline.total ? outline.unfiled / outline.total : 0;
  return outline.areas.map((a) => {
    const siblings = (a.parent ? byPath.get(a.parent).children : outline.roots).filter((p) => p !== a.path);
    const overlap = a.members ? Math.max(0, ...a.related.filter((r) => siblings.includes(r.path)).map((r) => r.shared / a.members)) : 0;
    const signals = {
      rot: a.failing,
      missing: a.summary ? 0 : 1,
      churn: a.summary && a.since ? Math.min(1, (a.since.claims + a.since.edited.length) / Math.max(a.members, 1)) : 0,
      patches: a.patches,
      unfiled: a.depth === 0 ? unfiledShare : 0,
      overlap,
    };
    const weight = a.depth === 0 ? 1.5 : a.depth === 1 ? 1.2 : 1;
    const score = (signals.rot ? 10 : 0) + weight * (2 * signals.missing + 3 * signals.churn + 0.25 * signals.patches + 0.5 * signals.unfiled + signals.overlap);
    return { path: a.path, title: a.title, depth: a.depth, score: Math.round(score * 100) / 100, hard: signals.rot > 0, weight, signals };
  }).sort((x, y) => y.score - x.score || (x.path < y.path ? -1 : 1));
}

/** The areas one run refreshes, ordered leaves first: every area with no summary yet (outside
 * the budget, so a first run covers them all), then the top `k` summarized areas at or above the
 * threshold, each `patch` or `rewrite` (after REWRITE_AFTER_PATCHES patches), plus one rotating
 * quiet area rewritten from primary evidence when a slot is left (the one rewritten longest ago). */
export function selectRefresh(outline, ranked, k = DEFAULT_TOP) {
  const byPath = new Map(outline.areas.map((a) => [a.path, a]));
  const fresh = ranked.filter((r) => !byPath.get(r.path).summary).map((r) => ({ path: r.path, mode: 'rewrite' }));
  const picked = ranked.filter((r) => byPath.get(r.path).summary && r.score >= SCORE_THRESHOLD).slice(0, k)
    .map((r) => ({ path: r.path, mode: byPath.get(r.path).patches >= REWRITE_AFTER_PATCHES ? 'rewrite' : 'patch' }));
  if (picked.length < k) {
    const quiet = outline.areas.filter((a) => a.summary && !picked.some((p) => p.path === a.path))
      .sort((x, y) => String(x.rewrittenAt ?? x.summarizedAt ?? '').localeCompare(String(y.rewrittenAt ?? y.summarizedAt ?? '')) || (x.path < y.path ? -1 : 1))[0];
    if (quiet) picked.push({ path: quiet.path, mode: 'rewrite', quiet: true });
  }
  return [...fresh, ...picked].sort((x, y) => byPath.get(y.path).depth - byPath.get(x.path).depth || (x.path < y.path ? -1 : 1));
}

const KIND_RANK = { decision: 0, risk: 1 };
const SAMPLE_RULE = "round-robin across the area's concepts and domain tags, balancing kinds (decisions and risks get a double share); decisions, then risks, then validated claims first, newest first within each";

/** Chooses up to `limit` packet claims (US5) from eligible member rows, in priority order, with
 * the rule that chose them and `of`, the number of candidates. With `since` (a patch) claims
 * created or updated after it come first, newest first, and the sample fills the rest. A rewrite
 * is all sample. Rows carry kind, confidence, createdAt, updatedAt, tags and memberConcepts. */
export function pickClaims(rows, { concepts = [], domains = [] }, { since = null, limit = PACKET_CLAIMS } = {}) {
  const stamp = (r) => ((r.updatedAt ?? '') > (r.createdAt ?? '') ? r.updatedAt : r.createdAt ?? '');
  const newest = (x, y) => (stamp(y) < stamp(x) ? -1 : stamp(y) > stamp(x) ? 1 : x.path < y.path ? -1 : 1);
  const rank = (r) => 2 * (KIND_RANK[r.kind] ?? 2) + (r.confidence === 'validated' ? 0 : 1);
  const changed = since ? rows.filter((r) => after(r.createdAt, since) || after(r.updatedAt, since)).sort(newest) : [];
  const picks = changed.slice(0, limit);
  const taken = new Set(picks.map((r) => r.path));
  const inConcepts = new Set(concepts);
  const inDomains = new Set(domains);
  const queues = new Map();
  for (const r of rows.filter((x) => !taken.has(x.path)).sort((x, y) => rank(x) - rank(y) || newest(x, y))) {
    const groups = [...(r.memberConcepts ?? []).map((c) => c.path).filter((c) => inConcepts.has(c)), ...(r.tags ?? []).map(tagName).filter((t) => inDomains.has(t))];
    for (const g of groups.length ? groups : ['']) (queues.get(g) ?? queues.set(g, []).get(g)).push(r);
  }
  // Kinds balance by share; decisions and risks may take twice the share of any other kind.
  const kinds = new Map();
  const share = (r) => (kinds.get(r.kind) ?? 0) / (r.kind in KIND_RANK ? 2 : 1);
  const order = [...queues.keys()].sort();
  for (let progressed = true; progressed && picks.length < limit;) {
    progressed = false;
    for (const g of order) {
      if (picks.length >= limit) break;
      const queue = queues.get(g);
      let best = -1;
      for (let i = 0; i < queue.length; i++) {
        if (taken.has(queue[i].path)) continue;
        if (best < 0 || share(queue[i]) < share(queue[best])) best = i;
      }
      if (best < 0) continue;
      const r = queue[best];
      taken.add(r.path);
      picks.push(r);
      add(kinds, r.kind, 1);
      progressed = true;
    }
  }
  const rule = since ? `created or updated after summarizedAt, newest first; then ${SAMPLE_RULE}` : SAMPLE_RULE;
  return { claims: picks, selection: { rule, of: rows.length, ...(since ? { changed: changed.length } : {}) } };
}

/** Structure proposals for a person, top-down: too big, sibling overlap, unfiled claims. */
export function structureProposals(outline, ranked) {
  const out = [];
  if (outline.unfiled) out.push({ kind: 'unfiled', detail: `${outline.unfiled} of ${outline.total} claims are in no area; consider linking their concepts or domain tags to an area.` });
  const byDepth = [...outline.areas].sort((x, y) => x.depth - y.depth || (x.path < y.path ? -1 : 1));
  for (const a of byDepth) {
    if (a.tooBig) out.push({ kind: 'too-big', path: a.path, detail: `${a.title}: ${a.members} members, ${a.concepts.length} direct concepts; consider splitting it into child areas.` });
    const r = ranked.find((x) => x.path === a.path);
    if (r?.signals.overlap >= 0.5) out.push({ kind: 'overlap', path: a.path, detail: `${a.title} shares ${Math.round(r.signals.overlap * 100)}% of its members with a sibling; consider merging or sharpening the boundary.` });
  }
  return out;
}

/** 32-bit FNV-1a hash of a stable id. */
export function hash32(id) {
  let h = 0x811c9dc5;
  for (const ch of String(id)) { h ^= ch.codePointAt(0); h = Math.imul(h, 0x01000193) >>> 0; }
  return h >>> 0;
}

/** A deterministic angle (radians) and a 0..1 jitter for an id: positions never depend on
 * other records, so adding claims, concepts or areas never moves what is already drawn. */
export function seed(id) {
  const h = hash32(id);
  return { angle: ((h & 0xffff) / 0x10000) * 2 * Math.PI, jitter: (h >>> 16) / 0x10000 };
}

/** Deterministic positions in the unit square for every area: top-level areas on a ring
 * (or at their `pin`), children around their parent at a radius that shrinks with depth. */
export function layoutSeeds(tree) {
  const out = new Map();
  const place = (path, cx, cy, r) => {
    const a = tree.byPath.get(path);
    const s = seed(a.id);
    const top = !tree.parentOf.get(path);
    const pos = top && a.pin ? a.pin : { x: clamp01(cx + r * (0.75 + 0.25 * s.jitter) * Math.cos(s.angle)), y: clamp01(cy + r * (0.75 + 0.25 * s.jitter) * Math.sin(s.angle)) };
    out.set(path, { ...pos, angle: s.angle });
    for (const c of tree.children.get(path)) place(c, pos.x, pos.y, r * 0.4);
  };
  for (const root of tree.roots) place(root, 0.5, 0.5, 0.35);
  return out;
}
