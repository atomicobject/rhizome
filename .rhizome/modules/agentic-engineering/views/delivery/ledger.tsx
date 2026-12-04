// Specs › Ledger (SPEC-0143 US4): one row per spec, story cells in authored order coloured by
// derived delivery state, and the efforts that touched it as ticks on one shared time axis.
// Its twin is the same rows as numerals. A `state` param lists exactly the stories in a state.
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { ledgerRows } from "./lib/model.mjs";
import type { Context } from "./data.tsx";
import { Cells, kindLabel, type LedgerRow } from "./atlas.tsx";
import {
  About,
  RecordLink,
  STATE_LABEL,
  STATE_ORDER,
  StateLegend,
  StateMark,
  StoryLink,
  Twin,
  VIEW,
  ViewLink,
  day,
  plural,
} from "./parts.tsx";

const touched = (r: LedgerRow) =>
  [r.lastUpdated, ...r.efforts.map((e) => e.date)].filter(Boolean).sort().pop() ?? "";
const countOf = (r: LedgerRow, key: string) => r.stories.filter((s) => s.state.key === key).length;

const SORTS: Record<string, (a: LedgerRow, b: LedgerRow) => number> = {
  open: (a, b) => b.open - a.open || touched(b).localeCompare(touched(a)),
  touched: (a, b) => touched(b).localeCompare(touched(a)),
  id: (a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }),
};

type Axis = { from: number; to: number; months: number[] };
const TRACK = 200;
/** Where a date falls on the shared track; dates before its start sit at the left edge. */
const atX = (axis: Axis, t: number) =>
  4 + (Math.max(0, t - axis.from) / Math.max(1, axis.to - axis.from)) * (TRACK - 8);

/** The shared track's time span: about six months back, with a mark at each month's start. */
function axisOf(dates: string[]): Axis {
  const to = Date.now();
  const first = dates.length ? new Date(dates[0]).getTime() : to;
  const from = Math.max(first, to - 183 * 86_400_000);
  const months: number[] = [];
  const m = new Date(from);
  for (let d = Date.UTC(m.getUTCFullYear(), m.getUTCMonth() + 1, 1); d < to;) {
    months.push(d);
    const n = new Date(d);
    d = Date.UTC(n.getUTCFullYear(), n.getUTCMonth() + 1, 1);
  }
  return { from, to, months };
}

/** The month names over the track, each centred on its span; a span too narrow for a name has none. */
function MonthAxis({ axis }: { axis: Axis }) {
  return (
    <svg width={TRACK} height={14} aria-hidden="true" className="aed-month-axis">
      {axis.months.map((m, i) => {
        const start = atX(axis, m);
        const end = atX(axis, axis.months[i + 1] ?? axis.to);
        return end - start < 20 ? null : (
          <text key={m} x={(start + end) / 2} y={11} textAnchor="middle">
            {new Date(m).toLocaleString("en", { month: "short", timeZone: "UTC" })}
          </text>
        );
      })}
    </svg>
  );
}

/** One effort tick as the track draws it: ink when landed, hollow while in flight. */
function Tick({ flying, x = 1.5 }: { flying: boolean; x?: number }) {
  return (
    <rect
      x={x - 1.5}
      y={2}
      width={3}
      height={10}
      rx={1}
      fill={flying ? "var(--surface)" : "var(--text)"}
      stroke={flying ? "var(--aed-inflight)" : "none"}
    />
  );
}

/** The track's key and span, in the legend above the rows. */
function TickKey({ axis }: { axis: Axis }) {
  return (
    <p className="aed-legend">
      {[false, true].map((flying) => (
        <span key={String(flying)}>
          <svg width="5" height="14" aria-hidden="true">
            <Tick flying={flying} x={2.5} />
          </svg>
          &nbsp;{flying ? "Effort in flight" : "Effort landed"}
        </span>
      ))}
      <span>Efforts from {day(new Date(axis.from).toISOString())} to now</span>
    </p>
  );
}

/** Effort ticks on the ledger's shared axis: ink when landed, hollow while in flight. */
function Ticks({ row, axis }: { row: LedgerRow; axis: Axis }) {
  const w = TRACK;
  const x = (d: string) => atX(axis, new Date(d).getTime());
  const dated = row.efforts.filter((e) => e.date);
  return (
    <svg
      width={w}
      height={14}
      role="img"
      aria-label={dated.map((e) => `${e.id} ${day(e.date)}`).join(", ") || "No efforts"}
    >
      {axis.months.map((m) => (
        <line
          key={m}
          x1={atX(axis, m)}
          x2={atX(axis, m)}
          y1={0}
          y2={14}
          stroke="var(--border-faint)"
        />
      ))}
      <line x1={0} x2={w} y1={7} y2={7} stroke="var(--border-faint)" />
      {dated.map((e) => {
        const flying =
          e.position === "in-review" || e.position === "on-branch" || e.position === "landed-open";
        return (
          <g key={e.path}>
            <title>{`${e.id} ${e.name}, ${day(e.date)}`}</title>
            <Tick flying={flying} x={x(e.date!)} />
          </g>
        );
      })}
    </svg>
  );
}

/** The same rows as numerals: the ledger's and the atlas's table twin. */
export function LedgerTable({ ctx, rows }: { ctx: Context; rows: LedgerRow[] }) {
  void ctx;
  return (
    <div className="aed-table-wrap">
      <table className="aed-table">
        <thead>
          <tr>
            <th>Spec</th>
            <th>Kind</th>
            <th>Status</th>
            {STATE_ORDER.map((s) => (
              <th key={s} className="aed-r">
                {STATE_LABEL[s]}
              </th>
            ))}
            <th className="aed-r">Efforts</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.id}>
              <td>
                <RecordLink path={r.path}>{r.title}</RecordLink>{" "}
                <span className="aed-id">{r.id}</span>
              </td>
              <td data-label="Kind">{kindLabel(r.kind)}</td>
              <td data-label="Status">{r.status}</td>
              {STATE_ORDER.map((s) => (
                <td key={s} data-label={STATE_LABEL[s]} className="aed-r">
                  {countOf(r, s)}
                </td>
              ))}
              <td data-label="Efforts" className="aed-r">
                {r.efforts.length}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** Exactly the stories in one derived state, grouped by spec: what a count elsewhere opens. */
function StateList({ rows, state }: { rows: LedgerRow[]; state: string }) {
  const groups = rows
    .map((r) => ({ r, stories: r.stories.filter((s) => s.state.key === state) }))
    .filter((g) => g.stories.length);
  const total = groups.reduce((n, g) => n + g.stories.length, 0);
  return (
    <>
      <p className="aed-filters">
        <StateMark
          state={state}
          label={`${plural(total, "story", "stories")} ${STATE_LABEL[state]?.toLowerCase()}`}
        />
        <ViewLink view={VIEW.specs} params={{ tab: "ledger" }}>
          Show every spec
        </ViewLink>
      </p>
      {groups.map(({ r, stories }) => (
        <section key={r.id} className="aed-group" aria-label={r.title}>
          <h3 className="aed-group-head">
            <RecordLink path={r.path}>{r.title}</RecordLink>
            <span className="aed-id">{r.id}</span>
          </h3>
          <ul className="aed-rows">
            {stories.map((s) => (
              <li key={s.id} className="aed-row-head">
                <StoryLink
                  story={{ id: s.id, path: r.path }}
                  specKind={r.kind}
                  className="aed-title"
                >
                  {s.title}
                </StoryLink>
                <span className="aed-id">{s.id}</span>
                <span className="aed-row-end aed-muted">{s.state.reason}</span>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </>
  );
}

export function LedgerTab({ ctx }: { ctx: Context }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const all = ledgerRows(ctx);
  const state = typeof params.state === "string" && STATE_LABEL[params.state] ? params.state : null;
  if (state) return <StateList rows={all} state={state} />;
  const sort = typeof params.sort === "string" && SORTS[params.sort] ? params.sort : "open";
  const rows = [...all].sort(SORTS[sort]);
  const dates = rows
    .flatMap((r) => r.efforts.map((e) => e.date))
    .filter(Boolean)
    .sort() as string[];
  const axis = axisOf(dates);
  const earlier = dates.filter((d) => new Date(d).getTime() < axis.from).length;
  return (
    <>
      <div className="aed-filters">
        <Segmented
          label="Sort by"
          showLabel
          value={sort}
          onChange={(value) => nav.setViewParams({ sort: value === "open" ? null : value })}
          options={[
            { value: "open", label: "Open work" },
            { value: "touched", label: "Last touched" },
            { value: "id", label: "Id" },
          ]}
        />
        <StateLegend />
        <TickKey axis={axis} />
      </div>
      {/* Below 900px the header row hides, so the month scale sits above the rows instead. */}
      <div className="aed-ledger-scale" aria-hidden="true">
        <MonthAxis axis={axis} />
      </div>
      <div className="aed-table-wrap">
        <table className="aed-table" aria-label="Contract ledger">
          <thead>
            <tr>
              <th>Spec</th>
              <th>Stories</th>
              <th className="aed-track-head">
                Efforts
                <MonthAxis axis={axis} />
              </th>
              <th className="aed-r">Open stories</th>
              <th className="aed-r">Touched</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr
                key={r.id}
                style={
                  r.status === "archived" || r.status === "superseded"
                    ? { opacity: 0.6 }
                    : undefined
                }
              >
                <td>
                  <RecordLink path={r.path}>{r.title}</RecordLink>
                  <span className="aed-sub">
                    <span className="aed-id">{r.id}</span> · {kindLabel(r.kind)} · {r.status}
                  </span>
                </td>
                <td data-label="Stories" style={{ maxWidth: 220 }}>
                  {r.stories.length ? (
                    <Cells row={r} link />
                  ) : (
                    <span className="aed-faint">No stories</span>
                  )}
                </td>
                <td data-label="Efforts">
                  <Ticks row={r} axis={axis} />
                </td>
                <td data-label="Open stories" className="aed-r">
                  {r.open}
                </td>
                <td data-label="Touched" className="aed-r">
                  {day(touched(r))}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="aed-cap">
        Ticks mark when each effort landed, on one axis for every spec.
        {earlier > 0 && ` ${plural(earlier, "earlier effort")} sit at the left edge.`}
        <About>
          A tick sits at the effort's landing date, or its authored date when Git was not read.
          Story cells open the story on its spec page. Open counts stories that are not satisfied.
        </About>
      </p>
      <Twin label="Show as numbers">
        <LedgerTable ctx={ctx} rows={rows} />
      </Twin>
    </>
  );
}
