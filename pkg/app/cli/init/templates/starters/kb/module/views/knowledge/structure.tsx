// Structure (SPEC-0145 US9): the KB as a circle pack. Areas contain child areas and concepts,
// concepts contain kind groups, all sized by live distinct member counts, with an "Unfiled"
// circle for claims in no area. Clicking a circle zooms into it; the side panel describes it.
import { useEffect, useMemo } from "react";
import {
  SectionBody,
  sectionStatus,
  setViewParams,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { AreaHeader, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import { productLabel } from "./lib/decisions.ts";
import { plural } from "./lib/labels.ts";
import { useVaultOutline } from "./vault/data.ts";
import type { VaultOutline } from "./vault/model.ts";
import { Panel } from "./structure/panel.tsx";
import { Stage } from "./structure/stage.tsx";
import { ancestors, buildTree, type StructNode } from "./structure/tree.ts";
import "./knowledge.css";
import "./structure/style.css";

type Params = { product?: string; focus?: string };

function Header({ outline }: { outline: VaultOutline }) {
  const labels = useProductLabels();

  return (
    <AreaHeader title="Structure">
      {plural(outline.total, "claim")} in {plural(outline.areas.length, "area")} and{" "}
      {plural(outline.concepts.length, "concept")}
      {outline.product ? ` for ${productLabel(labels, outline.product)}` : ""}
      {outline.unfiled ? `; ${outline.unfiled.toLocaleString()} unfiled` : ""}.
    </AreaHeader>
  );
}

function Crumbs({ focus, onFocus }: { focus: StructNode; onFocus: (n: StructNode) => void }) {
  const path = ancestors(focus);

  return (
    <nav className="ks-crumbs" aria-label="Zoom path">
      {path.map((n, i) => (
        <span key={n.id}>
          {i > 0 && <span aria-hidden="true"> › </span>}
          {n === focus ? (
            <span aria-current="location">{n.title}</span>
          ) : (
            <button type="button" className="rz-text-button" onClick={() => onFocus(n)}>
              {n.title}
            </button>
          )}
        </span>
      ))}
      {focus.parent && (
        <button type="button" className="ks-up" onClick={() => onFocus(focus.parent!)}>
          Up <kbd>Esc</kbd>
        </button>
      )}
    </nav>
  );
}

function StructureBody({ outline, focusId }: { outline: VaultOutline; focusId: string }) {
  const { root, nodes } = useMemo(() => buildTree(outline), [outline]);
  const focus = nodes.get(focusId) ?? root;
  const onFocus = (n: StructNode) => setViewParams({ focus: n.id || null });

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      const typing =
        e.target instanceof Element &&
        e.target.closest("input, textarea, select, [contenteditable]");

      if (e.key === "Escape" && !typing && focus.parent)
        setViewParams({ focus: focus.parent.id || null });
    };

    window.addEventListener("keydown", key);

    return () => window.removeEventListener("keydown", key);
  }, [focus]);

  if (!outline.areas.length) {
    return (
      <section className="ks-empty">
        <h2>No areas yet</h2>
        <p>
          Structure draws the KB as nested circles: areas, their child areas and concepts, and the
          kinds of claims inside them. It needs Area notes to start. Add the first few, one per
          broad region of the KB, following the Areas reference in the kb skill.
        </p>
        {outline.total > 0 && (
          <p className="ks-muted">{plural(outline.total, "claim")} are waiting to be filed.</p>
        )}
      </section>
    );
  }

  return (
    <>
      <Crumbs focus={focus} onFocus={onFocus} />
      <div className="ks-layout">
        <Stage focus={focus} onFocus={onFocus} />
        <Panel node={focus} outline={outline} nodes={nodes} onFocus={onFocus} />
      </div>
      <p className="ak-footnote">
        Circle area follows distinct claims. A concept linked from several areas is drawn once, in
        the deepest of them, and its panel names the others.
      </p>
    </>
  );
}

export default function Structure() {
  const params = useViewParams<Params>();
  const product = params.product ?? "";
  const outline = useVaultOutline(product);
  const markReady = useMarkReady();
  useEffect(() => {
    if (outline.data) markReady();
  }, [outline.data, markReady]);

  return (
    <main className="ak-page ks-page">
      <SectionBody status={sectionStatus(outline)} what="the KB's structure">
        {() =>
          outline.data && (
            <>
              <Header outline={outline.data} />
              <ProductFilter
                products={outline.data.products}
                value={product}
                onChange={(v) => setViewParams({ product: v || null, focus: null })}
              />
              <StructureBody outline={outline.data} focusId={params.focus ?? ""} />
            </>
          )
        }
      </SectionBody>
    </main>
  );
}
