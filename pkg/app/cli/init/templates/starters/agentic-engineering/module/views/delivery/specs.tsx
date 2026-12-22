// Specs (SPEC-0143 US4): every spec with how far its stories have come, the ready stories no effort
// has frozen, the same specs as an atlas by kind, and feature areas when the repository has any.
import { useEffect, type ReactNode } from "react";
import {
  Answer,
  Band,
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { ledgerRows, readyBySpec } from "./lib/model.mjs";
import { useDelivery, type Context, type SpecRow } from "./data.tsx";
import { AtlasTab } from "./atlas.tsx";
import { SpecLeaf } from "./leaves.tsx";
import { StoryList, useStorySelection } from "./stories.tsx";
import {
  Page,
  RECORD,
  RecordLink,
  STATE_LABEL,
  SpecMark,
  StoryBar,
  VIEW,
  ViewLink,
  day,
  kindLabel,
  plural,
  useHeaderLine,
  useOpenRecord,
  useTab,
  useOpenRow,
  noticeOf,
} from "./parts.tsx";

type Area = {
  id: string;
  title: string;
  summary?: string | null;
  owner?: string | null;
  specs: { id: string }[];
  ref: { notePath: string };
};
const AREAS = `query AgenticEngineeringAreas { featureArea(first: 500) { id title summary owner specs { id } ref { notePath } } }`;

/** When the spec, or an effort on it, last moved. */
const changed = (r: SpecRow) =>
  [r.lastUpdated, ...r.efforts.map((e) => e.date)].filter(Boolean).sort().pop() ?? "";

type Sort = "changed" | "open" | "kind" | "name";
const SORTS: Record<Sort, (a: SpecRow, b: SpecRow) => number> = {
  changed: (a, b) => changed(b).localeCompare(changed(a)),
  open: (a, b) => b.open - a.open,
  kind: (a, b) => a.kind.localeCompare(b.kind),
  name: (a, b) => a.title.localeCompare(b.title),
};
const DOWN: Sort[] = ["changed", "open"];

/** The bands: specs in force first, then what is proposed, then what is retired. */
const STATUS_ORDER = ["active", "proposed", "draft", "archived", "superseded"];
const statusRank = (s: string) => (STATUS_ORDER.indexOf(s) + 1 || STATUS_ORDER.length) - 1;

function SpecItem({ row, date = row.lastUpdated }: { row: SpecRow; date?: string | null }) {
  const openRecord = useOpenRecord();
  return (
    <Row
      id={row.id}
      mark={<SpecMark spec={row} />}
      title={row.title}
      {...openRecord({ path: row.path })}
    >
      {kindLabel(row.kind)}
      {row.stories.length ? (
        <StoryBar states={row.stories.map((s) => s.state.key)} small />
      ) : (
        "No stories"
      )}
      {day(date)}
    </Row>
  );
}

const SPEC_COLUMNS = [
  { label: "Spec" },
  { label: "Kind", width: "84px", narrow: "hide" as const },
  { label: "Stories", width: "128px", narrow: "hide" as const },
  { label: "Changed", width: "76px", align: "end" as const },
];

function SpecList({ ctx, partial }: { ctx: Context; partial?: ReactNode }) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const rows: SpecRow[] = ledgerRows(ctx);
  const sort: Sort = Object.keys(SORTS).includes(String(params.sort))
    ? (params.sort as Sort)
    : "changed";
  const statuses = [...new Set(rows.map((r) => r.status))].sort(
    (a, b) => statusRank(a) - statusRank(b),
  );
  const bands = statuses.map((status) => ({
    status,
    rows: rows.filter((r) => r.status === status).sort(SORTS[sort]),
  }));
  const selection = useOpenRow({
    ids: bands.flatMap((b) => b.rows.map((r) => r.id)),
    param: RECORD,
  });
  const open = ctx.specsById.get(selection.selected ?? "");
  const count = (key: string) =>
    rows.reduce((n, r) => n + r.stories.filter((s) => s.state.key === key).length, 0);
  const settle = count("delivered");
  const ready = readyBySpec(ctx).reduce((n, g) => n + g.stories.length, 0);
  const columns = SPEC_COLUMNS.map((c, i) => {
    const by = (["name", "kind", "open", "changed"] as const)[i];
    return {
      ...c,
      sort:
        sort === by
          ? DOWN.includes(by)
            ? ("descending" as const)
            : ("ascending" as const)
          : undefined,
      onSort: () => nav.setViewParams({ sort: by === "changed" ? null : by }, { replace: true }),
    };
  });
  return (
    <Ledger
      label="Specs"
      what="specs"
      partial={partial}
      answer={
        settle + ready > 0 && (
          <Answer
            verdict={
              settle
                ? `${plural(settle, "story", "stories")} ${settle === 1 ? "has" : "have"} landed and ${settle === 1 ? "waits" : "wait"} to be settled.`
                : `${plural(ready, "story", "stories")} ${ready === 1 ? "is" : "are"} ready, with no effort yet.`
            }
          >
            {settle > 0 &&
              ready > 0 &&
              `${ready} more ${ready === 1 ? "is" : "are"} ready, with no effort yet. `}
            {settle > 0 && (
              <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }} className="aed-link">
                Settle them
              </ViewLink>
            )}
            {settle > 0 && ready > 0 && " or "}
            {ready > 0 && (
              <ViewLink view={VIEW.specs} params={{ tab: "next" }} className="aed-link">
                {settle ? "pick what is next" : "Pick what is next"}
              </ViewLink>
            )}
          </Answer>
        )
      }
      columns={columns}
      selection={selection}
      leaf={open && <SpecLeaf ctx={ctx} spec={open} />}
    >
      {bands.flatMap((b) => [
        <Band
          key={b.status}
          title={b.status.replace(/^./, (c) => c.toUpperCase())}
          count={b.rows.length}
        />,
        ...b.rows.map((r) => <SpecItem key={r.id} row={r} date={changed(r)} />),
      ])}
    </Ledger>
  );
}

/** Exactly the stories in one derived state: what a count elsewhere opens. */
function StateList({ ctx, state, partial }: { ctx: Context; state: string; partial?: ReactNode }) {
  const nav = usePageNavigation();
  const rows: SpecRow[] = ledgerRows(ctx);
  const ids = rows.flatMap((r) => r.stories.filter((s) => s.state.key === state).map((s) => s.id));
  const selection = useStorySelection(ctx, ids);
  return (
    <StoryList
      ctx={ctx}
      label={STATE_LABEL[state]}
      ids={ids}
      selection={selection}
      partial={partial}
      head={
        <>
          <b>{plural(ids.length, "story", "stories")}</b> {STATE_LABEL[state]?.toLowerCase()}.{" "}
          <button
            type="button"
            className="aed-text-button"
            onClick={() => nav.setViewParams({ state: null, story: null })}
          >
            Show every spec
          </button>
        </>
      }
    >
      {!ids.length && <Empty title={`No story is ${STATE_LABEL[state]?.toLowerCase()}`} />}
    </StoryList>
  );
}

function NextTab({ ctx, partial }: { ctx: Context; partial?: ReactNode }) {
  const groups = readyBySpec(ctx);
  const ids = groups.flatMap((g) => g.stories.map((s: { id: string }) => s.id));
  const selection = useStorySelection(ctx, ids);
  return (
    <StoryList
      ctx={ctx}
      label="Ready stories"
      ids={ids}
      selection={selection}
      partial={partial}
      head={
        <>
          <b>{plural(ids.length, "ready story", "ready stories")}</b> no effort has taken
          {groups.length > 0 && `, in ${plural(groups.length, "spec")}`}
        </>
      }
    >
      {!ids.length && (
        <Empty title="No ready story waits for an effort">
          A story shows here once its spec marks it ready, until an effort takes it. Archived and
          superseded specs are left out.
        </Empty>
      )}
    </StoryList>
  );
}

function AreasTab({ areas, ctx, partial }: { areas: Area[]; ctx: Context; partial?: ReactNode }) {
  const rows = new Map((ledgerRows(ctx) as SpecRow[]).map((r) => [r.id, r]));
  const bands = areas.map((area) => ({
    area,
    rows: area.specs.map((s) => rows.get(s.id)).filter((r): r is SpecRow => Boolean(r)),
  }));
  // A spec can sit in two areas; its row opens from the first.
  const seen = new Set<string>();
  for (const b of bands) b.rows = b.rows.filter((r) => !seen.has(r.id) && seen.add(r.id));
  const selection = useOpenRow({
    ids: bands.flatMap((b) => b.rows.map((r) => r.id)),
    param: RECORD,
  });
  const open = ctx.specsById.get(selection.selected ?? "");
  return (
    <Ledger
      label="Feature areas"
      what="feature areas"
      partial={partial}
      columns={SPEC_COLUMNS}
      selection={selection}
      leaf={open && <SpecLeaf ctx={ctx} spec={open} />}
    >
      {bands.flatMap((b) => [
        <Band
          key={b.area.id}
          record
          title={<RecordLink path={b.area.ref.notePath}>{b.area.title}</RecordLink>}
          count={b.area.specs.length}
          note={
            b.area.specs.length
              ? [b.area.owner, b.area.summary].filter(Boolean).join(": ")
              : "No spec names this area."
          }
        />,
        ...b.rows.map((r) => <SpecItem key={r.id} row={r} />),
      ])}
    </Ledger>
  );
}

export default function SpecsArea() {
  const { ctx, query, notices, pending } = useDelivery({ live: true, history: true, last: true });
  const areas = useGraphQL<{ featureArea?: Area[] }>(AREAS, undefined, { partial: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const params = useViewParams();
  const nav = usePageNavigation();
  const ready = ctx ? readyBySpec(ctx).reduce((n, g) => n + g.stories.length, 0) : 0;
  const areaList = areas.data?.featureArea ?? [];
  const specs = ctx?.portfolio.specs.length ?? 0;
  const tabs = [
    { value: "ledger", label: "All specs", count: specs },
    { value: "next", label: "Ready stories", count: ready },
    { value: "atlas", label: "Atlas" },
    { value: "areas", label: "Areas", count: areaList.length },
  ].filter((t) => t.value !== "areas" || t.count);
  const tab = useTab(tabs);
  const state = typeof params.state === "string" && STATE_LABEL[params.state] ? params.state : null;
  const line = useHeaderLine({
    label: "Specs",
    tabs: specs ? tabs : [],
    value: tab,
  });
  const partial = noticeOf(...notices);
  return (
    <Page title="Specs" line={line} pending={pending}>
      {!ctx || !specs ? (
        <Ledger
          label="Specs"
          what="specs"
          columns={SPEC_COLUMNS}
          status={sectionStatus(query)}
          partial={partial}
        >
          <Empty title="No specs yet">
            A spec says what will be built and why, as stories with acceptance criteria. Specs live
            under docs/specs. <ViewLink view={VIEW.home}>Home</ViewLink> has a request to write the
            first one.
          </Empty>
        </Ledger>
      ) : tab === "atlas" ? (
        <AtlasTab ctx={ctx} partial={partial} />
      ) : tab === "next" ? (
        <NextTab ctx={ctx} partial={partial} />
      ) : tab === "areas" ? (
        <AreasTab areas={areaList} ctx={ctx} partial={partial} />
      ) : state ? (
        <StateList ctx={ctx} state={state} partial={partial} />
      ) : (
        <SpecList ctx={ctx} partial={partial} />
      )}
    </Page>
  );
}
