import { ArrowUpRight, Undo2 } from "lucide-react";
import type { ReactNode } from "react";

import type { ModifiedNoteEntry, ModifiedNoteOpView, OntologyConflict } from "../../api/types";
import { humanizeName } from "../../lib/labels";
import { publicTypeName } from "../../lib/typeNames";
import { relationDisplayValue } from "../ConfiguredTableCellReadOnly";
import { DiffStat, FileDiff } from "../FileDiff";
import { Leaf, LeafAction, RowAction, Section } from "../ledger";
import { conflictWords } from "../NoteFailure";

const ICON = {
  size: 16,
  strokeWidth: 1.5,
  absoluteStrokeWidth: true,
  "aria-hidden": true,
} as const;

const OP_LABEL = new Map([
  ["setField", "Field"],
  ["setLinkField", "Links"],
  ["setNarrative", "Narrative"],
  ["setSource", "Whole file"],
  ["insertNarrative", "Narrative"],
  ["addEmbeddedNode", "New item"],
  ["deleteNode", "Deleted item"],
  ["reorderCollection", "Order"],
  ["appendAlias", "Alias"],
  ["setFrontmatter", "Frontmatter"],
  ["rewriteBrokenLink", "Link target"],
  ["addSectionScaffold", "New section"],
]);

/** What an edit changes, by the name its author knows: the field, or the kind of edit. */
export const opName = (op: ModifiedNoteOpView) =>
  op.field || op.property || op.collection || (OP_LABEL.get(op.kind) ?? op.kind);

/** One staged file: what it is waiting on, each edit in it, and the diff they make. */
export function ChangeLeaf({
  entry,
  conflicts,
  onOpen,
  onDiscardFile,
  onDiscardOp,
  onKeepMine,
}: {
  entry: ModifiedNoteEntry;
  conflicts: readonly OntologyConflict[];
  onOpen: () => void;
  onDiscardFile: () => void;
  /** An edit without an id is found by its place among the file's edits. */
  onDiscardOp: (id: string | undefined, index: number) => void;
  onKeepMine: (conflict: OntologyConflict) => void;
}) {
  const ops = entry.ops ?? [];

  return (
    <Leaf
      kind={humanizeName(publicTypeName(entry.resolvedType)) || "Note"}
      aside={<DiffStat diff={entry.diff} />}
      title={entry.title || entry.path}
      lead={
        entry.rebased && (
          <p>
            The note changed on disk after these edits were staged. They were replayed onto its
            current version.
          </p>
        )
      }
      facts={[{ label: "File", value: entry.path }]}
      actions={
        <>
          <LeafAction icon={<ArrowUpRight {...ICON} />} shortcut="Enter" onClick={onOpen}>
            Open note
          </LeafAction>
          <LeafAction icon={<Undo2 {...ICON} />} end onClick={onDiscardFile}>
            Discard all in this note
          </LeafAction>
        </>
      }
    >
      {conflicts.length > 0 && (
        <Section title="Choose what to keep" count={conflicts.length > 1 ? conflicts.length : null}>
          {conflicts.map((conflict) => (
            <Conflict
              key={`${conflict.operationId}:${conflict.nodeRef ?? ""}:${conflict.kind}:${conflict.message}`}
              conflict={conflict}
              onKeepCurrent={() => onDiscardOp(conflict.operationId, -1)}
              onKeepMine={() => onKeepMine(conflict)}
            />
          ))}
        </Section>
      )}
      {ops.length > 0 && (
        <Section title="Edits" count={ops.length}>
          <ul className="changes-ops">
            {ops.map((op, index) => (
              <li
                key={`${op.kind}:${op.nodeRef?.notePath ?? ""}:${op.nodeRef?.fragment ?? ""}:${op.field ?? op.collection ?? index}`}
              >
                <span className="changes-ops__name">{opName(op)}</span>
                <div className="changes-ops__value">
                  <OpValue op={op} shownInDiff={Boolean(entry.diff)} />
                  {op.nodeTitle && op.kind !== "deleteNode" && (
                    <div className="changes-ops__item">in {op.nodeTitle}</div>
                  )}
                </div>
                <RowAction
                  icon={<Undo2 {...ICON} />}
                  label="Discard this change"
                  onClick={() => onDiscardOp(op.id, index)}
                />
              </li>
            ))}
          </ul>
        </Section>
      )}
      {entry.diff && (
        <Section title="Diff">
          <FileDiff diff={entry.diff} />
        </Section>
      )}
    </Leaf>
  );
}

function Conflict({
  conflict,
  onKeepCurrent,
  onKeepMine,
}: {
  conflict: OntologyConflict;
  onKeepCurrent: () => void;
  onKeepMine: () => void;
}) {
  const changed = conflict.kind === "FIELD_CHANGED";

  return (
    <div className="changes-conflict">
      {changed && conflict.proposedValue !== undefined ? (
        <>
          <p>
            <code>{conflict.field}</code> changed on disk after you edited it.
          </p>
          <dl>
            <div>
              <dt>On disk</dt>
              <dd>{conflict.currentValue || "No value"}</dd>
            </div>
            <div>
              <dt>Yours</dt>
              <dd>{conflict.proposedValue || "No value"}</dd>
            </div>
          </dl>
        </>
      ) : (
        <p title={conflict.message}>{conflictWords(conflict.message)}</p>
      )}
      {conflict.operationId && (
        <div className="changes-conflict__actions">
          <button type="button" className="button" onClick={onKeepCurrent}>
            Keep current
          </button>
          {changed && (
            <button type="button" className="button" onClick={onKeepMine}>
              Keep mine
            </button>
          )}
        </div>
      )}
    </div>
  );
}

function OldNew({ before, after }: { before?: string; after?: string }) {
  return (
    <>
      <del>{before || "No value"}</del> <span aria-hidden="true">→</span>
      <span className="sr-only"> becomes </span> <ins>{after || "No value"}</ins>
    </>
  );
}

const links = (values: string[] | undefined) => (values ?? []).map(relationDisplayValue).join(", ");

/** The edit's value. Text the diff already shows in place is not printed twice. */
function OpValue({ op, shownInDiff }: { op: ModifiedNoteOpView; shownInDiff: boolean }): ReactNode {
  switch (op.kind) {
    case "setField":
      return <OldNew before={op.previousValue} after={op.value} />;
    case "setLinkField":
      return <OldNew before={links(op.previousValues)} after={links(op.values)} />;
    case "rewriteBrokenLink":
      return <OldNew before={`[[${op.oldTarget ?? ""}]]`} after={`[[${op.newTarget ?? ""}]]`} />;
    case "setNarrative":
    case "insertNarrative":
      if (shownInDiff) return op.heading ? `Text under ${op.heading}` : "Text, in the diff below";

      return (
        <>
          {op.previousMarkdown && (
            <pre>
              <del>{op.previousMarkdown}</del>
            </pre>
          )}
          {op.markdown && <pre>{op.markdown}</pre>}
        </>
      );
    case "setSource":
      return "Replaced as a whole. Read the diff before you save.";
    case "addEmbeddedNode":
      return (
        <>
          {op.heading}
          {op.body && !shownInDiff && <pre>{op.body}</pre>}
        </>
      );
    case "deleteNode":
      return (
        <del>{op.nodeTitle || (op.nodeRef?.fragment ? `#${op.nodeRef.fragment}` : "Item")}</del>
      );
    case "reorderCollection": {
      const added = missing(op.orderedFragments, op.previousFragments);
      const removed = missing(op.previousFragments, op.orderedFragments);

      return added || removed ? `${added} added, ${removed} removed` : "New order";
    }

    case "appendAlias":
      return <ins>{op.value}</ins>;
    case "setFrontmatter":
      return <ins>{op.values?.length ? op.values.join(", ") : op.value || "No value"}</ins>;
    case "addSectionScaffold":
      return (
        <>
          {op.level?.toUpperCase()} {op.value || op.heading}
        </>
      );
    default:
      return null;
  }
}

const missing = (from: string[] = [], other: string[] = []) =>
  from.filter((fragment) => !other.includes(fragment)).length;
