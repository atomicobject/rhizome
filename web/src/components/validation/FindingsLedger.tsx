import { ArrowUpRight } from "lucide-react";
import { Fragment, type ReactNode } from "react";

import type { ValidationDiagnostic } from "../../api/types";
import {
  Band,
  Ledger,
  Row,
  RowAction,
  type LedgerColumn,
  type LedgerSelection,
  type SectionStatus,
} from "../ledger";
import { diagnosticTarget } from "../nativeCitation";
import { issueLabel, issueSummary } from "./issueLabels";
import { diagnosticNoteTarget } from "./issueNavigation";

const COLUMNS: LedgerColumn[] = [
  { label: "Finding" },
  { label: "Kind", width: "minmax(130px, .6fr)" },
  { label: "Line", width: "44px", align: "end" },
];

/** Issues that share a file, in server file order. */
export type FileGroup = {
  /** The server's file key: primary path, else first affected path; "" is vault-wide. */
  key: string;
  /** Issues in this file across all pages. */
  total: number;
  diagnostics: ValidationDiagnostic[];
};

export function fileGroups(
  diagnostics: ValidationDiagnostic[],
  totals: ReadonlyMap<string, number>,
): FileGroup[] {
  const groups = new Map<string, ValidationDiagnostic[]>();

  for (const diagnostic of diagnostics) {
    const key = diagnostic.primaryPath || diagnostic.affectedPaths?.[0] || "";
    const group = groups.get(key);

    if (group) group.push(diagnostic);
    else groups.set(key, [diagnostic]);
  }

  return [...groups].map(([key, items]) => ({
    key,
    total: totals.get(key) ?? items.length,
    diagnostics: items,
  }));
}

/** A path as its file name and the folder it is in. */
export function splitPath(path: string) {
  const slash = path.lastIndexOf("/");

  return { name: path.slice(slash + 1), folder: path.slice(0, slash + 1) };
}

/** Every finding under the file it is in, with the open one beside the list. */
export function FindingsLedger({
  files,
  closed,
  onToggleFile,
  selection,
  leaf,
  answer,
  status,
  remaining,
  loadingMore,
  partial,
  onRetry,
  onLoadMore,
  onOpenNote,
  children,
}: {
  files: readonly FileGroup[];
  closed: ReadonlySet<string>;
  onToggleFile: (key: string) => void;
  selection: LedgerSelection;
  leaf: ReactNode;
  answer: ReactNode;
  status: SectionStatus;
  /** Findings the server still has. */
  remaining: number;
  loadingMore: boolean;
  /** Set when the next page could not be read. */
  partial?: ReactNode;
  onRetry?: () => void;
  onLoadMore?: () => void;
  onOpenNote: (path: string) => void;
  /** What the list says when it has no rows. */
  children?: ReactNode;
}) {
  // A closed last file leaves nothing to scroll past, so its next page waits for the button.
  const endOpen = !closed.has(files.at(-1)?.key ?? "");

  return (
    <Ledger
      label="Findings"
      columns={COLUMNS}
      markWidth={16}
      selection={selection}
      leaf={leaf}
      answer={answer}
      status={status}
      what="issue details"
      partial={partial}
      onRetry={onRetry}
      onLoadMore={endOpen ? onLoadMore : undefined}
    >
      {files.map((file) => {
        const { name, folder } = splitPath(file.key || "Vault-wide");
        const open = !closed.has(file.key);

        return (
          <Fragment key={file.key}>
            <Band
              title={name}
              count={file.total > 1 ? file.total : undefined}
              note={folder}
              open={open}
              onToggle={() => onToggleFile(file.key)}
            />
            {open &&
              file.diagnostics.map((diagnostic) => (
                <FindingRow
                  key={diagnostic.issueKey}
                  id={diagnostic.issueKey}
                  diagnostic={diagnostic}
                  onOpenNote={onOpenNote}
                />
              ))}
          </Fragment>
        );
      })}
      {onLoadMore && (
        <div key="more" role="row" className="problems-more rz-grid">
          <div role="cell">
            <button
              type="button"
              className="rz-text-button"
              disabled={loadingMore}
              onClick={onLoadMore}
            >
              {loadingMore ? "Loading…" : `Load more, ${remaining} remaining`}
            </button>
          </div>
        </div>
      )}
      {children}
    </Ledger>
  );
}

/** One finding: what tells it apart from its neighbours, its kind, and its line. */
function FindingRow({
  id,
  diagnostic,
  onOpenNote,
}: {
  /** The Ledger reads it to find the open row. */
  id: string;
  diagnostic: ValidationDiagnostic;
  onOpenNote: (path: string) => void;
}) {
  const kind = issueLabel(diagnostic.code);
  const title = issueSummary(diagnostic) || diagnostic.message || kind;
  const target = diagnosticNoteTarget(diagnostic);
  const line = diagnostic.location?.unit === "line" ? diagnostic.location.start : null;

  return (
    <Row
      id={id}
      title={title}
      data-rhizome-cite={JSON.stringify(diagnosticTarget(diagnostic, title))}
      onOpen={target ? () => onOpenNote(target) : undefined}
      actions={
        target && (
          <RowAction
            icon={<ArrowUpRight size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
            label="Open at issue"
            onClick={() => onOpenNote(target)}
          />
        )
      }
    >
      {title === kind ? null : kind}
      {line}
    </Row>
  );
}
