// Atlas (SPEC-0145 US6): the KB as a map. Top-level areas are regions, child areas sub-regions,
// concepts cities sized by live member counts, and confidence the ground they stand on. Built on
// the one vault outline read; claims are fetched only for a selected place.
import { useEffect, useMemo } from "react";
import {
  SectionBody,
  sectionStatus,
  setViewParams,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import type { VaultOutline } from "./vault/model.ts";
import { useVaultOutline } from "./vault/data.ts";
import { AreaHeader, ProductFilter } from "./area-tabs.tsx";
import { buildAtlas, type Atlas } from "./atlas/layout.ts";
import { allTime, isMonth, isText, monthLabel, plural, type TimeWindow } from "./atlas/lens.ts";
import { Legend, type Crumb } from "./atlas/chrome.tsx";
import { AtlasMap } from "./atlas/map.tsx";
import { AtlasPanel } from "./atlas/panel.tsx";
import type { Selection } from "./atlas/view.ts";
import "./knowledge.css";
import "./atlas/style.css";

/** The trail to a selection: the whole atlas, each enclosing area, then the city. */
function trailFor(atlas: Atlas, sel: Selection): Crumb[] {
  const city = sel?.kind === "city" ? atlas.cityById.get(sel.id) : undefined;
  const chain = [];

  for (
    let id = city ? city.homeId : sel?.id;
    id && atlas.byId.has(id);
    id = atlas.byId.get(id)!.parentId ?? undefined
  )
    chain.unshift(atlas.byId.get(id)!);

  return [
    { label: "The whole atlas", sel: null },
    ...chain.map((t) => ({
      label: t.area?.title ?? "Not in any area",
      sel: t.area ? { kind: "area" as const, id: t.id } : null,
    })),
    ...(city ? [{ label: city.concept.title, sel }] : []),
  ];
}

function TimeLens({ months, lens }: { months: string[]; lens: TimeWindow }) {
  if (months.length < 2) return null;

  return (
    <div className="atlas-lens" role="group" aria-label="Time lens">
      <label>
        From
        <select
          value={lens.from ?? ""}
          onChange={(e) => setViewParams({ from: e.target.value || null })}
        >
          <option value="">The start</option>
          {months
            .filter((m) => !lens.to || m <= lens.to)
            .map((m) => (
              <option key={m} value={m}>
                {monthLabel(m)}
              </option>
            ))}
        </select>
      </label>
      <label>
        To
        <select
          value={lens.to ?? ""}
          onChange={(e) => setViewParams({ to: e.target.value || null })}
        >
          <option value="">Now</option>
          {months
            .filter((m) => !lens.from || m >= lens.from)
            .map((m) => (
              <option key={m} value={m}>
                {monthLabel(m)}
              </option>
            ))}
        </select>
      </label>
      {!allTime(lens) && (
        <button
          type="button"
          className="rz-text-button"
          onClick={() => setViewParams({ from: null, to: null })}
        >
          All time
        </button>
      )}
    </div>
  );
}

function AtlasBody({ outline, product }: { outline: VaultOutline; product: string }) {
  const params = useViewParams();
  const atlas = useMemo(() => buildAtlas(outline), [outline]);

  const from = isMonth(params.from) ? params.from : null,
    to = isMonth(params.to) ? params.to : null;

  const lens = useMemo(() => ({ from, to }), [from, to]);

  const concept = isText(params.concept) ? params.concept : "",
    area = isText(params.area) ? params.area : "";

  const sel = useMemo<Selection>(
    () =>
      atlas.cityById.has(concept)
        ? { kind: "city", id: concept }
        : atlas.byId.get(area)?.area
          ? { kind: "area", id: area }
          : null,
    [atlas, concept, area],
  );

  const select = (s: Selection) =>
    setViewParams({
      area: s?.kind === "area" ? s.id : null,
      concept: s?.kind === "city" ? s.id : null,
    });

  const filter = (
    <ProductFilter
      products={outline.products}
      value={product}
      onChange={(v) => setViewParams({ product: v || null })}
    />
  );

  if (!outline.areas.length)
    return (
      <>
        <div className="ak-filters">{filter}</div>
        <div className="atlas-empty">
          {product ? (
            <p>
              No area covers this product yet, so there is nothing to map. Choose All to see every
              area.
            </p>
          ) : (
            <>
              <p>
                <b>This KB has no areas yet, so there is nothing to map.</b> Areas are the regions
                of the atlas: about five or six notes under <code>areas/</code>, each linking the
                concepts it covers and naming its domain tags. Child areas become sub-regions.
              </p>
              <p>
                The Areas reference in the kb skill explains how to write them and what an agent may
                change.
              </p>
            </>
          )}
        </div>
      </>
    );

  return (
    <>
      <div className="ak-filters atlas-controls">
        {filter}
        <TimeLens months={outline.months} lens={lens} />
      </div>
      <div className="atlas-body">
        <div className="atlas-mapcol">
          <AtlasMap
            atlas={atlas}
            lens={lens}
            sel={sel}
            trail={trailFor(atlas, sel)}
            onSelect={select}
          />
          <Legend />
        </div>
        <AtlasPanel atlas={atlas} outline={outline} sel={sel} lens={lens} onSelect={select} />
      </div>
    </>
  );
}

export default function AtlasView() {
  const params = useViewParams();
  const product = isText(params.product) ? params.product : "";
  const outline = useVaultOutline(product);
  const markReady = useMarkReady();
  useEffect(() => {
    if (outline.data || outline.error) markReady();
  }, [outline.data, outline.error, markReady]);
  const o = outline.data;

  return (
    <main className="ak-page atlas">
      <AreaHeader title="Atlas">
        {o
          ? `${plural(o.total, "claim")} across ${plural(o.areas.length, "area")} and ${plural(o.concepts.length, "concept")}. Regions are areas, cities are concepts, and the ground is how sure the KB is.`
          : "The KB as a map: regions are areas, cities are concepts, and the ground is how sure the KB is."}
      </AreaHeader>
      <SectionBody status={sectionStatus(outline)} what="the atlas">
        {() => o && <AtlasBody outline={o} product={product} />}
      </SectionBody>
    </main>
  );
}
