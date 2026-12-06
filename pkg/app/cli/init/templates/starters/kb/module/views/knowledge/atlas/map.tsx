// The Atlas map frame: pan by dragging (one finger on a phone), zoom with the wheel, a pinch,
// keys or the altitude scale, click a place or a claim to select it, and fly the camera to
// whatever is selected elsewhere. The plates (cartouche, inset, key) float on the sheet.
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type RefObject,
} from "react";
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
import { Cartouche, Inset, Legend, type Crumb } from "./chrome.tsx";
import { Scene, claimAt, type Terrain } from "./scene.tsx";
import { useCamera, useSize, type Pad, type Selection, type Xf } from "./view.ts";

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

/** Where the plates sit on the sheet, so names keep off them. */
function usePlates(box: RefObject<HTMLDivElement | null>) {
  const [rects, setRects] = useState<Rect[]>([]);
  const last = useRef("");

  useLayoutEffect(() => {
    const el = box.current;

    if (!el) return;
    const b = el.getBoundingClientRect();

    const next = [...el.querySelectorAll(":scope > .atlas-plate")].map((p) => {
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
  keyOpen,
  onKey,
  covered,
  perMonth,
  walk,
  onSelect,
  onFocus,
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
}) {
  const box = useRef<HTMLDivElement>(null);
  const { w, h } = useSize(box);
  const cam = useCamera(atlas, sel, w, h, pad);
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

  const drag = useRef<{ x: number; y: number; t: Xf; moved: boolean } | null>(null);
  const pinch = useRef(new Map<number, { x: number; y: number }>());
  const pinch0 = useRef<{ d: number; k: number } | null>(null);
  const suppress = useRef(false);
  const quiet = useRef("");
  const shown = useRef(selKey(sel));

  // A selection made elsewhere (panel, trail, link) flies there; a click that was already
  // close selects in place.
  const key = selKey(sel);
  useEffect(() => {
    if (key === shown.current) return;
    shown.current = key;

    if (sel && quiet.current !== `${sel.kind}:${sel.id}`) cam.fly(cam.target(sel));
    quiet.current = "";
  }, [key, sel, cam]);

  // The wheel listener must be non-passive to keep the page from scrolling, so it is added by
  // hand, once, and reads the camera through a ref.
  const camRef = useRef(cam);

  camRef.current = cam;
  useEffect(() => {
    const el = box.current;

    if (!el) return;

    const onWheel = (e: WheelEvent) => {
      e.preventDefault();

      const c = camRef.current,
        cur = c.current();

      if (!cur) return;
      c.stop();
      const r = el.getBoundingClientRect();
      c.zoomAt(
        e.clientX - r.left,
        e.clientY - r.top,
        cur.k * Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0018)),
      );
    };

    el.addEventListener("wheel", onWheel, { passive: false });

    return () => el.removeEventListener("wheel", onWheel);
  }, []);

  const onKeyDown = (e: KeyboardEvent) => {
    const cur = cam.current();

    if (!cur || e.target !== e.currentTarget) return;
    const pan = (dx: number, dy: number) => cam.setT({ ...cur, x: cur.x + dx, y: cur.y + dy });

    if (e.key === "+" || e.key === "=") cam.zoomAt(w / 2, h / 2, cur.k * 1.6);
    else if (e.key === "-") cam.zoomAt(w / 2, h / 2, cur.k / 1.6);
    else if (e.key === "0") cam.fly(cam.target(null));
    else if (e.key === "Escape") onSelect(null);
    else if (e.key === "ArrowLeft") pan(60, 0);
    else if (e.key === "ArrowRight") pan(-60, 0);
    else if (e.key === "ArrowUp") pan(0, 60);
    else if (e.key === "ArrowDown") pan(0, -60);
    else return;
    e.preventDefault();
  };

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

  return (
    <div
      ref={box}
      className="atlas-map"
      tabIndex={0}
      role="region"
      aria-roledescription="map"
      aria-label="Atlas. Drag to pan; scroll or pinch, or press + and −, to zoom; 0 shows the whole atlas; Esc clears the selection."
      onKeyDown={onKeyDown}
    >
      {t && w > 0 && h > 0 && (
        <>
          <svg
            width={w}
            height={h}
            aria-hidden="true"
            onPointerDown={(e) => {
              pinch.current.set(e.pointerId, { x: e.clientX, y: e.clientY });

              if (pinch.current.size === 2) {
                const [a, b] = [...pinch.current.values()];
                pinch0.current = { d: Math.hypot(a.x - b.x, a.y - b.y) || 1, k: t.k };
                drag.current = null;
                suppress.current = true;

                return;
              }

              if (e.button === 0) drag.current = { x: e.clientX, y: e.clientY, t, moved: false };
            }}
            onPointerMove={(e) => {
              if (pinch.current.has(e.pointerId))
                pinch.current.set(e.pointerId, { x: e.clientX, y: e.clientY });

              if (pinch0.current && pinch.current.size === 2) {
                const [a, b] = [...pinch.current.values()];
                const r = e.currentTarget.getBoundingClientRect();
                cam.zoomAt(
                  (a.x + b.x) / 2 - r.left,
                  (a.y + b.y) / 2 - r.top,
                  (pinch0.current.k * Math.hypot(a.x - b.x, a.y - b.y)) / pinch0.current.d,
                );

                return;
              }

              const d = drag.current;

              if (!d) return;

              const dx = e.clientX - d.x,
                dy = e.clientY - d.y;

              if (!d.moved && Math.hypot(dx, dy) < 4) return;

              if (!d.moved) {
                d.moved = true;
                cam.stop();
                e.currentTarget.setPointerCapture(e.pointerId);
              }

              cam.setT({ ...d.t, x: d.t.x + dx, y: d.t.y + dy });
            }}
            onPointerUp={(e) => {
              pinch.current.delete(e.pointerId);

              if (pinch.current.size < 2) pinch0.current = null;

              if (drag.current?.moved) suppress.current = true;
              drag.current = null;
            }}
            onPointerCancel={(e) => {
              pinch.current.delete(e.pointerId);
              pinch0.current = null;
              drag.current = null;
            }}
            onDoubleClick={(e) => {
              const r = e.currentTarget.getBoundingClientRect();
              cam.zoomAt(e.clientX - r.left, e.clientY - r.top, t.k * 2);
            }}
            onClick={(e) => {
              if (suppress.current) {
                suppress.current = false;

                return;
              }

              const target = e.target instanceof Element ? e.target.closest("[data-sel]") : null;
              let hit = target?.getAttribute("data-sel") ?? null;

              // Up close a claim under the pointer wins over the city it stands in, but never
              // over a name.
              if (street && target?.tagName !== "text") {
                const r = e.currentTarget.getBoundingClientRect();
                const path = claimAt(street, t, e.clientX - r.left, e.clientY - r.top, (sz) =>
                  Math.max(7, sz + 3),
                );

                if (path) hit = `claim:${path}`;
              }

              if (!hit) return onSelect(null);
              const at = hit.indexOf(":");
              const kind = hit.slice(0, at);

              const next: Selection = {
                kind: kind === "city" ? "city" : kind === "claim" ? "claim" : "area",
                id: hit.slice(at + 1),
              };

              const city = next.kind === "city" ? atlas.cityById.get(next.id) : undefined;
              const close =
                next.kind === "claim"
                  ? true
                  : city
                    ? city.R * 2 * t.k >= 120
                    : t.k / cam.k0 >= atlas.levels[1].z;

              quiet.current = close ? `${next.kind}:${next.id}` : "";
              onSelect(next);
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
            />
          </svg>
          <Cartouche title={title} sub={sub} trail={trail} compact={compact} onSelect={onSelect} />
          <Inset
            atlas={atlas}
            t={t}
            k0={cam.k0}
            view={view}
            level={level}
            compact={compact}
            keyOpen={keyOpen}
            onKey={() => onKey(!keyOpen)}
            onPan={(x, y) => cam.panTo(x, y)}
            onAltitude={(z) => {
              const [cx, cy] = cam.center();
              cam.flyTo(cx, cy, z);
            }}
          />
          {keyOpen ? (
            <Legend per={street?.per ?? 1} onClose={() => onKey(false)} />
          ) : (
            !compact && <Legend per={street?.per ?? 1} onOpen={() => onKey(true)} />
          )}
        </>
      )}
    </div>
  );
}
