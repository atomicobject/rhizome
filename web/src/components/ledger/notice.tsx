import type { ReactNode } from "react";

/** A read that came back incomplete: what is missing, and a way to try again. */
export function PartialNotice({
  onRetry,
  children,
}: {
  onRetry?: () => void;
  children: ReactNode;
}) {
  return (
    <p role="status" className="rz-partial">
      <svg viewBox="0 0 14 14" aria-hidden="true">
        <path d="M7 1.8 12.9 12H1.1zM7 5.6v3M7 10.3v.1" />
      </svg>
      <span>
        {children}
        {onRetry && (
          <>
            {" "}
            <button type="button" className="rz-text-button" onClick={onRetry}>
              Retry
            </button>
          </>
        )}
      </span>
    </p>
  );
}
