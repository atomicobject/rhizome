import { Check } from "lucide-react";
import { createContext, useContext, useState, type ReactNode } from "react";

import { ApiError } from "../../api/publicClient";
import { isJsonObject, isStringArray } from "../../api/parse";
import type { ValidationRepairApplyResponse, ValidationRepairReview } from "../../api/types";
import { ViewHeader } from "../ConfiguredViewHeader";
import { DiffStat, FileDiff } from "../FileDiff";
import {
  Answer,
  Band,
  Leaf,
  LeafAction,
  Ledger,
  Mark,
  Row,
  Section,
  useLedgerSelection,
  type LedgerColumn,
} from "../ledger";
import { StatusIcon } from "../StatusMark";
import { splitPath } from "./FindingsLedger";

const FILE_KIND_LABELS = { write: "Edit", rename: "Move", delete: "Delete" } as const;

const COLUMNS: LedgerColumn[] = [
  { label: "File" },
  { label: "Change", width: "minmax(72px, .3fr)" },
  { label: "Lines", width: "92px", align: "end" },
];

type Choice = NonNullable<ValidationRepairReview["requiredConfirmations"]>[number];

type PreviewFile = ValidationRepairReview["preview"][number];

type Transaction = NonNullable<
  NonNullable<ValidationRepairApplyResponse["execution"]>["transactions"]
>[number];

const choiceId = (item: Choice) => `choice:${item.actionId}:${item.candidatePath ?? ""}`;

const fileId = (file: PreviewFile) => `file:${file.kind}:${file.path}`;

const count = (total: number, word: string) => `${total} ${word}${total === 1 ? "" : "s"}`;

type Props = {
  review: ValidationRepairReview;
  canApply: boolean;
  validationPending: boolean;
  requestedActionCount: number;
  applying: boolean;
  restoring?: boolean;
  onRetryRecovery?: () => void;
  error: Error | null;
  result: ValidationRepairApplyResponse | null;
  onApply: (confirmations: NonNullable<ValidationRepairReview["requiredConfirmations"]>) => void;
  onClose: () => void;
  onReviewDrafts?: () => void;
};

/** The confirmed choices. The list renders behind the page, and a tick must show at once. */
const Confirmed = createContext<ReadonlySet<string>>(new Set());

function ChoiceBox({ item, onToggle }: { item: Choice; onToggle: (item: Choice) => void }) {
  return (
    <input
      type="checkbox"
      aria-label={[question(item), item.candidatePath].filter(Boolean).join(" ")}
      checked={useContext(Confirmed).has(choiceId(item))}
      onChange={() => onToggle(item)}
    />
  );
}

/** Every file a set of repairs would change, with its diff, before any of them is saved. */
export function ValidationRepairReviewPanel({
  review,
  canApply,
  validationPending,
  requestedActionCount,
  applying,
  restoring = false,
  onRetryRecovery,
  error,
  result,
  onApply,
  onClose,
  onReviewDrafts,
}: Props) {
  const choices = restoring || onRetryRecovery ? [] : (review.requiredConfirmations ?? []);
  const [confirmed, setConfirmed] = useState<ReadonlySet<string>>(new Set());
  const open = choices.filter((item) => !confirmed.has(choiceId(item))).length;
  const addedActionCount = Math.max(0, review.actionIds.length - requestedActionCount);
  const overlap = overlappingPaths(error);
  const applied = review.state === "applied";
  const execution = result?.execution;
  const transactions = execution?.transactions ?? [];

  const selection = useLedgerSelection({
    ids: [...(applied ? [] : choices.map(choiceId)), ...review.preview.map(fileId)],
  });

  const toggle = (item: Choice) =>
    setConfirmed((current) => {
      const next = new Set(current);

      if (!next.delete(choiceId(item))) next.add(choiceId(item));

      return next;
    });

  const openChoice = choices.find((item) => choiceId(item) === selection.selected);
  const openFile = review.preview.find((file) => fileId(file) === selection.selected);

  function saveStatus() {
    if (applying || review.state !== "pending") return null;

    if (restoring) return "Checking the saved review…";

    if (onRetryRecovery) return "Retry loading the review before saving.";

    if (!canApply) {
      return validationPending
        ? "Waiting for validation to finish."
        : "Could not verify these fixes. Return to issues and refresh validation.";
    }

    return open > 0
      ? `Confirm ${count(open, "more choice")} to enable saving.`
      : "No files change until you save.";
  }

  return (
    <section className="problems-workspace" aria-label="Repair review">
      <ViewHeader
        title="Review fixes"
        about={
          <span>
            Repairs from Problems, as {count(review.transactionIds.length, "connected transaction")}
            . Each one saves all of its files or none.
          </span>
        }
      />
      <Confirmed value={confirmed}>
        <div className="problems-body">
          <Ledger
            label="Files to change"
            columns={COLUMNS}
            selection={selection}
            answer={
              <>
                <ReviewAnswer review={review} result={applied ? result : null} />
                {addedActionCount > 0 && (
                  <p className="problems-notice" role="note">
                    This repair is part of a connected transaction. The review includes{" "}
                    {addedActionCount} additional {addedActionCount === 1 ? "fix" : "fixes"} so the
                    files stay consistent.
                  </p>
                )}
                {Boolean(error) && (
                  <p className="problems-notice" data-tone="risk" role="alert">
                    {errorMessage(error)} Your review and issue selection remain available.{" "}
                    {onRetryRecovery && (
                      <button
                        type="button"
                        className="rz-text-button"
                        onClick={onRetryRecovery}
                        disabled={restoring}
                      >
                        Retry loading review
                      </button>
                    )}{" "}
                    {overlap.length > 0 && onReviewDrafts && (
                      <button type="button" className="rz-text-button" onClick={onReviewDrafts}>
                        Review overlapping drafts ({overlap.length})
                      </button>
                    )}
                  </p>
                )}
                {transactions
                  .filter((item) => item.status === "failed")
                  .map((item) => (
                    <p key={item.transactionId} className="problems-notice" data-tone="risk">
                      Not saved
                      {item.affectedPaths?.length ? `: ${item.affectedPaths.join(", ")}` : ""}.{" "}
                      {item.reason}
                    </p>
                  ))}
              </>
            }
            leaf={
              openChoice ? (
                <ChoiceLeaf
                  key={selection.selected}
                  choice={openChoice}
                  files={review.preview.filter((file) =>
                    openChoice.affectedPaths?.includes(file.path),
                  )}
                  confirmed={confirmed.has(choiceId(openChoice))}
                  onToggle={() => toggle(openChoice)}
                />
              ) : (
                openFile && (
                  <FileLeaf
                    key={selection.selected}
                    file={openFile}
                    transaction={transactionOf(openFile, transactions)}
                  />
                )
              )
            }
          >
            {!applied && choices.length > 0 && (
              <>
                <Band title="Choices to confirm" count={choices.length} />
                {choices.map((item) => (
                  <Row
                    key={choiceId(item)}
                    id={choiceId(item)}
                    mark={<ChoiceBox item={item} onToggle={toggle} />}
                    title={question(item)}
                    detail={item.candidatePath}
                  />
                ))}
                <Band title="Files to change" count={review.preview.length} />
              </>
            )}
            {review.preview.map((file) => {
              const { name, folder } = splitPath(file.path);
              const status = transactionOf(file, transactions)?.status;

              return (
                <Row
                  key={fileId(file)}
                  id={fileId(file)}
                  mark={status && <StatusIcon tone={status === "failed" ? "risk" : "success"} />}
                  title={name}
                  detail={folder}
                >
                  {FILE_KIND_LABELS[file.kind] ?? file.kind}
                  {file.diff && <DiffStat diff={file.diff} />}
                </Row>
              );
            })}
          </Ledger>
        </div>
      </Confirmed>
      <div className="ledger-bar" role="region" aria-label="Save fixes">
        <span role="status">{saveStatus()}</span>
        {execution?.replanCommand && (
          <button
            type="button"
            className="button"
            onClick={() => void navigator.clipboard.writeText(execution.replanCommand ?? "")}
          >
            Copy replan command
          </button>
        )}
        <button
          type="button"
          className={applied ? "button button--primary" : "button"}
          onClick={onClose}
          disabled={applying || restoring}
        >
          Return to issues
        </button>
        {!applied && (
          <button
            type="button"
            className="button button--primary"
            disabled={!canApply || open > 0}
            onClick={() => onApply(choices)}
          >
            {applying ? "Saving…" : "Save fixes"}
          </button>
        )}
      </div>
    </section>
  );
}

const question = (item: Choice) => item.question || "Confirm this repair";

const transactionOf = (file: PreviewFile, transactions: readonly Transaction[]) =>
  transactions.find((item) => item.affectedPaths?.includes(file.path));

/** What saving would do, then what it did. */
function ReviewAnswer({
  review,
  result,
}: {
  review: ValidationRepairReview;
  result: ValidationRepairApplyResponse | null;
}) {
  if (result) {
    const { execution } = result;
    const planned = execution?.plannedWrites ?? review.affectedPaths.length;
    const saved = execution?.appliedWrites ?? review.affectedPaths.length;
    const remaining = execution?.remainingFindings ?? result.result.issueCount;

    return (
      <Answer
        live
        mark={
          saved < planned ? (
            <StatusIcon tone="risk" />
          ) : (
            <Mark fill="done" color="var(--success)" label="Saved" />
          )
        }
        verdict={`Saved ${saved} of ${planned} planned file changes.`}
      >
        The check after saving found {remaining === 0 ? "no" : remaining} remaining{" "}
        {remaining === 1 ? "issue" : "issues"}.
      </Answer>
    );
  }

  if (review.state === "applied") return <Answer verdict="This review has been applied." />;

  if (review.state === "stale")
    return (
      <Answer live mark={<StatusIcon tone="warning" />} verdict="This review is out of date.">
        {review.staleReason || "Return to the issues and stage the fixes again."}
      </Answer>
    );

  const fixes = review.actionIds.length;

  return (
    <Answer verdict={`${fixes} ${fixes === 1 ? "fix" : "fixes"}`}>
      across {count(review.affectedPaths.length, "file")}.
    </Answer>
  );
}

/** One repair that needs a decision, with what it would change. */
function ChoiceLeaf({
  choice,
  files,
  confirmed,
  onToggle,
}: {
  choice: Choice;
  files: readonly PreviewFile[];
  confirmed: boolean;
  onToggle: () => void;
}) {
  return (
    <Leaf
      kind="Choice to confirm"
      aside={confirmed && "Confirmed"}
      title={question(choice)}
      sentence
      facts={[
        { label: "Candidate", value: choice.candidatePath && <code>{choice.candidatePath}</code> },
        {
          label: "Affects",
          value:
            files.length < (choice.affectedPaths?.length ?? 0) && choice.affectedPaths?.join(", "),
        },
      ]}
      actions={
        <LeafAction
          icon={<Check size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
          shortcut="C"
          onClick={onToggle}
        >
          {confirmed ? "Undo confirm" : "Confirm"}
        </LeafAction>
      }
    >
      {files.map((file) => (
        <Section key={fileId(file)} title={file.path}>
          <FileChange file={file} />
        </Section>
      ))}
    </Leaf>
  );
}

function FileLeaf({ file, transaction }: { file: PreviewFile; transaction?: Transaction }) {
  return (
    <Leaf
      kind={FILE_KIND_LABELS[file.kind] ?? file.kind}
      aside={file.diff && <DiffStat diff={file.diff} />}
      title={splitPath(file.path).name}
      sentence
      facts={[
        { label: "Path", value: file.path },
        {
          label: "Moves from",
          value: file.originalPath !== file.path && file.originalPath,
        },
        {
          label: "Result",
          value:
            transaction &&
            [sentence(transaction.status), transaction.reason].filter(Boolean).join(". "),
        },
      ]}
    >
      <Section title="Diff">
        <FileChange file={file} />
      </Section>
    </Leaf>
  );
}

function FileChange({ file }: { file: PreviewFile }): ReactNode {
  return file.diff ? (
    <FileDiff diff={file.diff} />
  ) : (
    <p className="problems-quiet">No textual diff is available for this operation.</p>
  );
}

const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

export function errorMessage(error: Error | null) {
  return error?.message ?? "The repair review could not be completed.";
}

function overlappingPaths(error: Error | null): string[] {
  if (!(error instanceof ApiError) || !isJsonObject(error.details)) return [];

  return isStringArray(error.details.overlappingPaths) ? error.details.overlappingPaths : [];
}
