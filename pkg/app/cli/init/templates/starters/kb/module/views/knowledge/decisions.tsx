// Decisions: what is waiting on a call, on whom, and what it holds up. Tensions and conflicts,
// open questions for meeting prep, scope calls, and the decision log beside the decision claims
// not yet in it. The view writes nothing: every action is a request for an agent, naming the exact
// records, sent to chat, copied, or batched through the chat tray.
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Fact,
  Facts,
  SectionBody,
  graphql,
  readNodes,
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
  fullNames,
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
import { Incomplete, productSlug, useKbFacts, useResolve, useSite } from "./site/data.tsx";
import { AreaHeader, AreaTabs, ProductFilter } from "./area-tabs.tsx";
import { ModelFreshness } from "./parts.tsx";
import { modelRows } from "./delivery-parts.tsx";
import { LOG, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { QuestionsTab, ScopeTab } from "./decisions-tabs.tsx";
import { LogTab } from "./decisions-log-tab.tsx";
import { ChatTray } from "./chat-action.tsx";
import { TensionsTab, tensionItems } from "./decisions-tensions.tsx";
import type { Item } from "./decisions-tensions.tsx";
import {
  isInactiveNativeDecisionClaim,
  isNativeDecisionClaim,
  useNativeModelSnapshot,
} from "./lib/modeling.ts";
import type { NativeModelSnapshotResult } from "./lib/modeling.ts";
import "./knowledge.css";
import "./areas.css";
import "./decisions.css";

const PHASE_STATE = ".kb/config/phase-state.md";

// ---- Reads: every claim from the index; the Connections bullets of the claims that have that
// section; question and decision bodies and conflict entries; the model's questions and scope
// calls when this vault has those kinds; two files Rhizome does not index.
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
  /** Set when the claim has a Connections section; its bullets come from `readClaims`. */
  connections?: { notePath: string } | null;
} & Declaring;
type RawBody = { path: string; content?: string | null };
type Knowledge = {
  question: RawBody[];
  decision: RawBody[];
  conflictEntry: Parameters<typeof toConflict>[0][];
};
type RawRecord = Parameters<typeof toModelQuestion>[0];

/** The model's open questions and scope calls; a KB without those kinds has none. */
async function readModelCalls() {
  const ref = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }";
  const { rows: kinds, incomplete } = await readKinds<RawRecord>(
    ["question", "scope-question"], `title content ${ref}`,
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
  const logs = await Promise.all(files.map(async (file) => {
    const text = await readVaultText(file.path);
    return text === undefined ? undefined : { ...file, entries: parseLog(text) };
  }));
  return logs.filter((log) => log !== undefined);
}

/** Every claim, and what settles each. The claim query selects only indexed fields, so the server
 * answers it without opening a note. Connections bullets are projected from the note file, and
 * their authored values keep the KB ids that typed links resolve away, so they are read only for
 * the claims the index says have that section. */
async function readClaims() {
  const indexed = await graphql<{ all: RawClaim[] }>(`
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
        kbId
        frontmatter
        connections: connectionsSection {
          notePath
        }
      }
    }
  `);
  const sections = await readNodes<Declaring>(
    indexed.all
      .filter((claim) => claim.connections)
      .map(({ path }) => path.includes("#") ? JSON.stringify({ notePath: path, kind: "NOTE" }) : path),
    `... on Assertion { path ${SETTLING_FIELDS} }`,
  );
  // `graphql` throws on a field error; `readNodes` reports it, so this read throws the same way.
  if (sections.errors.length)
    throw new Error(sections.errors.map((error) => error.message).join("\n"));
  const declaring = new Map(sections.nodes.map((node) => [node.path, node]));
  return {
    all: indexed.all,
    settled: settledBy(indexed.all.map((claim) => declaring.get(claim.path) ?? claim)),
    incomplete: [
      ...incompleteModelRoots(indexed),
      ...(sections.complete
        ? []
        : [
            {
              root: "connectionsSection",
              status: sections.unresolved.length ? "unresolved" : "capped",
              returned: sections.nodes.length,
            },
          ]),
    ],
  };
}

async function readDecisions(
  products: string[] = [],
  knowledgeOwners: readonly string[] = [],
  selectedProduct?: string,
) {
  const [{ all, settled, incomplete }, knowledge, model, phase, logs] = await Promise.all([
    readClaims(),
    graphql<Knowledge>(`
      {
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
  const claims = all.map((a): Claim => {
    const body = bodies.get(a.path);
    return {
      path: a.path,
      kbId: a.kbId,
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
    declaredProducts: [...knowledgeOwners, ...all.flatMap((claim) => claim.products ?? [])],
    claimOf,
    conflicts: knowledge.conflictEntry.map((entry) => toConflict(entry, claimOf)).sort(conflictOrder),
    tensions: phase ? parseTensions(phase) : [],
    logs,
    selectedProduct,
    log: logs.flatMap((log) => log.entries),
    ...model,
    incomplete: [...model.incomplete, ...incomplete, ...incompleteModelRoots(knowledge)],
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
    queryKey: ["kb", "decisions", products, selected, facts.data?.knowledgeOwners],
    queryFn: () => readDecisions(products, facts.data?.knowledgeOwners, selected),
    enabled: !facts.isPending,
  });
}
// ---- The page
function Body({
  site,
  d,
  native,
  model,
  includeUntagged,
}: {
  site: Site;
  d: Data;
  native: NativeModelSnapshotResult;
  model?: ModelRow[];
  includeUntagged: boolean;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const product = typeof params.product === "string" ? params.product : "";
  const products = useMemo(
    () =>
      uniq([
        ...d.declaredProducts,
        ...d.claims.flatMap((c) => c.products),
        ...native.claims.flatMap((c) => c.products ?? []),
      ])
        .filter((p) => p && p !== "*")
        .sort(),
    [d, native.claims],
  );
  const resolve = useResolve(site);
  const rowOf = useMemo(() => modelRows(model), [model]);
  const expand = useMemo(() => fullNames(d.claims), [d]);
  const k: Shared = {
    site,
    d,
    native,
    product,
    rowOf,
    pathOf: (target) => {
      if (site.byPath.has(target)) return target;
      if (site.byPath.has(`${target}.md`)) return `${target}.md`;
      return resolve?.(target);
    },
    expand,
    open: (tab, item) =>
      setViewParams({ tab: tab === "tensions" ? null : tab, item: item ?? null }),
  };
  const shown = useMemo(() => {
    const all = tensionItems(d, native);
    const keep = (i: Item) => !i.products.length || inProduct(i.products, product);
    const claims = d.claims.filter((c) => inProduct(c.products, product));
    const calls = d.calls.filter((s) => inProduct(s.products, product, includeUntagged));
    const nativeDecisions = native.claims.filter(
      (c) => isNativeDecisionClaim(c) && (!product || !c.products?.length || inProduct(c.products, product)),
    );
    const inactiveNativeDecisions = native.claims.filter(
      (c) =>
        isInactiveNativeDecisionClaim(c) &&
        (!product || !c.products?.length || inProduct(c.products, product)),
    );
    return {
      items: { open: all.open.filter(keep), settled: all.settled.filter(keep) },
      questions: questionRows(claims, d.questions, calls, expand),
      calls,
      decisions: claims.filter((c) => c.kind === "decision"),
      nativeDecisions,
      inactiveNativeDecisions,
    };
  }, [d, native, product, expand, includeUntagged]);
  const logs = d.logs.filter((log) => !product || !log.product || log.product === product);
  const openQuestionCount = shown.questions.filter((r) => openQuestion(r.claim)).length;
  const showQuestionsTab = !native.isNative || shown.questions.length > 0 || d.modelQuestions;
  const loggedCount =
    logs.reduce((sum, log) => sum + log.entries.length, 0) + shown.nativeDecisions.length;
  const TABS = [
    { value: "tensions", label: "Tensions & conflicts", count: shown.items.open.length },
    ...(showQuestionsTab
      ? [{ value: "questions", label: "Open questions", count: openQuestionCount }]
      : []),
    ...(d.scopeCalls ? [{ value: "scope", label: "Scope calls", count: shown.calls.length }] : []),
    { value: "log", label: "Decision log", count: loggedCount },
  ];
  const tab = TABS.some((t) => t.value === params.tab) ? (params.tab as string) : "tensions";
  const blocking =
    uniq(
      shown.items.open.flatMap((i) =>
        i.conflicts.filter((c) => c.open && c.blocking).map((c) => c.id),
      ),
    ).length + shown.items.open.filter((i) => i.nativeHighRisk).length;
  const logged = loggedClaimPaths(logs.flatMap((log) => log.entries), d.claimOf);
  const unloggedLegacyCount = shown.decisions.filter((c) => !logged.has(c.path)).length;
  return (
    <>
      <AreaHeader title="Decisions">
        What is waiting on a call, on whom, and what it holds up.
      </AreaHeader>
      <Incomplete site={site} />
      <Incomplete site={d} />
      {native.truncated && <Incomplete site={{ incomplete: native.incomplete }} />}
      {!native.isNative && <ModelFreshness className="ak-incomplete" />}
      <Facts>
        <Fact value={blocking} tone={blocking ? "risk" : undefined}>
          {native.isNative ? "high-risk tensions & conflicts" : "blocking conflicts"}
        </Fact>
        {showQuestionsTab && <Fact value={openQuestionCount}>open questions</Fact>}
        {d.modelQuestions && (
          <Fact
            value={shown.questions.filter((r) => openQuestion(r.claim) && r.gates.length).length}
          >
            hold up model rows
          </Fact>
        )}
        {d.scopeCalls && <Fact value={shown.calls.length}>scope calls</Fact>}
        {native.isNative && unloggedLegacyCount === 0 ? (
          <Fact value={loggedCount}>{loggedCount === 1 ? "decided approach" : "decided approaches"}</Fact>
        ) : (
          <Fact value={unloggedLegacyCount}>decisions not logged</Fact>
        )}
      </Facts>
      <AreaTabs
        label="Decisions perspective"
        value={tab}
        onChange={(t) => k.open(t)}
        options={TABS}
      />
      <ProductFilter
        products={products}
        value={product}
        onChange={(v) => setViewParams({ product: v || null })}
      />
      {tab === "tensions" ? (
        <TensionsTab k={k} items={shown.items} />
      ) : tab === "questions" ? (
        <QuestionsTab k={k} rows={shown.questions} />
      ) : tab === "scope" ? (
        <ScopeTab k={k} calls={shown.calls} />
      ) : (
        <LogTab
          k={k}
          decisions={shown.decisions}
          nativeDecisions={shown.nativeDecisions}
          inactiveNativeDecisions={shown.inactiveNativeDecisions}
          logs={logs}
          logged={logged}
        />
      )}
    </>
  );
}

export default function Decisions() {
  const { query, site } = useSite(),
    decisions = useDecisions(),
    native = useNativeModelSnapshot(),
    model = useModel(),
    facts = useKbFacts(),
    { product } = useViewParams(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && decisions.data && !native.loading && (!product || !facts.isPending)) markReady();
  }, [site, decisions.data, native.loading, product, facts.isPending, markReady]);
  return (
    <main className="ak-page ak-site">
      {model.data && <Incomplete site={model.data} />}
      <SectionBody
        status={
          product
            ? sectionStatus(query, decisions, native.query, facts)
            : sectionStatus(query, decisions, native.query)
        }
        what="decisions"
      >
        {() =>
          site &&
          decisions.data && (
            <Body
              site={site}
              d={decisions.data}
              native={native}
              model={model.data?.rows}
              includeUntagged={facts.data?.includeUntagged === true}
            />
          )
        }
      </SectionBody>
      <ChatTray />
    </main>
  );
}
