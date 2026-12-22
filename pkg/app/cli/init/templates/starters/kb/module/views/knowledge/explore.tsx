// Explore: the knowledge base as four canvases, one per tab. The tabs share a place, so changing
// tabs opens the next canvas on the area or topic the last one showed.
import { lazy, Suspense, useEffect, useState } from "react";
import { usePageNavigation, useViewParams } from "@rhizome/kit";
import { CanvasPage } from "./canvas-page.tsx";
import { changeMode } from "./lib/explore.ts";
import { useVaultOutline } from "./vault/data.ts";
import Boards from "./boards.tsx";

const modes = [
  {
    value: "boards",
    label: "Boards",
    about: "Read the findings and evidence for each area.",
    page: Boards,
  },
  {
    value: "atlas",
    label: "Atlas",
    about: "See how topics connect across areas.",
    page: lazy(() => import("./atlas.tsx")),
  },
  {
    value: "strata",
    label: "Strata",
    about: "Follow the sources over time.",
    page: lazy(() => import("./strata.tsx")),
  },
  {
    value: "structure",
    label: "Structure",
    about: "Inspect how topics and claims are grouped.",
    page: lazy(() => import("./structure.tsx")),
  },
];

export default function Explore() {
  const params = useViewParams();
  const { data: outline, isPending } = useVaultOutline(String(params.product ?? ""));
  const { setViewParams } = usePageNavigation();
  const { value, about, page: Page } = modes.find((m) => m.value === params.mode) ?? modes[0];
  const [request, setRequest] = useState<{ mode: string; from: typeof params }>();

  useEffect(() => {
    if (!request) return;
    if (request.from === params) {
      if (value === "boards" && params.board && isPending) return;
      setViewParams(changeMode(params, request.mode, outline));
    }
    setRequest(undefined);
  }, [request, params, value, isPending, outline, setViewParams]);

  const head = {
    title: "Explore",
    about,
    tabs: {
      label: "Explore the knowledge base",
      value,
      options: modes.map((m) => ({ value: m.value, label: m.label })),
      onChange: (mode: string) => setRequest(mode === value ? undefined : { mode, from: params }),
    },
  };
  return (
    <Suspense
      fallback={
        <CanvasPage className="kx-opening" {...head}>
          <p role="status">Opening {value}…</p>
        </CanvasPage>
      }
    >
      <Page head={head} />
    </Suspense>
  );
}
