import type { NodeFieldEnumOption } from "../api/types";
import { enumLabel } from "../lib/labels";
import { Mark } from "./ledger";
import { StatusIcon, statusWordTone } from "./StatusMark";

/** The mark of a record in its note's list: its box, else its status, else its type. */
export function RecordMark({
  entry,
  color,
  typeLabel,
  statuses,
}: {
  entry: { done?: boolean; status?: string };
  color: string;
  typeLabel: string;
  statuses?: readonly NodeFieldEnumOption[];
}) {
  if (entry.done !== undefined)
    return (
      <Mark
        kind="commitment"
        fill={entry.done ? "done" : "ring"}
        label={entry.done ? "Done" : "Open"}
      />
    );

  if (!entry.status) return <Mark kind="type" color={color} label={typeLabel} />;
  const option = statuses?.find((each) => each.value === entry.status);
  const label = enumLabel(entry.status, option?.label);

  return (
    <span className="rz-mark" title={label}>
      <StatusIcon tone={statusWordTone(label, option?.tone)} />
      <span className="sr-only">{label}</span>
    </span>
  );
}
