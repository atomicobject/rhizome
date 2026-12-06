// An area board's typed lenses, each with its own aggregation (SCALE.md): a risk matrix of
// counts with the top claims on demand, a decision timeline binned over the data's own range,
// and a kind breakdown. Plus the area's summary, live stats and findings, failing ones marked.
import { useState } from "react";
import { BarList, Fact, Facts, NoteLink, Section } from "@rhizome/kit";
import type { AreaVM, ClaimScope } from "../vault/model.ts";
import { Badge, TooBig, TopClaims } from "./cards.tsx";
import {
  confidenceLabel,
  decisionTimeline,
  findingProblems,
  kindBreakdown,
  kindLabel,
  plural,
  riskMatrix,
  type Bin,
} from "./model.ts";

const SERIES = { statements: 1, intent: 2, risks: 3, other: 4 };

const scoped = (scope: ClaimScope, product: string): ClaimScope =>
  product ? { ...scope, product } : scope;

/** The area's own judgment beside its live facts. */
export function AreaFacts({ area }: { area: AreaVM }) {
  const s = area.stats;

  return (
    <div className="kbb-areahead">
      <p className={area.summary ? "kbb-lede" : "kbb-lede kbb-quiet"}>
        {area.summary || "No summary yet."}
      </p>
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
            <li key={i} data-failing={problems.length > 0 || undefined}>
              <span>{f.text}</span>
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

/** Risk-group kinds by stored confidence. A cell shows its count; opening it fetches its top 3. */
export function RiskMatrixLens({ area, product }: { area: AreaVM; product: string }) {
  const m = riskMatrix(area.stats);
  const [open, setOpen] = useState<{ kind: string; confidence: string } | null>(null);

  return (
    <Section
      title="Risks by confidence"
      info="Risks, hypotheses and open questions among this area's claims, by stored confidence. Open a cell for its first claims."
      empty={m ? null : "No risks, hypotheses or questions in this area."}
    >
      {() =>
        m && (
          <>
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
                      const on = open?.kind === r.kind && open.confidence === c;
                      const heat = n && m.max ? 6 + (34 * n) / m.max : 0;

                      return (
                        <td key={c}>
                          <button
                            type="button"
                            aria-pressed={on}
                            aria-label={`${kindLabel(r.kind)}, ${confidenceLabel(c)}: ${n ?? "count not loaded"}`}
                            style={{
                              background: `color-mix(in srgb, var(--kind-risks) ${heat}%, transparent)`,
                            }}
                            disabled={n === 0}
                            onClick={() => setOpen(on ? null : { kind: r.kind, confidence: c })}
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
            {open && (
              <div className="kbb-drill">
                <p className="kbb-drill-head">
                  {kindLabel(open.kind)} · {confidenceLabel(open.confidence)}
                </p>
                <TopClaims scope={scoped({ areaId: area.id, ...open }, product)} />
              </div>
            )}
          </>
        )
      }
    </Section>
  );
}

/** Decisions per week or month over the area's own range; a bin lists its first decisions. */
export function TimelineLens({ area, product }: { area: AreaVM; product: string }) {
  const t = decisionTimeline(area.stats);
  const [bin, setBin] = useState<Bin | null>(null);
  const decisions = t?.series === "decisions";

  return (
    <Section
      title={decisions ? "Decisions over time" : "Claims over time"}
      caption={
        t && !decisions
          ? "Decision counts by month are not available, so this shows all member claims."
          : undefined
      }
      empty={t ? null : "No dated claims in this area."}
    >
      {() =>
        t && (
          <>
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
                        aria-pressed={bin?.key === b.key}
                        onClick={() => setBin(bin?.key === b.key ? null : b)}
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
            {bin && (
              <div className="kbb-drill">
                <p className="kbb-drill-head">
                  Decisions {t.unit === "week" ? `in the week of ${bin.label}` : `in ${bin.label}`}
                </p>
                <TopClaims
                  key={bin.key}
                  scope={scoped(
                    t.unit === "week"
                      ? { areaId: area.id, kind: "decision", week: bin.key }
                      : { areaId: area.id, kind: "decision", month: bin.month ?? bin.key },
                    product,
                  )}
                />
              </div>
            )}
          </>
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
