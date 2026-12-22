import { useCallback, useEffect, useRef } from "react";

import type { OntologyTypeSummary } from "../../api/types";
import { FilterPopover } from "../FilterPopover";
import { normalizeSearchFilters, type SearchFilters } from "../searchState";

/** Which notes a search reads: one type, one folder, or both. The server applies them. */
export function SearchFilter({
  filters,
  types = [],
  onChange,
  onClear,
  accepts = () => true,
}: {
  filters: SearchFilters;
  /** The note types to choose from; without any there is no type filter. */
  types?: readonly OntologyTypeSummary[];
  onChange: (filters: SearchFilters) => void;
  onClear?: () => void;
  /** Turns down a folder that would leave the page nothing to list; the field then goes back. */
  accepts?: (filters: SearchFilters) => boolean;
}) {
  const folder = filters.folder ?? "";
  const input = useRef<HTMLInputElement>(null);

  // The field follows the filter, which can also be reset from outside it.
  useEffect(() => {
    if (input.current) input.current.value = folder;
  }, [folder]);

  const applyFolder = useCallback(() => {
    if (!input.current) return;
    const next = { ...filters, folder: input.current.value };
    const normalized = normalizeSearchFilters(next);

    if ((normalized.folder ?? "") === folder) return;

    if (accepts(normalized)) onChange(next);
    else input.current.value = folder;
  }, [accepts, filters, folder, onChange]);

  return (
    <FilterPopover
      label="Search filters"
      activeCount={onClear ? Number(Boolean(filters.noteType)) + Number(Boolean(folder)) : 0}
      onClear={() => onClear?.()}
      onClose={applyFolder}
    >
      {types.length > 0 && (
        <label className="configured-view__select">
          <span>Type</span>
          <select
            aria-label="Search note type"
            value={filters.noteType ?? ""}
            onChange={(event) => onChange({ ...filters, noteType: event.target.value || null })}
          >
            <option value="">Any type</option>
            {types.map((type) => (
              <option key={type.name} value={type.name}>
                {type.label || type.name}
              </option>
            ))}
          </select>
        </label>
      )}
      <label className="configured-view__select">
        <span>Folder</span>
        <input
          aria-label="Search folder"
          placeholder="Anywhere"
          ref={input}
          defaultValue={folder}
          onKeyDown={(event) => {
            if (event.key === "Enter") applyFolder();
          }}
          // Escape closes the popover, and closing applies the field; so put it back first.
          onKeyDownCapture={(event) => {
            if (event.key === "Escape") event.currentTarget.value = folder;
          }}
          onBlur={applyFolder}
        />
      </label>
    </FilterPopover>
  );
}
