// System: the product model by perspective. A map draws how its parts connect, over a list of what
// it draws, an overview says what the model waits on and what rests on no claim, and each lens tab
// lists its records by kind.
import { useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import {
  Ask,
  Empty,
  Ledger,
  Segmented,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import {
  MAPS,
  architectureMap,
  connectionsOf,
  eventMap,
  peopleMap,
  useModelGraph,
} from "./lib/architecture.ts";
import type { MapFilter, MapModel, MapRecord, ModelGraph } from "./lib/architecture.ts";
import { inProduct, productLabel } from "./lib/decisions.ts";
import { plural } from "./lib/labels.ts";
import { HORIZONS, LENSES, OTHER, lensOf, useModel } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { PageLink } from "./leaves.tsx";
import { CitesAnswer, kindBands } from "./model-list.tsx";
import { HorizonPick, ModelLedger, ModelTools, matches, rowKey } from "./model-rows.tsx";
import type { RowBand } from "./model-rows.tsx";
import { NoMatch, useFreshnessNote } from "./parts.tsx";
import { ProductPick, useProductLabels } from "./products.tsx";
import { Count, SheetPage, Tools } from "./sheet.tsx";
import { incompleteNote, useKbFacts } from "./site/data.tsx";
import { SystemMap } from "./system-map.tsx";
import { OverviewTab } from "./system-overview.tsx";

const CAPTIONS: Record<string, string> = {
  architecture:
    "The shaded band is the system being built. What it connects to sits either side, inside its boundary, and lists what crosses on each arrow. An arrow starts at the side that starts the exchange.",
  events:
    "Read left to right: an event or timer starts an agent or job, which emits the events to its right.",
  people: "Each user, the apps they use, and each app's screens.",
};

const draw = (map: string, graph: ModelGraph, filter: MapFilter, agents: boolean): MapModel =>
  map === "architecture"
    ? architectureMap(graph, filter, { agents })
    : map === "events"
      ? eventMap(graph, filter)
      : peopleMap(graph, filter);

function MapTab({
  filter,
  rows,
  picks,
  partial,
  foot,
}: {
  filter: MapFilter;
  rows: ModelRow[];
  picks: ReactNode;
  partial?: string;
  foot?: ReactNode;
}) {
  const graph = useModelGraph();
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const asked = MAPS.find((m) => m.value === params.map)?.value;
  const [agents, setAgents] = useState(true);
  // With none asked for, the first map that has something on it.
  const map = useMemo(
    () =>
      asked ??
      (graph.data &&
        MAPS.find((m) => draw(m.value, graph.data!, { includeUntagged: true }, true).count)
          ?.value) ??
      MAPS[0].value,
    [asked, graph.data],
  );
  const drawn = useMemo(
    () => graph.data && draw(map, graph.data, filter, agents),
    [graph.data, map, agents, filter.product, filter.horizon, filter.includeUntagged],
  );
  const rowOf = useMemo(() => new Map(rows.map((r) => [rowKey(r), r])), [rows]);
  // Everything the map draws, as rows: the connections first, by the two ends each joins.
  const bands = useMemo((): RowBand[] => {
    if (!graph.data || !drawn) return [];
    const row = (rec: MapRecord): ModelRow => ({
      kind: rec.kind,
      title: rec.title,
      ref: rec.ref,
      facts: [],
      products: rec.products ?? [],
      claims: null,
      nested: false,
      ...rowOf.get(rec.key),
    });
    const joins = map === "architecture" ? connectionsOf(graph.data, filter) : [];
    const joined = new Set(joins.map((c) => c.rec.key));
    const boxes = new Map(
      [
        ...drawn.regions.flatMap((r) => r.rec ?? []),
        ...drawn.nodes.flatMap((n) => [
          ...(n.rec ? [n.rec] : []),
          ...(n.rows ?? []).map((r) => r.rec),
        ]),
      ].map((r) => [r.key, r]),
    );
    const idle = map === "events" ? eventMap(graph.data, filter).idle : [];
    return [
      {
        id: "connection",
        title: "Connections",
        rows: joins
          .map((c) => ({
            ...row(c.rec),
            headline: `${c.from.title} to ${c.to.title}`,
            summary: undefined,
            facts: [c.carries, c.protocol].filter(Boolean).map((value) => ({ label: "", value })),
          }))
          .sort((a, b) => a.headline.localeCompare(b.headline)),
      },
      ...kindBands([...boxes.values()].filter((r) => !joined.has(r.key)).map(row)),
      { id: "idle", title: "Events nothing starts on or emits", rows: idle.map(row) },
    ];
  }, [graph.data, drawn, map, rowOf, filter.product, filter.horizon, filter.includeUntagged]);
  const notes = [
    partial,
    graph.data && incompleteNote(graph.data),
    filter.product &&
      graph.data &&
      [...graph.data.records.values()].some((row) => !row.products) &&
      "The map omits records whose product membership could not be read.",
  ].filter(Boolean);
  return (
    <ModelLedger
      key={map}
      label="System map"
      status={sectionStatus(graph)}
      partial={notes.join(" ") || undefined}
      bands={bands}
      foot={foot}
      answer={
        <Tools>
          <Segmented
            label="Map"
            value={map}
            onChange={(v: string) => setViewParams({ map: v, record: null })}
            options={MAPS}
          />
          {map === "architecture" && (
            <label className="ak-check">
              <input
                type="checkbox"
                checked={agents}
                onChange={(e) => setAgents(e.target.checked)}
              />{" "}
              Show agents
            </label>
          )}
          {picks}
          {drawn && <Count n={drawn.count} one="record drawn" many="records drawn" />}
        </Tools>
      }
      chart={(chosen, choose) =>
        drawn &&
        drawn.nodes.length > 0 && (
          <figure className="sm-figure">
            <SystemMap
              model={drawn}
              label={MAPS.find((m) => m.value === map)!.label}
              chosen={chosen}
              onOpen={choose}
            />
            <figcaption>{CAPTIONS[map]}</figcaption>
          </figure>
        )
      }
    >
      <Empty title="Nothing to draw">Nothing in the model for this map and filter yet.</Empty>
    </ModelLedger>
  );
}

/** Kinds System shows. Scope and intent live in Definition & delivery, follow-ups with them. */
const HERE = (kind: string) => !["scope", "follow-ups"].includes(lensOf(kind).id);
const SCOPE = (kind: string) => lensOf(kind).id === "scope";
const words = (v: unknown) => (typeof v === "string" ? v : "");
const ABOUT = "The product model: what the software is made of, and how it connects.";

function SystemBody({
  rows: every,
  includeUntagged,
  partial,
}: {
  rows: ModelRow[];
  includeUntagged: boolean;
  partial?: string;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const rows = useMemo(() => every.filter((r) => HERE(r.kind)), [every]);
  const product = words(params.product);
  const horizon = words(params.horizon);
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
        ]),
      ]
        .filter((p) => p && p !== "*")
        .sort(),
    [claims.data, every],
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
  const lens = lenses.find((l) => l.id === params.tab);
  const tab = lens?.id ?? (params.tab === "overview" ? "overview" : "map");
  const productPick = (
    <ProductPick
      products={products}
      value={product}
      onChange={(v) => setViewParams({ product: v, record: null })}
    />
  );
  const horizons = rows.some((r) => r.horizon) ? [...HORIZONS] : [];
  const note =
    [
      partial,
      unknown && "This product view omits records whose product membership could not be read.",
    ]
      .filter(Boolean)
      .join(" ") || undefined;
  const foot = scope > 0 && (
    <PageLink view="ao-kb.delivery" params={{ tab: "scope", ...(product ? { product } : {}) }}>
      {plural(scope, "scope record")} in Definition & delivery
    </PageLink>
  );
  const name = productLabel(labels, product);
  if (!modelled)
    return (
      <SheetPage title="System" about={ABOUT}>
        <Ledger label="System" columns={[]} answer={<Tools>{productPick}</Tools>}>
          <Empty title={`No product model for ${name} yet`}>
            <p>
              Its claims are in Knowledge. Nothing in artifacts/_assets/_model/ names this product.
            </p>
            <Ask
              label="Start a product model"
              shortcut={null}
              text={`/ao-kb:system-model start a product model for ${name} (${product}): draft its users, screens, flows and statuses from the claims tagged ${product}, in artifacts/_assets/_model/, tagging every row products: [${product}]. Write nothing until I confirm the draft.`}
            />
          </Empty>
        </Ledger>
      </SheetPage>
    );
  const mine = lens ? shown.filter((r) => lensOf(r.kind) === lens) : [];
  const find = words(params.find);
  const found = mine.filter((r) => matches(r, find));
  return (
    <SheetPage
      title="System"
      about={ABOUT}
      tabs={{
        label: "System perspective",
        value: tab,
        options: [
          { value: "map", label: "Map" },
          { value: "overview", label: "Overview" },
          ...lenses.map((l) => ({
            value: l.id,
            label: l.label,
            count: shown.filter((r) => lensOf(r.kind) === l).length,
          })),
        ],
        onChange: (t) => setViewParams({ tab: t === "map" ? null : t, record: null, find: null }),
      }}
    >
      {tab === "map" && (
        <MapTab
          filter={{ product, horizon, includeUntagged }}
          rows={every}
          partial={note}
          foot={foot}
          picks={
            <>
              <HorizonPick horizon={horizon} horizons={horizons} />
              {productPick}
            </>
          }
        />
      )}
      {tab === "overview" && (
        <OverviewTab
          rows={shown}
          all={every}
          product={product}
          includeUntagged={includeUntagged}
          partial={note}
          foot={foot}
          tools={
            (horizons.length > 0 || products.length > 1 || product) && (
              <Tools>
                <HorizonPick horizon={horizon} horizons={horizons} />
                {productPick}
              </Tools>
            )
          }
        />
      )}
      {lens && (
        <ModelLedger
          key={lens.id}
          label={lens.label}
          bands={kindBands(found)}
          status={{ status: "ready" }}
          partial={note}
          foot={foot}
          answer={
            <>
              {!find && <CitesAnswer rows={mine} />}
              <ModelTools
                rows={mine.length}
                find={find}
                picks={
                  <>
                    <HorizonPick horizon={horizon} horizons={horizons} />
                    {productPick}
                  </>
                }
                count={(find || horizon) && <Count n={found.length} one="record" />}
              />
            </>
          }
        >
          {find ? (
            <NoMatch what="records" />
          ) : (
            <Empty title={`No ${lens.label.toLowerCase()} here`}>
              No record of this perspective is due {horizon || "in this product"}.
            </Empty>
          )}
        </ModelLedger>
      )}
    </SheetPage>
  );
}

export default function System() {
  const model = useModel(),
    facts = useKbFacts(),
    { product } = useViewParams(),
    freshness = useFreshnessNote(),
    markReady = useMarkReady();
  useEffect(() => {
    if (model.data && (!product || !facts.isPending)) markReady();
  }, [model.data, product, facts.isPending, markReady]);
  const status = product ? sectionStatus(model, facts) : sectionStatus(model);
  const data = status.status === "ready" ? model.data : undefined;
  if (data?.rows.length)
    return (
      <SystemBody
        rows={data.rows}
        includeUntagged={facts.data?.includeUntagged === true}
        partial={[incompleteNote(data), freshness].filter(Boolean).join(" ") || undefined}
      />
    );
  return (
    <SheetPage title="System" about={ABOUT}>
      <Ledger label="System" what="the product model" status={status} columns={[]}>
        {data &&
          (data.ready ? (
            <Empty title="No system is modelled yet">
              <p>
                Users, screens, agents, records and how they connect are drawn here once an agent
                has modelled them under artifacts/_assets/_model/.
              </p>
              <Ask
                label="Start a product model"
                shortcut={null}
                text="/ao-kb:system-model start a product model: draft its users, screens, flows and statuses from the claims, in artifacts/_assets/_model/. Write nothing until I confirm the draft."
              />
            </Empty>
          ) : (
            <Empty title="The model cannot be read yet">
              Product model bindings are not ready, so no model records can be read.
            </Empty>
          ))}
      </Ledger>
    </SheetPage>
  );
}
