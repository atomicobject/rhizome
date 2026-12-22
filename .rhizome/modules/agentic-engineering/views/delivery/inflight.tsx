// An effort's state as every page reads it: its position, its gates, its pull request, what is still
// owed, and the one request that moves it on. Shared by the In hand panel, Work, Home and the effort page.
import {
  changeRequest,
  defaultCopy,
  effortDate,
  effortPosition,
  gateTrack,
  liveEntry,
  owedChecks,
  quietBranch,
  reviewState,
  statusOnDefault,
  storyState,
} from "./lib/model.mjs";
import { effortAnswer } from "./lib/answers.mjs";
import {
  closeEffort,
  modelRequest,
  resumeEffort,
  reviewChange,
  startEffort,
} from "./lib/requests.mjs";
import type { Context, Effort, Story } from "./data.tsx";

export const FLIGHT = [
  { key: "in-review", label: "In review" },
  { key: "on-branch", label: "On a branch" },
  { key: "landed-open", label: "Landed, still open" },
] as const;

export type FlightRow = {
  effort: Effort;
  position: { key: string; label: string; reason: string };
  refName: string | null;
  tip: string | null;
  pr: { number: number; url: string; isDraft: boolean } | null;
};

/** Efforts in flight, in position order, oldest branch tip last. */
export function flightRows(ctx: Context): FlightRow[] {
  const order = FLIGHT.map((f) => f.key as string);
  return ctx.efforts
    .map((effort) => {
      const position = ctx.positions.get(effort.path) ?? effortPosition(effort, ctx);
      const entry = liveEntry(effort, ctx);
      return {
        effort,
        position,
        refName: entry?.ref.name ?? null,
        tip: entry?.ref.tip ?? null,
        pr: entry?.ref.pr ?? null,
      };
    })
    .filter((r) => order.includes(r.position.key))
    .sort((a, b) => order.indexOf(a.position.key) - order.indexOf(b.position.key));
}

type Entry = Parameters<typeof changeRequest>[2];

/** An effort as an agent should find it: the branch too, when only a branch has it. */
export const effortLocator = (effort: Effort, refName?: string | null) => ({
  id: effort.id,
  title: effort.name,
  path: effort.path,
  ref: effort.onDefault ? null : (refName ?? null),
});

/**
 * A change's request and the action that names it, alike on Home, Work, and the effort pages: the pull
 * request's request when one was read, else close a landed effort or resume a branch.
 */
export function changeAction(
  ctx: Context,
  effort: Effort,
  position: { key: string; reason: string } | null | undefined,
  at: Parameters<typeof closeEffort>[0],
  entry?: Entry,
) {
  const pr = changeRequest(effort, ctx, entry ?? liveEntry(effort, ctx));
  if (pr) return { label: pr.ask, text: modelRequest(pr, [pr.record ?? at]) };
  if (position?.key === "in-review")
    return { label: "Check it can merge", text: reviewChange(at, null, position.reason) };
  if (position?.key === "archived")
    return { label: "Review it", text: reviewChange(at, null, position.reason) };
  if (position?.key === "landed-open" && statusOnDefault(effort, ctx) === "planned")
    return { label: "Start it", text: startEffort(at, position.reason) };
  if (position?.key === "landed-open")
    return { label: "Close it", text: closeEffort(at, position.reason) };
  return { label: "Resume it", text: resumeEffort(at, position?.reason) };
}

/** Everything a row, a leaf or a page says about one effort, from reads the page already has. */
export function effortState(ctx: Context, effort: Effort, at?: Entry) {
  const entry = at ?? liveEntry(effort, ctx);
  const position = at
    ? effortPosition(effort, ctx, at)
    : (ctx.positions.get(effort.path) ?? effortPosition(effort, ctx));
  const review = reviewState(effort, ctx, entry);
  const checks = owedChecks(ctx, { path: effort.path });
  const frozen: string[] =
    entry?.snapshot.stories ?? defaultCopy(effort, ctx)?.stories ?? effort.frozenStories ?? [];
  const stories = frozen.map((id) => ctx.storiesById.get(id)).filter((s): s is Story => Boolean(s));
  const settle = stories.filter((s) => storyState(s, ctx).key === "delivered");
  const landed = effort.onDefault && !entry;
  const landedAt = landed ? effortDate(effort, ctx) : null;
  const closure = entry?.snapshot.closure ?? effort.closure;
  return {
    entry,
    position,
    review,
    checks,
    /** The frozen story ids, in the index or not. */
    frozen,
    stories,
    settle,
    closure,
    landedAt: landedAt && landedAt.source !== "created-at" ? landedAt.date : null,
    gates: gateTrack(effort, ctx, entry),
    answer: effortAnswer({
      position: position.key,
      quiet: quietBranch(effort, ctx),
      status: entry?.snapshot.status ?? effort.status,
      now: ctx.now,
      pr: review?.pr ?? null,
      blockers: review?.blockers,
      gitRead: ctx.reads.git,
      ghRead: ctx.reads.gh,
      owedRead: ctx.reads.owed,
      tipDate: entry?.ref.tipDate,
      landedAt: landedAt && landedAt.source !== "created-at" ? landedAt.date : null,
      checks,
      unsettled: settle.length,
      stories: frozen.length,
      unchecked: closure?.unchecked ?? 0,
    }),
  };
}
