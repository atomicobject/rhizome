import { ListFilter } from "lucide-react";
import { useRef, useState } from "react";

import type { ValidateEnvelope, ValidationDiagnostic } from "../../api/types";
import { HeaderTool } from "../ConfiguredViewHeader";
import { usePopoverDismiss } from "../focusManagement";
import type { DiagnosticFilters } from "../useValidationDiagnostics";
import type { KindRow } from "./issueKinds";
import { checkLabel } from "./issueLabels";

const REPAIRS = [
  ["any", "Any"],
  ["applicable", "Fixable here"],
  ["inapplicable", "Not fixable here"],
] as const;

export const repairLabel = (value: DiagnosticFilters["repairAvailability"]) =>
  REPAIRS.find(([option]) => option === value)?.[1] ?? "";

/** The server-side filters behind one header tool: check, kind with its cases, and repair. */
export function ProblemsFilter({
  activeCount,
  checks,
  check,
  onCheck,
  kinds,
  kindKey,
  onKind,
  repair,
  onRepair,
  onClear,
}: {
  activeCount: number;
  checks: readonly string[];
  check: string;
  onCheck: (check: string) => void;
  /** Left out on a page that already lists the kinds. */
  kinds?: readonly KindRow[];
  kindKey: string;
  onKind: (row: KindRow) => void;
  repair: DiagnosticFilters["repairAvailability"];
  onRepair: (repair: DiagnosticFilters["repairAvailability"]) => void;
  onClear: () => void;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);

  usePopoverDismiss(open, root, () => setOpen(false));

  return (
    <div className="configured-view__options" ref={root}>
      <HeaderTool
        icon={<ListFilter size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
        label="Filter"
        aria-label={activeCount ? `Filter, ${activeCount} active` : "Filter"}
        aria-expanded={open}
        onClick={() => setOpen((current) => !current)}
      >
        {activeCount > 0 && <span className="configured-view__tool-count">{activeCount}</span>}
      </HeaderTool>
      {open && (
        <div className="configured-view__options-panel" role="group" aria-label="Problem filters">
          <div className="configured-view__options-section">
            <label className="configured-view__select">
              <span>Check</span>
              <select
                aria-label="Check"
                value={check}
                onChange={(event) => onCheck(event.target.value)}
              >
                <option value="">All checks</option>
                {checks.map((option) => (
                  <option key={option} value={option}>
                    {checkLabel(option)}
                  </option>
                ))}
              </select>
            </label>
            {kinds && (
              <label className="configured-view__select">
                <span>Kind</span>
                <select
                  aria-label="Issue kind"
                  value={kindKey}
                  onChange={(event) => {
                    const row = kinds.find((candidate) => candidate.key === event.target.value);

                    if (row) onKind(row);
                  }}
                >
                  {kinds.map((row) => (
                    <option key={row.key} value={row.key}>
                      {/* Native options drop padding, so an em space indents variants. */}
                      {row.nested ? ` ${row.label}` : row.label}
                      {!row.nested && row.variantLabel ? ` · ${row.variantLabel}` : ""} ({row.count}
                      )
                    </option>
                  ))}
                </select>
              </label>
            )}
            <label className="configured-view__select">
              <span>Repair</span>
              <select
                aria-label="Repair"
                value={repair}
                onChange={(event) => {
                  const option = REPAIRS.find(([value]) => value === event.target.value);

                  if (option) onRepair(option[0]);
                }}
              >
                {REPAIRS.map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </select>
            </label>
          </div>
          {activeCount > 0 && (
            <div className="configured-view__options-actions">
              <button type="button" className="configured-view__tool-button" onClick={onClear}>
                Reset filters
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function availableChecks(
  envelope: ValidateEnvelope | null,
  diagnostics: ValidationDiagnostic[],
) {
  return [
    ...new Set([
      ...(envelope?.snapshot?.checks ?? [])
        .filter((check) => check.outcome !== "not_applicable")
        .map((check) => check.check),
      ...diagnostics.map((item) => item.check),
    ]),
  ].sort();
}
