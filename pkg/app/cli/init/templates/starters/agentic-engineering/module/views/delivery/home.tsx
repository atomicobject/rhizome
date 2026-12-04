// Delivery Home, the lead's desk (SPEC-0143 US1): what needs a person now, ranked by fixed
// signals; work in flight; checks only a person can do; the contracts at a glance; and, last,
// what landed since the newest release.
import { useEffect } from "react";
import { Section, sectionStatus, useActionQuery, useMarkReady } from "@rhizome/kit";
import {
  NEEDS_YOU_LIMIT,
  needsYou,
  owedChecks,
  readyBySpec,
  releaseWindow,
  storyState,
  upkeep,
} from "./lib/model.mjs";
import { modelRequest, startSpecifying } from "./lib/requests.mjs";
import { useCurrentUser, useDelivery, type Context, type User } from "./data.tsx";
import { FlightList, flightRows } from "./inflight.tsx";
import { OwedPreview } from "./owed.tsx";
import {
  AreaHeader,
  Notices,
  Page,
  RecordLink,
  Request,
  StateMark,
  VIEW,
  ViewLink,
  day,
  plural,
} from "./parts.tsx";

type Row = ReturnType<typeof needsYou>["rows"][number];

/** Where a Needs-you row opens: its record, its decision inside its owner, or the settle list. */
function RowTarget({ ctx, row }: { ctx: Context; row: Row }) {
  const target = row.target as { path?: string; ref?: string | null; url?: string; list?: string };
  if (target.list === "delivered")
    return (
      <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }}>
        Open the stories to settle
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
      <ViewLink view={VIEW.branch} params={{ ref: target.ref, path: target.path }}>
        Open from {target.ref}
      </ViewLink>
    ) : (
      <RecordLink path={target.path} className="aed-pl">
        Open the {row.signal === "owed" ? "effort" : "record"}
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
      caption={`${user ? `For ${user.name}, with unassigned work. ` : ""}Ranked by fixed signals: changes ready to merge, decisions waiting, owed checks (overdue first), changes not ready, landed efforts still open, quiet branches, then stories to settle. At most ${NEEDS_YOU_LIMIT} show${hidden ? `; ${hidden} more wait behind them` : ""}.`}
    >
      <ol className="aed-moves">
        {rows.map((row, i) => (
          <li key={row.key}>
            <span className="aed-move-n">{i + 1}</span>
            <div>
              <h3 className="aed-move-title">{row.title}</h3>
              <p className="aed-move-reason">{row.reason}</p>
              <div className="aed-acts">
                <RowTarget ctx={ctx} row={row} />
                <Request
                  text={modelRequest(
                    row.request,
                    row.target.path
                      ? [
                          {
                            path: row.target.path,
                            ref: (row.target as { ref?: string | null }).ref ?? null,
                          },
                        ]
                      : [],
                  )}
                />
              </div>
            </div>
          </li>
        ))}
      </ol>
    </Section>
  );
}

/** The facts strip: each figure opens exactly the list it counts. */
function Facts({ ctx, ghRead }: { ctx: Context; ghRead: boolean }) {
  const flights = flightRows(ctx);
  const review = flights.filter((r) => r.position.key === "in-review").length;
  const owed = owedChecks(ctx);
  const proposed = ctx.portfolio.decisions.filter((d) => d.status === "proposed").length;
  const settle = ctx.portfolio.stories.filter((s) => storyState(s, ctx).key === "delivered");
  const unclosed = upkeep(ctx).unclosed;
  const latest = releaseWindow(ctx).efforts[0] ?? null;
  const fact = (
    label: string,
    value: string | number,
    sub: string,
    view: string,
    params: Record<string, string>,
  ) => (
    <ViewLink view={view} params={params} className="aed-fact" label={`${value} ${label}, ${sub}`}>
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
      {fact("Decisions waiting", proposed, "proposed", VIEW.decisions, { tab: "waiting" })}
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
        <RecordLink path={latest.path} className="aed-fact">
          <span className="aed-fact-label">Latest landed</span>
          <span className="aed-fact-value">{day(latest.date)}</span>
          <span className="aed-fact-sub">{latest.name}</span>
        </RecordLink>
      ) : null}
    </div>
  );
}

function Contracts({ ctx }: { ctx: Context }) {
  const counts: Record<string, number> = {};
  for (const s of ctx.portfolio.stories) {
    const k = storyState(s, ctx).key;
    counts[k] = (counts[k] ?? 0) + 1;
  }
  counts.ready = readyBySpec(ctx).reduce((n, g) => n + g.stories.length, 0);
  return (
    <Section
      title="Contracts at a glance"
      caption={`${plural(ctx.portfolio.specs.length, "spec")} hold ${plural(ctx.portfolio.stories.length, "story", "stories")}, placed by evidence beside their authored status.`}
    >
      <p className="aed-legend" style={{ fontSize: 14 }}>
        <ViewLink view={VIEW.specs} params={{ tab: "ledger", state: "satisfied" }}>
          <StateMark state="satisfied" label={`${counts.satisfied ?? 0} satisfied`} />
        </ViewLink>
        <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }}>
          <StateMark state="delivered" label={`${counts.delivered ?? 0} delivered, not settled`} />
        </ViewLink>
        <ViewLink view={VIEW.specs} params={{ tab: "next" }}>
          <StateMark state="ready" label={`${counts.ready ?? 0} ready, in no effort`} />
        </ViewLink>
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
      caption={`Efforts landed ${basis}. Dates come from Git where it was read, else from the note.`}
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
          Delivery fills in as you write specs in docs/specs and open efforts in docs/efforts. Start
          with the outcome you want; an agent drafts the first spec with you.
        </p>
        <div className="aed-acts">
          <Request text={startSpecifying()} label="Write the first spec" />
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
  const owed = ctx ? owedChecks(ctx, { user: user?.path ?? null }) : [];
  const needs = ctx ? needsYou(ctx, { user: user?.path ?? null }) : null;
  // Owed checks already ranked into Needs you are not repeated below it.
  const ranked = new Set(needs?.rows.map((r) => r.key));
  const moreOwed = owed.filter((r) => !ranked.has(`owed:${r.item.ref}`));
  const delivered = ctx
    ? ctx.portfolio.stories.filter((s) => storyState(s, ctx).key === "delivered").length
    : 0;
  return (
    <Page>
      <AreaHeader title="Delivery">
        {ctx && !empty && (
          <>
            <ViewLink view={VIEW.specs}>{plural(ctx.portfolio.specs.length, "spec")}</ViewLink> hold{" "}
            {plural(ctx.portfolio.stories.length, "story", "stories")}, of which{" "}
            <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }}>
              {delivered} are delivered but not settled
            </ViewLink>
            .{" "}
            <ViewLink view={VIEW.work} params={{ tab: "shipped" }}>
              {plural(ctx.efforts.length, "effort")}
            </ViewLink>
            ,{" "}
            <ViewLink view={VIEW.work} params={{ tab: "inflight" }}>
              {flights.length} in flight
            </ViewLink>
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
          <Facts ctx={ctx} ghRead={!live.read.gh && !live.read.git && !live.read.pending} />
          {needs && <NeedsYou ctx={ctx} user={user} needs={needs} />}
          <Section
            title="In flight"
            count={flights.length}
            caption="Efforts on a branch, in review, or landed and still open. The marks track scope frozen, plan approval, closed, pull request, checks, review, landed, and owed checks."
            empty={flights.length ? undefined : "No effort is in flight."}
          >
            {() => <FlightList ctx={ctx} rows={flights} limit={4} />}
          </Section>
          {moreOwed.length > 0 && (
            <Section
              title="More owed checks"
              count={moreOwed.length}
              caption={`Checks a person owes on landed work${user ? `, assigned to ${user.name} or to no one` : ""}, overdue first, beyond those in Needs you.`}
              controls={
                <ViewLink view={VIEW.work} params={{ tab: "owed" }}>
                  All {plural(owed.length, "owed check")}
                </ViewLink>
              }
            >
              <OwedPreview rows={moreOwed} />
            </Section>
          )}
          <Contracts ctx={ctx} />
          <SinceRelease ctx={ctx} />
        </>
      )}
    </Page>
  );
}
