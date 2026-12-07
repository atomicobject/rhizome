// Full sub-boards drilled into from the overview's "What's decided, what's still open"
// (Ledger) and "Where it came from" (Sources) cards.
import type { CSSProperties } from "react";
import type { AreaVM, ClaimDotVM, SourceVM, VaultOutline } from "../vault/model.ts";
import { groupOf } from "../lib/kinds.ts";
import { PHONE, useFrame, useMasonry, useWorld } from "./canvas.tsx";
import { ledger, sourceBins, type LedgerGroup } from "./layout.ts";
import { plural, shortDate } from "./model.ts";
import { claimCite, sourceCite } from "../lib/cite.ts";

const fmt = (n: number) => n.toLocaleString("en-US");

const SHAPES: Record<string, string> = {
  meeting: "talk",
  "raw-transcript": "talk",
  transcript: "talk",
  call: "talk",
  interview: "talk",
};

/** Full decisions + open questions sub-board: every item under each top-level area, unclamped. */
export function LedgerSubBoard({
  outline,
  dots,
  picked,
  onOpenArea,
}: {
  outline: VaultOutline;
  dots: ClaimDotVM[] | null;
  picked: string;
  onOpenArea: (id: string, el: HTMLElement) => void;
}) {
  const frame = useFrame();
  const phone = frame.w < PHONE;
  const colW = phone ? Math.max(280, frame.w - 24) : Math.max(960, Math.min(1440, frame.w - 80));
  const margin = phone ? 12 : 40;
  const m = useMasonry(["ledger"], { colW, colGap: 0, rowGap: 0, margin });
  useWorld(m.packed.W, m.packed.H);
  const r = m.at.get("ledger")!;

  const said = new Map(outline.sources.map((x) => [x.id, x.date ?? ""]));
  const when = (d: ClaimDotVM) => (d.sourceId && said.get(d.sourceId)) || d.createdAt || "";
  const decided = dots ? ledger(dots, ["decision"], outline) : null;
  const open = dots ? ledger(dots, ["question"], outline) : null;
  const nd = dots
    ? dots.filter((d) => d.kind === "decision").length
    : (outline.byKind.decision ?? 0);
  const nq = dots
    ? dots.filter((d) => d.kind === "question").length
    : (outline.byKind.question ?? 0);
  const tops = outline.areas.filter((a) => !a.parentId);
  const areaById = new Map(outline.areas.map((a) => [a.id, a]));

  const renderGroup = (g: LedgerGroup) => {
    const newest = [...g.dots].sort((a, b) => (when(a) < when(b) ? 1 : when(a) > when(b) ? -1 : 0));
    const area = areaById.get(g.key);

    return (
      <div key={g.key} className="kbb-lg">
        {area ? (
          <button
            type="button"
            className="kbb-lg-title kbb-lg-link"
            onClick={(e) => onOpenArea(area.id, e.currentTarget)}
          >
            {g.title} <span className="kbb-sub-n">{fmt(g.dots.length)}</span>
          </button>
        ) : (
          <span className="kbb-lg-title">
            {g.title} <span className="kbb-sub-n">{fmt(g.dots.length)}</span>
          </span>
        )}
        <ul className="kbb-lg-rows kbb-lg-rows--full">
          {newest.map((d) => {
            const key = `claim:${d.path}`;

            return (
              <li
                key={d.path}
                data-pick={key}
                data-g={groupOf(d.kind)}
                data-on={picked === key || undefined}
                title={d.title}
                {...claimCite(d)}
              >
                {d.title}
              </li>
            );
          })}
        </ul>
      </div>
    );
  };

  const renderHalf = (
    label: string,
    groups: LedgerGroup[] | null,
    count: (a: AreaVM) => number,
    tone: string,
  ) => (
    <div className="kbb-half kbb-half--full">
      <h4>{label}</h4>
      {groups
        ? groups.map(renderGroup)
        : tops
            .filter((a) => count(a) > 0)
            .sort((a, b) => count(b) - count(a))
            .map((a) => (
              <div key={a.id} className="kbb-lg">
                <span className="kbb-lg-title">{a.title}</span>
                <span
                  className="kbb-count-bar"
                  data-g={tone}
                  style={{ inlineSize: `${Math.min(100, 8 + count(a))}%` }}
                >
                  {fmt(count(a))}
                </span>
              </div>
            ))}
    </div>
  );

  return (
    <div
      className="kbb-canvas-board"
      style={{ height: m.packed.H, visibility: m.ready ? undefined : "hidden" }}
    >
      <div ref={m.ref("ledger")} className="kbb-unit" style={{ left: r.x, top: r.y, width: colW }}>
        <article className="kbb-b kbb-ledger-full" data-kind="ledger">
          <header className="kbb-b-head">
            <h2 id="kbb-title" tabIndex={-1} data-board-title className="kbb-b-title">
              What&rsquo;s decided, what&rsquo;s still open
            </h2>
            <p className="kbb-b-sub">
              {plural(nd, "decision")} and {plural(nq, "open question")}, under each area that holds
              them
            </p>
          </header>
          <div className="kbb-portal kbb-ledger">
            {renderHalf("Decided", decided, (a) => a.stats.decisions, "intent")}
            {renderHalf("Still open", open, (a) => a.stats.byKind.question ?? 0, "risks")}
          </div>
        </article>
      </div>
    </div>
  );
}

/** Full sources timeline sub-board: wider readable source cards in time columns. */
export function SourcesSubBoard({ sources, picked }: { sources: SourceVM[]; picked: string }) {
  const frame = useFrame();
  const phone = frame.w < PHONE;
  const bins = sourceBins(sources, phone ? 2 : 8);
  const colW = phone
    ? Math.max(280, frame.w - 24)
    : Math.max(960, Math.min(1680, Math.max(frame.w - 80, bins.length * 220)));
  const margin = phone ? 12 : 40;
  const m = useMasonry(["sources"], { colW, colGap: 0, rowGap: 0, margin });
  useWorld(m.packed.W, m.packed.H);
  const r = m.at.get("sources")!;

  const claims = sources.reduce((n, x) => n + x.claims, 0);
  const days = sources.flatMap((x) => (x.date ? [x.date.slice(0, 10)] : [])).sort();
  const now = new Date();

  return (
    <div
      className="kbb-canvas-board"
      style={{ height: m.packed.H, visibility: m.ready ? undefined : "hidden" }}
    >
      <div ref={m.ref("sources")} className="kbb-unit" style={{ left: r.x, top: r.y, width: colW }}>
        <article className="kbb-b kbb-srcs-full" data-kind="sources">
          <header className="kbb-b-head">
            <h2 id="kbb-title" tabIndex={-1} data-board-title className="kbb-b-title">
              Where it came from
            </h2>
            <p className="kbb-b-sub">
              {plural(sources.length, "source")} gave {plural(claims, "claim")}
              {days.length > 1 &&
                days[0] !== days[days.length - 1] &&
                `, ${shortDate(days[0], now)} to ${shortDate(days[days.length - 1], now)}`}
            </p>
          </header>
          {bins.length ? (
            <div
              className="kbb-portal kbb-srcs kbb-srcs--full"
              style={{ "--n": phone ? 1 : bins.length } as CSSProperties}
            >
              {bins.map((b) => {
                const gave = b.sources.filter((x) => x.claims > 0);
                const quiet = b.sources.filter((x) => x.claims === 0);

                return (
                  <div key={b.key} className="kbb-src-col">
                    <span className="kbb-src-label">{b.label}</span>
                    <span className="kbb-src-stack kbb-src-stack--full">
                      {gave.map((x) => {
                        const key = `source:${x.id}`;

                        return (
                          <i
                            key={x.id}
                            data-pick={key}
                            data-on={picked === key || undefined}
                            data-shape={SHAPES[x.kind ?? ""] ?? "doc"}
                            {...sourceCite(x)}
                            title={`${x.title}${x.date ? `, ${x.date}` : ""}: ${plural(x.claims, "claim")}`}
                          >
                            <b>{x.title}</b>
                            <small>
                              {[
                                x.date && shortDate(x.date.slice(0, 10), now),
                                plural(x.claims, "claim"),
                              ]
                                .filter(Boolean)
                                .join(" · ")}
                            </small>
                          </i>
                        );
                      })}
                      {quiet.map((x) => {
                        const key = `source:${x.id}`;

                        return (
                          <i
                            key={x.id}
                            className="kbb-src-empty"
                            data-pick={key}
                            data-on={picked === key || undefined}
                            data-shape={SHAPES[x.kind ?? ""] ?? "doc"}
                            {...sourceCite(x)}
                            title={`${x.title}${x.date ? `, ${x.date}` : ""}: no claims yet`}
                          >
                            <b>{x.title}</b>
                            <small>no claims yet</small>
                          </i>
                        );
                      })}
                    </span>
                  </div>
                );
              })}
            </div>
          ) : (
            <p className="kbb-none">No sources yet</p>
          )}
        </article>
      </div>
    </div>
  );
}
