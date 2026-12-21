import { ListFilter } from "lucide-react";
import type { ReactNode } from "react";

import type { ValidationDiagnostic } from "../../api/types";
import { sendToChatPane } from "../ChatDrawer";
import {
  Ask,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Row,
  Section,
  type LedgerColumn,
  type LedgerSelection,
  type SectionStatus,
} from "../ledger";
import { IssueHelpText } from "./FindingLeaf";
import { splitPath } from "./FindingsLedger";
import type { KindRow } from "./issueKinds";
import { checkLabel, issueHelp, issueSummary } from "./issueLabels";

const COLUMNS: LedgerColumn[] = [
  { label: "Kind" },
  { label: "Check", width: "minmax(110px, .5fr)", narrow: "hide" },
  { label: "Fixable", width: "56px", align: "end", narrow: "hide" },
  { label: "Issues", width: "52px", align: "end" },
];

/** Findings a kind's leaf names; the rest are one key away in the list. */
const SHOWN = 8;

/** Every kind of issue with its cases and counts; the open one explains itself. */
export function KindsLedger({
  rows,
  selection,
  leaf,
  answer,
  status,
  children,
}: {
  rows: readonly KindRow[];
  selection: LedgerSelection;
  leaf: ReactNode;
  answer: ReactNode;
  status: SectionStatus;
  children?: ReactNode;
}) {
  return (
    <Ledger
      label="Issue kinds"
      columns={COLUMNS}
      selection={selection}
      leaf={leaf}
      answer={answer}
      status={status}
      what="issue kinds"
    >
      {rows.map((row) => (
        <Row
          key={row.key}
          id={row.key}
          className={row.nested ? "problems-case" : undefined}
          title={
            row.nested ? (
              <>
                <span className="sr-only">{row.kindLabel}: </span>
                {row.label}
              </>
            ) : (
              <>
                {row.kindLabel}
                {row.variantLabel && (
                  <>
                    {" "}
                    <span className="problems-variant">{row.variantLabel}</span>
                  </>
                )}
              </>
            )
          }
        >
          {!row.nested && row.check ? checkLabel(row.check) : null}
          {row.fixable || null}
          {row.count}
        </Row>
      ))}
      {children}
    </Ledger>
  );
}

/** A kind or one of its cases: what it means, what fixes all of it, and where it is. */
export function KindLeaf({
  row,
  diagnostics,
  status,
  typeChoice,
  fixableActionIds,
  onSelectActions,
  onShowFindings,
  onOpenFinding,
}: {
  row: KindRow;
  /** The kind's findings read so far. */
  diagnostics: readonly ValidationDiagnostic[];
  status: SectionStatus;
  /** One choice per type an ambiguous case could be. */
  typeChoice?: ReactNode;
  /** Repairs of the loaded findings that are not selected yet. */
  fixableActionIds: string[];
  onSelectActions: (ids: string[]) => void;
  onShowFindings: () => void;
  onOpenFinding: (issueKey: string) => void;
}) {
  const help = issueHelp(row.code);
  const fixes = fixableActionIds.length;

  return (
    <Leaf
      kind={row.check && checkLabel(row.check)}
      aside={`${row.count} ${row.count === 1 ? "issue" : "issues"}`}
      title={row.kindLabel}
      sentence
      lead={help && <IssueHelpText text={help.meaning} />}
      facts={[
        { label: "Case", value: row.variantLabel },
        {
          label: "How to fix",
          value: help ? (
            <IssueHelpText text={help.fix} />
          ) : (
            "Open a finding to see what its check reports."
          ),
        },
        {
          label: "Repairs",
          value:
            fixes > 0 ? (
              <button
                type="button"
                className="rz-text-button"
                onClick={() => onSelectActions(fixableActionIds)}
              >
                Select {fixes} {fixes === 1 ? "repair" : "repairs"}
              </button>
            ) : (
              row.fixable > 0 && `${row.fixable} can be fixed here`
            ),
        },
      ]}
      actions={
        <>
          <LeafAction
            icon={<ListFilter size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
            shortcut="Enter"
            onClick={onShowFindings}
          >
            Show findings
          </LeafAction>
          <Ask
            text={`Help me fix the ${row.count} validation ${row.count === 1 ? "finding" : "findings"} of the kind “${row.kindLabel}”${row.variantLabel ? `, case “${row.variantLabel}”` : ""}.`}
            send={sendToChatPane}
          />
        </>
      }
    >
      {typeChoice && <Section title="Choose a type">{typeChoice}</Section>}
      <Section title="Findings" status={status} what="findings">
        <ul>
          {diagnostics.slice(0, SHOWN).map((diagnostic) => {
            const path = diagnostic.primaryPath || diagnostic.affectedPaths?.[0] || "Vault-wide";
            const { name, folder } = splitPath(path);
            const line = diagnostic.location?.unit === "line" ? diagnostic.location.start : null;

            return (
              <LeafItem
                key={diagnostic.issueKey}
                note={line !== null && `Line ${line}`}
                detail={[folder, !row.variantLabel && issueSummary(diagnostic)]
                  .filter(Boolean)
                  .join(" · ")}
              >
                <button
                  type="button"
                  className="problems-path"
                  onClick={() => onOpenFinding(diagnostic.issueKey)}
                >
                  {name}
                </button>
              </LeafItem>
            );
          })}
        </ul>
        {row.count > SHOWN && (
          <p className="problems-quiet">
            And {row.count - Math.min(SHOWN, diagnostics.length)} more.
          </p>
        )}
      </Section>
    </Leaf>
  );
}
