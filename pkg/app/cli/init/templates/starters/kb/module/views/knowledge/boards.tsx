// Boards (SPEC-0145 US7): an overview of the KB's areas on a pan-and-zoom canvas. Each area's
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
import { plural, shortDate } from "./boards/model.ts";
import { BoardScreen } from "./boards/board.tsx";
import { productLabel } from "./lib/decisions.ts";
import { DOT_CAP, useVaultOutline } from "./vault/data.ts";
import "./knowledge.css";

function NoAreas({ filtered }: { filtered: boolean }) {
  return (
    <div className="kbb-empty">
      <h2>{filtered ? "No areas for this product" : "No areas yet"}</h2>
      <p>
        {filtered
          ? "Choose All to see areas across products."
          : "Ask your agent to use the kb skill to propose areas for the concepts in this knowledge base."}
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
    if (outline.data || outline.error) markReady();
  }, [outline.data, outline.error, markReady]);
  // `dots` caps the claims drawn one by one; past it boards show grouped counts.
  const dots = Number.parseInt(String(params.dots ?? ""), 10);
  const data = outline.data;
  const only = product || (data?.products.length === 1 ? data.products[0] : "");
  const latest = data?.sources.reduce((day, source) => {
    const date = source.date?.slice(0, 10) ?? "";
    return date > day ? date : day;
  }, "");
  const { full } = useFullWindow();
  const choose = (data?.products.length ?? 0) > 1;

  return (
    <main className="ak-page kbb-page" data-full={full || undefined}>
      {(!full || choose) && (
        <div className="kbb-bar">
          {!full && (
            <AreaHeader title="Boards">
              {data &&
                data.areas.length > 0 &&
                [
                  plural(data.concepts.length, "concept"),
                  plural(data.total, "claim"),
                  plural(data.sources.length, "source"),
                  latest && `Latest source ${shortDate(latest, new Date())}`,
                ]
                  .filter(Boolean)
                  .join(" · ")}
            </AreaHeader>
          )}
          {data && (
            <ProductFilter
              products={data.products}
              value={product}
              onChange={(v) => setViewParams({ product: v || null })}
            />
          )}
        </div>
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
            <NoAreas filtered={!!product && choose} />
          ))
        }
      </SectionBody>
    </main>
  );
}
