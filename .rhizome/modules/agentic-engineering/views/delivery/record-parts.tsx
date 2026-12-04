// Pieces the spec and effort pages share: the GraphQL ref argument, the decision list with a
// focused item, and a Markdown section folded until asked for, whose links open their notes.
import { createContext, useContext, useMemo, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { MarkdownDocument, type MarkdownLinkTo } from "@rhizome/kit/markdown";
import { decisionHeading } from "./lib/model.mjs";
import { day } from "./parts.tsx";
import "./record.css";

/** The `node(ref:)` argument for a view context ref. */
export const refArg = (ref: object | null) =>
  !ref ? "" : "ref" in ref && typeof ref.ref === "string" ? ref.ref : JSON.stringify(ref);

export type DecisionItem = {
  title: string;
  status?: string | null;
  decided?: string | null;
  question?: string | null;
  why?: string | null;
  supersedes?: string | null;
  by?: { displayName?: string | null } | null;
  ref: { ref: string };
};

/** A record's decisions; `focus` (a decision ref) highlights one and gives it an anchor. */
export function DecisionItems({ items, focus }: { items: DecisionItem[]; focus: string | null }) {
  // Who decided is named on each decision that records it; a missing one is said once.
  const unattributed = items.filter((d) => !d.by?.displayName).length;
  return (
    <>
      {unattributed > 0 && (
        <p className="aed-cap">
          {unattributed === items.length
            ? items.length === 1
              ? "Who decided is not recorded."
              : `None of the ${items.length} records who decided.`
            : `${unattributed} of ${items.length} do not record who decided.`}
        </p>
      )}
      <ul className="aed-rows">
        {items.map((d) => {
          const heading = decisionHeading(d.title);
          const rest = d.title.replace(/^\s*\*\*[^*]+\*\*\s*/, "").trim();
          const status = d.status ?? "accepted";
          return (
            <li
              key={d.ref.ref}
              id={`decision-${d.ref.ref}`}
              className={d.ref.ref === focus ? "aed-hit" : undefined}
            >
              <div className="aed-row-head">
                <strong>{heading}</strong>
                {status !== "accepted" && <span className="aed-tag">{status}</span>}
                {d.decided && (
                  <span className="aed-row-end aed-muted aed-num">{day(d.decided)}</span>
                )}
              </div>
              {rest && rest !== heading && <p className="aed-prose">{rest}</p>}
              <div className="aed-row-meta">
                {d.question && <span>Question: {d.question}</span>}
                {d.by?.displayName && <span>by {d.by.displayName}</span>}
                {d.why && <span>Why: {d.why}</span>}
              </div>
            </li>
          );
        })}
      </ul>
    </>
  );
}

/** The note a record page's Markdown sections were authored in; their links resolve from it. */
export const LinkSource = createContext<string | undefined>(undefined);

type Resolved = Map<string, { notePath: string; kind: "NOTE"; fragment?: string }>;
const NO_LINKS: Resolved = new Map();

/**
 * The internal links in the note at `from` that the host resolved to notes, keyed by the target
 * as authored. Undefined while they load, so links show as plain labels rather than unresolved.
 */
function useLinkResolver(from: string | undefined) {
  const read = useQuery({
    queryKey: ["agentic-engineering", "note-links", from],
    enabled: !!from,
    queryFn: async (): Promise<Resolved> => {
      const response = await fetch(`/api/v1/files/view?path=${encodeURIComponent(from ?? "")}`);
      const data = response.ok ? await response.json() : null;
      const out: Resolved = new Map();
      for (const l of [...(data?.links ?? []), ...(data?.linkDefinitions ?? [])])
        if (l?.text && l.resolvedNotePath)
          out.set(l.text, {
            notePath: l.resolvedNotePath,
            kind: "NOTE",
            ...(l.anchor ? { fragment: l.anchor } : {}),
          });
      return out;
    },
  });
  const links = read.data ?? (read.isError ? NO_LINKS : undefined);
  return useMemo(
    () =>
      links &&
      ((target: string, url?: string): MarkdownLinkTo | undefined => {
        const hit = (url !== undefined && links.get(url)) || links.get(target);
        return hit ? { node: hit } : undefined;
      }),
    [links],
  );
}

/** A section's Markdown body, without its heading; `from` overrides the page's link source. */
export function MarkdownBody({ source, from }: { source: string; from?: string }) {
  const page = useContext(LinkSource);
  const resolveLink = useLinkResolver(from ?? page);
  return (
    <MarkdownDocument className="aed-prose" source={source} resolveLink={resolveLink} skipTitle />
  );
}

/** A Markdown section folded behind its heading. */
export function Fold({
  id,
  title,
  body,
  from,
  note,
  open,
  onToggle,
  children,
}: {
  id?: string;
  title: string;
  body?: string | null;
  /** The note `body` was authored in, when not the page's own. */
  from?: string;
  note?: ReactNode;
  open?: boolean;
  onToggle?: (open: boolean) => void;
  children?: ReactNode;
}) {
  if (!body && !children) return null;
  return (
    <details
      id={id}
      className="aed-fold"
      open={open}
      onToggle={(e) => onToggle?.((e.target as HTMLDetailsElement).open)}
    >
      <summary>
        {title}
        {note && <span className="aed-muted"> {note}</span>}
      </summary>
      <div className="aed-fold-body">{children ?? <MarkdownBody source={body!} from={from} />}</div>
    </details>
  );
}
