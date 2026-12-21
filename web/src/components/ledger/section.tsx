// A block of a page, its data states, and its count. The host and the kit draw
// the same one (ledger.css), so a section reads the same in either.
import { clsx } from "clsx";
import { createContext, useContext, useId, type ReactNode } from "react";

import { isString } from "../../api/parse";

/** Inside a leaf a section sits under the record's own h2, so its heading is an h3. */
export const InLeaf = createContext(false);

/** A block's data state: loading, failed with a retry, or ready. */
export type SectionStatus =
  | { status: "loading" }
  | { status: "error"; error: Error; retry: () => void }
  | { status: "ready" };

type QueryLike = { isPending: boolean; error: Error | null; refetch: () => void };

/**
 * One state for a block from the queries it reads: failed when any failed
 * (retry refetches each failed query), loading while any is pending.
 */
export function sectionStatus(...queries: QueryLike[]): SectionStatus {
  const failed = queries.filter((query) => query.error);

  if (failed.length)
    return {
      status: "error",
      error: failed[0].error ?? new Error("Request failed"),
      retry: () => {
        for (const query of failed) query.refetch();
      },
    };

  return queries.some((query) => query.isPending) ? { status: "loading" } : { status: "ready" };
}

/**
 * A block of a page: a label-style heading with an optional mono count and
 * controls, a caption, and a body. The heading paints at once; the body shows
 * a delayed loading line, a failure with retry, or a one-line `empty` state in
 * its place. Pass `children` as a function to build it only once ready.
 */
export function Section({
  title,
  count,
  caption,
  info,
  controls,
  status,
  what,
  empty,
  className,
  children,
}: {
  title: ReactNode;
  count?: ReactNode;
  caption?: ReactNode;
  /**
   * What the block shows, for a reader new to it: an info mark beside the
   * title that shows it on hover and names it to assistive technology,
   * instead of a caption line every visit. Use display: "title" for descriptive
   * help that belongs on the heading without a separate icon.
   */
  info?: string | { text: string; display: "title" };
  controls?: ReactNode;
  status?: SectionStatus;
  /** Names the data in state lines: "Loading {what}…". */
  what?: string;
  /** When set, the body is this one quiet line instead of `children`. */
  empty?: ReactNode;
  className?: string;
  children?: ReactNode | (() => ReactNode);
}) {
  const id = useId();
  const infoId = useId();
  const help = isString(info) ? info : info?.text;
  const showInfo = isString(info);
  const Heading = useContext(InLeaf) ? "h3" : "h2";

  return (
    <section
      className={clsx("rz-section", className)}
      aria-labelledby={id}
      aria-describedby={info ? infoId : undefined}
    >
      <Heading className="rz-section-head" title={!showInfo ? help : undefined}>
        <span id={id}>{title}</span>
        {count !== undefined && count !== null && <Count>{count}</Count>}
        {showInfo && (
          <span className="rz-info" title={help}>
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <circle cx="8" cy="8" r="6.25" fill="none" stroke="currentColor" strokeWidth="1.25" />
              <path
                d="M8 7.2v3.8M8 5.1v.1"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
              />
            </svg>
          </span>
        )}
        {controls && <span className="rz-section-controls">{controls}</span>}
      </Heading>
      {/* Outside the heading, so the heading's name stays its title. */}
      {help && (
        <span id={infoId} className="sr-only">
          {help}
        </span>
      )}
      {caption && <p className="rz-caption">{caption}</p>}
      <SectionBody status={status} what={what} empty={empty}>
        {children}
      </SectionBody>
    </section>
  );
}

/**
 * A Section's body states on their own: a delayed loading line, a failure
 * with retry, a one-line empty state, or the content. Use inside a Section
 * whose controls need loaded data.
 */
export function SectionBody({
  status,
  what = "this section",
  empty,
  children,
}: {
  status?: SectionStatus;
  what?: string;
  empty?: ReactNode;
  children?: ReactNode | (() => ReactNode);
}) {
  if (status?.status === "loading")
    return (
      <p className="rz-loading" role="status">
        Loading {what}…
      </p>
    );

  if (status?.status === "error")
    return (
      <p className="rz-failure" role="alert">
        Could not load {what}: {status.error.message}{" "}
        <button type="button" className="rz-text-button" onClick={status.retry}>
          Retry
        </button>
      </p>
    );

  if (empty !== undefined && empty !== null && empty !== false)
    return <p className="rz-quiet">{empty}</p>;

  // oxlint-disable-next-line anti-slop/no-runtime-typeof -- React offers no other way to tell a render function from nodes.
  return <>{typeof children === "function" ? children() : children}</>;
}

/** A count: unboxed mono numerals. A `risk` count is red ink; say what it counts beside it. */
export function Count({
  children,
  tone,
  className,
}: {
  children: ReactNode;
  tone?: "risk";
  className?: string;
}) {
  return (
    <span className={clsx("rz-count", className)} data-tone={tone}>
      {children}
    </span>
  );
}
