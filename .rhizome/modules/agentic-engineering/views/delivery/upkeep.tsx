// Upkeep (SPEC-0143 US6): where the record disagrees with the evidence. Settle reviews the stories a
// completed effort included one at a time, Drift places every story by written status against the
// work that included it, Compare checks Settle's list against the settle action's own preview, and
// Unclosed and Record gaps group the rest by reason with one request per group.
import { useEffect, useState } from "react";
import {
  Section,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewParams,
  useViewHeader,
} from "@rhizome/kit";
import { ArrowLeft, CircleHelp, Search } from "lucide-react";
import { compareLists, driftGrid, liveEntry, upkeep } from "./lib/model.mjs";
import { fixRecords, modelRequest } from "./lib/requests.mjs";
import { useDelivery, type Context } from "./data.tsx";
import { DriftTab } from "./drift.tsx";
import { SettleTab } from "./settle.tsx";
import { COMPARE_TABS, CompareTab, previewStories, usePreview } from "./compare.tsx";
import "./charts.css";
import {
  ActLink,
  Btn,
  InlineText,
  Notices,
  Page,
  PageHead,
  PageTabs,
  RecordLink,
  RowRequest,
  commonFolder,
  useTab,
} from "./parts.tsx";

type Fix = ReturnType<typeof upkeep>["drift"][number];

/**
 * How each kind of finding reads as a group, and what its one request asks for every record in it.
 * `same` is the model's reason when it only restates the head, so it is never printed.
 */
const KINDS: Record<string, { head: string; ask: string; verb: string; same?: string }> = {
  "landed-open": {
    head: "Landed, still planned or active",
    verb: "Close",
    ask: "each is on the default branch with an authored status other than complete. Close it with the effort-close action, or tell me what remains.",
  },
  "closure-unchecked": {
    head: "Complete, with closure items unchecked",
    verb: "Finish",
    ask: "finish or carry forward the unchecked closure items in each.",
  },
  "no-frozen-scope": {
    head: "No governing spec or frozen stories",
    same: "No governing specs or frozen stories recorded.",
    verb: "Record scope for",
    ask: "record the frozen scope each delivered, labelled as retroactive.",
  },
  "scope-range": {
    head: "Frozen scope names a story range, so its stories are not read",
    verb: "List stories for",
    ask: "list each story in the frozen range as its own link, labelled as retroactive.",
  },
  "no-pull-request": {
    head: "Complete, with no pull request on record",
    same: "No pull request in the note or the commit that closed it.",
    verb: "Record PRs for",
    ask: "record the pull request that delivered each in pull-requests.",
  },
  "owed-no-assignee": {
    head: "Open checks with no assignee",
    verb: "Assign",
    ask: "name who owes each open check with assignee:: (ask me who).",
  },
};

const rank = (kind: string) => {
  const i = Object.keys(KINDS).indexOf(kind);
  return i < 0 ? Infinity : i;
};

/** Findings grouped by reason: the head says it once and carries one request for the group. */
function FixList({
  ctx,
  rows,
  note,
  empty,
}: {
  ctx: Context;
  rows: Fix[];
  note: string;
  empty: string;
}) {
  if (!rows.length) return <p className="aed-cap">{empty}</p>;
  const byKind = new Map<string, Fix[]>();
  for (const r of rows) byKind.set(r.kind, [...(byKind.get(r.kind) ?? []), r]);
  const at = (r: Fix) => {
    const effort = ctx.effortsByPath.get(r.path);
    return { effort, locator: { id: effort?.id, title: effort?.name ?? r.title, path: r.path } };
  };
  return (
    <>
      <p className="aed-cap">{note}</p>
      {[...byKind]
        .sort(([a], [b]) => rank(a) - rank(b))
        .map(([kind, items]) => {
          const k = KINDS[kind] ?? { head: kind, ask: items[0].reason, verb: "Fix" };
          // A reason every row shares is said once, under the head, unless the head already says it.
          const shared = items.every((r) => r.reason === items[0].reason);
          const said = (r: Fix) => r.reason === k.same;
          const records = [...new Map(items.map((r) => [r.path, at(r).locator])).values()];
          return (
            <section key={kind} className="aed-group" aria-label={k.head}>
              <h3 className="aed-group-head">
                {k.head}
                <span className="aed-muted">{items.length}</span>
                <RowRequest
                  shown
                  text={fixRecords(records, k.ask, items[0].fix.route)}
                  label={items.length > 1 ? `${k.verb} all ${items.length}` : `${k.verb} it`}
                />
              </h3>
              {shared && items.length > 1 && !said(items[0]) && (
                <p className="aed-cap">{items[0].reason}</p>
              )}
              <ul className="aed-rows">
                {items.map((r) => {
                  const { effort, locator } = at(r);
                  const ref = effort ? liveEntry(effort, ctx)?.ref.name : null;
                  const check = kind === "owed-no-assignee";
                  // The head names the reason; a closure row keeps only its count.
                  const unchecked =
                    kind === "closure-unchecked" ? /(\d+) closure item/.exec(r.reason)?.[1] : null;
                  return (
                    <li key={`${r.kind}:${r.key}`}>
                      <div className="aed-row-head">
                        <RecordLink path={r.path}>
                          <InlineText
                            text={
                              check ? r.title.replace(/^\s*\*\*[^*]+\*\*\s*:?\s*/, "") : r.title
                            }
                          />
                        </RecordLink>
                        {effort && !check && <span className="aed-id">{effort.id}</span>}
                        {ref && <span className="aed-id">also on {ref}</span>}
                        {unchecked && <span className="aed-muted">{unchecked} unchecked</span>}
                        <span className="aed-row-end">
                          <RowRequest label="Fix this one" text={modelRequest(r.fix, [locator])} />
                        </span>
                      </div>
                      {(!shared || items.length === 1) && !unchecked && !said(r) && (
                        <p className="aed-row-meta">
                          <span>
                            <InlineText text={r.reason} />
                          </span>
                        </p>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          );
        })}
    </>
  );
}

/** The folder every spec lives under, for a search scoped to stories. */
const specFolder = (ctx: Context) => commonFolder(ctx.portfolio.specs.map((s) => s.path));

const COUNTS_EXPLAINED = [
  "Settle lists the stories a completed effort included that are still written as draft or ready. Its count is the shaded cells in Drift.",
  "Drift places every story by its written status and the work that included it: no effort, an effort in flight, or a completed effort.",
  "Unclosed counts landed efforts still planned or active, and complete efforts with closure items unchecked. Record gaps counts efforts with no scope or no pull request on record.",
];
const PREVIEW_EXPLAINED = [
  "The default preview runs the settle action as a dry run over the repository. It reads each completed effort's frozen scope from Git and lists every linked story still draft or ready. It changes no files.",
  "Settle's review list comes from the index. Stories an effort names only as plain text are listed by the preview but left out of its edits, so the two lists are compared by story id, not by total.",
];

export default function UpkeepArea() {
  const params = useViewParams();
  const nav = usePageNavigation();
  const [explain, setExplain] = useState(false);
  const { ctx, query, notices, live } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const u = ctx ? upkeep(ctx) : { drift: [], unclosed: [], recordGaps: [] };
  const grid = ctx ? driftGrid(ctx) : null;
  const tabs = [
    { value: "settle", label: "Settle", count: u.drift.length },
    // Drift's shaded cells are Settle's stories, so the tab carries no second count.
    { value: "drift", label: "Drift" },
    { value: "unclosed", label: "Unclosed", count: u.unclosed.length },
    { value: "gaps", label: "Record gaps", count: u.recordGaps.length },
  ];
  const none = !grid?.total && !u.unclosed.length && !u.recordGaps.length;
  const comparing = params.tab === "compare";
  const tab = useTab(tabs);
  const review = (u.drift as Fix[]).map((r) => r.key);
  const preview = usePreview(Boolean(ctx) && comparing);
  const stories = previewStories(preview);
  const compared =
    ctx && stories
      ? compareLists(
          review,
          stories,
          (id: string) => ctx.storiesById.get(id)?.specId ?? id.replace(/-US\d+$/, ""),
        )
      : null;
  const list = params.list === "both" || params.list === "all" ? params.list : "differences";
  const help = (
    <ActLink icon={CircleHelp} onClick={() => setExplain(!explain)}>
      {comparing ? "How the preview works" : "How these counts work"}
    </ActLink>
  );
  const find = () => nav.openSearch({ folder: ctx ? specFolder(ctx) : undefined });
  const { shown } = useViewHeader(
    comparing
      ? null
      : { actions: [{ id: "find", label: "Find a story", icon: "search", onSelect: find }] },
  );
  return (
    <Page>
      {comparing ? (
        <PageHead
          title="Compare review lists"
          subtitle={shown ? undefined : "Upkeep"}
          actions={
            <Btn
              icon={ArrowLeft}
              onClick={() => nav.setViewParams({ tab: "settle", list: null, spec: null })}
            >
              Back to Settle
            </Btn>
          }
        />
      ) : shown ? (
        <h1 className="aed-sr">Upkeep</h1>
      ) : (
        <PageHead
          title="Upkeep"
          subtitle="Agentic Engineering"
          actions={
            <Btn icon={Search} onClick={find}>
              Find a story
            </Btn>
          }
        />
      )}
      {!none &&
        (comparing ? (
          <PageTabs
            label="Compare review lists"
            tabs={COMPARE_TABS(compared)}
            value={list}
            param="list"
            tail={help}
          />
        ) : (
          <PageTabs label="Upkeep" tabs={tabs} value={tab} tail={help} />
        ))}
      {explain && (
        <div className="aed-explain">
          {(comparing ? PREVIEW_EXPLAINED : COUNTS_EXPLAINED).map((p) => (
            <p key={p}>{p}</p>
          ))}
        </div>
      )}
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Upkeep" status={sectionStatus(query)} what="the record">
          {() => null}
        </Section>
      ) : none ? (
        <p className="aed-cap">
          No stories or efforts are recorded yet, so there is nothing to settle, close, or fill in.
        </p>
      ) : comparing ? (
        <CompareTab ctx={ctx} review={review} preview={preview} />
      ) : tab === "settle" ? (
        <SettleTab ctx={ctx} rows={u.drift as Fix[]} />
      ) : tab === "drift" ? (
        <DriftTab ctx={ctx} live={live.read} />
      ) : tab === "unclosed" ? (
        <FixList
          ctx={ctx}
          rows={u.unclosed as Fix[]}
          note="Landed efforts still planned or active, and complete efforts with unchecked closure items."
          empty="Every landed effort is closed, with its closure checklist checked."
        />
      ) : (
        <FixList
          ctx={ctx}
          rows={u.recordGaps as Fix[]}
          note="Efforts with no governing spec or frozen scope, and complete efforts with no pull request on record."
          empty="Every effort names its scope, and every complete effort has a pull request on record."
        />
      )}
    </Page>
  );
}
