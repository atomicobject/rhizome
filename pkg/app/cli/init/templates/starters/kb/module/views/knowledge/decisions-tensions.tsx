// Decisions' Tensions & conflicts tab: the list of open and settled items beside the selected
// item's brief (decisions-brief.tsx).
import { useLayoutEffect, useRef, useState } from "react";
import { useViewParams } from "@rhizome/kit";
import type { Conflict, Tension } from "./lib/decisions.ts";
import { Brief, kindWord, rowItem } from "./decisions-brief.tsx";
import { isClaimOpenStatus, isNativeTensionOrOpportunity } from "./lib/modeling.ts";
import type { KbClaimRow, NativeModelSnapshotResult } from "./lib/modeling.ts";
import { SelectAll, SelectBox, SentMark, SeverityMark } from "./chat-action.tsx";
import type { Data } from "./decisions.tsx";
import { ConflictMark, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";

// ---- Tensions & conflicts
export type Item = {
  key: string;
  title: string;
  sub: string;
  tension?: Tension;
  nativeClaim?: KbClaimRow;
  nativeOpen?: boolean;
  nativeHighRisk?: boolean;
  conflicts: Conflict[];
  slugs: string[];
  products: string[];
};

export function tensionItems(
  d: Pick<Data, "claimOf" | "tensions" | "conflicts">,
  native?: NativeModelSnapshotResult,
): { open: Item[]; settled: Item[] } {
  const headline = (slug: string) => d.claimOf(slug)?.headline ?? slug;
  const productsOf = (slugs: string[]) =>
    uniq(slugs.flatMap((s) => d.claimOf(s)?.products ?? []));
  const named = new Set(d.tensions.flatMap((t) => t.conflicts));
  const fromTension = d.tensions.map((t): Item => {
    const conflicts = d.conflicts.filter((c) => t.conflicts.includes(c.id));
    const slugs = uniq([
      ...t.slugs.map((target) => d.claimOf(target)?.path ?? target),
      ...conflicts.flatMap((c) => c.claims),
    ]);
    return {
      key: t.key,
      title: t.title,
      sub: t.text,
      tension: t,
      conflicts,
      slugs,
      products: productsOf(slugs),
    };
  });
  const fromConflict = d.conflicts
    .filter((c) => !c.open || !named.has(c.id))
    .map((c): Item => ({
      key: c.id,
      title: c.pair.map(headline).join(" vs ") || c.id,
      sub: c.fields.Rule ?? "",
      conflicts: [c],
      slugs: c.claims,
      products: productsOf(c.claims),
    }));
  const fromNative = (native?.claims ?? [])
    .filter(isNativeTensionOrOpportunity)
    .map((claim): Item => {
      const id = String(claim.kbId ?? claim.id ?? claim.notePath ?? "");
      const open = isClaimOpenStatus(claim.status);
      const sev = (claim.severity ?? "").trim().toLowerCase();
      const highRisk = open && (sev === "critical" || sev === "high");
      return {
        key: id,
        title: claim.headline || claim.title || id,
        sub: claim.statement ?? "",
        nativeClaim: claim,
        nativeOpen: open,
        nativeHighRisk: highRisk,
        conflicts: [],
        slugs: [],
        products: (claim.products ?? []).filter(Boolean),
      };
    });
  // Blocking conflicts & high-severity native risks/tensions first, then other open items.
  const rank = (i: Item) =>
    i.conflicts.some((c) => c.open && c.blocking) || i.nativeHighRisk
      ? 0
      : i.conflicts.some((c) => c.open) || i.nativeOpen
        ? 1
        : 2;
  const sevRank = (i: Item) =>
    ["critical", "high", "medium", "low"].indexOf((i.nativeClaim?.severity ?? "").trim().toLowerCase()) >>> 0;
  const open = [
    ...fromTension,
    ...fromConflict.filter((i) => i.conflicts[0].open),
    ...fromNative.filter((i) => i.nativeOpen),
  ];
  return {
    open: open
      .map((item, at) => ({ item, at }))
      .sort((a, b) => rank(a.item) - rank(b.item) || sevRank(a.item) - sevRank(b.item) || a.at - b.at)
      .map((x) => x.item),
    settled: [
      ...fromConflict.filter((i) => !i.conflicts[0].open),
      ...fromNative.filter((i) => !i.nativeOpen),
    ],
  };
}

/** Sizes an element to fill the viewport below its top, so its panes scroll on their own. */
function useFill() {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const fit = () => {
      const box = el.getBoundingClientRect();
      const top = box.top + window.scrollY;
      // Whatever the page puts below the area (its bottom padding) also has to fit.
      const below = document.body.getBoundingClientRect().bottom - box.bottom;
      el.style.setProperty("--fill-h", `${Math.max(360, window.innerHeight - top - below)}px`);
    };
    fit();
    window.addEventListener("resize", fit);
    const ro = new ResizeObserver(fit);
    ro.observe(document.body);
    return () => {
      window.removeEventListener("resize", fit);
      ro.disconnect();
    };
  }, []);
  return ref;
}

export function TensionsTab({ k, items }: { k: Shared; items: { open: Item[]; settled: Item[] } }) {
  const params = useViewParams();
  const selected =
    [...items.open, ...items.settled].find((i) => i.key === params.item) ??
    items.open[0] ??
    items.settled[0];
  const [showSettled, setShowSettled] = useState(false);
  const fill = useFill();
  const detail = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLElement>(null);
  // Narrow, the panes take turns: a chosen item shows alone, and "All tensions" goes back.
  const drill = params.item ? "detail" : "list";
  const stacked = () => !!list.current && getComputedStyle(list.current).display === "none";
  const returnTo = useRef<string>();
  // A new item shows from its top; the list keeps its place.
  useLayoutEffect(() => {
    detail.current?.scrollTo({ top: 0 });
    if (params.item && stacked()) fill.current?.scrollIntoView({ block: "start" });
  }, [selected?.key, params.item]);
  // Back on the list, the item just read is in view.
  useLayoutEffect(() => {
    if (params.item || !returnTo.current) return;
    list.current
      ?.querySelector(`[data-key="${CSS.escape(returnTo.current)}"]`)
      ?.scrollIntoView({ block: "center" });
    returnTo.current = undefined;
  }, [params.item]);
  const back = () => {
    if (!selected) return;
    returnTo.current = selected.key;
    if (items.settled.includes(selected)) setShowSettled(true);
    k.open("tensions");
  };
  const batch = items.open.flatMap((i) => rowItem(k, i) ?? []);
  const entry = (i: Item) => {
    const chat = rowItem(k, i);
    return (
      <div key={i.key} data-key={i.key} className="ak-d-item kb-chat-row" aria-current={i === selected}>
        {chat ? <SelectBox item={chat} /> : <span className="ak-d-item-gap" />}
        <button type="button" className="ak-d-item-main" onClick={() => k.open("tensions", i.key)}>
          <span className="ak-d-item-title">{i.title}</span>
          <span className="ak-d-item-marks">
            {i.nativeClaim ? (
              <SeverityMark value={i.nativeClaim.severity} />
            ) : (
              i.conflicts.map((c) => <ConflictMark key={c.id} c={c} />)
            )}
            <span>{kindWord(i)}</span>
            <SentMark id={i.key} />
          </span>
        </button>
      </div>
    );
  };
  if (!selected) return <p className="ak-empty">No tensions or conflicts match this product.</p>;
  return (
    <div className="ak-d-md kb-fill" ref={fill} data-drill={drill}>
      <nav aria-label="Tensions and conflicts" className="ak-d-pane ak-d-listpane" ref={list}>
        {items.open.length > 0 && (
          <div className="ak-d-listhead">
            <SelectAll items={batch} label={`Select all ${items.open.length}`} />
            <span className="ak-d-muted">Most severe first</span>
          </div>
        )}
        {items.open.map(entry)}
        {!items.open.length && <p className="ak-empty">Nothing is open for this product.</p>}
        {items.settled.length > 0 && (
          <details
            className="ak-d-fold"
            open={showSettled || items.settled.includes(selected)}
            onToggle={(e) => setShowSettled(e.currentTarget.open)}
          >
            <summary>
              Settled <span className="ak-d-cnt">{items.settled.length}</span>
            </summary>
            {items.settled.map(entry)}
          </details>
        )}
      </nav>
      <div className="ak-d-pane ak-d-detailpane" ref={detail}>
        <button type="button" className="ak-d-back" onClick={back}>
          <span aria-hidden="true">‹</span> All tensions
        </button>
        <Brief key={selected.key} k={k} item={selected} />
      </div>
    </div>
  );
}
