// Definition & delivery: what is in scope and when, whether the project can move to the next
// phase, which deliverables exist, the follow-ups people owe, and the briefings an agent writes.
// The view writes nothing: every action is a request for an agent through the kit's SendToChatButton.
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { Fact, Facts, Section, SectionBody, sectionStatus, useMarkReady, usePageNavigation, useViewConfiguration, useViewParams } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { today, useModel } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { isOpenFollowUpStatus } from "./lib/model.ts";
import { inProduct, slugOf } from "./lib/decisions.ts";
import { BRIEFINGS, OTHER_BRIEFS, REQUESTS, deliverables, uniq } from "./lib/delivery.ts";
import { Incomplete, RecordTitle, plural, useKbFacts, useSite } from "./site/data.tsx";
import { ModelFreshness } from "./parts.tsx";
import { AreaHeader, AreaTabs, ProductFilter } from "./area-tabs.tsx";
import { FollowUps } from "./model-rows.tsx";
import { Request } from "./request.tsx";
import { Mark, day, modelRows, readDelivery, scopeRows } from "./delivery-parts.tsx";
import type { Data, K, ScopeConfig } from "./delivery-parts.tsx";
import { ScopeTab } from "./delivery-scope.tsx";
import { ReadinessTab, standing } from "./delivery-readiness.tsx";
import { DeliverablesTab } from "./delivery-deliverables.tsx";
import "./knowledge.css";
import "./areas.css";
import "./decisions.css";
import "./delivery.css";

// ---- Follow-ups
const fact = (r: ModelRow, label: string) => r.facts.find((f) => f.label === label)?.value;
const isOpen = (r: ModelRow) => isOpenFollowUpStatus(r.status);
const isOverdue = (r: ModelRow) => r.facts.some((f) => f.tone === "risk");

function FollowUpsTab({ rows }: { rows: ModelRow[] }) {
  const open = rows.filter(isOpen);
  const now = today();
  const urgent = open
    .filter((r) => isOverdue(r) || fact(r, "due") === now)
    .sort((a, b) => (fact(a, "due") ?? "").localeCompare(fact(b, "due") ?? ""));
  const overdue = open.filter(isOverdue).length;
  const triaged = open.filter((r) => fact(r, "triage") && fact(r, "triage") !== "untriaged").length;
  const unassigned = open.filter(
    (r) => !fact(r, "owner") || /^unassigned$/i.test(fact(r, "owner")!),
  ).length;
  if (!rows.length)
    return <p className="ak-empty">No follow-ups are recorded in the product model.</p>;
  return (
    <>
      <dl className="ak-standing ak-dl-standing">
        <div>
          <dt>Open</dt>
          <dd>{open.length}</dd>
        </div>
        <div>
          <dt>Triaged</dt>
          <dd>{triaged}</dd>
        </div>
        <div>
          <dt>Overdue</dt>
          <dd className={overdue ? "ak-risk" : undefined}>{overdue}</dd>
        </div>
        <div>
          <dt>Due today</dt>
          <dd>{urgent.length - overdue}</dd>
        </div>
        <div>
          <dt>No due date</dt>
          <dd>{open.filter((r) => !fact(r, "due")).length}</dd>
        </div>
        <div>
          <dt>Unassigned</dt>
          <dd className={unassigned ? "ak-risk" : undefined}>{unassigned}</dd>
        </div>
      </dl>
      <div className="ak-d-btns">
        <Request
          label="Propose a triage"
          text={REQUESTS.triage(
            urgent.map((r) => r.id ?? r.title),
            open.length,
          )}
        />
        <Request label="Draft each owner's list" text={REQUESTS.ownerLists()} />
        <span className="ak-d-muted">
          Triage is a request for now: AO KB has no supported writer for it yet.
        </span>
      </div>
      <FollowUps rows={rows} />
    </>
  );
}

// ---- Briefings
function BriefingsTab({ k, followUps }: { k: K; followUps: ModelRow[] }) {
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
  const overdue = followUps.filter((r) => isOpen(r) && isOverdue(r)).length;
  const notWritten = d.artifactsComplete && d.expected
    ? deliverables(d.expected, artifacts)
        .flatMap((g) => g.rows)
        .filter((r) => r.state !== "present").length
    : undefined;
  const draws: Record<string, string> = {
    "definition-briefing": `${plural(calls.length, "open scope call")}, ${plural(waiting, "model row")} waiting on a question${notWritten === undefined ? "" : `, ${plural(notWritten, "deliverable")} not written`}`,
    "iteration-plan": `${plural(features.length, "feature")} across ${plural(capabilities.length, "capability", "capabilities")}, ${contested} contested`,
    "iteration-review": `${d.state?.iterations ?? "0"} iterations completed so far`,
    "meeting-prep": `${plural(calls.length, "open scope call")}, ${plural(overdue, "overdue follow-up")}`,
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
      <dl className="ak-standing ak-dl-standing">
        <div>
          <dt>Last briefing</dt>
          <dd>{d.state?.lastBriefing ?? "None yet"}</dd>
        </div>
        <div>
          <dt>Its track</dt>
          <dd>{d.state?.lastBriefingTrack ?? "Not recorded"}</dd>
        </div>
        <div>
          <dt>Iterations completed</dt>
          <dd>{d.state?.iterations ?? "Not recorded"}</dd>
        </div>
        <div>
          <dt>Last ingestion</dt>
          <dd>{day(d.state?.lastIngestion) || "Not recorded"}</dd>
        </div>
      </dl>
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
                <th aria-label="Request" />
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
                    <Request label="Start" text={REQUESTS.briefing(b.ask, product)} />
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
                    <Request label="Start" text={REQUESTS.brief(b.label, product)} />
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
  modelQuery,
  includeUntagged,
}: {
  site: Site;
  includeUntagged: boolean;
  d: Data;
  modelQuery: ReturnType<typeof useModel>;
}) {
  const model = modelQuery.data?.rows;
  const kinds = modelQuery.data?.kinds;
  const modelStatus = sectionStatus(modelQuery);
  const modelReady = modelStatus.status === "ready";
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const product = typeof params.product === "string" ? params.product : "";
  const products = useMemo(
    () =>
      uniq([
        ...d.declaredProducts,
        ...d.claims.flatMap((c) => c.products ?? []),
        ...(model ?? []).flatMap((r) => r.products),
        product,
      ])
        .filter((p) => p && p !== "*")
        .sort(),
    [d, model, product],
  );
  const stems = useMemo(() => {
    const out = new Map<string, string>();
    for (const path of site.byPath.keys()) if (!out.has(slugOf(path))) out.set(slugOf(path), path);
    return out;
  }, [site]);
  const rowOf = useMemo(() => modelRows(model), [model]);
  const followUps = (model ?? []).filter(
    (r) =>
      r.kind === "follow-up" &&
      inProduct(r.productUnknown ? undefined : r.products, product, includeUntagged),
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
  const capabilities = scopeRows(k, "capability");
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
  const overdue = open.filter(isOverdue).length;
  const asked = String(params.tab ?? "");
  // A KB with no follow-up kind has nothing to owe there, so the tab and its fact are left out.
  const owed = !kinds || kinds.has("follow-up");
  const ids = owed ? TAB_IDS : TAB_IDS.filter((t) => t !== "followups");
  const tab = ids.includes(TAB_ALIAS[asked] ?? asked) ? (TAB_ALIAS[asked] ?? asked) : "scope";
  const { now, met } = standing(d);
  const contested = capabilities.filter((r) => r.v.agreement === "contested").length;
  return (
    <>
      <AreaHeader title="Definition & delivery">
        What is in scope and when, whether the project can move on, and what is owed.
      </AreaHeader>
      <Incomplete site={site} />
      <Incomplete site={d} />
      <ModelFreshness className="ak-incomplete" />
      {product && d.unknownProducts > 0 && (
        <p role="alert" className="ak-incomplete">
          This scope omits records whose product membership could not be read.
        </p>
      )}
      <Facts>
        <Fact value={capabilities.length}>
          {capabilities.length === 1 ? "capability" : "capabilities"}
        </Fact>
        <Fact value={contested} tone={contested ? "risk" : undefined}>
          contested
        </Fact>
        <Fact value={now ? `${met} of ${now.locks.length}` : "—"}>exit criteria met</Fact>
        <Fact value={d.artifactsComplete ? `${made.filter((r) => r.state === "present").length} of ${made.length}` : "—"}>
          deliverables written
        </Fact>
        {owed && (
          <Fact
            value={modelReady ? overdue : "—"}
            tone={modelReady && overdue ? "risk" : undefined}
          >
            follow-ups overdue
          </Fact>
        )}
      </Facts>
      <AreaTabs
        label="Definition and delivery perspective"
        value={tab}
        onChange={(t) => setViewParams({ tab: t === "scope" ? null : t })}
        options={[
          { value: "scope", label: "Scope & horizons", count: capabilities.length },
          { value: "readiness", label: "Readiness" },
          { value: "deliverables", label: "Deliverables", count: made.length },
          ...(owed
            ? [{ value: "followups", label: "Follow-ups", count: modelReady ? open.length : undefined }]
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
      ) : (
        <SectionBody status={modelStatus} what="the product model">
          {() =>
            tab === "scope" ? (
              <ScopeTab k={k} model={model ?? []} />
            ) : tab === "followups" ? (
              <FollowUpsTab rows={followUps} />
            ) : (
              <BriefingsTab k={k} followUps={followUps} />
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
      queryKey: ["ao-kb", "delivery", config.scopeSource ?? "", config.scopeSection ?? "", facts.data?.knowledgeOwners],
      queryFn: () => readDelivery(config, facts.data?.knowledgeOwners),
      enabled: !facts.isPending,
    }),
    model = useModel(),
    { product } = useViewParams(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && delivery.data && (!product || !facts.isPending)) markReady();
  }, [site, delivery.data, product, facts.isPending, markReady]);
  return (
    <main className="ak-page ak-site">
      {model.data && <Incomplete site={model.data} />}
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
              modelQuery={model}
            />
          )
        }
      </SectionBody>
    </main>
  );
}
