// The marks boards are made of: claim chips (one per claim, kind-coloured, their titles readable
// once zoomed), count tiles when only counts are known, sub-boards, and sticky notes. A mark the
// reader can pick for details carries `data-pick`; the board handles the click.
import type { ReactNode } from "react";
import type { ClaimDotVM, Counts, FindingVM } from "../vault/model.ts";
import { groupOf } from "../lib/kinds.ts";
import { kindLabel, kindBreakdown, plural, findingProblems } from "./model.ts";
import type { Slot } from "./layout.ts";
import { stickyText } from "./layout.ts";

/** What the detail panel shows: a claim, a source, or an area's findings. */
export type Pick =
  | { type: "claim"; path: string }
  | { type: "source"; id: string }
  | { type: "findings"; areaId: string; index: number };

export const pickKey = (p: Pick | null) =>
  !p
    ? ""
    : p.type === "claim"
      ? `claim:${p.path}`
      : p.type === "source"
        ? `source:${p.id}`
        : `findings:${p.areaId}:${p.index}`;

/** Reads the pick a click landed on, from its `data-pick`. */
export function pickOf(target: EventTarget | null): Pick | null {
  const v =
    target instanceof Element ? target.closest("[data-pick]")?.getAttribute("data-pick") : null;

  if (!v) return null;
  const at = v.indexOf(":");
  const type = v.slice(0, at),
    rest = v.slice(at + 1);

  if (type === "claim") return { type, path: rest };

  if (type === "source") return { type, id: rest };

  if (type === "findings") {
    const cut = rest.lastIndexOf(":");

    return { type, areaId: rest.slice(0, cut), index: Number(rest.slice(cut + 1)) };
  }

  return null;
}

/** One chip per claim, in kind colours. `size` s for miniatures, m for an area's own board. */
export function Chips({
  dots,
  size,
  picked,
}: {
  dots: ClaimDotVM[];
  size: "s" | "m";
  picked: string;
}) {
  return (
    <div className="kbb-chips" data-size={size}>
      {dots.map((d) => {
        const key = `claim:${d.path}`;

        return (
          <i
            key={d.path}
            data-pick={key}
            data-g={groupOf(d.kind)}
            data-on={picked === key || undefined}
            title={`${kindLabel(d.kind)}: ${d.title}`}
          >
            <b>{d.title}</b>
          </i>
        );
      })}
    </div>
  );
}

/** Counts by kind group as tiles sized by their share, for scopes past the claim cap. */
export function Tiles({ byKind }: { byKind: Counts }) {
  const rows = kindBreakdown(byKind);

  if (!rows.length) return <p className="kbb-none">No claims yet</p>;

  return (
    <div className="kbb-tiles">
      {rows.map((r) => (
        <span
          key={r.group}
          data-g={r.group}
          style={{ flexGrow: r.total }}
          title={`${r.label}: ${r.total}`}
        >
          <b>{r.total.toLocaleString("en-US")}</b>
          <small>{r.label}</small>
        </span>
      ))}
    </div>
  );
}

/** A board inside a board: a child area or concept with its claims, opening as its own board. */
export function SubBoard({
  slot,
  size,
  picked,
  wide,
  onOpen,
}: {
  slot: Slot;
  size: "s" | "m";
  picked: string;
  /** Spans the whole inset instead of one of its columns. */
  wide?: boolean;
  onOpen: ((el: HTMLElement) => void) | null;
}) {
  const head = (
    <>
      <span className="kbb-sub-title">{slot.title}</span>
      <span className="kbb-sub-n">{slot.total.toLocaleString("en-US")}</span>
    </>
  );

  return (
    <section className="kbb-sub" data-kind={slot.kind} data-wide={wide || undefined}>
      {onOpen ? (
        <button
          type="button"
          className="kbb-sub-head"
          title={`Open ${slot.title}`}
          onClick={(e) => {
            e.stopPropagation();
            onOpen(e.currentTarget.parentElement!);
          }}
        >
          {head}
        </button>
      ) : (
        <div className="kbb-sub-head">{head}</div>
      )}
      {slot.dots ? (
        slot.dots.length ? (
          <Chips dots={slot.dots} size={size} picked={picked} />
        ) : (
          <p className="kbb-none">
            {slot.kind === "concept" ? "No claims yet" : "Nothing here yet"}
          </p>
        )
      ) : (
        <Tiles byKind={slot.byKind} />
      )}
    </section>
  );
}

const TILT = [-1.6, 1.2, -0.8, 1.7, -1.2, 0.9];

/** A sticky note with an area's finding; pink when its citations no longer hold. */
export function Sticky({
  area,
  finding,
  index,
  more,
  tilt,
  picked,
  children,
}: {
  area?: string;
  finding?: FindingVM;
  index?: number;
  more?: number;
  tilt: number;
  picked?: string;
  children?: ReactNode;
}) {
  const failing = finding ? findingProblems(finding).length > 0 : false;
  const key = area !== undefined && index !== undefined ? `findings:${area}:${index}` : undefined;

  return (
    <div
      className="kbb-sticky"
      data-tone={failing ? "pink" : children ? "blue" : "yellow"}
      data-pick={key}
      data-on={(key && picked === key) || undefined}
      style={{ transform: `rotate(${TILT[tilt % TILT.length]}deg)` }}
      title={finding?.text}
    >
      {finding ? stickyText(finding.text) : children}
      {failing && <small className="kbb-sticky-note">A cited claim changed</small>}
      {more ? <small className="kbb-sticky-more">{plural(more, "more finding")}</small> : null}
    </div>
  );
}
