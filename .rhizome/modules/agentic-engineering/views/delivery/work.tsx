// Work (SPEC-0143 US2, US3): efforts in flight across branches and pull requests, the checks people
// owe on landed work, and what shipped by week and release.
import { useEffect, type ReactNode } from "react";
import {
  Band,
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import {
  cadence,
  isChange,
  owedChecks,
  personMatches,
  quietBranch,
  reviewState,
  statusOnDefault,
} from "./lib/model.mjs";
import { useCurrentUser, useDelivery, type Context } from "./data.tsx";
import { FLIGHT, effortState, flightRows, type FlightRow } from "./inflight.tsx";
import { EffortLeaf } from "./leaves.tsx";
import { OwedTab } from "./owed.tsx";
import { ShippedTab } from "./river.tsx";
import {
  EffortMark,
  Page,
  RECORD,
  StageTrack,
  day,
  plural,
  useHeaderLine,
  useOpenEffort,
  useTab,
  type HeaderAction,
  useOpenRow,
  noticeOf,
} from "./parts.tsx";

const EFFORT_COLUMNS = (label: ReactNode, date: string) => [
  { label },
  { label: "Pull request", width: "96px", narrow: "hide" as const },
  { label: "Stage", width: "104px", narrow: "hide" as const },
  { label: date, width: "64px", align: "end" as const },
];

/** An effort's row: its mark, its name, its pull request, its eight stages, and a date. */
function effortCells(ctx: Context, effort: FlightRow["effort"]) {
  const { entry, position, gates, landedAt } = effortState(ctx, effort);
  const pr = entry?.ref.pr;
  return {
    mark: <EffortMark position={position} />,
    pr: pr ? `#${pr.number}${pr.isDraft ? " draft" : ""}` : null,
    track: ctx.lastRead ? null : <StageTrack gates={gates} />,
    date: day(landedAt ?? entry?.ref.tipDate ?? effort.createdAt),
  };
}

/** The bands of work in flight; a branch with no commit for a week, or a plan not begun, is on its own. */
const BANDS = [
  ...FLIGHT.slice(0, 2).map((f) => ({ ...f, quiet: false, note: "" })),
  { key: "on-branch", label: "Quiet on a branch", quiet: true, note: "no commit for a week" },
  { ...FLIGHT[2], quiet: false, note: "on the default branch, not closed" },
  { key: "landed-open", label: "Planned", quiet: true, note: "" },
];

function InFlight({
  ctx,
  rows,
  partial,
  reading,
}: {
  ctx: Context;
  rows: FlightRow[];
  partial?: ReactNode;
  /** Pull requests have not been read again, so none is known to be ready or blocked. */
  reading: boolean;
}) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const openTo = useOpenEffort();
  // Home's rolled-up rows open the efforts they counted, each by the same rule as its count.
  const mine = params.who === "mine";
  const user = useCurrentUser(mine);
  const position = typeof params.position === "string" ? params.position : null;
  const state = params.state === "ready" || params.state === "blocked" ? params.state : null;
  const quiet = params.quiet === "true";
  const changes = params.changes === "true";
  const reviewed = (r: FlightRow) => {
    const read = ctx.lastRead ? null : reviewState(r.effort, ctx);
    return read ? (read.blockers.length ? "blocked" : "ready") : null;
  };
  const shown = rows.filter(
    (r) =>
      (!position || r.position.key === position) &&
      (!state || reviewed(r) === state) &&
      (!quiet || quietBranch(r.effort, ctx)) &&
      (!changes || isChange(r.position.key)) &&
      (!mine || personMatches(r.effort.owner, user?.path ?? null)),
  );
  const showing = state
    ? state === "ready"
      ? "pull requests ready to merge"
      : "pull requests not ready"
    : quiet
      ? "quiet branches"
      : changes
        ? "branches and pull requests"
        : position
          ? (FLIGHT.find((f) => f.key === position)?.label.toLowerCase() ?? position)
          : mine
            ? "efforts in flight"
            : null;
  const bands = BANDS.map((b) => ({
    ...b,
    rows: shown.filter(
      (r) =>
        r.position.key === b.key &&
        (b.key === "on-branch"
          ? quietBranch(r.effort, ctx) === b.quiet
          : b.key !== "landed-open" || (statusOnDefault(r.effort, ctx) === "planned") === b.quiet),
    ),
  })).filter((b) => b.rows.length);
  const selection = useOpenRow({
    ids: bands.flatMap((b) => b.rows.map((r) => r.effort.path)),
    param: RECORD,
  });
  const open = shown.find((r) => r.effort.path === selection.selected);
  const all = () =>
    nav.setViewParams({ position: null, state: null, quiet: null, changes: null, who: null });
  return (
    <Ledger
      label="Efforts in flight"
      what="efforts"
      partial={partial}
      columns={EFFORT_COLUMNS(
        showing ? (
          <>
            Showing {showing}
            {mine ? `, owned by ${user?.name ?? "you"} or no one,` : ""} only.{" "}
            <button type="button" className="aed-text-button" onClick={all}>
              Show all {rows.length}
            </button>
          </>
        ) : (
          <>
            <b>{plural(rows.length, "effort")}</b> in flight
          </>
        ),
        "Changed",
      )}
      selection={selection}
      leaf={open && <EffortLeaf ctx={ctx} effort={open.effort} user={user} />}
    >
      {bands.flatMap((b) => [
        <Band key={b.label} title={b.label} count={b.rows.length} note={b.note} />,
        ...b.rows.map((r) => {
          const cells = effortCells(ctx, r.effort);
          return (
            <Row
              key={r.effort.path}
              id={r.effort.path}
              title={r.effort.name}
              mark={cells.mark}
              {...openTo({ effort: r.effort, refName: r.refName, tip: r.tip })}
            >
              {cells.pr}
              {cells.track}
              {cells.date}
            </Row>
          );
        }),
      ])}
      {!shown.length && state && reading ? (
        <Empty title="Reading pull requests…">Whether each is ready to merge shows next.</Empty>
      ) : (
        !shown.length && (
          <Empty title="No effort is in flight">
            {rows.length
              ? `None of the ${plural(rows.length, "effort")} in flight matches.`
              : "An effort on a branch or in review shows here until its work lands."}
          </Empty>
        )
      )}
    </Ledger>
  );
}

export function WorkArea() {
  const { ctx, query, notices, live, pending } = useDelivery({
    live: true,
    history: true,
    last: true,
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const flights = ctx ? flightRows(ctx) : [];
  const owedRead = ctx?.reads.owed ?? true;
  const data = ctx ? cadence(ctx) : null;
  const tabs = [
    { value: "inflight", label: "In flight", count: flights.length },
    {
      value: "owed",
      label: "Owed checks",
      count: ctx && owedRead ? owedChecks(ctx).length : undefined,
    },
    { value: "shipped", label: "Shipped", count: data?.landed ?? 0 },
  ];
  const tab = useTab(tabs);
  const user = useCurrentUser(tab === "owed");
  const params = useViewParams();
  const nav = usePageNavigation();
  const mine = params.who !== "everyone";
  const human = params.only === "you";
  const byRelease = params.group === "release";
  const none = ctx && !ctx.efforts.length;
  const actions: HeaderAction[] = none
    ? []
    : tab === "owed"
      ? [
          ...(user
            ? [
                {
                  id: "who",
                  label: mine ? "Show everyone's" : "Show only mine",
                  icon: "list-filter" as const,
                  onSelect: () => nav.setViewParams({ who: mine ? "everyone" : null }),
                },
              ]
            : []),
          {
            id: "only",
            label: human ? "Show every kind" : "Only what needs a person",
            icon: "list-filter" as const,
            onSelect: () => nav.setViewParams({ only: human ? null : "you" }),
          },
        ]
      : tab === "shipped" && data?.tags.length
        ? [
            {
              id: "group",
              label: byRelease ? "Group by week" : "Group by release",
              icon: "list-filter" as const,
              onSelect: () => nav.setViewParams({ group: byRelease ? null : "release" }),
            },
          ]
        : [];
  const line = useHeaderLine({ label: "Work", tabs: none ? [] : tabs, value: tab, actions });
  const partial = noticeOf(...notices);
  return (
    <Page title="Work" line={line} pending={pending}>
      {!ctx || none ? (
        <Ledger
          label="Efforts"
          what="efforts"
          columns={[{ label: "Effort" }]}
          status={sectionStatus(query)}
          partial={partial}
        >
          <Empty title="No effort yet">
            An effort is one piece of work with a plan, a branch and a closure list. Efforts live
            under docs/efforts, and each shows here from its first commit.
          </Empty>
        </Ledger>
      ) : tab === "inflight" ? (
        <InFlight ctx={ctx} rows={flights} partial={partial} reading={live.read.pending} />
      ) : tab === "owed" ? (
        <OwedTab ctx={ctx} user={user} partial={partial} />
      ) : (
        <ShippedTab ctx={ctx} partial={partial} />
      )}
    </Page>
  );
}

export default WorkArea;
