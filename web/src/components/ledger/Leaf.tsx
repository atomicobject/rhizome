import { clsx } from "clsx";
import { useId, type MouseEvent, type ReactNode } from "react";

import type { ChatMode } from "../../lib/customViewMessages";
import { RequestButton } from "../chat/RequestButton";
import { PartialNotice } from "./notice";
import { InLeaf, SectionBody, type SectionStatus } from "./section";

/** One labelled value. A blank value drops the fact, so list every field and let the record decide. */
export type LeafFact = {
  /** Names a value that can be edited, so its editor stays with it when the facts around it change. */
  id?: string;
  label: ReactNode;
  value: ReactNode;
  count?: number;
};

export type LeafProps = {
  /** A picture over the record, from edge to edge, such as a map with the record marked on it. */
  cover?: ReactNode;
  /** What the record is, in one quiet line: a type dot, its type, its id. */
  kind?: ReactNode;
  /** The end of that line, such as "Changed Dec 17". */
  aside?: ReactNode;
  title: ReactNode;
  /** The title is a sentence, such as a question or an action item, not a note's name. */
  sentence?: boolean;
  /** The record's own summary, one or two sentences. */
  lead?: ReactNode;
  facts?: readonly LeafFact[];
  /** The record's own reads, from `sectionStatus(...)`; the title shows meanwhile. */
  status?: SectionStatus;
  /** Names the record in state lines: "Loading {what}…". */
  what?: string;
  /** Set when part of the record could not be read; says which. */
  partial?: ReactNode;
  onRetry?: () => void;
  /** `LeafAction`s, then `Ask` at the far end. */
  actions?: ReactNode;
  className?: string;
  /** What chat reads when someone attaches the record, from `citeTarget(...)`. */
  "data-rhizome-cite"?: string;
  /** `Section`s. */
  children?: ReactNode;
};

/** A fact with no value, which is left out. */
export const isBlank = (value: ReactNode) =>
  value === undefined ||
  value === null ||
  value === false ||
  value === "" ||
  (Array.isArray(value) && value.length === 0);

/** The open record: what it is, its title, its lead, its facts, then its sections, over its actions. */
export function Leaf({
  cover,
  kind,
  aside,
  title,
  sentence = false,
  lead,
  facts = [],
  status,
  what = "this record",
  partial,
  onRetry,
  actions,
  className,
  children,
  "data-rhizome-cite": cite,
}: LeafProps) {
  const id = useId();
  const shown = facts.filter((fact) => !isBlank(fact.value));

  return (
    <article className={clsx("rz-leaf", className)} aria-labelledby={id} data-rhizome-cite={cite}>
      <div className="rz-leaf-scroll">
        {cover && <div className="rz-leaf-cover">{cover}</div>}
        <div className="rz-leaf-body">
          {(kind || aside) && (
            <div className="rz-leaf-kind">
              <span className="rz-leaf-kind-name">{kind}</span>
              {aside && <span>{aside}</span>}
            </div>
          )}
          <h2 id={id} className="rz-leaf-title" data-sentence={sentence || undefined}>
            {title}
          </h2>
          {partial && <PartialNotice onRetry={onRetry}>{partial}</PartialNotice>}
          <SectionBody status={status} what={what}>
            {lead && <div className="rz-leaf-lead">{lead}</div>}
            {shown.length > 0 && (
              <dl className="rz-leaf-facts">
                {shown.map(({ id: fact, label, value, count }, index) => (
                  <div key={fact ?? index}>
                    <dt>
                      {label}
                      {count !== undefined && count > 1 && <span> {count}</span>}
                    </dt>
                    <dd>{value}</dd>
                  </div>
                ))}
              </dl>
            )}
            <InLeaf value={true}>{children}</InLeaf>
          </SectionBody>
        </div>
      </div>
      {actions && <div className="rz-leaf-foot">{actions}</div>}
    </article>
  );
}

/** A line in a leaf: a mark, a record or a sentence, a quiet note at the end, and one line under it. */
export function LeafItem({
  mark,
  note,
  detail,
  children,
}: {
  mark?: ReactNode;
  note?: ReactNode;
  detail?: ReactNode;
  children: ReactNode;
}) {
  return (
    <li className="rz-leaf-item" data-mark={mark !== undefined || undefined}>
      {mark}
      <div>
        {children}
        {detail && <div className="rz-leaf-item-detail">{detail}</div>}
      </div>
      {note && <span className="rz-leaf-item-note">{note}</span>}
    </li>
  );
}

function KeyHint({ shortcut }: { shortcut: string }) {
  return <kbd aria-hidden="true">{shortcut === "Enter" ? "↵" : shortcut}</kbd>;
}

export type LeafActionProps = {
  /** A 16px icon. */
  icon?: ReactNode;
  /** One letter, or `Enter` for the action that opens the full record. Shown as a hint. */
  shortcut?: string;
  href?: string;
  onOpen?: (options: { beside: boolean }) => void;
  onClick?: () => void;
  disabled?: boolean;
  /** Pushes this and what follows to the far end of the foot. */
  end?: boolean;
  /** What the action does, on hover, where its label cannot say it all or it is unavailable. */
  title?: string;
  children: ReactNode;
};

/** An action in the leaf's foot, with its label and key. With `href` or `onOpen` it opens something. */
export function LeafAction({
  icon,
  shortcut,
  href,
  onOpen,
  onClick,
  disabled,
  end,
  title,
  children,
}: LeafActionProps) {
  const act = (event: MouseEvent) => {
    onClick?.();

    if (!onOpen || event.shiftKey || event.altKey) return;
    event.preventDefault();
    onOpen({ beside: event.metaKey || event.ctrlKey });
  };

  const shared = {
    className: "rz-leaf-action",
    "data-end": end || undefined,
    "aria-keyshortcuts": shortcut,
    title,
    onClick: act,
  };

  const content = (
    <>
      {icon}
      {children}
      {shortcut && <KeyHint shortcut={shortcut} />}
    </>
  );

  return href === undefined ? (
    <button type="button" disabled={disabled} {...shared}>
      {content}
    </button>
  ) : (
    <a href={href} {...shared}>
      {content}
    </a>
  );
}

export type AskProps = {
  /** The request, or a function that builds it on click. */
  text: string | (() => Promise<string>);
  /** `draft`, the default, leaves the request in the composer to finish; `send` submits it. */
  mode?: ChatMode;
  /** "Ask" unless the page has a better verb, such as "Get steps". */
  label?: string;
  /** Its key. `null` leaves it out, for a page without a list, where no key works. */
  shortcut?: string | null;
  /** A 16px icon in place of the speech bubble, for a request with its own verb. */
  icon?: ReactNode;
  /** `false` keeps it in line, for a request that is the record's main action, such as "Approve". */
  end?: boolean;
  disabled?: boolean;
  /** Called once chat has the request or it is on the clipboard. */
  onSent?: () => void;
};

/** Takes the open record to Rhizome chat. One "Ask" per leaf, at the end of the foot. */
export function Ask({
  text,
  mode = "draft",
  label = "Ask",
  shortcut = "A",
  icon = (
    <svg viewBox="0 0 24 24" aria-hidden="true">
      <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
    </svg>
  ),
  end = true,
  disabled,
  onSent,
  send,
}: AskProps & { send: (text: string, mode: ChatMode) => Promise<void> }) {
  return (
    <span className="rz-leaf-ask" data-end={end || undefined}>
      <RequestButton
        text={text}
        mode={mode}
        label={label}
        disabled={disabled}
        onSent={onSent}
        send={send}
        shortcut={shortcut ?? undefined}
        icon={icon}
        hint={shortcut && <KeyHint shortcut={shortcut} />}
        buttonClassName="rz-leaf-action"
      />
    </span>
  );
}
