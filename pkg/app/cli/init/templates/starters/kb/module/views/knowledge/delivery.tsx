// Definition & delivery: what is in scope and when, whether the project can move to the next
// phase, which deliverables exist, the follow-ups people owe, and the briefings an agent writes.
// The view writes nothing: every action is a request for an agent, sent to chat or copied.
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
import { modelDeclared, useModel } from "./lib/lenses.ts";
import { useModelBindings } from "./data.tsx";
import { bucketOf, isOpen } from "./lib/follow-ups.ts";
import { inProduct, productLabel, slugOf } from "./lib/decisions.ts";
import { deliverables, uniq } from "./lib/delivery.ts";
import { incompleteNote, useKbFacts, useSite } from "./site/data.tsx";
import { useProductLabels } from "./area-tabs.tsx";
import { useFollowUps } from "./follow-ups.tsx";
import { ChatTray } from "./chat-action.tsx";
import { useFreshnessNote } from "./parts.tsx";
import { PageHead, Pick } from "./sheet.tsx";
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
  declared,
  includeUntagged,
}: {
  site: Site;
  includeUntagged: boolean;
  d: Data;
  declared: boolean | null;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation(),
    labels = useProductLabels(),
    freshness = useFreshnessNote();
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
  const modelQuery = useModel(
    declared,
    tab === "scope" || tab === "briefings" ? "full" : "products",
  );
  const model = modelQuery.data?.rows;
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
  const status = sectionStatus(tab === "followups" ? fu.query : modelQuery);
  const k: K = {
    site,
    d,
    product,
    includeUntagged,
    rowOf,
    pathOf: (target) => {
      if (site.byPath.has(target)) return target;
      return site.byPath.has(`${target}.md`) ? `${target}.md` : stems.get(slugOf(target));
    },
    status,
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
    products:
      products.length > 1 ? (
        <Pick
          label="Product"
          all="All products"
          clear="the product filter"
          value={product}
          options={products.map((p) => ({ value: p, label: productLabel(labels, p) }))}
          onChange={(v) => setViewParams({ product: v })}
        />
      ) : undefined,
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
                    count: fu.list ? open.length : undefined,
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
        <FollowUpsTab k={k} list={followUps} today={fu.today} />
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
        "kb",
        "delivery",
        config.scopeSource ?? "",
        config.scopeSection ?? "",
        facts.data?.knowledgeOwners,
      ],
      queryFn: () => readDelivery(config, facts.data?.knowledgeOwners),
      enabled: !facts.isPending,
    }),
    bindings = useModelBindings(),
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
          declared={modelDeclared(bindings)}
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
      <ChatTray />
    </main>
  );
}
