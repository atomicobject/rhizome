// Specs › Atlas (SPEC-0143 US4, DESIGN D8): one tile per spec, grouped by kind in id order, one
// square per story in authored order coloured by derived delivery state. Lenses swap what the
// tiles show on the same coordinates; pointing at a recent effort traces the specs it crossed.
import { Fragment, useState } from "react";
import { Segmented, useViewParams, usePageNavigation } from "@rhizome/kit";
import { ledgerRows } from "./lib/model.mjs";
import { ChartBox, useChart } from "./lib/chart.tsx";
import type { Context } from "./data.tsx";
import {
  STATE_LABEL,
  StateLegend,
  StoryLink,
  Twin,
  VIEW,
  ViewLink,
  day,
  noteRef,
  plural,
} from "./parts.tsx";
import { LedgerTable } from "./ledger.tsx";

export type LedgerRow = ReturnType<typeof ledgerRows>[number];

export const KINDS = [
  "ProductSpec",
  "ExperienceSpec",
  "TechnicalSpec",
  "OperationsSpec",
  "ProcessSpec",
];
export const kindLabel = (kind: string) => kind.replace(/Spec$/, "") || kind;
const shortId = (id: string) => id.replace(/^[A-Za-z]+-/, "");
const faded = (status: string) => status === "archived" || status === "superseded";
const CELL: Record<string, string> = {
  satisfied: "aed-s-satisfied",
  delivered: "aed-s-delivered",
  "in-flight": "aed-s-inflight",
  ready: "aed-s-ready",
  draft: "aed-s-draft",
};

/** Specs in atlas order: kind regions, then id. */
export function atlasOrder(rows: LedgerRow[]) {
  const rank = (k: string) => (KINDS.includes(k) ? KINDS.indexOf(k) : KINDS.length);
  return [...rows].sort(
    (a, b) => rank(a.kind) - rank(b.kind) || a.id.localeCompare(b.id, undefined, { numeric: true }),
  );
}

/** Each effort's specs, from the ledger rows, so a route lights exactly the specs it crossed. */
export function routes(rows: LedgerRow[]) {
  const out = new Map<
    string,
    { name: string; id: string; date: string | null; specs: Set<string> }
  >();
  for (const r of rows)
    for (const e of r.efforts) {
      const route = out.get(e.path) ?? {
        name: e.name,
        id: e.id,
        date: e.date ?? null,
        specs: new Set<string>(),
      };
      route.specs.add(r.id);
      out.set(e.path, route);
    }
  return out;
}

export function Cells({ row, link }: { row: LedgerRow; link?: boolean }) {
  return (
    <span className="aed-cells">
      {row.stories.map((s) =>
        link ? (
          <StoryLink
            key={s.id}
            story={{ id: s.id, path: row.path }}
            specKind={row.kind}
            className={`aed-cell ${CELL[s.state.key]}`}
          >
            <span className="aed-sr">
              {s.id} {s.title}: {s.state.label}
            </span>
          </StoryLink>
        ) : (
          <i key={s.id} className={`aed-cell ${CELL[s.state.key]}`} />
        ),
      )}
    </span>
  );
}

function tileText(row: LedgerRow) {
  const counts = new Map<string, number>();
  for (const s of row.stories) counts.set(s.state.key, (counts.get(s.state.key) ?? 0) + 1);
  const parts = [...counts].map(([k, n]) => `${n} ${STATE_LABEL[k]?.toLowerCase() ?? k}`);
  return `${row.id} ${row.title}\n${row.stories.length ? `${plural(row.stories.length, "story", "stories")}: ${parts.join(", ")}` : "No stories"}\n${plural(row.efforts.length, "effort")}${row.lastUpdated ? `; updated ${day(row.lastUpdated)}` : ""}${faded(row.status) ? `\n${row.status}` : ""}`;
}

export function AtlasTab({ ctx }: { ctx: Context }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const rows = atlasOrder(ledgerRows(ctx));
  const lens = params.lens === "efforts" || params.lens === "updated" ? params.lens : "status";
  const pinned = typeof params.effort === "string" ? params.effort : null;
  const [pointing, setPointing] = useState<string | null>(null);
  const all = routes(rows);
  const tracing = pointing ?? pinned;
  const lit = tracing ? (all.get(tracing)?.specs ?? new Set<string>()) : null;
  const chart = useChart(rows.length);
  const maxEfforts = Math.max(1, ...rows.map((r) => r.efforts.length));
  const dated = rows
    .map((r) => r.lastUpdated)
    .filter(Boolean)
    .sort() as string[];
  const [oldest, newest] = [dated[0], dated[dated.length - 1]];
  const recency = (d: string | null) =>
    !d || !oldest || oldest === newest
      ? 0
      : (new Date(d).getTime() - new Date(oldest).getTime()) /
        (new Date(newest).getTime() - new Date(oldest).getTime());
  const recent = [...all.entries()]
    .filter(([, r]) => r.date)
    .sort((a, b) => String(b[1].date).localeCompare(String(a[1].date)))
    .slice(0, 12);
  let i = -1;
  const regions = KINDS.concat(rows.map((r) => r.kind).filter((k) => !KINDS.includes(k)))
    .filter((k, n, list) => list.indexOf(k) === n)
    .map((kind) => ({ kind, rows: rows.filter((r) => r.kind === kind) }))
    .filter((g) => g.rows.length);
  return (
    <>
      <div className="aed-filters">
        <Segmented
          label="Show"
          showLabel
          value={lens}
          onChange={(value) => nav.setViewParams({ lens: value === "status" ? null : value })}
          options={[
            { value: "status", label: "Story status" },
            { value: "efforts", label: "Efforts" },
            { value: "updated", label: "Last updated" },
          ]}
        />
        {lens === "status" ? (
          <div className="aed-legend">
            <StateLegend />
            <span>
              <i className="aed-mark aed-s-empty" aria-hidden="true" />
              No stories
            </span>
          </div>
        ) : null}
      </div>
      <div className="aed-atlas" data-tracing={lit ? "" : undefined}>
        <figure>
          <ChartBox chart={chart} label="Specs by kind">
            {regions.map((g) => (
              <div key={g.kind} className="aed-region">
                <p className="aed-region-name">
                  {kindLabel(g.kind)}
                  <span>{g.rows.length}</span>
                </p>
                <div className="aed-tiles">
                  {g.rows.map((row) => {
                    i++;
                    return (
                      <div
                        key={row.id}
                        className="aed-tile"
                        data-faded={faded(row.status) ? "" : undefined}
                        data-empty={row.stories.length ? undefined : ""}
                        data-lit={lit?.has(row.id) ? "" : undefined}
                        data-hot={chart.hot === i ? "" : undefined}
                        {...chart.item(i, tileText(row), () => nav.openNode(noteRef(row.path)))}
                      >
                        <span className="aed-tile-id">{shortId(row.id)}</span>
                        {lens === "status" ? (
                          <Cells row={row} />
                        ) : lens === "efforts" ? (
                          <span
                            className="aed-heat"
                            style={{
                              width: `${(row.efforts.length / maxEfforts) * 100}%`,
                              minWidth: row.efforts.length ? 3 : 0,
                            }}
                          />
                        ) : (
                          <span
                            className="aed-heat"
                            style={{
                              width: `${Math.max(4, recency(row.lastUpdated) * 100)}%`,
                              opacity: row.lastUpdated ? 1 : 0.2,
                            }}
                          />
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
          </ChartBox>
          <figcaption className="aed-cap">
            {lens === "status"
              ? "One tile per spec, grouped by kind in id order; one square per story in authored order, coloured by derived delivery state. Dashed, faded tiles are archived or superseded."
              : lens === "efforts"
                ? `Bar length is the number of efforts that touched the spec, as governing spec or frozen story, up to ${maxEfforts}.`
                : `Bar length is how recently the spec's last-updated date falls between ${day(oldest)} and ${day(newest)}; a faint stub has no date.`}{" "}
            Arrow keys move between tiles; Enter opens one.
          </figcaption>
          <Twin>
            <LedgerTable ctx={ctx} rows={rows} />
          </Twin>
        </figure>
        <aside className="aed-atlas-side" aria-label="Recent efforts">
          <h2 className="aed-group-head">Recent efforts</h2>
          <ul>
            {recent.map(([path, r]) => (
              <li key={path}>
                <button
                  type="button"
                  className="aed-atlas-effort"
                  aria-pressed={pinned === path}
                  onMouseEnter={() => setPointing(path)}
                  onMouseLeave={() => setPointing(null)}
                  onFocus={() => setPointing(path)}
                  onBlur={() => setPointing(null)}
                  onClick={() => nav.setViewParams({ effort: pinned === path ? null : path })}
                >
                  <span className="aed-muted aed-num">{day(r.date)}</span>
                  <span>
                    {r.name}
                    <span className="aed-sub">{plural(r.specs.size, "spec")}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
          <p className="aed-cap">
            Point at an effort to light the specs it crossed; select it to keep the route.{" "}
            <ViewLink view={VIEW.work} params={{ tab: "shipped" }}>
              All efforts
            </ViewLink>
          </p>
        </aside>
      </div>
    </>
  );
}

/** Where one spec sits: every spec as a small square, the subject in ink, specs it shares an effort with lit. */
export function Locator({ ctx, specId }: { ctx: Context; specId: string }) {
  const nav = usePageNavigation();
  const rows = atlasOrder(ledgerRows(ctx));
  const chart = useChart(rows.length);
  const near = new Set<string>();
  for (const route of routes(rows).values())
    if (route.specs.has(specId)) route.specs.forEach((id) => near.add(id));
  near.delete(specId);
  const kinds = [...new Set(rows.map((r) => r.kind))];
  return (
    <figure>
      <ChartBox chart={chart} label="Where this spec sits among all specs">
        <div className="aed-locator">
          {kinds.map((kind) => (
            <Fragment key={kind}>
              <span className="aed-locator-kind">{kindLabel(kind)}</span>
              <span className="aed-locator-cells">
                {rows.map((r, i) =>
                  r.kind !== kind ? null : (
                    <a
                      key={r.id}
                      data-here={r.id === specId ? "" : undefined}
                      data-lit={near.has(r.id) ? "" : undefined}
                      {...chart.item(
                        i,
                        `${r.id} ${r.title}${r.id === specId ? "\nThis spec" : near.has(r.id) ? "\nShares an effort" : ""}`,
                        () => nav.openNode(noteRef(r.path)),
                      )}
                    />
                  ),
                )}
              </span>
            </Fragment>
          ))}
        </div>
      </ChartBox>
      <figcaption className="aed-cap">
        This spec in ink among {plural(rows.length, "spec")}
        {near.size > 0 && `; the ${plural(near.size, "spec")} that share an effort with it in teal`}
        .
      </figcaption>
    </figure>
  );
}
