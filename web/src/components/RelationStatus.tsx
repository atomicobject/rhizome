import type { ViewTableRow } from "../api/types";
import { enumLabel } from "../lib/labels";
import { StatusMark, statusWordTone } from "./StatusMark";

type Status = NonNullable<NonNullable<ViewTableRow["relationValues"]>[string][number]["status"]>;

/** A linked record's lifecycle value: its status mark, named for screen readers and on hover. */
export function RelationStatus({ status }: { status: Status | undefined }) {
  if (!status) return null;
  const label = enumLabel(status.value, status.label);

  return (
    <span className="configured-card__link-status" title={label}>
      <StatusMark tone={statusWordTone(label, status.tone)} label="" />
      <span className="sr-only">{label}</span>
    </span>
  );
}
