// Structure (SPEC-0145 US9): the KB as a circle pack. Areas contain child areas and concepts, and
// with at most `dots` (5,000) claims in scope every claim is a dot in its home concept, coloured by
// health, that grows into a label, a headline and a card as you zoom; past that, concepts hold
// kind groups sized by live member counts. An "Unfiled" circle holds claims in no area. Clicking,
// tapping or pinching zooms; the panel (a bottom sheet on a phone) describes the focus.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowUp, ChevronDown, ChevronLeft, ChevronUp, Search } from "lucide-react";
import {
  Count,
  SectionBody,
  sectionStatus,
  setViewParams,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { AreaHeader, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import { productLabel } from "./lib/decisions.ts";
import { plural } from "./lib/labels.ts";
import { DOT_CAP, useClaimDots, useVaultOutline } from "./vault/data.ts";
import type { ClaimDotSet, VaultOutline } from "./vault/model.ts";
import { Key, Panel, kindLabel } from "./structure/panel.tsx";
import { DisclosureMeter, Stage, meterStore } from "./structure/stage.tsx";
import {
  HEALTH,
  ancestors,
  buildTree,
  dotScope,
  findNodes,
  graftDots,
  kindTitle,
  type Health,
  type StructNode,
} from "./structure/tree.ts";
import "./knowledge.css";
import "./structure/style.css";

type Params = { product?: string; focus?: string; dots?: number };

function Header({ outline, dots }: { outline: VaultOutline; dots: boolean }) {
  const labels = useProductLabels();

  return (
    <AreaHeader title="Structure">
      {plural(outline.total, "claim")} in {plural(outline.areas.length, "area")} and{" "}
      {plural(outline.concepts.length, "concept")}
      {outline.product ? ` for ${productLabel(labels, outline.product)}` : ""}
      {outline.unfiled ? `; ${outline.unfiled.toLocaleString()} unfiled` : ""}.
      {dots ? " Each dot is a claim, coloured by its health." : ""}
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
    </nav>
  );
}

const typing = (t: EventTarget | null) =>
  t instanceof Element && !!t.closest("input, textarea, select, [contenteditable]");

/** "Jump to any circle": type to find an area, concept or claim; `/` focuses it. */
function Jump({
  nodes,
  onPick,
}: {
  nodes: Map<string, StructNode>;
  onPick: (n: StructNode) => void;
}) {
  const [q, setQ] = useState("");
  const [at, setAt] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const hits = useMemo(() => findNodes(nodes.values(), q), [nodes, q]);
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "/" && !typing(e.target)) {
        e.preventDefault();
        input.current?.focus();
      }
    };

    window.addEventListener("keydown", key);

    return () => window.removeEventListener("keydown", key);
  }, []);

  const pick = (n: StructNode) => {
    onPick(n);
    setQ("");
    input.current?.blur();
  };

  return (
    <div className="ks-jump">
      <Search size={14} aria-hidden="true" />
      <input
        ref={input}
        type="search"
        value={q}
        placeholder="Jump to any circle…"
        aria-label="Jump to any circle"
        aria-expanded={hits.length > 0}
        aria-controls="ks-jump-hits"
        role="combobox"
        onChange={(e) => {
          setQ(e.target.value);
          setAt(0);
        }}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown") setAt((i) => Math.min(hits.length - 1, i + 1));
          else if (e.key === "ArrowUp") setAt((i) => Math.max(0, i - 1));
          else if (e.key === "Enter" && hits[at]) pick(hits[at]);
          else if (e.key === "Escape") {
            setQ("");
            input.current?.blur();
          } else return;
          e.preventDefault();
        }}
      />
      {!q && <kbd aria-hidden="true">/</kbd>}
      {hits.length > 0 && (
        <ul id="ks-jump-hits" role="listbox" aria-label="Circles">
          {hits.map((n, i) => (
            <li key={n.id} role="option" aria-selected={i === at}>
              <button type="button" onMouseDown={(e) => e.preventDefault()} onClick={() => pick(n)}>
                <span
                  className="ks-hit-kind"
                  data-health={n.kind === "claim" ? n.health : undefined}
                >
                  {kindLabel(n)}
                </span>
                <span className="ks-hit-title">{n.title}</span>
                {n.kind !== "claim" && <Count>{n.count.toLocaleString()}</Count>}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/** The ribbon over the pack: what the focus is, and its headline numbers. */
function Ribbon({ focus, outline }: { focus: StructNode; outline: VaultOutline }) {
  const c = focus.claim;
  const s = focus.area?.stats;

  const meta = !focus.parent
    ? [
        plural(outline.total, "claim"),
        plural(outline.areas.length, "area"),
        plural(outline.concepts.length, "concept"),
        plural(outline.sources.length, "source"),
      ]
    : c
      ? [
          HEALTH.find((h) => h.id === focus.health)?.label,
          c.kind && kindTitle(c.kind),
          c.confidence,
          c.createdAt?.slice(0, 10),
        ]
      : s
        ? [
            plural(s.members, "claim"),
            plural(s.openRisks, "open risk"),
            plural(s.decisions, "decision"),
          ]
        : focus.kind === "more"
          ? [plural(focus.children.length, "circle")]
          : [plural(focus.count, "claim")];

  return (
    <>
      <span className="ks-rb-kind">{kindLabel(focus)}</span>
      {!c && <b>{focus.title}</b>}
      <span className="ks-rb-meta">{meta.filter(Boolean).join(" · ")}</span>
    </>
  );
}

/** The layout's width, and the height left below its top edge in the page's viewport. */
function useRoom<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [room, setRoom] = useState({ width: 0, below: 0 });
  useLayoutEffect(() => {
    const el = ref.current;

    if (!el) return;

    const measure = () => {
      const r = el.getBoundingClientRect();
      const below = window.innerHeight - (r.top + window.scrollY);
      setRoom((o) => (o.width === r.width && o.below === below ? o : { width: r.width, below }));
    };

    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    window.addEventListener("resize", measure);

    return () => {
      observer.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, []);

  return [ref, room] as const;
}

function StructureBody({
  outline,
  dots,
  cap,
  focusId,
}: {
  outline: VaultOutline;
  dots: ClaimDotSet | undefined;
  cap: number;
  focusId: string;
}) {
  const complete = dots?.complete ? dots.dots : null;
  const base = useMemo(() => buildTree(outline, complete), [outline, complete]);

  // Past the cap for the whole KB, the area or concept around the focus that is small enough
  // draws its claims as dots; a focus only the dots hold (a claim) keeps the scope it came from.
  const lastScope = useRef<StructNode | null>(null);
  const baseFocus = base.nodes.get(focusId);

  if (complete) lastScope.current = null;
  else if (baseFocus || !focusId) lastScope.current = dotScope(baseFocus ?? base.root, cap);
  const scope = lastScope.current;

  const scoped = useClaimDots(
    outline,
    scope ? (scope.kind === "area" ? { areaId: scope.id } : { conceptId: scope.id }) : null,
    cap,
  );

  const scopedDots = scope && scoped.data?.complete ? scoped.data.dots : null;
  const { root, nodes } = useMemo(
    () =>
      scope && scopedDots
        ? graftDots(buildTree(outline, null), outline, scope.id, scopedDots)
        : base,
    [base, outline, scope, scopedDots],
  );

  const focus = nodes.get(focusId) ?? root;
  const dotsHere = ancestors(focus).some((n) => n.tally);
  const history = useRef<string[]>([]);
  const [spot, setSpot] = useState<Health | null>(null);
  const [sheet, setSheet] = useState(false);
  const meter = useMemo(meterStore, []);
  const [ref, room] = useRoom<HTMLDivElement>();
  const sources = useMemo(() => new Map(outline.sources.map((s) => [s.id, s.title])), [outline]);

  const go = (n: StructNode) => setViewParams({ focus: n.id || null });

  const onFocus = (n: StructNode) => {
    if (n === focus) return;
    history.current.push(focus.id);
    go(n);
  };

  const back = () => {
    const id = history.current.pop();

    if (id !== undefined) go(nodes.get(id) ?? root);
  };

  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !typing(e.target) && focus.parent) onFocus(focus.parent);
    };

    window.addEventListener("keydown", key);

    return () => window.removeEventListener("keydown", key);
  });

  if (!outline.areas.length) {
    return (
      <section className="ks-empty">
        <h2>No areas yet</h2>
        <p>
          Structure draws the KB as nested circles: areas, their child areas and concepts, and the
          claims inside them. It needs Area notes to start. Add the first few, one per broad region
          of the KB, following the Areas reference in the kb skill.
        </p>
        {outline.total > 0 && (
          <p className="ks-muted">{plural(outline.total, "claim")} are waiting to be filed.</p>
        )}
      </section>
    );
  }

  // A pack is round: beside the panel on a wide pane, full width above it on a narrow one.
  const narrow = room.width > 0 && room.width < 760;
  const phone = narrow && room.width < 600;
  const height = narrow
    ? Math.round(Math.min(room.width + 36, Math.max(300, room.below - 40)))
    : Math.round(Math.max(460, room.below - 14));

  const stage = room.width > 0 && (
    <Stage
      focus={focus}
      onFocus={onFocus}
      spot={spot}
      height={height}
      narrow={narrow}
      meter={meter}
      ribbon={narrow ? undefined : <Ribbon focus={focus} outline={outline} />}
      source={(id) => sources.get(id)}
    />
  );

  const key = (
    <div className="ks-keys">
      <Key focus={focus} outline={outline} spot={spot} onSpot={setSpot} cap={cap} />
      {dotsHere && <DisclosureMeter store={meter} />}
    </div>
  );

  const panel = <Panel node={focus} outline={outline} nodes={nodes} onFocus={onFocus} />;

  const footnote = (
    <p className="ak-footnote">
      {dotsHere
        ? "Each claim is drawn once: in its home concept (one drawn in its deepest area, else its smallest), or in its deepest area's Other claims. Circle area follows the claims drawn inside; counts on rims include claims drawn elsewhere."
        : "Circle area follows distinct claims. A concept linked from several areas is drawn once, in the deepest of them, and its panel names the others."}
    </p>
  );

  return (
    <>
      <div className="ks-bar">
        <Crumbs focus={focus} onFocus={onFocus} />
        <div className="ks-tools">
          <Jump nodes={nodes} onPick={onFocus} />
          <button
            type="button"
            className="ks-tool"
            disabled={!history.current.length}
            onClick={back}
            title="Back to the previous circle"
          >
            <ChevronLeft size={14} aria-hidden="true" /> Back
          </button>
          <button
            type="button"
            className="ks-tool"
            disabled={!focus.parent}
            onClick={() => focus.parent && onFocus(focus.parent)}
            title="Zoom out one level (Esc)"
          >
            <ArrowUp size={14} aria-hidden="true" /> Up <kbd>Esc</kbd>
          </button>
        </div>
      </div>
      <div ref={ref} className="ks-layout" data-narrow={narrow || undefined}>
        {narrow && (
          <div className="ks-ribbon" data-static>
            <Ribbon focus={focus} outline={outline} />
          </div>
        )}
        {stage}
        {narrow ? (
          <>
            {key}
            {phone ? (
              <section className="ks-sheet" data-open={sheet || undefined} aria-label="Details">
                <button
                  type="button"
                  className="ks-sheet-head"
                  aria-expanded={sheet}
                  onClick={() => setSheet((o) => !o)}
                >
                  <span className="ks-grip" aria-hidden="true" />
                  <span className="ks-sheet-title">
                    <small>{kindLabel(focus)}</small>
                    {focus.title}
                  </span>
                  {sheet ? <ChevronDown size={16} /> : <ChevronUp size={16} />}
                </button>
                {sheet && <div className="ks-sheet-body">{panel}</div>}
              </section>
            ) : (
              panel
            )}
          </>
        ) : (
          <div className="ks-side" style={{ maxHeight: height }}>
            {key}
            {panel}
          </div>
        )}
      </div>
      {footnote}
    </>
  );
}

export default function Structure() {
  const params = useViewParams<Params>();
  const product = params.product ?? "";
  const cap = params.dots ?? DOT_CAP;
  const outline = useVaultOutline(product);
  const dots = useClaimDots(outline.data, outline.data ? "all" : null, cap);
  // Draw once the dots answer (or fail), so circles don't jump from counts to dots.
  const settled = !!outline.data && !dots.isPending;
  const markReady = useMarkReady();
  useEffect(() => {
    if (settled) markReady();
  }, [settled, markReady]);

  return (
    <main className="ak-page ks-page">
      <SectionBody status={sectionStatus(outline)} what="the KB's structure">
        {() =>
          outline.data && (
            <>
              <Header outline={outline.data} dots={!!dots.data?.complete} />
              <ProductFilter
                products={outline.data.products}
                value={product}
                onChange={(v) => setViewParams({ product: v || null, focus: null })}
              />
              {settled ? (
                <StructureBody
                  outline={outline.data}
                  dots={dots.data}
                  cap={cap}
                  focusId={params.focus ?? ""}
                />
              ) : (
                <p className="ks-muted">Reading claims…</p>
              )}
            </>
          )
        }
      </SectionBody>
    </main>
  );
}
