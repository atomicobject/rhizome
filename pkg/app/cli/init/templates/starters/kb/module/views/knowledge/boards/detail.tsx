// Details for what the reader picked on a board: a claim, a source, an area's findings, or a list
// of claims (a sub-board's, a lens cell's or bin's). A panel beside the canvas on a desktop, a
// bottom sheet on a phone. Drills open here so the board itself never changes size.
import { ChevronLeft, X } from "lucide-react";
import { NoteLink } from "@rhizome/kit";
import { groupOf } from "../lib/kinds.ts";
import type { ClaimDotVM, VaultOutline } from "../vault/model.ts";
import { ClaimPager } from "./cards.tsx";
import { Findings } from "./lenses.tsx";
import type { Pick } from "./marks.tsx";
import { confidenceLabel, kindLabel, plural, shortDate } from "./model.ts";
import { claimCite, sourceCite } from "../lib/cite.ts";

export function Detail({
  pick,
  outline,
  dots,
  onPick,
}: {
  pick: Pick;
  outline: VaultOutline;
  dots: Map<string, ClaimDotVM>;
  onPick: (p: Pick | null) => void;
}) {
  const now = new Date();
  const areaTitle = (id: string) => outline.areas.find((a) => a.id === id)?.title ?? id;
  let body = null;

  if (pick.type === "claim") {
    const d = dots.get(pick.path);
    const src = d?.sourceId ? outline.sources.find((x) => x.id === d.sourceId) : undefined;
    const concepts = d ? outline.concepts.filter((c) => d.conceptIds.includes(c.id)) : [];

    body = d ? (
      <div {...claimCite(d)}>
        {pick.from?.type === "list" && (
          <button type="button" className="kbb-d-back" onClick={() => onPick(pick.from!)}>
            <ChevronLeft size={14} aria-hidden="true" />
            {pick.from.title}
          </button>
        )}
        <p className="kbb-d-kicker">
          {kindLabel(d.kind)} · {confidenceLabel(d.confidence)}
          {d.createdAt && ` · ${shortDate(d.createdAt, now)}`}
        </p>
        <h3>{d.title}</h3>
        <NoteLink path={d.path} className="kbb-d-open">
          Open the claim
        </NoteLink>
        <dl>
          {src && (
            <>
              <dt>Said in</dt>
              <dd>
                <NoteLink path={src.id} className="link-title">
                  {src.title}
                </NoteLink>
                {src.date && ` · ${shortDate(src.date, now)}`}
              </dd>
            </>
          )}
          {concepts.length > 0 && (
            <>
              <dt>About</dt>
              <dd>{concepts.map((c) => c.title).join(", ")}</dd>
            </>
          )}
          {d.areaIds.length > 0 && (
            <>
              <dt>In</dt>
              <dd>{d.areaIds.map(areaTitle).join(", ")}</dd>
            </>
          )}
          {d.sensitivity && (
            <>
              <dt>Sensitivity</dt>
              <dd>{d.sensitivity}</dd>
            </>
          )}
        </dl>
      </div>
    ) : (
      <p className="kbb-quiet">This claim is no longer on the board.</p>
    );
  } else if (pick.type === "source") {
    const x = outline.sources.find((s) => s.id === pick.id);
    const by = x
      ? Object.entries(x.byArea)
          .filter(([id, n]) => n > 0 && outline.areas.some((a) => a.id === id && !a.parentId))
          .sort((a, b) => b[1] - a[1])
      : [];

    body = x ? (
      <div {...sourceCite(x)}>
        <p className="kbb-d-kicker">
          {x.kind ?? "Source"}
          {x.date && ` · ${shortDate(x.date, now)}`}
        </p>
        <h3>{x.title}</h3>
        {x.headline && <p className="kbb-d-text">{x.headline}</p>}
        <NoteLink path={x.id} className="kbb-d-open">
          Open the source
        </NoteLink>
        <dl>
          <dt>Gave</dt>
          <dd>
            {plural(x.claims, "claim")}
            {x.decisions > 0 && `, ${plural(x.decisions, "decision")}`}
            {x.risks > 0 && `, ${plural(x.risks, "risk")}`}
          </dd>
          {by.length > 0 && (
            <>
              <dt>To</dt>
              <dd>{by.map(([id, n]) => `${areaTitle(id)} (${n})`).join(", ")}</dd>
            </>
          )}
        </dl>
      </div>
    ) : (
      <p className="kbb-quiet">This source is no longer on the board.</p>
    );
  } else if (pick.type === "list") {
    // In the order the board gave them, so the list reads like the cards it continues.
    const rows = pick.paths ? pick.paths.flatMap((path) => dots.get(path) ?? []) : null;

    body = (
      <>
        {pick.caption && <p className="kbb-d-kicker">{pick.caption}</p>}
        <h3>{pick.title}</h3>
        {rows ? (
          <ul className="kbb-d-list">
            {rows.map((d) => (
              <li key={d.path} {...claimCite(d)}>
                <button
                  type="button"
                  data-g={groupOf(d.kind)}
                  onClick={() => onPick({ type: "claim", path: d.path, from: pick })}
                >
                  <small>{kindLabel(d.kind)}</small>
                  {d.title}
                </button>
              </li>
            ))}
          </ul>
        ) : pick.scope ? (
          <ClaimPager scope={pick.scope} />
        ) : null}
      </>
    );
  } else {
    const area = outline.areas.find((a) => a.id === pick.areaId);
    body = area ? (
      <>
        <p className="kbb-d-kicker">{area.title}</p>
        <Findings area={area} />
      </>
    ) : null;
  }

  return (
    <aside className="kbb-detail kbb-hud" aria-label="Details" data-camera-ignore>
      <button
        type="button"
        className="kbb-d-close"
        aria-label="Close details"
        onClick={() => onPick(null)}
      >
        <X size={16} aria-hidden="true" />
      </button>
      {body}
    </aside>
  );
}
