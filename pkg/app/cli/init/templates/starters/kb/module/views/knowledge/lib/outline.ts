/** The one outline read the area views start from (SPEC-0145 US3): area notes, every concept
 * (light fields), sources paged with `offset`, and grouped counts from `groupCounts`, so no view
 * downloads every claim. Claim rows are read only for one concept or area, a page at a time.
 * Membership, rollups, scores and layout seeds come from `areas-core.mjs`, the module the
 * maintenance script and the code-mode read also use. */
import { graphql, typedRootCoverage } from "@rhizome/kit";
// @ts-ignore -- plain browser-safe .mjs module shared with Node scripts
import * as core from "./areas-core.mjs";

export type GroupCounts = {
  total: number;
  truncated: boolean;
  groups: { values: string[][]; count: number }[];
};
export type Bucket = "DAY" | "WEEK" | "MONTH" | "QUARTER";
export type ProblemReason =
  | "uncited"
  | "unresolved"
  | "not-member"
  | "withdrawn"
  | "superseded"
  | "edited"
  | "restricted";
export type FindingCheck = {
  text: string;
  ok: boolean;
  problems: { target: string | null; path?: string; reason: ProblemReason }[];
  citations: { target: string; path: string | null; headline: string | null }[];
};
/** One area with its live facts. Count maps key a missing value as "". */
export type AreaStats = {
  path: string;
  id: string;
  title: string;
  parent: string | null;
  depth: number;
  children: string[];
  concepts: string[];
  domains: string[];
  audience: "client" | "team";
  pin: { x: number; y: number } | null;
  summary: string | null;
  summarizedAt: string | null;
  rewrittenAt: string | null;
  patches: number;
  /** Distinct members: own plus descendants'. */
  members: number;
  /** Members matched by this area's own concepts or domains. */
  direct: number;
  /** Members marked team-only or leadership; counted, never summarized for a client area. */
  restricted: number;
  kinds: Record<string, number>;
  confidence: Record<string, number>;
  /** Member claims by `createdTime` bucket start (YYYY-MM-DD), oldest first. */
  periods: Record<string, number>;
  risks: number;
  decisions: number;
  related: { path: string; shared: number }[];
  tooBig: boolean;
  since: {
    claims: number;
    sources: number;
    partial: boolean;
    edited: string[];
    superseded: string[];
    withdrawn: string[];
  } | null;
  findings: FindingCheck[];
  failing: number;
  /** Members by kind, then confidence ("" for missing). */
  kindConfidence: Record<string, Record<string, number>>;
  /** Member decisions per ISO week (the Monday, YYYY-MM-DD), oldest first. */
  decisionWeeks: Record<string, number>;
  /** Member claims per ISO week (the Monday, YYYY-MM-DD), oldest first. */
  weeks: Record<string, number>;
  /** Claims whose home is this area (their deepest; each claim has one), so these sum to the
   * filed claims where `members` overlap; and those per ISO week. */
  home: number;
  homeWeeks: Record<string, number>;
};
export type ConceptRow = {
  path: string;
  kbId: string | null;
  title: string;
  name: string | null;
  headline: string | null;
  /** Assertions linking or linked by the concept. */
  members: number;
  kinds: Record<string, number>;
  confidence: Record<string, number>;
  /** The concept's areas, deepest first; empty when no area lists it. */
  areas: string[];
};
export type SourceRow = {
  path: string;
  kbId: string | null;
  title: string;
  name: string | null;
  headline: string | null;
  kind: string | null;
  recordedDate: string | null;
  sourceKind: string | null;
  /** Claims whose provenance.source names this source (by id or file name). */
  claims: number;
  kinds: Record<string, number>;
  /** Member claims per area (own plus ancestors), from this source. */
  areas: Record<string, number>;
  /** This source's claims by home area, each claim once. */
  homes: Record<string, number>;
};
export type Outline = {
  areas: AreaStats[];
  roots: string[];
  concepts: ConceptRow[];
  sources: SourceRow[];
  /** False when the source pages stopped early. */
  sourcesComplete: boolean;
  total: number;
  unfiled: number;
  /** Aliases of grouped counts that hit their group limit: their counts are lower bounds. */
  truncated: string[];
  layout: Map<string, { x: number; y: number; angle: number }>;
  /** No Area notes yet: views show how to add the first areas. */
  empty: boolean;
  kinds: Record<string, number>;
  confidence: Record<string, number>;
  /** Every product named on a claim, and the scope this outline was read for ("" = all). */
  products: string[];
  product: string;
};
export type ClaimRow = {
  path: string;
  kbId: string | null;
  headline: string | null;
  kind: string | null;
  confidence: string | null;
  createdAt: string | null;
  updatedAt: string | null;
  sensitivity: string | null;
  provenanceSource: string | null;
};
export type ClaimPage = {
  rows: ClaimRow[];
  total: number;
  offset: number;
  nextOffset: number | null;
};

type AreaNote = { path: string; summarizedAt: string | null; cited: string[] };
type Light = {
  path: string;
  kbId: string | null;
  title: string;
  name: string | null;
  headline: string | null;
};

const SOURCE_PAGE = 500;
const SOURCE_PAGES = 10;
const CLAIM_MAX = 5000;

export const badge: (area: AreaStats) => string = core.badge;
export const seed: (id: string) => { angle: number; jitter: number } = core.seed;
export const hash32: (id: string) => number = core.hash32;
export const TOO_BIG_MEMBERS: number = core.TOO_BIG_MEMBERS;
export const TOO_BIG_CONCEPTS: number = core.TOO_BIG_CONCEPTS;
/** A `groupCounts` call as aliased GraphQL text, for a view's own extra lens. */
export const groupCountsCall: (
  alias: string,
  keys: { field: string; mode?: "EACH" | "SET"; bucket?: Bucket }[],
  options?: { filters?: { field: string; op: string; value: string }[]; first?: number },
) => string = core.groupCountsCall;
/** Places a record by its concepts and tags: every area containing it, and its display home. */
export const areaMembership: (
  areas: {
    path: string;
    id: string;
    parent: string | null;
    concepts: string[];
    domains: string[];
  }[],
) => (concepts: string[], tags: string[]) => { areas: Set<string>; home: string | null } = (
  areas,
) => core.membership(core.buildTree(areas));
export const MEMBERSHIP: { field: string; mode: "SET" }[] = core.MEMBERSHIP;

const stem = (p: string) => p.replace(/\.md$/i, "").split("/").pop() ?? p;

/** Reads the outline. `bucket` sets the period of `AreaStats.periods`. */
export async function readOutline({
  bucket = "MONTH" as Bucket,
  product = "",
}: { bucket?: Bucket; product?: string } = {}): Promise<Outline> {
  const first = await graphql<{
    area: unknown[];
    concept: Light[];
  }>(`{ area(first: 1000) { ${core.AREA_SELECTION} } concept(first: ${CLAIM_MAX}) { path kbId title name headline } }`);
  const areas: AreaNote[] = first.area.map(core.areaFromRow);
  const { calls } = core.outlineCalls(areas, { bucket, product });
  const scoped = (keys: { field: string; mode?: "EACH" | "SET"; bucket?: Bucket }[]) =>
    product ? [...keys, core.PRODUCTS] : keys;
  const cited = [...new Set(areas.flatMap((a) => a.cited))];
  const second = await graphql<Record<string, GroupCounts> & { cited?: unknown[] }>(`{
    ${calls.join("\n")}
    ${core.groupCountsCall("byConcept", scoped([{ field: "memberConcepts" }, { field: "kind" }, { field: "confidence" }]))}
    ${core.groupCountsCall("bySource", scoped([{ field: "provenanceSource" }, { field: "kind" }]))}
    ${core.groupCountsCall("bySourceArea", scoped([...core.MEMBERSHIP, { field: "provenanceSource" }]))}
    ${core.groupCountsCall("products", [{ field: "products" }])}
    ${core.groupCountsCall("byKindConfidence", scoped([...core.MEMBERSHIP, { field: "kind" }, { field: "confidence" }]))}
    ${core.groupCountsCall("decisionWeeks", scoped([...core.MEMBERSHIP, { field: "createdTime", bucket: "WEEK" }]), { filters: [{ field: "kind", op: "eq", value: "decision" }] })}
    ${core.groupCountsCall("byWeek", scoped([...core.MEMBERSHIP, { field: "createdTime", bucket: "WEEK" }]))}
    ${cited.length ? `cited: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(cited)}}], first: ${cited.length}) { ${core.CITED_SELECTION} }` : ""}
  }`);
  const {
    cited: citedRows = [],
    byConcept,
    bySource,
    bySourceArea,
    products,
    byKindConfidence,
    decisionWeeks,
    byWeek,
    ...counts
  } = second;
  const outline = core.computeOutline(areas, counts, citedRows, { product });
  const tree = core.buildTree(areas);
  const member = core.membership(tree);
  type Tally = { n: number; a: Record<string, number>; b: Record<string, number> };
  // Tallies a call keyed [key, a?, b?, products?] into per-key totals and breakdowns.
  const tally = (r: GroupCounts) => {
    const out = new Map<string, Tally>();
    for (const g of r.groups) {
      if (!core.inProduct(g, product)) continue;
      const key = g.values[0]?.[0] ?? "";
      let t = out.get(key);
      if (!t) out.set(key, (t = { n: 0, a: {}, b: {} }));
      t.n += g.count;
      const a = g.values[1]?.[0] ?? "";
      const b = g.values[2]?.[0] ?? "";
      t.a[a] = (t.a[a] ?? 0) + g.count;
      t.b[b] = (t.b[b] ?? 0) + g.count;
    }
    return out;
  };
  const conceptCounts = tally(byConcept);
  const sourceCounts = tally(bySource);
  const sourceAreas = new Map<string, Record<string, number>>();
  const sourceHomes = new Map<string, Record<string, number>>();
  for (const g of bySourceArea.groups) {
    if (!core.inProduct(g, product)) continue;
    const src = g.values[2]?.[0] ?? "";
    let per = sourceAreas.get(src);
    if (!per) sourceAreas.set(src, (per = {}));
    let homes = sourceHomes.get(src);
    if (!homes) sourceHomes.set(src, (homes = {}));
    const m = member(g.values[0] ?? [], g.values[1] ?? []);
    for (const a of m.areas) per[a] = (per[a] ?? 0) + g.count;
    if (m.home) homes[m.home] = (homes[m.home] ?? 0) + g.count;
  }
  // Whole-scope kind and confidence totals: each record sits in one membership group per value.
  const sum = (r: GroupCounts | undefined) => {
    const out: Record<string, number> = {};
    for (const g of r?.groups ?? []) {
      if (!core.inProduct(g, product)) continue;
      const v = g.values[2]?.[0] ?? "";
      out[v] = (out[v] ?? 0) + g.count;
    }
    return out;
  };
  // Per-area breakdowns from [memberConcepts, tags, a, b?] groups, counted for every area
  // containing the record.
  const perArea = <T>(
    r: GroupCounts,
    init: () => T,
    add: (t: T, g: GroupCounts["groups"][number]) => void,
  ) => {
    const out = new Map<string, T>();
    for (const g of r.groups) {
      if (!core.inProduct(g, product)) continue;
      for (const a of member(g.values[0] ?? [], g.values[1] ?? []).areas) {
        let t = out.get(a);
        if (!t) out.set(a, (t = init()));
        add(t, g);
      }
    }
    return out;
  };
  const kindConfidence = perArea<Record<string, Record<string, number>>>(
    byKindConfidence,
    () => ({}),
    (t, g) => {
      const k = g.values[2]?.[0] ?? "";
      const c = g.values[3]?.[0] ?? "";
      const row = (t[k] ??= {});
      row[c] = (row[c] ?? 0) + g.count;
    },
  );
  const weekly = (r: GroupCounts) =>
    perArea<Record<string, number>>(
      r,
      () => ({}),
      (t, g) => {
        const w = g.values[2]?.[0] ?? "";
        if (w) t[w] = (t[w] ?? 0) + g.count;
      },
    );
  const allWeeks = weekly(byWeek);
  const homes = new Map<string, { n: number; weeks: Record<string, number> }>();
  for (const g of byWeek.groups) {
    if (!core.inProduct(g, product)) continue;
    const home = member(g.values[0] ?? [], g.values[1] ?? []).home;
    if (!home) continue;
    let h = homes.get(home);
    if (!h) homes.set(home, (h = { n: 0, weeks: {} }));
    h.n += g.count;
    const w = g.values[2]?.[0] ?? "";
    if (w) h.weeks[w] = (h.weeks[w] ?? 0) + g.count;
  }
  const weeks = perArea<Record<string, number>>(
    decisionWeeks,
    () => ({}),
    (t, g) => {
      const w = g.values[2]?.[0] ?? "";
      if (w) t[w] = (t[w] ?? 0) + g.count;
    },
  );
  const sourceOf = (s: { kbId: string | null; path: string }) =>
    s.kbId && sourceCounts.has(s.kbId) ? s.kbId : stem(s.path);
  const { sources, complete } = await readSources();
  return {
    areas: outline.areas.map((a: AreaStats) => ({
      ...a,
      kindConfidence: kindConfidence.get(a.path) ?? {},
      decisionWeeks: Object.fromEntries(Object.entries(weeks.get(a.path) ?? {}).sort()),
      weeks: Object.fromEntries(Object.entries(allWeeks.get(a.path) ?? {}).sort()),
      home: homes.get(a.path)?.n ?? 0,
      homeWeeks: Object.fromEntries(Object.entries(homes.get(a.path)?.weeks ?? {}).sort()),
    })),
    roots: outline.roots,
    total: outline.total,
    unfiled: outline.unfiled,
    truncated: [
      ...outline.truncated,
      ...Object.entries({
        byConcept,
        bySource,
        bySourceArea,
        products,
        byKindConfidence,
        decisionWeeks,
        byWeek,
      })
        .filter(([, r]) => r.truncated)
        .map(([k]) => k),
    ],
    kinds: sum(counts.byKind),
    confidence: sum(counts.byConfidence),
    products: products.groups
      .map((g) => g.values[0]?.[0] ?? "")
      .filter(Boolean)
      .sort(),
    product,
    concepts: first.concept.map((c) => ({
      ...c,
      members: conceptCounts.get(c.path)?.n ?? 0,
      kinds: conceptCounts.get(c.path)?.a ?? {},
      confidence: conceptCounts.get(c.path)?.b ?? {},
      areas: [...member([c.path], []).areas].sort(
        (a, b) => tree.depth.get(b) - tree.depth.get(a) || (a < b ? -1 : 1),
      ),
    })),
    sources: sources.map((s) => ({
      ...s,
      claims: sourceCounts.get(sourceOf(s))?.n ?? 0,
      kinds: sourceCounts.get(sourceOf(s))?.a ?? {},
      areas: sourceAreas.get(sourceOf(s)) ?? {},
      homes: sourceHomes.get(sourceOf(s)) ?? {},
    })),
    sourcesComplete: complete,
    layout: core.layoutSeeds(tree),
    empty: areas.length === 0,
  };
}

async function readSources() {
  type Row = Light & {
    kind: string | null;
    sourceKind: string | null;
    recordedDate: string | null;
  };
  const sources: Row[] = [];
  for (let page = 0, offset = 0; page < SOURCE_PAGES; page++) {
    const data = await graphql<{
      src: Row[];
    }>(`{ src: source(first: ${SOURCE_PAGE}, offset: ${offset}) { path kbId title name headline kind sourceKind recordedDate } }`);
    sources.push(...data.src);
    const next = typedRootCoverage(data)?.src?.nextOffset;
    if (next == null || next <= offset) return { sources, complete: true };
    offset = next;
  }
  return { sources, complete: false };
}

/** Narrows a claim scope by kind, confidence, creation month (`YYYY-MM`), or creation week (its
 * Monday, `YYYY-MM-DD`, as the outline's weekly counts key it). */
export type ClaimMatch = {
  kind?: string;
  confidence?: string;
  month?: string;
  week?: string;
  product?: string;
};
/** Whether an ISO time falls in the week starting on the Monday `week` (`YYYY-MM-DD`). */
export const inWeek = (at: string | null, week: string) => {
  const day = (at ?? "").slice(0, 10);
  return day >= week && day < new Date(Date.parse(week) + 7 * 864e5).toISOString().slice(0, 10);
};
type Member = {
  path: string;
  createdAt: string | null;
  kind: string | null;
  confidence: string | null;
  products: string[] | null;
};
const MEMBER_FIELDS = "path createdAt kind confidence products";

/** One page of a concept's, an area's or a source's member claims, newest first. Members are
 * the concept's assertions in both link directions; an area adds its descendants' concepts and
 * its domain tags (frontmatter `tags`, matched exactly); a source's are the claims whose
 * provenance names it. */
type ClaimTarget =
  | { concept: string }
  | { area: string; outline: Pick<Outline, "areas"> }
  | { source: string };

/** Every member of a concept, area or source, with the light fields used to filter and sort. */
async function collectMembers(scope: ClaimTarget): Promise<Map<string, Member>> {
  let concepts: string[] = [];
  let domains: string[] = [];
  const members = new Map<string, Member>();
  const pageAll = async (root: string) => {
    for (let at = 0; ;) {
      const data = await graphql<{
        t: Member[];
      }>(`{ t: ${root.replace("$FIRST", `first: ${CLAIM_MAX}, offset: ${at}`)} { ${MEMBER_FIELDS} } }`);
      for (const a of data.t) members.set(a.path, a);
      const next = typedRootCoverage(data)?.t?.nextOffset;
      if (next == null || next <= at) break;
      at = next;
    }
  };
  if ("concept" in scope) concepts = [scope.concept];
  else if ("source" in scope)
    await pageAll(
      `assertion(filters: [{field: "provenanceSource", op: eq, value: ${JSON.stringify(scope.source)}}], $FIRST)`,
    );
  else {
    const byPath = new Map(scope.outline.areas.map((a) => [a.path, a]));
    const walk = (p: string): AreaStats[] => {
      const a = byPath.get(p);
      return a ? [a, ...a.children.flatMap(walk)] : [];
    };
    const tree = walk(scope.area);
    concepts = [...new Set(tree.flatMap((a) => a.concepts))];
    domains = [...new Set(tree.flatMap((a) => a.domains))];
  }
  // ponytail: reads every member's light fields to sort before paging; fine to a few thousand
  // members per scope, use a groupCounts-backed cursor if areas grow past that.
  if (concepts.length) {
    const data = await graphql<{
      c: { linkedAssertions: Member[]; linkingAssertions: Member[] }[];
    }>(`{ c: concept(filters: [{field: "path", op: in, values: ${JSON.stringify(concepts)}}], first: ${concepts.length}) { linkedAssertions { ${MEMBER_FIELDS} } linkingAssertions { ${MEMBER_FIELDS} } } }`);
    for (const c of data.c)
      for (const a of [...c.linkedAssertions, ...c.linkingAssertions]) members.set(a.path, a);
  }
  for (const tag of domains)
    await pageAll(`assertion(property: {name: "tags", value: ${JSON.stringify(tag)}}, $FIRST)`);
  return members;
}

export async function readClaims(
  scope: ClaimTarget,
  { offset = 0, first = 100, match = {} as ClaimMatch } = {},
): Promise<ClaimPage> {
  const members = await collectMembers(scope);
  const fits = (m: Member) =>
    (match.kind === undefined || (m.kind ?? "") === match.kind) &&
    (match.confidence === undefined || (m.confidence ?? "") === match.confidence) &&
    (match.month === undefined || (m.createdAt ?? "").startsWith(match.month)) &&
    (match.week === undefined || inWeek(m.createdAt, match.week)) &&
    (!match.product || !m.products?.length || m.products.includes(match.product));
  const ordered = [...members.values()]
    .filter(fits)
    .sort((x, y) => {
      const a = x.createdAt ?? "";
      const b = y.createdAt ?? "";
      return b < a ? -1 : b > a ? 1 : x.path < y.path ? -1 : 1;
    })
    .map((m) => m.path);
  const page = ordered.slice(offset, offset + first);
  const rows = page.length
    ? (
        await graphql<{
          r: ClaimRow[];
        }>(`{ r: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(page)}}], first: ${page.length}) { ${core.CLAIM_SELECTION} } }`)
      ).r
    : [];
  const at = new Map(page.map((p, i) => [p, i]));
  rows.sort((x, y) => (at.get(x.path) ?? 0) - (at.get(y.path) ?? 0));
  return {
    rows,
    total: ordered.length,
    offset,
    nextOffset: offset + first < ordered.length ? offset + first : null,
  };
}

/** One claim drawn as a mark: enough to place it (concepts, tags, source) and colour it. */
export type ClaimDot = {
  path: string;
  headline: string | null;
  kind: string | null;
  confidence: string | null;
  createdAt: string | null;
  sensitivity: string | null;
  /** As authored (`open`, `closed`, ...); null when the claim names none. */
  status?: string | null;
  provenanceSource: string | null;
  tags: string[];
  products: string[];
  concepts: string[];
  /** It contradicts, or is contradicted by, another claim through an authored Connections bullet. */
  contested: boolean;
};
export type ClaimDots = { dots: ClaimDot[]; total: number; complete: boolean };
const DOT_FIELDS =
  "path headline kind confidence createdAt sensitivity status provenanceSource tags products memberConcepts { path } connectionsSection { contradicts { path } contradictedBy { path } } contradictedBy { notePath }";
type DotRow = Omit<ClaimDot, "concepts" | "tags" | "products" | "contested"> & {
  tags: string[] | null;
  products: string[] | null;
  memberConcepts: { path: string }[] | null;
  connectionsSection?: { contradicts: unknown[] | null; contradictedBy: unknown[] | null } | null;
  contradictedBy?: unknown[] | null;
};
const toDot = ({
  memberConcepts,
  tags,
  products,
  connectionsSection: links,
  contradictedBy,
  ...r
}: DotRow): ClaimDot => ({
  ...r,
  tags: tags ?? [],
  products: products ?? [],
  concepts: (memberConcepts ?? []).map((c) => c.path).sort(),
  contested: !!(
    links?.contradicts?.length ||
    links?.contradictedBy?.length ||
    contradictedBy?.length
  ),
});

/** Every claim in a scope as a drawable mark, up to `cap` (newest first past it): the whole KB
 * (`"all"`) or one area, concept or source. Views draw individual claims when `complete` and
 * fall back to the outline's grouped counts otherwise. */
export async function readClaimDots(
  scope: ClaimTarget | "all",
  { cap = CLAIM_MAX, product = "" } = {},
): Promise<ClaimDots> {
  const inScope = (d: { products: string[] | null }) =>
    !product || !d.products?.length || d.products.includes(product);
  if (scope === "all") {
    const dots: ClaimDot[] = [];
    let complete = true;
    for (let at = 0; ;) {
      const data = await graphql<{
        t: DotRow[];
      }>(`{ t: assertion(first: ${Math.min(CLAIM_MAX, cap - dots.length)}, offset: ${at}) { ${DOT_FIELDS} } }`);
      for (const r of data.t) if (inScope(r)) dots.push(toDot(r));
      const next = typedRootCoverage(data)?.t?.nextOffset;
      if (next == null || next <= at) break;
      if (dots.length >= cap) {
        complete = false;
        break;
      }
      at = next;
    }
    return { dots, total: dots.length, complete };
  }
  const members = [...(await collectMembers(scope)).values()]
    .filter(inScope)
    .sort((x, y) => ((y.createdAt ?? "") < (x.createdAt ?? "") ? -1 : 1));
  const paths = members.slice(0, cap).map((m) => m.path);
  const dots: ClaimDot[] = [];
  for (let i = 0; i < paths.length; i += 1000) {
    const chunk = paths.slice(i, i + 1000);
    const data = await graphql<{
      t: DotRow[];
    }>(`{ t: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(chunk)}}], first: ${chunk.length}) { ${DOT_FIELDS} } }`);
    dots.push(...data.t.map(toDot));
  }
  return { dots, total: members.length, complete: members.length <= cap };
}
