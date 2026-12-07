// Boards (SPEC-0145 US7): a corkboard of the KB's areas on a pan-and-zoom canvas. Each area's
// board holds its child areas and concepts in miniature, down to one chip per claim; connectors
// join areas that share claims, and stickies carry their findings. Opening a board zooms into
// it, where its claims, typed lenses and findings get the room, then into a concept's claims.
import { useEffect } from "react";
import {
  SectionBody,
  sectionStatus,
  setViewParams,
  useFullWindow,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { AreaHeader, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import { BoardScreen } from "./boards/board.tsx";
import { productLabel } from "./lib/decisions.ts";
import { DOT_CAP, useVaultOutline } from "./vault/data.ts";
import "./knowledge.css";

function NoAreas() {
  return (
    <div className="kbb-empty">
      <h2>No areas yet</h2>
      <p>
        Boards start from Area notes: about five or six regions of the knowledge base, each a note
        under <code>areas/</code> that links the concepts it covers and names its domain tags. Ask
        your agent to use the kb skill&apos;s Areas reference to propose the first ones. A person
        decides which areas exist; agents keep their summaries current.
      </p>
    </div>
  );
}

export default function Boards() {
  const params = useViewParams();
  const product = String(params.product ?? "");
  const outline = useVaultOutline(product);
  const labels = useProductLabels();
  const markReady = useMarkReady();
  useEffect(() => {
    if (outline.data) markReady();
  }, [outline.data, markReady]);
  // `dots` caps the claims drawn one by one; past it boards show grouped counts.
  const dots = Number.parseInt(String(params.dots ?? ""), 10);
  const only = product || (outline.data?.products.length === 1 ? outline.data.products[0] : "");
  // In the whole window the board's own title says where the reader is; only a product choice,
  // when there is one, stays above it.
  const { full } = useFullWindow();
  const choose = (outline.data?.products.length ?? 0) > 1;

  return (
    <main className="ak-page kbb-page" data-full={full || undefined}>
      {(!full || choose) && (
        <div className="kbb-bar">
          {!full && <AreaHeader title="Boards" />}
          {outline.data && (
            <ProductFilter
              products={outline.data.products}
              value={product}
              onChange={(v) => setViewParams({ product: v || null })}
            />
          )}
        </div>
      )}
      <SectionBody status={sectionStatus(outline)} what="the boards">
        {() =>
          outline.data &&
          (outline.data.areas.length ? (
            <BoardScreen
              outline={outline.data}
              path={String(params.board ?? "")}
              title={only ? productLabel(labels, only) : "The knowledge base"}
              cap={Number.isFinite(dots) && dots >= 0 ? dots : DOT_CAP}
            />
          ) : (
            <NoAreas />
          ))
        }
      </SectionBody>
    </main>
  );
}
