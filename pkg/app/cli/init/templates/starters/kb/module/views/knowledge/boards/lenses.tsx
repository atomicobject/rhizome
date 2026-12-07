// An area board's typed lenses, each with its own aggregation (SCALE.md): a matrix of risk-group
// counts by confidence, a decision timeline binned over the data's own range, and a kind
// breakdown. A cell or bin lists its claims in the details panel. Plus the area's summary, live
// stats and findings, failing ones marked.
import { useState } from "react";
import { BarList, Fact, Facts, NoteLink, Section } from "@rhizome/kit";
import type { AreaVM, ClaimDotVM, ClaimScope, SourceVM } from "../vault/model.ts";
import { Badge, TooBig } from "./cards.tsx";
import { claimTimeline, findingProse } from "./layout.ts";
import { usePick } from "./marks.tsx";
import { findingCite } from "../lib/cite.ts";
import {
  confidenceLabel,
  decisionTimeline,
  findingProblems,
  kindBreakdown,
  kindLabel,
  plural,
  riskMatrix,
} from "./model.ts";

const SERIES = { statements: 1, intent: 2, risks: 3, other: 4 };

const scoped = (scope: ClaimScope, product: string): ClaimScope =>
  product ? { ...scope, product } : scope;

/** The area's own judgment beside its live facts. `clamp` folds the summary to three lines
 * with a toggle, for a phone. */
export function AreaFacts({ area, clamp = false }: { area: AreaVM; clamp?: boolean }) {
  const s = area.stats;
  const [more, setMore] = useState(false);

  return (
    <div className="kbb-areahead">
      <p
        className={area.summary ? "kbb-lede" : "kbb-lede kbb-quiet"}
        data-clamp={(clamp && !more) || undefined}
      >
        {area.summary || "No summary yet."}
      </p>
      {clamp && area.summary && (
        <button type="button" className="kbb-toggle" onClick={() => setMore(!more)}>
          {more ? "Less" : "More"}
        </button>
      )}
      <div className="kbb-foot">
        <Badge area={area} />
        {s.changedCitations > 0 && (
          <span className="kbb-badge" data-state="stale">
            {plural(s.changedCitations, "cited claim")} changed
          </span>
        )}
        {s.newSources > 0 && (
          <span className="kbb-badge">{plural(s.newSources, "new source")}</span>
        )}
        <TooBig area={area} />
      </div>
      <Facts>
        <Fact value={s.members.toLocaleString("en-US")}>claims</Fact>
        <Fact value={s.openRisks.toLocaleString("en-US")} tone={s.openRisks ? "risk" : undefined}>
          open risks
        </Fact>
        <Fact value={s.decisions.toLocaleString("en-US")}>decisions</Fact>
        {s.restricted > 0 && (
          <Fact value={s.restricted.toLocaleString("en-US")}>restricted, counted above</Fact>
        )}
      </Facts>
    </div>
  );
}

export function Findings({ area }: { area: AreaVM }) {
  if (!area.findings.length) return null;

  return (
    <Section title="Findings" count={area.findings.length}>
      <ol className="kbb-findings">
        {area.findings.map((f, i) => {
          const problems = findingProblems(f);

          return (
            <li
              key={i}
              data-failing={problems.length > 0 || undefined}
              {...findingCite(area.id, f, i)}
            >
              <span>{findingProse(f.text)}</span>
              {problems.length > 0 && <span className="kbb-problem">{problems.join("; ")}</span>}
              {f.citations.length > 0 && (
                <span className="kbb-cites">
                  {f.citations.map((c) => (
                    <NoteLink
                      key={c.path}
                      path={c.path}
                      className="kbb-cite"
                      data-problem={c.problem}
                      title={c.problem ? `${c.title} (${c.problem})` : c.title}
                    >
                      {c.title}
                    </NoteLink>
                  ))}
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </Section>
  );
}

/** Risk-group kinds (risks, hypotheses, questions) by stored confidence. A cell lists its claims. */
export function RiskMatrixLens({
  area,
  product,
  dots,
}: {
  area: AreaVM;
  product: string;
  dots: ClaimDotVM[] | null;
}) {
  const m = riskMatrix(area.stats);
  const pick = usePick();

  const list = (kind: string, confidence: string) =>
    pick({
      type: "list",
      title: `${kindLabel(kind)} · ${confidenceLabel(confidence)}`,
      caption: area.title,
      ...(dots
        ? {
            paths: dots
              .filter(
                (d) =>
                  d.areaIds.includes(area.id) &&
                  d.kind === kind &&
                  (d.confidence ?? "") === confidence,
              )
              .map((d) => d.path),
          }
        : { scope: scoped({ areaId: area.id, kind, confidence }, product) }),
    });

  return (
    <Section
      title="Risks, hypotheses and questions by confidence"
      info="This area's risks, hypotheses and open questions, by stored confidence. Open a cell to list its claims."
      empty={m ? null : "No risks, hypotheses or questions in this area."}
    >
      {() =>
        m && (
          <table className="kbb-matrix">
            <thead>
              <tr>
                <th />
                {m.cols.map((c) => (
                  <th key={c} scope="col">
                    {confidenceLabel(c)}
                  </th>
                ))}
                <th scope="col">All</th>
              </tr>
            </thead>
            <tbody>
              {m.rows.map((r, ri) => (
                <tr key={r.kind}>
                  <th scope="row">{kindLabel(r.kind)}</th>
                  {m.cols.map((c, ci) => {
                    const n = m.cells[ri][ci];
                    const heat = n && m.max ? 6 + (34 * n) / m.max : 0;

                    return (
                      <td key={c}>
                        <button
                          type="button"
                          aria-label={`${kindLabel(r.kind)}, ${confidenceLabel(c)}: ${n ?? "count not loaded"}`}
                          style={{
                            background: `color-mix(in srgb, var(--kind-risks) ${heat}%, transparent)`,
                          }}
                          disabled={!n}
                          onClick={() => list(r.kind, c)}
                        >
                          {n === null ? "·" : n ? n.toLocaleString("en-US") : ""}
                        </button>
                      </td>
                    );
                  })}
                  <td className="kbb-total">{r.total.toLocaleString("en-US")}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )
      }
    </Section>
  );
}

export type AreaTimeline = {
  unit: "week" | "month";
  series: "decisions" | "claims";
  bins: {
    key: string;
    label: string;
    count: number;
    tick: boolean;
    /** The claims in the bin, when the board holds them. */
    paths?: string[];
    month?: string | null;
  }[];
  max: number;
  /** "source" when every decision is dated by its source, "added" when by when it was added. */
  basis: "source" | "mixed" | "added";
  /** Decisions dated by when they were added, for want of a dated source. */
  byAdded: number;
};

/**
 * An area's decisions over time: from its claims, each dated by its source, when the board holds
 * them; else the outline's weekly or monthly counts, which go by when each claim was added.
 */
export function areaTimeline(
  area: AreaVM,
  dots: ClaimDotVM[] | null,
  sources: SourceVM[],
): AreaTimeline | null {
  if (dots) {
    const t = claimTimeline(
      dots.filter((d) => d.areaIds.includes(area.id)),
      sources,
      ["decision"],
    );

    return (
      t && {
        ...t,
        series: "decisions",
        basis: !t.byAdded ? "source" : t.bySource ? "mixed" : "added",
      }
    );
  }

  const t = decisionTimeline(area.stats);

  return t && { ...t, basis: "added", byAdded: 0 };
}

const BASIS = {
  source: "Each decision on the date of the source it came from.",
  added: "By the date each was added to the knowledge base, not when it was said.",
};

/** Decisions per week or month over the area's own range; a bin lists its decisions. */
export function TimelineLens({
  area,
  product,
  t,
}: {
  area: AreaVM;
  product: string;
  t: AreaTimeline | null;
}) {
  const pick = usePick();
  const decisions = t?.series === "decisions";

  return (
    <Section
      title={decisions ? "Decisions over time" : "Claims over time"}
      caption={
        !t
          ? undefined
          : !decisions
            ? "Decision counts by month are not available, so this shows all member claims, by the date each was added."
            : t.basis === "mixed"
              ? `By the date of each decision's source; ${plural(t.byAdded, "decision")} without a dated source by the date added.`
              : BASIS[t.basis]
      }
      empty={t ? null : "No dated claims in this area."}
    >
      {() =>
        t && (
          <div
            className="kbb-timeline"
            role="list"
            aria-label={`${decisions ? "Decisions" : "Claims"} per ${t.unit}`}
          >
            {t.bins.map((b) => {
              const label = `${b.label}: ${plural(b.count, decisions ? "decision" : "claim")}`;

              const bar = (
                <>
                  <i style={{ blockSize: `${t.max ? (b.count / t.max) * 100 : 0}%` }} />
                  <span className="kbb-tick">{b.tick ? b.label : ""}</span>
                </>
              );

              return (
                <span role="listitem" key={b.key} className="kbb-bin">
                  {decisions && b.count > 0 ? (
                    <button
                      type="button"
                      title={label}
                      aria-label={label}
                      onClick={() =>
                        pick({
                          type: "list",
                          title: `Decisions ${t.unit === "week" ? `in the week of ${b.label}` : `in ${b.label}`}`,
                          caption: area.title,
                          ...(b.paths
                            ? { paths: b.paths }
                            : {
                                scope: scoped(
                                  t.unit === "week"
                                    ? { areaId: area.id, kind: "decision", week: b.key }
                                    : {
                                        areaId: area.id,
                                        kind: "decision",
                                        month: b.month ?? b.key,
                                      },
                                  product,
                                ),
                              }),
                        })
                      }
                    >
                      {bar}
                    </button>
                  ) : (
                    <span title={label} aria-label={label}>
                      {bar}
                    </span>
                  )}
                </span>
              );
            })}
          </div>
        )
      }
    </Section>
  );
}

export function KindLens({ area }: { area: AreaVM }) {
  const rows = kindBreakdown(area.stats.byKind);

  return (
    <Section title="Kinds" empty={rows.length ? null : "No claims in this area yet."}>
      <BarList
        className="kbb-kinds"
        label="Claims by kind"
        items={rows.flatMap((g) =>
          g.kinds.map((k) => ({
            key: k.kind,
            label: kindLabel(k.kind),
            value: k.count,
            display: k.count.toLocaleString("en-US"),
            series: SERIES[g.group],
          })),
        )}
      />
      <p className="kbb-legend">
        {rows.map((g) => (
          <span key={g.group}>
            <i data-group={g.group} />
            {g.label} {g.total.toLocaleString("en-US")}
          </span>
        ))}
      </p>
    </Section>
  );
}
