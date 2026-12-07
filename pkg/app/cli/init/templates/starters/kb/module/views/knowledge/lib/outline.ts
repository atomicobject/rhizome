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
  groups: { values: string[][]; count: number; distinct?: number | null }[];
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
  products: string[];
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
  /** Open risk claims: kind risk with no status, or one `isOpen` (lib/kinds.ts) keeps open. */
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
  /** Member claims per ISO week (the Monday, YYYY-MM-DD), oldest first. Top-level areas only
   * (the river's bands); empty for a child area, which falls back to `periods`. */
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
  /** Claims whose provenance.source names this source (by id, path, or file name). */
  claims: number;
  /** Every provenance.source spelling that resolves to this source. */
  refs: string[];
  /** Its decision and risk claims, by kind. */
  kinds: Record<string, number>;
  /** Its claims per top-level area (members of the area or any descendant). */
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
  /** Full-inventory source provenance resolver, returning an in-scope source path or null. */
  resolveSource: (raw: string | null | undefined) => string | null;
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

type AreaNote = {
  path: string;
  id: string;
  title: string;
  parent: string | null;
  concepts: string[];
  conceptProducts?: Record<string, string[]>;
  domains: string[];
  products: string[];
  summarizedAt: string | null;
  cited: string[];
  resolved?: Record<string, string | null>;
};
type Light = {
  path: string;
  kbId: string | null;
  title: string;
  name: string | null;
  headline: string | null;
  products?: string[] | null;
};

const SOURCE_PAGE = 5000;
const SOURCE_PAGES = 10;
const CLAIM_MAX = 5000;

export const badge: (area: AreaStats) => string = core.badge;
export const seed: (id: string) => { angle: number; jitter: number } = core.seed;
export const hash32: (id: string) => number = core.hash32;
export const TOO_BIG_MEMBERS: number = core.TOO_BIG_MEMBERS;
export const TOO_BIG_CONCEPTS: number = core.TOO_BIG_CONCEPTS;
type GroupKey = {
  field: string;
  mode?: "EACH" | "SET";
  bucket?: Bucket;
  also?: string[];
  /** GraphQL text, such as `$areas` from `areaVariables`. */
  classes?: string;
  /** Keep only the first class, in list order, that a record takes. */
  firstClass?: boolean;
  /** Drop records with no value for the key, as a filter would. */
  required?: boolean;
};
/** A `groupCounts` call as aliased GraphQL text, for a view's own extra lens. */
export const groupCountsCall: (
  alias: string,
  keys: GroupKey[],
  options?: {
    filters?: { field: string; op: string; value?: string; values?: string[] }[];
    first?: number;
    distinct?: GroupKey;
  },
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
/** The area key: a record's areas (own plus descendants' concepts and domains), one group per
 * area containing it. Run calls using it through `groupCountsQuery` with `areaVariables`. */
export const AREA: GroupKey = core.AREA;

const stem = (p: string) => p.replace(/\.md$/i, "").split("/").pop() ?? p;
const stripRef = (ref: string) =>
  String(ref)
    .trim()
    .replace(/^\[\[|\]\]$/g, "")
    .split("|")[0]
    .split("#")[0]
    .trim();

/** One resolver for source provenance references across outline joins, claim reads and dot joins.
 * Matches a source by unique `kbId`, exact note path (with or without `.md`), or unique filename
 * stem (case-insensitive), without letting an explicit path fall back to another directory's stem. */
export function createSourceResolver(
  sources: { path?: string; id?: string; kbId?: string | null }[],
) {
  const pathOf = (s: { path?: string; id?: string }) => s.path ?? s.id ?? "";
  const byId = new Map<string, string[]>();
  const byPath = new Map<string, string>();
  const byStem = new Map<string, string[]>();
  const push = (map: Map<string, string[]>, k: string, v: string) =>
    map.set(k, [...(map.get(k) ?? []), v]);
  for (const s of sources) {
    const p = pathOf(s);
    if (!p) continue;
    const noExt = p.replace(/\.md$/i, "");
    byPath.set(p.toLowerCase(), p);
    byPath.set(noExt.toLowerCase(), p);
    if (s.kbId?.trim()) push(byId, s.kbId.trim(), p);
    push(byStem, stem(p).toLowerCase(), p);
  }
  const resolve = (raw: string | null | undefined): string | null => {
    if (!raw) return null;
    const t = stripRef(raw);
    if (!t) return null;
    const id = byId.get(t);
    if (id) return id.length === 1 ? id[0] : null;
    const exact = byPath.get(t.toLowerCase());
    if (exact) return exact;
    if (t.includes("/")) return null;
    const st = byStem.get(t.replace(/\.md$/i, "").toLowerCase());
    return st && st.length === 1 ? st[0] : null;
  };
  const refsFor = (s: { path?: string; id?: string; kbId?: string | null }): string[] => {
    const p = pathOf(s);
    if (!p) return [];
    const noExt = p.replace(/\.md$/i, "");
    const st = stem(p);
    const candidates = [s.kbId?.trim() ?? "", p, noExt, st, st ? `${st}.md` : ""].filter(Boolean);
    return [...new Set(candidates.filter((ref) => resolve(ref) === p))];
  };
  return { resolve, refsFor };
}

/** Reads the outline in two rounds: area notes and concepts (paged); then the grouped counts (the
 * area tree passed as classes), finding target resolutions, and the cited claims, which read note
 * files and so stay out of the counts request's cache. The source list reads alongside both rounds.
 * `bucket` sets the period of `AreaStats.periods`. When `product` is set, every typed read keeps
 * only records naming that product or shared records with no products. */
export async function readOutline({
  bucket = "MONTH" as Bucket,
  product = "",
}: { bucket?: Bucket; product?: string } = {}): Promise<Outline> {
  // The source list is needed only to join the counts, so it reads alongside both rounds.
  const sourceRead = readSources();
  const first = await graphql<{
    area: unknown[];
    concept: Light[];
  }>(`{ area(first: 1000) { ${core.AREA_SELECTION} } concept(first: ${CLAIM_MAX}) { path kbId title name headline products } }`);
  const allConcepts: Light[] = [...first.concept];
  for (
    let page = 1, next = typedRootCoverage(first)?.concept?.nextOffset;
    page < SOURCE_PAGES && next != null && next > 0;
    page++
  ) {
    const data = await graphql<{
      concept: Light[];
    }>(`{ concept(first: ${CLAIM_MAX}, offset: ${next}) { path kbId title name headline products } }`);
    allConcepts.push(...data.concept);
    const following = typedRootCoverage(data)?.concept?.nextOffset;
    if (following == null || following <= next) break;
    next = following;
  }
  const conceptProductsByPath = new Map(allConcepts.map((c) => [c.path, c.products ?? null]));
  const allAreas: AreaNote[] = first.area.map(core.areaFromRow);
  const scopedConcepts = allConcepts.filter((c) => core.matchesProduct(c.products, product));
  const conceptInScope = (area: AreaNote, path: string) => {
    const products =
      area.conceptProducts && Object.hasOwn(area.conceptProducts, path)
        ? area.conceptProducts[path]
        : conceptProductsByPath.get(path);
    return core.matchesProduct(products, product);
  };
  const areas: AreaNote[] = allAreas
    .filter((a) => core.matchesProduct(a.products, product))
    .map((a) => (product ? { ...a, concepts: a.concepts.filter((c) => conceptInScope(a, c)) } : a));
  const tree = core.buildTree(areas);
  const scoped = (keys: GroupKey[]): GroupKey[] => core.scopedKeys(keys, product);
  const week = { field: "createdTime", bucket: "WEEK" as Bucket };
  const { query, variables } = core.groupCountsQuery(
    [
      ...core.outlineCalls(areas, { bucket, product }),
      core.groupCountsCall(
        "byConcept",
        scoped([{ field: "memberConcepts" }, { field: "kind" }, { field: "confidence" }]),
      ),
      core.groupCountsCall("bySource", scoped([{ field: "provenanceSource" }])),
      core.groupCountsCall(
        "bySourceKind",
        scoped([{ field: "provenanceSource" }, { field: "kind" }]),
        {
          filters: [{ field: "kind", op: "in", values: ["decision", "risk"] }],
        },
      ),
      core.groupCountsCall("bySourceArea", scoped([{ field: "provenanceSource" }, core.TOP])),
      core.groupCountsCall("products", [{ field: "products" }]),
      core.groupCountsCall("decisionWeeks", scoped([core.AREA, week]), {
        filters: [{ field: "kind", op: "eq", value: "decision" }],
      }),
      core.groupCountsCall("weeks", scoped([core.TOP, week])),
      core.groupCountsCall("homeWeeks", scoped([core.HOME, week])),
      core.groupCountsCall("bySourceHome", scoped([{ field: "provenanceSource" }, core.HOME])),
    ],
    core.areaVariables(tree),
  );
  const cited = [...new Set(areas.flatMap((a) => a.cited))];
  const [counts, rawCitedRows, resolved, { sources: allSources, complete }] = await Promise.all([
    graphql<Record<string, GroupCounts>>(query, variables),
    cited.length
      ? graphql<{
          cited: { products?: string[] | null }[];
        }>(`{ cited: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(cited)}}], first: ${cited.length}) { ${core.CITED_SELECTION} } }`).then(
          (d) => d.cited,
        )
      : [],
    core.resolveTargets(graphql, areas),
    sourceRead,
  ]);
  const citedRows = rawCitedRows.filter((r) => core.matchesProduct(r.products, product));
  const sources = allSources.filter((s) => core.matchesProduct(s.products, product));
  const areasWithResolved = areas.map((a) => ({ ...a, resolved }));
  const outline = core.computeOutline(areasWithResolved, counts, citedRows, { product });
  const member = core.membership(tree);
  const groups = (r: GroupCounts) => r.groups.filter((g) => core.inProduct(g, product));
  const value = (g: GroupCounts["groups"][number], i: number) => g.values[i]?.[0] ?? "";
  const bump = (t: Record<string, number>, key: string, n: number) => (t[key] = (t[key] ?? 0) + n);
  // Tallies groups into nested records: by(r, i, j) maps value i to value j to a count.
  const by = (r: GroupCounts, i: number, j: number) => {
    const out = new Map<string, Record<string, number>>();
    for (const g of groups(r)) {
      const key = value(g, i);
      let t = out.get(key);
      if (!t) out.set(key, (t = {}));
      bump(t, value(g, j), g.count);
    }
    return out;
  };
  const total = (t: Record<string, number> | undefined) =>
    Object.values(t ?? {}).reduce((n, c) => n + c, 0);
  const conceptKinds = by(counts.byConcept, 0, 1);
  const conceptConfidence = by(counts.byConcept, 0, 2);
  // Resolve source references against the full source inventory so hiding another product's
  // source never makes an ambiguous bare stem resolve to an unrelated source.
  const sourceResolver = createSourceResolver(allSources);
  const sourceClaims = new Map<string, number>();
  const sourceKinds = new Map<string, Record<string, number>>();
  const sourceAreas = new Map<string, Record<string, number>>();
  const sourceHomes = new Map<string, Record<string, number>>();
  const seenSourceRefs = new Map<string, Set<string>>();
  const rememberRef = (srcPath: string, raw: string) => {
    let set = seenSourceRefs.get(srcPath);
    if (!set) seenSourceRefs.set(srcPath, (set = new Set()));
    set.add(raw);
  };
  for (const g of groups(counts.bySource)) {
    const raw = value(g, 0);
    const srcPath = sourceResolver.resolve(raw);
    if (!srcPath) continue;
    rememberRef(srcPath, raw);
    sourceClaims.set(srcPath, (sourceClaims.get(srcPath) ?? 0) + g.count);
  }
  const bySourceResolved = (r: GroupCounts, out: Map<string, Record<string, number>>) => {
    for (const g of groups(r)) {
      const raw = value(g, 0);
      const srcPath = sourceResolver.resolve(raw);
      if (!srcPath) continue;
      rememberRef(srcPath, raw);
      let t = out.get(srcPath);
      if (!t) out.set(srcPath, (t = {}));
      bump(t, value(g, 1), g.count);
    }
  };
  bySourceResolved(counts.bySourceKind, sourceKinds);
  bySourceResolved(counts.bySourceArea, sourceAreas);
  bySourceResolved(counts.bySourceHome, sourceHomes);
  const decisionWeeks = by(counts.decisionWeeks, 0, 1);
  const weeks = by(counts.weeks, 0, 1);
  const homeWeeks = by(counts.homeWeeks, 0, 1);
  const dated = (t: Record<string, number> | undefined) =>
    Object.fromEntries(
      Object.entries(t ?? {})
        .filter(([w]) => w)
        .sort(),
    );
  const filed = (t: Record<string, number> | undefined) => {
    const out = { ...t };
    delete out[""];
    return out;
  };
  const products = [
    ...new Set(
      [
        ...counts.products.groups.map((g) => g.values[0]?.[0] ?? ""),
        ...allAreas.flatMap((a) => [
          ...a.products,
          ...Object.values(a.conceptProducts ?? {}).flat(),
        ]),
        ...allConcepts.flatMap((c) => c.products ?? []),
        ...allSources.flatMap((s) => s.products ?? []),
      ].filter(Boolean),
    ),
  ].sort();
  const scopedSourcePaths = new Set(sources.map((s) => s.path));
  const resolveScopedSource = (raw: string | null | undefined): string | null => {
    const p = sourceResolver.resolve(raw);
    return p && scopedSourcePaths.has(p) ? p : null;
  };
  return {
    areas: outline.areas.map((a: AreaStats) => ({
      ...a,
      decisionWeeks: dated(decisionWeeks.get(a.path)),
      weeks: dated(weeks.get(a.path)),
      home: total(homeWeeks.get(a.path)),
      homeWeeks: dated(homeWeeks.get(a.path)),
    })),
    roots: outline.roots,
    total: outline.total,
    unfiled: outline.unfiled,
    truncated: outline.truncated,
    kinds: outline.kinds,
    confidence: outline.confidence,
    products,
    product,
    resolveSource: resolveScopedSource,
    concepts: scopedConcepts.map((c) => ({
      path: c.path,
      kbId: c.kbId,
      title: c.title,
      name: c.name,
      headline: c.headline,
      members: total(conceptKinds.get(c.path)),
      kinds: conceptKinds.get(c.path) ?? {},
      confidence: conceptConfidence.get(c.path) ?? {},
      areas: [...member([c.path], []).areas].sort(
        (a, b) => tree.depth.get(b) - tree.depth.get(a) || (a < b ? -1 : 1),
      ),
    })),
    sources: sources.map((s) => ({
      path: s.path,
      kbId: s.kbId,
      title: s.title,
      name: s.name,
      headline: s.headline,
      kind: s.kind,
      recordedDate: s.recordedDate,
      sourceKind: s.sourceKind,
      claims: sourceClaims.get(s.path) ?? 0,
      refs: [...new Set([...sourceResolver.refsFor(s), ...(seenSourceRefs.get(s.path) ?? [])])],
      kinds: sourceKinds.get(s.path) ?? {},
      areas: filed(sourceAreas.get(s.path)),
      homes: filed(sourceHomes.get(s.path)),
    })),
    sourcesComplete: complete,
    layout: core.layoutSeeds(tree),
    empty: allAreas.length === 0,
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
    }>(`{ src: source(first: ${SOURCE_PAGE}, offset: ${offset}) { path kbId title name headline kind sourceKind recordedDate products } }`);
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
  tags: string[] | null;
  provenanceSource: string | null;
};
const MEMBER_FIELDS = "path createdAt kind confidence products tags provenanceSource";

/** One page of a concept's, an area's or a source's member claims, newest first. Members are
 * the concept's assertions in both link directions; an area adds its descendants' concepts and
 * its domain tags (frontmatter `tags`, matched exactly); a source's are the claims whose
 * provenance names it. */
type ClaimTarget =
  | { concept: string }
  | { area: string; outline: Pick<Outline, "areas"> }
  | {
      source: string | string[];
      sourcePath?: string;
      resolveSource?: (raw: string | null | undefined) => string | null;
    };

/** Every member of a concept, area or source, with the light fields used to filter and sort. */
async function collectMembers(scope: ClaimTarget): Promise<Map<string, Member>> {
  let concepts: string[] = [];
  let domains: string[] = [];
  const members = new Map<string, Member>();
  const pageAll = async (root: string, keep: (m: Member) => boolean = () => true) => {
    for (let at = 0; ;) {
      const data = await graphql<{
        t: Member[];
      }>(`{ t: ${root.replace("$FIRST", `first: ${CLAIM_MAX}, offset: ${at}`)} { ${MEMBER_FIELDS} } }`);
      for (const a of data.t) if (keep(a)) members.set(a.path, a);
      const cov = typedRootCoverage(data)?.t;
      const next = cov ? cov.nextOffset : data.t.length === CLAIM_MAX ? at + data.t.length : null;
      if (next == null || next <= at) break;
      at = next;
    }
  };
  if ("concept" in scope) concepts = [scope.concept];
  else if ("source" in scope) {
    const refs = [
      ...new Set((Array.isArray(scope.source) ? scope.source : [scope.source]).filter(Boolean)),
    ];
    const keepSource =
      scope.resolveSource && scope.sourcePath
        ? (a: Member) => scope.resolveSource!(a.provenanceSource) === scope.sourcePath
        : () => true;
    if (refs.length === 1)
      await pageAll(
        `assertion(filters: [{field: "provenanceSource", op: eq, value: ${JSON.stringify(refs[0])}}], $FIRST)`,
        keepSource,
      );
    else if (refs.length > 1)
      await pageAll(
        `assertion(filters: [{field: "provenanceSource", op: in, values: ${JSON.stringify(refs)}}], $FIRST)`,
        keepSource,
      );
  } else {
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
  if (domains.length) {
    const domainValues = [...new Set(domains.flatMap((tag) => [tag, `#${tag}`]))];
    await pageAll(
      `assertion(filters: [{field: "tags", op: in, values: ${JSON.stringify(domainValues)}}], $FIRST)`,
      (a) => core.hasExactDomainTag(a.tags, domains),
    );
  }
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

/** The claims at `paths` as drawable marks, a thousand a request. */
async function readDotsAt(paths: string[]): Promise<ClaimDot[]> {
  const dots: ClaimDot[] = [];
  for (let i = 0; i < paths.length; i += 1000) {
    const chunk = paths.slice(i, i + 1000);
    const data = await graphql<{
      t: DotRow[];
    }>(`{ t: assertion(filters: [{field: "path", op: in, values: ${JSON.stringify(chunk)}}], first: ${chunk.length}) { ${DOT_FIELDS} } }`);
    dots.push(...data.t.map(toDot));
  }
  return dots;
}

/** Every claim counted once by where a view draws it and by what its health needs, for a view
 * past the dot cap. `classes` lists the places in order; a claim counts in the first whose
 * values hold one of its concepts or tags (`home`, "" for none). `kind` keeps only risk and
 * question, the kinds health reads. Contradicts relations live on Connections sections, which a
 * count of assertions cannot key by, so the claims in one are read as rows beside it. */
export async function readDrawnCounts(
  classes: { label: string; values: string[] }[],
  product = "",
): Promise<{
  rows: { home: string; kind: string; status: string; confidence: string; count: number }[];
  contested: ClaimDot[];
  truncated: boolean;
}> {
  const home: GroupKey = { ...core.AREA, classes: "$drawn", firstClass: true };
  const kind: GroupKey = {
    field: "kind",
    classes: `[{label: "risk", values: ["risk"]}, {label: "question", values: ["question"]}]`,
  };
  const { query, variables } = core.groupCountsQuery(
    [
      core.groupCountsCall(
        "drawn",
        core.scopedKeys([home, kind, { field: "status" }, { field: "confidence" }], product),
      ),
    ],
    { drawn: classes },
  );
  const linked = async (field: string) => {
    const paths: string[] = [];
    for (let at = 0; ;) {
      const data = await graphql<{
        t: { notePath: string; to: { path: string }[] | null }[];
      }>(`{ t: assertionConnections(filters: [{field: "${field}", op: exists}], first: ${CLAIM_MAX}, offset: ${at}) { notePath to: ${field} { path } } }`);
      for (const r of data.t) paths.push(r.notePath, ...(r.to ?? []).map((l) => l.path));
      const next = typedRootCoverage(data)?.t?.nextOffset;
      if (next == null || next <= at) return paths;
      at = next;
    }
  };
  const [counts, contested] = await Promise.all([
    graphql<{ drawn: GroupCounts }>(query, variables),
    Promise.all([linked("contradicts"), linked("contradictedBy")]).then((p) =>
      readDotsAt([...new Set(p.flat())].sort()),
    ),
  ]);
  const value = (g: GroupCounts["groups"][number], i: number) => g.values[i]?.[0] ?? "";
  return {
    rows: counts.drawn.groups
      .filter((g) => core.inProduct(g, product))
      .map((g) => ({
        home: value(g, 0),
        kind: value(g, 1),
        status: value(g, 2),
        confidence: value(g, 3),
        count: g.count,
      })),
    contested: contested.filter(
      (d) => !product || !d.products.length || d.products.includes(product),
    ),
    truncated: counts.drawn.truncated,
  };
}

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
  const dots = await readDotsAt(members.slice(0, cap).map((m) => m.path));
  return { dots, total: members.length, complete: members.length <= cap };
}
