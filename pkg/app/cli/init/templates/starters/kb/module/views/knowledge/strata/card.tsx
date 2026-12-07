// The hover card for a pin (SPEC-0145 US8): what a source, or a period's sources, added by band,
// then the claims themselves when they are loaded (passed in as `claims`).
import type { ReactNode } from "react";
import { format, type Band } from "./layout.ts";
import { kindName, periodName, sourceKind, type PinItem, type SourceKind } from "./pins.ts";

export const GLYPH_CHAR: Record<SourceKind, string> = {
  meeting: "●",
  doc: "■",
  deck: "▲",
  other: "◆",
};

const nf = (n: number) => Math.round(n).toLocaleString("en-US");

export const plural = (n: number, word: string) => `${nf(n)} ${word}${n === 1 ? "" : "s"}`;

export function pinTitle(item: PinItem) {
  return item.gran ? periodName(item.gran, item.start) : item.sources[0].title;
}

export function pinLabel(item: PinItem) {
  const what = `${pinTitle(item)}: ${plural(item.claims, "claim")}`;

  return item.gran
    ? `${what} from ${plural(item.sources.length, "source")}. Zoom in.`
    : `${what}. Show its claims.`;
}

/** A pin's claims per band, biggest first. */
export function byBand(item: PinItem, bandOf: Map<string, string>): [string, number][] {
  const out = new Map<string, number>();

  for (const [id, n] of item.byArea) {
    const key = bandOf.get(id);

    if (key) out.set(key, (out.get(key) ?? 0) + n);
  }

  return [...out].sort((a, b) => b[1] - a[1]);
}

export function BandBar({ rows, bands }: { rows: [string, number][]; bands: Map<string, Band> }) {
  return (
    <>
      <span className="st-bar">
        {rows.map(([key, n]) => (
          <i key={key} style={{ flex: n, background: bands.get(key)?.color }} />
        ))}
      </span>
      <span className="st-by-area">
        {rows.slice(0, 8).map(([key, n]) => (
          <span key={key}>
            <i style={{ background: bands.get(key)?.color }} />
            {bands.get(key)?.title} {nf(n)}
          </span>
        ))}
      </span>
    </>
  );
}

export function PinCard({
  item,
  bandOf,
  bands,
  claims,
}: {
  item: PinItem;
  bandOf: Map<string, string>;
  bands: Map<string, Band>;
  claims: ReactNode;
}) {
  const rows = byBand(item, bandOf),
    first = item.sources[0];

  return (
    <>
      {item.gran ? (
        <span className="st-tip-k">
          {plural(item.sources.length, "source")} · {plural(item.claims, "claim")} added
        </span>
      ) : (
        <span className="st-tip-k">
          {GLYPH_CHAR[sourceKind(first.kind, first.id)]} {kindName(first.kind, first.id)} ·{" "}
          {format(first.day, { weekday: "long", month: "long", day: "numeric", year: "numeric" })} ·{" "}
          {plural(item.claims, "claim")}
        </span>
      )}
      <b className="st-tip-title">{pinTitle(item)}</b>
      {!item.gran && first.headline && first.headline !== first.title && (
        <i className="st-tip-sub">{first.headline}</i>
      )}
      {item.gran && (
        <span className="st-tip-sub">
          {[...item.byKind]
            .sort((a, b) => b[1] - a[1])
            .map(([kind, n]) =>
              plural(n, kind === "other" ? "other source" : kindName(kind).toLowerCase()),
            )
            .join(" · ")}
        </span>
      )}
      {rows.length > 0 && <BandBar rows={rows} bands={bands} />}
      {item.gran && (
        <>
          <span className="st-tip-k2">Biggest sources</span>
          <ul>
            {item.sources.slice(0, 5).map((s) => (
              <li key={s.id}>
                {GLYPH_CHAR[sourceKind(s.kind, s.id)]} {s.headline || s.title}{" "}
                <span className="st-tip-dim">
                  · {format(s.day, { month: "short", day: "numeric" })} · {nf(s.claims)}
                </span>
              </li>
            ))}
            {item.sources.length > 5 && (
              <li className="st-tip-dim">+{nf(item.sources.length - 5)} more</li>
            )}
          </ul>
        </>
      )}
      {claims}
      <span className="st-tip-go">
        {item.gran ? `Click to zoom into this ${item.gran} →` : `Click to see its claims →`}
      </span>
    </>
  );
}
