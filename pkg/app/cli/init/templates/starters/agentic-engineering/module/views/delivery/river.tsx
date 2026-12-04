// Work › Shipped (SPEC-0143 US3): one dot per landed effort in its landing week, week totals
// above, dashed release rules with their tags, dot style by what the effort left open; the list
// beneath groups by week or by release. Long empty stretches fold to a short gap.
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { cadence } from "./lib/model.mjs";
import { ChartBox, useChart } from "./lib/chart.tsx";
import type { Context } from "./data.tsx";
import { RecordLink, Twin, day, plural } from "./parts.tsx";

type Week = ReturnType<typeof cadence>["weeks"][number];
type Landed = Week["efforts"][number];

const DOT: Record<string, { cls: string; label: string }> = {
  done: { cls: "aed-dot-clean", label: "Closed clean" },
  "to-settle": { cls: "aed-dot-unchecked", label: "Left items to settle" },
  "checks-owed": { cls: "aed-dot-owed", label: "Left checks owed" },
};
const ACTIVE = { cls: "aed-dot-active", label: "Reopened or in flight" };
const dotOf = (ctx: Context, path: string) => DOT[ctx.positions.get(path)?.key ?? ""] ?? ACTIVE;

/** Weeks with long empty stretches folded: 3+ empty weeks become one gap column. */
function fold(weeks: Week[]) {
  const out: ({ kind: "week"; week: Week } | { kind: "gap"; weeks: number })[] = [];
  for (let i = 0; i < weeks.length;) {
    let j = i;
    while (j < weeks.length && !weeks[j].efforts.length) j++;
    if (j - i >= 3) {
      out.push({ kind: "gap", weeks: j - i });
      i = j;
    } else {
      out.push({ kind: "week", week: weeks[i] });
      i++;
    }
  }
  return out;
}

function River({ ctx, data }: { ctx: Context; data: ReturnType<typeof cadence> }) {
  const nav = usePageNavigation();
  const cols = fold(data.weeks);
  const marks: { e: Landed; x: number; y: number }[] = [];
  const chart = useChart(data.weeks.reduce((n, w) => n + w.efforts.length, 0));
  const width = Math.max(320, chart.width || 900);
  const gaps = cols.filter((c) => c.kind === "gap").length;
  // Gaps take 30px while weeks are wider; on a narrow page they shrink to a week's width so the
  // whole timeline fits without scrolling.
  const wide = Math.floor((width - 8 - gaps * 30) / Math.max(1, cols.length - gaps));
  const colW = Math.max(
    16,
    Math.min(96, wide >= 30 ? wide : Math.floor((width - 8) / Math.max(1, cols.length))),
  );
  // Narrow weeks pack their dots closer so a phone-width page still shows every week.
  const step = colW >= 26 ? 10 : 8;
  const r = step === 10 ? 3.6 : 3;
  const perRow = Math.max(2, Math.min(6, Math.floor((colW - 6) / step)));
  const tallest = Math.max(1, ...data.weeks.map((w) => Math.ceil(w.efforts.length / perRow)));
  // Release labels sit in up to two rows above the tallest stack, clear of the tab bar.
  const top = 52;
  const base = top + tallest * step + 6;
  const height = base + 22;
  const xs = new Map<string, number>();
  const colX: number[] = [];
  let x = 4;
  for (const c of cols) {
    colX.push(x);
    if (c.kind === "week") {
      xs.set(c.week.start, x);
      c.week.efforts.forEach((e, i) => {
        marks.push({
          e,
          x: x + (i % perRow) * step + step / 2,
          y: base - 6 - Math.floor(i / perRow) * step,
        });
      });
    }
    x += c.kind === "week" ? colW : Math.min(colW, 30);
  }
  const ruleX = (date: string) => {
    const week = data.weeks.find((w) => w.start <= date && date < addDays(w.start, 7));
    return week && xs.has(week.start)
      ? xs.get(week.start)! + Math.min(colW - 1, perRow * step + 2)
      : null;
  };
  // Each tag keeps its rule. Its label takes the first of two rows where it clears the label before
  // it; with no room in either, it joins the label to its left ("v0.53.0, v0.54.0").
  const CH = 6.4;
  const spanOf = (at: number, text: string) => {
    const w = text.length * CH;
    const anchor = at - w / 2 < 0 ? "start" : at + w / 2 > x ? "end" : "middle";
    const left = anchor === "start" ? at : anchor === "end" ? at - w : at - w / 2;
    return { anchor, left, right: left + w } as const;
  };
  const rules: { x: number; xs: number[]; names: string[]; row: number }[] = [];
  const ends = [-Infinity, -Infinity];
  for (const t of [...data.tags].sort((a, b) => a.date.localeCompare(b.date))) {
    const rx = ruleX(t.date.slice(0, 10));
    if (rx === null) continue;
    const span = spanOf(rx, t.name);
    const row = ends.findIndex((end) => span.left >= end + 6);
    const last = rules[rules.length - 1];
    if (row < 0 && last) {
      last.xs.push(rx);
      last.names.push(t.name);
      ends[last.row] = spanOf(last.x, last.names.join(", ")).right;
      continue;
    }
    rules.push({ x: rx, xs: [rx], names: [t.name], row: Math.max(0, row) });
    ends[Math.max(0, row)] = span.right;
  }
  // Axis labels (weeks and folded gaps) are thinned so none overlaps the one before it.
  let lastEnd = -Infinity;
  const labelled = new Set<number>();
  cols.forEach((c, k) => {
    const start = c.kind === "week" ? colX[k] : colX[k] + Math.min(colW, 30) / 2 - 15;
    if (start < lastEnd + 6) return;
    labelled.add(k);
    lastEnd = start + (c.kind === "week" ? 40 : 30);
  });
  let i = -1;
  return (
    <ChartBox chart={chart} label="Efforts landed per week" className="aed-river">
      <svg width={x + 4} height={height} role="presentation">
        <line className="aed-base" x1={0} x2={x} y1={base} y2={base} />
        {rules.map((rule) => (
          <g key={rule.names.join()}>
            {rule.xs.map((rx, j) => (
              <line
                key={j}
                className="aed-rule"
                x1={rx}
                x2={rx}
                y1={16 + rule.row * 13}
                y2={base}
              />
            ))}
            <text
              x={rule.x}
              y={12 + rule.row * 13}
              textAnchor={spanOf(rule.x, rule.names.join(", ")).anchor}
              className="aed-axis"
            >
              {rule.names.join(", ")}
            </text>
          </g>
        ))}
        {cols.map((c, k) =>
          c.kind === "gap" ? (
            labelled.has(k) && (
              <text
                key={`gap-${k}`}
                x={colX[k] + Math.min(colW, 30) / 2}
                y={base + 15}
                textAnchor="middle"
                className="aed-axis"
              >
                {c.weeks} wk
              </text>
            )
          ) : (
            <g key={c.week.start}>
              {c.week.efforts.length > 0 && (
                <text
                  x={xs.get(c.week.start)! + (Math.min(perRow, c.week.efforts.length) * step) / 2}
                  y={base - 10 - Math.ceil(c.week.efforts.length / perRow) * step}
                  textAnchor="middle"
                  className="aed-week-n"
                >
                  {c.week.efforts.length}
                </text>
              )}
              {labelled.has(k) && (
                <text x={xs.get(c.week.start)!} y={base + 15} className="aed-axis">
                  {day(c.week.start)}
                </text>
              )}
            </g>
          ),
        )}
        {marks.map((m) => {
          i++;
          const dot = dotOf(ctx, m.e.path);
          return (
            <g
              key={m.e.path}
              {...chart.item(
                i,
                `${m.e.name}\nLanded ${day(m.e.date)}${m.e.source !== "git" ? ` (${m.e.source})` : ""}\n${dot.label}`,
                () => nav.openNode({ notePath: m.e.path, kind: "note" }),
              )}
            >
              <circle className="aed-dot-ring" cx={m.x} cy={m.y} r={r + 2.4} />
              <circle className={dot.cls} cx={m.x} cy={m.y} r={r} />
            </g>
          );
        })}
      </svg>
    </ChartBox>
  );
}

const addDays = (iso: string, n: number) =>
  new Date(new Date(`${iso}T00:00:00Z`).getTime() + n * 86400000).toISOString().slice(0, 10);

function Legend() {
  return (
    <p className="aed-legend">
      {[...Object.values(DOT), ACTIVE].map((d) => (
        <span key={d.cls}>
          <svg width="12" height="12" aria-hidden="true">
            <circle className={d.cls} cx="6" cy="6" r="4" />
          </svg>
          &nbsp;{d.label}
        </span>
      ))}
    </p>
  );
}

/** D8's record-completeness row for a landed effort: what its record carries, in five marks. */
function Completeness({ ctx, path }: { ctx: Context; path: string }) {
  const e = ctx.effortsByPath.get(path);
  if (!e) return null;
  const pr =
    e.pullRequests.length > 0 ||
    Boolean(ctx.history?.closures?.[path]?.pr ?? ctx.history?.efforts?.[path]?.pr);
  const marks = [
    ["governing spec", e.governingSpecs.length > 0],
    ["frozen stories", (e.frozenStories ?? []).length > 0],
    ["plan approver", Boolean(e.planApprovedBy || e.planApprovalSection)],
    ["pull request", pr],
    ["clean closure", ctx.positions.get(path)?.key === "done"],
  ] as const;
  const missing = marks.filter(([, yes]) => !yes).map(([label]) => label);
  const text = missing.length ? `Missing: ${missing.join(", ")}` : "Record complete";
  return (
    <span className="aed-complete" role="img" aria-label={text} title={text}>
      {marks.map(([label, yes]) => (
        <i key={label} data-yes={yes ? "" : undefined} />
      ))}
    </span>
  );
}

/** Groups for the list: weeks newest first, or releases by the first tag on or after landing. */
function groups(data: ReturnType<typeof cadence>, by: string) {
  const landed = data.weeks.flatMap((w) => w.efforts).sort((a, b) => b.date.localeCompare(a.date));
  if (by === "release") {
    const tags = [...data.tags].sort((a, b) => a.date.localeCompare(b.date));
    const out = new Map<string, Landed[]>();
    for (const e of landed) {
      const tag = tags.find((t) => t.date >= e.date);
      const key = tag ? `${tag.name} · ${day(tag.date)}` : "Not yet in a release";
      out.set(key, [...(out.get(key) ?? []), e]);
    }
    return [...out];
  }
  return [...data.weeks]
    .reverse()
    .filter((w) => w.efforts.length)
    .map(
      (w) =>
        [
          `Week of ${day(w.start)}`,
          [...w.efforts].sort((a, b) => b.date.localeCompare(a.date)),
        ] as [string, Landed[]],
    );
}

export function ShippedTab({ ctx }: { ctx: Context }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const data = cadence(ctx);
  const by = params.group === "release" && data.tags.length ? "release" : "week";
  // Efforts a root, import, or batch-closing commit added or closed: its date is not when they landed.
  const bulk = new Map<string, { why: string; n: number }>();
  for (const e of data.weeks.flatMap((w) => w.efforts)) {
    const h = ctx.history;
    const c = h?.closures?.[e.path]?.bulk ? h.closures[e.path] : h?.efforts?.[e.path];
    if (c?.bulk) bulk.set(c.sha, { why: c.bulk, n: (bulk.get(c.sha)?.n ?? 0) + 1 });
  }
  return (
    <>
      {!data.enough ? (
        <p className="aed-cap">
          {plural(data.landed, "effort")} landed so far. The chart {data.needs.toLowerCase()}
        </p>
      ) : (
        <figure>
          <River ctx={ctx} data={data} />
          <Legend />
          <figcaption className="aed-cap">
            One dot per effort in the week it landed, {plural(data.landed, "effort")} in all; the
            number is the week's total, and dashed lines are release tags.
            {bulk.size > 0 &&
              ` ${[...bulk].map(([sha, b]) => `${plural(b.n, "effort")} came through ${b.why} (${sha.slice(0, 8)})`).join("; ")}, whose date is not when they landed, so closed-at or the commit that added them dates them instead.`}
          </figcaption>
          <details className="aed-twin">
            <summary>About this chart</summary>
            <p className="aed-cap">
              A complete effort lands when the commit that closed it reached the default branch;
              without one, the commit that added it, or its closed-at or created-at date, which the
              tooltip names. Three or more empty weeks fold into one gap. Arrow keys move between
              dots; Enter opens one.
            </p>
          </details>
          <Twin>
            <table className="aed-table">
              <thead>
                <tr>
                  <th>Week</th>
                  <th className="aed-r">Landed</th>
                  <th>Efforts</th>
                </tr>
              </thead>
              <tbody>
                {data.weeks.map((w) => (
                  <tr key={w.start}>
                    <td data-label="Week">{day(w.start)}</td>
                    <td data-label="Landed" className="aed-r">
                      {w.efforts.length}
                    </td>
                    <td data-label="Efforts">{w.efforts.map((e) => e.name).join("; ")}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </Twin>
        </figure>
      )}
      <div className="aed-filters">
        {data.tags.length > 0 && (
          <Segmented
            label="Group by"
            showLabel
            value={by}
            onChange={(value) =>
              nav.setViewParams({ group: value === "release" ? "release" : null })
            }
            options={[
              { value: "week", label: "Week" },
              { value: "release", label: "Release" },
            ]}
          />
        )}
        <span>
          Marks after each effort show what its record carries: governing spec, frozen stories, plan
          approver, pull request, clean closure.
        </span>
      </div>
      {groups(data, by).map(([label, efforts]) => (
        <section key={label} className="aed-group" aria-label={label}>
          <h3 className="aed-group-head">
            {label} <span className="aed-muted">{efforts.length}</span>
          </h3>
          <ul className="aed-rows">
            {efforts.map((e) => {
              const effort = ctx.effortsByPath.get(e.path);
              return (
                <li key={e.path} className="aed-row-head">
                  <RecordLink path={e.path}>{e.name}</RecordLink>
                  <span className="aed-id">{e.id}</span>
                  <span className="aed-row-end aed-row-meta">
                    {effort?.governingSpecs.length ? (
                      <span className="aed-id">{effort.governingSpecs.slice(0, 2).join(" ")}</span>
                    ) : null}
                    {effort?.pullRequests.length ? (
                      <span>{effort.pullRequests.join(" ")}</span>
                    ) : null}
                    <span className="aed-num">{day(e.date)}</span>
                    <Completeness ctx={ctx} path={e.path} />
                  </span>
                </li>
              );
            })}
          </ul>
        </section>
      ))}
    </>
  );
}
