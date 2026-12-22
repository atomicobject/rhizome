import { MarkGlyph, type MarkFill } from "./ledger/marks";

export type StatusTone = "neutral" | "info" | "progress" | "success" | "warning" | "risk" | "muted";

type Props = {
  tone?: string;
  label: string;
};

export function StatusMark({ tone, label }: Props) {
  return (
    <span className={`status-mark status-mark--${statusWordTone(label, tone)}`}>
      <StatusIcon tone={statusWordTone(label, tone)} />
      <span className="status-mark__label">{label}</span>
    </span>
  );
}

/** A clean validation result; lifecycle success keeps its filled dot. */
export function ValidationCheck({ label }: { label: string }) {
  return (
    <span
      className="status-mark"
      style={{ display: "inline-flex", alignItems: "center", gap: 6, fontWeight: "inherit" }}
    >
      <svg
        aria-hidden="true"
        viewBox="0 0 16 16"
        width="16"
        height="16"
        fill="none"
        stroke="var(--success)"
        strokeWidth="1.25"
        style={{ flexShrink: 0 }}
      >
        <circle cx="8" cy="8" r="6.75" />
        <path d="m4.5 8 2.25 2.25 4.75-4.75" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
      <span className="status-mark__label">{label}</span>
    </span>
  );
}

export function normalizeStatusTone(tone: string | undefined): StatusTone {
  switch (tone) {
    case "info":
    case "progress":
    case "success":
    case "warning":
    case "risk":
    case "muted":
      return tone;
    default:
      return "neutral";
  }
}

/** Status words keep one mark across schema tones and lifecycle positions. */
export function statusWordTone(word: string, fallback?: string): StatusTone {
  switch (word.trim().toLowerCase()) {
    case "active":
    case "in progress":
      return "progress";
    case "complete":
    case "completed":
    case "done":
    case "satisfied":
    case "success":
      return "success";
    case "unsaved":
    case "unsaved changes":
      return "warning";
    case "failed":
    case "failure":
    case "risk":
    case "blocked":
      return "risk";
    case "draft":
    case "planned":
    case "proposed":
      return "neutral";
    case "archived":
    case "dropped":
    case "cancelled":
      return "muted";
    default:
      return fallback === "danger" ? "risk" : normalizeStatusTone(fallback);
  }
}

const TONE_MARK: Record<Exclude<StatusTone, "warning" | "risk">, [MarkFill, color: string]> = {
  neutral: ["ring", "var(--text-faint)"],
  info: ["half", "var(--info)"],
  progress: ["half", "var(--info)"],
  success: ["done", "var(--text-muted)"],
  muted: ["dashed", "var(--text-faint)"],
};

/**
 * A status as a mark (DESIGN.md, Status Marks), drawn as the Ledger draws its
 * own: a ring, a blue half disc in progress, a quiet check when done, and a
 * dashed ring when muted. The two that need a look have a drawing of their
 * own: a gold triangle, and a red disc with an exclamation cut out, never the
 * brand diamond.
 */
export function StatusIcon({ tone }: { tone: StatusTone }) {
  if (tone !== "warning" && tone !== "risk") {
    const [fill, color] = TONE_MARK[tone];

    return <MarkGlyph fill={fill} color={color} />;
  }

  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 14 14"
      width="14"
      height="14"
      fill="currentColor"
      style={{ color: tone === "risk" ? "var(--accent)" : "var(--warning-ink)", flexShrink: 0 }}
    >
      {tone === "risk" ? (
        <path
          transform="translate(1 1)"
          fillRule="evenodd"
          d="M6 0a6 6 0 1 0 0 12A6 6 0 0 0 6 0ZM5.25 2.5h1.5v4.75h-1.5ZM5.25 8.25h1.5v1.5h-1.5Z"
        />
      ) : (
        <path d="M7 1.8 12.6 12H1.4Z" />
      )}
    </svg>
  );
}
