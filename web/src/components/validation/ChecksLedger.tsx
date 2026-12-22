import { ListFilter } from "lucide-react";
import type { ReactNode } from "react";

import type { ValidationCheckSnapshot, ValidationSnapshot } from "../../api/types";
import { humanizeName } from "../../lib/labels";
import {
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Row,
  Section,
  useLedgerSelection,
  type LedgerColumn,
} from "../ledger";
import { StatusIcon, type StatusTone } from "../StatusMark";
import type { KindRow } from "./issueKinds";
import { checkHelp, checkLabel } from "./issueLabels";
import { formatCheckedAt, snapshotTime } from "./validationPresentation";

const COLUMNS: LedgerColumn[] = [
  { label: "Check" },
  { label: "Result", width: "minmax(140px, .9fr)" },
  { label: "Took", width: "56px", align: "end" },
];

const TONES: Record<ValidationCheckSnapshot["outcome"], StatusTone> = {
  completed: "success",
  failed: "risk",
  blocked: "warning",
  skipped: "warning",
  not_applicable: "muted",
};

const tone = (check: ValidationCheckSnapshot): StatusTone =>
  check.outcome === "completed" && check.issueCount > 0 ? "risk" : TONES[check.outcome];

function result(check: ValidationCheckSnapshot) {
  if (check.issueCount > 0)
    return `${check.issueCount} ${check.issueCount === 1 ? "issue" : "issues"}`;

  if (check.outcome !== "completed") return humanizeName(check.outcome);

  return check.summary
    ? sentence(check.summary.replace("identifier nodes checked", "identifiers checked"))
    : "Passed";
}

/** The checks behind the result, each with what it covers and what it found. */
export function ChecksLedger({
  answer,
  snapshot,
  computedAt,
  kinds,
  onShowFindings,
  onShowKind,
}: {
  answer: ReactNode;
  snapshot: ValidationSnapshot;
  computedAt?: string;
  kinds: readonly KindRow[];
  onShowFindings: (check: string) => void;
  onShowKind: (row: KindRow) => void;
}) {
  const { checks } = snapshot;

  // What needs a look first: a check that did not finish, then one that found something.
  const first =
    checks.find((check) => TONES[check.outcome] !== "success") ??
    checks.find((check) => check.issueCount);

  const selection = useLedgerSelection({
    ids: checks.map((check) => check.check),
    first: first?.check,
  });

  const open = checks.find((check) => check.check === selection.selected);

  return (
    <Ledger
      label="Checks that ran"
      columns={COLUMNS}
      selection={selection}
      answer={answer}
      leaf={
        open && (
          <CheckLeaf
            check={open}
            checkedAt={formatCheckedAt(snapshotTime(snapshot, computedAt))}
            scope={snapshot.scope}
            kinds={kinds.filter((row) => row.check === open.check && !row.nested)}
            onShowFindings={onShowFindings}
            onShowKind={onShowKind}
          />
        )
      }
    >
      {checks.map((check) => (
        <Row
          key={check.check}
          id={check.check}
          mark={<StatusIcon tone={tone(check)} />}
          title={checkLabel(check.check)}
        >
          {result(check)}
          {formatDuration(check.durationMs)}
        </Row>
      ))}
    </Ledger>
  );
}

function CheckLeaf({
  check,
  checkedAt,
  scope,
  kinds,
  onShowFindings,
  onShowKind,
}: {
  check: ValidationCheckSnapshot;
  checkedAt: string;
  scope: string;
  kinds: readonly KindRow[];
  onShowFindings: (check: string) => void;
  onShowKind: (row: KindRow) => void;
}) {
  return (
    <Leaf
      kind={
        <>
          <StatusIcon tone={tone(check)} />
          {humanizeName(check.outcome)}
        </>
      }
      aside={`Checked ${checkedAt}`}
      title={checkLabel(check.check)}
      sentence
      lead={checkHelp(check.check)}
      facts={[
        { label: "Result", value: check.summary ? sentence(check.summary) : result(check) },
        // A check that did not finish found nothing it can vouch for, so its count is not a zero.
        {
          label: "Issues",
          value: Boolean(check.summary) && check.issueCount > 0 && String(check.issueCount),
        },
        { label: "Took", value: formatDuration(check.durationMs) },
        { label: "Scope", value: humanizeName(scope) },
      ]}
      actions={
        check.issueCount > 0 && (
          <LeafAction
            icon={<ListFilter size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
            shortcut="Enter"
            onClick={() => onShowFindings(check.check)}
          >
            Show findings
          </LeafAction>
        )
      }
    >
      {check.error && (
        <Section title="What went wrong">
          <p className="problems-error">{check.error}</p>
        </Section>
      )}
      {(check.notes?.length ?? 0) > 0 && (
        <Section title="Notes">
          <ul>
            {check.notes?.map((note) => (
              <li key={note}>{note}</li>
            ))}
          </ul>
        </Section>
      )}
      {kinds.length > 0 && (
        <Section title="Kinds" count={kinds.length}>
          <ul>
            {kinds.map((row) => (
              <LeafItem key={row.key} note={row.count}>
                <button type="button" className="rz-text-button" onClick={() => onShowKind(row)}>
                  {row.kindLabel}
                </button>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </Leaf>
  );
}

/** Check summaries arrive lowercase ("no broken links"); they read as sentences here. */
function sentence(text: string) {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

export function formatDuration(milliseconds: number) {
  if (milliseconds < 1000) return `${milliseconds}ms`;

  return `${(milliseconds / 1000).toFixed(milliseconds < 10_000 ? 1 : 0)}s`;
}
