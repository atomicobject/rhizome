// The marks boards are made of: readable claim cards, claim chips (one per claim, kind-coloured)
// for small miniatures, count tiles past those, sub-boards, and sticky notes. A mark the reader
// can pick for details carries `data-pick`, which the board reads on click; a list of claims (a
// sub-board's, a lens bin's) opens through `usePick`. Either way the details show in the panel,
// so nothing on the board changes size.
import { Lightbulb, TriangleAlert } from "lucide-react";
import { createContext, useContext, type ReactNode } from "react";
import type { ClaimDotVM, ClaimScope, Counts, FindingVM, VaultOutline } from "../vault/model.ts";
import { groupOf } from "../lib/kinds.ts";
import { kindLabel, kindBreakdown, plural, findingProblems } from "./model.ts";
import type { Slot } from "./layout.ts";
import { cardPicks, countKinds, stickyText } from "./layout.ts";
import {
  areaCite,
  claimCite,
  claimsCite,
  conceptCite,
  findingCite,
  type CiteProps,
} from "../lib/cite.ts";

/** What the detail panel shows: a claim, a source, an area's findings, or a list of claims (by
 * path when the board holds them, else by scope). A claim opened from a list keeps `from`. */
export type Pick =
  | { type: "claim"; path: string; from?: Pick }
  | { type: "source"; id: string }
  | { type: "findings"; areaId: string; index: number }
  | { type: "list"; title: string; caption?: string; paths?: string[]; scope?: ClaimScope };

export const pickKey = (p: Pick | null) =>
  !p
    ? ""
    : p.type === "claim"
      ? `claim:${p.path}`
      : p.type === "source"
        ? `source:${p.id}`
        : p.type === "list"
          ? `list:${p.title}:${p.caption ?? ""}`
          : `findings:${p.areaId}:${p.index}`;

const Picker = createContext<(p: Pick | null) => void>(() => {});

/** Lets marks below open details. */
export const PickProvider = Picker.Provider;

/** Opens details in the panel. */
export const usePick = () => useContext(Picker);

/** Past this many claims a miniature shows count tiles, not a wall of chips. */
export const CHIP_MAX = 40;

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

/** Readable claim cards: the kind above, the title below. */
export function Cards({ dots, picked }: { dots: ClaimDotVM[]; picked: string }) {
  return (
    <div className="kbb-cards">
      {dots.map((d) => {
        const key = `claim:${d.path}`;

        return (
          <i
            key={d.path}
            data-pick={key}
            data-g={groupOf(d.kind)}
            data-on={picked === key || undefined}
            title={d.title}
            {...claimCite(d)}
          >
            <small>{kindLabel(d.kind)}</small>
            <b>{d.title}</b>
          </i>
        );
      })}
    </div>
  );
}

/** One chip per claim, in kind colours, titled once zoomed in. `size` s for miniatures. */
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
            {...claimCite(d)}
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

/** What picking a sub-board for chat hands the agent: the child area or concept with the claims
 * drawn in it, or, for a tag, the rest or a group, its claims under the board that owns it. A
 * claim is drawn in the first slot it fits, so a slot's count is `drawnHere`, not membership. */
export function slotCite(slot: Slot, { owner, outline }: { owner: string; outline: VaultOutline }) {
  const product = outline.product;
  const claims = slot.dots?.map((d) => d.path) ?? [];
  const drawn = { onBoardOf: owner, drawnHere: slot.total, drawnClaimsByKind: slot.byKind };
  const area = slot.kind === "child" ? outline.areas.find((a) => a.id === slot.id) : undefined;
  const concept =
    slot.kind === "concept" ? outline.concepts.find((c) => c.id === slot.id) : undefined;

  if (area) return areaCite(area, { product, context: drawn });

  if (concept) return conceptCite(concept, { claims, product, context: drawn });

  return claimsCite(slot.title, {
    claims,
    total: slot.total,
    owner,
    values: {
      claimsByKind: slot.byKind,
      note: slot.note,
      product,
      grouping: slot.kind === "tag" ? "domain tag" : slot.kind,
      // A concept's kind board: its members of this kind.
      ...(slot.key.startsWith("k:") ? { kind: slot.key.slice(2) || null } : {}),
    },
  });
}

/**
 * A board inside a board: a child area or concept, opening as its own board, or a tag's claims,
 * opening as a list. Size s is a miniature, chips up to CHIP_MAX claims and count tiles past
 * them; size m shows up to `cards` readable cards, the most telling first, and a tile for the rest.
 */
export function SubBoard({
  slot,
  size,
  picked,
  cards = 6,
  cite,
  onOpen,
}: {
  slot: Slot;
  size: "s" | "m";
  picked: string;
  cards?: number;
  cite: CiteProps;
  onOpen: ((el: HTMLElement) => void) | null;
}) {
  const pick = usePick();
  const dots = slot.dots;
  const list = dots
    ? () =>
        pick({
          type: "list",
          title: slot.title,
          caption: plural(slot.total, "claim"),
          paths: cardPicks(dots, dots.length).shown.map((d) => d.path),
        })
    : null;
  const open = onOpen ?? list;
  const shown = size === "m" && dots ? cardPicks(dots, cards) : null;

  const head = (
    <>
      <span className="kbb-sub-title">{slot.title}</span>
      <span className="kbb-sub-n">{slot.total.toLocaleString("en-US")}</span>
    </>
  );

  return (
    <section className="kbb-sub" data-kind={slot.kind} {...cite}>
      {open ? (
        <button
          type="button"
          className="kbb-sub-head"
          title={onOpen ? `Open ${slot.title}` : `List the claims in ${slot.title}`}
          onClick={(e) => {
            e.stopPropagation();
            open(e.currentTarget.parentElement!);
          }}
        >
          {head}
        </button>
      ) : (
        <div className="kbb-sub-head">{head}</div>
      )}
      {size === "m" && slot.note && <p className="kbb-sub-note">{slot.note}</p>}
      {!dots ? (
        <Tiles byKind={slot.byKind} />
      ) : !dots.length ? (
        <p className="kbb-none">{slot.kind === "concept" ? "No claims yet" : "Nothing here yet"}</p>
      ) : shown ? (
        <>
          <Cards dots={shown.shown} picked={picked} />
          {shown.rest.length > 0 && (
            <button
              type="button"
              className="kbb-rest"
              title={`List all ${plural(slot.total, "claim")} in ${slot.title}`}
              onClick={(e) => {
                e.stopPropagation();
                list?.();
              }}
            >
              <span>and {plural(shown.rest.length, "more claim")}</span>
              <Tiles byKind={countKinds(shown.rest)} />
            </button>
          )}
        </>
      ) : dots.length > CHIP_MAX ? (
        <Tiles byKind={slot.byKind} />
      ) : (
        <Chips dots={dots} size={size} picked={picked} />
      )}
    </section>
  );
}

/** Citations a sticky shows as links; the rest open with the finding. */
const STICKY_CITES = 2;

export function Sticky({
  area,
  finding,
  index,
  more,
  picked,
  children,
}: {
  area?: string;
  finding?: FindingVM;
  index?: number;
  more?: number;
  picked?: string;
  children?: ReactNode;
}) {
  const failing = finding ? findingProblems(finding).length > 0 : false;
  const key = area !== undefined && index !== undefined ? `findings:${area}:${index}` : undefined;

  return (
    <div
      className="kbb-sticky"
      data-tone={failing ? "problem" : children ? "summary" : "finding"}
      data-pick={key}
      data-on={(key && picked === key) || undefined}
      title={finding?.text}
      {...(area !== undefined && finding && index !== undefined
        ? findingCite(area, finding, index)
        : {})}
    >
      {finding && (
        <span className="kbb-finding-label">
          {failing ? (
            <TriangleAlert size={18} aria-hidden="true" />
          ) : (
            <Lightbulb size={18} aria-hidden="true" />
          )}
          Finding
        </span>
      )}
      {finding ? stickyText(finding.text) : children}
      {finding && finding.citations.length > 0 && (
        <span className="kbb-sticky-cites">
          {finding.citations.slice(0, STICKY_CITES).map((c) => (
            <i
              key={c.path}
              data-pick={`claim:${c.path}`}
              data-problem={c.problem}
              title={c.title}
              {...claimCite(c, { citationProblem: c.problem })}
            >
              {c.title}
            </i>
          ))}
          {finding.citations.length > STICKY_CITES && (
            <i data-more>+{finding.citations.length - STICKY_CITES}</i>
          )}
        </span>
      )}
      {failing && <small className="kbb-sticky-note">A cited claim changed</small>}
      {more ? <small className="kbb-sticky-more">{plural(more, "more finding")}</small> : null}
    </div>
  );
}
