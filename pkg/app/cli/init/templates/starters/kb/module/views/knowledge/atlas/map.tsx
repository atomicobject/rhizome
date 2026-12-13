// The Atlas map frame: pan by dragging (one finger on a phone), zoom with the wheel, a pinch,
// keys or the shared ZoomControl, click a place or a claim to select it, and fly the camera to
// whatever is selected elsewhere. Camera gestures come from ../lib/use-camera.ts; Crumbs,
// ZoomControl and CanvasHint come from ../lib/canvas-chrome.tsx.
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";
import { ZOOM_STEP } from "../lib/camera.ts";
import { CanvasHint, Crumbs, ZoomControl, type CrumbItem } from "../lib/canvas-chrome.tsx";
import { useCamera } from "../lib/use-camera.ts";
import { TAU, clamp, hash, rng, type Pt } from "./geometry.ts";
import { PLAN, type Atlas, type City } from "./layout.ts";
import {
  cityScale,
  focusOf,
  type Highway,
  type PerMonth,
  type Scope,
  type Street,
} from "./claims.ts";
import {
  CLAIM_READ_PX,
  fadeOf,
  ground,
  textWidth,
  windowShare,
  type Measure,
  type Rect,
  type TimeWindow,
} from "./lens.ts";
import {
  ZMIN,
  altitudeLevel,
  altitudeName,
  focusTrail,
  revealPoint,
  stepOutTarget,
  worldCenter,
} from "./camera.ts";
import { Cartouche, Inset, Legend, type Crumb } from "./chrome.tsx";
import type { CityNb } from "./neighborhoods.ts";
import { Scene, claimAt, type Terrain } from "./scene.tsx";
import { useAtlasCamera, useSize, type Pad, type Selection } from "./view.ts";

const selKey = (sel: Selection) => (sel ? `${sel.kind}:${sel.id}:${sel.at ? 1 : 0}` : "");

const SERIF = '"Iowan Old Style", "Palatino Linotype", Palatino, "Book Antiqua", Georgia, serif';

/** Label widths measured in the map's own serif, cached; the estimate where there is no canvas. */
function useMeasure(): Measure {
  return useMemo(() => {
    const ctx = document.createElement("canvas").getContext("2d");

    if (!ctx) return textWidth;
    const cache = new Map<string, number>();

    return (text, size, spacing = 0, font = "400") => {
      const key = `${font}|${size}|${spacing}|${text}`;
      let v = cache.get(key);

      if (v === undefined) {
        ctx.font = `${font} ${size}px ${SERIF}`;
        v = ctx.measureText(text).width + spacing * text.length;

        if (cache.size > 4000) cache.clear();
        cache.set(key, v);
      }

      return v;
    };
  }, []);
}

/** Ground under each city, worked out once per atlas: marsh tufts and fog patches, seeded. */
function terrainOf(atlas: Atlas): Terrain {
  const out: Terrain = new Map();

  for (const c of atlas.cities) {
    const g = ground(c.concept.byConfidence);
    const next = rng(hash(c.id) + 9);
    // Its surroundings are measured in the atlas's own scale, like the city.
    const s = atlas.s;
    const n = Math.round(clamp(g.marsh * (c.R / s + 30) * 0.42, 0, 24));

    const tufts = Array.from({ length: n }, (): Pt => {
      const th = next() * TAU,
        r = c.R * 0.95 + next() * (c.R * 0.35 + 30 * s);

      return [c.x + r * Math.cos(th), c.y + r * Math.sin(th) * 0.9];
    });

    const base = next() * TAU;

    const fog = Array.from(
      { length: Math.min(3, Math.ceil((c.concept.byKind.question ?? 0) / 3)) },
      (_, i) => {
        const th = base + (i - 1) * 0.75,
          r = c.R * (0.75 + 0.25 * next());

        return { x: c.x + r * Math.cos(th), y: c.y + r * Math.sin(th), r: c.R * 0.5 + 18 * s };
      },
    );

    out.set(c.id, { g, tufts, fog });
  }

  return out;
}

/** Where the plates and shared chrome sit on the sheet, so map names keep off them, and
 * tracks the breadcrumb bar's bottom so the cartouche always sits cleanly beneath it. */
function usePlates(box: RefObject<HTMLDivElement | null>) {
  const [rects, setRects] = useState<Rect[]>([]);
  const last = useRef("");
  const lastCrumbs = useRef(0);

  useLayoutEffect(() => {
    const el = box.current;

    if (!el) return;
    const b = el.getBoundingClientRect();

    const crumbs = el.querySelector(":scope > .kb-crumbs");

    if (crumbs) {
      const cr = crumbs.getBoundingClientRect();
      const bottom = Math.ceil(cr.bottom - b.top + 8);

      if (bottom > 0 && bottom !== lastCrumbs.current) {
        lastCrumbs.current = bottom;
        el.style.setProperty("--crumbs-b", `${bottom}px`);
      }
    }

    const next = [...el.querySelectorAll(":scope > .atlas-plate, :scope > .kb-chrome")].map((p) => {
      const r = p.getBoundingClientRect();

      return {
        x0: Math.round(r.left - b.left - 4),
        y0: Math.round(r.top - b.top - 4),
        x1: Math.round(r.right - b.left + 4),
        y1: Math.round(r.bottom - b.top + 4),
      };
    });

    const key = JSON.stringify(next);

    if (key !== last.current) {
      last.current = key;
      setRects(next);
    }
  });

  return rects;
}

export function AtlasMap({
  atlas,
  street,
  ways,
  lens,
  sel,
  trail,
  title,
  sub,
  pad,
  compact,
  guideOpen,
  onCloseGuide,
  keyOpen,
  onKey,
  covered,
  perMonth,
  walk,
  onSelect,
  onFocus,
  product = "",
  unfiled = 0,
  nbCity = null,
  quarter,
  onQuarter,
}: {
  atlas: Atlas;
  street: Street | null;
  ways: Highway[];
  lens: TimeWindow;
  sel: Selection;
  trail: Crumb[];
  title: string;
  sub: string;
  pad: Pad;
  compact: boolean;
  guideOpen: boolean;
  onCloseGuide: () => void;
  keyOpen: boolean;
  onKey: (open: boolean) => void;
  /** The field guide's rectangle over the map, if it covers part of it. */
  covered: Rect | null;
  /** Claims per month by place (area id, `c:` concept id), dated from the claims themselves
   * when they are loaded; else the time lens reads the outline's series. */
  perMonth: Map<string, PerMonth> | null;
  /** A request to walk a city's streets: fly in until its claims carry their names. */
  walk: { cityId: string; n: number } | null;
  onSelect: (sel: Selection) => void;
  /** Past the cap: told the places the camera has come to rest in, widest first, so the
   * widest that fits under the cap can load its claims. */
  onFocus?: (scopes: Scope[]) => void;
  /** Current product scope ("" = all products), carried in select-for-chat descriptors. */
  product?: string;
  /** Count of claims in no area, carried on the uncharted island's descriptor. */
  unfiled?: number;
  /** The focused city's neighborhoods when drawn split, for street-name descriptors. */
  nbCity?: CityNb | null;
  /** The neighborhood selected in a city, washed on its plan. */
  quarter?: { cityId: string; id: string } | null;
  /** A neighborhood's street name was clicked. */
  onQuarter?: (cityId: string, id: string) => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const { w, h } = useSize(box);
  const cam = useAtlasCamera(atlas, sel, w, h, pad);
  const terrain = useMemo(() => terrainOf(atlas), [atlas]);
  const measure = useMeasure();
  const plates = usePlates(box);

  const fades = useMemo(() => {
    const out = new Map<string, number>();

    for (const t of atlas.territories)
      out.set(
        t.id,
        fadeOf(windowShare(perMonth ? perMonth.get(t.id) : t.area?.stats.perMonth, lens)),
      );

    for (const c of atlas.cities)
      out.set(
        `c:${c.id}`,
        fadeOf(
          windowShare(
            perMonth
              ? perMonth.get(`c:${c.id}`)
              : (c.concept.perMonth ?? atlas.byId.get(c.homeId)?.area?.stats.perMonth),
            lens,
          ),
        ),
      );

    return out;
  }, [atlas, lens, perMonth]);

  const pick = useRef<{
    key: string;
    point: Pt;
    close: boolean;
    guideOpen?: boolean;
  } | null>(null);
  const shown = useRef(selKey(sel));

  // A selection from the map waits for the guide so any flight uses the space it leaves free.
  const key = selKey(sel);
  useEffect(() => {
    if (sel && pick.current?.key === `${sel.kind}:${sel.id}`) {
      const local = pick.current;
      const cur = cam.current();
      shown.current = key;
      if (!cur || !covered || local.guideOpen === guideOpen) return;
      const first = local.guideOpen === undefined;
      local.guideOpen = guideOpen;
      if (!first && !guideOpen) return;

      const target = first && !local.close ? cam.target(sel) : null;
      const next = target && target.k > cur.k ? target : revealPoint(cur, local.point, covered);
      if (next !== cur) cam.fly(next);
      return;
    }

    if (key === shown.current) return;
    shown.current = key;
    pick.current = null;
    if (sel) cam.fly(cam.target(sel));
  }, [key, sel, cam, covered, guideOpen]);

  const stepOut = () => {
    if (sel || guideOpen) {
      if (sel) onSelect(null);

      if (guideOpen) onCloseGuide();

      return true;
    }

    if (keyOpen) {
      onKey(false);

      return true;
    }

    const cur = cam.goal();

    if (!cur || !w || !h) return false;
    const next = stepOutTarget(atlas, cur, w, h, pad);

    if (!next) return false;
    cam.fly(next);

    return true;
  };

  const click = (e: MouseEvent) => {
    const cur = cam.current();
    const el = box.current;

    if (!cur || !el) return;
    const target = e.target instanceof Element ? e.target.closest("[data-sel]") : null;
    let hit = target?.getAttribute("data-sel") ?? null;
    const r = (el.querySelector("svg") ?? el).getBoundingClientRect();
    const px = e.clientX - r.left;
    const py = e.clientY - r.top;
    const point: Pt = [(px - cur.x) / cur.k, (py - cur.y) / cur.k];

    // Up close a claim under the pointer wins over the city it stands in, but never
    // over a name.
    if (street && target?.tagName !== "text") {
      const path = claimAt(street, cur, px, py, (sz) => Math.max(7, sz + 3));

      if (path) hit = `claim:${path}`;
    }

    if (!hit) {
      pick.current = null;
      return onSelect(null);
    }
    const at = hit.indexOf(":");
    const kind = hit.slice(0, at);

    if (kind === "quarter") {
      const [cityId, id] = hit.slice(at + 1).split("|");
      pick.current = { key: `city:${cityId}`, point, close: true };
      cam.fly(cur);

      return onQuarter?.(cityId, id);
    }

    const next: Selection = {
      kind: kind === "city" ? "city" : kind === "claim" ? "claim" : "area",
      id: hit.slice(at + 1),
    };

    const city = next.kind === "city" ? atlas.cityById.get(next.id) : undefined;

    const close =
      next.kind === "claim" ||
      altitudeLevel(atlas.levels, cur.k / cam.k0) >= 1 ||
      (city !== undefined && city.R * 2 * cur.k >= 120);

    let anchor = point;
    if (city) {
      const x = city.x * cur.k + cur.x;
      const y = city.y * cur.k + cur.y;
      if (x >= 0 && x <= w && y >= 0 && y <= h) anchor = [city.x, city.y];
    }
    pick.current = { key: `${next.kind}:${next.id}`, point: anchor, close };
    cam.fly(cur);
    onSelect(next);
  };

  useCamera(box, {
    zoomAt: cam.zoomAt,
    panBy: cam.panBy,
    fit: cam.fit,
    stepOut,
    click,
  });

  // Fallback for Esc when focus sits outside the canvas (for instance, in the Field guide).
  const stepOutRef = useRef(stepOut);
  stepOutRef.current = stepOut;
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented) return;

      if (
        event.target instanceof Element &&
        event.target.closest("input, textarea, select, [contenteditable]")
      )
        return;

      if (stepOutRef.current()) event.preventDefault();
    };

    window.addEventListener("keydown", onKey);

    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // Close enough over a city to read its claims' headlines.
  const readK = (c: City) =>
    Math.max(
      cam.target({ kind: "city", id: c.id }).k,
      CLAIM_READ_PX / (PLAN.ds * cityScale(street, c)),
    );

  // Walking a city's streets: in over its centre until claims carry their headlines.
  const walked = useRef(0);
  useEffect(() => {
    const c = walk && walk.n !== walked.current ? atlas.cityById.get(walk.cityId) : undefined;

    if (!walk || !c) return;
    walked.current = walk.n;
    cam.flyTo(c.x, c.y, readK(c) / cam.k0);
  }, [walk, atlas, cam]);

  const t = cam.t;

  // Once the camera rests, say where: the middle of the map's own view.
  const rest = t ? `${Math.round(t.k * 100)},${Math.round(t.x)},${Math.round(t.y)}` : "";
  useEffect(() => {
    if (!onFocus || !t || !w || !h) return;

    const id = setTimeout(() => {
      const [cx, cy] = cam.center();
      onFocus(focusOf(atlas, cx, cy, t.k, Math.min(w, h)));
    }, 250);

    return () => clearTimeout(id);
    // `rest` summarises `t`; `!onFocus` gates whether focus tracking is active.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [rest, atlas, w, h, !onFocus]);
  const blocked = covered ? [...plates, covered] : plates;

  // The map's own view, clear of the field guide: a side plate takes the right, a sheet the
  // bottom.
  const view: Rect = {
    x0: 0,
    y0: 0,
    x1: covered && covered.y0 <= 0 ? covered.x0 : w,
    y1: covered && covered.y0 > 0 ? covered.y0 : h,
  };

  // Resting on a selection, the altitude names the selection's own level.
  const goal = sel && t ? cam.target(sel) : null;

  // Loose enough to survive the frame resizing under it (the time lens arriving, say).
  const resting =
    goal &&
    t &&
    Math.abs(t.k / goal.k - 1) < 0.12 &&
    Math.abs(t.x - goal.x) < 40 &&
    Math.abs(t.y - goal.y) < 40;

  const level = resting ? (sel!.kind === "area" ? 1 : sel!.kind === "city" ? 2 : 3) : undefined;

  const z = t ? t.k / cam.k0 : 1;
  const alt = altitudeName(atlas.levels, z, level);
  const canZoomIn = !t || t.k < cam.k0 * atlas.zmax - 1e-3;
  const canZoomOut = !t || t.k > cam.k0 * ZMIN + 1e-3;

  // Build the zoom-path crumbs: selection trail when selected, else camera focus path.
  const cameraTrail = useMemo(() => {
    if (sel || !t || !w || !h) return null;
    const [cx, cy] = worldCenter(t, w, h, pad);

    return focusTrail(atlas, focusOf(atlas, cx, cy, t.k, Math.min(w, h)));
    // `pad` values are tracked individually so focus crumbs follow layout shifts.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [sel, atlas, t, w, h, pad.t, pad.r, pad.b, pad.l]);

  const activeTrail = sel ? trail : (cameraTrail ?? trail);

  const crumbItems: CrumbItem[] = activeTrail.map((c, i) => ({
    key: c.sel ? `${c.sel.kind}:${c.sel.id}` : `root:${i}`,
    label: c.label,
    onClick:
      i < activeTrail.length - 1
        ? () => {
            if (!c.sel) {
              if (sel) onSelect(null);
              cam.fit();
            } else if (sel) {
              pick.current = null;
              onSelect(c.sel);

              if (selKey(c.sel) === shown.current) cam.fly(cam.target(c.sel));
            } else {
              cam.fly(cam.target(c.sel));
            }
          }
        : undefined,
  }));

  return (
    <div
      ref={box}
      className="atlas-map kb-canvas"
      tabIndex={0}
      role="region"
      aria-roledescription="map"
      aria-label="Atlas. Drag to pan; scroll or pinch, or press + and −, to zoom; 0 shows the whole atlas; Esc clears selection or steps out."
    >
      {t && w > 0 && h > 0 && (
        <>
          <svg
            width={w}
            height={h}
            role="group"
            aria-label="Atlas map: regions, cities, and claims"
            onDoubleClick={(e) => {
              const r = e.currentTarget.getBoundingClientRect();
              cam.zoomAt(e.clientX - r.left, e.clientY - r.top, 2, "wheel");
            }}
          >
            <Scene
              atlas={atlas}
              street={street}
              ways={ways}
              lens={lens}
              sel={sel}
              t={t}
              w={w}
              h={h}
              k0={cam.k0}
              fades={fades}
              terrain={terrain}
              blocked={blocked}
              measure={measure}
              product={product}
              unfiled={unfiled}
              nbCity={nbCity}
              quarter={quarter}
            />
          </svg>
          <Crumbs items={crumbItems} label="Where you are on the atlas" />
          <Cartouche title={title} sub={sub} />
          <Inset
            atlas={atlas}
            t={t}
            view={view}
            compact={compact}
            keyOpen={keyOpen}
            onKey={() => onKey(!keyOpen)}
            onPan={cam.panTo}
          />
          {keyOpen && <Legend per={street?.per ?? 1} onClose={() => onKey(false)} />}
          {w >= 600 && <CanvasHint />}
          <ZoomControl
            level={alt}
            onZoomIn={() => cam.zoomCenter(ZOOM_STEP)}
            onZoomOut={() => cam.zoomCenter(1 / ZOOM_STEP)}
            onFit={cam.fit}
            canZoomIn={canZoomIn}
            canZoomOut={canZoomOut}
          />
        </>
      )}
    </div>
  );
}
