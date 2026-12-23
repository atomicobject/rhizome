import { useEffect, useRef, useState } from "react";
import { useBackgroundActivities, type BackgroundActivity } from "./backgroundActivity";
import { IndexingMeter } from "./IndexingCover";
import { useIndexProgress } from "../query/indexProgress";
import "./activityIndicator.css";

function formatSummary(activities: readonly BackgroundActivity[]): string {
  if (activities.length === 1) {
    const [only] = activities;

    return only.detail ? `${only.title} · ${only.detail}` : only.title;
  }

  return `${activities.length} background processes running`;
}

function ActivityPopover({
  activities,
  fixed = false,
}: {
  activities: readonly BackgroundActivity[];
  fixed?: boolean;
}) {
  const progress = useIndexProgress();
  const indexing = progress?.state === "running" ? progress : null;

  return (
    <div
      className={`activity-indicator__popover${fixed ? " activity-indicator__popover--fixed" : ""}`}
      role="status"
      aria-live="polite"
      aria-label="Active background processes"
      data-testid="activity-popover"
    >
      <div className="activity-indicator__header">
        <span className="activity-indicator__heading">Background activity</span>
        <span className="activity-indicator__count">{activities.length}</span>
      </div>
      <ul className="activity-indicator__list">
        {activities.map((item) => (
          <li className="activity-indicator__item" key={item.id}>
            <span className="activity-indicator__spinner" aria-hidden="true" />
            <div className="activity-indicator__copy">
              <span className="activity-indicator__title">{item.title}</span>
              {item.detail ? (
                <span className="activity-indicator__detail">{item.detail}</span>
              ) : null}
              {item.source === "index" && indexing ? <IndexingMeter progress={indexing} /> : null}
            </div>
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * Top-bar activity indicator for the browser header. Appears only when
 * non-blocking background processes (indexing or starter setup
 * activity) are active. Hovering shows the list of active processes; clicking
 * pins the popover open until dismissed.
 */
export function ActivityIndicator() {
  const activities = useBackgroundActivities();
  const [hovered, setHovered] = useState(false);
  const [pinned, setPinned] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  const open = (pinned || hovered) && activities.length > 0;

  useEffect(() => {
    if (!open) return;

    // Escape closes a hovered list too; it reopens on the next pointer entry.
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setPinned(false);
        setHovered(false);
      }
    };

    const onPointerDown = (event: MouseEvent) => {
      if (event.target instanceof Node && !wrapRef.current?.contains(event.target)) {
        setPinned(false);
      }
    };

    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("mousedown", onPointerDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("mousedown", onPointerDown);
    };
  }, [open]);

  useEffect(() => {
    if (activities.length === 0) {
      setPinned(false);
      setHovered(false);
    }
  }, [activities.length]);

  if (activities.length === 0) return null;

  const summary = formatSummary(activities);

  return (
    <div
      ref={wrapRef}
      className="activity-indicator"
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
    >
      <button
        type="button"
        className="activity-indicator__trigger"
        data-testid="activity-indicator"
        aria-label={summary}
        aria-expanded={open}
        aria-haspopup="dialog"
        title={summary}
        onClick={() => setPinned((current) => !current)}
      >
        <span className="activity-indicator__spinner" aria-hidden="true" />
        <span className="activity-indicator__label">
          {activities.length === 1 ? activities[0].title : `${activities.length} active`}
        </span>
      </button>
      {open ? <ActivityPopover activities={activities} /> : null}
    </div>
  );
}

/**
 * Floating top-right popover for Rhizome Desktop, toggled when the user clicks
 * the activity indicator in the native Desktop toolbar. Renders with fixed
 * positioning so it never shifts page layout.
 */
export function DesktopActivityPopover({ open, onClose }: { open: boolean; onClose: () => void }) {
  const activities = useBackgroundActivities();
  const wrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };

    const onPointerDown = (event: MouseEvent) => {
      if (event.target instanceof Node && !wrapRef.current?.contains(event.target)) {
        onClose();
      }
    };

    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("mousedown", onPointerDown);

    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("mousedown", onPointerDown);
    };
  }, [open, onClose]);

  useEffect(() => {
    if (open && activities.length === 0) onClose();
  }, [open, activities.length, onClose]);

  if (!open || activities.length === 0) return null;

  return (
    <div ref={wrapRef} className="activity-indicator__desktop-anchor">
      <ActivityPopover activities={activities} fixed />
    </div>
  );
}
