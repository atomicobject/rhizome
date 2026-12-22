/**
 * Truncates in the middle so an identifier keeps its distinguishing end:
 * the head shrinks behind an ellipsis while the last `tail` characters stay.
 */
export function MiddleTruncate({
  text,
  title = text,
  tail = 20,
  className = "",
}: {
  text: string;
  /** What a tooltip says, when that is more than the text. */
  title?: string;
  tail?: number;
  className?: string;
}) {
  const cut = Math.max(0, text.length - tail);

  return (
    <span className={`middle-truncate ${className}`.trim()} title={title}>
      <span className="middle-truncate__head">{text.slice(0, cut)}</span>
      <span className="middle-truncate__tail">{text.slice(cut)}</span>
    </span>
  );
}
