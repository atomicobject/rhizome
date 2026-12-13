// The Briefings' guide layout (the approved "short guide" comps): a reading
// lead, sections of icon rows with one action each, and a side column. Styling
// lives in briefing-guide.css.
//
// - Guide: the two columns, the main one about 63% wide.
// - Reading: the lead heading, one paragraph, and its actions.
// - Act: a teal action, optionally with a trailing icon.
// - GuideRows, GuideRow: rows with a leading icon, a name, a detail line, and
//   an action or figure on the right.
// - Seg: a two-way segmented switch.
// - Glyph: a Lucide icon at the comps' stroke.
// - StageBars: one bar per lifecycle value, colored by stage.
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

export function Glyph({ icon: Icon, size = 16 }: { icon: LucideIcon; size?: number }) {
  return <Icon size={size} strokeWidth={1.5} absoluteStrokeWidth aria-hidden="true" />;
}

export function Guide({
  main,
  side,
  className,
}: {
  main: ReactNode;
  side: ReactNode;
  className?: string;
}) {
  return (
    <div className={className ? `gv-guide ${className}` : "gv-guide"}>
      <div className="gv-guide-main">{main}</div>
      <div className="gv-guide-side">{side}</div>
    </div>
  );
}

export function Reading({
  title,
  children,
  actions,
}: {
  title: ReactNode;
  children?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="gv-reading">
      <h2>{title}</h2>
      {children && <p>{children}</p>}
      {actions && <div className="gv-actions">{actions}</div>}
    </div>
  );
}

export function Act({
  children,
  icon,
  onClick,
  expanded,
  label,
}: {
  children: ReactNode;
  icon?: LucideIcon;
  onClick: () => void;
  expanded?: boolean;
  label?: string;
}) {
  return (
    <button
      type="button"
      className="gv-act"
      onClick={onClick}
      aria-expanded={expanded}
      aria-label={label}
    >
      {children}
      {icon && <Glyph icon={icon} size={14} />}
    </button>
  );
}

export function GuideRows({ children }: { children: ReactNode }) {
  return <ul className="gv-rows">{children}</ul>;
}

export function GuideRow({
  icon,
  tone,
  title,
  detail,
  edge,
  className,
  children,
}: {
  icon?: ReactNode;
  tone?: "warning" | "active" | "risk";
  title: ReactNode;
  detail?: ReactNode;
  edge?: ReactNode;
  className?: string;
  /** Content under the row, such as the records a folded row reveals. */
  children?: ReactNode;
}) {
  return (
    <li className={className ? `gv-row ${className}` : "gv-row"}>
      {icon && (
        <span className="gv-row-sym" data-tone={tone}>
          {icon}
        </span>
      )}
      <div className="gv-row-main">
        <div className="gv-row-name">{title}</div>
        {detail && <div className="gv-row-detail">{detail}</div>}
        {children}
      </div>
      {edge && <div className="gv-row-edge">{edge}</div>}
    </li>
  );
}

export function Seg<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: readonly { value: T; label: string }[];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <span className="gv-seg" role="group" aria-label={label}>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
        >
          {option.label}
        </button>
      ))}
    </span>
  );
}

export type StageBar = {
  key: string;
  label: string;
  count: number;
  stage: "active" | "done" | "other";
};

export function StageBars({ bars }: { bars: readonly StageBar[] }) {
  const most = Math.max(1, ...bars.map((bar) => bar.count));

  return (
    <ul className="gv-stagebars">
      {bars.map((bar) => (
        <li key={bar.key} className="gv-stagebar">
          <span>{bar.label}</span>
          <span className="gv-stagebar-track" aria-hidden="true">
            {/* The longest bar fills three quarters, so the track stays visible. */}
            <i data-stage={bar.stage} style={{ width: `${(bar.count / most) * 75}%` }} />
          </span>
          <span className="gv-num">{bar.count}</span>
        </li>
      ))}
    </ul>
  );
}
