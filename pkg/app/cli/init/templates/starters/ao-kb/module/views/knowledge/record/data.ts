/** Reads for the product-model record pages. Every value comes from the typed ontology:
 * typed roots (`aOKBModel_<kind>_<origin>`, discovered from the schema), each record's typed
 * field values and resolved
 * reference links (`workspace.fields`), and native edges (`neighborhood`). The indexed
 * source value is read only for structure the ontology does not type (screen regions and
 * actions, status-set moves, open-question gates).
 *
 * Keyed YAML model records (`#record:v1:...`) open directly through `node(ref:)` with a concrete-type
 * inline fragment and canonical-ref verification; positional (`#record-pos:v1:...`) and other
 * non-keyed refs stay on their typed root filtered by ref. */
import { graphql, typedRootCoverage } from "@rhizome/kit";
import { refKey } from "../lib/knowledge.ts";
import { SETTLING_FIELDS, openQuestion, settledBy, settlement, slugOf } from "../lib/decisions.ts";
import { MODEL_PARENT, incompleteModelRoots, readKinds, readModelMembership, readModelTypes } from "../lib/lenses.ts";
import { extractOwnRecord, isMissingRecordError, kindOf, ownRecordQuery, rootOf } from "../lib/model.ts";
import type { Declaring, Ref } from "../lib/knowledge.ts";
import type { ProductRow, SourceValue } from "../lib/model.ts";

export const REF =
  "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
const ENDPOINT = "notePath kind fragment nodeId typeName structuralFingerprint: structural";

export type Link = {
  value: string;
  resolved?: boolean;
  title?: string | null;
  ref?: { notePath: string; fragment?: string | null; typeName?: string } | null;
};
export type Fields = Record<string, { values: string[]; links: Link[] }>;
/** A model record: its identity and every typed field by GraphQL name. */
export type Rec = {
  key: string;
  ref: Ref;
  title: string;
  aoValue?: string | null;
  typeName: string;
  /** The AO kind, the same for every origin of the type. */
  kind: string;
  fields: Fields;
};
type RawFields = { name: string; values?: string[]; links?: Link[] }[];
const toFields = (raw: RawFields | undefined): Fields =>
  Object.fromEntries(
    (raw ?? []).map((f) => [f.name, { values: f.values ?? [], links: f.links ?? [] }]),
  );

/** The GraphQL name of an authored field path: `v_` plus the path with every character
 * outside [A-Za-z0-9] escaped as `_<hex>_` (`human_gate` → `v_human_5f_gate`). */
export const fieldName = (path: string) =>
  "v_" + path.replace(/[^A-Za-z0-9]/g, (c) => `_${c.charCodeAt(0).toString(16)}_`);
/** The authored path of a GraphQL field name; the inverse of `fieldName`. */
export const fieldPath = (name: string) =>
  name
    .replace(/^v_/, "")
    .replace(/_([0-9a-f]{2})_/g, (_, hex) => String.fromCharCode(parseInt(hex, 16)));

export const vals = (r: Rec | undefined, path: string) => r?.fields[fieldName(path)]?.values ?? [];
export const val = (r: Rec | undefined, path: string) => vals(r, path)[0];
export const linksOf = (r: Rec | undefined, path: string) =>
  r?.fields[fieldName(path)]?.links ?? [];
/** The claims a record cites as evidence, in authored order: AO's evidence fields (`supported_by`,
 * and `rests_on` on scenarios), plus any other field whose links resolve to a claim. */
export const evidenceLinks = (r: Rec | undefined) =>
  Object.entries(r?.fields ?? {}).flatMap(([name, f]) =>
    ["supported_by", "rests_on"].includes(fieldPath(name)) ||
    f.links.some((l) => l.ref?.typeName === "Assertion")
      ? f.links
      : [],
  );

export type Edge = { relation: string; target: Ref };
export type Own = Rec & {
  products?: string[];
  updatedAt?: string | null;
  source?: { value?: SourceValue; address?: string } | null;
  readOnlyReason?: string | null;
  out: { truncated: boolean; edges: Edge[] };
  in: { truncated: boolean; edges: Edge[] };
};
type RawRec = {
  ref: Ref;
  title: string;
  aoValue?: string | null;
  workspace?: { fields?: RawFields } | null;
};

const OWN_SELECTION = `${REF} title aoValue updatedAt
      workspace { source capabilities { readOnlyReason } ${MODEL_PARENT} fields { name values links { value resolved title ${REF} } } }
      out: neighborhood(direction: OUTBOUND, first: 200) { truncated edges { relation target { ${ENDPOINT} } } }
      in: neighborhood(direction: INBOUND, first: 200) { truncated edges { relation target { ${ENDPOINT} } } }`;

/** The record on this page: direct `node(ref:)` for keyed records, typed root for positional or non-keyed refs. */
export async function readOwn(typeName: string, key: string): Promise<Own | null> {
  if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(typeName) || !key) return null;
  type Raw = RawRec & {
    __typename?: string | null;
    updatedAt?: string | null;
    workspace?: {
      source?: { value?: SourceValue; address?: string } | null;
      capabilities?: { readOnlyReason?: string | null };
      parentRef?: NonNullable<ProductRow["workspace"]>["parentRef"];
      fields?: RawFields;
    } | null;
    out: { truncated: boolean; edges: { relation: string; target: Ref }[] };
    in: { truncated: boolean; edges: { relation: string; target: Ref }[] };
  };
  const { mode, query } = ownRecordQuery(typeName, key, OWN_SELECTION);
  let data: { r?: Raw | Raw[] | null };
  try {
    data = await graphql<{ r?: Raw | Raw[] | null }>(query, { ref: key });
  } catch (error) {
    if (isMissingRecordError(error)) return null;
    throw error;
  }
  const r = extractOwnRecord(mode, data, typeName, key);
  if (!r) return null;
  const canonicalKey = refKey(r.ref);
  const products = (await readModelMembership([r])).get(canonicalKey);
  return {
    products,
    key: canonicalKey,
    ref: r.ref,
    title: r.title,
    aoValue: r.aoValue,
    typeName,
    kind: kindOf(typeName),
    fields: toFields(r.workspace?.fields),
    updatedAt: r.updatedAt,
    source: r.workspace?.source,
    readOnlyReason: r.workspace?.capabilities?.readOnlyReason,
    out: r.out,
    in: r.in,
  };
}

export type Named = { from: Rec; field: string };
export type ModelIndex = {
  byKey: Map<string, Rec>;
  /** Records by AO kind, every origin together. */
  byKind: Map<string, Rec[]>;
  /** Records whose resolved reference links name a key, with the naming field. */
  reverse: Map<string, Named[]>;
  /** Per target kind, each authored reference value resolved to the record it names. */
  aliases: Map<string, Map<string, string>>;
  /** Typed roots that did not return every record. */
  partial: string[];
};

/** Every model record with its typed values and resolved links, in one read. Shared by
 * every record page in the frame; about 1 MB for this vault's ~540 records. */
export async function readIndex(): Promise<ModelIndex> {
  const types = await readModelTypes();
  const data = types.length
    ? await graphql<Record<string, RawRec[]>>(`{ ${types
        .map(
          (t) =>
            `${t}: ${rootOf(t)}(first: 5000) { ${REF} title aoValue workspace { fields { name values links { value ref { notePath fragment } } } } }`,
        )
        .join("\n")} }`)
    : {};
  const coverage = typedRootCoverage(data);
  const index: ModelIndex = {
    byKey: new Map(),
    byKind: new Map(),
    reverse: new Map(),
    aliases: new Map(),
    partial: types.filter((t) => coverage?.[t] && coverage[t].status !== "complete"),
  };
  for (const typeName of types) {
    const recs = (data[typeName] ?? []).map((r): Rec => ({
      key: refKey(r.ref),
      ref: r.ref,
      title: r.title,
      aoValue: r.aoValue,
      typeName,
      kind: kindOf(typeName),
      fields: toFields(r.workspace?.fields),
    }));
    const kind = kindOf(typeName);
    index.byKind.set(kind, [...(index.byKind.get(kind) ?? []), ...recs]);
    for (const r of recs) index.byKey.set(r.key, r);
  }
  for (const from of index.byKey.values())
    for (const [field, f] of Object.entries(from.fields))
      for (const link of f.links) {
        if (!link.ref) continue;
        const to = refKey(link.ref);
        const named = index.reverse.get(to) ?? [];
        if (!named.some((n) => n.from === from && n.field === field)) named.push({ from, field });
        index.reverse.set(to, named);
        const kind = index.byKey.get(to)?.kind;
        if (!kind) continue;
        const aliases = index.aliases.get(kind) ?? new Map<string, string>();
        aliases.set(link.value.replace(/^[a-z-]+:/, ""), to);
        index.aliases.set(kind, aliases);
      }
  return index;
}

/** The record of `kind` an authored key names: by AO ID, by a value some reference
 * resolved to it, or by title. */
export function findByKey(index: ModelIndex, kind: string, key: string): Rec | undefined {
  const recs = index.byKind.get(kind) ?? [];
  const aliased = index.aliases.get(kind)?.get(key);
  return (
    recs.find((r) => r.aoValue === key) ??
    (aliased ? index.byKey.get(aliased) : undefined) ??
    recs.find((r) => r.title === key)
  );
}
/** Model records a link list resolves to, in authored order. */
export const targets = (index: ModelIndex, r: Rec | undefined, path: string) =>
  linksOf(r, path).flatMap((l) => {
    const rec = l.ref ? index.byKey.get(refKey(l.ref)) : undefined;
    return rec ? [rec] : [];
  });
/** Records that name `key` in a field, optionally only that field and kind. */
export const namedBy = (index: ModelIndex, key: string, path?: string, kind?: string) =>
  (index.reverse.get(key) ?? [])
    .filter((n) => (!path || n.field === fieldName(path)) && (!kind || n.from.kind === kind))
    .map((n) => n.from);

/** The indexed source value of records whose structure the ontology does not type. A KB
 * without question or status-set kinds has none. */
export type Asks = {
  questions: { key: string; claimId?: string; gates: string[] }[];
  moves: Map<string, SourceValue>;
  incomplete: string[];
};
export async function readAsks(): Promise<Asks> {
  type Raw = {
    ref: { notePath: string; fragment?: string | null };
    workspace?: { source?: { value?: SourceValue } | null } | null;
  };
  const { rows: kinds, incomplete } = await readKinds<Raw>(
    ["question", "status-set"],
    "ref { notePath fragment } workspace { source }",
    5000,
  );
  const data = { questions: kinds.question ?? [], sets: kinds["status-set"] ?? [] };
  const entry = (r: Raw, key: string) =>
    r.workspace?.source?.value?.entries?.find((e) => e.key === key)?.value;
  return {
    incomplete: incomplete.map((root) => root.root),
    questions: data.questions.map((q) => ({
      key: refKey(q.ref),
      claimId: entry(q, "q")?.scalar ?? undefined,
      gates: (entry(q, "gates")?.items ?? []).flatMap((i) => (i.scalar ? [i.scalar] : [])),
    })),
    moves: new Map(
      data.sets.flatMap((s) => {
        const moves = entry(s, "moves");
        return moves ? [[refKey(s.ref), moves] as const] : [];
      }),
    ),
  };
}

export type Claim = {
  ref: Ref;
  path: string;
  title: string;
  headline?: string | null;
  confidence?: string | null;
  kind?: string | null;
  status?: string | null;
  aoId?: string | null;
};
/** Claims by note path (resolved evidence links) and by claim ID (question and gate IDs). AO
 * names a claim by its file stem or its frontmatter `id`, never by `title`, which reads the
 * headline when one is set. */
export async function readClaims(paths: string[], ids: string[]) {
  const wanted = new Set(ids);
  // A question can be settled by a claim that names it, so read declarations from all claims.
  const settling = ids.length
    ? await graphql<{ assertion: (Declaring & Pick<Claim, "kind" | "status">)[] }>(`{
        assertion(first: 5000) { path kind status ${SETTLING_FIELDS} }
      }`)
    : undefined;
  const incomplete = settling ? incompleteModelRoots(settling) : [];
  const named = settling?.assertion.filter(
    (c) => wanted.has(slugOf(c.path)) || (c.aoId != null && wanted.has(c.aoId)),
  ) ?? [];
  const closed = new Set<string>();
  if (settling && !incomplete.length) {
    const settled = settledBy(settling.assertion);
    for (const c of named) {
      if (c.kind === "question" && !openQuestion({
        kind: c.kind,
        status: c.status ?? undefined,
        ...settlement(settled, c.path),
      })) {
        closed.add(slugOf(c.path));
        if (c.aoId) closed.add(c.aoId);
      }
    }
  }
  const data = await graphql<{ byPath: Claim[] }>(
    `
      query Claims($paths: [String!]!) {
        byPath: assertion(first: 5000, filters: [{ field: "path", op: in, values: $paths }]) {
          ref {
            notePath
            kind
            fragment
            nodeId
            typeName
            structuralFingerprint: structural
          }
          path
          title
          headline
          confidence
          kind
          status
          aoId
        }
      }
    `,
    { paths: [...new Set([...paths, ...named.map((c) => c.path)])] },
  );
  const byPath = new Map<string, Claim>();
  for (const c of data.byPath) byPath.set(c.path, c);
  const byId = new Map<string, Claim>();
  for (const c of byPath.values()) {
    byId.set(slugOf(c.path), c);
    if (c.aoId) byId.set(c.aoId, c);
  }
  return { byPath, byTitle: byId, closed, incomplete };
}
