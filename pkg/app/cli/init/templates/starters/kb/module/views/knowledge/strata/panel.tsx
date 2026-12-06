// A source's claims (SPEC-0145 US8): the side panel a click on a pin opens, paged with
// `useClaimPage`, and the claim rows of the hover card. Both group by kind when the source's
// individual claims are loaded (`useClaimDots`), and fall back to counts past the cap.
import { useState } from "react";
import { X } from "lucide-react";
import { NoteLink } from "@rhizome/kit";
import { useClaimDots, useClaimPage } from "../vault/data.ts";
import type { ClaimDotVM, ClaimScope, VaultOutline } from "../vault/model.ts";
import { format, type Band, type DatedSource } from "./layout.ts";
import { kindName, sourceItem, sourceKind, type PinItem } from "./pins.ts";
import { BandBar, GLYPH_CHAR, byBand, plural } from "./card.tsx";

/** Claims of a source, keyed by source id, when the whole KB's claims are loaded. */
export type BySource = Map<string, ClaimDotVM[]>;

const nf = (n: number) => n.toLocaleString("en-US");

/** "fact" → "facts", "hypothesis" → "hypotheses". */
export function kindPlural(kind: string, n: number): string {
  if (n === 1) return kind;

  if (kind.endsWith("is")) return `${kind.slice(0, -2)}es`;

  if (/(s|x|ch|sh)$/.test(kind)) return `${kind}es`;

  return /[^aeiou]y$/.test(kind) ? `${kind.slice(0, -1)}ies` : `${kind}s`;
}

/** Kinds by count, decisions and risks first. */
function kinds(dots: { kind: string | null }[]): [string, number][] {
  const out = new Map<string, number>();

  for (const d of dots) out.set(d.kind || "unkinded", (out.get(d.kind || "unkinded") ?? 0) + 1);
  const rank = (k: string) => (k === "decision" ? 0 : k === "risk" ? 1 : 2);

  return [...out].sort((a, b) => rank(a[0]) - rank(b[0]) || b[1] - a[1]);
}

function Summary({ dots }: { dots: ClaimDotVM[] }) {
  const decided = dots.filter((d) => d.kind === "decision"),
    risks = dots.filter((d) => d.kind === "risk"),
    rest = kinds(dots).filter(([k]) => k !== "decision" && k !== "risk");

  return (
    <>
      {decided.length > 0 && (
        <>
          <span className="st-tip-k2">Decided here ({nf(decided.length)})</span>
          {decided.slice(0, 3).map((d) => (
            <span key={d.path} className="st-tip-li">
              ◆ {d.title}
            </span>
          ))}
          {decided.length > 3 && <span className="st-tip-dim">+{nf(decided.length - 3)} more</span>}
        </>
      )}
      {risks.length > 0 && (
        <>
          <span className="st-tip-k2 is-risk">Risks opened here ({nf(risks.length)})</span>
          {risks.slice(0, 2).map((d) => (
            <span key={d.path} className="st-tip-li is-risk">
              ⚡ {d.title}
            </span>
          ))}
          {risks.length > 2 && <span className="st-tip-dim">+{nf(risks.length - 2)} more</span>}
        </>
      )}
      {rest.length > 0 && (
        <>
          <span className="st-tip-k2">Claims by kind</span>
          {rest.slice(0, 5).map(([kind, n]) => (
            <span key={kind} className="st-kind-row">
              <b>
                {nf(n)} {kindPlural(kind, n)}
              </b>{" "}
              {dots
                .filter((d) => (d.kind || "unkinded") === kind)
                .slice(0, 3)
                .map((d) => d.title)
                .join(" · ")}
            </span>
          ))}
          {rest.length > 5 && (
            <span className="st-tip-dim">
              {rest
                .slice(5)
                .map(([kind, n]) => `${nf(n)} ${kindPlural(kind, n)}`)
                .join(" · ")}
            </span>
          )}
        </>
      )}
    </>
  );
}

function Counts({ item }: { item: PinItem }) {
  const counts = [
    item.decisions ? plural(item.decisions, "decision") : null,
    item.risks ? plural(item.risks, "risk") : null,
  ].filter(Boolean);

  return counts.length ? (
    <span className="st-tip-k2">Contributed {counts.join(" and ")}</span>
  ) : null;
}

function OwnDots({ outline, item, cap }: { outline: VaultOutline; item: PinItem; cap: number }) {
  const own = useClaimDots(outline, { sourceId: item.sources[0].id }, cap).data;

  return own?.complete ? <Summary dots={own.dots} /> : <Counts item={item} />;
}

/** The hover card's claim rows: from the loaded claims, else one source's own read, else counts. */
export function CardClaims({
  outline,
  item,
  all,
  cap,
}: {
  outline: VaultOutline;
  item: PinItem;
  all: BySource | null;
  cap: number;
}) {
  if (all) return <Summary dots={item.sources.flatMap((s) => all.get(s.id) ?? [])} />;

  return item.gran ? <Counts item={item} /> : <OwnDots outline={outline} item={item} cap={cap} />;
}

function ClaimRows({
  scope,
  offset,
  last,
  onMore,
}: {
  scope: ClaimScope;
  offset: number;
  last: boolean;
  onMore: (offset: number) => void;
}) {
  const page = useClaimPage(scope, offset);

  if (page.isPending) return <li className="st-panel-note">Loading…</li>;

  if (page.isError) return <li className="st-panel-note">Could not load these claims.</li>;
  const { rows, total, nextOffset } = page.data;

  return (
    <>
      {rows.map((r) => (
        <li key={r.path}>
          <NoteLink path={r.path} className="link-title">
            {r.title}
          </NoteLink>
          <span className="st-claim-meta">
            {[scope.kind === undefined ? r.kind : null, r.confidence].filter(Boolean).join(" · ")}
          </span>
        </li>
      ))}
      {last && nextOffset !== null && (
        <li>
          <button type="button" className="st-crumb" onClick={() => onMore(nextOffset)}>
            Show {nf(Math.min(100, total - nextOffset))} more of {nf(total - nextOffset)}
          </button>
        </li>
      )}
    </>
  );
}

function ClaimGroup({ scope, title, open }: { scope: ClaimScope; title: string; open: boolean }) {
  const [pages, setPages] = useState([0]);

  return (
    <details className="st-group" open={open}>
      <summary>{title}</summary>
      <ul>
        {pages.map((offset, i) => (
          <ClaimRows
            key={offset}
            scope={scope}
            offset={offset}
            last={i === pages.length - 1}
            onMore={(next) => setPages((p) => [...p, next])}
          />
        ))}
      </ul>
    </details>
  );
}

/** The side panel for a selected source: what it added by band, then its claims by kind. */
export function SourcePanel({
  outline,
  source,
  win,
  bands,
  bandOf,
  all,
  cap,
  onClose,
}: {
  outline: VaultOutline;
  source: DatedSource;
  win: { start: number; end: number };
  bands: Map<string, Band>;
  bandOf: Map<string, string>;
  all: BySource | null;
  cap: number;
  onClose: () => void;
}) {
  const own = useClaimDots(outline, all ? null : { sourceId: source.id }, cap).data,
    dots = all ? (all.get(source.id) ?? []) : own?.complete ? own.dots : null;

  const rows = byBand(sourceItem(source, win), bandOf),
    product = outline.product || undefined,
    groups = dots ? kinds(dots) : null;

  return (
    <aside className="st-panel" aria-label={`Claims from ${source.title}`}>
      <div className="st-panel-head">
        <span className="st-panel-k">
          {GLYPH_CHAR[sourceKind(source.kind, source.id)]} {kindName(source.kind, source.id)} ·{" "}
          {format(source.day, {
            weekday: "short",
            month: "short",
            day: "numeric",
            year: "numeric",
          })}
        </span>
        <button type="button" className="st-close" aria-label="Close the source" onClick={onClose}>
          <X size={16} aria-hidden="true" />
        </button>
      </div>
      <h2>
        <NoteLink path={source.id} className="link-title">
          {source.title}
        </NoteLink>
      </h2>
      {source.headline && source.headline !== source.title && (
        <p className="st-panel-sub">{source.headline}</p>
      )}
      <p className="st-panel-facts">
        {plural(source.claims, "claim")}
        {source.decisions ? ` · ${plural(source.decisions, "decision")}` : ""}
        {source.risks ? ` · ${plural(source.risks, "risk")}` : ""}
      </p>
      {rows.length > 0 && (
        <div className="st-panel-bands">
          <BandBar rows={rows} bands={bands} />
        </div>
      )}
      {groups ? (
        groups.map(([kind, n], i) => (
          <ClaimGroup
            key={`${source.id}:${kind}`}
            scope={{ sourceId: source.id, kind: kind === "unkinded" ? "" : kind, product }}
            title={`${nf(n)} ${kindPlural(kind, n)}`}
            open={i < 3 || n <= 6}
          />
        ))
      ) : (
        <ClaimGroup
          key={source.id}
          scope={{ sourceId: source.id, product }}
          title={plural(source.claims, "claim")}
          open
        />
      )}
      <p className="st-panel-note">Esc or × returns to where each area stands.</p>
    </aside>
  );
}
