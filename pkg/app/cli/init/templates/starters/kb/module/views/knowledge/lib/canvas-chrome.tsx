// Shared floating canvas chrome for KB spatial views: top-left breadcrumb trail,
// bottom-right zoom control ([−] [level name] [+] [fit]), and bottom-left dismissible hint.
import { useState } from "react";
import { Minus, Plus, X } from "lucide-react";
import "./canvas-chrome.css";

export const CANVAS_HINT_TEXT =
  "Scroll or drag to pan · pinch or Shift+scroll to zoom · click to open · Esc to step out · 0 to fit";

export const CANVAS_HINT_KEY = "rhizome.kb.canvas-hint.dismissed";

export type ZoomControlProps = {
  /** Semantic level name: "Areas" / area title in Boards, visible span in Strata, etc. */
  level: string;
  onZoomIn: () => void;
  onZoomOut: () => void;
  onFit: () => void;
  canZoomIn?: boolean;
  canZoomOut?: boolean;
};

/** Bottom-right zoom control: `[−] [level name] [+] [fit]`. */
export function ZoomControl({
  level,
  onZoomIn,
  onZoomOut,
  onFit,
  canZoomIn,
  canZoomOut,
}: ZoomControlProps) {
  return (
    <div
      className="kb-chrome kb-zoom"
      role="group"
      aria-label="Zoom controls"
      data-camera-ignore="pointer"
    >
      <button
        type="button"
        className="kb-zoom-btn"
        aria-label="Zoom out"
        title="Zoom out (−)"
        disabled={canZoomOut === false}
        onClick={onZoomOut}
      >
        <Minus size={14} aria-hidden="true" />
      </button>
      <span className="kb-zoom-level" title={level}>
        {level}
      </span>
      <button
        type="button"
        className="kb-zoom-btn"
        aria-label="Zoom in"
        title="Zoom in (+)"
        disabled={canZoomIn === false}
        onClick={onZoomIn}
      >
        <Plus size={14} aria-hidden="true" />
      </button>
      <button
        type="button"
        className="kb-zoom-btn kb-zoom-fit"
        aria-label="Fit view"
        title="Fit view (0)"
        onClick={onFit}
      >
        Fit
      </button>
    </div>
  );
}

function readDismissed(key: string): boolean {
  try {
    return localStorage.getItem(key) === "1";
  } catch {
    return false;
  }
}

function writeDismissed(key: string): void {
  try {
    localStorage.setItem(key, "1");
  } catch {
    // Storage may be unavailable in private windows or sandboxed frames.
  }
}

export type CanvasHintProps = {
  storageKey?: string;
};

/** Bottom-left dismissible interaction hint, remembered in localStorage. */
export function CanvasHint({ storageKey = CANVAS_HINT_KEY }: CanvasHintProps) {
  const [dismissed, setDismissed] = useState(() => readDismissed(storageKey));

  if (dismissed) return null;

  return (
    <div className="kb-chrome kb-hint" role="note" data-camera-ignore="pointer">
      <span className="kb-hint-text">{CANVAS_HINT_TEXT}</span>
      <button
        type="button"
        className="kb-hint-close"
        aria-label="Dismiss hint"
        title="Dismiss"
        onClick={() => {
          setDismissed(true);
          writeDismissed(storageKey);
        }}
      >
        <X size={13} aria-hidden="true" />
      </button>
    </div>
  );
}

export type CrumbItem = {
  key?: string;
  label: string;
  onClick?: () => void;
};

export type CrumbsProps = {
  items: CrumbItem[];
  label?: string;
};

/** Top-left breadcrumb trail showing the zoom path. Clicking a crumb flies there. */
export function Crumbs({ items, label = "Zoom path" }: CrumbsProps) {
  if (!items.length) return null;
  const last = items.length - 1;

  return (
    <nav className="kb-chrome kb-crumbs" aria-label={label} data-camera-ignore="pointer">
      <ol>
        {items.map((item, i) => (
          <li key={item.key ?? `${i}:${item.label}`}>
            {i < last && item.onClick ? (
              <button type="button" onClick={item.onClick}>
                {item.label}
              </button>
            ) : (
              <span aria-current="location">{item.label}</span>
            )}
          </li>
        ))}
      </ol>
    </nav>
  );
}
