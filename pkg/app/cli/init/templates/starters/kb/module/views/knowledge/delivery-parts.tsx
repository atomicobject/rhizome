// Definition & delivery: its reads and the small pieces its tabs share. Scope model rows come from
// their typed roots, claims and artifacts from theirs; the phase files and the expected-artifacts
// list are read as files, since Rhizome does not index them.
import type { ReactNode } from "react";
import { NodeLink, StatusMark, graphql } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { readVaultText } from "./lib/passage.ts";
import {
  MODEL_PARENT,
  incompleteModelRoots,
  kindLabel,
  readModelMembership,
} from "./lib/lenses.ts";
import { refKey } from "./lib/knowledge.ts";
import { kindOf, rootOf } from "./lib/model.ts";
import type { ProductRow } from "./lib/model.ts";
import type { ModelRow } from "./lib/lenses.ts";
import {
  inProduct,
  knowledgeProducts,
  modelToken,
  readableId,
  toScopeCall,
} from "./lib/decisions.ts";
import {
  LINKED_KINDS,
  SCOPE_KINDS,
  parseCoverage,
  parseExpected,
  parsePhaseState,
  parsePhases,
  parseScopeSource,
  toScopeRow,
} from "./lib/delivery.ts";
import type { Art, ScopeRow } from "./lib/delivery.ts";
import { ListLink, RecordTitle } from "./site/data.tsx";

/** A strip of standing facts. A fact with no value is left out, and the strip when none remain. */
export function Standing({ facts }: { facts: [string, ReactNode][] }) {
  const shown = facts.filter(([, v]) => v != null && v !== "" && v !== false);
  if (!shown.length) return null;
  return (
    <dl className="ak-standing ak-dl-standing">
      {shown.map(([t, v]) => (
        <div key={t}>
          <dt>{t}</dt>
          <dd>{v}</dd>
        </div>
      ))}
    </dl>
  );
}

const REF = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
const LINKS = `fields { name links { value resolved ${REF} } }`;
const CALL = "scope-question";

type Raw = Parameters<typeof toScopeRow>[1] & ProductRow & { content?: string | null };
async function readScope() {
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
  const types = (schema.__type?.possibleTypes ?? []).filter((t) =>
    [...SCOPE_KINDS, CALL].includes(kindOf(t.name)),
  );
  if (!types.length)
    return {
      scope: {} as Record<string, ScopeRow[]>,
      calls: [],
      incomplete: [],
      unknownProducts: 0,
    };
  const selection = (t: (typeof types)[number]) => {
    const kind = kindOf(t.name);
    // Every authored scalar or list field; the `[]` sub-fields of nested lists are left out.
    const fields = t.fields
      .map((f) => f.name)
      .filter((f) => f === "aoProductTags" || (f.startsWith("v_") && !f.includes("_5b_")));
    return `${kind === CALL ? "content" : ""} ${fields.join(" ")}
      workspace { ${MODEL_PARENT} ${LINKED_KINDS.includes(kind) ? LINKS : ""} }`;
  };
  const data = await graphql<
    Record<string, Raw[]>
  >(`{ ${types.map((t) => `${rootOf(t.name)}(first: 1000) { title aoValue ${REF} ${selection(t)} }`).join("\n")} }`);
  // A kind can have several origins (single, product, account); read every one of them.
  const rows = (kind: string) =>
    types.flatMap((t) => (kindOf(t.name) === kind ? (data[rootOf(t.name)] ?? []) : []));
  const rawCalls = rows(CALL);
  const calls = rawCalls.map(toScopeCall);
  const records = [
    ...SCOPE_KINDS.flatMap(rows),
    ...rawCalls.map((raw, i) => ({ ...raw, v_products: calls[i].products })),
  ];
  const membership = await readModelMembership(records);
  const tags = (r: Raw) => membership.get(refKey(r.ref));
  return {
    scope: Object.fromEntries(
      SCOPE_KINDS.map((kind) => [
        kind,
        rows(kind).map((r) => ({ ...toScopeRow(kind, r), products: tags(r) ?? [] })),
      ]),
    ),
    calls: calls.map((call, i) => ({ ...call, products: tags(rawCalls[i]) ?? [] })),
    incomplete: incompleteModelRoots(data),
    unknownProducts: records.filter((r) => tags(r) === undefined).length,
  };
}

type Claims = {
  assertion: {
    path: string;
    phase?: string | null;
    confidence?: string | null;
    products?: string[] | null;
    horizon?: string | null;
  }[];
};
type Artifacts = {
  artifact: (Omit<Art, "products" | "placeholder" | "claimRefs" | "sourceRefs"> & {
    products?: string[] | null;
    frontmatter?: { placeholder?: unknown } | null;
    additionalAssertionReferencesCount: number;
    sourceReferencesCount: number;
  })[];
};

/** The artifacts that exist and the deliverables each phase expects, read once for this view and
 * Home, so both count deliverables the same way. */
async function readDeliverableInputs(knowledgeOwners: readonly string[] = []) {
  const [data, expected] = await Promise.all([
    graphql<Artifacts>(`
      {
        artifact(first: 1000) {
          path
          name
          headline
          status
          layer
          artifactType
          graphSyncedAt
          products
          frontmatter
          additionalAssertionReferencesCount
          sourceReferencesCount
          ref {
            notePath
            kind
            fragment
            nodeId
            typeName
            structuralFingerprint: structural
          }
        }
      }
    `),
    readVaultText(".kb/config/expected-artifacts.yaml"),
  ]);
  const incomplete = incompleteModelRoots(data);
  return {
    incomplete,
    artifactsComplete: incomplete.length === 0,
    arts: data.artifact.map((a): Art => ({
      ...a,
      products: knowledgeProducts(a.products, a.path, knowledgeOwners),
      placeholder: a.frontmatter?.placeholder === true,
      claimRefs: a.additionalAssertionReferencesCount,
      sourceRefs: a.sourceReferencesCount,
    })),
    /** `null` when the KB has no expected-artifacts.yaml. */
    expected: expected === undefined ? null : parseExpected(expected),
  };
}
type SourceNode = {
  node: {
    path: string;
    name?: string | null;
    title: string;
    recordedDate?: string | null;
    content?: string | null;
  } | null;
};
export type ScopeConfig = { scopeSource?: string; scopeSection?: string };

export async function readDelivery(config: ScopeConfig, knowledgeOwners: readonly string[] = []) {
  const [model, knowledge, source, state, phases, detail, made] = await Promise.all([
    readScope(),
    graphql<Claims>(`
      {
        assertion(first: 5000) {
          path
          phase
          confidence
          products
          horizon
        }
      }
    `),
    config.scopeSource
      ? graphql<SourceNode>(
          `
            query ScopeSource($ref: String!) {
              node(ref: $ref) {
                path
                title
                ... on Source {
                  name
                  recordedDate
                  content
                }
              }
            }
          `,
          { ref: config.scopeSource },
        )
      : undefined,
    readVaultText(".kb/config/phase-state.md"),
    readVaultText(".kb/config/phases.md"),
    readVaultText(".kb/config/phase-detail.md"),
    readDeliverableInputs(knowledgeOwners),
  ]);
  const node = source?.node;
  return {
    ...model,
    claims: knowledge.assertion.map((claim) => ({
      ...claim,
      products: knowledgeProducts(claim.products, claim.path, knowledgeOwners),
    })),
    declaredProducts: [
      ...knowledgeOwners,
      ...knowledge.assertion.flatMap((claim) => claim.products ?? []),
    ],
    ...made,
    incomplete: [...model.incomplete, ...incompleteModelRoots(knowledge), ...made.incomplete],
    source: node?.content
      ? {
          path: node.path,
          name: node.name || node.title,
          date: node.recordedDate ?? undefined,
          bullets: parseScopeSource(node.content, config.scopeSection ?? "Deliverables"),
        }
      : undefined,
    state: state ? parsePhaseState(state) : undefined,
    phases: phases ? parsePhases(phases) : [],
    tracked: parseCoverage(detail ?? ""),
  };
}
export type Data = Awaited<ReturnType<typeof readDelivery>>;

/** What every tab shares: the data, the product filter, and how names resolve to records. */
export type K = {
  site: Site;
  d: Data;
  product: string;
  includeUntagged: boolean;
  /** Model rows by `kind:id`, as scope calls name what they touch. */
  rowOf: Map<string, ModelRow>;
  /** A wikilink target or file stem to the record's path. */
  pathOf: (target: string) => string | undefined;
};

export const scopeRows = (k: Pick<K, "d" | "product" | "includeUntagged">, kind: string) =>
  (k.d.scope[kind] ?? []).filter((row) =>
    inProduct(row.products, k.product, k.includeUntagged && !("products" in row.v)),
  );

type Tone = "neutral" | "progress" | "success" | "warning" | "risk" | "muted";
export const Mark = ({ tone, label }: { tone: Tone; label: string }) => (
  <StatusMark value={label} values={[{ name: label, label, tone }]} />
);
const CONFIDENCE = [
  { name: "validated", label: "validated", tone: "success" },
  { name: "hypothesis", label: "hypothesis", tone: "progress" },
  { name: "guess", label: "guess", tone: "warning" },
];
export const Confidence = ({ value }: { value: string }) => (
  <StatusMark value={value} values={CONFIDENCE} />
);

export const day = (date?: string | null) => {
  const d = date && new Date(`${date.slice(0, 10)}T00:00:00`);
  if (!d || Number.isNaN(d.getTime())) return date ?? "";
  return d.toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    ...(d.getFullYear() === new Date().getFullYear() ? {} : { year: "numeric" }),
  });
};

/** A claim or source named by slug, as a link to its record. */
export function ClaimLink({
  k,
  slug,
  className = "ak-prose-link",
  children,
}: {
  k: K;
  slug: string;
  className?: string;
  children?: ReactNode;
}) {
  const path = k.pathOf(slug);
  return path ? (
    <RecordTitle site={k.site} path={path} className={className}>
      {children}
    </RecordTitle>
  ) : (
    <span className="ak-mrow-id">{slug}</span>
  );
}

/** Model rows by `kind:id`, the way questions, scope calls and constraints name them. */
export const modelRows = (rows?: ModelRow[]) =>
  new Map((rows ?? []).map((r) => [`${r.kind}:${r.id ?? r.title}`, r]));
/** What a model row is called: its own words, or its identifier made readable. */
export const rowName = (row: ModelRow) => row.headline ?? readableId(row.kind, row.title);
const cut = (text: string, max: number) =>
  text.length > max ? `${text.slice(0, max - 2).trimEnd()}…` : text;

/** What a `kind:id` token names: a row's own words, "amount on Budget lines" for a field, or the
 * identifier made readable when the model has no such row. */
export function modelName(rowOf: Map<string, ModelRow>, name: string) {
  const token = modelToken(name);
  const row = rowOf.get(token.key);
  // A field names its collection briefly: the collection's title, or its identifier when the title is only that.
  const collection = row && !row.headline ? row.title : token.id.split(".")[0].replace(/_/g, " ");
  return {
    row,
    label: token.field
      ? `${token.field.replace(/_/g, " ")} on ${collection}`
      : row
        ? rowName(row)
        : readableId(token.kind, token.id),
    kind: token.field ? "field" : kindLabel(row?.kind ?? token.kind).toLowerCase(),
  };
}

/** A model row named as `kind:id`, linked by its title when the model has it. */
export function ModelRef({
  rowOf,
  name,
  max = 60,
}: {
  rowOf: Map<string, ModelRow>;
  name: string;
  max?: number;
}) {
  const { label, kind, row } = modelName(rowOf, name);
  return (
    <span title={label.length > max ? label : name}>
      {row ? (
        <NodeLink node={row.ref as ViewNodeRef}>{cut(label, max)}</NodeLink>
      ) : (
        <span>{cut(label, max)}</span>
      )}{" "}
      <span className="ak-d-muted">{kind}</span>
    </span>
  );
}

/** A scope call, opened where it is decided: the Decisions area's Scope calls tab. */
export const CallLink = ({ id, children }: { id: string; children: ReactNode }) => (
  <ListLink view="kb.decisions" params={{ tab: "scope", item: id }} className="ak-prose-link">
    {children}
  </ListLink>
);
