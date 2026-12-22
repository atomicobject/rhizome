// Definition & delivery: its reads and the small pieces its tabs share. Scope model rows come from
// their typed roots, claims and artifacts from theirs; the phase files and the expected-artifacts
// list are read as files, since Rhizome does not index them.
import type { ReactNode } from "react";
import { graphql } from "@rhizome/kit";
import type { SectionStatus } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { readVaultText } from "./lib/passage.ts";
import { MODEL_PARENT, incompleteModelRoots, readModelMembership } from "./lib/lenses.ts";
import { refKey } from "./lib/knowledge.ts";
import { kindOf, rootOf } from "./lib/model.ts";
import type { ProductRow } from "./lib/model.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { inProduct, knowledgeProducts, toScopeCall } from "./lib/decisions.ts";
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
export async function readDeliverableInputs(knowledgeOwners: readonly string[] = []) {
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
  /** The product menu, for the tab's own line of filters. */
  products?: ReactNode;
  /** The reads behind the tab, and what they left out. */
  status?: SectionStatus;
  partial?: string;
};

export const scopeRows = (k: Pick<K, "d" | "product" | "includeUntagged">, kind: string) =>
  (k.d.scope[kind] ?? []).filter((row) =>
    inProduct(row.products, k.product, k.includeUntagged && !("products" in row.v)),
  );
