// Structure (SPEC-0145 US9): the KB as a circle pack. Areas contain child areas and concepts, and
// with at most `dots` (5,000) claims in scope every claim is a dot in its home concept, coloured by
// health, that grows into a label, a headline and a card as you zoom. Past that the same picture
// comes from grouped counts, each dot standing for a batch of claims of one health, and an area
// or concept under the cap shows its claims once it is the focus. An "Unfiled" circle holds
// claims in no area. Clicking, tapping or pinching zooms. The stage takes the pane, with the key
// and the meter in its corners; the inspector opens beside it for an area or concept (a bottom
// sheet on a phone).
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  ArrowUp,
  ChevronDown,
  ChevronLeft,
  ChevronUp,
  PanelRightClose,
  PanelRightOpen,
  Search,
} from "lucide-react";
import {
  Count,
  SectionBody,
  sectionStatus,
  setViewParams,
  useFullWindow,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { AreaHeader, ProductFilter, useProductLabels } from "./area-tabs.tsx";
import { productLabel } from "./lib/decisions.ts";
import { plural } from "./lib/labels.ts";
import { DOT_CAP, useClaimDots, useDrawnCounts, useVaultOutline } from "./vault/data.ts";
import type { ClaimDotSet, VaultOutline } from "./vault/model.ts";
import { Key, Panel, kindLabel } from "./structure/panel.tsx";
import {
  DisclosureMeter,
  Stage,
  claimDates,
  meterStore,
  type SourceOf,
} from "./structure/stage.tsx";
import {
  HEALTH,
  ancestors,
  batchUnit,
  buildTree,
  dotScope,
  drawnClasses,
  drawnCount,
  drawnTallies,
  drawnTree,
  extraConfidence,
  findNodes,
  kindTitle,
  type Batches,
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
      {dots
        ? " Each dot is a claim, coloured by its health."
        : " Each dot is a batch of claims of one health; the key gives its size."}
    </AreaHeader>
  );
}

/** The zoom path; a name the path repeats (an area and its concept alike) carries its type. */
function Crumbs({ focus, onFocus }: { focus: StructNode; onFocus: (n: StructNode) => void }) {
  const path = ancestors(focus);
  const seen = new Map<string, number>();

  for (const n of path) seen.set(n.title, (seen.get(n.title) ?? 0) + 1);
  const name = (n: StructNode) =>
    seen.get(n.title)! > 1 && (n.kind === "area" || n.kind === "concept")
      ? `${n.title} (${n.kind})`
      : n.title;

  return (
    <nav className="ks-crumbs" aria-label="Zoom path">
      {path.map((n, i) => (
        <span key={n.id}>
          {i > 0 && <span aria-hidden="true"> › </span>}
          {n === focus ? (
            <span aria-current="location">{name(n)}</span>
          ) : (
            <button type="button" className="rz-text-button" onClick={() => onFocus(n)}>
              {name(n)}
            </button>
          )}
        </span>
      ))}
    </nav>
  );
}

const typing = (t: EventTarget | null) =>
  t instanceof Element && !!t.closest("input, textarea, select, [contenteditable]");

/** "Jump to any circle": type to find an area, concept or claim; `/` focuses it. Compact, an icon that opens the field. */
function Jump({
  nodes,
  onPick,
  compact,
}: {
  nodes: Map<string, StructNode>;
  onPick: (n: StructNode) => void;
  compact: boolean;
}) {
  const [q, setQ] = useState("");
  const [at, setAt] = useState(0);
  const [open, setOpen] = useState(false);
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

  useEffect(() => {
    if (open) input.current?.focus();
  }, [open]);

  const pick = (n: StructNode) => {
    onPick(n);
    setQ("");
    setOpen(false);
    input.current?.blur();
  };

  if (compact && !open)
    return (
      <button
        type="button"
        className="ks-tool"
        aria-label="Jump to any circle"
        title="Jump to any circle"
        onClick={() => setOpen(true)}
      >
        <Search size={15} aria-hidden="true" />
      </button>
    );

  return (
    <div className="ks-jump" data-open={(compact && open) || undefined}>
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
        onBlur={() => compact && !q && setOpen(false)}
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
            setOpen(false);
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
                {n.kind !== "claim" && n.kind !== "more" && (
                  <Count>{drawnCount(n).toLocaleString()}</Count>
                )}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

/**
 * The ribbon over the pack: what the focus is, and its figures, each named: the claims drawn in
 * its circle beside an area's or concept's member claims.
 */
function Ribbon({
  focus,
  outline,
  sourceOf,
}: {
  focus: StructNode;
  outline: VaultOutline;
  sourceOf: SourceOf;
}) {
  const c = focus.claim;
  const drawn = drawnCount(focus);
  const members = focus.area || focus.concept ? plural(focus.count, "member claim") : null;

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
          extraConfidence(c, focus.health!),
          claimDates(c, sourceOf)[0],
        ]
      : focus.kind === "more"
        ? [plural(focus.children.length, "circle")]
        : [`${drawn.toLocaleString()} drawn here`, members];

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
  batches,
  partial,
  cap,
  focusId,
}: {
  outline: VaultOutline;
  dots: ClaimDotSet | undefined;
  /** Past the cap, the counts the pack draws as batch dots. */
  batches?: Batches;
  /** The counts hit their group limit. */
  partial?: boolean;
  cap: number;
  focusId: string;
}) {
  const complete = dots?.complete ? dots.dots : null;
  // Every circle, to find the focus in; under the cap it is the tree drawn.
  const whole = useMemo(() => buildTree(outline, complete, batches), [outline, complete, batches]);

  // Past the cap for the whole KB, the area or concept around the focus that is small enough
  // draws its claims as dots; a focus only the dots hold (a claim) keeps the scope it came from.
  const last = useRef({ scope: null as StructNode | null, open: "" });
  const wholeFocus = whole.nodes.get(focusId);

  if (complete) last.current = { scope: null, open: "" };
  else if (wholeFocus || !focusId)
    last.current = {
      scope: dotScope(wholeFocus ?? whole.root, cap),
      open: (wholeFocus && ancestors(wholeFocus)[1]?.id) ?? "",
    };
  const { scope, open } = last.current;

  const scoped = useClaimDots(
    outline,
    scope ? (scope.kind === "area" ? { areaId: scope.id } : { conceptId: scope.id }) : null,
    cap,
  );

  const scopedDots = scope && scoped.data?.complete ? scoped.data.dots : null;
  const drawn = useMemo(
    () =>
      complete || !batches
        ? { ...whole, unit: 1 }
        : drawnTree(
            outline,
            batches,
            open,
            scope && scopedDots ? { id: scope.id, dots: scopedDots } : undefined,
          ),
    [whole, outline, complete, batches, open, scope, scopedDots],
  );
  const { root, nodes } = drawn;

  const focus = nodes.get(focusId) ?? root;
  // Claims drawn one by one around the focus are the meter's subject; else a dot is a batch.
  const claimsHere = !!complete || !!scopedDots;
  const unit = claimsHere ? null : drawn.unit;
  const history = useRef<string[]>([]);
  const [spot, setSpot] = useState<Health | null>(null);
  const [sheet, setSheet] = useState(false);
  // The inspector opens for an area, concept or other container and stays shut at the root and
  // on a claim (whose card reads in the stage); a toggle overrides it until the focus moves.
  const [toggled, setToggled] = useState<{ id: string; open: boolean } | null>(null);
  const inspect =
    toggled?.id === focus.id ? toggled.open : focus.kind !== "root" && focus.kind !== "claim";
  const meter = useMemo(meterStore, []);
  const [ref, room] = useRoom<HTMLDivElement>();
  const { full } = useFullWindow();
  const sourceOf = useMemo<SourceOf>(() => {
    const byId = new Map(outline.sources.map((s) => [s.id, s]));

    return (id) => byId.get(id);
  }, [outline]);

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

  // A pack is round: the stage takes the pane, with the inspector beside it when open on a wide
  // pane; full width above the key and the inspector on a narrow one, the inspector a sheet on a
  // phone, whose closed head the layout keeps clear of.
  const narrow = room.width > 0 && room.width < 760;
  const phone = narrow && room.width < 600;
  // A phone's stage fills the screen down to the health chips and the sheet's head (the ribbon
  // sits inside the layout, above it); a tablet's stays about square; a wide one fills the window.
  const height = phone
    ? Math.round(Math.max(300, room.below - 236))
    : narrow
      ? Math.round(Math.min(room.width + 24, Math.max(300, room.below - 40)))
      : Math.round(Math.max(460, room.below - (full ? 8 : 14)));

  const key = (chips: boolean) => (
    <Key focus={focus} spot={spot} onSpot={setSpot} cap={cap} unit={unit} chips={chips} />
  );

  const stage = room.width > 0 && (
    <Stage
      focus={focus}
      nodes={nodes}
      onFocus={onFocus}
      spot={spot}
      height={height}
      narrow={narrow}
      meter={meter}
      ribbon={narrow ? undefined : <Ribbon focus={focus} outline={outline} sourceOf={sourceOf} />}
      corners={
        narrow ? undefined : (
          <>
            <div className="ks-corner" data-at="start">
              {key(false)}
            </div>
            {claimsHere && (
              <div className="ks-corner" data-at="end">
                <DisclosureMeter store={meter} />
              </div>
            )}
          </>
        )
      }
      sourceOf={sourceOf}
    />
  );

  const panel = (
    <Panel node={focus} outline={outline} nodes={nodes} onFocus={onFocus} unit={unit} />
  );

  const footnote = !full && (
    <p className="ak-footnote">
      {unit
        ? `Each claim is counted once, in its home concept (the one drawn deepest, then its smallest) or in its deepest area's Other claims; a full dot there stands for ${plural(unit, "claim")} of one health and a smaller dot for fewer.`
        : "Each claim is drawn once: in its home concept (the one drawn deepest, then its smallest), or in its deepest area's Other claims."}{" "}
      A circle's size and the figure on its rim count the claims drawn inside it; the inspector also
      gives an area's or concept's member claims, some drawn elsewhere.
      {partial ? " The counts hit their group limit, so figures are lower bounds." : ""}
    </p>
  );

  return (
    <>
      <div className="ks-bar">
        <Crumbs focus={focus} onFocus={onFocus} />
        <div className="ks-tools">
          <Jump nodes={nodes} onPick={onFocus} compact={phone} />
          <button
            type="button"
            className="ks-tool"
            disabled={!history.current.length}
            onClick={back}
            aria-label="Back"
            title="Back to the previous circle"
          >
            <ChevronLeft size={14} aria-hidden="true" />
            <span>Back</span>
          </button>
          <button
            type="button"
            className="ks-tool"
            disabled={!focus.parent}
            onClick={() => focus.parent && onFocus(focus.parent)}
            aria-label="Up"
            title="Zoom out one level (Esc)"
          >
            <ArrowUp size={14} aria-hidden="true" />
            <span>Up</span> <kbd>Esc</kbd>
          </button>
          {!narrow && (
            <button
              type="button"
              className="ks-tool"
              aria-pressed={inspect}
              onClick={() => setToggled({ id: focus.id, open: !inspect })}
              title={inspect ? "Hide the inspector" : "Show the inspector"}
            >
              {inspect ? (
                <PanelRightClose size={14} aria-hidden="true" />
              ) : (
                <PanelRightOpen size={14} aria-hidden="true" />
              )}
              <span>Inspector</span>
            </button>
          )}
        </div>
      </div>
      <div
        ref={ref}
        className="ks-layout"
        data-narrow={narrow || undefined}
        data-phone={phone || undefined}
        data-inspect={(!narrow && inspect) || undefined}
      >
        {narrow && (
          <div className="ks-ribbon" data-static>
            <Ribbon focus={focus} outline={outline} sourceOf={sourceOf} />
          </div>
        )}
        {stage}
        {narrow ? (
          <>
            {key(true)}
            {claimsHere && !phone && <DisclosureMeter store={meter} />}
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
                {sheet && (
                  <div className="ks-sheet-body">
                    {panel}
                    {footnote}
                  </div>
                )}
              </section>
            ) : (
              panel
            )}
          </>
        ) : (
          inspect && (
            <div className="ks-side" style={{ maxHeight: height }}>
              {panel}
            </div>
          )
        )}
      </div>
      {!phone && footnote}
    </>
  );
}

export default function Structure() {
  const params = useViewParams<Params>();
  const product = params.product ?? "";
  const cap = params.dots ?? DOT_CAP;
  const outline = useVaultOutline(product);
  const dots = useClaimDots(outline.data, outline.data ? "all" : null, cap);
  // Past the cap the same picture comes from counts: where each claim is drawn, and its health.
  const past = !dots.isPending && !dots.data?.complete;
  const classes = useMemo(
    () => (outline.data && past ? drawnClasses(outline.data) : null),
    [outline.data, past],
  );
  const drawn = useDrawnCounts(outline.data, classes);
  const batches = useMemo<Batches | undefined>(
    () =>
      outline.data && classes && drawn.data
        ? {
            tallies: drawnTallies(classes, drawn.data),
            unit: batchUnit(outline.data.total),
          }
        : undefined,
    [outline.data, classes, drawn.data],
  );
  // Draw once the dots and counts answer (or fail), so circles don't jump between layouts.
  const settled = !!outline.data && !dots.isPending && !(classes && drawn.isPending);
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
              {!settled ? (
                <p className="ks-muted">Reading claims…</p>
              ) : classes && !batches ? (
                <SectionBody status={sectionStatus(drawn)} what="the claim counts">
                  {() => null}
                </SectionBody>
              ) : (
                <StructureBody
                  outline={outline.data}
                  dots={dots.data}
                  batches={batches}
                  partial={drawn.data?.truncated}
                  cap={cap}
                  focusId={params.focus ?? ""}
                />
              )}
            </>
          )
        }
      </SectionBody>
    </main>
  );
}
