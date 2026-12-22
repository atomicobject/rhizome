import type { ValidateEnvelope, ValidationDiagnostic } from "../../api/types";
import { FilterPopover } from "../FilterPopover";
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
  return (
    <FilterPopover label="Problem filters" activeCount={activeCount} onClear={onClear}>
      <label className="configured-view__select">
        <span>Check</span>
        <select aria-label="Check" value={check} onChange={(event) => onCheck(event.target.value)}>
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
                {!row.nested && row.variantLabel ? ` · ${row.variantLabel}` : ""} ({row.count})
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
    </FilterPopover>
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
