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
 * Counts come from `groupCounts` with the area tree passed as classes (`areaVariables`): the
 * area key reads a record's concepts and tags together and replaces them with the labels of the
 * areas holding them, so the index counts each area's distinct members directly and the result
 * stays a few groups per area however many concept and tag combinations the records carry.
 */

import { isRestrictedSensitivity } from './modeling-core.mjs';

/** @typedef {{ values: string[][], count: number, distinct?: number | null }} Group */
/** @typedef {{ total: number, truncated: boolean, groups: Group[] }} GroupCounts */
/** @typedef {{ text: string, targets: string[] }} Finding */
/** @typedef {{ path: string, id: string, title: string, parent: string | null, concepts: string[], conceptProducts?: Record<string, string[]>, domains: string[], products: string[], summarizedAt: string | null, rewrittenAt: string | null, patches: number, pin: { x: number, y: number } | null, audience: 'client' | 'team', summary: string | null, findings: Finding[], cited: string[], links?: string[], resolved?: Record<string, string | null> }} AreaNote */
/** @typedef {{ path: string, kbId?: string | null, headline?: string | null, createdAt?: string | null, updatedAt?: string | null, status?: string | null, withdrawnAt?: string | null, sensitivity?: string | null, products?: string[] | null, tags?: string[] | null, memberConcepts?: { path: string }[], supersededBy?: unknown[], frontmatterSupersededBy?: string[] | null, connectionsSection?: { supersededBy?: { path: string }[] } | null }} CitedRow */

export const TOO_BIG_MEMBERS = 1500;
export const TOO_BIG_CONCEPTS = 12;
export const isRestricted = (row) => isRestrictedSensitivity(row?.sensitivity);
/** Claims a concept or domain tag needs before leaving it in no area is worth a paid run. */
export const MIN_PLACE_CLAIMS = 3;
/** Statuses that close a risk or a question; anything else (or none) is open. Views, code
 * mode, and maintenance packets share this one rule. */
const CLOSED_STATUS = /^(closed|resolved|mitigated|answered|accepted|retired|done|withdrawn|superseded)$/i;
export const isOpenStatus = (status) => !status || !CLOSED_STATUS.test(status);
/** Whether a record is in the selected product scope (empty product = all; a record with no
 * products is shared and stays in every product's scope). */
export const matchesProduct = (products, product) => !product || !products?.length || products.includes(product);
/** Whether a record carries at least one of `domains` by exact authored tag spelling (with or
 * without a leading `#`), matching `groupCounts` and `verifyFindings`. */
export function hasExactDomainTag(tags, domains) {
  if (!tags?.length || !domains?.length) return false;
  const want = new Set(domains.map(tagName));
  return tags.some((t) => want.has(tagName(t)));
}
/** An area whose score, before overlap, reaches this needs its text refreshed (`scoreAreas`). */
export const SCORE_THRESHOLD = 1;
/** After this many patches an area is rewritten from primary evidence. */
export const REWRITE_AFTER_PATCHES = 4;
/** Areas the weekly task refreshes by default. */
export const DEFAULT_TOP = 5;
export const PACKET_CLAIMS = 30;
export const GROUP_MAX = 10000;

/** Area keys: a record's concepts and tags, replaced by the labels of the areas holding them
 * (EACH, so a record counts once in every area containing it; none for an unfiled record).
 * `$areas` labels each area with its own and its descendants' concepts and domains, `$direct`
 * with its own only, `$tops` the top-level areas with theirs and all their descendants'.
 * `HOME` keeps one area per record, its home (`membership`): `$homes` lists the areas with their
 * own concepts and domains, deepest first, and `firstClass` keeps the first that matches. */
export const AREA = { field: 'memberConcepts', also: ['tags'], classes: '$areas' };
export const DIRECT = { ...AREA, classes: '$direct' };
export const TOP = { ...AREA, classes: '$tops' };
export const HOME = { ...AREA, classes: '$homes', firstClass: true };

/** One `groupCounts` call as GraphQL text (an aliased root, so calls batch in one request).
 * `classes` is GraphQL text, normally a variable from `areaVariables`. `distinct` counts a
 * key's distinct values per group. */
export function groupCountsCall(alias, keys, { filters = [], first = GROUP_MAX, distinct = null } = {}) {
  const key = (k) => `{field: ${JSON.stringify(k.field)}${k.mode ? `, mode: ${k.mode}` : ''}${k.bucket ? `, bucket: ${k.bucket}` : ''}${k.also ? `, also: ${JSON.stringify(k.also)}` : ''}${k.classes ? `, classes: ${k.classes}` : ''}${k.firstClass ? ', firstClass: true' : ''}${k.required ? ', required: true' : ''}}`;
  const filter = (f) => `{field: ${JSON.stringify(f.field)}, op: ${f.op}, ${f.values ? `values: ${JSON.stringify(f.values)}` : `value: ${JSON.stringify(f.value)}`}}`;
  const by = keys.map(key).join(', ');
  const where = filters.length ? `, filters: [${filters.map(filter).join(', ')}]` : '';
  const unique = distinct ? `, distinct: ${key(distinct)}` : '';
  return `${alias}: groupCounts(type: "Assertion", by: [${by}]${where}${unique}, first: ${first}) { total truncated groups { values count${distinct ? ' distinct' : ''} } }`;
}

/** The class lists the area keys name, from the area tree. A domain matches a record tag with
 * or without its leading `#`, as `membership` reads tags. */
export function areaVariables(tree) {
  const classes = (paths, scope) => paths.map((p) => {
    const values = new Set();
    for (const q of scope(p)) {
      const a = tree.byPath.get(q);
      for (const c of a.concepts) values.add(c);
      for (const d of a.domains) values.add(d).add(`#${d}`);
    }
    return { label: p, values: [...values].sort() };
  });
  const all = [...tree.byPath.keys()].sort();
  const closure = (p) => [p, ...tree.descendants(p)];
  // membership's home order: deepest first, then by id.
  const homes = [...all].sort((p, q) => tree.depth.get(q) - tree.depth.get(p) || (idOf(tree, p) < idOf(tree, q) ? -1 : idOf(tree, p) > idOf(tree, q) ? 1 : 0));
  return { areas: classes(all, closure), direct: classes(all, (p) => [p]), tops: classes(tree.roots, closure), homes: classes(homes, (p) => [p]) };
}

/** One request from aliased calls, declaring the area class variables the calls name. */
export function groupCountsQuery(calls, variables) {
  const used = Object.keys(variables).filter((v) => calls.some((c) => c.includes(`$${v}`)));
  const declared = used.length ? `query Outline(${used.map((v) => `$${v}: [GroupClassInput!]!`).join(', ')}) ` : '';
  return { query: `${declared}{\n${calls.join('\n')}\n}`, variables: Object.fromEntries(used.map((v) => [v, variables[v]])) };
}

/** A product scope's last key: a record in the scope (one naming the product, or a shared
 * one with no products) takes the product as its value, and `required` drops any other
 * record, as a filter would. Every in-scope record of a group lands in one group, so a
 * group's distinct count stays exact and a scope adds no groups. */
export const productKey = (product) => ({ field: 'products', classes: `[{label: ${JSON.stringify(product)}, values: [${JSON.stringify(product)}], missing: true}]`, required: true });

/** `keys` with the product scope's key last, when there is a scope. */
export const scopedKeys = (keys, product) => (product ? [...keys, productKey(product)] : keys);

/** The distinct valid `summarizedAt` stamps, sorted; `since<i>` counts claims created after
 * stamp i. */
export function sinceStamps(areas) {
  return [...new Set(areas.map((a) => a.summarizedAt).filter((at) => at && !Number.isNaN(Date.parse(at))))].sort();
}

/** The outline's grouped-count calls, as `computeOutline` reads them: whole-scope kinds and
 * confidence (`scope`), area pairs (members on the diagonal, shared members off it, unfiled in
 * the group with no area), direct members, per-area breakdowns, the period series, and one
 * `since<i>` call per summary stamp counting claims created after it, with their distinct
 * sources. Run them with `groupCountsQuery(calls, areaVariables(tree))`. */
export function outlineCalls(areas, { bucket = 'MONTH', product = '' } = {}) {
  const scoped = (keys) => scopedKeys(keys, product);
  const calls = [
    groupCountsCall('scope', scoped([{ field: 'kind' }, { field: 'confidence' }])),
    groupCountsCall('pairs', scoped([AREA, AREA])),
    groupCountsCall('direct', scoped([DIRECT])),
    groupCountsCall('kindConfidence', scoped([AREA, { field: 'kind' }, { field: 'confidence' }])),
    groupCountsCall('sensitivity', scoped([AREA, { field: 'sensitivity' }])),
    groupCountsCall('periods', scoped([AREA, { field: 'createdTime', bucket }])),
    groupCountsCall('riskStatus', scoped([AREA, { field: 'status' }]), { filters: [{ field: 'kind', op: 'eq', value: 'risk' }] }),
  ];
  sinceStamps(areas).forEach((at, i) => calls.push(groupCountsCall(`since${i}`, scoped([AREA]), { filters: [{ field: 'createdTime', op: 'gt', value: new Date(at).toISOString() }], distinct: { field: 'provenanceSource' } })));
  return calls;
}

/** Whether a group from a product-scoped call is in the scope (its last key, `productKey`,
 * holds the product); the server already drops the rest. */
export function inProduct(group, product) {
  return !product || (group.values[group.values.length - 1] ?? []).includes(product);
}

export const AREA_SELECTION = 'path title kbId parent { path } concepts { path products } domains products summarizedAt rewrittenAt patches pinX pinY audience content linked(type: "Assertion", first: 1000) { path } findingsSection { citedAssertions { path } }';
export const CITED_SELECTION = 'path kbId headline kind confidence createdAt updatedAt status withdrawnAt sensitivity products tags memberConcepts { path } supersededBy { notePath } frontmatterSupersededBy connectionsSection { supersededBy { path } }';
export const CLAIM_SELECTION = 'path kbId headline kind confidence createdAt updatedAt sensitivity provenanceSource tags memberConcepts { path }';

const stem = (p) => String(p ?? '').replace(/\.md$/i, '');
const base = (p) => stem(p).split('/').pop();
const tagName = (t) => String(t).replace(/^#/, '');

/** The distinct wikilink targets in a text. */
export const linkTargets = (text) => [...new Set([...text.matchAll(/\[\[([^\[\]|#]+)/g)].map((m) => m[1].trim()))];

/** Whether a line is a heading by the `===` or `---` under it. */
export const isUnderlined = (lines, i) => /^[^\s>#*+-]/.test(lines[i]) && /^(?:=+|-+)\s*$/.test(lines[i + 1] ?? '');

/** Splits an Area body into its summary text and findings with their wikilink targets. */
export function parseAreaBody(markdown) {
  const body = String(markdown ?? '').replace(/^﻿/, '').replace(/\r\n?/g, '\n').replace(/^---\n[\s\S]*?\n---(?:\n|$)/, '');
  const sections = {};
  let current = null;
  const lines = body.split('\n');
  for (const [i, line] of lines.entries()) {
    if (isUnderlined(lines, i)) { current = null; continue; }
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
  for (const f of findings) f.targets = linkTargets(f.text);
  return { summary, findings };
}

/** Normalizes one `area` row (AREA_SELECTION) into an AreaNote. */
export function areaFromRow(row) {
  const { summary, findings } = parseAreaBody(row.content);
  const audience = row.audience === 'team' ? 'team' : 'client';
  const pin = Number.isFinite(row.pinX) && Number.isFinite(row.pinY) ? { x: clamp01(row.pinX), y: clamp01(row.pinY) } : null;
  return {
    path: row.path,
    id: row.kbId || base(row.path),
    title: row.title || base(row.path),
    parent: row.parent?.path ?? null,
    concepts: (row.concepts ?? []).map((c) => c.path).sort(),
    conceptProducts: Object.fromEntries((row.concepts ?? []).filter((c) => c.products !== undefined).map((c) => [c.path, (c.products ?? []).filter(Boolean).sort()])),
    domains: (row.domains ?? []).map(tagName).sort(),
    products: (row.products ?? []).filter(Boolean).sort(),
    summarizedAt: row.summarizedAt || null,
    rewrittenAt: row.rewrittenAt || null,
    patches: Number.isInteger(row.patches) ? row.patches : 0,
    pin,
    audience,
    summary,
    findings,
    cited: (row.findingsSection?.citedAssertions ?? []).map((a) => a.path),
    links: (row.linked ?? []).map((a) => a.path),
    unchecked: audience === 'client' && linksUnchecked({ summary, findings }, row.content ?? ''),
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

export const isWithdrawn = (r) => !!r.withdrawnAt || ['withdrawn', 'retracted'].includes(String(r.status ?? '').toLowerCase());
export const isSuperseded = (r) => String(r.status ?? '').toLowerCase() === 'superseded' || !!(r.supersededBy?.length || r.frontmatterSupersededBy?.length || r.connectionsSection?.supersededBy?.length);
const after = (a, b) => !!a && !!b && Date.parse(a) > Date.parse(b);

const ownText = (area) => [area.summary ?? '', ...area.findings.map((f) => f.text)].join('\n');
const NOT_WEB = String.raw`\s*<?(?![\s<]|https?:|mailto:|#|$)`;
const INLINE_LINK = new RegExp(String.raw`\]\(${NOT_WEB}`, 'i');
const TAG_OR_AUTOLINK = /<(?!https?:|mailto:)[a-z/!?]/i;
const ESCAPED_WIKILINK = /\[\[[^\]|]*(?:\\|&#?\w+;)/;
const PLAIN_WIKILINK = /\[\[[\p{L}\p{N} _./'’&,()+^-]+(?:#[^[\]|]*)?(?:\|[^[\]]*)?\]\]/gu;
const LABEL = String.raw`\[((?:\\.|[^\[\]\\])+)\]`;
const labels = (text, after = '') => [...text.matchAll(new RegExp(LABEL + after, 'gi'))].map((m) => m[1].replace(/[\s>]+/g, ' ').trim().toLowerCase().toUpperCase());
/** Whether an area's summary or findings may link to a note other than by wikilink. The index leaves
 * those links out, so a claim behind one can't be checked. This allows only what is safe (prose,
 * wikilinks to an ordinary file name, web links) and counts anything else Markdown could read as a link: `](`, a tag, or
 * brackets while `note` defines a link anywhere. */
export function linksUnchecked(area, note) {
  const text = ownText(area);
  if ([INLINE_LINK, TAG_OR_AUTOLINK, ESCAPED_WIKILINK].some((link) => link.test(text))) return true;
  if (text.replace(PLAIN_WIKILINK, ' ').includes('[[')) return true;
  const defined = new Set(labels(note, `:${NOT_WEB}`));
  if (!defined.size) return false;
  return text.replace(/\[\[[^[\]]+\]\](?!\[(?!\[))|\[[^[\]]*\]\([^)]*\)/g, ' ').includes('[') || labels(text).some((label) => defined.has(label));
}
/** The ways Rhizome reads a wikilink target: as a link, which follows aliases, then as a path, from the note's folder, by file name. */
const readings = (area, target) => {
  const parts = [];
  for (const p of `${area.path}/../${target}`.split('/')) if (p === '..') parts.pop(); else if (p !== '.') parts.push(p);
  return [`[[${target}]]`, target, parts.join('/'), base(target)];
};

/** The claims an area's summary and findings link to, from targets `resolveText` resolved. */
const textLinks = (area) => [...new Set(linkTargets(ownText(area)).map((t) => readings(area, t).map((r) => area.resolved?.[r]).find(Boolean)).filter(Boolean))];

/** `areas` with every claim link in their summaries and findings resolved, in as few queries as they
 * fit: code mode queues only 32 calls, fewer than a knowledge base has notes. */
export async function resolveText(gql, areas) {
  const targets = areas.flatMap((a) => linkTargets(ownText(a)).flatMap((t) => readings(a, t)));
  const resolved = await resolveTargets(gql, [{ findings: [{ targets }] }]);
  // One merged map for all areas that came with the same one: a copy each would grow with areas times links.
  const merged = new Map([...new Set(areas.map((a) => a.resolved))].map((r) => [r, { ...r, ...resolved }]));
  return areas.map((a) => ({ ...a, resolved: merged.get(a.resolved) }));
}

/** `areas`, with `change` applied to those that `need` it, in one call. */
const some = async (areas, need, change) => {
  const chosen = areas.filter(need);
  const changed = new Map((chosen.length ? await change(chosen) : []).map((a, i) => [chosen[i], a]));
  return areas.map((a) => changed.get(a) ?? a);
};

/** `areas`, with the text of each that links to a claim its audience may not see resolved. */
export const resolveRestricted = (gql, areas, rows) => some(areas, (a) => restrictedLinks(a, rows).outside.length, (chosen) => resolveText(gql, chosen));

/** The claims a client area links to that its audience may not see: `ours` in the summary and findings,
 * which a refresh rewrites, and `outside` them, which only a person can fix. From the index, so it
 * holds however the text spells the link. Needs `resolveText` to tell the two apart. */
export const restrictedLinks = (area, rows) => {
  if (area.audience !== 'client') return { ours: [], outside: [] };
  const links = new Set([...area.cited, ...(area.links ?? [])]);
  const paths = rows.filter((r) => links.has(r.path) && isRestricted(r)).map((r) => r.path);
  const inText = new Set(textLinks(area));
  return { ours: paths.filter((p) => inText.has(p)), outside: paths.filter((p) => !inText.has(p)) };
};

/** For each note, the claims a client reader may not see that its `text` links to. */
export async function restrictedInText(gql, notes) {
  const texts = await resolveText(gql, notes.map(({ path, text }) => ({ path, summary: text, findings: [] })));
  const links = [...new Set(Object.values(texts[0]?.resolved ?? {}).filter(Boolean))];
  const order = new Map((await readCitedRows(gql, links)).filter(isRestricted).map((r, i) => [r.path, i]));
  return texts.map((t) => textLinks(t).filter((p) => order.has(p)).sort((a, b) => order.get(a) - order.get(b)));
}

/** Checks each finding's citations (US4). A problem is one of: `uncited`, `unresolved`,
 * `not-member`, `withdrawn`, `superseded`, `edited` (updated after summarizedAt), or
 * `restricted` (a label clients never see, in a client area). When `area.resolved` carries each
 * target's resolution from GraphQL `resolve(ref:)`, verification uses it directly; otherwise an
 * explicit path never falls back to basename and ambiguous basenames fail as unresolved.
 * Restricted citations in a client area keep their problem reason with a redacted headline.
 * `isMember(row)` replaces area membership for other owners, such as a neighborhood (SPEC-0146),
 * so one verifier serves both; `tree` and `member` are then unused. */
export function verifyFindings(area, tree, citedRows, member, { isMember } = {}) {
  if (!isMember) {
    const m = member ?? membership(tree);
    isMember = (row) => m((row.memberConcepts ?? []).map((c) => c.path).sort(), (row.tags ?? []).map(tagName).sort()).areas.has(area.path);
  }
  const rows = citedRows.filter((r) => area.cited.includes(r.path));
  const rowsByPath = new Map(rows.map((r) => [r.path, r]));
  const find = (target) => {
    if (area.resolved && Object.hasOwn(area.resolved, target)) {
      const resolvedPath = area.resolved[target];
      return resolvedPath ? (rowsByPath.get(resolvedPath) ?? null) : null;
    }
    const t = stem(target);
    const exact = rows.filter((r) => stem(r.path) === t);
    if (exact.length === 1) return exact[0];
    if (exact.length > 1 || t.includes('/')) return null;
    const byBase = rows.filter((r) => base(r.path) === t);
    return byBase.length === 1 ? byBase[0] : null;
  };
  return area.findings.map((finding) => {
    const problems = [];
    if (!finding.targets.length) problems.push({ target: null, reason: 'uncited' });
    const restrictedTargets = new Set();
    for (const target of finding.targets) {
      const row = find(target);
      if (!row) { problems.push({ target, reason: 'unresolved' }); continue; }
      const at = { target, path: row.path };
      if (!isMember(row)) problems.push({ ...at, reason: 'not-member' });
      if (isWithdrawn(row)) problems.push({ ...at, reason: 'withdrawn' });
      if (isSuperseded(row)) problems.push({ ...at, reason: 'superseded' });
      if (after(row.updatedAt, area.summarizedAt)) problems.push({ ...at, reason: 'edited' });
      if (area.audience === 'client' && isRestricted(row)) {
        problems.push({ ...at, reason: 'restricted' });
        restrictedTargets.add(target);
      }
    }
    const citations = finding.targets.map((target) => {
      const row = find(target);
      const redacted = restrictedTargets.has(target);
      return { target, path: row?.path ?? null, headline: redacted ? null : (row?.headline ?? null) };
    });
    return { text: finding.text, ok: problems.length === 0, problems, citations };
  });
}

const add = (map, key, n) => map.set(key, (map.get(key) ?? 0) + n);

/** Live per-area facts from the outline's grouped counts (US3).
 * `counts` holds the `outlineCalls` results by alias; `cited` the CITED_SELECTION rows. */
export function computeOutline(areas, counts, cited = [], { product = '' } = {}) {
  const tree = buildTree(areas);
  const member = membership(tree);
  const per = new Map(areas.map((a) => [a.path, { members: 0, direct: 0, kinds: new Map(), confidence: new Map(), kindConfidence: {}, restricted: 0, periods: new Map(), shared: new Map(), risks: 0 }]));
  // Each group's values: [area label or none, ...other keys, products?]. A label the tree no
  // longer holds (a stale class list) is skipped.
  const each = (result, fn) => { for (const g of result?.groups ?? []) if (inProduct(g, product)) fn(g, per.get(g.values[0]?.[0] ?? '')); };
  const value = (g, i = 1) => g.values[i]?.[0] ?? '';
  let total = 0;
  const kinds = new Map();
  const confidence = new Map();
  for (const g of counts.scope?.groups ?? []) {
    if (!inProduct(g, product)) continue;
    total += g.count;
    add(kinds, value(g, 0), g.count);
    add(confidence, value(g, 1), g.count);
  }
  let unfiled = 0;
  each(counts.pairs, (g, s) => {
    const other = value(g);
    if (!s) { if (!other) unfiled += g.count; return; }
    if (other === g.values[0][0]) s.members += g.count;
    else if (other) add(s.shared, other, g.count);
  });
  each(counts.direct, (g, s) => { if (s) s.direct += g.count; });
  each(counts.kindConfidence, (g, s) => {
    if (!s) return;
    const [k, c] = [value(g), value(g, 2)];
    add(s.kinds, k, g.count);
    add(s.confidence, c, g.count);
    const row = (s.kindConfidence[k] ??= {});
    row[c] = (row[c] ?? 0) + g.count;
  });
  each(counts.sensitivity, (g, s) => { if (s && isRestrictedSensitivity(value(g))) s.restricted += g.count; });
  each(counts.periods, (g, s) => { if (s) add(s.periods, value(g), g.count); });
  each(counts.riskStatus, (g, s) => { if (s && isOpenStatus(value(g))) s.risks += g.count; });

  // Claims created after the area's summarizedAt (by time), and their distinct sources.
  const stamps = sinceStamps(areas);
  const since = new Map();
  for (const a of areas) {
    if (!a.summarizedAt) continue;
    const result = counts[`since${stamps.indexOf(a.summarizedAt)}`];
    let claims = 0;
    let sources = 0;
    each(result, (g, s) => { if (s && g.values[0][0] === a.path) { claims += g.count; sources += g.distinct ?? 0; } });
    since.set(a.path, { claims, sources, truncated: !result || result.truncated });
  }

  const truncated = Object.entries(counts).filter(([, r]) => r?.truncated).map(([k]) => k);
  const live = counts.live && !counts.live.truncated ? liveCounts(counts.live) : null;
  const citable = (a) => { const n = live.get(a.path) ?? { claims: 0, restricted: 0 }; return n.claims - (a.audience === 'client' ? n.restricted : 0); };
  const related = (p) => {
    const kin = new Set([p, ...tree.ancestors(p), ...tree.descendants(p)]);
    return [...per.get(p).shared].filter(([q]) => !kin.has(q)).sort((x, y) => y[1] - x[1] || (x[0] < y[0] ? -1 : 1)).slice(0, 5).map(([path, shared]) => ({ path, shared }));
  };
  const rows = areas.map((a) => {
    const s = per.get(a.path);
    const findings = verifyFindings(a, tree, cited, member);
    const citedRows = cited.filter((r) => a.cited.includes(r.path));
    const sum = since.get(a.path);
    const restricted = restrictedLinks(a, cited);
    return {
      path: a.path, id: a.id, title: a.title, parent: tree.parentOf.get(a.path), depth: tree.depth.get(a.path),
      children: tree.children.get(a.path), concepts: a.concepts, domains: a.domains, products: a.products ?? [], audience: a.audience, pin: a.pin,
      summary: a.summary, summarizedAt: a.summarizedAt, rewrittenAt: a.rewrittenAt, patches: a.patches,
      members: s.members, direct: s.direct, restricted: s.restricted,
      // Live claims its audience may see; null when not counted (`readAreaOutline` counts them).
      citable: live && citable(a),
      kinds: Object.fromEntries(s.kinds), confidence: Object.fromEntries(s.confidence), kindConfidence: s.kindConfidence, periods: Object.fromEntries([...s.periods].sort()),
      risks: counts.riskStatus ? s.risks : (s.kinds.get('risk') ?? 0), decisions: s.kinds.get('decision') ?? 0,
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
      // A link nobody can check counts as restricted, so the text is withheld and rewritten.
      citesRestricted: !!a.unchecked || restricted.ours.length + restricted.outside.length > 0,
      restrictedText: !!a.unchecked || restricted.ours.length > 0,
      restrictedOutside: restricted.outside.length > 0,
    };
  });
  return { areas: rows, total, unfiled, truncated, roots: tree.roots, kinds: Object.fromEntries(kinds), confidence: Object.fromEntries(confidence) };
}

/** Whether a client reader must not see an area's text: it cites, or may cite, a restricted claim. */
export const textWithheld = (a) => (!!a.summary || a.findings.length > 0) && (a.citable === 0 || a.citesRestricted);

/** Every Area note, through `gql(query, variables) → data` (a code-mode, CLI or kit client). */
export async function readAreaNotes(gql) {
  const areas = (await gql(`{ area(first: 1000) { ${AREA_SELECTION} } }`)).area.map(areaFromRow);
  // The index skips some wikilinks, such as one with code in its alias, so resolve any it left out.
  const missing = (a) => { const known = new Set([...a.cited, ...a.links].flatMap((p) => [stem(p), base(p)])); return linkTargets(ownText(a)).some((t) => !readings(a, t).slice(1, 3).some((r) => known.has(stem(r)))); };
  return some(areas, (a) => a.audience === 'client' && missing(a), async (chosen) => (await resolveText(gql, chosen)).map((a, i) => ({ ...chosen[i], links: [...new Set([...a.links, ...textLinks(a)])] })));
}

/** The CITED_SELECTION rows for these assertion paths. */
export async function readCitedRows(gql, paths) {
  const out = [];
  for (let i = 0; i < paths.length; i += 150) {
    const chunk = paths.slice(i, i + 150);
    const d = await gql(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(chunk)}}], first: ${chunk.length}) { ${CITED_SELECTION} } }`);
    out.push(...d.r);
  }
  return out;
}

/** Resolves every finding wikilink target across `areas` through `resolve(ref:)`, returning a
 * map from target text to its Assertion note path (or null when missing, ambiguous among
 * Assertions, or not an Assertion). Ambiguous matches that include non-Assertion types (such as
 * a Concept sharing a basename) narrow to Assertion candidates before requiring uniqueness. */
export async function resolveTargets(gql, areas) {
  const targets = [...new Set(areas.flatMap((a) => a.findings.flatMap((f) => f.targets)))];
  if (!targets.length) return {};
  const out = {};
  for (let i = 0; i < targets.length; i += 200) {
    const chunk = targets.slice(i, i + 200);
    const refs = chunk.map((t) => (t.includes('/') && !/\.md$|^\[\[/i.test(t) ? `${t}.md` : t));
    const data = await gql(`{ ${refs.map((r, j) => `r${j}: resolve(ref: ${JSON.stringify(r)}) { found path resolvedType candidates { notePath kind typeName } }`).join(' ')} }`);
    chunk.forEach((t, j) => {
      const r = data?.[`r${j}`];
      if (r?.found && r.resolvedType === 'Assertion') {
        out[t] = r.path;
        return;
      }
      const assertionCandidates = [
        ...new Set(
          (r?.candidates ?? [])
            .filter((c) => c?.typeName === 'Assertion' && (!c.kind || c.kind === 'NOTE') && c.notePath)
            .map((c) => c.notePath),
        ),
      ];
      out[t] = assertionCandidates.length === 1 ? assertionCandidates[0] : null;
    });
  }
  return out;
}

/** Areas, the live outline and its ranking: the Area notes, then the counts, cited rows and
 * target resolutions together. `outline` is null with no areas. */
export async function readAreaOutline(gql) {
  const areas = await readAreaNotes(gql);
  if (!areas.length) return { areas, outline: null, ranked: [] };
  const { query, variables } = groupCountsQuery([...outlineCalls(areas), groupCountsCall('live', [AREA, ...LIVE_KEYS])], areaVariables(buildTree(areas)));
  const [counts, cited, resolved] = await Promise.all([
    gql(query, variables).catch((err) => {
      if (!err.versionSkew && /groupCounts|GroupClassInput/.test(err.message)) throw new Error(`this Rhizome build has no groupCounts area classes (SPEC-0145); update Rhizome (${err.message.split('; ')[0]})`);
      throw err;
    }),
    readCitedRows(gql, [...new Set(areas.flatMap((a) => [...a.cited, ...a.links]))]),
    resolveTargets(gql, areas),
  ]);
  const withResolved = await resolveRestricted(gql, areas.map((a) => ({ ...a, resolved })), cited);
  const outline = computeOutline(withResolved, counts, cited);
  return { areas: withResolved, outline, ranked: scoreAreas(outline) };
}

/** Statuses that end a claim, in the spellings people type: classes match exactly. */
const DROPPED = ['withdrawn', 'retracted', 'superseded'].flatMap((s) => [s, s[0].toUpperCase() + s.slice(1), s.toUpperCase()]);

/** Group keys that keep live claims and flag restricted ones. Supersession declared only in
 * a `## Connections` section, either claim's, is not groupable, so those claims still count. */
export const LIVE_KEYS = [
  { field: 'withdrawnAt', also: ['frontmatterSupersededBy'], classes: '[{label: "live", values: [], missing: true}]', required: true },
  { field: 'status', classes: `[{label: "dropped", values: ${JSON.stringify(DROPPED)}}]` },
  // The label itself, because a class matches one spelling and a client must not see any of them.
  { field: 'sensitivity' },
];
export const LIVE_COUNTED = "claims and restricted leave out withdrawn claims and claims whose frontmatter marks them superseded; members, direct, unfiled and total count every claim";

/** Live and restricted claims per value of the first key, from groups keyed [key, ...LIVE_KEYS]. */
export function liveCounts(result) {
  const out = new Map();
  for (const { values: [[key], , [dropped], [sensitivity]], count } of result.groups) {
    if (!key || dropped) continue;
    const row = out.get(key) ?? out.set(key, { claims: 0, restricted: 0 }).get(key);
    row.claims += count;
    if (isRestrictedSensitivity(sensitivity)) row.restricted += count;
  }
  return out;
}

/** Concepts and `domain/*` tags that no area holds, most claims first, from grouped counts. */
export async function readUnplaced(gql, areas) {
  const calls = [
    groupCountsCall('byConcept', [{ field: 'memberConcepts' }, ...LIVE_KEYS]),
    groupCountsCall('byTag', [{ field: 'tags' }, ...LIVE_KEYS, { field: 'products', mode: 'SET' }]),
    groupCountsCall('all', [{ field: 'kind' }], { first: 1 }),
  ];
  const d = await gql(`{\n${calls.join('\n')}\n}`);
  const notes = [];
  for (let page; !page || page.length === 5000;) {
    page = (await gql(`{ concepts: concept(first: 5000, offset: ${notes.length}, sort: [{field: "path"}]) { path title headline products } }`)).concepts;
    notes.push(...page);
  }
  const held = { concepts: new Set(areas.flatMap((a) => a.concepts)), domains: new Set(areas.flatMap((a) => a.domains)) };
  const none = { claims: 0, restricted: 0 };
  const byConcept = liveCounts(d.byConcept);
  // shortcut: a claim tagged both `domain/x` and `#domain/x` counts twice; use classes if that matters.
  const byTag = d.byTag.groups.map((g) => ({ ...g, values: [g.values[0].map(tagName), ...g.values.slice(1)] }));
  const concepts = notes.filter((c) => !held.concepts.has(c.path)).map((c) => ({
    concept: c.path, title: c.title || base(c.path), ...(c.headline ? { headline: c.headline } : {}), products: c.products ?? [], ...(byConcept.get(c.path) ?? none),
  }));
  const domains = [...liveCounts({ groups: byTag })].filter(([t]) => t.startsWith('domain/') && !held.domains.has(t)).map(([t, n]) => ({
    domain: t, title: t.slice('domain/'.length), products: [...new Set(byTag.filter((g) => g.values[0][0] === t).flatMap((g) => g.values[4]))].sort(), ...n,
  }));
  const topics = [...concepts, ...domains].sort((x, y) => y.claims - x.claims || ((x.concept ?? x.domain) < (y.concept ?? y.domain) ? -1 : 1));
  return { topics, total: d.all.total, truncated: ['byConcept', 'byTag'].filter((k) => d[k].truncated) };
}

/** The badge a view shows beside an area's summary. */
export function badge(area, locale = 'en-US') {
  if (!area.summarizedAt || !area.summary) return 'Not summarized yet';
  const day = new Date(area.summarizedAt).toLocaleDateString(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' });
  const n = area.since?.claims ?? 0;
  return `Summarized ${day}, ${n} newer claim${n === 1 ? '' : 's'}`;
}

/** Ranks areas for the weekly refresh (US5). Each signal is reported; a failing finding is a
 * hard trigger. Top-level areas weigh more because more people read them. `due` leaves overlap
 * out: a refresh can't lower it, so it would start a paid run every week. An area with nothing
 * citable is never due for the same reason. */
export function scoreAreas(outline) {
  const byPath = new Map(outline.areas.map((a) => [a.path, a]));
  const unfiledShare = outline.total ? outline.unfiled / outline.total : 0;
  return outline.areas.map((a) => {
    const siblings = (a.parent ? byPath.get(a.parent).children : outline.roots).filter((p) => p !== a.path);
    const overlap = a.members ? Math.max(0, ...a.related.filter((r) => siblings.includes(r.path)).map((r) => r.shared / a.members)) : 0;
    const signals = {
      rot: a.failing || (a.restrictedText ? 1 : 0),
      missing: a.summary ? 0 : 1,
      churn: a.summary && a.since ? Math.min(1, (a.since.claims + a.since.edited.length) / Math.max(a.members, 1)) : 0,
      patches: a.patches,
      unfiled: a.depth === 0 ? unfiledShare : 0,
      overlap,
    };
    const weight = a.depth === 0 ? 1.5 : a.depth === 1 ? 1.2 : 1;
    const stale = (signals.rot ? 10 : 0) + weight * (2 * signals.missing + 3 * signals.churn + 0.25 * signals.patches + 0.5 * signals.unfiled);
    const round = (n) => Math.round(n * 100) / 100;
    return { path: a.path, title: a.title, depth: a.depth, score: round(stale + weight * overlap), due: a.citable !== 0 && round(stale) >= SCORE_THRESHOLD, hard: signals.rot > 0, weight, signals };
  }).sort((x, y) => y.score - x.score || (x.path < y.path ? -1 : 1));
}

/** The areas one run refreshes, ordered leaves first: every area with no summary yet (outside
 * the budget, so a first run covers them all), then the top `k` summarized areas that are due,
 * each `patch` or `rewrite` (after REWRITE_AFTER_PATCHES patches), plus one rotating
 * quiet area rewritten from primary evidence when a slot is left (the one rewritten longest ago).
 * An area with nothing citable is skipped: a refresh needs a finding it can cite. */
export function selectRefresh(outline, ranked, k = DEFAULT_TOP) {
  const byPath = new Map(outline.areas.map((a) => [a.path, a]));
  const fresh = ranked.filter((r) => !byPath.get(r.path).summary && byPath.get(r.path).citable !== 0).map((r) => ({ path: r.path, mode: 'rewrite' }));
  const picked = ranked.filter((r) => byPath.get(r.path).summary && r.due).slice(0, k)
    .map((r) => ({ path: r.path, mode: byPath.get(r.path).patches >= REWRITE_AFTER_PATCHES ? 'rewrite' : 'patch' }));
  if (picked.length < k) {
    const quiet = outline.areas.filter((a) => a.summary && a.citable !== 0 && !picked.some((p) => p.path === a.path))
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

/** Structure to review, top-down: too big, sibling overlap, unfiled claims. Only an area's own
 * members and concepts call for a split, so an area already split into children isn't told to again. */
export function structureProposals(outline, ranked) {
  const out = [];
  if (outline.unfiled) out.push({ kind: 'unfiled', detail: `${outline.unfiled} of ${outline.total} claims are in no area; consider linking their concepts or domain tags to an area.` });
  const byDepth = [...outline.areas].sort((x, y) => x.depth - y.depth || (x.path < y.path ? -1 : 1));
  for (const a of byDepth) {
    if (a.direct > TOO_BIG_MEMBERS || a.concepts.length > TOO_BIG_CONCEPTS) out.push({ kind: 'too-big', path: a.path, detail: `${a.title}: ${a.direct} direct members, ${a.concepts.length} direct concepts; consider splitting it into child areas.` });
    if (a.citable === 0) out.push({ kind: 'nothing-citable', path: a.path, detail: `${a.title} holds no current claim its ${a.audience} audience can see, so its text can't be refreshed${a.summary ? ' and may be out of date' : ''}; consider merging it, or leave it until it gains claims.` });
    if (a.restrictedOutside) out.push({ kind: 'restricted-link', path: a.path, detail: `${a.title} is a client area, but links to a restricted claim outside its summary and findings; ask a person to move or remove that link.` });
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
