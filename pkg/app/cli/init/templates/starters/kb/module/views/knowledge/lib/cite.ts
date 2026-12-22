// Select-for-chat descriptors for the canvas views (Boards, Atlas, Structure). Spread one on the
// element that draws a claim, concept, area or list of claims, and a person who picks it hands
// the agent its note paths, the figures shown, and a query for current data, not just its text.
// Kit-free so `node --test` imports it; the attribute is the kit's `citeTarget` format.

type Ref = { notePath: string; kind: "NOTE" };
type Related = { role: string; ref: Ref };
type Values = Record<string, unknown>;
export type CiteProps = { "data-rhizome-cite": string };

/** Related records a descriptor lists; the host keeps at most 50. */
const RELATED_MAX = 40;

/** The host ignores a descriptor over 16 KiB, so long text is clipped and related records give way. */
const DESCRIPTOR_BUDGET = 15 * 1024;
const TEXT_MAX = 2000;

const ref = (notePath: string): Ref => ({ notePath, kind: "NOTE" });

/** Drops empty values so the agent reads only what the view showed, and clips long text. */
const present = (values: Values): Values =>
  Object.fromEntries(
    Object.entries(values)
      .filter(
        ([, v]) =>
          v !== null &&
          v !== undefined &&
          v !== "" &&
          !(Array.isArray(v) && !v.length) &&
          !(typeof v === "object" && !Array.isArray(v) && !Object.keys(v as object).length),
      )
      .map(([k, v]) => [
        k,
        typeof v === "string" && v.length > TEXT_MAX ? `${v.slice(0, TEXT_MAX)}…` : v,
      ]),
  );

const MEMBER_FIELDS =
  "path headline kind confidence status createdAt products withdrawnAt supersededBy { notePath }";

const CONCEPT_MEMBERS = `query ConceptMembers($ref: String!) {
  node(ref: $ref) { ... on Concept { path headline linkedAssertions { ${MEMBER_FIELDS} } linkingAssertions { ${MEMBER_FIELDS} } } }
}`;

const AREA_INPUTS = `query AreaInputs($ref: String!) {
  node(ref: $ref) { ... on Area { path title parent { path } domains products summarizedAt concepts { path headline } findingsSection { citedAssertions { path headline } } } }
}`;

const CLAIM = `query Claim($ref: String!) {
  node(ref: $ref) { ... on Assertion { path headline kind confidence status createdAt products provenanceSource tags memberConcepts { path } } }
}`;

type Lookup = { tool: "ontology_query"; arguments: { query: string; variables: Values } };

const lookup = (query: string, path: string): Lookup => ({
  tool: "ontology_query",
  arguments: { query, variables: { ref: path } },
});

function cite(
  label: string,
  inspection: {
    primary?: string | null;
    related?: { role: string; path: string }[];
    total?: number;
    values: Values;
    lookups?: Lookup[];
  },
): CiteProps {
  const listed = inspection.related ?? [];
  let related: Related[] = listed
    .slice(0, RELATED_MAX)
    .map((r) => ({ role: r.role, ref: ref(r.path) }));
  let complete = listed.length <= RELATED_MAX && (inspection.total ?? 0) <= listed.length;
  // The host refuses a label with line breaks.
  const shown = label.replace(/\s+/g, " ").trim().slice(0, 500) || "Untitled";
  const values = present(inspection.values);

  const json = () =>
    JSON.stringify({
      v: 1,
      label: shown,
      inspection: {
        subject: "record",
        ...(inspection.primary ? { primary: ref(inspection.primary) } : {}),
        ...(related.length ? { related } : {}),
        values,
        ...(inspection.lookups?.length ? { lookups: inspection.lookups } : {}),
        coverage: complete ? "complete" : "partial",
      },
    });

  let out = json();

  while (out.length > DESCRIPTOR_BUDGET && related.length) {
    related = related.slice(0, related.length >> 1);
    complete = false;
    out = json();
  }

  return { "data-rhizome-cite": out };
}

/** The fields a claim mark knows; every view's claim shape has at least these. */
export type CitedClaim = {
  path: string;
  title: string;
  kind?: string | null;
  confidence?: string | null;
  createdAt?: string | null;
  status?: string | null;
  sensitivity?: string | null;
  sourceId?: string | null;
  conceptIds?: string[];
  areaIds?: string[];
  homeId?: string | null;
  products?: string[];
};

/** One claim (assertion note). `context` names where it is drawn, such as its board. */
export function claimCite(claim: CitedClaim, context: Values = {}): CiteProps {
  return cite(claim.title, {
    primary: claim.path,
    related: [
      ...(claim.sourceId ? [{ role: "source", path: claim.sourceId }] : []),
      ...(claim.conceptIds ?? []).map((path) => ({ role: "member of concept", path })),
    ],
    values: {
      type: "claim",
      kind: claim.kind,
      confidence: claim.confidence,
      status: claim.status,
      createdAt: claim.createdAt,
      sensitivity: claim.sensitivity,
      products: claim.products,
      areas: claim.areaIds,
      homeArea: claim.homeId,
      ...context,
    },
    lookups: [lookup(CLAIM, claim.path)],
  });
}

/** Counts by raw kind, as the view drew them. */
type Counts = Record<string, number>;

/** A concept: its note, the member claims drawn with it, and the counts shown. */
export function conceptCite(
  concept: {
    id: string;
    title: string;
    headline?: string | null;
    members: number;
    byKind?: Counts;
  },
  {
    claims = [],
    product = "",
    context = {},
  }: { claims?: string[]; product?: string; context?: Values } = {},
): CiteProps {
  return cite(concept.title, {
    primary: concept.id,
    related: claims.map((path) => ({ role: "member claim", path })),
    total: concept.members,
    values: {
      type: "concept",
      headline: concept.headline,
      memberClaims: concept.members,
      claimsByKind: concept.byKind,
      membership:
        "Assertions that link this concept or that it links (Assertion.memberConcepts), counted in the product scope.",
      product,
      ...context,
    },
    lookups: [lookup(CONCEPT_MEMBERS, concept.id)],
  });
}

/** An area: its note, its child areas and concepts, and the rolled-up counts shown. */
export function areaCite(
  area: {
    id: string;
    title: string;
    summary?: string | null;
    summarizedAt?: string | null;
    childIds?: string[];
    conceptIds?: string[];
    domains?: string[];
    stats?: { members: number; byKind?: Counts; openRisks?: number; decisions?: number };
  },
  { product = "", context = {} }: { product?: string; context?: Values } = {},
): CiteProps {
  return cite(area.title, {
    primary: area.id,
    related: [
      ...(area.childIds ?? []).map((path) => ({ role: "child area", path })),
      ...(area.conceptIds ?? []).map((path) => ({ role: "concept", path })),
    ],
    values: {
      type: "area",
      summary: area.summary,
      summarizedAt: area.summarizedAt,
      domains: area.domains,
      memberClaims: area.stats?.members,
      claimsByKind: area.stats?.byKind,
      openRisks: area.stats?.openRisks,
      decisions: area.stats?.decisions,
      membership:
        "Distinct assertions that are members of its concepts or carry one of its domain tags, plus its child areas' members, counted in the product scope.",
      product,
      ...context,
    },
    lookups: [lookup(AREA_INPUTS, area.id)],
  });
}

/** An area's finding: the area note, the finding text, and the claims it cites. */
export function findingCite(
  area: string,
  finding: { text: string; citations: { path: string; problem?: string }[] },
  index: number,
): CiteProps {
  // The label reads like the sticky: a wikilink shows as its alias or note name.
  const label = finding.text.replace(
    /\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|([^\]]+))?\]\]/g,
    (_, target: string, alias?: string) => alias ?? target.split("/").pop()!.replace(/\.md$/, ""),
  );

  return cite(label, {
    primary: area,
    related: finding.citations.map((c) => ({ role: "cited claim", path: c.path })),
    values: {
      type: "area finding",
      finding: index + 1,
      text: finding.text,
      citationProblems: Object.fromEntries(
        finding.citations.flatMap((c) => (c.problem ? [[c.path, c.problem]] : [])),
      ),
    },
    lookups: [lookup(AREA_INPUTS, area)],
  });
}

/** A group of claims with no note of its own, such as a kind, tag, neighborhood or bin. */
export function claimsCite(
  title: string,
  {
    claims,
    total,
    owner,
    values = {},
  }: { claims: string[]; total: number; owner?: string | null; values?: Values },
): CiteProps {
  // The group's own claims come from its owner's members, filtered as `values` says.
  const members = owner?.startsWith("areas/")
    ? AREA_INPUTS
    : owner?.startsWith("concepts/")
      ? CONCEPT_MEMBERS
      : null;

  return cite(title, {
    primary: owner,
    related: claims.map((path) => ({ role: "claim", path })),
    total,
    values: { type: "claims", claims: total, ...values },
    lookups: owner && members ? [lookup(members, owner)] : [],
  });
}

// The claims a source gave are those whose provenance.source names it, in any spelling.
const SOURCE = `query SourceClaims($refs: [String!]!) {
  assertion(filters: [{field: "provenanceSource", op: in, values: $refs}]) { path headline kind confidence products provenanceSource }
}`;

/** A source note and the counts the view shows for it. */
export function sourceCite(source: {
  id: string;
  title: string;
  headline?: string | null;
  kind?: string | null;
  date?: string | null;
  claims?: number;
  kbId?: string | null;
  refs?: string[];
}): CiteProps {
  const refs = source.refs?.length
    ? source.refs
    : [source.id, ...(source.kbId ? [source.kbId] : [])];

  return cite(source.title, {
    primary: source.id,
    values: {
      type: "source",
      headline: source.headline,
      kind: source.kind,
      date: source.date,
      claims: source.claims,
    },
    lookups: [{ tool: "ontology_query", arguments: { query: SOURCE, variables: { refs } } }],
  });
}

/** An artifact note, which states no figures of its own. */
export const artifactCite = (path: string, title: string): CiteProps =>
  cite(title, { primary: path, values: { type: "artifact" } });
