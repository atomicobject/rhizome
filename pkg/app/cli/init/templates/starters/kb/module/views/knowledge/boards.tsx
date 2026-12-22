// Boards (SPEC-0145 US7): an overview of the KB's areas on a pan-and-zoom canvas. Each area's
// board holds its child areas and concepts in miniature, down to one chip per claim; connectors
// join areas that share claims, and stickies carry their findings. Opening a board zooms into
// it, where its claims, typed lenses and findings get the room, then into a concept's claims.
import { useEffect } from "react";
import {
  SectionBody,
  sectionStatus,
  setViewParams,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { BoardScreen } from "./boards/board.tsx";
import { CanvasPage, NoAreas } from "./canvas-page.tsx";
import type { CanvasProps } from "./canvas-page.tsx";
import { productLabel } from "./lib/decisions.ts";
import { ProductPick, useProductLabels } from "./products.tsx";
import { Tools } from "./sheet.tsx";
import { DOT_CAP, useVaultOutline } from "./vault/data.ts";

export default function Boards({
  head = { title: "Boards", about: "Read the findings and evidence for each area." },
}: CanvasProps) {
  const params = useViewParams();
  const product = String(params.product ?? "");
  const outline = useVaultOutline(product);
  const labels = useProductLabels();
  const markReady = useMarkReady();
  useEffect(() => {
    if (outline.data || outline.error) markReady();
  }, [outline.data, outline.error, markReady]);
  // `dots` caps the claims drawn one by one; past it boards show grouped counts.
  const dots = Number.parseInt(String(params.dots ?? ""), 10);
  const data = outline.data;
  const only = product || (data?.products.length === 1 ? data.products[0] : "");
  const choose = (data?.products.length ?? 0) > 1 || !!product;

  return (
    <CanvasPage className="kbb-page" {...head}>
      {data && choose && (
        <Tools>
          <ProductPick
            products={data.products}
            value={product}
            onChange={(v) => setViewParams({ product: v })}
          />
        </Tools>
      )}
      <SectionBody status={sectionStatus(outline)} what="the boards">
        {() =>
          data &&
          (data.areas.length ? (
            <BoardScreen
              outline={data}
              path={String(params.board ?? "")}
              productTitle={only ? productLabel(labels, only) : ""}
              cap={Number.isFinite(dots) && dots >= 0 ? dots : DOT_CAP}
            />
          ) : (
            <NoAreas canvas="Boards" filtered={!!product} />
          ))
        }
      </SectionBody>
    </CanvasPage>
  );
}
