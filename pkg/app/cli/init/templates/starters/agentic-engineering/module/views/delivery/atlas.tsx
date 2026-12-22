// Specs › Atlas (SPEC-0143 US4): the same specs laid out by kind, in id order, so the whole contract
// is in view at once. Every tile names its spec and shows how far its stories have come, how many
// efforts touched it, or when it last changed. Picking an effort lights the specs it crossed.
import type { ReactNode } from "react";
import { Band, Ledger, Row, usePageNavigation, useViewParams } from "@rhizome/kit";
import { ledgerRows, retiredSpec } from "./lib/model.mjs";
import type { Context, SpecRow } from "./data.tsx";
import { SpecLeaf } from "./leaves.tsx";
import {
  RECORD,
  SpecMark,
  StoryBar,
  day,
  kindLabel,
  plural,
  useOpenRecord,
  useOpenRow,
} from "./parts.tsx";

const KINDS = ["ProductSpec", "ExperienceSpec", "TechnicalSpec", "OperationsSpec", "ProcessSpec"];

/** Each effort's specs, so a route lights exactly the specs it crossed; the latest effort first. */
function routes(rows: SpecRow[]) {
  const out = new Map<string, { path: string; name: string; date: string; specs: Set<string> }>();
  for (const r of rows)
    for (const e of r.efforts) {
      const route = out.get(e.path) ?? {
        path: e.path,
        name: e.name,
        date: e.date ?? "",
        specs: new Set<string>(),
      };
      route.specs.add(r.id);
      out.set(e.path, route);
    }
  return [...out.values()].sort((a, b) => b.date.localeCompare(a.date));
}

/** What a tile shows under its name; nothing else means how far the stories have come. */
const LENSES = ["efforts", "updated"];

export function AtlasTab({ ctx, partial }: { ctx: Context; partial?: ReactNode }) {
  const params = useViewParams();
  const lens = LENSES.find((l) => l === params.lens) ?? "";
  const nav = usePageNavigation();
  const openRecord = useOpenRecord();
  const rows: SpecRow[] = (ledgerRows(ctx) as SpecRow[]).sort((a, b) =>
    a.id.localeCompare(b.id, undefined, { numeric: true }),
  );
  const kinds = [...new Set([...KINDS, ...rows.map((r) => r.kind)])]
    .map((kind) => ({ kind, rows: rows.filter((r) => r.kind === kind) }))
    .filter((k) => k.rows.length);
  const all = routes(rows);
  const route = all.find((r) => r.path === params.effort);
  const most = Math.max(1, ...rows.map((r) => r.efforts.length));
  const selection = useOpenRow({
    ids: kinds.flatMap((k) => k.rows.map((r) => r.id)),
    first: route && kinds.flatMap((k) => k.rows).find((r) => route.specs.has(r.id))?.id,
    param: RECORD,
  });
  const open = ctx.specsById.get(selection.selected ?? "");
  const shows = (r: SpecRow) =>
    lens === "efforts" ? (
      <span className="aed-tile-line">
        <i className="aed-heat" style={{ inlineSize: `${(r.efforts.length / most) * 60}%` }} />
        {r.efforts.length ? plural(r.efforts.length, "effort") : "No effort"}
      </span>
    ) : lens === "updated" ? (
      <span className="aed-tile-line">{r.lastUpdated ? day(r.lastUpdated) : "No date"}</span>
    ) : r.stories.length ? (
      <StoryBar states={r.stories.map((s) => s.state.key)} small />
    ) : (
      <span className="aed-tile-line">No stories</span>
    );
  return (
    <Ledger
      className="aed-atlas"
      label="Specs by kind"
      what="specs"
      partial={partial}
      columns={[
        {
          label: (
            <span className="aed-pick">
              <label className="aed-pick">
                Tiles show
                <select
                  value={lens}
                  onChange={(e) => nav.setViewParams({ lens: e.target.value || null })}
                >
                  <option value="">stories</option>
                  <option value="efforts">efforts</option>
                  <option value="updated">last change</option>
                </select>
              </label>
              <label className="aed-pick">
                {route ? `${plural(route.specs.size, "spec")} touched by` : "Highlight"}
                <select
                  value={route?.path ?? ""}
                  onChange={(e) =>
                    nav.setViewParams({ effort: e.target.value || null, [RECORD]: null })
                  }
                >
                  <option value="">an effort…</option>
                  {all.map((r) => (
                    <option key={r.path} value={r.path}>
                      {r.name}
                      {r.date && `, ${day(r.date)}`}
                    </option>
                  ))}
                </select>
              </label>
            </span>
          ),
        },
      ]}
      selection={selection}
      leaf={open && <SpecLeaf ctx={ctx} spec={open} />}
    >
      {kinds.flatMap((k) => [
        <Band key={k.kind} title={kindLabel(k.kind)} count={k.rows.length} />,
        ...k.rows.map((r) => (
          <Row
            key={r.id}
            id={r.id}
            wrap
            className={
              route && !route.specs.has(r.id)
                ? "aed-off"
                : retiredSpec(r)
                  ? "aed-retired"
                  : undefined
            }
            mark={<SpecMark spec={r} />}
            title={r.title}
            detail={shows(r)}
            {...openRecord({ path: r.path })}
          />
        )),
      ])}
    </Ledger>
  );
}
