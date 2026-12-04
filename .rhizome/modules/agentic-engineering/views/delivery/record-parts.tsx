// Pieces the spec and effort pages share: the GraphQL ref argument, the decision list with a
// focused item, and a Markdown section folded until asked for.
import type { ReactNode } from "react";
import { MarkdownDocument } from "@rhizome/kit/markdown";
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
  return (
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
              {d.decided && <span className="aed-row-end aed-muted aed-num">{day(d.decided)}</span>}
            </div>
            {rest && rest !== heading && <p className="aed-prose">{rest}</p>}
            <div className="aed-row-meta">
              {d.question && <span>Question: {d.question}</span>}
              <span>
                {d.by?.displayName ? `by ${d.by.displayName}` : "who decided is not recorded"}
              </span>
              {d.why && <span>Why: {d.why}</span>}
            </div>
          </li>
        );
      })}
    </ul>
  );
}

/** A section's Markdown body, without its heading. */
export const MarkdownBody = ({ source }: { source: string }) => (
  <MarkdownDocument className="aed-prose" source={source} skipTitle />
);

/** A Markdown section folded behind its heading. */
export function Fold({
  id,
  title,
  body,
  note,
  open,
  onToggle,
  children,
}: {
  id?: string;
  title: string;
  body?: string | null;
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
      <div className="aed-fold-body">{children ?? <MarkdownBody source={body!} />}</div>
    </details>
  );
}
