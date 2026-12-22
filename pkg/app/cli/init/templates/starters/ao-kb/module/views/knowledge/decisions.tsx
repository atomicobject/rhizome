// Decisions: what is waiting on a call, on whom, and what it holds up. Tensions and conflicts,
// open questions for meeting prep, scope calls, and the decision log beside the decision claims
// not yet in it. The view writes nothing: every action is a request for an agent, naming the exact
// records, sent to chat or copied.
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Ledger,
  graphql,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { readVaultText } from "./lib/passage.ts";
import { incompleteModelRoots, readKinds, useModel } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import type { Declaring } from "./lib/knowledge.ts";
import {
  SETTLING_FIELDS,
  claimBody,
  conflictOrder,
  indexClaims,
  inProduct,
  knowledgeProducts,
  loggedClaimPaths,
  openQuestion,
  parseLog,
  parseTensions,
  questionRows,
  settledBy,
  settlement,
  slugOf,
  toConflict,
  toModelQuestion,
  toScopeCall,
} from "./lib/decisions.ts";
import type { Claim } from "./lib/decisions.ts";
import { incompleteNote, productSlug, useKbFacts, useSite } from "./site/data.tsx";
import { ProductPick } from "./products.tsx";
import { useFreshnessNote } from "./parts.tsx";
import { PageHead } from "./sheet.tsx";
import { LOG, uniq, useNames } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { QuestionsTab, ScopeTab } from "./decisions-tabs.tsx";
import { LogTab } from "./decisions-log-tab.tsx";
import { TensionsTab, tensionItems } from "./decisions-tensions.tsx";
import type { Item } from "./decisions-tensions.tsx";

const PHASE_STATE = ".kb/config/phase-state.md";

// ---- Reads: claims, question and decision bodies, and conflict entries in one query; the
// model's questions and scope calls when this vault has those kinds; two files Rhizome does not index.
type RawClaim = {
  path: string;
  title: string;
  headline?: string | null;
  kind?: string | null;
  confidence?: string | null;
  products?: string[] | null;
  attestation?: string | null;
  provenanceSource?: string | null;
  provenanceSpeaker?: string | null;
  provenanceSpeakerRole?: string | null;
  validFrom?: string | null;
  status?: string | null;
} & Declaring;
type RawBody = { path: string; content?: string | null };
type Knowledge = {
  all: RawClaim[];
  question: RawBody[];
  decision: RawBody[];
  conflictEntry: Parameters<typeof toConflict>[0][];
};
type RawRecord = Parameters<typeof toModelQuestion>[0];

/** The model's open questions and scope calls; a KB without those kinds has none. */
async function readModelCalls() {
  const ref = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
  const { rows: kinds, incomplete } = await readKinds<RawRecord>(
    ["question", "scope-question"],
    `title content ${ref}`,
  );
  return {
    questions: (kinds.question ?? []).map(toModelQuestion),
    calls: (kinds["scope-question"] ?? []).map(toScopeCall),
    /** Whether the KB declares these kinds; what reads them is hidden without them. */
    modelQuestions: "question" in kinds,
    scopeCalls: "scope-question" in kinds,
    incomplete,
  };
}

async function readLogs(products: string[]) {
  const files = [
    { path: LOG, product: "" },
    ...products.map((product) => ({ path: `products/${product}/${LOG}`, product })),
  ];
  const logs = await Promise.all(
    files.map(async (file) => {
      const text = await readVaultText(file.path);
      return text === undefined ? undefined : { ...file, entries: parseLog(text) };
    }),
  );
  return logs.filter((log) => log !== undefined);
}

export async function readDecisions(
  products: string[] = [],
  knowledgeOwners: readonly string[] = [],
  selectedProduct?: string,
) {
  const [knowledge, model, phase, logs] = await Promise.all([
    graphql<Knowledge>(`
      {
        all: assertion(first: 5000) {
          path
          title
          headline
          kind
          confidence
          products
          attestation
          provenanceSource
          provenanceSpeaker
          provenanceSpeakerRole
          validFrom
          status
          ${SETTLING_FIELDS}
        }
        question: assertion(first: 5000, property: { name: "kind", value: "question" }) {
          path
          content
        }
        decision: assertion(first: 5000, property: { name: "kind", value: "decision" }) {
          path
          content
        }
        conflictEntry(first: 5000) {
          title
          ref {
            notePath
            kind
            fragment
            nodeId
            typeName
            structuralFingerprint: structural
          }
          assertions {
            path
          }
          fields {
            label
            value
          }
        }
      }
    `),
    readModelCalls(),
    readVaultText(PHASE_STATE),
    readLogs(products),
  ]);
  const bodies = new Map([...knowledge.question, ...knowledge.decision].map((b) => [b.path, b]));
  const settled = settledBy(knowledge.all);
  const claims = knowledge.all.map((a): Claim => {
    const body = bodies.get(a.path);
    return {
      path: a.path,
      aoId: a.aoId,
      slug: slugOf(a.path),
      headline: a.headline || a.title,
      kind: a.kind ?? "",
      confidence: a.confidence ?? "",
      products: knowledgeProducts(a.products, a.path, knowledgeOwners),
      attestation: a.attestation ?? undefined,
      source: a.provenanceSource ?? undefined,
      speaker: a.provenanceSpeaker ?? undefined,
      role: a.provenanceSpeakerRole ?? undefined,
      date: a.validFrom ?? undefined,
      status: a.status ?? undefined,
      ...settlement(settled, a.path),
      ...(body?.content ? claimBody(body.content) : { connections: [] }),
    };
  });
  const claimOf = indexClaims(claims);
  return {
    claims,
    declaredProducts: [
      ...knowledgeOwners,
      ...knowledge.all.flatMap((claim) => claim.products ?? []),
    ],
    claimOf,
    conflicts: knowledge.conflictEntry
      .map((entry) => toConflict(entry, claimOf))
      .sort(conflictOrder),
    tensions: phase ? parseTensions(phase) : [],
    logs,
    selectedProduct,
    log: logs.flatMap((log) => log.entries),
    ...model,
    incomplete: [...model.incomplete, ...incompleteModelRoots(knowledge)],
  };
}
export type Data = Awaited<ReturnType<typeof readDecisions>>;
/** The Decisions area's reads, shared with Home through one cache entry. */
export function useDecisions() {
  const facts = useKbFacts();
  const { product } = useViewParams();
  const selected = facts.data?.selectedProduct;
  const products = uniq([
    ...(facts.data?.products ?? []),
    ...[selected, product].filter(productSlug),
  ]).sort();
  return useQuery({
    queryKey: ["ao-kb", "decisions", products, selected, facts.data?.knowledgeOwners],
    queryFn: () => readDecisions(products, facts.data?.knowledgeOwners, selected),
    enabled: !facts.isPending,
  });
}
// ---- The page
const TITLE = "Decisions";
const ABOUT = "What is waiting on a call, on whom, and what it holds up.";

function Body({
  site,
  d,
  model,
  partial,
  includeUntagged,
}: {
  site: Site;
  d: Data;
  model?: ModelRow[];
  partial?: string;
  includeUntagged: boolean;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const product = typeof params.product === "string" ? params.product : "";
  const products = useMemo(
    () =>
      uniq([...d.declaredProducts, ...d.claims.flatMap((c) => c.products)])
        .filter((p) => p && p !== "*")
        .sort(),
    [d],
  );
  const names = useNames(site, d, model);
  const { expand } = names;
  const shown = useMemo(() => {
    const all = tensionItems(d);
    const keep = (i: Item) => !i.products.length || inProduct(i.products, product);
    const claims = d.claims.filter((c) => inProduct(c.products, product));
    const calls = d.calls.filter((s) => inProduct(s.products, product, includeUntagged));
    return {
      items: { open: all.open.filter(keep), settled: all.settled.filter(keep) },
      questions: questionRows(claims, d.questions, calls, expand),
      calls,
      decisions: claims.filter((c) => c.kind === "decision"),
    };
  }, [d, product, expand, includeUntagged]);
  const logs = d.logs.filter((log) => !product || !log.product || log.product === product);
  const logged = loggedClaimPaths(
    logs.flatMap((log) => log.entries),
    d.claimOf,
  );
  const tabs = [
    { value: "tensions", label: "Tensions & conflicts", count: shown.items.open.length },
    {
      value: "questions",
      label: "Open questions",
      count: shown.questions.filter((r) => openQuestion(r.claim)).length,
    },
    ...(d.scopeCalls ? [{ value: "scope", label: "Scope calls", count: shown.calls.length }] : []),
    {
      value: "log",
      label: "Decision log",
      count: logs.reduce((sum, log) => sum + log.entries.length, 0),
    },
  ];
  const tab = tabs.some((t) => t.value === params.tab) ? (params.tab as string) : "tensions";
  const k: Shared = {
    ...names,
    product,
    partial,
    products: (
      <ProductPick
        products={products}
        value={product}
        onChange={(v) => setViewParams({ product: v })}
      />
    ),
  };
  return (
    <>
      <PageHead
        title={TITLE}
        about={ABOUT}
        tabs={{
          label: "Decisions perspective",
          value: tab,
          options: tabs,
          onChange: (t) => setViewParams({ tab: t === "tensions" ? null : t, item: null }),
        }}
      />
      {tab === "tensions" ? (
        <TensionsTab key={tab} k={k} items={shown.items} />
      ) : tab === "questions" ? (
        <QuestionsTab key={tab} k={k} rows={shown.questions} />
      ) : tab === "scope" ? (
        <ScopeTab key={tab} k={k} calls={shown.calls} />
      ) : (
        <LogTab key={tab} k={k} decisions={shown.decisions} logs={logs} logged={logged} />
      )}
    </>
  );
}

export default function Decisions() {
  const { query, site } = useSite(),
    decisions = useDecisions(),
    model = useModel(),
    facts = useKbFacts(),
    freshness = useFreshnessNote(),
    { product } = useViewParams(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && decisions.data && (!product || !facts.isPending)) markReady();
  }, [site, decisions.data, product, facts.isPending, markReady]);
  const status = product ? sectionStatus(query, decisions, facts) : sectionStatus(query, decisions);
  const partial = [
    ...[site, decisions.data, model.data].map((read) => read && incompleteNote(read)),
    freshness,
  ]
    .filter(Boolean)
    .join(" ");
  return (
    <main className="ak-sheet">
      {status.status === "ready" && site && decisions.data ? (
        <Body
          site={site}
          d={decisions.data}
          model={model.data?.rows}
          partial={partial || undefined}
          includeUntagged={facts.data?.includeUntagged === true}
        />
      ) : (
        <>
          <PageHead title={TITLE} about={ABOUT} />
          <Ledger label={TITLE} what="decisions" columns={[{ label: "Tension" }]} status={status} />
        </>
      )}
    </main>
  );
}
