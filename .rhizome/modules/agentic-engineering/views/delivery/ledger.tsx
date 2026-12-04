// Specs › Ledger (SPEC-0143 US4): one row per spec, story cells in authored order coloured by
// derived delivery state, and the efforts that touched it as ticks on one shared time axis.
// Its twin is the same rows as numerals. A `state` param lists exactly the stories in a state.
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { ledgerRows } from "./lib/model.mjs";
import type { Context } from "./data.tsx";
import { Cells, kindLabel, type LedgerRow } from "./atlas.tsx";
import {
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

/** Effort ticks on the ledger's shared axis: ink when landed, hollow while in flight. */
function Ticks({ row, from, to }: { row: LedgerRow; from: number; to: number }) {
  const w = 160;
  const x = (d: string) => 4 + ((new Date(d).getTime() - from) / Math.max(1, to - from)) * (w - 8);
  const dated = row.efforts.filter((e) => e.date);
  return (
    <svg
      width={w}
      height={14}
      role="img"
      aria-label={dated.map((e) => `${e.id} ${day(e.date)}`).join(", ") || "No efforts"}
    >
      <line x1={0} x2={w} y1={7} y2={7} stroke="var(--border-faint)" />
      {dated.map((e) => {
        const flying =
          e.position === "in-review" || e.position === "on-branch" || e.position === "landed-open";
        return (
          <rect
            key={e.path}
            x={x(e.date!) - 1.5}
            y={2}
            width={3}
            height={10}
            rx={1}
            fill={flying ? "var(--surface)" : "var(--text)"}
            stroke={flying ? "var(--aed-inflight)" : "none"}
          >
            <title>{`${e.id} ${e.name}, ${day(e.date)}`}</title>
          </rect>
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
  const from = dates.length ? new Date(dates[0]).getTime() : Date.now();
  const to = Math.max(Date.now(), dates.length ? new Date(dates[dates.length - 1]).getTime() : 0);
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
      </div>
      <div className="aed-table-wrap">
        <table className="aed-table" aria-label="Contract ledger">
          <thead>
            <tr>
              <th>Spec</th>
              <th>Stories</th>
              <th>Efforts, {day(dates[0])} to now</th>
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
                  <Ticks row={r} from={from} to={to} />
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
        Story cells open the story on its spec page. Effort ticks sit at each effort's landing date
        (or its authored date when Git was not read) on one axis shared by every row; hollow ticks
        are still in flight. Open counts stories that are not satisfied.
      </p>
      <Twin label="Show as numbers">
        <LedgerTable ctx={ctx} rows={rows} />
      </Twin>
    </>
  );
}
