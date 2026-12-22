// Trace's rows on the Ledger: the mark or the twisty at the start, and the
// records each cell holds, the first by name and the rest as a count. Every
// record is in its cell as a chip, so pointing at one anywhere lights each row
// that holds it (trace-sections.css).
import { Dash, DisclosureIcon, RecordChip, openNode, openNote } from "@rhizome/kit";

import { RowMark, fmt } from "./group-ledger.tsx";
import type { MatrixColumn, MatrixEntry, MatrixRow } from "./matrix.ts";
import type { Member } from "./model.ts";

const titleOf = (entry: MatrixEntry) =>
  entry.kind === "note" ? entry.note.title : entry.record.title;

/** A row's first record under one column, how many more there are, and how many its nested rows add. */
export function TraceCell({ row, column }: { row: MatrixRow; column: MatrixColumn }) {
  const entries = row.cells.get(column.id) ?? [];
  const total = row.subtree.get(column.id) ?? 0;
  const rolled = row.children.length > 0 && total > entries.length;
  const [first, ...others] = entries;

  if (!first) return rolled ? `${fmt(total)} under it` : <Dash />;

  return (
    <span
      className="tr-cell"
      title={others.length > 0 ? entries.map(titleOf).join("\n") : undefined}
    >
      <RecordChip
        recordKey={first.key}
        indirect={first.kind === "record" && !first.direct}
        title={titleOf(first)}
        onOpen={() =>
          first.kind === "note" ? openNote(first.note.path) : openNode(first.record.ref)
        }
        className="tr-chip"
      >
        {titleOf(first)}
      </RecordChip>
      {others.length > 0 && <span>+{others.length}</span>}
      {rolled && <span>{fmt(total)} in all</span>}
      {/* Not shown and not read out: they let the row light for records past the first. */}
      <span hidden>
        {others.map((entry) => (
          <RecordChip key={entry.key} recordKey={entry.key}>
            {null}
          </RecordChip>
        ))}
      </span>
    </span>
  );
}

/** What starts a row: the control over its nested rows, or its status. */
export function TraceMark({
  row,
  member,
  open,
  onToggle,
}: {
  row: MatrixRow;
  member: Member;
  open: boolean;
  onToggle: () => void;
}) {
  if (row.children.length === 0) return <RowMark member={member} record={row.record} />;

  return (
    <button
      type="button"
      className="tr-twisty"
      aria-expanded={open}
      aria-label={`Rows under ${row.record.title}`}
      onClick={onToggle}
    >
      <DisclosureIcon open={open} />
    </button>
  );
}
