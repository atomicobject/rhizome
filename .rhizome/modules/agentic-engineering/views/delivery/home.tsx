// Delivery Home (SPEC-0143 US1): what only a person can do. Decisions an effort left open come first,
// then efforts and stories that landed and still wait to be closed, then the walks through the app.
// Everyone's checks show by default; whose they are is a filter and a mark, never the only view.
import { useEffect, useState, type ReactNode } from "react";
import {
  Ask,
  Band,
  Empty,
  Flag,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Row,
  Section,
  SendToChatButton,
  sectionStatus,
  useActionQuery,
  useMarkReady,
  usePageNavigation,
} from "@rhizome/kit";
import { ArrowUpRight, Info, ListChecks } from "lucide-react";
import { driftGrid, humanOnly, isDecision, owedChecks, statusOnDefault } from "./lib/model.mjs";
import { cap, listed } from "./lib/answers.mjs";
import { request, startSpecifying } from "./lib/requests.mjs";
import { useCurrentUser, useDelivery, type Context, type LiveRead, type User } from "./data.tsx";
import { effortState } from "./inflight.tsx";
import { CheckLeaf, EffortLeaf, assignedTo, owedBy, type OwedRow } from "./leaves.tsx";
import { checkTitle } from "./owed.tsx";
import { bySpec } from "./stories.tsx";
import {
  BandLink,
  CheckMark,
  EffortMark,
  InlineText,
  Page,
  RecordLink,
  SpecMark,
  VIEW,
  ViewLink,
  commonFolder,
  day,
  plural,
  useHeaderLine,
  useOpenEffort,
  useOpenView,
  useOpenRow,
  noticeOf,
  READ,
  RECORD,
} from "./parts.tsx";

type Owner = { key: string; label: string; rows: OwedRow[] };

/**
 * The owner filter's choices: everyone, the reader's own when a current user is set, each other
 * named owner, and checks with no owner when there are any.
 */
function owners(rows: OwedRow[], user: User | null): Owner[] {
  const named = new Map<string, OwedRow[]>();
  for (const r of rows) {
    const name = r.item.assignee?.name;
    if (!name || assignedTo(r, user)) continue;
    named.set(name, [...(named.get(name) ?? []), r]);
  }
  const mine = rows.filter((r) => assignedTo(r, user));
  const nobody = rows.filter((r) => !r.item.assignee);
  return [
    { key: "all", label: "Everyone's", rows },
    ...(user ? [{ key: "mine", label: "Yours", rows: mine }] : []),
    ...[...named]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, list]) => ({ key: `person:${name}`, label: `${name}'s`, rows: list })),
    ...(nobody.length ? [{ key: "none", label: "No one's yet", rows: nobody }] : []),
  ];
}

/** Efforts that landed and are not closed, oldest first. A planned one has nothing to close yet. */
const stillActive = (ctx: Context) =>
  ctx.efforts
    .filter(
      (e) =>
        e.onDefault && !["complete", "archived", "planned"].includes(statusOnDefault(e, ctx) ?? ""),
    )
    .sort((a, b) => String(a.createdAt ?? "").localeCompare(String(b.createdAt ?? "")));

const STORIES = "stories-to-settle";

/** Stories completed efforts included that are still draft or ready; each way on opens that exact set. */
function StoriesLeaf({ ctx, title, cells }: { ctx: Context; title: string; cells: Cell[] }) {
  const view = useOpenView();
  const specs = bySpec(
    ctx,
    cells.flatMap((c) => c.ids),
  ).sort(([, a], [, b]) => b.length - a.length);
  return (
    <Leaf
      kind={
        <>
          <StoriesIcon /> Stories to settle
        </>
      }
      title={title}
      sentence
      lead="An effort that landed included each of these, but its spec still calls it ready or a draft. Check the criteria against what the effort wrote, then settle it or leave it."
      facts={cells.map((c) => ({
        label: `Written ${c.status}`,
        value: (
          <ViewLink view={VIEW.upkeep} params={{ tab: "settle", cell: c.cell }}>
            Review {c.ids.length} {c.status === "draft" && c.ids.length > 1 ? "drafts" : c.status}
          </ViewLink>
        ),
      }))}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut="Enter"
            {...view(VIEW.upkeep, { tab: "settle" })}
          >
            Review all
          </LeafAction>
          <LeafAction shortcut="D" {...view(VIEW.upkeep, { tab: "drift" })}>
            Open Drift
          </LeafAction>
          <Ask
            text={request({
              route: "settle",
              ask: "Go through the stories completed efforts included that are still draft or ready. For each spec, tell me which the evidence supports settling and which it does not.",
              records: [],
            })}
          />
        </>
      }
    >
      <Section title="Where they are" count={specs.length}>
        <ul>
          {specs.map(([id, ids]) => {
            const spec = ctx.specsById.get(id);
            return (
              <LeafItem key={id} mark={spec && <SpecMark spec={spec} />} note={ids.length}>
                <ViewLink view={VIEW.upkeep} params={{ tab: "settle", spec: id }}>
                  {spec?.title ?? id}
                </ViewLink>
              </LeafItem>
            );
          })}
        </ul>
      </Section>
    </Leaf>
  );
}
const StoriesIcon = () => (
  <span className="aed-icon" aria-hidden="true">
    <ListChecks size={15} strokeWidth={1.75} />
  </span>
);
type Cell = { status: string; cell: string; ids: string[] };

type LeftOut = ReturnType<typeof useDelivery>["leftOut"];

/** The sources behind this page, and why any was not read. */
function sources(ctx: Context, live: LiveRead, history: string | null, leftOut: LeftOut) {
  const p = ctx.portfolio;
  const reading = live.pending || live.last;
  const rows: { label: string; read: string; missing?: string }[] = [
    {
      label: "The index",
      read: `${plural(p.specs.length, "spec")}, ${plural(p.stories.length, "story", "stories")}, ${plural(ctx.efforts.length, "effort")} and ${plural(p.decisions.length, "decision")}`,
    },
    {
      label: "Owed checks",
      read: "Read",
      missing: ctx.reads.owed ? undefined : (ctx.reads.owedReason ?? "not read"),
    },
    { label: "Branches", read: reading ? "Reading…" : "Read", missing: live.git ?? undefined },
    {
      label: "Pull requests",
      read: reading ? "Reading…" : "Read",
      missing: live.git ?? live.gh ?? undefined,
    },
    {
      label: "Landing dates",
      read: ctx.reads.git ? "Read from Git" : "Reading…",
      missing: history ?? undefined,
    },
  ];
  return [
    ...rows.map((r) => (r.missing ? { ...r, missing: `Not read: ${r.missing}` } : r)),
    ...leftOut.map((l) => ({ label: "Left out", read: "", missing: `${l.what}. ${l.why}` })),
  ];
}

function ReadLeaf({ rows }: { rows: ReturnType<typeof sources> }) {
  return (
    <Leaf
      kind={
        <>
          <ReadIcon /> This page
        </>
      }
      title="What this page read"
      sentence
      lead="Home places every record by the evidence for it, and says when a source was not read. Nothing here writes to a note: every change is previewed, or drafted for an agent."
      facts={rows.map((r) => ({
        label: r.label,
        value: r.missing ? <InlineText text={r.missing} /> : r.read,
      }))}
    />
  );
}
const ReadIcon = () => (
  <span className="aed-icon" aria-hidden="true">
    <Info size={15} strokeWidth={1.75} />
  </span>
);

function Desk({
  ctx,
  live,
  history,
  leftOut,
  partial,
}: {
  ctx: Context;
  live: LiveRead;
  history: string | null;
  leftOut: LeftOut;
  partial?: ReactNode;
}) {
  const user = useCurrentUser();
  const openTo = useOpenEffort();
  const view = useOpenView();
  const [ownerKey, setOwner] = useState("all");
  const owed = owedChecks(ctx);
  const human = owed.filter((r) => humanOnly(r.kind));
  const choices = owners(human, user);
  const owner = choices.find((o) => o.key === ownerKey) ?? choices[0];
  const decide = owner.rows.filter((r) => isDecision(r.kind));
  const walk = owner.rows.filter((r) => !isDecision(r.kind));
  const active = stillActive(ctx);
  const grid = driftGrid(ctx);
  const cells: Cell[] = grid.drift
    .map(([r, c]) => ({ status: r, cell: `${r}:${c}`, ids: grid.cells[r][c] }))
    .sort((a, b) => Number(b.status === "ready") - Number(a.status === "ready"));
  const settle = cells.flatMap((c) => c.ids);
  const settleTitle = `${plural(settle.length, "story", "stories")} in completed efforts ${settle.length === 1 ? "is" : "are"} not settled`;
  const reads = sources(ctx, live, history, leftOut);
  const missing = reads.filter((r) => r.missing).length;
  const selection = useOpenRow({
    ids: [
      ...decide.map((r) => r.item.ref),
      ...active.map((e) => e.path),
      ...(settle.length ? [STORIES] : []),
      ...walk.map((r) => r.item.ref),
      READ,
    ],
    param: RECORD,
  });
  const id = selection.selected ?? "";
  const check = human.find((r) => r.item.ref === id);
  const effort = active.find((e) => e.path === id);
  const late = owner.rows.filter((r) => r.overdue).length;
  // Where most rows are late a colour on each says nothing, so the count above says it once.
  const flagged = late * 2 <= owner.rows.length;
  const since = (r: OwedRow) =>
    r.since &&
    (r.overdue && flagged ? (
      <Flag tone={r.item.due ? "risk" : "warning"} label="overdue">
        {day(r.since)}
      </Flag>
    ) : (
      day(r.since)
    ));
  return (
    <Ledger
      label="What needs a person"
      what="checks"
      partial={partial}
      columns={[
        {
          label: (
            <span className="aed-pick">
              <span>
                <b>{plural(owner.rows.length, "check")}</b> only a person can close
                {late > 0 && (
                  <>
                    ,{" "}
                    <Flag tone="warning" label="past its due date, or open for more than two weeks">
                      {late} overdue
                    </Flag>
                  </>
                )}
              </span>
              {choices.length > 1 && (
                <select
                  aria-label="Whose checks"
                  value={owner.key}
                  onChange={(e) => setOwner(e.target.value)}
                >
                  {choices.map((o) => (
                    <option key={o.key} value={o.key}>
                      {o.label} ({o.rows.length})
                    </option>
                  ))}
                </select>
              )}
            </span>
          ),
        },
        { width: "minmax(0, 0.36fr)", narrow: "hide" },
        { label: "Landed", width: "64px", align: "end" },
      ]}
      selection={selection}
      leaf={
        check ? (
          <CheckLeaf ctx={ctx} row={check} user={user} />
        ) : effort ? (
          <EffortLeaf ctx={ctx} effort={effort} user={user} />
        ) : id === STORIES ? (
          <StoriesLeaf ctx={ctx} title={settleTitle} cells={cells} />
        ) : (
          <ReadLeaf rows={reads} />
        )
      }
    >
      {!owner.rows.length && (
        <Empty
          title={
            !ctx.reads.owed
              ? "Owed checks were not read"
              : human.length
                ? "None of these checks is yours"
                : "No check needs a person"
          }
        >
          {!ctx.reads.owed
            ? `None are listed: ${ctx.reads.owedReason}.`
            : human.length
              ? `Everyone together has ${human.length}.`
              : owed.length
                ? `None of the ${plural(owed.length, "owed check")} calls for a decision or a walk through the app.`
                : "A decision or a walk through the app that an effort leaves open shows here."}
        </Empty>
      )}
      {decide.length > 0 && <Band key="decide" title="Decide" count={decide.length} />}
      {decide.map((r) => (
        <Row
          key={r.item.ref}
          id={r.item.ref}
          wrap
          title={<InlineText text={checkTitle(r.text)} />}
          mark={<CheckMark kind={r.kind} yours={owedBy(r, user) === "You"} />}
          {...openTo({ effort: r.effort })}
        >
          {r.effort.name}
          {since(r) || null}
        </Row>
      ))}
      {active.length + settle.length > 0 && (
        <Band key="close" title="Close out" count={active.length + (settle.length ? 1 : 0)} />
      )}
      {active.map((e) => {
        const { entry, position } = effortState(ctx, e);
        const pr = entry?.ref.pr;
        return (
          <Row
            key={e.path}
            id={e.path}
            title={e.name}
            mark={<EffortMark position={position} />}
            {...openTo({ effort: e })}
          >
            {pr
              ? `In review, #${pr.number}`
              : entry
                ? `Changing on ${entry.ref.name}`
                : `Still marked ${statusOnDefault(e, ctx) || "open"}`}
            {day(entry?.ref.tipDate ?? e.createdAt) || null}
          </Row>
        );
      })}
      {settle.length > 0 && (
        <Row
          key={STORIES}
          id={STORIES}
          title={settleTitle}
          mark={<StoriesIcon />}
          detail={`${cap(listed(cells.map((c) => `${c.ids.length} ${c.status}`)))} in ${plural(bySpec(ctx, settle).length, "spec")}`}
          {...view(VIEW.upkeep, { tab: "settle" })}
        />
      )}
      {walk.length > 0 && <Band key="walk" title="Walk through the app" count={walk.length} />}
      {walk.map((r) => (
        <Row
          key={r.item.ref}
          id={r.item.ref}
          title={r.effort.name}
          detail={<InlineText text={r.text} />}
          mark={<CheckMark kind={r.kind} yours={owedBy(r, user) === "You"} />}
          {...openTo({ effort: r.effort })}
        >
          {null}
          {since(r) || null}
        </Row>
      ))}
      {owed.length > human.length && (
        <Band key="agents" title="An agent can close" count={owed.length - human.length}>
          {null}
          <BandLink view={VIEW.work} params={{ tab: "owed", who: "everyone" }}>
            Open in Work
          </BandLink>
        </Band>
      )}
      <Band key="page" title="This page" />
      <Row key={READ} id={READ} title="What this page read" mark={<ReadIcon />}>
        {live.pending || live.last
          ? "Reading branches…"
          : missing
            ? cap(`${missing} of ${reads.length} sources not read`)
            : "Every source"}
      </Row>
    </Ledger>
  );
}

type Status = { setupGaps?: { file: string; line: number | null; text: string }[] };

/** A first-day repository: how to start, and the policy placeholders still to fill in. */
function FirstDay({ partial }: { partial?: ReactNode }) {
  const status = useActionQuery<Status>(
    "agentic-engineering/status",
    {},
    { refetchInterval: false, retry: false },
  );
  const gaps = status.data?.setupGaps ?? [];
  return (
    <Ledger label="Getting started" partial={partial} columns={[{ label: "Getting started" }]}>
      <Empty title="No specs or efforts yet">
        <p>
          This page fills in as you write specs in docs/specs and open efforts in docs/efforts.
          Start with the outcome you want; an agent drafts the first spec with you.
        </p>
        <SendToChatButton text={startSpecifying()} label="Write the first spec" mode="draft" />
      </Empty>
      {gaps.length > 0 && (
        <Band
          title="Setup still to settle"
          count={gaps.length}
          note="placeholders in the team's engineering policy"
        />
      )}
      {gaps.map((g) => (
        <Row
          key={`${g.file}:${g.line}:${g.text}`}
          id={`${g.file}:${g.line}:${g.text}`}
          title={<RecordLink path={g.file}>{g.text}</RecordLink>}
          detail={`${g.file}${g.line ? `, line ${g.line}` : ""}`}
        />
      ))}
    </Ledger>
  );
}

export default function Home() {
  const { ctx, query, notices, leftOut, live, history, pending } = useDelivery({
    live: true,
    history: true,
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx && !live.read.pending) markReady();
  }, [ctx, live.read.pending, markReady]);
  const nav = usePageNavigation();
  const empty = ctx && !ctx.portfolio.specs.length && !ctx.efforts.length;
  const partial = noticeOf(...notices);
  const line = useHeaderLine({
    label: "Agentic Engineering",
    actions:
      ctx && !empty
        ? [
            {
              id: "find",
              label: "Find a spec or effort",
              icon: "search",
              // Where the specs and efforts live; the vault root when they share no folder.
              onSelect: () =>
                nav.openSearch({
                  folder:
                    commonFolder([...ctx.portfolio.specs, ...ctx.efforts].map((r) => r.path)) ||
                    "/",
                }),
            },
          ]
        : [],
  });
  return (
    <Page title="Agentic Engineering" line={line} pending={pending}>
      {!ctx ? (
        <Ledger
          label="What needs a person"
          what="the portfolio"
          columns={[{ label: "Check" }]}
          status={sectionStatus(query)}
          partial={partial}
        />
      ) : empty ? (
        <FirstDay partial={partial} />
      ) : (
        <Desk
          ctx={ctx}
          live={live.read}
          history={history.reason}
          leftOut={leftOut}
          partial={partial}
        />
      )}
    </Page>
  );
}
