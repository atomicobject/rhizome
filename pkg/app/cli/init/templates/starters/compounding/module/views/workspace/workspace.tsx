// The compounding workspace (SPEC-0124 US9): the proposals that wait for a
// decision, then the approved work that is still open, what came back, what to
// verify again, and the latest mining run, with the open one in the leaf.
import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  Answer,
  Band,
  Empty,
  Flag,
  Ledger,
  Mark,
  RelativeTime,
  Row,
  RowAction,
  SendToChatButton,
  citeTarget,
  openView,
  sectionStatus,
  useActionQuery,
  useGraphQL,
  useLedgerSelection,
  useViewHeader,
  useViewParams,
  useViewRows,
  type MarkFill,
} from "@rhizome/kit";
import { CirclePause, CirclePlay } from "lucide-react";
import {
  ItemLeaf,
  Prose,
  RESPONSE_USE,
  opens,
  personOf,
  plural,
  responseLabel,
  sentences,
  shortDay,
  useRequest,
  type Recommendation,
} from "./parts.tsx";
import {
  MINING,
  MiningFact,
  MiningLeaf,
  MiningRow,
  START_MINING,
  miningState,
  type MiningData,
} from "./mining.tsx";
import { StaleLeaf, StaleRow, staleId, type Stale } from "./stale.tsx";

type Friction = {
  ref: string;
  response: string | null;
  statement: string;
  toolCalls?: number;
  lastSeen?: string | null;
  status?: "resolved" | "recurring";
  completedOn?: string | null;
  checkedThrough?: string | null;
  episodes?: { date: string | null }[];
};
type Health = MiningData & { open: Friction[]; completed: Friction[] };

const COLUMNS = [
  { label: "Recommendation" },
  { label: "Response", width: "118px" },
  { label: "Tool calls", width: "68px", align: "end", narrow: "hide" },
  { label: "Last seen", width: "68px", align: "end" },
] as const;

const USER = `query CompoundingCurrentUser { ontology { currentUser { found path } } }`;
type UserRead = { ontology?: { currentUser?: { found: boolean; path?: string | null } } };

const toggled = (set: Set<string>, id: string) => {
  const next = new Set(set);
  if (!next.delete(id)) next.add(id);
  return next;
};

/** The finding a completed or hidden row names, as the leaf reads it. */
const asFinding = (row: Friction): Recommendation => ({
  ref: row.ref,
  kind: "finding",
  response: row.response,
  summary: row.statement,
  path: row.ref.slice("finding:".length),
});

export default function Workspace() {
  const list = useActionQuery<{ items: Recommendation[] }>("compounding/recommendations");
  const report = useActionQuery<Health>("compounding/health");
  const check = useActionQuery<Stale[]>("compounding/shards-check");
  const user = useGraphQL<UserRead>(USER, undefined, { partial: true }).data?.ontology?.currentUser;
  const linked = useViewParams().item;
  // The record a link names, whose band starts open.
  const [arrived] = useState(typeof linked === "string" ? linked : "");
  const [bands, setBands] = useState<Record<string, boolean>>({});
  const [held, setHeld] = useState<Set<string>>(new Set());
  const [asked, setAsked] = useState<Set<string>>(new Set());
  // The draft of each proposal as it was first listed, or as the person last
  // opened it. A later redraft never replaces it by itself, so approving is refused.
  const [pinned, setPinned] = useState<Record<string, string>>({});
  const request = useRequest();
  const approved = useApproved();
  const { shown } = useViewHeader(null);

  const health = report.data;
  const items = list.data?.items ?? [];
  useEffect(() => {
    const listed = list.data?.items.flatMap((x) => (x.revision ? [[x.ref, x.revision]] : []));
    if (listed?.length) setPinned((all) => ({ ...Object.fromEntries(listed), ...all }));
  }, [list.data]);
  // The report's order is the most repeated first.
  const friction = new Map(health?.open.map((row, k) => [row.ref, { ...row, rank: k }]));
  const rank = (x: Recommendation) => friction.get(x.ref)?.rank ?? Infinity;
  const ranked = [...items].sort((a, b) => rank(a) - rank(b) || 0);
  const proposals = ranked.filter((x) => x.kind === "proposal");
  const findings = ranked.filter((x) => x.kind === "finding");
  const known = new Set(items.map((x) => x.ref));
  const hidden = (health?.open ?? []).filter(
    (row) => row.ref.startsWith("finding:") && !known.has(row.ref),
  );
  const recurring = (health?.completed ?? []).filter((row) => row.status === "recurring");
  const done = (health?.completed ?? []).filter((row) => row.status !== "recurring");
  const stale = check.data ?? [];
  const mining = health && miningState(health);
  const locked = mining === "running";

  const revisionOf = (x: Recommendation) => pinned[x.ref] ?? x.revision;
  const batch = items.filter((x) => !held.has(x.ref) && !asked.has(x.ref));
  const batching = items.length > 1;
  const toApprove = batch.filter((x) => x.kind === "proposal").length;
  const toStart = batch.length - toApprove;

  // What one request for everything asks: "Approve 6, start 3".
  const all = [toApprove && `approve ${toApprove}`, toStart && `start ${toStart}`]
    .filter(Boolean)
    .join(", ")
    .replace(/^./, (letter) => letter.toUpperCase());

  // All three, so the first record is not a later band's while the others load.
  const ready = !list.isPending && !report.isPending && !check.isPending;

  const ItemRow = (x: Recommendation) => {
    const cost = friction.get(x.ref);
    const owner = personOf(x.assignee);
    const sent = asked.has(x.ref);
    const kept = held.has(x.ref);
    const finding = x.kind === "finding";
    const yours = !finding || (user?.found && owner?.path === user.path);
    const fill: MarkFill = sent ? "half" : kept ? "dashed" : yours ? "solid" : "ring";
    const label = `${finding ? "Finding" : "Proposal"}${
      sent
        ? ", with your agent"
        : kept
          ? ", held"
          : finding
            ? `, open${yours ? " and yours" : ""}`
            : ", to decide"
    }`;
    const redrafted = x.revision !== revisionOf(x);
    return (
      <Row
        key={x.ref}
        id={x.ref}
        {...(x.path
          ? citeTarget({
              label: sentences(x.summary)[0],
              inspection: { primary: { notePath: x.path, kind: "note" } },
            })
          : undefined)}
        {...opens(x.ref)}
        wrap
        mark={<Mark kind={finding ? "commitment" : "decision"} fill={fill} label={label} />}
        title={<Prose>{sentences(x.summary)[0]}</Prose>}
        actions={
          batching && (
            <RowAction
              icon={kept ? <CirclePlay /> : <CirclePause />}
              label={kept ? "Include it in the request for everything" : "Hold it back"}
              onClick={() => setHeld((set) => toggled(set, x.ref))}
            />
          )
        }
      >
        <>
          {responseLabel(x.response)}
          {redrafted ? (
            <>
              <br />
              <Flag tone="warning" label="open it to read the new draft">
                Redrafted
              </Flag>
            </>
          ) : (
            owner && (
              <>
                <br />
                {owner.name}
              </>
            )
          )}
        </>
        {cost?.toolCalls ? cost.toolCalls.toLocaleString("en") : null}
        {cost?.lastSeen ? <RelativeTime value={cost.lastSeen} /> : null}
      </Row>
    );
  };

  const FindingRow = (row: Friction) => {
    const again = row.status === "recurring";
    const seen = row.episodes?.length ?? 0;
    return (
      <Row
        key={row.ref}
        id={row.ref}
        {...opens(row.ref)}
        mark={
          <Mark
            kind="commitment"
            fill={row.status ? "done" : "dashed"}
            label={again ? "Done, but it came back" : row.status ? "Done" : "Hidden"}
          />
        }
        title={<Prose>{sentences(row.statement)[0]}</Prose>}
        detail={
          again ? (
            <Flag tone="risk" label="the finding was marked done">
              Seen {plural(seen, "more time")} since it was done
              {row.completedOn && ` on ${shortDay(row.completedOn)}`}
            </Flag>
          ) : (
            row.completedOn &&
            `Done ${shortDay(row.completedOn)}${
              row.checkedThrough && row.checkedThrough >= row.completedOn
                ? `, and not seen again by ${shortDay(row.checkedThrough)}`
                : ""
            }`
          )
        }
      >
        {responseLabel(row.response)}
      </Row>
    );
  };

  const sections: {
    key: string;
    title: string;
    note?: ReactNode;
    /** Starts closed: finished or set aside. */
    quiet?: boolean;
    ids: string[];
    rows: () => ReactNode;
  }[] = [
    {
      key: "decide",
      title: "To decide",
      note: proposals.length > 1 && "most repeated first",
      ids: proposals.map((x) => x.ref),
      rows: () => proposals.map(ItemRow),
    },
    {
      key: "open",
      title: "Approved, not done",
      ids: findings.map((x) => x.ref),
      rows: () => findings.map(ItemRow),
    },
    {
      key: "again",
      title: "Came back",
      ids: recurring.map((row) => row.ref),
      rows: () => recurring.map(FindingRow),
    },
    {
      key: "verify",
      title: "To verify again",
      ids: stale.map(staleId),
      rows: () => stale.map((x) => <StaleRow key={x.path} stale={x} />),
    },
    {
      key: "done",
      title: "Done",
      quiet: true,
      ids: done.map((row) => row.ref),
      rows: () => done.map(FindingRow),
    },
    {
      key: "hidden",
      title: "Hidden by you",
      quiet: true,
      ids: hidden.map((row) => row.ref),
      rows: () => hidden.map(FindingRow),
    },
  ];
  const isOpen = ({ key, quiet, ids }: (typeof sections)[number]) =>
    bands[key] ?? (!quiet || ids.includes(arrived));
  const listed = sections.filter(({ ids }) => ids.length > 0);
  const ids = listed.flatMap((section) => (isOpen(section) ? section.ids : []));
  if (health?.lastRun) ids.push(MINING);

  const selection = useLedgerSelection({ ids: ready ? ids : [], param: "item" });
  const selected = selection.selected;
  const row = items.find((x) => x.ref === selected);
  const past = [...recurring, ...done, ...hidden].find((x) => x.ref === selected);
  const staleOne = stale.find((x) => staleId(x) === selected);
  const onRead = useCallback(
    (revision: string) => selected && setPinned((all) => ({ ...all, [selected]: revision })),
    [selected],
  );

  const leaf =
    selected === MINING && health ? (
      <MiningLeaf data={health} />
    ) : staleOne ? (
      <StaleLeaf stale={staleOne} />
    ) : (
      selected && (
        <ItemLeaf
          key={selected}
          itemRef={selected}
          row={row ?? (past && asFinding(past))}
          revision={row && revisionOf(row)}
          onRead={onRead}
          locked={locked}
          asked={asked.has(selected)}
          onAsked={() => setAsked((set) => new Set(set).add(selected))}
          held={held.has(selected)}
          batch={all}
          onHold={batching ? () => setHeld((set) => toggled(set, selected)) : undefined}
        />
      )
    );

  const nothing =
    !report.error &&
    !check.error &&
    proposals.length + findings.length + recurring.length + stale.length === 0;
  const never = ready && mining === "none" && ids.length === 0;

  return (
    <main>
      {!shown && <h1 className="sr-only">Compounding</h1>}
      <Ledger
        label="Recommendations"
        what="recommendations"
        columns={COLUMNS}
        // No column head over an empty page.
        cards={never}
        status={
          list.error ? sectionStatus(list) : ready ? { status: "ready" } : { status: "loading" }
        }
        partial={
          list.error
            ? undefined
            : report.error
              ? `The friction report and the mining run could not be read: ${report.error.message}`
              : check.error
                ? `What to verify again could not be read: ${check.error.message}`
                : undefined
        }
        onRetry={() => {
          void report.refetch();
          void check.refetch();
        }}
        selection={selection}
        leaf={ready && !list.error && leaf}
        foot={approved}
        answer={
          ready &&
          !list.error &&
          !never && (
            <Answer
              verdict={
                proposals.length
                  ? `${plural(proposals.length, "proposal")} ${proposals.length === 1 ? "waits" : "wait"} for your decision.`
                  : findings.length
                    ? `No proposal waits for you, and ${plural(findings.length, "approved finding")} ${findings.length === 1 ? "is" : "are"} still open.`
                    : nothing
                      ? "Nothing waits for you."
                      : "No proposal waits for you."
              }
              mark={
                nothing && mining !== "failed" ? (
                  <Mark fill="done" color="var(--success)" label="All clear" />
                ) : undefined
              }
              action={
                batching &&
                (batch.length > 1 || asked.size > 0) && (
                  <SendToChatButton
                    size="sm"
                    disabled={!batch.length || locked}
                    label={all || "All sent"}
                    text={() =>
                      request(batch.map((x) => ({ ref: x.ref, revision: revisionOf(x) })))
                    }
                    onSent={() => setAsked((set) => new Set([...set, ...batch.map((x) => x.ref)]))}
                  />
                )
              }
            >
              {health?.lastRun ? (
                <MiningFact data={health} onOpen={() => selection.select(MINING)} />
              ) : (
                health && "No agent sessions have been mined in this repository yet."
              )}
            </Answer>
          )
        }
      >
        {listed.map((section) => [
          <Band
            key={section.key}
            title={section.title}
            count={section.ids.length}
            note={section.note}
            open={isOpen(section)}
            onToggle={() => setBands((all) => ({ ...all, [section.key]: !isOpen(section) }))}
          />,
          isOpen(section) && section.rows(),
        ])}
        {health?.lastRun && [
          <Band key="mining" title="Latest mining run" />,
          <MiningRow key="run" data={health} />,
        ]}
        {never && (
          <Empty title="No agent sessions have been mined yet">
            <p>
              Mining reads this repository's past agent sessions and proposes one response to each
              lesson it can confirm. You decide on them here.
            </p>
            <Responses />
            <p>
              <SendToChatButton size="sm" mode="draft" label="Start mining" text={START_MINING} />
            </p>
          </Empty>
        )}
      </Ledger>
    </main>
  );
}

/** The five responses, for a reader who has not seen a proposal yet. */
function Responses() {
  return (
    <dl className="my-3 grid grid-cols-[84px_minmax(0,1fr)] gap-x-3 gap-y-1.5 border-0 border-y border-solid border-[var(--rule-faint)] py-3">
      {Object.entries(RESPONSE_USE).map(([response, use]) => [
        <dt key={response} className="font-medium text-foreground">
          {responseLabel(response)}
        </dt>,
        <dd key={`${response}:use`} className="m-0">
          {use}
        </dd>,
      ])}
    </dl>
  );
}

/** What approving has built up, and where to read it. */
function useApproved() {
  const total = (query: ReturnType<typeof useViewRows>) => query.data?.pageInfo?.total ?? 0;
  const shards = total(useViewRows("context-shards", { page: { first: 1 } }));
  const findings = total(useViewRows("agent-findings", { page: { first: 1 } }));
  const link = (view: string, text: string) => (
    <button type="button" className="rz-text-button" onClick={() => openView(view)}>
      {text}
    </button>
  );
  if (!shards && !findings) return undefined;
  return (
    <span>
      Approved so far: {link("context-shards", plural(shards, "context shard"))} and{" "}
      {link("agent-findings", plural(findings, "agent finding"))}
    </span>
  );
}
