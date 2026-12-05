// System: the product model by perspective. A map draws how its parts connect, an overview says
// what the model waits on and what rests on no claim, and each lens tab lists its records by kind.
import { useEffect, useMemo, useState } from "react";
import { Dash, Fact, Facts, NodeLink, Section, SectionBody, Segmented, StatusMark, sectionStatus, useGraphQL, useMarkReady, usePageNavigation, useViewParams } from "@rhizome/kit";
import { HORIZONS, LENSES, OTHER, lensOf, unsupported, useModel } from "./lib/lenses.ts";
import type { Lens, ModelRow } from "./lib/lenses.ts";
import { Incomplete, ListLink, plural, useKbFacts } from "./site/data.tsx";
import { inProduct, productLabel } from "./lib/decisions.ts";
import { Request } from "./request.tsx";
import { ModelFreshness } from "./parts.tsx";
import {
  MAPS,
  architectureMap,
  connectionsOf,
  eventMap,
  peopleMap,
  useModelGraph,
} from "./lib/architecture.ts";
import type { Connection, MapFilter } from "./lib/architecture.ts";
import { SystemMap } from "./system-map.tsx";
import { OverviewTab } from "./system-overview.tsx";
import { LensTab } from "./model-rows.tsx";
import { AreaHeader, AreaTabs, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import type { ViewNodeRef } from "@rhizome/kit";
import {
  agentPrompt,
  isRestrictedSensitivityValue,
  useNativeModelSnapshot,
} from "./lib/modeling.ts";
import type { KbRecordBase, NativeModelSnapshotResult } from "./lib/modeling.ts";
import "./knowledge.css";
import "./areas.css";

const MAP_CAPTIONS: Record<string, string> = {
  architecture:
    "The shaded band is the system being built; what it connects to sits either side, inside its boundary, and lists what crosses on each arrow. Arrows run from the side that starts the exchange.",
  events:
    "Read left to right: an event or timer starts an agent or job, which emits the events to its right.",
  people: "Each user, the apps they use, and each app's screens.",
};

/** One row per connection on the map: what crosses, how, and how settled it is. */
function ConnectionsTable({
  rows,
  hot,
  onHot,
}: {
  rows: Connection[];
  hot: string | null;
  onHot: (id: string | null) => void;
}) {
  const sorted = [...rows].sort(
    (a, b) => a.from.title.localeCompare(b.from.title) || a.to.title.localeCompare(b.to.title),
  );
  return (
    <Section
      title="Connections"
      count={rows.length}
      caption="Every arrow on the map. Point at a row to light its arrow."
    >
      {() => (
        <div className="sm-table-scroll">
          <table className="sm-table">
            <thead>
              <tr>
                <th>From</th>
                <th>To</th>
                <th>Carries</th>
                <th>How</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {sorted.map((c) => (
                <tr
                  key={c.rec.key}
                  className={hot === c.rec.key ? "is-lit" : undefined}
                  onMouseEnter={() => onHot(c.rec.key)}
                  onMouseLeave={() => onHot(null)}
                >
                  <td>
                    <NodeLink node={c.from.ref} className="link-title">
                      {c.from.title}
                    </NodeLink>
                  </td>
                  <td>
                    <NodeLink node={c.to.ref} className="link-title">
                      {c.to.title}
                    </NodeLink>
                  </td>
                  <td>
                    <NodeLink node={c.rec.ref} className="link-title">
                      {c.carries || c.rec.title}
                    </NodeLink>
                  </td>
                  <td className="sm-mono">{c.protocol || <Dash />}</td>
                  <td>
                    <span className="sm-status">
                      {typeof c.rec.scalar.status === "string" && (
                        <StatusMark value={c.rec.scalar.status} values={STATUS_VALUES} />
                      )}
                      {typeof c.rec.scalar.horizon === "string" && (
                        <span className={`ak-tag ak-h-${c.rec.scalar.horizon}`}>
                          {c.rec.scalar.horizon}
                        </span>
                      )}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Section>
  );
}
// A model row's status: open is not settled, proposed is the working answer.
const STATUS_VALUES = [
  { name: "open", label: "Open", tone: "warning" },
  { name: "proposed", label: "Proposed", tone: "progress" },
  { name: "agreed", label: "Agreed", tone: "success" },
  { name: "settled", label: "Settled", tone: "success" },
];

function MapTab({ filter }: { filter: MapFilter }) {
  const graph = useModelGraph();
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const map = MAPS.some((m) => m.value === params.map) ? (params.map as string) : "architecture";
  const [agents, setAgents] = useState(true);
  const [quiet, setQuiet] = useState(false);
  const [hot, setHot] = useState<string | null>(null);
  const events = useMemo(
    () => graph.data && eventMap(graph.data, filter),
    [graph.data, filter.product, filter.horizon, filter.includeUntagged],
  );
  const drawn = useMemo(
    () =>
      graph.data &&
      (map === "architecture"
        ? architectureMap(graph.data, filter, { agents })
        : map === "events"
          ? events
          : peopleMap(graph.data, filter)),
    [graph.data, map, agents, events, filter.product, filter.horizon, filter.includeUntagged],
  );
  const connections = useMemo(
    () => (graph.data && map === "architecture" ? connectionsOf(graph.data, filter) : []),
    [graph.data, map, filter.product, filter.horizon, filter.includeUntagged],
  );
  const idle = (map === "events" && events?.idle) || [];
  const toggle = (label: string, value: boolean, set: (v: boolean) => void) => (
    <label className="ak-check">
      <input type="checkbox" checked={value} onChange={(e) => set(e.target.checked)} /> {label}
    </label>
  );
  return (
    <>
      {graph.data && <Incomplete site={graph.data} />}
      {filter.product && graph.data && [...graph.data.records.values()].some((row) => !row.products) && (
        <p role="alert" className="ak-incomplete">
          The map omits records whose product membership could not be read.
        </p>
      )}
      <Section
        title="System map"
        count={drawn?.count}
        status={sectionStatus(graph)}
        what="the system map"
        caption={<>{MAP_CAPTIONS[map]} Select a box to open its record.</>}
        controls={
          <Segmented
            label="Map"
            value={map}
            onChange={(v: string) => setViewParams({ map: v === "architecture" ? null : v })}
            options={MAPS}
          />
        }
        empty={
          drawn && !drawn.nodes.length
            ? "Nothing in the model for this map and filter yet."
            : undefined
        }
      >
        {() =>
          drawn && (
            <>
              <div className="ak-filters">
                {map === "architecture" &&
                  toggle("List agents in the node that runs them", agents, setAgents)}
                {map === "events" &&
                  idle.length > 0 &&
                  toggle(
                    `Show the ${plural(idle.length, "event")} nothing starts on or emits`,
                    quiet,
                    setQuiet,
                  )}
              </div>
              <SystemMap
                model={drawn}
                label={MAPS.find((m) => m.value === map)!.label}
                hot={hot}
                onHot={setHot}
              />
              {quiet && idle.length > 0 && (
                <>
                  <h3 className="ak-subhead">Events nothing starts on or emits</h3>
                  <ul className="sm-chips">
                    {idle.map((e) => (
                      <li key={e.key}>
                        <NodeLink node={e.ref} className="link-title">
                          {e.title}
                        </NodeLink>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </>
          )
        }
      </Section>
      {connections.length > 0 && <ConnectionsTable rows={connections} hot={hot} onHot={setHot} />}
    </>
  );
}

/** Kinds System shows. Scope and intent live in Definition & delivery, follow-ups with them. */
const HERE = (kind: string) => !["scope", "follow-ups"].includes(lensOf(kind).id);
const SCOPE = (kind: string) => lensOf(kind).id === "scope";

function SystemBody({
  rows: every,
  includeUntagged,
}: {
  rows: ModelRow[];
  includeUntagged: boolean;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const rows = useMemo(() => every.filter((r) => HERE(r.kind)), [every]);
  const product = typeof params.product === "string" ? params.product : "";
  const horizon = typeof params.horizon === "string" ? params.horizon : "";
  // Every product the KB has: the ones its claims carry, and any the model names.
  const claims = useGraphQL<{ assertion: { products?: string[] | null }[] }>(
    `{ assertion(first: 5000) { products } }`,
  );
  const products = useMemo(
    () =>
      [
        ...new Set([
          ...(claims.data?.assertion ?? []).flatMap((a) => a.products ?? []),
          ...every.flatMap((r) => r.products),
          product,
        ]),
      ]
        .filter((p) => p && p !== "*")
        .sort(),
    [claims.data, every, product],
  );
  const labels = useProductLabels();
  const ofProduct = (r: ModelRow) =>
    inProduct(r.productUnknown ? undefined : r.products, product, includeUntagged);
  const unknown = !!product && every.some((r) => r.productUnknown);
  const modelled = !product || unknown || every.some(ofProduct);
  const shown = rows.filter((r) => ofProduct(r) && (!horizon || r.horizon === horizon));
  // The model's other records, counted the same way so the two numbers add up to the model's total.
  const scope = every.filter((r) => SCOPE(r.kind) && ofProduct(r)).length;
  const lenses = [...LENSES, OTHER].filter((l) => rows.some((r) => lensOf(r.kind) === l));
  const tab =
    params.tab === "overview" || lenses.some((l) => l.id === params.tab)
      ? (params.tab as string)
      : "map";
  const open = (t: string) => setViewParams({ tab: t === "map" ? null : t });
  const count = (l: Lens) => shown.filter((r) => lensOf(r.kind) === l).length;
  const bare = shown.filter(unsupported).length;
  return (
    <>
      <AreaHeader title="System">
        The product model: what the software is made of, from artifacts/_assets/_model/.
      </AreaHeader>
      <ModelFreshness className="ak-incomplete" />
      {unknown && (
        <p role="alert" className="ak-incomplete">
          This product view omits records whose product membership could not be read.
        </p>
      )}
      {modelled && (
        <Facts>
          <Fact value={shown.length}>
            {horizon
              ? `records due ${horizon} in these perspectives`
              : "records in these perspectives"}
          </Fact>
          {scope > 0 && (
            <Fact value={scope}>
              <ListLink
                view="ao-kb.delivery"
                params={{ tab: "scope", ...(product ? { product } : {}) }}
              >
                scope records in Definition & delivery
              </ListLink>
            </Fact>
          )}
          <Fact value={new Set(shown.map((r) => r.kind)).size}>kinds</Fact>
          <Fact value={bare} tone={bare ? "risk" : undefined}>
            with no claims
          </Fact>
        </Facts>
      )}
      {modelled && (
        <AreaTabs
          label="System perspective"
          value={tab}
          onChange={open}
          options={[
            { value: "map", label: "Map" },
            { value: "overview", label: "Overview" },
            ...lenses.map((l) => ({ value: l.id, label: l.label, count: count(l) })),
          ]}
        />
      )}
      <div className="ak-filters">
        <ProductFilter
          products={products}
          value={product}
          onChange={(v) => setViewParams({ product: v || null })}
        />
        {modelled && rows.some((r) => r.horizon) && (
          <Segmented
            label="Horizon"
            showLabel
            value={horizon}
            onChange={(v: string) => setViewParams({ horizon: v || null })}
            options={[
              { value: "", label: "All" },
              ...HORIZONS.map((h) => ({ value: h, label: h })),
            ]}
          />
        )}
      </div>
      {!modelled ? (
        <div className="sm-nomodel">
          <p className="ak-empty">
            No product model for {productLabel(labels, product)} yet. Its claims are in Knowledge;
            nothing in artifacts/_assets/_model/ names this product.
          </p>
          <Request
            label="Start a product model"
            text={`/ao-kb:system-model start a product model for ${productLabel(labels, product)} (${product}): draft its users, screens, flows and statuses from the claims tagged ${product}, in artifacts/_assets/_model/, tagging every row products: [${product}]. Write nothing until I confirm the draft.`}
          />
        </div>
      ) : tab === "map" ? (
        <MapTab filter={{ product, horizon, includeUntagged }} />
      ) : tab === "overview" ? (
        <OverviewTab rows={shown} all={every} product={product} includeUntagged={includeUntagged} />
      ) : (
        <LensTab
          lens={lenses.find((l) => l.id === tab)!}
          rows={shown.filter((r) => lensOf(r.kind).id === tab)}
        />
      )}
    </>
  );
}

const NATIVE_SURFACE_LABELS: Record<string, string> = {
  web_ui: "Web UI",
  mcp_server: "MCP server",
  mcp_tool: "MCP tool",
  api: "API",
  cli: "CLI",
  sdk: "SDK",
  agent: "Agent",
  unassigned: "Other components",
};

function nativeSurfaceLabel(surface: string): string {
  if (NATIVE_SURFACE_LABELS[surface]) return NATIVE_SURFACE_LABELS[surface];
  const words = surface.replace(/[_-]+/g, " ").trim();
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : surface;
}

function NativeNodeLink({
  record,
  fallback,
}: {
  record?: KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null };
  fallback: string;
}) {
  const text = record?.name || record?.title || record?.headline || fallback;
  if (record?.ref?.notePath && record.ref.kind) {
    return (
      <NodeLink node={record.ref as ViewNodeRef} className="link-title">
        {text}
      </NodeLink>
    );
  }
  return <span className="ak-key">{text}</span>;
}

const NATIVE_CATALOG_KINDS = [
  { value: "", label: "All" },
  { value: "component", label: "Components" },
  { value: "workflow", label: "Workflows" },
  { value: "behavior", label: "Behaviors" },
  { value: "entity", label: "Entities" },
  { value: "rule", label: "Rules" },
  { value: "check", label: "Checks" },
];

function NativeSystemBody({ native }: { native: NativeModelSnapshotResult }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const [kindFilter, setKindFilter] = useState("");
  const tab = params.tab === "overview" ? "overview" : "map";
  const open = (t: string) => setViewParams({ tab: t === "map" ? null : t });

  const systemMap = native.systemMap;
  const workflows = native.workflows?.workflows ?? [];
  const surfaceEntries = Object.entries(systemMap?.surfaceGroups ?? {}).sort(([a], [b]) =>
    a.localeCompare(b),
  );
  const totalRecords =
    native.items.length +
    native.rules.length +
    native.attributes.length +
    native.transitions.length +
    native.checks.length;
  const ungrounded = (native.thinIce?.findings ?? []).filter(
    (f) => f.code === "UNGROUNDED_DESIGN_NODE" || f.code === "UNGROUNDED_STEP",
  ).length;

  const catalogRows = useMemo(() => {
    const out: Array<{
      id: string;
      category: string;
      kindLabel: string;
      status: string | null;
      sensitivity: string | null;
      summary: string | null;
      record: KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null };
    }> = [];
    for (const item of native.items) {
      const k = (item.kind ?? "item").toLowerCase();
      const cat =
        k === "step"
          ? "workflow"
          : k === "state" || k === "event" || k === "command" || k === "policy"
            ? "behavior"
            : k === "contract"
              ? "component"
              : k;
      out.push({
        id: String(item.aoId ?? item.id ?? ""),
        category: cat,
        kindLabel: item.surfaceKind ? `${k} · ${nativeSurfaceLabel(item.surfaceKind)}` : k,
        status: item.status ?? null,
        sensitivity: item.sensitivity ?? null,
        summary: item.summary ?? null,
        record: item,
      });
    }
    for (const rule of native.rules) {
      out.push({
        id: String(rule.aoId ?? rule.id ?? ""),
        category: "rule",
        kindLabel: rule.ruleKind ?? "rule",
        status: rule.severity ?? rule.confirmationStatus ?? null,
        sensitivity: rule.sensitivity ?? null,
        summary: rule.condition ?? rule.action ?? null,
        record: rule,
      });
    }
    for (const check of native.checks) {
      out.push({
        id: String(check.aoId ?? check.id ?? ""),
        category: "check",
        kindLabel: check.checkKind ?? "check",
        status: check.evalStatus ?? null,
        sensitivity: check.sensitivity ?? null,
        summary: check.method ?? check.targetBar ?? null,
        record: check,
      });
    }
    return out.sort((a, b) => a.category.localeCompare(b.category) || a.id.localeCompare(b.id));
  }, [native.items, native.rules, native.checks]);

  const filteredCatalog = kindFilter
    ? catalogRows.filter((r) => r.category === kindFilter)
    : catalogRows;

  return (
    <>
      <AreaHeader title="System">
        The graph model: components, surfaces, workflows, behaviors, rules, and checks from model/.
      </AreaHeader>
      {native.truncated && <Incomplete site={{ incomplete: native.incomplete }} />}
      <Facts>
        <Fact value={totalRecords}>model records</Fact>
        <Fact value={systemMap?.components.length ?? 0}>components</Fact>
        <Fact value={native.rules.length}>rules</Fact>
        <Fact value={native.checks.length}>checks</Fact>
        <Fact value={ungrounded} tone={ungrounded ? "risk" : undefined}>
          ungrounded nodes
        </Fact>
      </Facts>
      <AreaTabs
        label="System perspective"
        value={tab}
        onChange={open}
        options={[
          { value: "map", label: "Map" },
          { value: "overview", label: "Overview", count: catalogRows.length },
        ]}
      />
      {tab === "map" ? (
        <>
          <Section
            title="Components by surface"
            count={systemMap?.components.length ?? 0}
            caption="Grouped by surfaceKind from model/ records. Select any record to open it."
            controls={
              <Request
                label="Model a component"
                text={agentPrompt(
                  native.isNative,
                  "/ao-kb:system-model add a component to the product model.",
                  "Using the ao-kb skill (references/model.md), propose a new KbItem component, its enforced KbRules, and verifying KbChecks in model/. Write nothing until I confirm.",
                )}
              />
            }
            empty={
              surfaceEntries.length
                ? undefined
                : "No components recorded under model/ yet."
            }
          >
            {() => (
              <div className="sm-table-scroll">
                <table className="sm-table">
                  <thead>
                    <tr>
                      <th>Surface</th>
                      <th>Component</th>
                      <th>Enforces</th>
                      <th>Checks</th>
                      <th>Status</th>
                    </tr>
                  </thead>
                  <tbody>
                    {surfaceEntries.flatMap(([surface, comps]) =>
                      comps.map((comp) => (
                        <tr key={comp.id}>
                          <td>{nativeSurfaceLabel(surface)}</td>
                          <td>
                            <NativeNodeLink record={comp.item} fallback={comp.name} />
                            {isRestrictedSensitivityValue(comp.item.sensitivity) && (
                              <>
                                {" "}
                                <span className="ak-tag ak-tag-risk">{comp.item.sensitivity}</span>
                              </>
                            )}
                          </td>
                          <td>
                            {comp.enforcedRules.length ? (
                              comp.enforcedRules.map((r, i) => {
                                const rec = "missing" in r ? undefined : r;
                                return (
                                  <span key={r.aoId ?? i}>
                                    {i > 0 && ", "}
                                    <NativeNodeLink record={rec} fallback={r.aoId ?? ""} />
                                  </span>
                                );
                              })
                            ) : (
                              <Dash />
                            )}
                          </td>
                          <td>
                            {comp.checks.length
                              ? `${comp.passingCheckCount} / ${comp.checks.length} passing`
                              : <Dash />}
                          </td>
                          <td>{comp.status ?? <Dash />}</td>
                        </tr>
                      )),
                    )}
                  </tbody>
                </table>
              </div>
            )}
          </Section>
          {workflows.length > 0 && (
            <Section
              title="Workflows"
              count={workflows.length}
              caption="Ordered workflow swimlanes and handoffs authored in model/."
            >
              {() => (
                <ul className="ak-list">
                  {workflows.map((wf) => (
                    <li key={wf.id}>
                      <NativeNodeLink record={wf.item} fallback={wf.name} />{" "}
                      <span className="ak-meta">
                        {plural(wf.steps.length, "step")} · {plural(wf.handoffs.length, "handoff")}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </Section>
          )}
        </>
      ) : (
        <Section
          title="Model catalog"
          count={filteredCatalog.length}
          caption="All graph records in model/, filterable by kind."
          controls={
            <Segmented
              label="Record kind"
              value={kindFilter}
              onChange={setKindFilter}
              options={NATIVE_CATALOG_KINDS}
            />
          }
          empty={filteredCatalog.length ? undefined : "No records match this kind filter."}
        >
          {() => (
            <div className="sm-table-scroll">
              <table className="sm-table">
                <thead>
                  <tr>
                    <th>Record</th>
                    <th>Kind</th>
                    <th>Status</th>
                    <th>Summary</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredCatalog.map((row) => (
                    <tr key={`${row.category}:${row.id}`}>
                      <td>
                        <NativeNodeLink record={row.record} fallback={row.id} />
                        {isRestrictedSensitivityValue(row.sensitivity) && (
                          <>
                            {" "}
                            <span className="ak-tag ak-tag-risk">{row.sensitivity}</span>
                          </>
                        )}
                      </td>
                      <td>
                        <span className="ak-tag">{row.kindLabel}</span>
                      </td>
                      <td>{row.status ?? <Dash />}</td>
                      <td>{row.summary ?? <Dash />}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Section>
      )}
    </>
  );
}

export default function System() {
  const model = useModel(),
    native = useNativeModelSnapshot(),
    facts = useKbFacts(),
    { product } = useViewParams(),
    markReady = useMarkReady();
  const ready = Boolean(model.data && !native.loading && (!product || !facts.isPending));
  useEffect(() => {
    if (ready) markReady();
  }, [ready, markReady]);
  return (
    <main className="ak-page ak-site">
      {model.data && <Incomplete site={model.data} />}
      <SectionBody
        status={
          product
            ? sectionStatus(model, native.query, facts)
            : sectionStatus(model, native.query)
        }
        what="the product model"
      >
        {() =>
          model.data &&
          (model.data.rows.length ? (
            <SystemBody rows={model.data.rows} includeUntagged={facts.data?.includeUntagged === true} />
          ) : native.hasNativeRecords ? (
            <NativeSystemBody native={native} />
          ) : (
            <p className="ak-empty">
              {model.data.ready || native.isNative
                ? "The model has no records yet. Ask an agent to model a workflow, component, or rule in model/."
                : "Product model bindings are not ready, so no model records can be read."}
            </p>
          ))
        }
      </SectionBody>
    </main>
  );
}
