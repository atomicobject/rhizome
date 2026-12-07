import {
  canonicalEdges,
  makeResolver,
  CITES,
  MENTIONS,
  REFERENCES,
  ARTIFACT_SUPPORTED_BY,
  EXTRACTED,
  RELATED_CONCEPTS,
} from "./relations.ts";
import type { Declaration, Edge } from "./relations.ts";
import { noteBody, splitLines } from "./locators.ts";
import type { PassageResult, SourceText } from "./locators.ts";

export type Ref = {
  notePath: string;
  kind: string;
  fragment?: string | null;
  nodeId?: string | null;
  typeName?: string | null;
  structuralFingerprint?: string | null;
};
/** A relationship endpoint as GraphQL returns it (`NodeRef`, selected with `structural`). */
export type Endpoint = {
  notePath: string;
  kind?: string | null;
  fragment?: string | null;
  nodeId?: string | null;
  typeName?: string | null;
  structural?: string | null;
};
/** The identity key of a ref: its note path, plus the fragment for an embedded node.
 * It is also the string `node(ref:)` resolves, and it equals a record's GraphQL `path`. */
export const refKey = (ref: { notePath: string; fragment?: string | null }) =>
  ref.fragment ? `${ref.notePath}#${ref.fragment}` : ref.notePath;
/** Whether an endpoint is a structured RECORD node rather than a Markdown note or section. */
export const isRecord = (e: { fragment?: string | null }) =>
  /^record(-pos)?:/.test(e.fragment ?? "");
/** A positional RECORD (AO `key: null`): its locator is bound to the file revision read. */
export const isPositional = (e: { fragment?: string | null }) =>
  (e.fragment ?? "").startsWith("record-pos:");
/** How a positional record is labelled wherever it is listed (SPEC-0133 R3). */
export const POSITIONAL = "Positional record: its link names this revision of the file";
/** The key of the record an endpoint belongs to: a RECORD node is its own record, while a
 * Markdown section (such as a claim's Connections) belongs to its note. */
export const ownerKey = (e: Endpoint) => (isRecord(e) ? refKey(e) : e.notePath);
export type RecordLink = {
  ref: Ref;
  path: string;
  kbId?: string | null;
  title: string;
  headline?: string | null;
  name?: string | null;
};
export type CitationRow = { recordedLink?: string | null; sources: RecordLink[] };
export type Assertion = RecordLink & {
  content: string;
  products?: string[] | null;
  kind?: string | null;
  confidence?: string | null;
  status?: string | null;
  attestation?: string | null;
  validFrom?: string | null;
  validUntil?: string | null;
  reviewedBy?: string | null;
  reviewedAt?: string | null;
  updatedAt?: string | null;
  priority?: string | null;
  horizon?: string | null;
  speaker?: string | null;
  speakerRole?: string | null;
  extractedBy?: string | null;
  provenanceSource?: string | null;
  provenanceLocator?: string | null;
  provenanceSpeaker?: string | null;
  provenanceSpeakerRole?: string | null;
  provenanceExtractedBy?: string | null;
  provenanceQuoteHash?: string | null;
  contradictsRows?: string[];
  supportsRows?: string[];
  sourcesSection?: { citations: CitationRow[] };
  connectionsSection?: {
    ref: Ref;
    content: string;
    workspace: { fields: { name: string; values: string[] }[] };
  };
  /** Read only by a page's own-record query: whole-KB reads skip it (it costs seconds). */
  workspace?: { capabilities: { readOnlyReason?: string } };
  concepts: RecordLink[];
} & Partial<Record<`frontmatter${string}`, string[]>>;
export type Source = RecordLink & {
  content: string;
  sourcePaths: string[];
  frontmatter: { path?: unknown };
  locatorScheme?: string | null;
  kind?: string | null;
  speakerRole?: string | null;
  ingestedAt?: string | null;
  extractedAssertionIds: string[];
  /** Read only by a page's own-record query: whole-KB reads skip it (it costs seconds). */
  workspace?: { capabilities: { readOnlyReason?: string } };
};
export type Concept = RecordLink & {
  relatedConceptsSection?: { relatedConcepts: RecordLink[] };
  /** Concept-side membership (SPEC-0135 R2): assertions the concept links, and that link it. */
  linkedAssertions: { path: string }[];
  linkingAssertions: { path: string }[];
};
export type Artifact = RecordLink & {
  graphSyncedAt?: string | null;
  status?: string | null;
  supportedBy: RecordLink[];
  additionalAssertionReferences: RecordLink[];
  conceptReferences: RecordLink[];
  sourceReferences: RecordLink[];
  artifactReferences: RecordLink[];
};
export type Conflict = RecordLink & {
  fields: { label: string; value: string }[];
  assertions: RecordLink[];
};
export type Knowledge = {
  assertion: Assertion[];
  source: Source[];
  concept: Concept[];
  artifact: Artifact[];
  conflictRegistry: { groups: { entries: Conflict[] }[] }[];
};
export const name = (r: RecordLink) => r.headline || r.name || r.title;
export const claimText = (a: Assertion) =>
  noteBody(a.content)
    .split(/^##[ \t]+(?:Connections|Sources|Referenced By)[ \t]*$/im)[0]
    .trim();
export function sourceText(s: Source): SourceText {
  const raw = s.frontmatter?.path;
  const paths = Array.isArray(raw)
    ? raw.map((p) => (typeof p === "string" ? p : ""))
    : typeof raw === "string"
      ? [raw]
      : (s.sourcePaths ?? []);
  return { path: s.path, paths, body: noteBody(s.content), scheme: s.locatorScheme || undefined };
}
export function physicalSourceLine(s: Source | undefined, path: string, bodyLine: number) {
  return (
    bodyLine +
    (s && s.path === path
      ? splitLines(s.content).length - splitLines(noteBody(s.content)).length
      : 0)
  );
}
export type Citation = {
  raw: string;
  source?: Source;
  slot?: number;
  origin: boolean;
  chosenBy?: string | null;
  locator?: string;
};
// One resolver per source list: callers run `citations` once per assertion.
const sourceIndexes = new WeakMap<
  Source[],
  { resolve: (raw: string) => string | undefined; byPath: Map<string, Source> }
>();
function sourceIndex(sources: Source[]) {
  let index = sourceIndexes.get(sources);
  if (!index)
    sourceIndexes.set(
      sources,
      (index = {
        resolve: makeResolver(sources.map((s) => ({ key: s.path, kbId: s.kbId, notePath: s.path }))),
        byPath: new Map([...sources].reverse().map((s) => [s.path, s])), // first wins, as `find` did
      }),
    );
  return index;
}
export function citations(a: Assertion, sources: Source[]): Citation[] {
  const { resolve, byPath } = sourceIndex(sources);
  const find = (key: string | undefined) => (key === undefined ? undefined : byPath.get(key));
  const rows = (a.sourcesSection?.citations ?? []).map((c, i) => {
    const raw = c.recordedLink ?? "";
    const key = c.sources.length === 1 ? c.sources[0].path : undefined;
    return { raw, source: find(key), slot: i + 1, origin: false };
  });
  if (!a.provenanceSource)
    return rows.map((r, i) => ({
      ...r,
      origin: i === 0,
      ...(i === 0
        ? { chosenBy: "first Sources link", locator: a.provenanceLocator || undefined }
        : {}),
    }));
  const key = resolve(a.provenanceSource);
  const at = key ? rows.findIndex((r) => r.source?.path === key) : -1;
  const origin: Citation = {
    ...(at >= 0
      ? rows[at]
      : { raw: a.provenanceSource, source: find(key) }),
    origin: true,
    chosenBy: "recorded on the assertion",
    locator: a.provenanceLocator || undefined,
  };
  return [origin, ...rows.filter((_, i) => i !== at)];
}
export function origin(a: Assertion, sources: Source[]) {
  return citations(a, sources).find((c) => c.origin);
}
export const COVERAGE = [
  "Recorded passage",
  "Unsupported locator",
  "Document only",
  "Unresolved source/locator",
  "No source",
] as const;
export type Coverage = (typeof COVERAGE)[number];
export function coverage(c: Citation | undefined, passage: PassageResult | undefined): Coverage {
  if (!c) return "No source";
  if (!passage) return "Unresolved source/locator";
  switch (passage.status) {
    case "resolved":
      return "Recorded passage";
    case "unsupported":
      return "Unsupported locator";
    case "document-only":
      return "Document only";
    default:
      return "Unresolved source/locator";
  }
}
/** A small, stable query-key part for a data object. TanStack hashes keys as JSON, so a key
 * holding the evidence read itself stores a multi-megabyte hash string per query (12 MB per
 * retained assertion page on the largest real KB). Equal objects keep equal keys; new data
 * gets a new key. */
const objectKeys = new WeakMap<object, number>();
let nextObjectKey = 0;
export function objectKey(value: object) {
  let key = objectKeys.get(value);
  if (key === undefined) objectKeys.set(value, (key = ++nextObjectKey));
  return key;
}
// One graph per data object: every page in an experience frame shares the query's data object,
// so they share its graph instead of each retaining a copy (measured on the largest real KB:
// about 17 MB per retained assertion page before this).
const graphs = new WeakMap<Knowledge, ReturnType<typeof buildRelationships>>();
export function relationships(data: Knowledge) {
  let graph = graphs.get(data);
  if (!graph) graphs.set(data, (graph = buildRelationships(data)));
  return graph;
}
/** A record whose authored connections can be read: typed `## Connections` bullets as the
 * workspace lists them, by authored key, and map-shaped frontmatter connections as raw strings. */
export type Declaring = {
  path: string;
  kbId?: string | null;
  frontmatter?: { connections?: unknown } | null;
  connectionsSection?: { workspace: { fields: { name: string; values: string[] }[] } } | null;
} & Partial<Record<`frontmatter${string}`, string[] | null>>;
/** Every authored connection of `assertions` as a declaration, canonical and declared-inverse
 * spellings alike, each target resolved by `resolve`. */
export function declaredConnections(
  assertions: Declaring[],
  resolve: (raw: string) => string | undefined,
): Declaration[] {
  const declarations: Declaration[] = [];
  for (const a of assertions) {
    for (const f of a.connectionsSection?.workspace.fields ?? []) {
      for (const raw of f.values)
        declarations.push({ from: a.path, field: f.name, raw, to: resolve(raw), origin: "body" });
    }
    const connections = a.frontmatter?.connections;
    if (connections && typeof connections === "object" && !Array.isArray(connections))
      for (const [field, values] of Object.entries(connections))
        for (const raw of Array.isArray(values) ? values : [values])
          if (typeof raw === "string")
            declarations.push({ from: a.path, field, raw, to: resolve(raw), origin: "frontmatter" });
    for (const [field, values] of Object.entries(a)) {
      if (field.startsWith("frontmatter") && Array.isArray(values))
        for (const raw of values)
          if (typeof raw === "string")
            declarations.push({
              from: a.path,
              field,
              raw,
              to: resolve(raw),
              origin: "frontmatter",
            });
    }
  }
  return declarations;
}
function buildRelationships(data: Knowledge) {
  const all = [...data.assertion, ...data.source, ...data.concept, ...data.artifact];
  const resolve = makeResolver(all.map((r) => ({ key: r.path, kbId: r.kbId, notePath: r.path })));
  const normalized = canonicalEdges(declaredConnections(data.assertion, resolve));
  const edges: Edge[] = [...normalized.edges];
  const seen = new Set(edges.map((e) => `${e.from}\0${e.to}\0${e.rel}`));
  const add = (from: string, to: string, rel: string) => {
    const key = `${from}\0${to}\0${rel}`;
    if (!seen.has(key)) {
      seen.add(key);
      edges.push({ from, to, rel, declaredBy: [] });
    }
  };
  for (const a of data.assertion) {
    for (const c of citations(a, data.source)) if (c.source) add(a.path, c.source.path, CITES);
    for (const c of a.concepts) add(a.path, c.path, MENTIONS);
  }
  for (const s of data.source)
    for (const id of s.extractedAssertionIds ?? []) {
      const target = resolve(id);
      if (target) add(s.path, target, EXTRACTED);
    }
  for (const c of data.concept)
    for (const r of c.relatedConceptsSection?.relatedConcepts ?? [])
      add(c.path, r.path, RELATED_CONCEPTS);
  for (const a of data.artifact) {
    for (const r of a.supportedBy) add(a.path, r.path, ARTIFACT_SUPPORTED_BY);
    for (const r of [
      ...a.additionalAssertionReferences,
      ...a.conceptReferences,
      ...a.sourceReferences,
      ...a.artifactReferences,
    ])
      add(a.path, r.path, REFERENCES);
  }
  return { ...normalized, edges, all, resolve };
}
export function dateNumber(value?: string | null) {
  if (!value || !/^\d{4}-\d{2}-\d{2}(?:T.*)?$/.test(value)) return NaN;
  const day = value.slice(0, 10),
    n = Date.parse(value);
  return Number.isFinite(n) && new Date(Date.parse(day)).toISOString().slice(0, 10) === day
    ? n
    : NaN;
}
// Superseded targets per edge list, so a list of every assertion checks each in constant time
// instead of scanning every edge per row (127 ms per render of the largest real KB's list).
const superseded = new WeakMap<Edge[], Set<string>>();
function supersededTargets(edges: Edge[]) {
  let targets = superseded.get(edges);
  if (!targets)
    superseded.set(
      edges,
      (targets = new Set(edges.filter((e) => e.rel === "supersedes").map((e) => e.to))),
    );
  return targets;
}
export function badges(a: Assertion, edges: Edge[], today: string) {
  return [
    supersededTargets(edges).has(a.path) ? "Superseded" : "",
    dateNumber(a.validUntil) < dateNumber(today) ? "Expired" : "",
  ].filter(Boolean);
}
export type Observation = {
  record: RecordLink;
  reason: string;
  basis: string;
  related?: RecordLink[];
  risk?: boolean;
};
export function conflictPair(c: Conflict, resolve: (r: string) => string | undefined) {
  const raw =
    c.fields.find(
      (f) => f.label.replace(/\*/g, "").replace(/:$/, "").toLowerCase() === "assertions",
    )?.value ?? "";
  return [...raw.matchAll(/\[\[([^\]]+)\]\]/g)]
    .map((m) => resolve(m[1]))
    .filter((v): v is string => !!v);
}
export function conflictField(c: Pick<Conflict, "fields">, field: string) {
  return c.fields.find(
    (f) => f.label.replace(/\*/g, "").replace(/:$/, "").toLowerCase() === field.toLowerCase(),
  )?.value;
}

export function conflictImpact(c: Pick<Conflict, "fields">) {
  const override = conflictField(c, "Impact override")?.trim().toLowerCase();
  return override === "blocking" || override === "sideline" ? override : conflictField(c, "Impact");
}
/** `resolvesElsewhere` names declared targets that exist outside these Markdown roots, such as
 * native model record IDs, so they are not reported as dangling. */
export function observations(
  data: Knowledge,
  today: string,
  resolvesElsewhere: (raw: string) => boolean = () => false,
): Record<string, Observation[]> {
  const graph = relationships(data),
    edges = graph.edges;
  // Indexed once: scanning every edge per record is quadratic on a large KB (seconds).
  const byPath = new Map(graph.all.map((r) => [r.path, r]));
  const incoming = new Map<string, Edge[]>(),
    outgoing = new Map<string, Edge[]>();
  for (const e of edges) {
    if (!incoming.has(e.to)) incoming.set(e.to, []);
    if (!outgoing.has(e.from)) outgoing.set(e.from, []);
    incoming.get(e.to)!.push(e);
    outgoing.get(e.from)!.push(e);
  }
  const groups: Record<string, Observation[]> = {
    "Contradictions recorded": [],
    "Open questions": [],
    "Superseded, expired, or archived": [],
    "Missing Sources links": [],
    "Dangling declared references": [],
    "Knowledge updated since sync": [],
    "Sync date unknown": [],
  };
  const conflicts = data.conflictRegistry.flatMap((r) => r.groups.flatMap((g) => g.entries));
  const pairs = new Set<string>();
  for (const e of edges.filter((e) => e.rel === "contradicts")) {
    const key = [e.from, e.to].sort().join("\0");
    if (pairs.has(key)) continue;
    pairs.add(key);
    const a = byPath.get(e.from),
      b = byPath.get(e.to);
    if (!a || !b) continue;
    const registry = conflicts.find((c) => {
      const pair = conflictPair(c, graph.resolve);
      return pair.includes(e.from) && pair.includes(e.to);
    });
    const state = registry && conflictField(registry, "State");
    groups["Contradictions recorded"].push({
      record: a,
      related: [b],
      reason: `Contradiction recorded${registry ? ` · Registry State: ${state || "Not recorded"} · Impact: ${conflictField(registry, "Impact") || "Not recorded"}` : " · No registry entry recorded"}`,
      basis: `${name(a)} contradicts ${name(b)}. ${registry ? `${registry.title}: recorded State ${state ?? "Not recorded"}; Impact ${conflictField(registry, "Impact") ?? "Not recorded"}.` : "No registry entry recorded."}`,
      risk: state === "open",
    });
  }
  for (const a of data.assertion) {
    if (
      a.kind === "question" &&
      a.status !== "retracted" &&
      !incoming.get(a.path)?.some((e) => ["resolves", "supersedes"].includes(e.rel))
    )
      groups["Open questions"].push({
        record: a,
        reason: "Open question",
        basis: `Recorded kind question; status ${a.status || "Not recorded"}; no incoming resolves or supersedes in the loaded scope. Valid from ${a.validFrom || "Not recorded"}.`,
      });
    const statuses = badges(a, edges, today);
    if (statuses.length || a.status === "archived")
      groups["Superseded, expired, or archived"].push({
        record: a,
        reason: [
          ...statuses,
          ...(a.status === "archived" ? ["Recorded archived status"] : []),
        ].join(" · "),
        basis: [
          a.validUntil ? `Valid until ${a.validUntil}, compared with today ${today}.` : "",
          ...(incoming.get(a.path) ?? [])
            .filter((e) => e.rel === "supersedes")
            .map((e) => `${e.from} declares supersedes ${a.path}.`),
          `Recorded status: ${a.status || "Not recorded"}.`,
        ]
          .filter(Boolean)
          .join(" "),
      });
    if (!a.sourcesSection?.citations.length)
      groups["Missing Sources links"].push({
        record: a,
        reason: "No Sources link",
        basis: `No citation occurrence in ${a.path} › Sources. ${a.provenanceSource ? `Recorded provenance source: ${a.provenanceSource}.` : "No provenance source recorded."}`,
      });
  }
  for (const d of graph.dangling) {
    const record = byPath.get(d.from);
    if (record && !resolvesElsewhere(d.raw))
      groups["Dangling declared references"].push({
        record,
        reason: "Unrecognized or unresolved declaration",
        basis: `${d.origin === "body" ? "Connections" : "Frontmatter connections"} › ${d.as}: ${d.raw} is unresolved or ambiguous in the loaded scope.`,
        risk: true,
      });
  }
  for (const a of data.assertion)
    for (const c of citations(a, data.source))
      if (!c.source && !/^(view|review):/.test(c.raw))
        groups["Dangling declared references"].push({
          record: a,
          reason: "Unresolved source reference",
          basis: `${c.origin ? "Origin" : `Sources link #${c.slot}`}: ${c.raw} is unresolved or ambiguous in the loaded scope.`,
          risk: true,
        });
  for (const a of data.artifact) {
    const cited = new Set(
      (outgoing.get(a.path) ?? [])
        .filter((e) => [REFERENCES, ARTIFACT_SUPPORTED_BY].includes(e.rel))
        .map((e) => e.to),
    );
    const claims = data.assertion.filter((c) => cited.has(c.path));
    const synced = dateNumber(a.graphSyncedAt),
      unknown = claims.filter((c) => !Number.isFinite(dateNumber(c.updatedAt)));
    const changed = claims.filter((c) => dateNumber(c.updatedAt) > synced);
    if (changed.length)
      groups["Knowledge updated since sync"].push({
        record: a,
        reason: "Knowledge updated since sync",
        related: changed,
        basis: `Last synced ${a.graphSyncedAt}. ${changed.map((c) => `${name(c)} updated ${c.updatedAt}`).join("; ")}.`,
      });
    if (!Number.isFinite(synced) || unknown.length)
      groups["Sync date unknown"].push({
        record: a,
        reason: "Unknown",
        basis: !Number.isFinite(synced)
          ? a.graphSyncedAt ? `Last synced ${a.graphSyncedAt}, which cannot be read as a date.` : "Never synced with the graph."
          : `No comparable update date on ${unknown.map(name).join(", ")}.`,
      });
  }
  return groups;
}
/** `conceptsOf` is the shared membership (`membership()` in `site.ts`): a link in either direction (D1). */
export function filterAssertions(
  rows: Assertion[],
  find: string,
  concept: string,
  conceptsOf: Map<string, string[]>,
) {
  const text = find.toLocaleLowerCase().trim();
  return rows.filter(
    (a) =>
      (!concept || !!conceptsOf.get(a.path)?.includes(concept)) &&
      (!text || `${name(a)} ${a.kbId ?? ""} ${claimText(a)}`.toLocaleLowerCase().includes(text)),
  );
}
