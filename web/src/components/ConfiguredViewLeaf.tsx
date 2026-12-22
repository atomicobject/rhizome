import { ArrowUpRight, Check, Copy, Pencil, X } from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";

import { publicWorkspaceRef } from "../api/client";
import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  TypeProfile,
  ViewCatalogEntry,
  ViewFieldCapability,
  ViewTableColumn,
  ViewTableRow,
} from "../api/types";
import { buildNoteWebHref } from "../lib/content";
import { displayTitle } from "../lib/labels";
import { sendToChatPane } from "./ChatDrawer";
import { recordId, titleWithoutId } from "./collectionRows";
import { ConfiguredTableCellContent, configuredTableRowKey } from "./ConfiguredTableCell";
import { fieldValue, recordDisplayTitle } from "./ConfiguredTableCellHelpers";
import { ChangedCell, relationValuesForField } from "./ConfiguredTableCellReadOnly";
import { ConfiguredViewLeafLinks } from "./ConfiguredViewLeafLinks";
import { capabilityLabel, fieldCapability } from "./ConfiguredViewModel";
import { isDeadlineField, isOverdue } from "./ConfiguredViewTableModel";
import { Ask, Leaf, LeafAction, type LeafFact, LeafItem, Section } from "./ledger";
import { rowTarget } from "./nativeCitation";
import { editableFields, recordFacts, recordIdentifier, titleAndSummary } from "./recordFields";
import { CollectionMark, TypeDot, type TypeColor } from "./CollectionMark";
import { SourceNoteLink } from "./SourceNoteLink";
import { useTypeLabel } from "./typeLabels";
import type { OpenMode } from "./useNoteTabs";

type Props = {
  row: ViewTableRow;
  /** Every column the view can show. The record lists the ones it fills in. */
  columns: ViewTableColumn[];
  profile?: TypeProfile;
  capabilities: ViewFieldCapability[];
  source: ViewCatalogEntry["source"];
  viewID: string;
  vaultKey?: string | null;
  editSession?: OntologyEditSessionResponse | null;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
  onOpenRow: (row: ViewTableRow, mode?: OpenMode) => void;
  typeColor: TypeColor;
  /** Shows every field the record can change, blank ones too. */
  editing: boolean;
  onEditingChange: (editing: boolean) => void;
  /** The rows the list has read, whose records in the same note are named here. */
  rows: ViewTableRow[];
  /** True once every row is among them, so they can be counted. */
  complete: boolean;
  /** The title of the note the record is written in, where the list has read it. */
  noteTitle?: string;
  /** Opens another of the list's records here; false when the list does not show it. */
  onSelectRow: (row: ViewTableRow) => boolean;
  /** Closes the record, for a layout that has the whole width without one. */
  onClose?: () => void;
};

/** A title longer than this reads as a statement, not a name. */
const STATEMENT = 90;

/**
 * The open record of a table, a board, or a set of cards: its title, summary,
 * and fields from the row the view already read, and the first records it is
 * linked with from one read of its own.
 */
export function ConfiguredViewLeaf({
  row,
  columns,
  profile,
  capabilities,
  source,
  viewID,
  vaultKey,
  editSession,
  onStageOps,
  onOpenRow,
  typeColor,
  editing,
  onEditingChange,
  rows,
  complete,
  noteTitle,
  onSelectRow,
  onClose,
}: Props) {
  const root = useRef<HTMLDivElement>(null);
  const typeLabel = useTypeLabel();
  const typeName = row.resolvedType || row.ref.typeName;
  const path = row.path || row.ref.notePath;
  const embedded = row.ref.kind === "EMBEDDED";
  const identifier = recordIdentifier(row, capabilities);

  const { title, summary } = titleAndSummary(
    titleWithoutId(recordDisplayTitle(row, "title", displayTitle(row.title)), identifier) || path,
    profile?.summaryField ? displayTitle(fieldValue(row, profile.summaryField)) : "",
  );

  const { filled, blank } = recordFacts({ row, profile, columns, capabilities });
  const editable = onStageOps ? editableFields(row, profile, capabilities) : [];
  const siblings = embedded ? siblingsOf(row, rows) : [];
  const lifecycle = fieldCapability(capabilities, profile?.lifecycleField)?.key;
  const canAdd = blank.some((field) => editable.includes(field));

  // The keyboard goes where the reader asked to work.
  useEffect(() => {
    if (!editing) return;
    root.current
      ?.querySelector<HTMLElement>(":is(.rz-leaf-facts) :is(button, input, select, textarea)")
      ?.focus();
  }, [editing]);

  const fact = (capability: ViewFieldCapability): LeafFact => ({
    label: capabilityLabel(capability),
    count: relationValuesForField(row, capability.key, capability).length,
    value: (
      <span
        className="collection-leaf__value"
        data-field={capability.key}
        data-status={capability.key === lifecycle || undefined}
        data-late={
          (isDeadlineField(capability.canonicalField ?? capability.key) &&
            isOverdue(row, fieldValue(row, capability.key), capabilities)) ||
          undefined
        }
      >
        <ConfiguredTableCellContent
          viewID={viewID}
          vaultKey={vaultKey}
          row={row}
          field={capability.key}
          columnIndex={1}
          capability={capability}
          editSession={editSession}
          onStageOps={onStageOps}
          onOpenRelation={onOpenRow}
        />
      </span>
    ),
  });

  return (
    <div
      ref={root}
      className="collection-leaf"
      data-editing={editing || undefined}
      data-cite-record-path={row.ref.notePath}
      data-cite-reading-panel={configuredTableRowKey(row)}
      data-cite-view-state={JSON.stringify({ recordPanelRow: configuredTableRowKey(row) })}
      data-cite-view-id={viewID}
      data-cite-view-title={title}
    >
      <Leaf
        data-rhizome-cite={JSON.stringify(rowTarget(row, capabilities, title))}
        kind={
          <>
            <TypeDot typeName={typeName} typeColor={typeColor} />
            <span className="collection-leaf__kind">
              {typeLabel(typeName)}
              {embedded && (
                <>
                  {" in "}
                  <SourceNoteLink path={row.ref.notePath} title={noteTitle} onOpen={onOpenRow} />
                </>
              )}
            </span>
            {identifier && <code className="collection-leaf__id">{identifier}</code>}
            <CopyPath path={path} />
          </>
        }
        // A record inside a note has no change time of its own, only its file's.
        aside={
          <span className="collection-leaf__aside">
            {!embedded && row.updatedAt && (
              <span>
                Changed <ChangedCell value={row.updatedAt} />
              </span>
            )}
            {onClose && (
              <button
                type="button"
                className="collection-leaf__close"
                aria-label="Close the record"
                title="Close (Esc)"
                onClick={onClose}
              >
                <X size={16} aria-hidden />
              </button>
            )}
          </span>
        }
        title={title}
        sentence={embedded || title.length > STATEMENT}
        lead={summary && !editing ? <p>{summary}</p> : undefined}
        facts={(editing ? editable : filled).map(fact)}
        actions={
          <>
            <LeafAction
              icon={<ArrowUpRight aria-hidden />}
              shortcut="Enter"
              href={buildNoteWebHref(publicWorkspaceRef(row.ref))}
              onOpen={({ beside }) => onOpenRow(row, beside ? "beside" : "activate")}
            >
              Open
            </LeafAction>
            {editable.length > 0 && (
              <LeafAction
                icon={editing ? <Check aria-hidden /> : <Pencil aria-hidden />}
                shortcut="F"
                onClick={() => onEditingChange(!editing)}
              >
                {editing ? "Done" : "Edit fields"}
              </LeafAction>
            )}
            <Ask
              text={`About the ${typeLabel(typeName).toLowerCase()} "${title}" (${publicWorkspaceRef(row.ref)}):\n\n`}
              send={sendToChatPane}
            />
          </>
        }
      >
        {row.readOnlyReason && <p className="collection-leaf__note">{row.readOnlyReason}</p>}
        {!editing && blank.length > 0 && (
          <p className="collection-leaf__note">
            Not recorded: {joinLabels(blank.map(capabilityLabel))}.{" "}
            {canAdd && (
              <button
                type="button"
                className="rz-text-button"
                onClick={() => onEditingChange(true)}
              >
                Add
              </button>
            )}
          </p>
        )}
        {siblings.length > 0 && (
          <Siblings
            rows={siblings}
            complete={complete}
            mark={(sibling) => (
              <CollectionMark
                row={sibling}
                profile={profile}
                capabilities={capabilities}
                typeColor={typeColor}
              />
            )}
            onOpen={(sibling) => onSelectRow(sibling) || onOpenRow(sibling)}
          />
        )}
        <ConfiguredViewLeafLinks
          row={row}
          profile={profile}
          capabilities={capabilities}
          source={source}
          editSession={editSession}
          onOpenRow={onOpenRow}
          typeColor={typeColor}
        />
      </Leaf>
    </div>
  );
}

/** The other records written in the same note, as far as the list has read. */
function siblingsOf(row: ViewTableRow, rows: ViewTableRow[]) {
  const own = recordId(row);

  const others = rows.flatMap((other) => {
    const id = recordId(other);

    return other.ref.notePath === row.ref.notePath && id !== own ? [[id, other] as const] : [];
  });

  // A record in several groups has a row in each. The note's own order, not the list's.
  return [...new Map(others).values()].sort(
    (a, b) => (a.ref.startByte ?? 0) - (b.ref.startByte ?? 0),
  );
}

/** Siblings listed before the section offers the rest. */
const SIBLINGS = 5;

function Siblings({
  rows,
  complete,
  mark,
  onOpen,
}: {
  rows: ViewTableRow[];
  complete: boolean;
  mark: (row: ViewTableRow) => ReactNode;
  onOpen: (row: ViewTableRow) => void;
}) {
  const [all, setAll] = useState(false);
  const shown = all || rows.length <= SIBLINGS + 1 ? rows : rows.slice(0, SIBLINGS);

  return (
    <Section title="Also in this note" count={complete ? rows.length : undefined}>
      <ul>
        {shown.map((row) => (
          <LeafItem key={recordId(row)} mark={mark(row)}>
            <button type="button" className="collection-leaf__sibling" onClick={() => onOpen(row)}>
              {recordDisplayTitle(row, "title", displayTitle(row.title))}
            </button>
          </LeafItem>
        ))}
      </ul>
      {shown.length < rows.length && (
        <button type="button" className="rz-text-button" onClick={() => setAll(true)}>
          Show {rows.length - shown.length} more
        </button>
      )}
    </Section>
  );
}

function joinLabels(labels: string[]): ReactNode {
  return labels.length < 3
    ? labels.join(" and ")
    : `${labels.slice(0, -1).join(", ")}, and ${labels.at(-1)}`;
}

/** Copies the record's file path, which shows on hover. */
function CopyPath({ path }: { path: string }) {
  const [copied, setCopied] = useState(false);

  return (
    <button
      type="button"
      className="collection-leaf__copy"
      title={copied ? "Copied" : path}
      aria-label={copied ? "Copied" : `Copy path ${path}`}
      onClick={() => {
        void navigator.clipboard?.writeText(path).then(
          () => setCopied(true),
          () => {},
        );
      }}
    >
      {copied ? <Check size={14} aria-hidden /> : <Copy size={14} aria-hidden />}
    </button>
  );
}
