import { useEffect, useRef, useState } from "react";

import type { OntologyEditOp, OntologyEditSessionResponse, ViewTableRow } from "../api/types";
import { enumLabel } from "../lib/labels";
import { changedFields } from "../staging/stagedState";
import {
  capabilityLabel,
  cellHasChangedField,
  editOpForCell,
  stagedTargetForRow,
} from "./ConfiguredTableCellHelpers";
import { moveMenuFocus, usePopoverDismiss } from "./focusManagement";
import { StatusMark } from "./StatusMark";
import type { EnumTag } from "./viewProfile";

/** An enum tag that stages a new value through the edit session, like a table cell edit. */
export function TagMenu({
  row,
  tag,
  editSession,
  onStageOps,
}: {
  row: ViewTableRow;
  tag: EnumTag;
  editSession?: OntologyEditSessionResponse | null;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
}) {
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const ref = useRef<HTMLSpanElement>(null);
  const edit = tag.capability.edit;
  const label = capabilityLabel(tag.capability);
  // Escape closes the menu and returns focus to the tag.
  usePopoverDismiss(open, ref, () => setOpen(false));

  // The menu opens on the current value.
  useEffect(() => {
    if (open) ref.current?.querySelector<HTMLElement>("[aria-checked=true]")?.focus();
  }, [open]);

  const dirty = cellHasChangedField(
    tag.field,
    tag.capability,
    changedFields(editSession, stagedTargetForRow(row)),
  );

  const mark = <StatusMark tone={tag.tone} label={tag.label} />;
  const options = edit?.options ?? tag.capability.enumValues?.map((item) => item.value) ?? [];

  if (!edit || edit.list || !onStageOps || row.readOnlyReason || options.length === 0) {
    return (
      <span className="configured-card__tag" title={row.readOnlyReason}>
        {mark}
      </span>
    );
  }

  async function choose(value: string) {
    setOpen(false);
    ref.current?.querySelector<HTMLElement>("[aria-expanded]")?.focus();

    if (!edit || !onStageOps || value === tag.value) return;
    const op = editOpForCell(row, tag.field, edit.field, edit.operation, value, false);

    if (!op) return;
    setError(null);

    try {
      await Promise.resolve(onStageOps([op]));
    } catch (caught) {
      setError(caught instanceof Error && caught.message ? caught.message : "Could not stage");
    }
  }

  return (
    <span className="configured-card__tag-menu" ref={ref}>
      <button
        type="button"
        className={`configured-card__tag${dirty ? " is-dirty" : ""}`}
        aria-label={`Edit ${label}`}
        aria-description={tag.label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((current) => !current)}
      >
        {mark}
      </button>
      {open && (
        <span
          className="configured-card__move-menu"
          role="menu"
          aria-label={label}
          onKeyDown={(event) => {
            if (moveMenuFocus(event.currentTarget, event.key)) event.preventDefault();
          }}
        >
          {options.map((value) => {
            const option = tag.capability.enumValues?.find((item) => item.value === value);

            return (
              <button
                key={value}
                type="button"
                role="menuitemradio"
                aria-checked={value === tag.value}
                onClick={() => void choose(value)}
              >
                <StatusMark tone={option?.tone} label={enumLabel(value, option?.label)} />
              </button>
            );
          })}
        </span>
      )}
      {error && (
        <span className="configured-card__error" role="alert">
          {error}
        </span>
      )}
    </span>
  );
}
