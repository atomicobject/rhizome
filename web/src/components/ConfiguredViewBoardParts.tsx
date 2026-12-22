import { ArrowRightLeft } from "lucide-react";
import { useEffect, useRef } from "react";

import type { TypeProfile, ViewExecuteRequest, ViewFieldCapability } from "../api/types";
import {
  type BoardColumn,
  type BoardLane,
  boardColumnFieldOptions,
  boardLaneFieldOptions,
  NO_LANES,
} from "./boardLayout";
import { capabilityLabel, GroupValueMark, saysStatus } from "./ConfiguredViewModel";
import { moveMenuFocus } from "./focusManagement";
import { STALE_DAYS } from "./viewProfile";

/** A board card's Move button and its menu of other columns; `m` on a card opens it too. */
export function BoardMoveMenu({
  title,
  open,
  busy,
  targets,
  onOpenChange,
  onChoose,
}: {
  title: string;
  open: boolean;
  busy: boolean;
  targets: Array<{ key: string; label: string }>;
  onOpenChange: (open: boolean) => void;
  onChoose: (key: string) => Promise<void>;
}) {
  const buttonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    window.requestAnimationFrame(() =>
      menuRef.current?.querySelector<HTMLButtonElement>("[role=menuitem]")?.focus(),
    );
  }, [open]);

  const restoreFocus = () => window.requestAnimationFrame(() => buttonRef.current?.focus());

  return (
    <div className="configured-card__move-wrap">
      <button
        ref={buttonRef}
        type="button"
        className="configured-card__move"
        title="Move to another column (M)"
        aria-label={`Move ${title}`}
        aria-haspopup="menu"
        aria-expanded={open}
        disabled={busy}
        onClick={() => onOpenChange(!open)}
      >
        <ArrowRightLeft size={15} aria-hidden />
      </button>
      {open && (
        <div
          className="configured-card__move-menu"
          role="menu"
          aria-label="Move to column"
          ref={menuRef}
          onBlur={(event) => {
            const next = event.relatedTarget;

            if (!(next instanceof Node) || !event.currentTarget.contains(next)) onOpenChange(false);
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              event.preventDefault();
              onOpenChange(false);
              restoreFocus();

              return;
            }

            if (moveMenuFocus(event.currentTarget, event.key)) event.preventDefault();
          }}
        >
          {targets.map((target) => (
            <button
              type="button"
              role="menuitem"
              key={target.key}
              // WebKit otherwise focuses the card and blur unmounts the menu before click.
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => {
                onOpenChange(false);
                void onChoose(target.key).finally(restoreFocus);
              }}
            >
              {target.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** The board's Columns and Lanes pickers (SPEC-0112). */
export function BoardFieldControls({
  capabilities,
  profile,
  columnField,
  laneField,
  onChange,
}: {
  capabilities: ViewFieldCapability[];
  profile: TypeProfile | undefined;
  columnField: string | undefined;
  laneField: string;
  onChange: (patch: ViewExecuteRequest) => void;
}) {
  const columnOptions = boardColumnFieldOptions(profile, capabilities, columnField);
  const laneOptions = boardLaneFieldOptions(profile, capabilities, columnField, laneField);

  const column = columnOptions.find(
    (option) => option.key === columnField || option.canonicalField === columnField,
  );

  const lane = laneOptions.find(
    (option) => option.key === laneField || option.canonicalField === laneField,
  );

  return (
    <>
      <label className="configured-view__select">
        <span>Columns</span>
        <select
          aria-label="Board columns"
          value={column?.key ?? ""}
          disabled={columnOptions.length < 2}
          onChange={(event) => {
            const next = event.target.value;
            // The lane field cannot also be the column field.
            onChange(
              next === lane?.key
                ? { columnField: next, laneField: NO_LANES }
                : { columnField: next },
            );
          }}
        >
          {columnOptions.map((option) => (
            <option key={option.key} value={option.key}>
              {capabilityLabel(option)}
            </option>
          ))}
        </select>
      </label>
      <label className="configured-view__select">
        <span>Lanes</span>
        <select
          aria-label="Board lanes"
          value={lane?.key ?? NO_LANES}
          onChange={(event) => onChange({ laneField: event.target.value })}
        >
          <option value={NO_LANES}>None</option>
          {laneOptions.map((option) => (
            <option key={option.key} value={option.key}>
              {capabilityLabel(option)}
            </option>
          ))}
        </select>
      </label>
    </>
  );
}

type HeaderItem = {
  column: BoardColumn;
  label: string;
  count: number;
  strip: boolean;
  stale: number;
};

/** The columns' heads. An empty column has only its name, on its side. */
export function BoardColumnHeaders({
  items,
  capability,
  profile,
  laned,
}: {
  items: HeaderItem[];
  capability: ViewFieldCapability | undefined;
  profile: TypeProfile | undefined;
  /** With lanes, each lane's strip carries an empty column's name. */
  laned: boolean;
}) {
  return (
    <div className="configured-view__board-head">
      {items.map(({ column, label, count, strip, stale }) => (
        <header
          key={column.key}
          className={`configured-view__board-column-header${strip ? " is-empty" : ""}`}
          title={strip ? `${label}: no records` : undefined}
        >
          {strip && laned ? (
            <span className="sr-only">{label}</span>
          ) : saysStatus(capability, column.tone, profile) ? (
            <GroupValueMark capability={capability} tone={column.tone} label={label} />
          ) : (
            <span className="configured-view__group-label">{label}</span>
          )}
          <span className="configured-view__board-count">{count}</span>
          {stale > 0 && (
            <span
              className="configured-view__board-stale"
              title={`${stale} in progress, unchanged for ${STALE_DAYS} days or more`}
            >
              {stale} quiet {STALE_DAYS}+ days
            </span>
          )}
        </header>
      ))}
    </div>
  );
}

/** A lane names an enum value or a link target; a toned target shows its status mark. */
export function LaneMark({ lane }: { lane: BoardLane }) {
  return lane.tone ? (
    <GroupValueMark capability={undefined} tone={lane.tone} label={lane.label} />
  ) : (
    <span className="configured-view__group-label">{lane.label}</span>
  );
}
