// Definition & delivery: what is in scope and when, whether the project can move to the next
// phase, which deliverables exist, the follow-ups people owe, and the briefings an agent writes.
// The view writes nothing: every action is a request for an agent.
import { useEffect, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Ledger,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewConfiguration,
  useViewParams,
} from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import { useModel } from "./lib/lenses.ts";
import { inProduct } from "./lib/decisions.ts";
import { deliverables, uniq } from "./lib/delivery.ts";
import { incompleteNote, useKbFacts, useResolve, useSite } from "./site/data.tsx";
import { ProductPick, useProductLabels } from "./products.tsx";
import { isOpen, isOverdue } from "./model-rows.tsx";
import { useFreshnessNote } from "./parts.tsx";
import { PageHead } from "./sheet.tsx";
import { modelRows } from "./names.tsx";
import { readDelivery, scopeRows } from "./delivery-parts.tsx";
import type { Data, K, ScopeConfig } from "./delivery-parts.tsx";
import { ScopeTab } from "./delivery-scope.tsx";
import { ReadinessTab, standing } from "./delivery-readiness.tsx";
import { DeliverablesTab } from "./delivery-deliverables.tsx";
import { FollowUpsTab } from "./delivery-follow-ups.tsx";
import { BriefingsTab } from "./delivery-briefings.tsx";

const TITLE = "Definition & delivery";
const ABOUT = "What is in scope and when, whether the project can move on, and what is owed.";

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
  const params = useViewParams(),
    { setViewParams } = usePageNavigation(),
    labels = useProductLabels(),
    freshness = useFreshnessNote();
  const product = typeof params.product === "string" ? params.product : "";
  const resolve = useResolve(site);
  const model = modelQuery.data?.rows,
    kinds = modelQuery.data?.kinds;
  const followUps = (model ?? []).filter(
    (r) =>
      r.kind === "follow-up" &&
      inProduct(r.productUnknown ? undefined : r.products, product, includeUntagged),
  );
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
  const overdue = open.filter(isOverdue).length;
  const asked = String(params.tab ?? "");
  // A KB with no follow-up kind has nothing to owe, so the tab is left out.
  const owed = !kinds || kinds.has("follow-up");
  const ids = owed ? TAB_IDS : TAB_IDS.filter((t) => t !== "followups");
  const { now } = standing(d);
  // With no tab asked for, open on the first tab that has something in it.
  const filled: Record<string, boolean> = {
    scope: capabilities.length > 0,
    readiness: !!now,
    deliverables: made.length > 0,
    followups: followUps.length > 0,
  };
  const first = ids.find((id) => filled[id]) ?? "scope";
  const tab = ids.includes(TAB_ALIAS[asked] ?? asked) ? (TAB_ALIAS[asked] ?? asked) : first;
  const rowOf = useMemo(() => modelRows(model), [model]);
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
  const k: K = {
    site,
    d,
    product,
    includeUntagged,
    rowOf,
    pathOf: (target) => {
      if (site.byPath.has(target)) return target;
      return site.byPath.has(`${target}.md`) ? `${target}.md` : resolve?.(target);
    },
    status: sectionStatus(modelQuery),
    partial:
      [
        ...[site, modelQuery.data, d].map((read) => read && incompleteNote(read)),
        freshness,
        product &&
          d.unknownProducts > 0 &&
          "This scope omits records whose product membership could not be read.",
      ]
        .filter(Boolean)
        .join(" ") || undefined,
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
          label: "Definition and delivery perspective",
          value: tab,
          onChange: (t) => setViewParams({ tab: t === first ? null : t, item: null }),
          options: [
            { value: "scope", label: "Scope & horizons", count: capabilities.length || undefined },
            { value: "readiness", label: "Readiness" },
            { value: "deliverables", label: "Deliverables", count: made.length || undefined },
            ...(owed
              ? [
                  {
                    value: "followups",
                    label: "Follow-ups",
                    count: model ? open.length : undefined,
                  },
                ]
              : []),
            { value: "briefings", label: "Briefings" },
          ],
        }}
      />
      {tab === "readiness" ? (
        <ReadinessTab k={k} />
      ) : tab === "deliverables" ? (
        <DeliverablesTab k={k} />
      ) : tab === "followups" ? (
        <FollowUpsTab k={k} rows={followUps} />
      ) : tab === "scope" ? (
        <ScopeTab k={k} model={model ?? []} />
      ) : (
        <BriefingsTab k={k} overdue={overdue} />
      )}
    </>
  );
}

export default function Delivery() {
  const config = (useViewConfiguration() ?? {}) as ScopeConfig;
  const { query, site } = useSite(),
    facts = useKbFacts(),
    delivery = useQuery({
      queryKey: [
        "ao-kb",
        "delivery",
        config.scopeSource ?? "",
        config.scopeSection ?? "",
        facts.data?.knowledgeOwners,
      ],
      queryFn: () => readDelivery(config, facts.data?.knowledgeOwners),
      enabled: !facts.isPending,
    }),
    model = useModel(),
    { product } = useViewParams(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && delivery.data && (!product || !facts.isPending)) markReady();
  }, [site, delivery.data, product, facts.isPending, markReady]);
  const status = product ? sectionStatus(query, delivery, facts) : sectionStatus(query, delivery);
  return (
    <main className="ak-sheet">
      {status.status === "ready" && site && delivery.data ? (
        <Body
          site={site}
          d={delivery.data}
          includeUntagged={facts.data?.includeUntagged === true}
          modelQuery={model}
        />
      ) : (
        <>
          <PageHead title={TITLE} about={ABOUT} />
          <Ledger
            label={TITLE}
            what="definition and delivery"
            columns={[{ label: "In scope" }]}
            status={status}
          />
        </>
      )}
    </main>
  );
}
