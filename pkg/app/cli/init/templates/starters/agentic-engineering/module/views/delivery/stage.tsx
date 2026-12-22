// Old stage pages, kept one release as hidden aliases (SPEC-0143 D2). Each renders the area and
// tab that replaced its stage: Shaping and Contracts → Specs › All specs, Ready → Specs › Ready stories,
// Planned and Active → Work › In flight, History → Work › Shipped, Review → Upkeep › Settle.
// Each alias declares every param the areas it renders set, so their links work from a bookmark.
import type { ComponentType } from "react";
import { useViewConfiguration, useViewParams } from "@rhizome/kit";
import Home from "./home.tsx";
import SpecsArea from "./specs.tsx";
import UpkeepArea from "./upkeep.tsx";
import WorkArea from "./work.tsx";
import { AliasTab } from "./parts.tsx";

const TO: Record<string, [ComponentType, string]> = {
  shaping: [SpecsArea, "ledger"],
  contracts: [SpecsArea, "ledger"],
  ready: [SpecsArea, "next"],
  planned: [WorkArea, "inflight"],
  active: [WorkArea, "inflight"],
  history: [WorkArea, "shipped"],
  review: [UpkeepArea, "settle"],
};

export default function Stage() {
  const params = useViewParams();
  const configured = useViewConfiguration() as { stage?: unknown } | undefined;
  const stage = String(params.stage ?? configured?.stage ?? "");
  const [Area, tab] = TO[stage] ?? [Home, ""];
  return (
    <AliasTab.Provider value={tab || undefined}>
      <Area />
    </AliasTab.Provider>
  );
}
