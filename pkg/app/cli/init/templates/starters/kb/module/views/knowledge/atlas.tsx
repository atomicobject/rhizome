// Atlas (SPEC-0145 US6, US11): the KB as a map that fills its pane. Top-level areas are regions
// sized by their claims, child areas sub-regions, concepts cities, and confidence the ground
// they stand on. Built on the one vault outline read; when the KB holds few enough claims
// (`useClaimDots` complete) each one is a mark. Past the cap the world is drawn at a smaller
// scale, so there is further to zoom, its marks are a sample (one for every so many claims),
// and the place the camera comes to rest in loads its own claims.
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import {
  SectionBody,
  getViewInvocation,
  sectionStatus,
  setViewParams,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import type { VaultOutline } from "./vault/model.ts";
import { DOT_CAP, useClaimDots, useVaultOutline } from "./vault/data.ts";
import { productLabel } from "./lib/decisions.ts";
import { AreaHeader, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import { clamp } from "./atlas/geometry.ts";
import { buildAtlas, sheetFor, type Atlas } from "./atlas/layout.ts";
import {
  activity,
  dateOf,
  highways,
  holds,
  onlyFor,
  placeClaims,
  type Scope,
  type Street,
} from "./atlas/claims.ts";
import { useWild } from "./atlas/ground.ts";
import { perFor, sampleClaims } from "./atlas/sample.ts";
import {
  allTime,
  isMonth,
  isText,
  monthLabel,
  plural,
  type Rect,
  type TimeWindow,
} from "./atlas/lens.ts";
import { AtlasMap } from "./atlas/map.tsx";
import { AtlasPanel } from "./atlas/panel.tsx";
import { lensFor, splitOf } from "./atlas/neighborhoods.ts";
import { useCityNeighborhoods, type NbState } from "./atlas/nbhd-panel.tsx";
import { useSize, type Crumb, type Pad, type Selection } from "./atlas/view.ts";
import "./knowledge.css";
import "./atlas/style.css";

/** The trail to a selection: the whole atlas, each enclosing area, the city, then the claim. */
function trailFor(atlas: Atlas, sel: Selection, street: Street | null): Crumb[] {
  const mark = sel?.kind === "claim" ? street?.byPath.get(sel.id) : undefined;
  const city =
    sel?.kind === "city"
      ? atlas.cityById.get(sel.id)
      : mark?.cityId
        ? atlas.cityById.get(mark.cityId)
        : undefined;
  const chain = [];

  for (
    let id = city ? city.homeId : (mark?.areaId ?? (sel?.kind === "area" ? sel.id : undefined));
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
    ...(city ? [{ label: city.concept.title, sel: { kind: "city" as const, id: city.id } }] : []),
    ...(mark ? [{ label: mark.dot.title, sel }] : []),
  ];
}

function TimeLens({
  months,
  lens,
  pending,
}: {
  months: string[];
  lens: TimeWindow;
  /** Claims still loading: the lens holds its place, disabled, until their dates are known. */
  pending: boolean;
}) {
  if (months.length < 2 && !pending) return null;

  return (
    <div className="atlas-lens" role="group" aria-label="Time lens">
      <label>
        From
        <select
          disabled={pending}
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
          disabled={pending}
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

/** Sizes an element to fill the frame below its top, so the map gets the whole pane and grows
 * with it (a full-window frame included). */
function useFill(el: HTMLDivElement | null) {
  useLayoutEffect(() => {
    if (!el) return;

    const fit = () => {
      const top = el.getBoundingClientRect().top + window.scrollY;
      // Whatever the page puts below the body (its bottom padding) also has to fit.
      const below = parseFloat(getComputedStyle(el.parentElement!).paddingBottom) || 0;
      el.style.setProperty("--fill-h", `${Math.max(380, window.innerHeight - top - below)}px`);
    };

    fit();
    window.addEventListener("resize", fit);
    const ro = new ResizeObserver(fit);
    ro.observe(document.body);

    return () => {
      window.removeEventListener("resize", fit);
      ro.disconnect();
    };
  }, [el]);
}

/** Below this width the field guide is a bottom sheet and the plates go compact. */
const NARROW = 720;

const n0 = (v: number) => v.toLocaleString("en-US");

const keyOf = (s: Scope) => ("areaId" in s ? `a:${s.areaId}` : `c:${s.conceptId}`);

const scopeOf = (key: string): Scope | null =>
  !key ? null : key.startsWith("c:") ? { conceptId: key.slice(2) } : { areaId: key.slice(2) };

function AtlasBody({ outline, product }: { outline: VaultOutline; product: string }) {
  const params = useViewParams();
  const [body, setBody] = useState<HTMLDivElement | null>(null);
  useFill(body);
  const { w, h } = useSize(body);
  const narrow = w > 0 && w < NARROW;
  // The map gets the window: on a wide screen the field guide opens with a selection.
  const [guide, setGuide] = useState(() =>
    [params.claim, params.concept, params.area].some((v) => isText(v) && v !== ""),
  );
  const [sheet, setSheet] = useState(false);
  const [walk, setWalk] = useState<{ cityId: string; n: number } | null>(null);
  const [keyOpen, setKeyOpen] = useState<boolean | null>(null);
  const showKey = keyOpen ?? false;

  const panelW = clamp(Math.round(w * 0.28), 300, 380);
  // Lowered, the sheet is its title row alone.
  const sheetH = narrow ? (sheet ? Math.round(Math.min(h * 0.72, 560)) : 46) : 0;

  // Keep the initial fit clear of top-left crumbs + cartouche and the bottom chrome / sheet.
  const pad: Pad = narrow
    ? { t: 108, r: 8, b: sheetH + 54, l: 8 }
    : {
        t: 108,
        r: guide ? panelW + 24 : 12,
        b: 64,
        l: 12,
      };

  const covered: Rect | null = narrow
    ? { x0: 0, y0: h - sheetH, x1: w, y1: h }
    : guide
      ? { x0: w - panelW - 18, y0: 0, x1: w, y1: h }
      : null;

  const shape = sheetFor(w && h ? (w - pad.l - pad.r) / Math.max(1, h - pad.t - pad.b) : undefined);
  const atlas = useMemo(() => buildAtlas(outline, shape.w / shape.h), [outline, shape]);

  const cap = /^\d+$/.test(String(params.dots ?? "")) ? Number(params.dots) : DOT_CAP;
  const dots = useClaimDots(outline, "all", cap);
  const when = useMemo(() => dateOf(outline), [outline]);

  const claim = isText(params.claim) ? params.claim : "",
    concept = isText(params.concept) ? params.concept : "",
    area = isText(params.area) ? params.area : "";

  // Past the cap the marks are a sample of the outline's counts, with the countryside's share
  // from one grouped read.
  const sampled = outline.total > cap;
  const per = perFor(outline.total, cap);
  const wild = useWild(outline, sampled);
  const sample = useMemo(
    () =>
      sampled
        ? {
            dots: sampleClaims(
              outline,
              (id) => atlas.cityById.get(id)?.homeId ?? null,
              wild.data ?? null,
              per,
            ),
            per,
          }
        : null,
    [sampled, outline, atlas, wild.data, per],
  );

  // Two places load their own claims when they fit under the cap: the selected city or area
  // (a claim selected inside keeps it), and the widest place the camera has come to rest in.
  const fits = (s: Scope) =>
    ("areaId" in s
      ? (atlas.byId.get(s.areaId)?.area?.stats.members ?? Infinity)
      : (atlas.cityById.get(s.conceptId)?.concept.members ?? Infinity)) <= cap;
  const place = useRef("");
  const city = atlas.cityById.get(concept);
  const region = atlas.byId.get(area)?.area;

  if (!sampled) place.current = "";
  else if (city) place.current = fits({ conceptId: city.id }) ? `c:${city.id}` : "";
  else if (region) place.current = fits({ areaId: region.id }) ? `a:${region.id}` : "";
  else if (!claim) place.current = "";

  const [focus, setFocus] = useState("");
  const placeKey = place.current;
  const focusKey = sampled ? focus : "";
  const scope = useMemo(() => scopeOf(placeKey), [placeKey]);
  const nearby = useMemo(() => scopeOf(focusKey), [focusKey]);
  const scoped = useClaimDots(outline, scope, cap);
  const near = useClaimDots(outline, nearby, cap);

  const loaded = useMemo(() => {
    const sets = [
      { scope, data: scoped.data },
      { scope: nearby, data: near.data },
    ].filter((x) => x.scope && x.data?.complete);

    if (!sets.length) return null;
    const dots = new Map(sets.flatMap((x) => x.data!.dots).map((d) => [d.path, d]));

    return { dots: [...dots.values()], only: onlyFor(atlas, ...sets.map((x) => x.scope!)) };
  }, [atlas, scope, scoped.data, nearby, near.data]);
  const local = loaded?.dots ?? null;

  // A dense city's neighborhoods (SPEC-0146 US4) are read only for the city in focus: the one
  // selected (kept while a claim inside it is selected), or the city the camera has zoomed into.
  // The world outline never reads them.
  const [focusCity, setFocusCity] = useState("");
  const focused = useRef("");

  if (city) focused.current = city.id;
  else if (!claim) focused.current = "";

  const nbTarget = focused.current || focusCity;
  const nbRead = useCityNeighborhoods(nbTarget, product);
  const nbCity = nbRead.data?.concept === nbTarget ? nbRead.data : null;
  const want = params.quarters === "kind" ? "kind" : "";
  const split = useMemo(() => {
    const s = want === "kind" ? null : splitOf(nbCity);

    return s && nbCity ? new Map([[nbCity.concept, s]]) : undefined;
  }, [nbCity, want]);

  const street = useMemo(
    () =>
      dots.data?.complete
        ? placeClaims(atlas, dots.data.dots, when, undefined, undefined, split)
        : sample
          ? placeClaims(atlas, loaded?.dots ?? [], when, loaded?.only, sample, split)
          : null,
    [atlas, dots.data, when, sample, loaded, split],
  );

  // The time lens dates each claim by its source when the claims are loaded.
  const dated = useMemo(
    () => (dots.data?.complete ? activity(dots.data.dots, when) : null),
    [dots.data, when],
  );
  const months = dated?.months ?? outline.months;

  const ways = useMemo(() => highways(atlas, outline), [atlas, outline]);

  const from = isMonth(params.from) ? params.from : null,
    to = isMonth(params.to) ? params.to : null;

  const lens = useMemo(() => ({ from, to }), [from, to]);

  const claimMark = claim ? street?.byPath.get(claim) : undefined;

  const nbhd = isText(params.nbhd) ? params.nbhd : "";

  const nbLens = lensFor(nbCity, !!nbCity && holds(street, nbCity.concept), want);
  const nb: NbState | null = nbCity
    ? {
        city: nbCity,
        lens: nbLens.lens,
        forced: nbLens.forced,
        pick: concept === nbCity.concept ? nbhd : "",
        onPick: (id) => setViewParams({ nbhd: id }),
        onLens: (l) => setViewParams({ quarters: l === "kind" ? "kind" : null }),
      }
    : null;

  const sel = useMemo<Selection>(
    () =>
      claim
        ? {
            kind: "claim",
            id: claim,
            ...(claimMark ? { at: [claimMark.x, claimMark.y], u: claimMark.u } : {}),
          }
        : atlas.cityById.has(concept)
          ? { kind: "city", id: concept }
          : atlas.byId.get(area)?.area
            ? { kind: "area", id: area }
            : null,
    [atlas, claim, claimMark, concept, area],
  );

  const select = (s: Selection) => {
    setViewParams({
      area: s?.kind === "area" ? s.id : null,
      concept: s?.kind === "city" ? s.id : null,
      claim: s?.kind === "claim" ? s.id : null,
      nbhd: null,
    });

    if (s) setGuide(true);
  };

  const labels = useProductLabels();
  const vault = (getViewInvocation().vaultKey ?? "").split(/[\\/]/).filter(Boolean).pop() ?? "";
  const named = product || (outline.products.length === 1 ? outline.products[0] : "");
  const title = `An Atlas of ${named ? productLabel(labels, named) : vault || "the KB"}`;
  const solid = Math.round(
    (100 * (outline.byConfidence.validated ?? 0)) / Math.max(1, outline.total),
  );
  const regions = atlas.territories.filter((t) => t.depth === 0 && t.area).length;
  const sub = `${n0(outline.total)} claims in ${plural(regions, "region")} and ${plural(atlas.cities.length, "city", "cities")}, ${solid}% on solid ground${per > 1 ? `. A mark is about ${n0(per)} claims; zoom in for each one.` : ""}`;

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
      {/* Held open while the claims load, so the map does not jump when the lens arrives. */}
      {(outline.products.length > 1 || months.length > 1 || dots.isPending) && (
        <div className="ak-filters atlas-controls">
          {filter}
          <TimeLens months={months} lens={lens} pending={dots.isPending} />
        </div>
      )}
      <div
        ref={setBody}
        className="atlas-body"
        data-narrow={narrow || undefined}
        style={{ "--guide": `${pad.r}px`, "--sheet": `${narrow ? 46 : 0}px` } as CSSProperties}
      >
        <AtlasMap
          atlas={atlas}
          street={street}
          ways={ways}
          lens={lens}
          sel={sel}
          trail={trailFor(atlas, sel, street)}
          title={title}
          sub={sub}
          pad={pad}
          compact={narrow}
          guideOpen={narrow ? sheet : guide}
          onCloseGuide={() => (narrow ? setSheet(false) : setGuide(false))}
          keyOpen={showKey}
          onKey={setKeyOpen}
          covered={covered}
          perMonth={dated?.perMonth ?? null}
          walk={walk}
          onSelect={select}
          product={product}
          unfiled={outline.unfiled}
          nbCity={nb?.lens === "neighborhoods" ? nb.city : null}
          quarter={nb?.pick ? { cityId: nb.city.concept, id: nb.pick } : null}
          onQuarter={(cityId, id) => {
            setViewParams({ area: null, claim: null, concept: cityId, nbhd: id });
            setGuide(true);
          }}
          onFocus={(scopes) => {
            const c = scopes.find((s): s is { conceptId: string } => "conceptId" in s);
            setFocusCity(c ? c.conceptId : "");
            if (sampled) {
              const fit = scopes.find(fits);
              setFocus(fit ? keyOf(fit) : "");
            }
          }}
        />
        {narrow || guide ? (
          <AtlasPanel
            atlas={atlas}
            outline={outline}
            street={street}
            dots={dots.data ?? null}
            local={local}
            activity={dated}
            sel={sel}
            lens={lens}
            onSelect={select}
            nb={nb}
            onWalk={(cityId) => {
              setWalk((w) => ({ cityId, n: (w?.n ?? 0) + 1 }));
              setSheet(false);
            }}
            mode={narrow ? "sheet" : "side"}
            open={narrow ? sheet : true}
            width={panelW}
            height={sheetH}
            onToggle={() => (narrow ? setSheet(!sheet) : setGuide(false))}
          />
        ) : (
          <button
            type="button"
            className="atlas-plate atlas-guidebtn"
            data-camera-ignore="pointer"
            onClick={() => setGuide(true)}
          >
            Field guide
          </button>
        )}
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
        Regions are areas, cities are concepts, marks are claims, and the ground is how sure the KB
        is.
      </AreaHeader>
      <SectionBody status={sectionStatus(outline)} what="the atlas">
        {() => o && <AtlasBody outline={o} product={product} />}
      </SectionBody>
    </main>
  );
}
