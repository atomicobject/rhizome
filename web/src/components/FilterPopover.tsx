import { ListFilter } from "lucide-react";
import { useCallback, useRef, useState, type ReactNode } from "react";

import { HeaderTool } from "./ConfiguredViewHeader";
import { usePopoverDismiss } from "./focusManagement";

/** A page's filters behind one header tool, which says how many are on. */
export function FilterPopover({
  label,
  activeCount,
  onClear,
  onClose,
  children,
}: {
  /** Names the group of controls for assistive technology. */
  label: string;
  activeCount: number;
  onClear: () => void;
  /** Runs as the popover closes, for a field that applies when the reader is done with it. */
  onClose?: () => void;
  /** `configured-view__select` labels, one per filter. */
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);

  const close = useCallback(() => {
    setOpen(false);
    onClose?.();
  }, [onClose]);

  usePopoverDismiss(open, root, close);

  return (
    <div className="configured-view__options" ref={root}>
      <HeaderTool
        icon={<ListFilter size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
        label="Filter"
        aria-label={activeCount ? `Filter, ${activeCount} active` : "Filter"}
        aria-expanded={open}
        onClick={() => (open ? close() : setOpen(true))}
      >
        {activeCount > 0 && <span className="configured-view__tool-count">{activeCount}</span>}
      </HeaderTool>
      {open && (
        <div className="configured-view__options-panel" role="group" aria-label={label}>
          <div className="configured-view__options-section">{children}</div>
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
