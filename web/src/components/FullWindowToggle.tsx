import { Maximize2, Minimize2 } from "lucide-react";

import { setFullWindow, useFullWindow } from "../views/fullWindow";

/**
 * Gives the custom view on screen the whole window, or returns it (SPEC-0145
 * US11). The tab row shows it while the active tab shows a custom view; the
 * shell floats it over the view while the view has the window.
 */
export function FullWindowToggle({ className }: { className: string }) {
  const full = useFullWindow();
  const label = full ? "Exit full window" : "Full window";
  const Icon = full ? Minimize2 : Maximize2;

  return (
    <button
      type="button"
      className={className}
      aria-pressed={full}
      aria-label={label}
      aria-keyshortcuts={full ? "Escape" : undefined}
      title={full ? `${label} (Esc)` : label}
      onClick={() => setFullWindow(!full)}
    >
      <Icon aria-hidden="true" />
    </button>
  );
}
