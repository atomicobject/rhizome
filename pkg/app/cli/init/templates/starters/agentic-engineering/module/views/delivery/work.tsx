// Work (SPEC-0143 US2, US3): efforts in flight across branches and pull requests, the checks
// people owe on landed work, and what shipped by week and release.
import { useEffect } from "react";
import { Section, sectionStatus, useMarkReady, useViewParams } from "@rhizome/kit";
import {
  cadence,
  isChange,
  owedChecks,
  personMatches,
  quietBranch,
  reviewState,
} from "./lib/model.mjs";
import { useCurrentUser, useDelivery } from "./data.tsx";
import { FLIGHT, FlightList, flightRows } from "./inflight.tsx";
import { OwedTab } from "./owed.tsx";
import { ShippedTab } from "./river.tsx";
import {
  About,
  AreaHeader,
  AreaTabs,
  Notices,
  Page,
  VIEW,
  ViewLink,
  plural,
  useTab,
} from "./parts.tsx";

export function WorkArea() {
  const { ctx, query, notices } = useDelivery({ live: true, history: true });
  const params = useViewParams();
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const flights = ctx ? flightRows(ctx) : [];
  const owed = ctx ? owedChecks(ctx).length : 0;
  const owedRead = ctx?.reads.owed ?? true;
  const landed = ctx ? cadence(ctx).landed : 0;
  const tabs = [
    { value: "inflight", label: "In flight", count: flights.length },
    { value: "owed", label: "Owed checks", count: owedRead ? owed : undefined },
    { value: "shipped", label: "Shipped", count: landed },
  ];
  const none = ctx && !ctx.efforts.length;
  const tab = useTab(tabs);
  const owedTab = tab === "owed";
  // Home's rolled-up rows count the user's and unowned efforts, and open their list with who=mine.
  const mineOnly = tab === "inflight" && params.who === "mine";
  const user = useCurrentUser(owedTab || mineOnly);
  const position = typeof params.position === "string" ? params.position : null;
  // Home's ready and not-ready rows open the pull requests they counted, read by the same rule.
  const state = params.state === "ready" || params.state === "blocked" ? params.state : null;
  // Home's quiet-branch row opens the branches it counted, by the same rule.
  const quiet = params.quiet === "true";
  // Home's Waiting on you opens the branches and pull requests it counted, leaving out landed work.
  const changes = params.changes === "true";
  const reviewed = (r: (typeof flights)[number]) => {
    const read = ctx ? reviewState(r.effort, ctx) : null;
    return read ? (read.blockers.length ? "blocked" : "ready") : null;
  };
  const shown = flights.filter(
    (r) =>
      (!position || r.position.key === position) &&
      (!state || reviewed(r) === state) &&
      (!quiet || (ctx !== null && quietBranch(r.effort, ctx))) &&
      (!changes || isChange(r.position.key)) &&
      (!mineOnly || personMatches(r.effort.owner, user?.path ?? null)),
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
          : mineOnly
            ? "efforts in flight"
            : null;
  const owner = mineOnly ? `, owned by ${user?.name ?? "you"} or no one,` : "";
  return (
    <Page>
      <AreaHeader title="Work">
        {ctx && (
          <>
            <ViewLink view={VIEW.work} params={{ tab: "inflight" }}>
              {flights.length} in flight
            </ViewLink>
            ,{" "}
            <ViewLink view={VIEW.work} params={{ tab: "owed" }}>
              {owedRead ? `${plural(owed, "check")} owed` : "owed checks not read"}
            </ViewLink>
            , and{" "}
            <ViewLink view={VIEW.work} params={{ tab: "shipped" }}>
              {plural(landed, "effort")} landed
            </ViewLink>
            .
          </>
        )}
      </AreaHeader>
      {!none && <AreaTabs label="Work" tabs={tabs} value={tab} />}
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Efforts" status={sectionStatus(query)} what="efforts">
          {() => null}
        </Section>
      ) : none ? (
        <p className="aed-cap">No efforts yet. Efforts live under docs/efforts.</p>
      ) : tab === "inflight" ? (
        <>
          {showing && (
            <p className="aed-filters">
              Showing {showing}
              {owner} only.{" "}
              <ViewLink view={VIEW.work} params={{ tab: "inflight" }}>
                Show all {flights.length}
              </ViewLink>
            </p>
          )}
          <p className="aed-cap">
            Efforts on a branch, in review, or landed and still open.
            <About>
              Positions are exclusive and derived in order: in review, on a branch (quiet after
              seven days without a commit), then landed and still open. Branches are compared with
              the default branch by path, so a squash merge leaves nothing behind. The marks run
              plan, change, then landing; a filled mark is met.
            </About>
          </p>
          {shown.length ? (
            <FlightList ctx={ctx} rows={shown} />
          ) : (
            <p className="aed-cap">No effort is in flight.</p>
          )}
        </>
      ) : owedTab ? (
        <OwedTab ctx={ctx} user={user} />
      ) : (
        <ShippedTab ctx={ctx} />
      )}
    </Page>
  );
}

export default WorkArea;
