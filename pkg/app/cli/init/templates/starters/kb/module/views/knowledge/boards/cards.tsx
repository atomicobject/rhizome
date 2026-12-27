// Board cards: areas, concepts and group cards open as boards; claim cards open their note.
import { useState, type ReactNode } from "react";
import { Count, NoteLink, SectionBody, sectionStatus } from "@rhizome/kit";
import type { AreaVM, ClaimRow, ClaimScope, ConceptVM, Counts } from "../vault/model.ts";
import { useClaimPage } from "../vault/data.ts";
import {
  confidenceLabel,
  kindBreakdown,
  kindLabel,
  plural,
  shortDate,
  summaryBadge,
} from "./model.ts";
import { claimCite } from "../lib/cite.ts";
import { isRestrictedSensitivityValue } from "../lib/modeling.ts";

/** Opens a card's board; the card element is where the zoom starts. */
export type Open = (step: string, card: HTMLElement) => void;

function CardButton({
  step,
  onOpen,
  className = "",
  children,
}: {
  step: string;
  onOpen: Open;
  className?: string;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      className={`kbb-card ${className}`}
      data-step={step}
      onClick={(e) => onOpen(step, e.currentTarget)}
    >
      {children}
    </button>
  );
}

/** A thin bar of member counts by kind group, in the kind colours. */
export function KindBar({ byKind }: { byKind: Counts }) {
  const rows = kindBreakdown(byKind);
  const total = rows.reduce((n, r) => n + r.total, 0);

  if (!total) return null;

  return (
    <span className="kbb-kindbar" title={rows.map((r) => `${r.label}: ${r.total}`).join(", ")}>
      {rows.map((r) => (
        <i
          key={r.group}
          data-group={r.group}
          style={{ inlineSize: `${(r.total / total) * 100}%` }}
        />
      ))}
    </span>
  );
}

export function Badge({ area }: { area: AreaVM }) {
  const text = summaryBadge(area);

  const state =
    !area.summary || !area.summarizedAt ? "none" : area.stats.newSince ? "stale" : "fresh";

  return (
    <span className="kbb-badge" data-state={state}>
      {text}
    </span>
  );
}

export function TooBig({ area }: { area: AreaVM }) {
  if (!area.tooBig) return null;

  return (
    <span
      className="kbb-flag"
      title="Over 1,500 distinct claims or 12 direct concepts. Consider splitting it into child areas."
    >
      Too big
    </span>
  );
}

export function AreaCard({ area, step, onOpen }: { area: AreaVM; step: string; onOpen: Open }) {
  const s = area.stats;

  return (
    <CardButton step={step} onOpen={onOpen}>
      <span className="kbb-kicker">
        Area
        {area.childIds.length > 0 && ` · ${plural(area.childIds.length, "sub-area")}`}
        {area.conceptIds.length > 0 && ` · ${plural(area.conceptIds.length, "concept")}`}
      </span>
      <span className="kbb-title">{area.title}</span>
      {area.summary && <span className="kbb-summary">{area.summary}</span>}
      <KindBar byKind={s.byKind} />
      <span className="kbb-stats">
        <span>{plural(s.members, "claim")}</span>
        {s.openRisks > 0 && <span className="kbb-risk">{plural(s.openRisks, "open risk")}</span>}
        {s.decisions > 0 && <span>{plural(s.decisions, "decision")}</span>}
      </span>
      <span className="kbb-foot">
        <Badge area={area} />
        <TooBig area={area} />
      </span>
    </CardButton>
  );
}

export function ConceptCard({
  concept,
  step,
  onOpen,
}: {
  concept: ConceptVM;
  step: string;
  onOpen: Open;
}) {
  return (
    <CardButton step={step} onOpen={onOpen}>
      <span className="kbb-kicker">Concept</span>
      <span className="kbb-title">{concept.title}</span>
      {concept.headline && <span className="kbb-summary">{concept.headline}</span>}
      <KindBar byKind={concept.byKind} />
      <span className="kbb-stats">
        <span>{plural(concept.members, "claim")}</span>
      </span>
    </CardButton>
  );
}

/** A folded group: a small stack of the cards it holds, opening as a sub-board. */
export function GroupCard({
  label,
  count,
  preview,
  step,
  onOpen,
}: {
  label: string;
  count: string;
  preview: string[];
  step: string;
  onOpen: Open;
}) {
  return (
    <CardButton step={step} onOpen={onOpen} className="kbb-group">
      <span className="kbb-kicker">Group · {count}</span>
      <span className="kbb-title">{label}</span>
      {preview.length > 0 && (
        <span className="kbb-preview">
          {preview.slice(0, 3).map((t, i) => (
            <span key={i}>{t}</span>
          ))}
        </span>
      )}
    </CardButton>
  );
}

export function ClaimCard({ row }: { row: ClaimRow }) {
  return (
    <article className="kbb-card kbb-claim" {...claimCite(row)}>
      <span className="kbb-kicker">
        {kindLabel(row.kind)} · {confidenceLabel(row.confidence)}
        {row.createdAt && ` · ${shortDate(row.createdAt, new Date())}`}
      </span>
      <NoteLink path={row.path} className="link-title kbb-title">
        {row.title}
      </NoteLink>
      {isRestrictedSensitivityValue(row.sensitivity) && (
        <span className="kbb-flag" title={`Sensitivity: ${row.sensitivity}`}>
          Restricted
        </span>
      )}
    </article>
  );
}

/** One page of claims at a time; Next follows the page's own `nextOffset`. */
export function ClaimPager({ scope }: { scope: ClaimScope }) {
  const [offsets, setOffsets] = useState<number[]>([0]);
  const offset = offsets[offsets.length - 1];
  const page = useClaimPage(scope, offset);
  const rows = page.data?.rows ?? [];

  return (
    <SectionBody
      status={sectionStatus(page)}
      what="claims"
      empty={page.data && !rows.length ? "No claims here." : null}
    >
      <div className="kbb-grid kbb-claims">
        {rows.map((r) => (
          <ClaimCard key={r.path} row={r} />
        ))}
      </div>
      {page.data && (offsets.length > 1 || page.data.nextOffset !== null) && (
        <div className="kbb-pager">
          <Count>
            {(offset + 1).toLocaleString("en-US")}–{(offset + rows.length).toLocaleString("en-US")}{" "}
            of {page.data.total.toLocaleString("en-US")}
          </Count>
          <button
            type="button"
            className="rz-text-button"
            disabled={offsets.length < 2}
            onClick={() => setOffsets(offsets.slice(0, -1))}
          >
            Previous
          </button>
          <button
            type="button"
            className="rz-text-button"
            disabled={page.data.nextOffset === null}
            onClick={() =>
              page.data?.nextOffset != null && setOffsets([...offsets, page.data.nextOffset])
            }
          >
            Next
          </button>
        </div>
      )}
    </SectionBody>
  );
}

/** The first few claims of a scope, for a lens cell or bin: detail on demand. */
export function TopClaims({ scope, count = 3 }: { scope: ClaimScope; count?: number }) {
  const page = useClaimPage(scope, 0);

  return (
    <SectionBody
      status={sectionStatus(page)}
      what="claims"
      empty={page.data && !page.data.rows.length ? "No claims." : null}
    >
      <ul className="kbb-top">
        {page.data?.rows.slice(0, count).map((r) => (
          <li key={r.path}>
            <NoteLink path={r.path} className="link-title">
              {r.title}
            </NoteLink>
          </li>
        ))}
      </ul>
      {page.data && page.data.total > count && (
        <p className="kbb-more">{(page.data.total - count).toLocaleString("en-US")} more</p>
      )}
    </SectionBody>
  );
}
