// The Atlas map frame: pan by dragging, zoom with the wheel, keys or the altitude scale, click
// a place to select it, and fly the camera to whatever is selected elsewhere.
import { useEffect, useMemo, useRef, type KeyboardEvent } from "react";
import { TAU, clamp, hash, rng, type Pt } from "./geometry.ts";
import type { Atlas } from "./layout.ts";
import { LEVELS, fadeOf, ground, windowShare, type TimeWindow } from "./lens.ts";
import { Cartouche, Inset, type Crumb } from "./chrome.tsx";
import { Scene, type Terrain } from "./scene.tsx";
import { useCamera, useSize, type Selection, type Xf } from "./view.ts";

const selKey = (sel: Selection) => (sel ? `${sel.kind}:${sel.id}` : "");

/** Ground under each city, worked out once per atlas: marsh tufts and fog patches, seeded. */
function terrainOf(atlas: Atlas): Terrain {
  const out: Terrain = new Map();

  for (const c of atlas.cities) {
    const g = ground(c.concept.byConfidence);
    const next = rng(hash(c.id) + 9);
    const n = Math.round(clamp(g.marsh * (c.R + 30) * 0.42, 0, 24));

    const tufts = Array.from({ length: n }, (): Pt => {
      const th = next() * TAU,
        r = c.R * 0.95 + next() * (c.R * 0.35 + 30);

      return [c.x + r * Math.cos(th), c.y + r * Math.sin(th) * 0.9];
    });

    const base = next() * TAU;

    const fog = Array.from(
      { length: Math.min(3, Math.ceil((c.concept.byKind.question ?? 0) / 3)) },
      (_, i) => {
        const th = base + (i - 1) * 0.75,
          r = c.R * (0.75 + 0.25 * next());

        return { x: c.x + r * Math.cos(th), y: c.y + r * Math.sin(th), r: c.R * 0.5 + 18 };
      },
    );

    out.set(c.id, { g, tufts, fog });
  }

  return out;
}

export function AtlasMap({
  atlas,
  lens,
  sel,
  trail,
  onSelect,
}: {
  atlas: Atlas;
  lens: TimeWindow;
  sel: Selection;
  trail: Crumb[];
  onSelect: (sel: Selection) => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const { w, h } = useSize(box);
  const cam = useCamera(atlas, sel, w, h);
  const terrain = useMemo(() => terrainOf(atlas), [atlas]);

  const fades = useMemo(() => {
    const out = new Map<string, number>();

    for (const t of atlas.territories)
      out.set(t.id, fadeOf(windowShare(t.area?.stats.perMonth, lens)));

    for (const c of atlas.cities)
      out.set(
        `c:${c.id}`,
        fadeOf(
          windowShare(c.concept.perMonth ?? atlas.byId.get(c.homeId)?.area?.stats.perMonth, lens),
        ),
      );

    return out;
  }, [atlas, lens]);

  const drag = useRef<{ x: number; y: number; t: Xf; moved: boolean } | null>(null);
  const suppress = useRef(false);
  const quiet = useRef("");
  const shown = useRef(selKey(sel));

  // A selection made elsewhere (panel, trail, link) flies there; a click that was already
  // close selects in place.
  const key = selKey(sel);
  useEffect(() => {
    if (key === shown.current) return;
    shown.current = key;

    if (sel && quiet.current !== key) cam.fly(cam.target(sel));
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

  const onKey = (e: KeyboardEvent) => {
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

  const t = cam.t;

  return (
    <div
      ref={box}
      className="atlas-map"
      tabIndex={0}
      role="region"
      aria-roledescription="map"
      aria-label="Atlas. Drag to pan; scroll, or press + and −, to zoom; 0 shows the whole atlas; Esc clears the selection."
      onKeyDown={onKey}
    >
      {t && w > 0 && h > 0 && (
        <>
          <svg
            width={w}
            height={h}
            aria-hidden="true"
            onPointerDown={(e) => {
              if (e.button === 0) drag.current = { x: e.clientX, y: e.clientY, t, moved: false };
            }}
            onPointerMove={(e) => {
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
            onPointerUp={() => {
              if (drag.current?.moved) suppress.current = true;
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

              const hit =
                e.target instanceof Element
                  ? e.target.closest("[data-sel]")?.getAttribute("data-sel")
                  : null;

              if (!hit) return onSelect(null);
              const at = hit.indexOf(":");

              const next: Selection = {
                kind: hit.slice(0, at) === "city" ? "city" : "area",
                id: hit.slice(at + 1),
              };

              const city = next.kind === "city" ? atlas.cityById.get(next.id) : undefined;
              const close = city ? city.R * 2 * t.k >= 120 : t.k / cam.k0 >= LEVELS[1].z;
              quiet.current = close ? selKey(next) : "";
              onSelect(next);
            }}
          >
            <Scene
              atlas={atlas}
              lens={lens}
              sel={sel}
              t={t}
              w={w}
              h={h}
              k0={cam.k0}
              fades={fades}
              terrain={terrain}
            />
          </svg>
          <Cartouche trail={trail} onSelect={onSelect} />
          <Inset
            atlas={atlas}
            t={t}
            k0={cam.k0}
            w={w}
            h={h}
            onPan={(x, y) => cam.panTo(x, y)}
            onAltitude={(z) => {
              const [cx, cy] = cam.center();
              cam.flyTo(cx, cy, z);
            }}
          />
        </>
      )}
    </div>
  );
}
