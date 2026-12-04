// Work › Shipped (SPEC-0143 US3): one dot per landed effort in its landing week, week totals
// above, dashed release rules with their tags, dot style by what the effort left open; the list
// beneath groups by week or by release. Long empty stretches fold to a short gap.
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { cadence, deliveredWith, liveEntry } from "./lib/model.mjs";
import { ChartBox, useChart } from "./lib/chart.tsx";
import type { Context } from "./data.tsx";
import { About, PrList, RecordLink, Twin, day, plural } from "./parts.tsx";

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
  // Each release week keeps its rule; tags in the same week share it and one label. A label takes the
  // first of two rows where it can start at or before its rule, inside the chart, without crossing
  // the label before it, so labels read in release order. With no room it joins the label before it
  // as a range centred on its rules, and a range that would still run past the right edge joins the
  // one before that.
  const CH = 6.4;
  const textOf = (names: string[]) =>
    names.length > 1 ? `${names[0]}–${names[names.length - 1]}` : names[0];
  const W = (text: string) => text.length * CH;
  const place = (at: number, text: string, floor: number) =>
    Math.max(floor, 0, Math.min(at - W(text) / 2, x - W(text)));
  const middle = (xs: number[]) => (xs[0] + xs[xs.length - 1]) / 2;
  type Rule = { xs: number[]; names: string[]; row: number; floor: number; left: number };
  const weeks: { rx: number; names: string[] }[] = [];
  for (const t of [...data.tags].sort((a, b) => a.date.localeCompare(b.date))) {
    const rx = ruleX(t.date.slice(0, 10));
    if (rx === null) continue;
    const same = weeks[weeks.length - 1];
    if (same?.rx === rx) same.names.push(t.name);
    else weeks.push({ rx, names: [t.name] });
  }
  const rules: Rule[] = [];
  let ends = [-Infinity, -Infinity];
  for (const { rx, names } of weeks) {
    const text = textOf(names);
    // A label never starts left of the one before it, in either row.
    const after = rules.length ? rules[rules.length - 1].left : -Infinity;
    const row = ends.findIndex((end) => {
      const left = place(rx, text, Math.max(end + 8, after));
      return left <= rx && left + W(text) <= x;
    });
    if (row >= 0 || !rules.length) {
      const r = Math.max(0, row);
      const floor = Math.max(ends[r] + 8, after);
      const left = place(rx, text, floor);
      rules.push({ xs: [rx], names: [...names], row: r, floor, left });
      ends[r] = left + W(text);
      continue;
    }
    let last = rules[rules.length - 1];
    last.xs.push(rx);
    last.names.push(...names);
    for (;;) {
      last.left = place(middle(last.xs), textOf(last.names), last.floor);
      if (last.left + W(textOf(last.names)) <= x || rules.length < 2) break;
      rules.pop();
      const before = rules[rules.length - 1];
      before.xs.push(...last.xs);
      before.names.push(...last.names);
      last = before;
    }
    ends = [0, 1].map((r) =>
      Math.max(
        -Infinity,
        ...rules.filter((u) => u.row === r).map((u) => u.left + W(textOf(u.names))),
      ),
    );
  }
  // Week dates are thinned so none overlaps another: weeks that hold efforts are labelled first,
  // then empty ones where room is left. A folded gap is never a date; its length sits on the line.
  const LABEL = 40;
  const labelX = (k: number) => Math.min(colX[k], x - LABEL);
  const labelled = new Set<number>();
  const taken: number[] = [];
  const weeksFirst = cols
    .map((c, k) => ({ c, k }))
    .filter(({ c }) => c.kind === "week")
    .sort(
      (a, b) =>
        Number(!(a.c.kind === "week" && a.c.week.efforts.length)) -
          Number(!(b.c.kind === "week" && b.c.week.efforts.length)) || a.k - b.k,
    );
  for (const { k } of weeksFirst) {
    const at = labelX(k);
    if (taken.some((t) => Math.abs(t - at) < LABEL + 6)) continue;
    labelled.add(k);
    taken.push(at);
  }
  let i = -1;
  return (
    <ChartBox chart={chart} label="Efforts landed per week" className="aed-river">
      <svg width={x + 4} height={height} role="presentation">
        {cols.map((c, k) => (
          <line
            key={`base-${k}`}
            className={c.kind === "gap" ? "aed-base aed-base-gap" : "aed-base"}
            x1={colX[k]}
            x2={colX[k] + (c.kind === "week" ? colW : Math.min(colW, 30))}
            y1={base}
            y2={base}
          />
        ))}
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
            <text x={rule.left} y={12 + rule.row * 13} className="aed-axis">
              {textOf(rule.names)}
              {rule.names.length > 1 && <title>{rule.names.join(", ")}</title>}
            </text>
          </g>
        ))}
        {cols.map((c, k) =>
          c.kind === "gap" ? (
            <text
              key={`gap-${k}`}
              x={colX[k] + Math.min(colW, 30) / 2}
              y={base - 5}
              textAnchor="middle"
              className="aed-gap-n"
            >
              {Math.min(colW, 30) >= 22 ? `${c.weeks}w` : ""}
              <title>{`${c.weeks} weeks with nothing landed`}</title>
            </text>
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
                <text x={labelX(k)} y={base + 15} className="aed-axis">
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

/** What a landed effort's record lacks, in faint words; nothing when it carries everything. */
function Completeness({ ctx, path, prs }: { ctx: Context; path: string; prs: string[] }) {
  const e = ctx.effortsByPath.get(path);
  if (!e) return null;
  const missing = [
    !e.governingSpecs.length && "no spec",
    !(e.frozenStories ?? []).length && "no frozen stories",
    !(e.planApprovedBy || e.planApprovalSection) && "no approver",
    !prs.length && "no PR",
  ].filter(Boolean);
  return missing.length ? <span className="aed-faint">{missing.join(" · ")}</span> : null;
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
            {plural(data.landed, "effort")} by the week each landed; dashed lines are releases.
            <About>
              A complete effort lands when the commit that closed it reached the default branch;
              without one, the commit that added it, or its closed-at or created-at date, which the
              tooltip names. Three or more empty weeks fold into one gap.
              {bulk.size > 0 &&
                ` ${[...bulk].map(([sha, b]) => `${plural(b.n, "effort")} came through ${b.why} (${sha.slice(0, 8)})`).join("; ")}, whose date is not when they landed, so closed-at or the commit that added them dates them instead.`}{" "}
              Arrow keys move between dots; Enter opens one.
            </About>
          </figcaption>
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
      </div>
      {groups(data, by).map(([label, efforts]) => (
        <section key={label} className="aed-group" aria-label={label}>
          <h3 className="aed-group-head">
            {label} <span className="aed-muted">{efforts.length}</span>
          </h3>
          <ul className="aed-rows">
            {efforts.map((e) => {
              const effort = ctx.effortsByPath.get(e.path);
              const delivered = effort ? deliveredWith(effort, ctx) : null;
              const prs = delivered?.pullRequests ?? [];
              // A landed effort a branch is changing again says so, as its dot does.
              const position = ctx.positions.get(e.path)?.key;
              const reopened =
                effort && (position === "in-review" || position === "on-branch")
                  ? liveEntry(effort, ctx)
                  : null;
              return (
                <li key={e.path} className="aed-row-head">
                  <RecordLink path={e.path}>{e.name}</RecordLink>
                  <span className="aed-id">{e.id}</span>
                  <span className="aed-row-end aed-row-meta">
                    {effort?.governingSpecs.length ? (
                      <span className="aed-id">{effort.governingSpecs.slice(0, 2).join(" ")}</span>
                    ) : null}
                    <Completeness ctx={ctx} path={e.path} prs={prs} />
                    <PrList prs={prs} prose={delivered?.prSource === "actual-delivered"} />
                    {reopened && (
                      <span className="aed-faint">
                        reopened
                        {reopened.ref.pr
                          ? ` · PR #${reopened.ref.pr.number} open`
                          : ` on ${reopened.ref.name}`}
                      </span>
                    )}
                    <span className="aed-num">{day(e.date)}</span>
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
