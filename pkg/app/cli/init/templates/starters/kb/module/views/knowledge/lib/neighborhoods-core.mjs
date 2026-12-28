/** Neighborhood logic for the kb starter (SPEC-0146 US2–US4), shared by the Atlas city read,
 * the upkeep script (`scripts/neighborhoods.mjs`) and the code-mode read
 * (`scripts/reads/neighborhoods.js`), so all three report the same members, unassigned claims
 * and freshness. Pure and I/O-free apart from the `gql(query, variables) → data` client callers
 * pass in; runs in Node and the browser (hashing uses Web Crypto).
 *
 * Membership: a Neighborhood note lists assertion kbIds in `members`. A listed claim counts only
 * while it is an eligible member of the neighborhood's concept: it links or is linked by the
 * concept (`memberConcepts`), is not withdrawn and is not superseded (areas-core's predicates).
 * Listed ids that fail that are stale: ignored on read, warned by check and verify, and pruned
 * by `attach --apply`. Eligible concept members in no neighborhood of that concept are
 * unassigned. A claim in two concepts may sit in one neighborhood of each. Findings links never
 * feed membership: they are read only by the shared `verifyFindings`.
 */
import { CITED_SELECTION, hash32, isRestricted, isSuperseded, isWithdrawn, linksUnchecked, parseAreaBody, readCitedRows, resolveTargets, restrictedInText, verifyFindings } from './areas-core.mjs';

/** A neighborhood with more eligible members than this shows a "too big" flag (no recursive split in v1). */
export const TOO_BIG = 35;
/** A concept needs more eligible claims than this before a split is proposed. */
export const SPLIT_MIN = 30;
/** Single-pass Ward clustering handles at most this many claims. */
export const SPLIT_MAX = 600;
/** Two-band attachment thresholds (cosine floor, auto-attach score and margin, Jev gray-band cut). */
export const ATTACH = { floor: 0.72, auto: 0.78, margin: 0.02, jev: 0.55 };
/** An unassigned pool this large asks a person for a new neighborhood. */
export const UNASSIGNED_PROPOSAL = 6;
/** The agent read lists unassigned headlines up to this many. */
export const UNASSIGNED_HEADLINES = 30;
/** What a client read shows in place of text written before a member became restricted. */
export const WITHHELD = 'Summary withheld pending client-safe refresh';

export const NEIGHBORHOOD_SELECTION = 'path title kbId concept { path kbId } members products audience summarizedAt rewrittenAt patches membershipUpdatedAt content findingsSection { citedAssertions { path } }';
/** Member rows: what eligibility, freshness, restriction and the Atlas panel read. */
export const MEMBER_SELECTION = CITED_SELECTION;

const stem = (p) => String(p ?? '').replace(/\.md$/i, '');
const base = (p) => stem(p).split('/').pop();
const after = (a, b) => !!a && !!b && Date.parse(a) > Date.parse(b);
const sortedUnique = (xs) => [...new Set((xs ?? []).filter((x) => x !== null && x !== undefined && x !== '').map(String))].sort();
export { isRestricted };
const isConceptMember = (row, concept) => (row.memberConcepts ?? []).some((c) => c.path === concept);
/** Whether a record is in a product scope: an empty scope or a record with no products is shared. */
export const inProducts = (row, products) => !products?.length || !row.products?.length || row.products.some((p) => products.includes(p));
/** Eligible member of `concept`, ignoring product scope (scope filters counts, never staleness). */
export const isEligible = (row, concept) => isConceptMember(row, concept) && !isWithdrawn(row) && !isSuperseded(row);

/** Normalizes one `neighborhood` row (NEIGHBORHOOD_SELECTION). */
export function neighborhoodFromRow(row) {
  const { summary, findings } = parseAreaBody(row.content);
  return {
    path: row.path,
    id: row.kbId || base(row.path),
    title: row.title || base(row.path),
    concept: row.concept?.path ?? null,
    members: sortedUnique(row.members),
    products: sortedUnique(row.products),
    audience: row.audience === 'team' ? 'team' : 'client',
    summarizedAt: row.summarizedAt || null,
    rewrittenAt: row.rewrittenAt || null,
    patches: Number.isInteger(row.patches) ? row.patches : 0,
    membershipUpdatedAt: row.membershipUpdatedAt || null,
    unchecked: linksUnchecked({ summary, findings }, row.content ?? ''),
    summary,
    findings,
    content: typeof row.content === 'string' ? row.content : null,
    cited: (row.findingsSection?.citedAssertions ?? []).map((a) => a.path),
  };
}

/** A concept's member rows: the assertions it links and that link it, once each. */
export function conceptMembers(conceptRow) {
  const rows = new Map();
  for (const a of [...(conceptRow?.linkedAssertions ?? []), ...(conceptRow?.linkingAssertions ?? [])]) if (!rows.has(a.path)) rows.set(a.path, a);
  return [...rows.values()];
}

/** The owning concept's stable id for neighborhood ids: its kbId, else its path without `.md`. */
export const conceptStableId = (concept) => concept?.kbId || stem(concept?.path);

const time = (s) => { const t = Date.parse(s ?? ''); return Number.isNaN(t) ? Infinity : t; };
/** Earliest first by createdAt (missing or invalid last), ties by ascending kbId. */
export const byEarliest = (a, b) => time(a.createdAt) - time(b.createdAt) || (a.kbId < b.kbId ? -1 : a.kbId > b.kbId ? 1 : 0);

/** The stable `nbhd-<12 hex>` id: sha256(conceptStableId + "\0" + earliest member kbId). Members
 * are rows `{kbId, createdAt}` or bare kbIds. Computed once at creation and kept forever after. */
export async function neighborhoodId(conceptId, members) {
  const rows = members.map((m) => (typeof m === 'string' ? { kbId: m } : m)).filter((m) => m.kbId);
  if (!rows.length) throw new Error('a neighborhood id needs at least one member with a kbId');
  const earliest = [...rows].sort(byEarliest)[0];
  const digest = await globalThis.crypto.subtle.digest('SHA-256', new TextEncoder().encode(`${conceptId}\0${earliest.kbId}`));
  return `nbhd-${[...new Uint8Array(digest).slice(0, 6)].map((b) => b.toString(16).padStart(2, '0')).join('')}`;
}

/** Sector order for Atlas: by neighborhood id hash, so adding claims never reorders sectors. */
export const sectorOrder = (neighborhoods) => [...neighborhoods].sort((a, b) => hash32(a.id) - hash32(b.id) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));

const tally = (rows, key) => {
  const out = {};
  for (const r of rows) out[r[key] ?? ''] = (out[r[key] ?? ''] ?? 0) + 1;
  return out;
};

/** Live facts for one concept's neighborhoods (US2): eligible and unassigned members, per
 * neighborhood member-wide freshness, verified findings and client redaction.
 * - `rows`: the concept's member rows (MEMBER_SELECTION); `cited`: extra cited rows (outside the
 *   concept); `resolved`: finding target resolutions (`resolveTargets`); `restrictedText`:
 *   neighborhoods a client reads whose summary, or a finding the verifier cannot resolve, links to a
 *   claim clients may not see.
 * - `products`: the active product scope; each neighborhood's own `products` narrows it further.
 * - `audience`: the reader. `client` withholds a `team` neighborhood's text and applies client
 *   restriction rules to every neighborhood; otherwise each neighborhood's own audience applies.
 * Errors are hard (verify fails): duplicate kbIds across this concept's neighborhoods and kbIds
 * that name more than one member row. Stale member ids are warnings. */
export function computeCity({ concept, neighborhoods, rows, cited = [], resolved = {}, restrictedText = [], products = [], audience = null }) {
  const conceptPath = typeof concept === 'string' ? concept : concept.path;
  const byPath = new Map(rows.map((r) => [r.path, r]));
  const byKbId = new Map();
  const ambiguous = new Set();
  for (const r of byPath.values()) {
    if (!r.kbId) continue;
    if (byKbId.has(r.kbId)) ambiguous.add(r.kbId);
    else byKbId.set(r.kbId, r);
  }
  const extraByKbId = new Map();
  for (const r of cited) {
    if (!r.kbId) continue;
    (extraByKbId.get(r.kbId) ?? extraByKbId.set(r.kbId, []).get(r.kbId)).push(r);
  }
  const live = (id) => { const r = byKbId.get(id); return r && !ambiguous.has(id) && isEligible(r, conceptPath) ? r : null; };
  const owners = new Map();
  for (const n of neighborhoods) for (const id of n.members) (owners.get(id) ?? owners.set(id, []).get(id)).push(n.path);
  const duplicates = [...owners].filter(([, paths]) => paths.length > 1).map(([kbId, paths]) => ({ kbId, neighborhoods: paths.sort() }));
  const eligible = [...byPath.values()].filter((r) => isEligible(r, conceptPath) && inProducts(r, products));
  const allRows = [...new Map([...cited, ...byPath.values()].map((r) => [r.path, r])).values()];

  const out = neighborhoods.map((n) => {
    const scope = (r) => inProducts(r, products) && inProducts(r, n.products);
    const savedRows = n.members.flatMap((id) => {
      if (ambiguous.has(id)) return [];
      const local = byKbId.get(id);
      return local ? [local] : (extraByKbId.get(id) ?? []);
    });
    const liveRows = n.members.map(live).filter(Boolean);
    const members = liveRows.filter(scope);
    const memberPaths = new Set(liveRows.map((r) => r.path));
    // Stale members include retired/missing ids and claims whose products no longer match the neighborhood's own products.
    const staleMembers = n.members.filter((id) => {
      if (ambiguous.has(id)) return false;
      const r = live(id);
      return !r || !inProducts(r, n.products);
    });
    const summarized = n.summarizedAt;
    const teamHidden = audience === 'client' && n.audience === 'team';
    const client = audience === 'client' || n.audience === 'client';
    const newSince = summarized ? members.filter((r) => after(r.createdAt, summarized)).length : members.length;
    const editedMembers = summarized ? members.filter((r) => after(r.updatedAt, summarized) && !after(r.createdAt, summarized)).length : 0;
    // Restriction is evaluated across every saved member (even if withdrawn, superseded, or product-changed in the same edit).
    const newlyRestrictedMembers = client && summarized ? savedRows.filter((r) => isRestricted(r) && after(r.updatedAt, summarized) && !after(r.createdAt, summarized)).length : 0;
    const membershipStale = !!summarized && after(n.membershipUpdatedAt, summarized);
    const findings = verifyFindings({ ...n, audience: client ? 'client' : 'team', resolved }, null, allRows, undefined, { isMember: (r) => memberPaths.has(r.path) });
    const failingFindings = findings.filter((f) => !f.ok).length;
    const restrictedFinding = (f) => f.problems.some((p) => p.reason === 'restricted');
    // A link the index does not record could lead to any claim, so a client sees none of that text.
    const unchecked = client && n.unchecked;
    const inText = client && restrictedText.includes(n.path);
    // The index follows a link however it is spelled, so its word counts even when no finding resolves to the claim.
    const citesRestricted = inText || (client && allRows.some((r) => n.cited.includes(r.path) && isRestricted(r)));
    const textProblem = unchecked ? 'not-wikilink' : inText || (citesRestricted && !findings.some(restrictedFinding)) ? 'restricted' : null;
    const hidden = (f) => restrictedFinding(f) || (citesRestricted && f.problems.some((p) => p.reason === 'unresolved'));
    const clientWithheld = teamHidden || !!textProblem || (client && (newlyRestrictedMembers > 0 || findings.some(restrictedFinding)));
    const shownFindings = findings.map((f) => (teamHidden || unchecked || (clientWithheld && hidden(f))
      ? { ...f, text: null, withheld: true, citations: f.citations.map((c) => ({ ...c, headline: null })) }
      : f));
    return {
      path: n.path, kbId: n.id, id: n.id, title: n.title, concept: conceptPath, audience: n.audience, products: n.products,
      summary: clientWithheld ? (n.summary ? WITHHELD : null) : n.summary,
      findings: shownFindings,
      summarizedAt: summarized, rewrittenAt: n.rewrittenAt, patches: n.patches, membershipUpdatedAt: n.membershipUpdatedAt,
      memberIds: members.map((r) => r.kbId).sort(), memberPaths: members.map((r) => r.path).sort(),
      memberCount: members.length,
      newSince, editedMembers, membershipStale,
      retiredMembers: staleMembers.length, staleMembers,
      newlyRestrictedMembers,
      failingFindings,
      restrictedCount: members.filter(isRestricted).length,
      kinds: tally(members, 'kind'), confidence: tally(members, 'confidence'),
      tooBig: members.length > TOO_BIG,
      clientWithheld, textProblem,
      fresh: !!n.summary && !textProblem && !!summarized && newSince === 0 && !membershipStale && editedMembers === 0 && staleMembers.length === 0 && newlyRestrictedMembers === 0 && failingFindings === 0,
    };
  });
  // Derive scoped assignment from the same filtered membership used for counts and sectors.
  const assigned = new Set(out.flatMap((n) => n.memberIds));
  const unassigned = eligible.filter((r) => !assigned.has(r.kbId)).sort(byEarliest);
  return {
    concept: conceptPath,
    split: neighborhoods.length > 0,
    eligibleCount: eligible.length,
    unassigned, unassignedCount: unassigned.length,
    neighborhoods: sectorOrder(out),
    errors: { duplicates, ambiguous: [...ambiguous].sort() },
    warnings: out.filter((n) => n.staleMembers.length).map((n) => ({ path: n.path, staleMembers: n.staleMembers })),
  };
}

/** One request: the concept's neighborhoods and its member rows. Neighborhoods are matched by
 * their `concept` link; callers still drop any whose resolved concept differs. */
export function cityQuery(conceptPath, memberSelection = MEMBER_SELECTION) {
  const at = JSON.stringify(conceptPath);
  return `{ n: neighborhood(filters: [{field: "concept", op: eq, value: ${at}}], first: 1000) { ${NEIGHBORHOOD_SELECTION} } c: concept(filters: [{field: "path", op: eq, value: ${at}}], first: 1) { path kbId name linkedAssertions { ${memberSelection} } linkingAssertions { ${memberSelection} } } }`;
}

/** Resolves saved member kbIds missing from the Concept's member rows so restriction checks still see unlinked claims. */
async function readMissingMemberRows(gql, kbIds) {
  const out = [];
  for (let i = 0; i < kbIds.length; i += 150) {
    const chunk = kbIds.slice(i, i + 150);
    const d = await gql(`{ r: assertion(filters: [{field: "kbId", op: in, values: ${JSON.stringify(chunk)}}], first: ${chunk.length * 2}) { ${CITED_SELECTION} } }`);
    if (d?.r) out.push(...d.r);
  }
  return out;
}

/** Cited rows outside the member set, missing saved member rows, and finding target resolutions, for `computeCity`. */
async function citations(gql, neighborhoods, rows, audience) {
  if (!neighborhoods.length) return {};
  const have = new Set(rows.map((r) => r.path));
  const haveKbIds = new Set(rows.map((r) => r.kbId).filter(Boolean));
  const outside = [...new Set(neighborhoods.flatMap((n) => n.cited))].filter((p) => !have.has(p));
  const missingIds = [...new Set(neighborhoods.flatMap((n) => n.members))].filter((id) => !haveKbIds.has(id));
  const [citedPaths, missingRows, resolved] = await Promise.all([
    readCitedRows(gql, outside),
    missingIds.length ? readMissingMemberRows(gql, missingIds) : [],
    resolveTargets(gql, neighborhoods),
  ]);
  // A finding can spell a link so that the index follows it and the verifier does not, or the reverse.
  const unlisted = (n) => n.findings.filter((f) => f.targets.some((t) => !n.cited.includes(resolved[t]))).map((f) => f.text);
  const client = neighborhoods.filter((n) => audience === 'client' || n.audience === 'client');
  const restricted = await restrictedInText(gql, client.map((n) => ({ path: n.path, text: [n.summary ?? '', ...unlisted(n)].join('\n') })));
  const merged = [...new Map([...citedPaths, ...missingRows].map((r) => [r.path, r])).values()];
  return { cited: merged, resolved, restrictedText: client.filter((_, i) => restricted[i].length).map((n) => n.path) };
}

/** The city-scoped read (US4) Atlas and `reads/neighborhoods.js` share: one concept's
 * neighborhoods and eligible members, computed. Also returns the concept row and raw rows so
 * scripts can reuse them. Throws when the concept note is missing. */
export async function readConceptNeighborhoods(gql, conceptPath, { products = [], audience = null, memberSelection = MEMBER_SELECTION } = {}) {
  const d = await gql(cityQuery(conceptPath, memberSelection));
  const c = d.c?.[0];
  if (!c) throw new Error(`no Concept note at ${conceptPath}`);
  const neighborhoods = (d.n ?? []).map(neighborhoodFromRow).filter((n) => n.concept === c.path);
  const rows = conceptMembers(c);
  return { ...computeCity({ concept: c, neighborhoods, rows, ...(await citations(gql, neighborhoods, rows, audience)), products, audience }), conceptRow: { path: c.path, kbId: c.kbId ?? null, name: c.name ?? null }, notes: neighborhoods, rows };
}

/** Every Neighborhood note, paged. */
export async function readNeighborhoodNotes(gql, page = 1000) {
  const out = [];
  for (let offset = 0; ; offset += page) {
    const d = await gql(`{ n: neighborhood(first: ${page}, offset: ${offset}) { ${NEIGHBORHOOD_SELECTION} } }`);
    out.push(...d.n.map(neighborhoodFromRow));
    if (d.n.length < page) return out;
  }
}

/** Member rows for many concepts in batched requests, by concept path. */
export async function readConceptRows(gql, conceptPaths, memberSelection = MEMBER_SELECTION) {
  const out = new Map();
  for (let i = 0; i < conceptPaths.length; i += 150) {
    const chunk = conceptPaths.slice(i, i + 150);
    const d = await gql(`{ c: concept(filters: [{field: "path", op: in, values: ${JSON.stringify(chunk)}}], first: ${chunk.length}) { path kbId name linkedAssertions { ${memberSelection} } linkingAssertions { ${memberSelection} } } }`);
    for (const c of d.c) out.set(c.path, { concept: { path: c.path, kbId: c.kbId ?? null, name: c.name ?? null }, rows: conceptMembers(c) });
  }
  return out;
}

/** Every concept that owns neighborhoods, computed, from one paged note read and one batched
 * concept read (no per-stamp aliases). A neighborhood whose concept is missing is reported in
 * `orphans`. */
export async function readAllCities(gql, { concept = null, memberSelection = MEMBER_SELECTION, products = [], audience = null } = {}) {
  const notes = await readNeighborhoodNotes(gql);
  const chosen = concept ? notes.filter((n) => n.concept === concept) : notes;
  const conceptPaths = [...new Set(chosen.map((n) => n.concept).filter(Boolean))].sort();
  const byConcept = await readConceptRows(gql, conceptPaths, memberSelection);
  const orphans = chosen.filter((n) => !n.concept || !byConcept.has(n.concept)).map((n) => ({ path: n.path, concept: n.concept }));
  const cities = [];
  for (const path of conceptPaths) {
    const entry = byConcept.get(path);
    if (!entry) continue;
    const mine = chosen.filter((n) => n.concept === path);
    cities.push({ ...computeCity({ concept: entry.concept, neighborhoods: mine, rows: entry.rows, ...(await citations(gql, mine, entry.rows, audience)), products, audience }), conceptRow: entry.concept, notes: mine, rows: entry.rows });
  }
  return { notes, cities, orphans };
}

/** The agent read's shape (US4): per neighborhood facts plus the concept's live unassigned pool
 * (headlines when small; restricted headlines redacted for a client reader). Pass
 * `includeCitations: false` for compact findings (`text`, `ok`, `citationCount`) that keep small
 * cities inline under the 6 KiB stdout spill threshold; defaults to `true` for existing callers. */
export function cityReport(city, { audience = null, includeCitations = true } = {}) {
  const redact = audience === 'client';
  return {
    concept: city.concept,
    split: city.split,
    eligibleCount: city.eligibleCount,
    unassignedCount: city.unassignedCount,
    ...(city.unassignedCount <= UNASSIGNED_HEADLINES ? { unassigned: city.unassigned.map((r) => ({ kbId: r.kbId ?? null, path: r.path, kind: r.kind ?? null, headline: redact && isRestricted(r) ? null : (r.headline ?? null) })) } : {}),
    ...(city.unassignedCount >= UNASSIGNED_PROPOSAL && city.split ? { proposal: `${city.unassignedCount} unassigned claims: new neighborhood proposal for a person` } : {}),
    neighborhoods: city.neighborhoods.map((n) => ({
      kbId: n.kbId, path: n.path, title: n.title, concept: n.concept, audience: n.audience,
      summary: n.summary,
      findings: n.findings.map((f) => ({
        text: f.text,
        ok: f.ok,
        ...(f.withheld ? { withheld: true } : {}),
        ...(includeCitations ? { citations: f.citations } : { citationCount: f.citations.length }),
      })),
      summarizedAt: n.summarizedAt, membershipUpdatedAt: n.membershipUpdatedAt, membershipStale: n.membershipStale,
      memberCount: n.memberCount, newSince: n.newSince, editedMembers: n.editedMembers, retiredMembers: n.retiredMembers,
      newlyRestrictedMembers: n.newlyRestrictedMembers, failingFindings: n.failingFindings, restrictedCount: n.restrictedCount,
      tooBig: n.tooBig, clientWithheld: n.clientWithheld, fresh: n.fresh,
    })),
  };
}

/** The badge a view shows beside a neighborhood summary. */
export function badge(n, locale = 'en-US') {
  if (n.clientWithheld) return WITHHELD;
  if (!n.summarizedAt || !n.summary) return 'Not summarized yet';
  const day = new Date(n.summarizedAt).toLocaleDateString(locale, { month: 'short', day: 'numeric', timeZone: 'UTC' });
  if (n.membershipStale) return `Summarized ${day} · Membership updated since summary`;
  const changed = n.newSince + n.editedMembers;
  return changed ? `Summarized ${day} · ${changed} newer/edited` : `Summarized ${day}`;
}

/** Two-band attachment for one candidate's best group match (US3). `below` is checked first, so a
 * low score never reaches the gray band through a tight margin. `gray` needs Jev. */
export function attachBand({ score, margin }, t = ATTACH) {
  if (score < t.floor) return 'below';
  if (score >= t.auto && (margin === null || margin === undefined || margin >= t.margin)) return 'attach';
  return 'gray';
}

/** Complete cosine matrix from one or more pair-mode `similarNodes` results over `nodeIds`.
 * Returns the embedded node ids and their matrix; throws unless every embedded pair is present. */
export function pairMatrix(nodeIds, result) {
  const results = Array.isArray(result) ? result : [result];
  const unembedded = new Set();
  let truncated = false;
  for (const r of results) {
    const listed = new Set(r.unembeddedNodeIds ?? []);
    if ((r.unembeddedCount ?? 0) > listed.size) throw new Error(`similarNodes reported ${r.unembeddedCount} unembedded nodes but listed ${listed.size}; narrow the city`);
    for (const id of listed) unembedded.add(id);
    if (r.truncated) truncated = true;
  }
  const kept = nodeIds.filter((id) => !unembedded.has(id));
  const index = new Map(kept.map((id, i) => [id, i]));
  const n = kept.length;
  const cos = new Float64Array(n * n);
  for (let i = 0; i < n; i++) cos[i * n + i] = 1;
  const seen = new Set();
  for (const r of results) {
    for (const m of r.matches ?? []) {
      const i = index.get(m.seedNodeId);
      const j = index.get(m.targetNodeId);
      if (i === undefined || j === undefined || i === j) continue;
      cos[i * n + j] = cos[j * n + i] = m.score;
      seen.add(i < j ? i * n + j : j * n + i);
    }
  }
  const want = (n * (n - 1)) / 2;
  if (truncated || seen.size !== want) throw new Error(`similarNodes returned ${seen.size} of ${want} pairs${truncated ? ' (truncated)' : ''}; the split needs the complete matrix`);
  return { kept, unembedded: nodeIds.filter((id) => unembedded.has(id)), cos };
}

/** Ward agglomerative merges over L2-normalized vectors given as a cosine matrix (Float64Array,
 * n×n). Distances are d² = 2(1 − cos); Lance–Williams updates keep exact Ward. Ties merge the
 * lowest index pair, so the result is deterministic for a sorted input. O(n³): ~100 ms at 600
 * claims, ~450 ms at 1,000. */
export function wardLinkage(n, cos) {
  const d = new Float64Array(n * n);
  for (let i = 0; i < n; i++) for (let j = 0; j < n; j++) if (i !== j) d[i * n + j] = Math.max(0, 2 * (1 - cos[i * n + j]));
  const size = new Array(n).fill(1);
  const active = new Array(n).fill(true);
  const merges = [];
  for (let step = 0; step < n - 1; step++) {
    let bi = -1;
    let bj = -1;
    let best = Infinity;
    for (let i = 0; i < n; i++) {
      if (!active[i]) continue;
      for (let j = i + 1; j < n; j++) if (active[j] && d[i * n + j] < best) { best = d[i * n + j]; bi = i; bj = j; }
    }
    merges.push([bi, bj, best]);
    for (let k = 0; k < n; k++) {
      if (!active[k] || k === bi || k === bj) continue;
      const v = ((size[bi] + size[k]) * d[bi * n + k] + (size[bj] + size[k]) * d[bj * n + k] - size[k] * best) / (size[bi] + size[bj] + size[k]);
      d[bi * n + k] = d[k * n + bi] = v;
    }
    size[bi] += size[bj];
    active[bj] = false;
  }
  return merges;
}

/** The `k` clusters left after the first n−k merges, each a sorted index list, largest first. */
export function cutTree(merges, n, k) {
  const parent = [...Array(n).keys()];
  const find = (x) => (parent[x] === x ? x : (parent[x] = find(parent[x])));
  for (const [a, b] of merges.slice(0, Math.max(0, n - k))) parent[find(b)] = find(a);
  const groups = new Map();
  for (let i = 0; i < n; i++) (groups.get(find(i)) ?? groups.set(find(i), []).get(find(i))).push(i);
  return [...groups.values()].sort((x, y) => y.length - x.length || x[0] - y[0]);
}

/** Ward clusters sized for neighborhoods: tries 4 to 8 clusters (more for a very large city,
 * fewer for a small one) and keeps the cut whose sizes stray least outside minSize..maxSize,
 * the fewest clusters on a tie. */
export function wardClusters(n, cos, { minSize = 8, maxSize = 30, kMin = 4, kMax = 8 } = {}) {
  if (n < 2) return n ? [[0]] : [];
  const merges = wardLinkage(n, cos);
  const lo = Math.max(2, Math.min(kMin, Math.floor(n / minSize)));
  const hi = Math.max(lo, Math.min(Math.max(kMax, Math.ceil(n / maxSize)), n));
  let best = null;
  for (let k = lo; k <= hi; k++) {
    const clusters = cutTree(merges, n, k);
    const penalty = clusters.reduce((p, c) => p + Math.max(0, c.length - maxSize) + Math.max(0, minSize - c.length), 0);
    if (!best || penalty < best.penalty) best = { clusters, penalty };
  }
  return best.clusters;
}
