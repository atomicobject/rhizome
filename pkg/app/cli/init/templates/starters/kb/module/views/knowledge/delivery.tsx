// Definition & delivery: what is in scope and when, whether the project can move to the next
// phase, which deliverables exist, the follow-ups people owe, and the briefings an agent writes.
// The view writes nothing: every action is a request for an agent, sent to chat or copied.
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { Fact, Facts, Section, SectionBody, sectionStatus, useMarkReady, usePageNavigation, useViewConfiguration, useViewParams } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { modelDeclared, useModel } from "./lib/lenses.ts";
import { useModelBindings } from "./data.tsx";
import { bucketOf, isOpen } from "./lib/follow-ups.ts";
import { inProduct, slugOf } from "./lib/decisions.ts";
import { BRIEFINGS, OTHER_BRIEFS, REQUESTS, deliverables, uniq } from "./lib/delivery.ts";
import { Incomplete, RecordTitle, useKbFacts, useSite } from "./site/data.tsx";
import { plural } from "./lib/labels.ts";
import { ModelFreshness } from "./parts.tsx";
import { AreaHeader, AreaTabs, ProductFilter } from "./area-tabs.tsx";
import { useFollowUps } from "./follow-ups.tsx";
import { FollowUpsTab } from "./delivery-follow-ups.tsx";
import { ChatAction, ChatTray } from "./chat-action.tsx";
import { Mark, Standing, day, modelRows, readDelivery, scopeRows } from "./delivery-parts.tsx";
import type { Data, K, ScopeConfig } from "./delivery-parts.tsx";
import { ScopeTab } from "./delivery-scope.tsx";
import { ReadinessTab, standing } from "./delivery-readiness.tsx";
import { DeliverablesTab } from "./delivery-deliverables.tsx";
import "./knowledge.css";
import "./areas.css";
import "./decisions.css";
import "./delivery.css";

// ---- Briefings
function BriefingsTab({ k, overdue }: { k: K; overdue: number }) {
  const { d, product } = k;
  const artifacts = d.arts.filter((a) => inProduct(a.products, product));
  const shown = (kind: string) => scopeRows(k, kind);
  const features = shown("feature"),
    capabilities = shown("capability");
  const calls = d.calls.filter(
    (s) => inProduct(s.products, product, k.includeUntagged) && !s.decision,
  );
  const waiting = [...capabilities, ...features, ...shown("requirement")].filter(
    (r) => r.v.gated_by,
  ).length;
  const contested = capabilities.filter((r) => r.v.agreement === "contested").length;
  const notWritten = d.artifactsComplete && d.expected
    ? deliverables(d.expected, artifacts)
        .flatMap((g) => g.rows)
        .filter((r) => r.state !== "present").length
    : undefined;
  // Only the counts that have something in them.
  const some = (...parts: (string | false | 0 | undefined)[]) => parts.filter(Boolean).join(", ");
  const draws: Record<string, string> = {
    "definition-briefing": some(
      calls.length > 0 && plural(calls.length, "open scope call"),
      waiting > 0 && `${plural(waiting, "model row")} waiting on a question`,
      !!notWritten && `${plural(notWritten, "deliverable")} not written`,
    ),
    "iteration-plan": some(
      features.length > 0 && `${plural(features.length, "feature")} across ${plural(capabilities.length, "capability", "capabilities")}`,
      contested > 0 && `${contested} contested`,
    ),
    "iteration-review": some(!!d.state?.iterations && `${d.state.iterations} iterations completed so far`),
    "meeting-prep": some(
      calls.length > 0 && plural(calls.length, "open scope call"),
      overdue > 0 && plural(overdue, "overdue follow-up"),
    ),
  };
  const existing = (type: string) =>
    artifacts.filter((a) => a.artifactType === type || slugOf(a.path).startsWith(type));
  const last = (type: string) => {
    const found = existing(type);
    return found.length ? (
      found.map((a) => (
        <RecordTitle key={a.path} site={k.site} path={a.path} className="ak-prose-link" />
      ))
    ) : (
      <Mark tone="muted" label={d.artifactsComplete ? "none yet" : "not verified"} />
    );
  };
  return (
    <>
      <Standing
        facts={[
          ["Last briefing", d.state?.lastBriefing],
          ["Its track", d.state?.lastBriefingTrack],
          ["Iterations completed", d.state?.iterations],
          ["Last ingestion", day(d.state?.lastIngestion)],
        ]}
      />
      {d.state?.next && <p className="ak-d-note">phase-state.md, Next Briefing: {d.state.next}</p>}
      <Section
        title="Briefings"
        count={BRIEFINGS.length}
        caption="An agent writes each from the graph as it stands when you ask."
      >
        {() => (
          <table className="ak-d-table">
            <thead>
              <tr>
                <th style={{ width: "18%" }}>Briefing</th>
                <th>For</th>
                <th>Last one</th>
                <th style={{ width: "30%" }}>Would draw on today</th>
                <th aria-label="Action" />
              </tr>
            </thead>
            <tbody>
              {BRIEFINGS.map((b) => (
                <tr key={b.type}>
                  <td className="ak-d-b">{b.label}</td>
                  <td className="ak-d-muted">{b.audience}</td>
                  <td>{last(b.type)}</td>
                  <td className="ak-d-muted">{draws[b.type]}</td>
                  <td className="ak-d-right">
                    <ChatAction variant="row" label="Start" prompt={REQUESTS.briefing(b.ask, product)} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>
      <Section
        title="Other briefs"
        count={OTHER_BRIEFS.length}
        caption="Written on request, not every iteration."
      >
        {() => (
          <table className="ak-d-table">
            <tbody>
              {OTHER_BRIEFS.map((b) => (
                <tr key={b.type}>
                  <td className="ak-d-b" style={{ width: "24%" }}>
                    {b.label}
                  </td>
                  <td className="ak-d-muted">{b.audience}</td>
                  <td>{last(b.type)}</td>
                  <td className="ak-d-right">
                    <ChatAction variant="row" label="Start" prompt={REQUESTS.brief(b.label, product)} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>
    </>
  );
}

// ---- The page
const TAB_IDS = ["scope", "readiness", "deliverables", "followups", "briefings"];
/** Older links spell the follow-ups tab with a hyphen. */
const TAB_ALIAS: Record<string, string> = { "follow-ups": "followups" };

function Body({
  site,
  d,
  declared,
  includeUntagged,
}: {
  site: Site;
  includeUntagged: boolean;
  d: Data;
  declared: boolean | null;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const product = typeof params.product === "string" ? params.product : "";
  const stems = useMemo(() => {
    const out = new Map<string, string>();
    for (const path of site.byPath.keys()) if (!out.has(slugOf(path))) out.set(slugOf(path), path);
    return out;
  }, [site]);
  const fu = useFollowUps();
  const followUps = (fu.list ?? []).filter((f) => inProduct(f.products, product, includeUntagged));
  const capabilities = scopeRows({ d, product, includeUntagged }, "capability");
  const made = useMemo(
    () =>
      deliverables(
        d.expected ?? [],
        d.arts.filter((a) => inProduct(a.products, product)),
        undefined,
        d.artifactsComplete,
      ).flatMap((g) => g.rows),
    [d, product],
  );
  const open = followUps.filter(isOpen);
  const overdue = open.filter((f) => bucketOf(f, fu.today) === "overdue").length;
  const asked = String(params.tab ?? "");
  // A KB that records no follow-ups has nothing to owe, so the tab and its fact are left out.
  const owed = !fu.list || fu.list.length > 0;
  const ids = owed ? TAB_IDS : TAB_IDS.filter((t) => t !== "followups");
  const { now, met } = standing(d);
  // With no tab asked for, open on the first tab that has something in it.
  const filled: Record<string, boolean> = {
    scope: capabilities.length > 0,
    readiness: !!now,
    deliverables: made.length > 0,
    followups: followUps.length > 0,
  };
  const first = ids.find((id) => filled[id]) ?? "scope";
  const tab = ids.includes(TAB_ALIAS[asked] ?? asked) ? (TAB_ALIAS[asked] ?? asked) : first;
  const modelQuery = useModel(declared, tab === "scope" || tab === "briefings" ? "full" : "products");
  const model = modelQuery.data?.rows;
  const modelStatus = sectionStatus(modelQuery);
  const rowOf = useMemo(() => modelRows(model), [model]);
  const products = useMemo(
    () =>
      uniq([
        ...d.declaredProducts,
        ...d.claims.flatMap((c) => c.products ?? []),
        ...(modelQuery.data?.productChoices ?? (model ?? []).flatMap((r) => r.products)),
        product,
      ])
        .filter((p) => p && p !== "*")
        .sort(),
    [d, model, modelQuery.data, product],
  );
  const k: K = {
    site,
    d,
    product,
    includeUntagged,
    rowOf,
    pathOf: (target) =>
      site.byPath.has(`${target}.md`) ? `${target}.md` : stems.get(slugOf(target)),
  };
  const written = made.filter((r) => r.state === "present").length;
  const contested = capabilities.filter((r) => r.v.agreement === "contested").length;
  return (
    <>
      <AreaHeader title="Definition & delivery">
        What is in scope and when, whether the project can move on, and what is owed.
      </AreaHeader>
      <Incomplete site={site} />
      {modelQuery.data && <Incomplete site={modelQuery.data} />}
      <Incomplete site={d} />
      <ModelFreshness className="ak-incomplete" />
      {product && d.unknownProducts > 0 && (
        <p role="alert" className="ak-incomplete">
          This scope omits records whose product membership could not be read.
        </p>
      )}
      <Facts>
        {capabilities.length > 0 && (
          <Fact value={capabilities.length}>
            {capabilities.length === 1 ? "capability" : "capabilities"}
          </Fact>
        )}
        {contested > 0 && (
          <Fact value={contested} tone="risk">
            contested
          </Fact>
        )}
        {now && now.locks.length > 0 && <Fact value={`${met} of ${now.locks.length}`}>exit criteria met</Fact>}
        {d.artifactsComplete && made.length > 0 && (
          <Fact value={`${written} of ${made.length}`}>deliverables written</Fact>
        )}
        {overdue > 0 && (
          <Fact value={overdue} tone="risk">
            {overdue === 1 ? "follow-up" : "follow-ups"} overdue
          </Fact>
        )}
      </Facts>
      <AreaTabs
        label="Definition and delivery perspective"
        value={tab}
        onChange={(t) => setViewParams({ tab: t === first ? null : t })}
        options={[
          { value: "scope", label: "Scope & horizons", count: capabilities.length || undefined },
          { value: "readiness", label: "Readiness" },
          { value: "deliverables", label: "Deliverables", count: made.length || undefined },
          ...(owed
            ? [{ value: "followups", label: "Follow-ups", count: fu.list ? open.length : undefined }]
            : []),
          { value: "briefings", label: "Briefings" },
        ]}
      />
      <ProductFilter
        products={products}
        value={product}
        onChange={(v) => setViewParams({ product: v || null })}
      />
      {tab === "readiness" ? (
        <ReadinessTab k={k} />
      ) : tab === "deliverables" ? (
        <DeliverablesTab k={k} />
      ) : tab === "followups" ? (
        <SectionBody status={sectionStatus(fu.query)} what="follow-ups">
          {() => <FollowUpsTab list={followUps} today={fu.today} />}
        </SectionBody>
      ) : (
        <SectionBody status={modelStatus} what="the product model">
          {() =>
            tab === "scope" ? (
              <ScopeTab k={k} model={model ?? []} />
            ) : (
              <BriefingsTab k={k} overdue={overdue} />
            )
          }
        </SectionBody>
      )}
    </>
  );
}

export default function Delivery() {
  const config = (useViewConfiguration() ?? {}) as ScopeConfig;
  const { query, site } = useSite(),
    facts = useKbFacts(),
    delivery = useQuery({
      queryKey: ["kb", "delivery", config.scopeSource ?? "", config.scopeSection ?? "", facts.data?.knowledgeOwners],
      queryFn: () => readDelivery(config, facts.data?.knowledgeOwners),
      enabled: !facts.isPending,
    }),
    bindings = useModelBindings(),
    { product } = useViewParams(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && delivery.data && (!product || !facts.isPending)) markReady();
  }, [site, delivery.data, product, facts.isPending, markReady]);
  return (
    <main className="ak-page ak-site">
      <SectionBody
        status={product ? sectionStatus(query, delivery, facts) : sectionStatus(query, delivery)}
        what="definition and delivery"
      >
        {() =>
          site &&
          delivery.data && (
            <Body
              site={site}
              d={delivery.data}
              includeUntagged={facts.data?.includeUntagged === true}
              declared={modelDeclared(bindings)}
            />
          )
        }
      </SectionBody>
      <ChatTray />
    </main>
  );
}
