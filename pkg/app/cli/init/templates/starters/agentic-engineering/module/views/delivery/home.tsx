// Delivery Home, the lead's desk (SPEC-0143 US1): the facts that open their lists; what needs a
// person now, ranked by fixed signals with long signals rolled into one row; the pull requests and
// branches waiting on review; the checks only a person can do; the contracts at a glance; and,
// last, what landed since the newest release.
import { useEffect } from "react";
import { Section, sectionStatus, useActionQuery, useMarkReady } from "@rhizome/kit";
import {
  NEEDS_YOU_LIMIT,
  NEEDS_YOU_PER_SIGNAL,
  cadence,
  gateTrack,
  humanOnly,
  isChange,
  liveEntry,
  needsYou,
  owedChecks,
  readyBySpec,
  releaseWindow,
  storyState,
  upkeep,
} from "./lib/model.mjs";
import { modelRequest, owedCheck, startSpecifying } from "./lib/requests.mjs";
import { useCurrentUser, useDelivery, type Context, type User } from "./data.tsx";
import { changeState, flightRows, type FlightRow } from "./inflight.tsx";
import type { OwedRow } from "./owed.tsx";
import {
  About,
  AreaHeader,
  EffortLink,
  branchParams,
  GateTrack,
  InlineText,
  Notices,
  Page,
  RecordLink,
  RowRequest,
  STATE_ORDER,
  StateMark,
  VIEW,
  ViewLink,
  day,
  plural,
} from "./parts.tsx";

type Row = ReturnType<typeof needsYou>["rows"][number];
type Target = {
  path?: string;
  ref?: string | null;
  tip?: string | null;
  url?: string;
  list?: string;
};

/** Lists a rolled-up row opens: the area tab that holds exactly its records. */
const LISTS: Record<string, { view: string; params: Record<string, string>; label: string }> = {
  delivered: { view: VIEW.upkeep, params: { tab: "settle" }, label: "Open the stories to settle" },
  owed: { view: VIEW.work, params: { tab: "owed" }, label: "Open the owed checks" },
  decisions: { view: VIEW.decisions, params: { tab: "waiting" }, label: "Open the decisions" },
  "in-review": {
    view: VIEW.work,
    params: { tab: "inflight", position: "in-review" },
    label: "Open the pull requests",
  },
  "merge-ready": {
    view: VIEW.work,
    params: { tab: "inflight", position: "in-review", state: "ready" },
    label: "Open the pull requests ready to merge",
  },
  "pr-blocked": {
    view: VIEW.work,
    params: { tab: "inflight", position: "in-review", state: "blocked" },
    label: "Open the pull requests not ready",
  },
  "landed-open": {
    view: VIEW.work,
    params: { tab: "inflight", position: "landed-open" },
    label: "Open the landed efforts",
  },
  "quiet-branch": {
    view: VIEW.work,
    params: { tab: "inflight", position: "on-branch", quiet: "true" },
    label: "Open the quiet branches",
  },
};

/** What a row's request asks for, in words, so the control names its action. */
function asks(row: Row) {
  const many = Boolean((row.target as Target).list);
  switch (row.signal) {
    case "merge-ready":
      return many ? "Check they are ready to merge" : "Check it is ready to merge";
    case "decision":
      return many ? "Go through the decisions" : "Talk the decision through";
    case "owed":
      return (row.count ?? 1) > 1 ? "Settle the checks" : "Settle the check";
    case "pr-blocked":
      return row.request.route === "close" ? "Close it on the branch" : "Unblock it";
    case "landed-open":
      return many ? "Close them" : "Close it";
    case "quiet-branch":
      return "Ask where it stands";
    default:
      return "Preview the settle";
  }
}

/**
 * Where a Needs-you row opens: its list, its decision inside its owner, or its record. A list of
 * efforts keeps Needs you's owner scope (the user's and unowned ones), so it opens what the row counted.
 */
function RowTarget({ ctx, row, user }: { ctx: Context; row: Row; user: User | null }) {
  const target = row.target as Target;
  const list = target.list ? LISTS[target.list] : null;
  if (list)
    return (
      <ViewLink
        view={list.view}
        params={
          user && list.params.tab === "inflight" ? { ...list.params, who: "mine" } : list.params
        }
      >
        {list.label}
      </ViewLink>
    );
  if (!target.path) return null;
  const effort = ctx.effortsByPath.get(target.path);
  const spec = ctx.portfolio.specs.find((s) => s.path === target.path);
  const kind = spec?.kind ?? effort?.form ?? null;
  const open =
    row.signal === "decision" ? (
      <RecordLink
        path={target.path}
        kind={kind}
        params={{ decision: target.ref ?? "" }}
        className="aed-pl"
      >
        Open the decision
      </RecordLink>
    ) : effort && !effort.onDefault && target.ref ? (
      <ViewLink view={VIEW.branch} params={branchParams(target.path, target.ref, target.tip)}>
        Open from {target.ref}
      </ViewLink>
    ) : (
      <RecordLink path={target.path} className="aed-pl">
        Open the effort
      </RecordLink>
    );
  return (
    <>
      {open}
      {target.url && (
        <a className="aed-pl" href={target.url} target="_blank" rel="noreferrer">
          Pull request
        </a>
      )}
    </>
  );
}

function NeedsYou({
  ctx,
  user,
  needs,
}: {
  ctx: Context;
  user: User | null;
  needs: ReturnType<typeof needsYou>;
}) {
  const { rows, checkedSignals, hidden } = needs;
  if (!rows.length)
    return (
      <Section title="Needs you" count={0}>
        <p className="aed-cap">
          Nothing needs a person now. Checked:{" "}
          {checkedSignals
            .map((s) => (s.read ? s.label.toLowerCase() : `${s.label.toLowerCase()} (${s.reason})`))
            .join("; ")}
          .
        </p>
      </Section>
    );
  return (
    <Section
      title="Needs you"
      count={rows.length + hidden}
      caption={
        <>
          Most urgent first{user ? `, for ${user.name} and unassigned work` : ""}
          {hidden ? `; ${hidden} more wait behind these ${NEEDS_YOU_LIMIT}` : ""}.
          <About>
            The order is fixed: changes ready to merge, decisions, owed checks, changes not ready,
            landed efforts still open, quiet branches, then stories to settle. A signal with more
            than {NEEDS_YOU_PER_SIGNAL} rows becomes one row that opens its list.
          </About>
        </>
      }
    >
      <ol className="aed-moves">
        {rows.map((row, i) => {
          const target = row.target as Target;
          return (
            <li key={row.key}>
              <span className="aed-move-n">{i + 1}</span>
              <div>
                <h3 className="aed-move-title">
                  <InlineText text={row.title} />
                </h3>
                <p className="aed-move-reason">
                  <InlineText text={row.reason} />
                </p>
                <div className="aed-acts">
                  <RowTarget ctx={ctx} row={row} user={user} />
                  <RowRequest
                    shown
                    label={asks(row)}
                    draft={row.signal !== "merge-ready" && row.signal !== "quiet-branch"}
                    text={modelRequest(
                      row.request,
                      target.path ? [{ path: target.path, ref: target.ref ?? null }] : [],
                    )}
                  />
                </div>
              </div>
            </li>
          );
        })}
      </ol>
    </Section>
  );
}

/**
 * The facts strip: each figure opens exactly the list it counts; zeros are faint. Owed checks are
 * everyone's; "Only you" is the user's and unassigned ones, as the Only you block counts them.
 */
function Facts({
  ctx,
  ghRead,
  owed,
  human,
}: {
  ctx: Context;
  ghRead: boolean;
  owed: OwedRow[];
  human: OwedRow[];
}) {
  const review = flightRows(ctx).filter((r) => r.position.key === "in-review").length;
  const settle = ctx.portfolio.stories.filter((s) => storyState(s, ctx).key === "delivered");
  const unclosed = upkeep(ctx).unclosed;
  const latest =
    cadence(ctx)
      .weeks.flatMap((w) => w.efforts)
      .sort((a, b) => b.date.localeCompare(a.date))[0] ?? null;
  const fact = (
    label: string,
    value: string | number,
    sub: string,
    view: string,
    params: Record<string, string>,
  ) => (
    <ViewLink
      view={view}
      params={params}
      className={`aed-fact${value === 0 ? " aed-fact-zero" : ""}`}
      label={`${value} ${label}, ${sub}`}
    >
      <span className="aed-fact-label">{label}</span>
      <span className="aed-fact-value">{value}</span>
      <span className="aed-fact-sub">{sub}</span>
    </ViewLink>
  );
  return (
    <div className="aed-facts">
      {fact(
        "In review",
        ghRead ? review : "—",
        ghRead ? plural(review, "open pull request") : "PR state not read",
        VIEW.work,
        { tab: "inflight", position: "in-review" },
      )}
      {fact(
        "Owed checks",
        ctx.reads.owed ? owed.length : "—",
        ctx.reads.owed ? `${owed.filter((r) => r.overdue).length} overdue` : "not read",
        VIEW.work,
        { tab: "owed", who: "everyone" },
      )}
      {fact(
        "Only you",
        ctx.reads.owed ? human.length : "—",
        ctx.reads.owed ? "click-throughs, decisions" : "not read",
        VIEW.work,
        { tab: "owed", only: "you" },
      )}
      {fact(
        "Stories to settle",
        settle.length,
        `in ${plural(new Set(settle.map((s) => s.specId)).size, "spec")}`,
        VIEW.upkeep,
        { tab: "settle" },
      )}
      {fact("Unclosed efforts", unclosed.length, "landed, not closed clean", VIEW.upkeep, {
        tab: "unclosed",
      })}
      {latest ? (
        <RecordLink path={latest.path} className="aed-fact aed-fact-wide">
          <span className="aed-fact-label">Latest landed</span>
          <span className="aed-fact-value">{day(latest.date)}</span>
          <span className="aed-fact-sub">{latest.name}</span>
        </RecordLink>
      ) : null}
    </div>
  );
}

const ago = (iso: string | null | undefined, now: Date) => {
  if (!iso) return "";
  const d = Math.floor((now.getTime() - new Date(iso).getTime()) / 86_400_000);
  return d <= 0 ? "today" : d === 1 ? "1 day" : d < 14 ? `${d} days` : `${Math.floor(d / 7)} weeks`;
};

/** Pull requests and branches carrying effort records: in review first, then quiet or active branches. */
function WaitingOnYou({ ctx, rows }: { ctx: Context; rows: FlightRow[] }) {
  const changes = rows.filter((r) => isChange(r.position.key));
  const shown = changes.slice(0, 6);
  return (
    <Section
      title="Waiting on you"
      count={changes.length}
      caption={
        <>
          Pull requests and branches with effort records, in review first.
          <About>
            The marks run plan (scope, approval, closed), change (pull request, checks, review),
            then landing (landed, owed checks). A filled mark is met; a hollow one is not.
          </About>
        </>
      }
      controls={
        changes.length > shown.length ? (
          <ViewLink view={VIEW.work} params={{ tab: "inflight", changes: "true" }}>
            All {changes.length} in flight
          </ViewLink>
        ) : undefined
      }
      empty={
        changes.length
          ? undefined
          : ctx.reads.git
            ? "No pull request or branch carries an effort record."
            : "Branches were not read, so none is listed."
      }
    >
      {() => (
        <table className="aed-table aed-waiting">
          <thead>
            <tr>
              <th>Change</th>
              <th>Effort</th>
              <th>State</th>
              <th>Gates</th>
              <th className="aed-r">Last commit</th>
            </tr>
          </thead>
          <tbody>
            {shown.map((r) => {
              const tip = liveEntry(r.effort, ctx)?.ref.tipDate ?? null;
              return (
                <tr key={r.effort.path}>
                  <td className="aed-nw">
                    {r.pr ? (
                      <a className="aed-pl" href={r.pr.url} target="_blank" rel="noreferrer">
                        #{r.pr.number}
                        {r.pr.isDraft ? " (draft)" : ""}
                      </a>
                    ) : (
                      <span className="aed-muted">branch</span>
                    )}
                    {r.refName && <span className="aed-id aed-sub">{r.refName}</span>}
                  </td>
                  <td data-label="Effort">
                    <EffortLink effort={r.effort} refName={r.refName} tip={r.tip}>
                      {r.effort.name}
                    </EffortLink>
                    <span className="aed-id aed-sub">{r.effort.id}</span>
                  </td>
                  <td data-label="State">{changeState(ctx, r)}</td>
                  <td data-label="Gates">
                    <GateTrack gates={gateTrack(r.effort, ctx)} next />
                  </td>
                  <td data-label="Last commit" className="aed-r">
                    {!tip
                      ? "—"
                      : ago(tip, ctx.now) === "today"
                        ? "today"
                        : `${ago(tip, ctx.now)} ago`}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </Section>
  );
}

/** Click-throughs and decisions owed on landed work: the checks no agent can do, oldest first. */
function OnlyYou({ rows, user }: { rows: OwedRow[]; user: User | null }) {
  if (!rows.length) return null;
  const shown = rows.slice(0, 5);
  return (
    <Section
      title="Only you can do these"
      count={rows.length}
      caption={
        <>
          Click-throughs and decisions no agent can do, overdue first.
          <About>
            Owed{user ? ` by ${user.name} or by no one named` : ""}. An agent can give the steps and
            check each one off once you confirm it.
          </About>
        </>
      }
      controls={
        rows.length > shown.length ? (
          <ViewLink view={VIEW.work} params={{ tab: "owed", only: "you" }}>
            All {rows.length}
          </ViewLink>
        ) : undefined
      }
    >
      <ul className="aed-rows">
        {shown.map((r) => (
          <li key={r.item.ref}>
            <p className="aed-clamp1" title={r.text}>
              <InlineText text={r.text} />
            </p>
            <div className="aed-row-meta">
              <span>{r.kind[0].toUpperCase() + r.kind.slice(1)}</span>
              <span>
                <RecordLink path={r.effort.path}>{r.effort.name}</RecordLink>
              </span>
              <span>
                {r.overdue ? "overdue, " : ""}
                {r.item.due
                  ? `due ${day(r.item.due)}`
                  : r.landedAt
                    ? `landed ${day(r.landedAt)}`
                    : "not landed"}
              </span>
              <RowRequest
                shown
                label="Get the steps"
                text={owedCheck(
                  { id: r.effort.id, title: r.effort.name, path: r.effort.path },
                  r.text,
                  r.kind,
                )}
              />
            </div>
          </li>
        ))}
      </ul>
    </Section>
  );
}

/** Where each state's count opens: exactly the stories it counts. */
const CONTRACT_LINKS: Record<
  string,
  { view: string; params: Record<string, string>; label: string }
> = {
  satisfied: {
    view: VIEW.specs,
    params: { tab: "ledger", state: "satisfied" },
    label: "satisfied",
  },
  delivered: { view: VIEW.upkeep, params: { tab: "settle" }, label: "delivered, not settled" },
  "in-flight": {
    view: VIEW.specs,
    params: { tab: "ledger", state: "in-flight" },
    label: "in flight",
  },
  ready: { view: VIEW.specs, params: { tab: "next" }, label: "ready, in no effort" },
  draft: { view: VIEW.specs, params: { tab: "ledger", state: "draft" }, label: "draft" },
};

/** Every story in one proportional bar by derived state, with each count opening its stories. */
function Contracts({ ctx }: { ctx: Context }) {
  const counts: Record<string, number> = {};
  for (const s of ctx.portfolio.stories) {
    const k = storyState(s, ctx).key;
    counts[k] = (counts[k] ?? 0) + 1;
  }
  // Ready leaves out archived and superseded specs, as Next does; those stories are counted apart.
  const ready = readyBySpec(ctx).reduce((n, g) => n + g.stories.length, 0);
  const retired = (counts.ready ?? 0) - ready;
  counts.ready = ready;
  const total = ctx.portfolio.stories.length;
  const parts = [
    ...STATE_ORDER.map((s) => ({ key: s as string, n: counts[s] ?? 0 })),
    { key: "retired", n: retired },
  ].filter((p) => p.n > 0);
  return (
    <Section
      title="Contracts at a glance"
      caption={`${plural(total, "story", "stories")} in ${plural(ctx.portfolio.specs.length, "spec")}, placed by evidence.`}
    >
      {total > 0 && (
        <div
          className="aed-bar"
          role="img"
          aria-label={parts
            .map((p) => `${p.n} ${CONTRACT_LINKS[p.key]?.label ?? "ready in retired specs"}`)
            .join(", ")}
        >
          {parts.map((p) => (
            <span key={p.key} data-s={p.key} style={{ flexGrow: p.n }} />
          ))}
        </div>
      )}
      <p className="aed-legend aed-legend-lg">
        {parts.map((p) =>
          CONTRACT_LINKS[p.key] ? (
            <ViewLink
              key={p.key}
              view={CONTRACT_LINKS[p.key].view}
              params={CONTRACT_LINKS[p.key].params}
            >
              <StateMark state={p.key} label={`${p.n} ${CONTRACT_LINKS[p.key].label}`} />
            </ViewLink>
          ) : (
            <span key={p.key} className="aed-faint">
              {p.n} ready in archived or superseded specs
            </span>
          ),
        )}
      </p>
    </Section>
  );
}

function SinceRelease({ ctx }: { ctx: Context }) {
  const w = releaseWindow(ctx);
  const basis = w.tag
    ? `since ${w.tag} (${day(w.since)})`
    : "in the last 14 days, since no release tag was read";
  return (
    <Section
      title="Since the last release"
      count={w.efforts.length}
      caption={
        w.efforts.length
          ? `Efforts landed ${basis}. Dates come from Git where it was read, else from the note.`
          : undefined
      }
      empty={w.efforts.length ? undefined : `Nothing landed ${basis}.`}
    >
      {() => (
        <ul className="aed-rows">
          {w.efforts.map((e) => (
            <li key={e.path} className="aed-row-head">
              <RecordLink path={e.path}>{e.name}</RecordLink>
              <span className="aed-id">{e.id}</span>
              <span className="aed-row-end aed-muted aed-num">
                {day(e.date)}
                {e.source !== "git" ? ` (${e.source})` : ""}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

type Status = { setupGaps?: { file: string; line: number | null; text: string }[] };

/** A first-day repository: one start card and the policy placeholders still to fill in. */
function FirstDay() {
  const status = useActionQuery<Status>(
    "agentic-engineering/status",
    {},
    { refetchInterval: false, retry: false },
  );
  const gaps = status.data?.setupGaps ?? [];
  return (
    <>
      <section className="aed-start" aria-label="Start">
        <h2>No specs or efforts yet</h2>
        <p className="aed-muted">
          This fills in as you write specs in docs/specs and open efforts in docs/efforts. Start
          with the outcome you want; an agent drafts the first spec with you.
        </p>
        <div className="aed-acts">
          <RowRequest shown text={startSpecifying()} label="Write the first spec" />
        </div>
      </section>
      {gaps.length > 0 && (
        <Section
          title="Setup still to settle"
          count={gaps.length}
          caption="Bracketed placeholders in the team's engineering policy."
        >
          <ul className="aed-rows">
            {gaps.map((g) => (
              <li key={`${g.file}:${g.line}:${g.text}`} className="aed-row-head">
                <RecordLink path={g.file}>{g.text}</RecordLink>
                <span className="aed-id">
                  {g.file}
                  {g.line ? `:${g.line}` : ""}
                </span>
              </li>
            ))}
          </ul>
        </Section>
      )}
    </>
  );
}

export default function Home() {
  const { ctx, query, notices, live } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx && !live.read.pending) markReady();
  }, [ctx, live.read.pending, markReady]);
  const empty = ctx && !ctx.portfolio.specs.length && !ctx.efforts.length;
  const flights = ctx ? flightRows(ctx) : [];
  const user = useCurrentUser();
  const owed = ctx ? owedChecks(ctx) : [];
  const human = ctx
    ? owedChecks(ctx, { user: user?.path ?? null }).filter((r) => humanOnly(r.kind))
    : [];
  const needs = ctx ? needsYou(ctx, { user: user?.path ?? null }) : null;
  const delivered = ctx
    ? ctx.portfolio.stories.filter((s) => storyState(s, ctx).key === "delivered").length
    : 0;
  const proposed = ctx ? ctx.portfolio.decisions.filter((d) => d.status === "proposed").length : 0;
  return (
    <Page>
      <AreaHeader title="Agentic Engineering" hideTitle>
        {ctx && !empty && (
          <>
            <ViewLink view={VIEW.specs}>{plural(ctx.portfolio.specs.length, "spec")}</ViewLink> hold{" "}
            {plural(ctx.portfolio.stories.length, "story", "stories")}, of which{" "}
            <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }}>
              {delivered} are delivered but not settled
            </ViewLink>
            . {plural(ctx.efforts.length, "effort")}:{" "}
            <ViewLink view={VIEW.work} params={{ tab: "shipped" }}>
              {cadence(ctx).landed} landed
            </ViewLink>
            ,{" "}
            <ViewLink view={VIEW.work} params={{ tab: "inflight" }}>
              {flights.length} in flight
            </ViewLink>
            {proposed > 0 && (
              <>
                ;{" "}
                <ViewLink view={VIEW.decisions} params={{ tab: "waiting" }}>
                  {plural(proposed, "decision")} waiting
                </ViewLink>
              </>
            )}
            .
          </>
        )}
      </AreaHeader>
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Needs you" status={sectionStatus(query)} what="the portfolio">
          {() => null}
        </Section>
      ) : empty ? (
        <FirstDay />
      ) : (
        <>
          <Facts
            ctx={ctx}
            ghRead={!live.read.gh && !live.read.git && !live.read.pending}
            owed={owed}
            human={human}
          />
          {needs && <NeedsYou ctx={ctx} user={user} needs={needs} />}
          <WaitingOnYou ctx={ctx} rows={flights} />
          <OnlyYou rows={human} user={user} />
          <Contracts ctx={ctx} />
          <SinceRelease ctx={ctx} />
        </>
      )}
    </Page>
  );
}
