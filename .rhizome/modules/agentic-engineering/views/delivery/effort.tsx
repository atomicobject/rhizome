// The effort page for EffortNote and EffortWorkspace (SPEC-0143 US3). Outcome first: what is still
// owed, what was actually delivered, the gate track, pull requests and landing, the stories it
// froze, decisions, and review rounds. Plan, scope, and closure fold away; the execution log is
// read only when opened. A `decision` param focuses one decision.
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import {
  Facts,
  RecordPage,
  Section,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  useViewContext,
  useViewParams,
} from "@rhizome/kit";
import { gateTrack, liveEntry, owedChecks, reviewRounds, storyState } from "./lib/model.mjs";
import { closeEffort, resumeEffort } from "./lib/requests.mjs";
import { changeAction } from "./inflight.tsx";
import { RoundLine } from "./rounds.tsx";
import { useDelivery, type Context, type Effort } from "./data.tsx";
import { OwedPreview } from "./owed.tsx";
import {
  DecisionItems,
  Fold,
  LinkSource,
  MarkdownBody,
  refArg,
  type DecisionItem,
} from "./record-parts.tsx";
import {
  GateTrack,
  Notices,
  RecordLink,
  RowRequest,
  STATE_LABEL,
  StateMark,
  StoryLink,
  VIEW,
  ViewLink,
  WritePreview,
  day,
  idInTitle,
  plural,
} from "./parts.tsx";

type Body = { content?: string | null } | null;
type Material = {
  title?: string | null;
  ref: { notePath: string };
  actualDelivered?: Body;
  deviations?: Body;
  closureChecklist?: Body;
  executionNotes?: Body;
};
type EffortRead = {
  title: string;
  ref: { notePath: string; typeName?: string | null };
  id?: string;
  name?: string;
  status?: string;
  summary?: string;
  createdAt?: string | null;
  closedAt?: string | null;
  planApprovedBy?: string | null;
  pullRequests?: string[] | null;
  owner?: { displayName?: string | null; ref?: { notePath: string } } | null;
  followsUp?: { id: string; name?: string; ref?: { notePath: string } } | null;
  governingSpecs?:
    | { id: string; title?: string; ref?: { notePath: string; typeName?: string } }[]
    | null;
  scope?: Body;
  actualDelivered?: Body;
  originalIntendedDelivery?: Body;
  deviations?: Body;
  plan?: Body;
  planApproval?: Body;
  specSetFrozen?: Body;
  storiesInScopeFrozen?: Body;
  closureChecklist?: Body;
  compoundingFollowUps?: Body;
  reviewLedger?: Body;
  statusSection?: Body;
  decisions?: { decisions?: DecisionItem[] | null } | null;
  implementationPlan?: Material | null;
  workLog?: Material | null;
  frozenScope?: Material | null;
  materials?: Material[] | null;
};

const NODE = "... on Node { title ref { notePath typeName } }";
const MATERIAL = `title ref { notePath } actualDelivered { content } deviations { content } closureChecklist { content }`;
const EFFORT_QUERY = `query AgenticEngineeringEffort($ref: String!) {
  node(ref: $ref) {
    title ref { notePath typeName }
    ... on Effort {
      id name status summary createdAt closedAt planApprovedBy pullRequests
      owner { displayName ${NODE} }
      followsUp { id name ${NODE} }
      governingSpecs { id ${NODE} }
    }
    ... on EffortNote {
      scope { content } actualDelivered { content } originalIntendedDelivery { content } deviations { content }
      plan { content } planApproval { content } specSetFrozen { content } storiesInScopeFrozen { content }
      closureChecklist { content } compoundingFollowUps { content } reviewLedger { content } statusSection { content }
      decisions { decisions { title status decided question why supersedes by { displayName } ref { ref } } }
    }
    ... on EffortWorkspace {
      implementationPlan { ${MATERIAL} } workLog { ${MATERIAL} } frozenScope { ${MATERIAL} } materials { title ref { notePath } }
    }
  }
}`;
const LOG_QUERY = `query AgenticEngineeringEffortLog($ref: String!) {
  node(ref: $ref) { ... on EffortNote { executionNotes { content } } ... on EffortWorkspace { workLog { executionNotes { content } } } }
}`;

/** Opens a fold or section further down the page and scrolls to it. */
function Jump({ to, children }: { to: string; children: ReactNode }) {
  return (
    <button
      type="button"
      className="aed-pl"
      onClick={() => {
        const el = document.getElementById(to);
        if (el instanceof HTMLDetailsElement) el.open = true;
        el?.scrollIntoView({ block: "start", behavior: "smooth" });
      }}
    >
      {children}
    </button>
  );
}

/** Long Markdown shown to about eight lines, with a control to read the rest. */
function Clamped({ source, from }: { source: string; from?: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [long, setLong] = useState(false);
  const [all, setAll] = useState(false);
  useLayoutEffect(() => {
    const el = box.current;
    if (el) setLong(el.scrollHeight > el.clientHeight + 4);
  }, [source]);
  return (
    <>
      <div ref={box} className={all ? undefined : "aed-clamped"} data-long={long || undefined}>
        <MarkdownBody source={source} from={from} />
      </div>
      {(long || all) && (
        <button type="button" className="aed-pl aed-more" onClick={() => setAll(!all)}>
          {all ? "Show less" : "Read all"}
        </button>
      )}
    </>
  );
}

/** Still owed: open checks, unchecked closure items, frozen stories not yet satisfied, and a landed effort left open. */
function StillOwed({ ctx, effort }: { ctx: Context; effort: Effort }) {
  const checks = owedChecks(ctx, { path: effort.path });
  const unsettled = (effort.frozenStories ?? [])
    .map((id: string) => ctx.storiesById.get(id))
    .filter((s): s is NonNullable<typeof s> => !!s && storyState(s, ctx).key !== "satisfied");
  const unchecked = effort.closure?.unchecked ?? 0;
  const position = ctx.positions.get(effort.path);
  const landedOpen = position?.key === "landed-open";
  if (!checks.length && !unsettled.length && !unchecked && !landedOpen)
    return (
      <p className="aed-cap">
        {ctx.reads.owed
          ? "Nothing is owed: no open checks, closure items, or unsettled stories."
          : `No closure items or unsettled stories; ${ctx.reads.owedReason}, so open checks are unknown.`}
      </p>
    );
  return (
    <>
      {landedOpen && <p>Not closed yet; closing it records what was delivered.</p>}
      {(unchecked > 0 || unsettled.length > 0) && (
        <p className="aed-row-meta">
          {unchecked > 0 && (
            <Jump to="aed-closure">{plural(unchecked, "closure item")} unchecked</Jump>
          )}
          {unsettled.length > 0 && (
            <Jump to="aed-frozen">
              {plural(unsettled.length, "frozen story", "frozen stories")} not satisfied
            </Jump>
          )}
        </p>
      )}
      {checks.length > 0 && <OwedPreview rows={checks} limit={checks.length} />}
    </>
  );
}

/** Pull requests and landing: authored numbers, the live pull request, and the landing commit. */
function Landing({ ctx, effort }: { ctx: Context; effort: Effort }) {
  const entry = liveEntry(effort, ctx);
  const landing = ctx.history?.efforts?.[effort.path];
  const pr = entry?.ref.pr ?? null;
  const authored = effort.pullRequests ?? [];
  return (
    <dl className="aed-dl">
      <dt>Pull requests</dt>
      <dd>
        {pr ? (
          <a className="aed-pl" href={pr.url} target="_blank" rel="noreferrer">
            #{pr.number} {pr.isDraft ? "draft" : String(pr.state ?? "open").toLowerCase()}
          </a>
        ) : null}
        {authored
          .filter((n: string) => !pr || String(n).replace("#", "") !== String(pr.number))
          .map((n: string) => (
            <span key={n}> {String(n).startsWith("#") ? n : `#${n}`}</span>
          ))}
        {!pr && !authored.length && (
          <span className="aed-muted">
            {landing?.pr ? `none in the note; it landed from #${landing.pr}` : "none recorded"}
          </span>
        )}
      </dd>
      {entry && (
        <>
          <dt>Branch</dt>
          <dd>
            <span className="aed-id">{entry.ref.name}</span>
            {entry.ref.tipDate && (
              <span className="aed-muted"> · last commit {day(entry.ref.tipDate)}</span>
            )}
          </dd>
        </>
      )}
      <dt>Landed</dt>
      <dd>
        {landing?.date ? (
          <>
            {day(landing.date)} <span className="aed-id">{landing.sha.slice(0, 8)}</span>
            {landing.pr ? ` from #${landing.pr}` : ""}
          </>
        ) : landing ? (
          <span className="aed-muted">
            date unknown: added by {landing.bulk ?? "a bulk commit"}{" "}
            <span className="aed-id">{landing.sha.slice(0, 8)}</span>
            {effort.closedAt ? `; closed ${day(effort.closedAt)} per the note` : ""}
          </span>
        ) : effort.onDefault ? (
          <span className="aed-muted">
            {ctx.reads.historyReason
              ? `not read: ${ctx.reads.historyReason}`
              : "no landing commit found"}
          </span>
        ) : (
          <span className="aed-muted">not on the default branch</span>
        )}
      </dd>
    </dl>
  );
}

function FrozenStories({ ctx, effort }: { ctx: Context; effort: Effort }) {
  const stories = (effort.frozenStories ?? []).map((id: string) => ({
    id,
    story: ctx.storiesById.get(id),
  }));
  if (!stories.length) return <p className="aed-cap">No stories are frozen into this effort.</p>;
  // A state every story shares is said once above them; each row keeps only its mark.
  const keys = new Set(stories.map(({ story }) => (story ? storyState(story, ctx).key : "none")));
  const one = stories.length > 1 && keys.size === 1 ? [...keys][0] : null;
  return (
    <>
      {one && (
        <p className="aed-cap">
          All {stories.length} {(STATE_LABEL[one] ?? "not indexed").toLowerCase()}.
        </p>
      )}
      <ul className="aed-cells-list">
        {stories.map(({ id, story }) => {
          const state = story ? storyState(story, ctx) : null;
          const spec = story ? ctx.specsById.get(story.specId) : null;
          return (
            <li key={id} className="aed-row-head">
              <StateMark
                state={state?.key ?? "none"}
                label={one ? "" : state ? undefined : "not indexed"}
              />
              {story ? (
                <StoryLink
                  story={{ id, path: story.path }}
                  specKind={spec?.kind}
                  className="aed-title"
                >
                  {story.title}
                </StoryLink>
              ) : (
                <span className="aed-muted">{id}</span>
              )}
              {!(story && idInTitle(id, story.title)) && <span className="aed-id">{id}</span>}
              {/* A reason that names this effort repeats the page it is on. */}
              {!one && state && !state.reason.includes(effort.id) && (
                <span className="aed-faint">{state.reason}</span>
              )}
            </li>
          );
        })}
      </ul>
    </>
  );
}

function ExecutionLog({
  refValue,
  workspace,
  from,
}: {
  refValue: string;
  workspace: boolean;
  from?: string;
}) {
  const [open, setOpen] = useState(false);
  const log = useGraphQL<{
    node: { executionNotes?: Body; workLog?: { executionNotes?: Body } | null } | null;
  }>(LOG_QUERY, { ref: refValue }, { enabled: open, partial: true });
  const body = workspace
    ? log.data?.node?.workLog?.executionNotes?.content
    : log.data?.node?.executionNotes?.content;
  return (
    <Fold title="Execution log" note="read when opened" open={open} onToggle={setOpen}>
      {open && !log.data ? (
        <p className="aed-muted">Reading the log…</p>
      ) : body ? (
        <MarkdownBody source={body} from={from} />
      ) : (
        <p className="aed-muted">This effort has no execution notes.</p>
      )}
    </Fold>
  );
}

export default function EffortPage() {
  const context = useViewContext();
  const params = useViewParams();
  const ref = context.kind === "node" ? context.ref : null;
  const refValue = refArg(ref);
  const own = useGraphQL<{ node: EffortRead | null }>(
    EFFORT_QUERY,
    { ref: refValue },
    { enabled: ref !== null, partial: true },
  );
  const { ctx, notices } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  const read = own.data?.node ?? null;
  useEffect(() => {
    if (own.data) markReady();
  }, [own.data, markReady]);
  const focusDecision = typeof params.decision === "string" ? params.decision : null;
  useEffect(() => {
    if (read && focusDecision)
      document.getElementById(`decision-${focusDecision}`)?.scrollIntoView({ block: "start" });
  }, [read, focusDecision]);
  const path = read?.ref.notePath ?? ref?.notePath ?? "";
  const effort = ctx?.effortsByPath.get(path) ?? null;
  const position = effort ? ctx?.positions.get(path) : null;
  const workspace =
    (read?.ref.typeName ?? (context.kind === "node" ? context.type : "")) === "EffortWorkspace";
  const material = read?.workLog ?? read?.implementationPlan ?? null;
  const delivered = read?.actualDelivered?.content ?? material?.actualDelivered?.content ?? null;
  // A workspace's sections live in its materials, and their links resolve from there.
  const materialPath = material?.ref.notePath;
  const decisions = read?.decisions?.decisions ?? [];
  const ledger = reviewRounds(read?.reviewLedger?.content);
  const locator = { id: read?.id, title: read?.name ?? read?.title, path };
  const open = read?.status === "planned" || read?.status === "active";
  return (
    <main className="aed-page">
      <LinkSource.Provider value={path || undefined}>
        <RecordPage
          title={read?.name ?? read?.title ?? "Effort"}
          wrapTitle
          status={sectionStatus(own)}
          what="this effort"
          facts={
            read && (
              <Facts>
                <span className="rz-fact aed-id">{read.id}</span>
                <span className="rz-fact">
                  Authored <b>{read.status}</b>
                  {position ? ` · ${position.label}` : ""}
                </span>
                {read.owner?.displayName && (
                  <span className="rz-fact">
                    Owner <b>{read.owner.displayName}</b>
                  </span>
                )}
                {read.createdAt && (
                  <span className="rz-fact">
                    Opened <b>{day(read.createdAt)}</b>
                  </span>
                )}
                {read.closedAt && (
                  <span className="rz-fact">
                    Closed <b>{day(read.closedAt)}</b>
                  </span>
                )}
              </Facts>
            )
          }
          actions={
            read && (
              <>
                <ViewLink view={VIEW.trace} params={{ path }}>
                  Trace
                </ViewLink>
              </>
            )
          }
        >
          {() =>
            read && (
              <div className="aed-record">
                <Notices items={notices} />
                {read.summary && <p className="aed-outcome">{read.summary}</p>}
                {(open || position?.key === "in-review") && (
                  <div className="aed-acts">
                    {/* A note previews its closing below; a workspace has no preview, so it asks. */}
                    {(position?.key !== "landed-open" || workspace) && (
                      <RowRequest
                        shown
                        {...(ctx && effort
                          ? changeAction(ctx, effort, position, locator)
                          : { label: "Resume it", text: resumeEffort(locator), draft: true })}
                      />
                    )}
                    {open && !workspace && (
                      <WritePreview
                        action="effort-close"
                        input={{ effort: path }}
                        route="close"
                        label="Preview closing"
                        fallback={closeEffort(locator)}
                      />
                    )}
                  </div>
                )}
                {ctx && effort && (
                  <Section title="Still owed">
                    <StillOwed ctx={ctx} effort={effort} />
                  </Section>
                )}
                <Section title="Actual delivered">
                  {delivered ? (
                    <Clamped
                      source={delivered}
                      from={read.actualDelivered?.content ? undefined : materialPath}
                    />
                  ) : (
                    <p className="aed-cap">
                      Actual Delivered is empty
                      {open ? "; closing fills it in" : ", so closure cannot be checked against it"}
                      .
                    </p>
                  )}
                </Section>
                {ctx && effort && (
                  <div className="aed-two">
                    <Section title="Gates">
                      <GateTrack gates={gateTrack(effort, ctx)} full />
                    </Section>
                    <Section title="Pull requests and landing">
                      <Landing ctx={ctx} effort={effort} />
                    </Section>
                  </div>
                )}
                {ctx && effort && (
                  <div id="aed-frozen">
                    <Section title="Stories it froze" count={effort.frozenStories?.length ?? 0}>
                      <FrozenStories ctx={ctx} effort={effort} />
                    </Section>
                  </div>
                )}
                {decisions.length > 0 && (
                  <Section title="Decisions" count={decisions.length}>
                    <DecisionItems items={decisions} focus={focusDecision} />
                  </Section>
                )}
                {ledger.rounds.length > 0 &&
                  (ledger.scored ? (
                    <Section title="Review rounds" count={ledger.rounds.length}>
                      <RoundLine rounds={ledger.rounds} />
                    </Section>
                  ) : (
                    <Fold
                      title="Review ledger"
                      note={plural(ledger.rounds.length, "round")}
                      body={read.reviewLedger?.content}
                    />
                  ))}
                {(read.governingSpecs?.length ?? 0) > 0 && (
                  <p className="aed-row-meta">
                    Governed by{" "}
                    {read.governingSpecs!.map((s) => (
                      <RecordLink key={s.id} path={s.ref?.notePath ?? ""} className="aed-pl">
                        {s.id}
                      </RecordLink>
                    ))}
                    {read.followsUp && (
                      <span>
                        follows up{" "}
                        <RecordLink path={read.followsUp.ref?.notePath ?? ""} className="aed-pl">
                          {read.followsUp.id}
                        </RecordLink>
                      </span>
                    )}
                  </p>
                )}
                <Fold title="Scope" body={read.scope?.content} />
                <Fold title="Plan" body={read.plan?.content} />
                <Fold
                  title="Plan approval"
                  body={read.planApproval?.content}
                  note={
                    read.planApprovedBy
                      ? `by ${read.planApprovedBy}`
                      : effort?.planApprovalSection
                        ? "stated in the section, no approver field"
                        : "no approver recorded"
                  }
                />
                <Fold
                  title="Original intended delivery"
                  body={read.originalIntendedDelivery?.content}
                />
                <Fold
                  title="Deviations"
                  body={read.deviations?.content ?? material?.deviations?.content}
                  from={read.deviations?.content ? undefined : materialPath}
                />
                <Fold title="Frozen spec set" body={read.specSetFrozen?.content} />
                <Fold title="Frozen stories" body={read.storiesInScopeFrozen?.content} />
                <Fold
                  id="aed-closure"
                  title="Closure checklist"
                  body={read.closureChecklist?.content ?? material?.closureChecklist?.content}
                  from={read.closureChecklist?.content ? undefined : materialPath}
                  note={
                    effort?.closure
                      ? `${effort.closure.checked} checked, ${effort.closure.unchecked} open`
                      : undefined
                  }
                />
                <Fold title="Compounding follow-ups" body={read.compoundingFollowUps?.content} />
                <Fold title="Status" body={read.statusSection?.content} />
                {workspace && (
                  <Section title="Workspace material">
                    <ul className="aed-rows">
                      {[
                        read.implementationPlan,
                        read.workLog,
                        read.frozenScope,
                        ...(read.materials ?? []),
                      ]
                        .filter(
                          (m, i, all): m is Material =>
                            !!m && all.findIndex((n) => n?.ref.notePath === m.ref.notePath) === i,
                        )
                        .map((m) => (
                          <li key={m.ref.notePath} className="aed-row-head">
                            <RecordLink path={m.ref.notePath}>
                              {m.title ?? m.ref.notePath}
                            </RecordLink>
                            <span className="aed-id">{m.ref.notePath}</span>
                          </li>
                        ))}
                    </ul>
                  </Section>
                )}
                <ExecutionLog
                  refValue={refValue}
                  workspace={workspace}
                  from={workspace ? read.workLog?.ref.notePath : undefined}
                />
              </div>
            )
          }
        </RecordPage>
      </LinkSource.Provider>
    </main>
  );
}
