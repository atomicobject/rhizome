import { lazy, Suspense, useEffect, useState } from "react";
import { useFullWindow, usePageNavigation, useViewHeader, useViewParams } from "@rhizome/kit";
import { AreaTabs } from "./area-tabs.tsx";
import { changeMode } from "./lib/explore.ts";
import { useVaultOutline } from "./vault/data.ts";
import Boards from "./boards.tsx";
import "./explore.css";

const modes = [
  {
    value: "boards",
    label: "Boards",
    description: "Read the findings and evidence for each area.",
    page: Boards,
  },
  {
    value: "atlas",
    label: "Atlas",
    description: "See how topics connect across areas.",
    page: lazy(() => import("./atlas.tsx")),
  },
  {
    value: "strata",
    label: "Strata",
    description: "Follow the sources over time.",
    page: lazy(() => import("./strata.tsx")),
  },
  {
    value: "structure",
    label: "Structure",
    description: "Inspect how topics and claims are grouped.",
    page: lazy(() => import("./structure.tsx")),
  },
];

export default function Explore() {
  const params = useViewParams();
  const { data: outline, isPending } = useVaultOutline(String(params.product ?? ""));
  const { setViewParams } = usePageNavigation();
  const { full } = useFullWindow();
  const { shown } = useViewHeader(null);
  const { value, description, page: Page } = modes.find((m) => m.value === params.mode) ?? modes[0];
  const [request, setRequest] = useState<{ mode: string; from: typeof params }>();

  useEffect(() => {
    if (!request) return;
    if (request.from === params) {
      if (value === "boards" && params.board && isPending) return;
      setViewParams(changeMode(params, request.mode, outline));
    }
    setRequest(undefined);
  }, [request, params, value, isPending, outline, setViewParams]);

  return (
    <div className="kx-explore" data-full={full || undefined}>
      {!full && (
        <header className="kx-explore-heading">
          <h1 className={shown ? "sr-only" : undefined}>Explore</h1>
          <AreaTabs
            label="Explore the knowledge base"
            value={value}
            options={modes}
            onChange={(mode) => setRequest(mode === value ? undefined : { mode, from: params })}
          />
          <span>{description}</span>
        </header>
      )}
      <Suspense fallback={<div className="kx-loading">Opening {value}…</div>}>
        <Page />
      </Suspense>
    </div>
  );
}
