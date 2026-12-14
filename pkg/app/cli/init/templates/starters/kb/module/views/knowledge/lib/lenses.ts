// System model lenses: every product model record, read once per kind, grouped into the
// perspectives the System view shows as tabs. Kinds the lens list does not name land in Other,
// so a vault that adds its own kind (an `agent`, say) still shows it.
import { useQuery } from "@tanstack/react-query";
import { graphql, readNodes, typedRootCoverage } from "@rhizome/kit";
import { refKey } from "./knowledge.ts";
import type { Ref } from "./knowledge.ts";
import type { ProductRow } from "./model.ts";
import { isOpenFollowUpStatus, kindOf, modelParent, modelProducts, rootOf } from "./model.ts";

export type Lens = { id: string; label: string; kinds: string[] };

export const LENSES: Lens[] = [
  {
    id: "automation",
    label: "Agents & automation",
    kinds: ["agent", "service", "worker-job", "event", "timer", "sequence", "check", "rule"],
  },
  {
    id: "records",
    label: "Records & lifecycles",
    kinds: ["collection", "status-set", "status-group", "status", "transition", "enum", "token"],
  },
  {
    id: "integrations",
    label: "Integrations",
    kinds: [
      "boundary",
      "node",
      "connection",
      "environment",
      "endpoint",
      "app",
      "resource",
      "core-system",
      "auth-scheme",
      "jurisdiction",
    ],
  },
  {
    id: "people",
    label: "People & screens",
    kinds: [
      "user",
      "non-user",
      "persona",
      "role",
      "action",
      "masked-field",
      "screen",
      "non-screen",
      "flow",
      "journey",
      "journey-map",
      "component",
      "pattern",
      "notification",
      "notification-class",
      "notification-group",
      "notification-channel",
    ],
  },
  {
    id: "scope",
    label: "Scope & intent",
    kinds: [
      "goal",
      "driver",
      "bet",
      "opportunity",
      "problem",
      "promise",
      "outcome",
      "segment",
      "pmf-assessment",
      "capability",
      "feature",
      "requirement",
      "constraint",
      "quality",
      "indicator",
      "release",
      "effort",
      "decision",
      "concern",
      "scope-question",
      "question",
      "falsifier",
      "principle",
      "spec",
      "conformance",
      "flag",
      "scenario",
      "stakeholder",
      "org",
      "product",
      "term",
    ],
  },
  { id: "follow-ups", label: "Follow-ups", kinds: ["follow-up"] },
];
export const OTHER: Lens = { id: "other", label: "Other", kinds: [] };

/** The concrete model types the schema declares; none before model bindings are published. */
export async function readModelTypes(): Promise<string[]> {
  const schema = await graphql<{ __type: { possibleTypes: { name: string }[] } | null }>(`
    {
      __type(name: "AOKBModelRecord") {
        possibleTypes {
          name
        }
      }
    }
  `);
  return schema.__type?.possibleTypes.map((t) => t.name) ?? [];
}
/** Each named kind's records, every origin merged, through one typed root per concrete
 * type. A kind this KB does not declare is absent from the result, so callers never name a root
 * the schema lacks and can hide what they cannot fill. */
export async function readKinds<T>(
  kinds: string[],
  selection: string,
  first = 1000,
  types?: string[],
) {
  const read = (types ?? (await readModelTypes())).filter((t) => kinds.includes(kindOf(t)));
  const rows: Partial<Record<string, T[]>> = Object.fromEntries(read.map((t) => [kindOf(t), []]));
  if (!read.length) return { rows, incomplete: [] };
  const data = await graphql<
    Record<string, T[]>
  >(`{ ${read.map((t) => `${rootOf(t)}(first: ${first}) { ${selection} }`).join("\n")} }`);
  for (const type of read) rows[kindOf(type)]?.push(...(data[rootOf(type)] ?? []));
  return { rows, incomplete: incompleteModelRoots(data) };
}
export const kindLabel = (kind: string) =>
  kind === "follow-up"
    ? "Follow-up"
    : kind.charAt(0).toUpperCase() + kind.slice(1).replace(/-/g, " ");
export const lensOf = (kind: string) => LENSES.find((l) => l.kinds.includes(kind)) ?? OTHER;
/** Order kinds as the lens lists them, unknown kinds last by name. */
export const kindOrder = (lens: Lens, a: string, b: string) => {
  const i = lens.kinds.indexOf(a),
    j = lens.kinds.indexOf(b);
  return (i < 0 ? 999 : i) - (j < 0 ? 999 : j) || a.localeCompare(b);
};

export type ModelRow = {
  kind: string;
  title: string;
  id?: string | null;
  ref: Ref;
  /** What to call the record when its title is only an identifier: its own sentence (a rule's
   * statement, a move's two ends), else the identifier in words. */
  headline?: string;
  summary?: string;
  /** Short labelled values worth seeing in a list: owner, when, due, triage, method... */
  facts: Fact[];
  /** A follow-up's or claim's words, with who said them and when. */
  quote?: { text: string; by?: string; on?: string };
  horizon?: string | null;
  status?: string | null;
  products: string[];
  productUnknown?: boolean;
  /** Claims in supported_by, or null for a kind that has no supported_by field. */
  claims: number | null;
  /** The kind's records are written inside another record (an event inside its collection). */
  nested: boolean;
};

export type Fact = { label: string; value: string; tone?: "risk" };

// Fields read when a kind has them. A record whose whole content is one sentence is called by it
// (`headlineOf`); what a record does or is for (its purpose, trigger, description) is its summary,
// shown beneath its name.
const HEADLINE = ["text", "statement", "q"];
const SUMMARY = [
  "v_purpose",
  "v_statement",
  "v_description",
  "v_summary",
  "v_what",
  "v_trigger",
  "v_label",
  "v_note",
];
const ENDS = ["v_from", "v_to"];
/** A title that is only an identifier: no spaces. */
export const isId = (title: string) => !/\s/.test(title.trim());
/** `run-research-cycle` → `Run research cycle`, `ended` → `Ended`. Left alone: a dotted name
 * such as an event's (`document.received`), which is how the model writes it everywhere. */
export const inWords = (id: string) =>
  /^[A-Za-z0-9]+([-_]+[A-Za-z0-9]+)*$/.test(id)
    ? id.replace(/[-_]+/g, " ").replace(/^./, (c) => c.toUpperCase())
    : id;
/** What an identifier-titled record is called: a move reads "draft → scheduled", a record that
 * is one sentence reads as it (a follow-up's text, a requirement's statement), and any other
 * identifier reads in words. `get` reads an authored field by name. Undefined when the title
 * already reads as words. */
export function headlineOf(title: string, get: (field: string) => string | undefined) {
  if (!isId(title)) return undefined;
  const from = get("from"),
    to = get("to");
  if (from && to) return `${from.replace(/_/g, " ")} → ${to.replace(/_/g, " ")}`;
  for (const field of HEADLINE) if (get(field)) return get(field);
  return inWords(title) === title ? undefined : inWords(title);
}
const FACTS: [string, string][] = [
  ["v_owner", "owner"],
  ["v_when", "when"],
  ["v_due", "due"],
  ["v_triage", "triage"],
  ["v_priority", "priority"],
  ["v_kind", "kind"],
  ["v_method", ""],
  ["v_path", ""],
  ["v_route", ""],
  ["v_stage", "stage"],
  ["v_actor", "by"],
  ["v_area", "area"],
];
const QUOTE = ["v_quote", "v_said_5f_by", "v_said_5f_on", "v_source"];
const EXTRA = ["v_horizon", "v_status", "v_products", "aoProductTags", "v_supported_5f_by", "aoKey"];
const str = (v: unknown) => (typeof v === "string" && v.trim() ? v.trim() : undefined);
export const today = () => new Date().toISOString().slice(0, 10);

/** How people's names are spelled, by slug (`alex-mcrae` → `Alex McRae`): each Person note's title,
 * and otherwise the names the model itself records as speakers. */
export type People = Map<string, string>;
const slug = (name: string) =>
  name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");
export async function readPeople(types?: string[]): Promise<People> {
  const [said, notes, claims] = await Promise.all([
    readKinds<{ v_said_5f_by?: string | null }>(["follow-up"], "v_said_5f_by", 1000, types)
      .then(({ rows }) => ({ rows: rows["follow-up"] ?? [] }))
      .catch(() => ({ rows: [] })),
    graphql<{ person: { title: string }[] }>(`
      {
        person(first: 1000) {
          title
        }
      }
    `).catch(() => ({ person: [] })),
    graphql<{ assertion: { provenanceSpeaker?: string | null; speaker?: string | null }[] }>(`
      {
        assertion(first: 5000) {
          provenanceSpeaker
          speaker
        }
      }
    `).catch(() => ({ assertion: [] })),
  ]);
  const people: People = new Map();
  // Speakers recorded on claims spell names as said ("Sam O'Neill"); Person notes win last.
  const claimSpeakers = claims.assertion.flatMap((a) => [a.provenanceSpeaker, a.speaker]);
  for (const name of [
    ...claimSpeakers,
    ...said.rows.map((r) => r.v_said_5f_by),
    ...notes.person.map((p) => p.title),
  ])
    if (name?.trim() && !/[(),;]/.test(name)) people.set(slug(name), name.trim());
  return people;
}
export function usePeople() {
  return useQuery({
    queryKey: ["kb", "people-names"],
    queryFn: () => readPeople(),
    staleTime: 60_000,
  }).data;
}
/** A person slug as a name: the spelling on record, else each word capitalised
 * (`sam-o-neill` → `Sam O Neill`; no punctuation is guessed). */
export const person = (owner: string, people?: People) =>
  people?.get(slug(owner)) ??
  (/^[a-z]+(-[a-z]+)*$/.test(owner)
    ? owner
        .split("-")
        .map((w) => w[0].toUpperCase() + w.slice(1))
        .join(" ")
    : owner);
/** Kinds whose `owner` is a person; elsewhere it names a part of the system (a collection's service). */
export const ownedByPerson = (kind: string) => kind === "follow-up";
const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
// Keep model reads bounded and disclose any kinds with missing records.
const PER_KIND = 1000;
const NESTED = ["event"];

export const MODEL_PARENT = "parentRef { notePath fragment typeName }";

type Raw = Record<string, unknown> & ProductRow & { title: string; aoValue?: string | null; ref: Ref };

/** Partial or narrowly scoped reads may contain a child without its container. Read only
 * the missing parent refs. A missing or failed lookup leaves that child's membership unknown. */
export async function readModelMembership(rows: ProductRow[]) {
  const loaded = new Set(rows.map((row) => refKey(row.ref)));
  const all = [...rows];
  let layer = rows;
  while (layer.length) {
    const refs = [...new Set(layer.map(modelParent).filter((ref): ref is string => !!ref && !loaded.has(ref)))];
    if (!refs.length) break;
    refs.forEach((ref) => loaded.add(ref));
    const result = await readNodes<ProductRow>(
      refs,
      `ref { notePath fragment typeName } workspace { ${MODEL_PARENT} fields { name values } }`,
    ).catch(() => undefined);
    layer = result?.nodes ?? [];
    all.push(...layer);
  }
  return modelProducts(all);
}

export function incompleteModelRoots(data: Record<string, unknown[]>) {
  const coverage = typedRootCoverage(data);
  return Object.entries(data).flatMap(([root, rows]) => {
    const status = coverage?.[root]?.status ?? "unknown";
    return status === "complete" ? [] : [{ root, status, returned: rows.length }];
  });
}

/** `kinds`: every kind the KB declares, with or without records, so a page can hide what the KB
 * cannot hold. */
async function readModel(mode: "full" | "products") {
  const schema = await graphql<{
    __type: { possibleTypes: { name: string; fields: { name: string }[] }[] } | null;
  }>(`
    {
      __type(name: "AOKBModelRecord") {
        possibleTypes {
          name
          fields {
            name
          }
        }
      }
    }
  `);
  const types = schema.__type?.possibleTypes ?? [];
  if (!types.length)
    return { ready: !!schema.__type, rows: [], kinds: new Set<string>(), incomplete: [] };
  const fieldsOf = new Map(types.map((t) => [t.name, new Set(t.fields.map((f) => f.name))]));
  if (mode === "products") {
    const data = await graphql<Record<string, ProductRow[]>>(`{ ${types.map((t) => {
      const tags = ["aoProductTags", "v_products"].filter(f => fieldsOf.get(t.name)!.has(f));
      return `${rootOf(t.name)}(first: ${PER_KIND}) {
        ref { notePath fragment typeName } ${tags.join(" ")} workspace { ${MODEL_PARENT} }
      }`;
    }).join("\n")} }`);
    const records = Object.values(data).flat();
    const membership = await readModelMembership(records);
    const choices = new Set(records.flatMap((r) => membership.get(refKey(r.ref)) ?? []));
    return {
      ready: true, rows: [], kinds: new Set<string>(), incomplete: incompleteModelRoots(data),
      productChoices: [...choices],
    };
  }
  const selection = (name: string) => {
    const has = fieldsOf.get(name)!;
    return [
      ...new Set([
        ...HEADLINE.map((f) => `v_${f}`),
        ...ENDS,
        ...SUMMARY,
        ...FACTS.map(([f]) => f),
        ...QUOTE,
        ...EXTRA,
      ]),
    ]
      .filter((f) => has.has(f))
      .join(" ");
  };
  const [people, data, firsts] = await Promise.all([
    readPeople(types.map((t) => t.name)),
    graphql<Record<string, Raw[]>>(`{ ${types
      .map(
        (t) =>
          `${rootOf(t.name)}(first: ${PER_KIND}) { title aoValue ${REF} ${selection(t.name)} workspace { ${MODEL_PARENT} } }`,
      )
      .join("\n")} }`),
    // One record per kind says where the kind is written: `/collections/23/events/16` is inside
    // another record, `/nodes/2` is not. A failed read falls back to the kinds known to nest.
    graphql<
      Record<string, { workspace?: { source?: { address?: string } | null } | null }[]>
    >(`{ ${types.map((t, i) => `t${i}: ${rootOf(t.name)}(first: 1) { workspace { source } }`).join("\n")} }`).catch(
      () => undefined,
    ),
  ]);
  const nested = new Set(
    types.flatMap((t, i) => {
      const address = firsts?.[`t${i}`]?.[0]?.workspace?.source?.address;
      return (
        address ? address.split("/").filter(Boolean).length > 2 : NESTED.includes(kindOf(t.name))
      )
        ? [t.name]
        : [];
    }),
  );
  const membership = await readModelMembership(Object.values(data).flat());
  const rows = types.flatMap((t) =>
    (data[rootOf(t.name)] ?? []).map((r): ModelRow => {
      const headline = headlineOf(r.title, (f) => str(r[`v_${f}`]));
      const summaryField = SUMMARY.find((f) => str(r[f]) && str(r[f]) !== headline);
      const facts = FACTS.flatMap(([f, label]): Fact[] => {
        const value = str(r[f]);
        if (!value) return [];
        const overdue =
          f === "v_due" && value < today() && isOpenFollowUpStatus(r.v_status);
        const shown =
          f === "v_owner" && ownedByPerson(kindOf(t.name))
            ? person(value, people)
            : f === "v_when"
              ? value.replace(/-/g, " ")
              : value;
        return [{ label, value: shown, ...(overdue ? { tone: "risk" as const } : {}) }];
      });
      const quote = str(r.v_quote);
      const claims = r.v_supported_5f_by;
      const products = membership.get(refKey(r.ref));
      return {
        kind: kindOf(t.name),
        title: r.title,
        id: str(r.aoKey) ?? r.aoValue,
        ref: r.ref,
        headline,
        summary: summaryField ? str(r[summaryField]) : undefined,
        facts,
        quote: quote
          ? { text: quote, by: str(r.v_said_5f_by), on: str(r.v_said_5f_on) }
          : undefined,
        horizon: typeof r.v_horizon === "string" ? r.v_horizon : null,
        status: typeof r.v_status === "string" ? r.v_status : null,
        products: products ?? [],
        productUnknown: products === undefined,
        claims: fieldsOf.get(t.name)!.has("v_supported_5f_by")
          ? Array.isArray(claims)
            ? claims.length
            : 0
          : null,
        nested: nested.has(t.name),
      };
    }),
  );
  return {
    ready: true,
    rows,
    kinds: new Set(types.map((t) => kindOf(t.name))),
    incomplete: incompleteModelRoots(data),
  };
}

const NO_MODEL: Awaited<ReturnType<typeof readModel>> = {
  ready: false,
  rows: [],
  kinds: new Set<string>(),
  incomplete: [],
};
/** Every product model record with the fields the System view and Home show. `declared` is
 * whether the KB declares a model record the caller shows: `false` answers empty without a read,
 * and `null` (not known yet) waits. */
export function useModel(declared: boolean | null = true, mode: "full" | "products" = "full") {
  return useQuery({
    queryKey: ["kb", "system-model", declared, mode],
    queryFn: () => (declared ? readModel(mode) : NO_MODEL),
    enabled: declared !== null,
  });
}
/** `useModel`'s `declared` from the cached schema probe (`useModelBindings`): whether any model
 * type passes `shown`. A failed probe proves nothing, so the model is read as before. */
export const modelDeclared = (
  probe: { data?: { types: string[] }; error: unknown },
  shown: (kind: string) => boolean = () => true,
) => (probe.error ? true : probe.data ? probe.data.types.some((t) => shown(kindOf(t))) : null);

export const HORIZONS = ["now", "near", "later"];
/** A record that could cite claims and cites none. Follow-ups are tasks, not claims, and a record
 * written inside another (an event inside its collection) rests on its parent's claims. */
export const unsupported = (r: ModelRow) => r.claims === 0 && r.kind !== "follow-up" && !r.nested;
