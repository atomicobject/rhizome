// Upkeep (SPEC-0143 US6): where the record disagrees with the evidence. Settle reviews the stories a
// completed effort included one at a time, Drift places every story by written status against the work
// that included it, Unclosed and Record gaps group the rest by reason, and Compare checks Settle's
// list against the settle action's own preview.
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
import { driftGrid, effortDate, upkeep } from "./lib/model.mjs";
import { fixRecords, modelRequest } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import { DriftTab } from "./drift.tsx";
import { SettleTab, settleAll, settleScope } from "./settle.tsx";
import { CompareTab } from "./compare.tsx";
import { EffortLeaf } from "./leaves.tsx";
import {
  EffortMark,
  InlineText,
  Page,
  RECORD,
  commonFolder,
  day,
  plural,
  useHeaderLine,
  useOpenEffort,
  useTab,
  useWritePreview,
  useOpenRow,
  noticeOf,
} from "./parts.tsx";

type Fix = ReturnType<typeof upkeep>["drift"][number];

/**
 * How each kind of finding reads as a band, and what its one request asks for every record in it.
 * `same` is the model's reason when it only restates the band, so it is never printed.
 */
const KINDS: Record<string, { head: string; ask: string; same?: string }> = {
  "landed-open": {
    head: "On the default branch, still planned or active",
    ask: "each is on the default branch and not marked complete. Close it with the effort-close action, or tell me what remains.",
  },
  "closure-unchecked": {
    head: "Complete, with closure items unchecked",
    ask: "finish or carry forward the unchecked closure items in each.",
  },
  "no-frozen-scope": {
    head: "No governing spec or frozen stories",
    same: "No governing specs or frozen stories recorded.",
    ask: "record the frozen scope each delivered, labelled as retroactive.",
  },
  "scope-range": {
    head: "Scope names a story range, so its stories are not read",
    ask: "list each story in the frozen range as its own link, labelled as retroactive.",
  },
  "no-pull-request": {
    head: "Complete, with no pull request on record",
    same: "No pull request in the note or the commit that closed it.",
    ask: "record the pull request that delivered each in pull-requests.",
  },
  "owed-no-assignee": {
    head: "Open checks with no assignee",
    ask: "name who owes each open check with assignee:: (ask me who).",
  },
};
const rank = (kind: string) => {
  const i = Object.keys(KINDS).indexOf(kind);
  return i < 0 ? Infinity : i;
};

/** Findings under the reason they share; the open one says what to fix, alone or with the rest. */
function FixList({
  ctx,
  rows,
  label,
  head,
  empty,
  partial,
}: {
  ctx: Context;
  rows: Fix[];
  label: string;
  head: string;
  empty: string;
  partial?: ReactNode;
}) {
  const openTo = useOpenEffort();
  const byKind = new Map<string, Fix[]>();
  for (const r of rows) byKind.set(r.kind, [...(byKind.get(r.kind) ?? []), r]);
  const bands = [...byKind].sort(([a], [b]) => rank(a) - rank(b));
  const idOf = (r: Fix) => `${r.kind}:${r.key}`;
  const selection = useOpenRow({
    ids: bands.flatMap(([, items]) => items.map(idOf)),
    param: RECORD,
  });
  const at = (r: Fix) => {
    const effort = ctx.effortsByPath.get(r.path);
    return { effort, locator: { id: effort?.id, title: effort?.name ?? r.title, path: r.path } };
  };
  const wordsFor = (kind: string, items: Fix[]) =>
    KINDS[kind] ?? { head: kind, ask: items[0].reason };
  const titleOf = (r: Fix) =>
    r.kind === "owed-no-assignee" ? r.title.replace(/^\s*\*\*[^*]+\*\*\s*:?\s*/, "") : r.title;
  const counted = byKind.has("closure-unchecked");
  const open = rows.find((r) => idOf(r) === selection.selected);
  const leafOf = (r: Fix) => {
    const { effort, locator } = at(r);
    if (!effort) return null;
    const items = byKind.get(r.kind) ?? [];
    const k = wordsFor(r.kind, items);
    const records = [...new Map(items.map((i) => [i.path, at(i).locator])).values()];
    return (
      <EffortLeaf
        ctx={ctx}
        effort={effort}
        finding={{
          reason: (
            <InlineText
              text={
                r.kind === "owed-no-assignee" ? `${titleOf(r)} No one is assigned to it.` : r.reason
              }
            />
          ),
          one: modelRequest(r.fix, [locator]),
          all:
            items.length > 1
              ? {
                  count: items.length,
                  text: fixRecords(records, k.ask, r.fix.route),
                }
              : undefined,
        }}
      />
    );
  };
  return (
    <Ledger
      label={label}
      what="records"
      partial={partial}
      columns={[
        {
          label: (
            <>
              <b>{plural(rows.length, "record")}</b> {head}
            </>
          ),
        },
        ...(counted
          ? [
              {
                label: "Unchecked",
                width: "88px",
                align: "end" as const,
                narrow: "hide" as const,
              },
            ]
          : []),
        { label: "Dated", width: "72px", align: "end" },
      ]}
      selection={selection}
      leaf={open && leafOf(open)}
    >
      {bands.flatMap(([kind, items]) => {
        const k = wordsFor(kind, items);
        // A reason every row shares is said once, beside the band, unless the band already says it.
        const shared = items.every((r) => r.reason === items[0].reason);
        const said = (r: Fix) => r.reason === k.same || (shared && items.length > 1);
        return [
          <Band
            key={kind}
            title={k.head}
            count={items.length}
            note={
              shared && items.length > 1 && items[0].reason !== k.same ? (
                <InlineText text={items[0].reason} />
              ) : undefined
            }
          />,
          ...items.map((r) => {
            const { effort } = at(r);
            // The band names the reason; a closure row keeps only its count.
            const unchecked =
              kind === "closure-unchecked" ? /(\d+) closure item/.exec(r.reason)?.[1] : null;
            return (
              <Row
                key={idOf(r)}
                id={idOf(r)}
                mark={<EffortMark position={ctx.positions.get(r.path)} />}
                title={<InlineText text={titleOf(r)} />}
                detail={!said(r) && !unchecked && <InlineText text={r.reason} />}
                {...openTo({ effort: effort ?? { path: r.path } })}
              >
                {counted && unchecked}
                {day(effort && effortDate(effort, ctx).date)}
              </Row>
            );
          }),
        ];
      })}
      {!rows.length && <Empty title="Nothing to fix here">{empty}</Empty>}
    </Ledger>
  );
}

export default function UpkeepArea() {
  const params = useViewParams();
  const nav = usePageNavigation();
  const { ctx, query, notices, pending } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const u = ctx ? upkeep(ctx) : { drift: [], unclosed: [], recordGaps: [] };
  const grid = ctx ? driftGrid(ctx) : null;
  const none = !grid?.total && !u.unclosed.length && !u.recordGaps.length;
  const tabs = [
    { value: "settle", label: "Settle", count: u.drift.length },
    // The outlined counts in Drift are Settle's stories, so the tab carries no second count.
    { value: "drift", label: "Drift" },
    { value: "unclosed", label: "Unclosed", count: u.unclosed.length },
    { value: "gaps", label: "Record gaps", count: u.recordGaps.length },
    { value: "compare", label: "Compare" },
  ];
  const tab = useTab(tabs);
  const review = (u.drift as Fix[]).map((r) => r.key);
  const scope = ctx ? settleScope(ctx, review, params) : null;
  const all = useWritePreview(
    ctx && scope
      ? settleAll(ctx, scope)
      : { action: "settle", input: {}, route: "settle", label: "", fallback: "" },
  );
  const line = useHeaderLine({
    label: "Upkeep",
    tabs: none ? [] : tabs,
    value: tab,
    actions: none
      ? []
      : [
          ...(tab === "settle" && scope && scope.ids.length > 1
            ? [
                {
                  id: "preview-all",
                  label: `Preview all ${scope.ids.length}`,
                  onSelect: all.run,
                },
              ]
            : []),
          {
            id: "find",
            label: "Find a story",
            icon: "search" as const,
            onSelect: () =>
              nav.openSearch({
                folder: ctx ? commonFolder(ctx.portfolio.specs.map((s) => s.path)) : undefined,
              }),
          },
        ],
  });
  const partial = noticeOf(...notices);
  return (
    <Page title="Upkeep" line={line} pending={pending}>
      {!ctx || !scope || none ? (
        <Ledger
          label="Upkeep"
          what="the record"
          columns={[{ label: "Record" }]}
          status={sectionStatus(query)}
          partial={partial}
        >
          <Empty title="Nothing to keep up yet">
            Stories to settle, efforts to close and gaps in the record show here once there are
            specs and efforts.
          </Empty>
        </Ledger>
      ) : tab === "compare" ? (
        <CompareTab ctx={ctx} review={review} partial={partial} />
      ) : tab === "settle" ? (
        <SettleTab ctx={ctx} every={review.length} scope={scope} partial={partial} />
      ) : tab === "drift" ? (
        <DriftTab ctx={ctx} partial={partial} />
      ) : tab === "unclosed" ? (
        <FixList
          key="unclosed"
          ctx={ctx}
          rows={u.unclosed as Fix[]}
          label="Unclosed efforts"
          head="landed and not closed"
          empty="Every landed effort is closed, with its closure list checked."
          partial={partial}
        />
      ) : (
        <FixList
          key="gaps"
          ctx={ctx}
          rows={u.recordGaps as Fix[]}
          label="Record gaps"
          head="with something missing"
          empty="Every effort names its scope, and every complete effort has a pull request on record."
          partial={partial}
        />
      )}
      {all.dialog}
    </Page>
  );
}
