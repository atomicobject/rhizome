// The latest mining run: a sentence for the page's answer, a row, and a leaf
// with what it read, rejected, and spent, and what still waits to be checked.
import { type ReactNode } from "react";
import { Ask, Flag, Leaf, LeafItem, Mark, Row, Section, type LeafFact } from "@rhizome/kit";
import { Pickaxe } from "lucide-react";
import { plural, shortDay, when } from "./parts.tsx";

type Verification = {
  examined: number;
  proposed: number;
  rejected: Record<string, number>;
  pending: number;
  deferred: { count: number; reasons: Record<string, number> };
  contractProblems: number;
  next: { command: string; reason: string } | null;
};

export type MiningData = {
  store: { root: string; path: string; mode: "repository" | "isolated" | "task-test" };
  verification: Verification;
  lastRun: {
    run: string;
    status: string;
    /** Mining now. An unfinished run that is not running was interrupted. */
    running: boolean;
    startedAt: string | null;
    finishedAt: string | null;
    spend: { usd: number } | null;
    stoppedReason: string | null;
    stoppedMessage: string | null;
    report: {
      episodes?: { read: number; kept: number };
      candidates?: { extracted: number };
      verified?: { proposed: number; rejected: Record<string, number>; contractProblems: number };
      held?: { tierC: number; tierBOverBudget: number };
      verification?: Verification;
    } | null;
  } | null;
};

export const MINING = "mining";

const WHY: Record<string, string> = {
  count_limit: "Past the limit for one run",
  budget: "Past the spend limit",
  contract: "The answer could not be used, so it needs another try",
  credential: "A credential is missing",
  binding: "The model is unavailable",
  false_now: "No longer true",
  one_off: "Happened once",
};
const why = (reason: string) =>
  WHY[reason] ?? (reason.charAt(0).toUpperCase() + reason.slice(1)).replaceAll("_", " ");

const STOPPED: Record<string, string> = {
  budget: "stopped at its spend limit",
  credential: "stopped because a credential is missing",
  binding: "stopped because its model is unavailable",
};

const total = (counts: Record<string, number>) =>
  Object.values(counts).reduce((sum, n) => sum + n, 0);

function figures(data: MiningData) {
  const report = data.lastRun?.report;
  // A run from before evidence verification has only `verified`.
  const checked = report?.verification ?? report?.verified;
  const rejected = checked?.rejected ?? {};
  return {
    found: report?.candidates?.extracted,
    examined: report?.verification?.examined ?? (checked && checked.proposed + total(rejected)),
    proposed: checked?.proposed,
    rejected,
    invalid: checked?.contractProblems ?? 0,
  };
}

/** A run in the way of the review, or one that did not finish. */
export function miningState(data: MiningData): "none" | "running" | "failed" | "done" {
  const run = data.lastRun;
  if (!run) return "none";
  if (run.running) return "running";
  return run.status === "stopped" || run.status === "open" ? "failed" : "done";
}

/** The run in words, to follow "Mining". */
function outcome(data: MiningData) {
  const run = data.lastRun!;
  if (run.running)
    return `started ${run.startedAt ? when(run.startedAt) : "earlier"} and is still running`;
  if (run.status === "stopped")
    return STOPPED[run.stoppedReason ?? ""] ?? "stopped before it finished";
  if (run.status === "open") return "was interrupted before it finished";
  if (run.status === "abandoned") return "was discarded before it finished";
  return run.finishedAt ? `last ran ${when(run.finishedAt)}` : "has finished";
}

/** What a finished run found: "It checked 14 candidates and proposed 6". */
function result(data: MiningData) {
  const { examined, proposed } = figures(data);
  return examined === undefined
    ? ""
    : `checked ${plural(examined, "candidate")} and proposed ${proposed || "none"}`;
}

/** The answer's qualifying fact, with a way to the run. */
export function MiningFact({ data, onOpen }: { data: MiningData; onOpen: () => void }) {
  const state = miningState(data);
  const waiting = data.verification.pending;
  const { proposed } = figures(data);
  return (
    <>
      <button type="button" className="rz-text-button" onClick={onOpen}>
        Mining
      </button>{" "}
      {outcome(data)}
      {state === "running" && ", so approving and rejecting wait until it finishes"}
      {state === "done" && !proposed && result(data) && `, ${result(data)}`}
      {waiting > 0 &&
        state !== "running" &&
        `, and ${plural(waiting, "candidate")} still ${waiting === 1 ? "waits" : "wait"} to be checked`}
      .
    </>
  );
}

export function MiningRow({ data }: { data: MiningData }) {
  const state = miningState(data);
  const found = result(data);
  return (
    <Row
      id={MINING}
      mark={
        <Mark
          kind="project"
          fill={state === "running" ? "half" : state === "failed" ? "dashed" : "ring"}
          label="Mining run"
        />
      }
      title={outcome(data).replace(/^(last )?./, (start) => start.at(-1)!.toUpperCase())}
      detail={
        state === "failed" ? (
          <Flag tone="risk" label="the run did not finish">
            {data.lastRun!.stoppedMessage ?? "Continue it to pick up where it left off."}
          </Flag>
        ) : (
          state === "done" && found.replace(/^c/, "C")
        )
      }
    />
  );
}

export function MiningLeaf({ data }: { data: MiningData }) {
  const run = data.lastRun!;
  const state = miningState(data);
  const queue = data.verification;
  const { found, rejected, invalid } = figures(data);
  const read = run.report?.episodes?.read;
  const held = run.report?.verification
    ? 0
    : (run.report?.held?.tierC ?? 0) + (run.report?.held?.tierBOverBudget ?? 0);
  const facts: LeafFact[] = [
    {
      label: "Stopped",
      value: state === "failed" && (
        <Flag tone="risk" label="the run did not finish">
          {run.stoppedMessage ?? "It was interrupted. Continue it to pick up where it left off."}
        </Flag>
      ),
    },
    {
      label: "Read",
      value:
        read &&
        `${plural(read, "passage")}${found === undefined ? "" : `, with ${plural(found, "candidate")}`}`,
    },
    {
      label: "Rejected",
      count: total(rejected),
      value: total(rejected) > 0 && <Reasons counts={rejected} />,
    },
    {
      label: "Not checked",
      value: invalid > 0 && `${plural(invalid, "answer")} could not be used`,
    },
    {
      label: "Never checked",
      value: held > 0 && `${plural(held, "candidate")}, by the rules this older run had`,
    },
    { label: "Spent", value: run.spend && `$${run.spend.usd.toFixed(2)}` },
  ];
  const more = queue.next !== null || state === "failed";
  return (
    <Leaf
      kind={
        <>
          Mining run <code>{run.run}</code>
        </>
      }
      aside={run.finishedAt && shortDay(run.finishedAt)}
      title={`Mining ${outcome(data)}`}
      sentence
      lead={state === "done" && result(data) && `It ${result(data)}.`}
      facts={facts}
      actions={
        <Ask
          end={false}
          icon={<Pickaxe />}
          label={more ? "Continue mining" : "Mine again"}
          shortcut="M"
          disabled={state === "running"}
          text={
            more && queue.next
              ? `Use the compounding skill to continue mining. ${queue.next.reason} The command is \`${queue.next.command}\`. Show me the estimated cost and ask for a spend limit first.`
              : START_MINING
          }
        />
      }
    >
      {queue.pending > 0 && (
        <Section title="Still to be checked" count={queue.pending}>
          <Reasons counts={queue.deferred.reasons} />
          {queue.next && (
            <>
              <p>{queue.next.reason}</p>
              <pre className="mt-1.5 overflow-auto whitespace-pre-wrap rounded-md bg-sunk px-3 py-2 font-mono text-xs leading-5">
                {queue.next.command}
              </pre>
            </>
          )}
        </Section>
      )}
      <Section
        title="Where it is kept"
        caption="This page reads this store only. A replay in another store does not show here."
      >
        <ul>
          <LeafItem detail={<code>{data.store.root}</code>}>Checkout</LeafItem>
          <LeafItem detail={<code>{data.store.path}</code>}>
            {data.store.mode === "repository"
              ? "Store, shared by every worktree"
              : data.store.mode === "task-test"
                ? "Store of one task test"
                : "Separate store"}
          </LeafItem>
        </ul>
      </Section>
    </Leaf>
  );
}

export const START_MINING =
  "Use the compounding skill to mine this repository's agent sessions. Show me the estimated cost and ask for a spend limit first.";

function Reasons({ counts }: { counts: Record<string, number> }): ReactNode {
  return (
    <ul>
      {Object.entries(counts).map(([reason, n]) => (
        <LeafItem key={reason} note={n}>
          {why(reason)}
        </LeafItem>
      ))}
    </ul>
  );
}
