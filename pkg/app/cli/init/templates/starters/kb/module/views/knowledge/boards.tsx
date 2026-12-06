// Boards (SPEC-0145 US7): zoom from a board of the KB's areas into an area's board, where its
// sub-areas and concepts are cards and its claims show through typed lenses, then into a
// concept's claims. Every board fits one screen; past that its cards fold into groups.
import { useEffect } from "react";
import {
  SectionBody,
  sectionStatus,
  setViewParams,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { AreaHeader, ProductFilter } from "./area-tabs.tsx";
import { BoardScreen } from "./boards/board.tsx";
import { useVaultOutline } from "./vault/data.ts";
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
  const markReady = useMarkReady();
  useEffect(() => {
    if (outline.data) markReady();
  }, [outline.data, markReady]);

  return (
    <main className="ak-page kbb-page">
      <AreaHeader title="Boards">
        Zoom from the areas of the knowledge base into their concepts and claims.
      </AreaHeader>
      <SectionBody status={sectionStatus(outline)} what="the boards">
        {() =>
          outline.data && (
            <>
              <ProductFilter
                products={outline.data.products}
                value={product}
                onChange={(v) => setViewParams({ product: v || null })}
              />
              {outline.data.areas.length ? (
                <BoardScreen outline={outline.data} path={String(params.board ?? "")} />
              ) : (
                <NoAreas />
              )}
            </>
          )
        }
      </SectionBody>
    </main>
  );
}
