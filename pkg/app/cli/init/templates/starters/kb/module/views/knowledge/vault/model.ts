// The view model Atlas, Boards, Strata and Structure render (SPEC-0145). One outline read
// (lib/outline.ts) produces it; `useVaultOutline` adapts that read to this shape, so the
// views never query on their own except for on-demand claim pages.

/** Counts keyed by a raw field value ("" for a missing value). */
export type Counts = Record<string, number>;

export type FindingVM = {
  text: string;
  /** Finding-level failure (such as `uncited` when a finding carries no citations). */
  problem?: "uncited";
  citations: {
    path: string;
    title: string;
    problem?: "missing" | "not-member" | "superseded" | "withdrawn" | "edited" | "restricted";
  }[];
};

export type AreaStats = {
  /** Distinct member claims, own plus descendants'. */
  members: number;
  byKind: Counts;
  byConfidence: Counts;
  /** Claims created per month, `YYYY-MM` ascending over the KB's own range. */
  perMonth: { month: string; count: number }[];
  /** Optional: claims created per ISO week, `week` = its Monday as `YYYY-MM-DD`, ascending. Strata
   * shapes its bands by week when present and by month otherwise. */
  perWeek?: { week: string; count: number }[];
  openRisks: number;
  decisions: number;
  /** Members with sensitivity team-only or leadership (included in the counts above). */
  restricted: number;
  /** Since `summarizedAt`: new member claims, cited claims edited/superseded/withdrawn, sources newly contributing. */
  newSince: number;
  changedCitations: number;
  newSources: number;
  /** Members by kind, then confidence ("" for missing), for the Boards risk matrix. */
  byKindConfidence?: Record<string, Counts>;
  /** Member decisions per ISO week (`YYYY-MM-DD`, the Monday) and per `YYYY-MM` month, ascending. */
  decisionsPerWeek?: { week: string; count: number }[];
  decisionsPerMonth?: { month: string; count: number }[];
  /** Optional: claims whose home (deepest area) is this one, so they sum to the filed claims where
   * `members` overlap, and those per ISO week. Strata draws each claim once with these. */
  home?: number;
  homePerWeek?: { week: string; count: number }[];
};

export type AreaVM = {
  /** Area note path; the stable id for layout seeds. */
  id: string;
  title: string;
  parentId: string | null;
  depth: number;
  childIds: string[];
  conceptIds: string[];
  domains: string[];
  products: string[];
  summary: string | null;
  summarizedAt: string | null;
  findings: FindingVM[];
  stats: AreaStats;
  /** Other areas sharing members, strongest first. */
  related: { id: string; shared: number }[];
  tooBig: boolean;
  /** Top-level hand pin, 0..1 each axis. */
  pin?: { x: number; y: number };
};

export type ConceptVM = {
  /** Concept note path. */
  id: string;
  title: string;
  headline: string | null;
  members: number;
  byKind: Counts;
  byConfidence: Counts;
  /** Areas that link this concept. */
  areaIds: string[];
  /** Member claims created per month, `YYYY-MM` ascending; Atlas's time lens falls back to the home area's when absent. */
  perMonth?: { month: string; count: number }[];
};

export type SourceVM = {
  /** Source note path. */
  id: string;
  /** Logical source id (`id` in frontmatter), when recorded. */
  kbId?: string | null;
  /** Every provenance.source reference spelling that resolves to this source. */
  refs?: string[];
  title: string;
  headline: string | null;
  /** meeting, brief, deck, reference, ... as authored. */
  kind: string | null;
  /** ISO date or null when unreadable. */
  date: string | null;
  claims: number;
  byArea: Counts;
  /** Optional: claims by home area, each claim once. */
  byHome?: Counts;
  decisions: number;
  risks: number;
};

export type VaultOutline = {
  areas: AreaVM[];
  concepts: ConceptVM[];
  sources: SourceVM[];
  /** Distinct claims in scope, and how many belong to no area. */
  total: number;
  unfiled: number;
  byKind: Counts;
  byConfidence: Counts;
  /** `YYYY-MM` ascending, the KB's own range. */
  months: string[];
  /** Every product named in the KB, and the current scope ("" = all). */
  products: string[];
  product: string;
  /** Full-inventory source provenance resolver shared by outline joins, claim reads, and dot joins. */
  resolveSource?: (raw: string | null | undefined) => string | null;
};

/** One page of member claims for an area or concept, fetched on demand. */
export type ClaimRow = {
  path: string;
  title: string;
  kind: string | null;
  confidence: string | null;
  createdAt: string | null;
  sensitivity: string | null;
};
export type ClaimPage = { rows: ClaimRow[]; total: number; nextOffset: number | null };
/** `kind` or `confidence` "" means a missing value; `product` narrows the page to the outline's product scope. */
export type ClaimScope = {
  areaId?: string;
  conceptId?: string;
  sourceId?: string;
  kind?: string;
  confidence?: string;
  month?: string;
  /** A creation week by its Monday, `YYYY-MM-DD`. */
  week?: string;
  product?: string;
};

/** One claim drawn as a mark, for views that show individual claims when the scope is small
 * enough (`useClaimDots`). `areaIds` are every area containing it; `homeId` is the deepest. */
export type ClaimDotVM = {
  path: string;
  title: string;
  kind: string | null;
  confidence: string | null;
  createdAt: string | null;
  sensitivity: string | null;
  /** Optional: the claim's status as authored; a risk or question without one is open. */
  status?: string | null;
  /** Source note path, when the claim's provenance names a known source. */
  sourceId: string | null;
  conceptIds: string[];
  tags: string[];
  products: string[];
  areaIds: string[];
  homeId: string | null;
  /** In an authored contradicts relation with another claim, either direction. */
  contested?: boolean;
};
/** One class of a grouped count's key: records holding any of `values` take `label`. */
export type DrawnClass = { label: string; values: string[] };
/** Claims counted by where a pack draws them, for views past the dot cap. `rows` count every claim
 * once by its `home` (the first `DrawnClass` it matches, "" for none) and the fields its health
 * needs: `kind` is "risk", "question" or "" for any other, and "" is a missing value. `contested`
 * are the claims in an authored contradicts relation, which the count cannot see. */
export type DrawnCounts = {
  rows: { home: string; kind: string; status: string; confidence: string; count: number }[];
  contested: Pick<ClaimDotVM, "kind" | "confidence" | "status" | "conceptIds" | "tags">[];
  /** The count hit its group limit: figures are lower bounds. */
  truncated: boolean;
};
/** One claim's details read on demand: its authored validity date and its contradictions, either direction. */
export type ClaimDetailVM = { validFrom: string | null; contradicts: string[] };
/** `complete` is false when the scope held more than the cap: draw counts instead. */
export type ClaimDotSet = { dots: ClaimDotVM[]; total: number; complete: boolean };
/** "all" is the whole KB in the outline's product scope. */
export type DotScope = "all" | { areaId: string } | { conceptId: string } | { sourceId: string };
