// The review-rounds line on the effort page: one point per scored round of the effort's Review
// Ledger, in ledger order, with the whole ledger as its table twin.
import { reviewRounds } from "./lib/model.mjs";
import { ChartBox, useChart } from "./lib/chart.tsx";
import { Twin } from "./parts.tsx";

/** Review rounds as a score line, with the ledger as its table twin. */
export function RoundLine({ rounds }: { rounds: ReturnType<typeof reviewRounds>["rounds"] }) {
  const pts = rounds.filter((r) => r.score !== null);
  const chart = useChart(pts.length);
  const max = Math.max(...pts.map((r) => r.max ?? r.score ?? 0));
  const min = Math.min(...pts.map((r) => r.score ?? 0));
  const lo = Math.max(0, Math.floor(min - (max - min) * 0.2));
  const W = Math.max(280, Math.min(chart.width || 560, 720));
  const H = 140;
  const pad = { l: 32, r: 16, t: 14, b: 26 };
  const x = (i: number) =>
    pad.l + (pts.length === 1 ? 0 : (i * (W - pad.l - pad.r)) / (pts.length - 1));
  const y = (v: number) => pad.t + (1 - (v - lo) / Math.max(1e-9, max - lo)) * (H - pad.t - pad.b);
  const ticks = [lo, (lo + max) / 2, max];
  return (
    <figure className="aed-rounds">
      <ChartBox chart={chart} label="Review score by round">
        <svg width={W} height={H} viewBox={`0 0 ${W} ${H}`} role="presentation">
          {ticks.map((t) => (
            <g key={t}>
              <line className="aed-gridline" x1={pad.l} x2={W - pad.r} y1={y(t)} y2={y(t)} />
              <text className="aed-axis" x={pad.l - 6} y={y(t) + 4} textAnchor="end">
                {Number(t.toFixed(1))}
              </text>
            </g>
          ))}
          <polyline
            className="aed-line"
            points={pts.map((r, i) => `${x(i)},${y(r.score!)}`).join(" ")}
          />
          {pts.map((r, i) => (
            <g key={i}>
              <circle
                className="aed-pt"
                cx={x(i)}
                cy={y(r.score!)}
                r={chart.hot === i ? 6 : 4.5}
                {...chart.item(
                  i,
                  `Round ${r.round}: ${r.score}${r.max ? `/${r.max}` : ""}${r.reviewer ? `, ${r.reviewer}` : ""}${r.findings ? `\n${r.findings}` : ""}`,
                )}
              />
              <text className="aed-axis" x={x(i)} y={H - 8} textAnchor="middle">
                {r.round}
              </text>
            </g>
          ))}
        </svg>
      </ChartBox>
      <figcaption className="aed-cap">
        Score each review round recorded, left to right in ledger order; higher is better. Rounds
        without a score are left out of the line and kept in the table.
      </figcaption>
      <Twin>
        <table className="aed-table">
          <thead>
            <tr>
              <th>Round</th>
              <th>Reviewer</th>
              <th>Score</th>
              <th>Verdict</th>
              <th>Findings</th>
              <th>Head</th>
            </tr>
          </thead>
          <tbody>
            {rounds.map((r, i) => (
              <tr key={i}>
                <td data-label="Round">{r.round}</td>
                <td data-label="Reviewer">{r.reviewer}</td>
                <td data-label="Score" className="aed-num">
                  {r.score ?? ""}
                  {r.max ? `/${r.max}` : ""}
                </td>
                <td data-label="Verdict">{r.verdict}</td>
                <td data-label="Findings">{r.findings}</td>
                <td data-label="Head" className="aed-id">
                  {r.head}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </Twin>
    </figure>
  );
}
