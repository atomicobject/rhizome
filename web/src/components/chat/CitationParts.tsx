// Citations as the composer and both transcripts show them: a numbered chip
// that opens what was captured, where it came from, the person's note, and
// any data the renderer knew behind it.
import { useQueryClient } from "@tanstack/react-query";
import { Fragment, type ReactNode, type RefObject, useId, useState } from "react";

import { isCallable, type JsonObject } from "../../api/parse";
import type { ElementInspection, NodeRef } from "../../api/types";
import { useLocationSnapshot } from "../locationStore";
import {
  type ChatCitation,
  CITATION_LIMITS,
  citationName,
  citationReference,
  citationRoute,
  citationSummary,
  citationTag,
} from "./citation";
import {
  dismissCitationSourceStatus,
  openCitationSource,
  useCitationSourceStatus,
} from "./citationSource";
import type { ChatDraft } from "./chatDraft";
import {
  linkChatMention,
  removeChatCitation,
  setChatCitationNote,
  setChatDraftText,
} from "./chatSession";

const KIND_ICONS: Record<ChatCitation["kind"], string> = {
  quote: "M3.5 5.5h3v3H5c0 1.3-.5 2.1-1.5 2.6M9.5 5.5h3v3H11c0 1.3-.5 2.1-1.5 2.6",
  file: "M5 9.5 10.5 4a1.5 1.5 0 0 1 2.1 2.1l-7 7a2.75 2.75 0 0 1-3.9-3.9l7-7a4 4 0 0 1 5.7 5.6l-6.1 6.1",
  element: "M4 3l8.5 4.6-3.7 1.1L7 12.5z",
};

export function KindIcon({ kind }: { kind: ChatCitation["kind"] }) {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth={1.4}>
      <path d={KIND_ICONS[kind]} strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function CitationChip({
  citation,
  expanded,
  controls,
  onToggle,
  onRemove,
}: {
  citation: ChatCitation;
  expanded: boolean;
  controls: string;
  onToggle: () => void;
  onRemove?: () => void;
}) {
  return (
    <span className={`citation-chip citation-chip--${citation.kind}${expanded ? " is-open" : ""}`}>
      <button
        type="button"
        className="citation-chip__open"
        aria-label={citationName(citation)}
        aria-expanded={expanded}
        aria-controls={expanded ? controls : undefined}
        title={citationSummary(citation)}
        onClick={onToggle}
      >
        <KindIcon kind={citation.kind} />
        <span className="citation-chip__tag">{citationTag(citation)}</span>
        <span className="citation-chip__label">{citationSummary(citation)}</span>
      </button>
      {onRemove ? (
        <button
          type="button"
          className="citation-chip__remove"
          aria-label={`Remove ${citationName(citation)}`}
          onClick={onRemove}
        >
          ×
        </button>
      ) : null}
    </span>
  );
}

const refText = (ref: NodeRef) =>
  `${ref.typeName || ref.kind} · ${ref.notePath}${ref.fragment ? `#${ref.fragment}` : ""}`;

const json = (value: JsonObject) => JSON.stringify(value, null, 2);

/** What produced a picked element, as frozen at capture. */
function InspectionData({ inspection }: { inspection: ElementInspection }) {
  return (
    <dl className="citation-details__data">
      {inspection.primary ? (
        <>
          <dt>Record</dt>
          <dd>
            {refText(inspection.primary)}
            {inspection.field ? ` · field ${inspection.field}` : ""}
          </dd>
        </>
      ) : null}
      {inspection.related?.map((item, index) => (
        <Fragment key={`${item.role}-${index}`}>
          <dt>{item.role}</dt>
          <dd>{refText(item.ref)}</dd>
        </Fragment>
      ))}
      {inspection.values ? (
        <>
          <dt>Values at capture</dt>
          <dd>
            <pre>{json(inspection.values)}</pre>
          </dd>
        </>
      ) : null}
      {inspection.lookups?.map((lookup, index) => (
        <Fragment key={`${lookup.tool}-${index}`}>
          <dt>Read more with {lookup.tool}</dt>
          <dd>
            <pre>{json(lookup.arguments)}</pre>
          </dd>
        </Fragment>
      ))}
      {inspection.coverage ? (
        <>
          <dt>Contributors</dt>
          <dd>{inspection.coverage}</dd>
        </>
      ) : null}
      {inspection.provenance ? (
        <>
          <dt>Provenance</dt>
          <dd>{inspection.provenance}</dd>
        </>
      ) : null}
      {inspection.omitted?.length ? (
        <>
          <dt>Left out</dt>
          <dd>{inspection.omitted.join(", ")}</dd>
        </>
      ) : null}
    </dl>
  );
}

const capturedFormat = new Intl.DateTimeFormat(undefined, {
  dateStyle: "medium",
  timeStyle: "short",
});

function capturedAt(value: string) {
  const date = new Date(value);

  return Number.isNaN(date.getTime()) ? value : capturedFormat.format(date);
}

/** One citation's capture, source, note, and actions. */
export function CitationDetails({
  id,
  citation,
  onNote,
  onInsert,
  onRemove,
}: {
  id: string;
  citation: ChatCitation;
  /** Present while the citation is still in a draft. */
  onNote?: (note: string) => void;
  onInsert?: () => void;
  onRemove?: () => void;
}) {
  const queryClient = useQueryClient();
  const route = citationRoute(citation);
  const { source } = citation;

  return (
    <div className="citation-details" id={id} role="region" aria-label={citationName(citation)}>
      {citation.kind !== "file" ? (
        <blockquote className={`citation-details__text citation-details__text--${citation.kind}`}>
          {citation.text}
        </blockquote>
      ) : null}
      <dl className="citation-details__facts">
        <dt>Source</dt>
        <dd>
          {source.title || source.kind}
          {source.role ? ` · ${source.role}` : ""}
          {source.path ? ` · ${source.path}` : ""}
        </dd>
        {citation.heading ? (
          <>
            <dt>Section</dt>
            <dd>{citation.heading}</dd>
          </>
        ) : null}
        {source.state ? (
          <>
            <dt>Showing</dt>
            <dd>{source.state}</dd>
          </>
        ) : null}
        <dt>Captured</dt>
        <dd>{capturedAt(citation.capturedAt)}</dd>
      </dl>
      {onNote ? (
        <label className="citation-details__note">
          <span>Add a note (optional)</span>
          <textarea
            rows={2}
            value={citation.note ?? ""}
            maxLength={CITATION_LIMITS.note}
            onChange={(event) => onNote(event.target.value)}
          />
        </label>
      ) : citation.note ? (
        <p className="citation-details__note">Note: {citation.note}</p>
      ) : null}
      {citation.kind !== "file" && citation.inspection ? (
        <details className="citation-details__inspect">
          <summary>View data</summary>
          <InspectionData inspection={citation.inspection} />
        </details>
      ) : null}
      <div className="citation-details__actions">
        {citation.kind !== "file" ? (
          <button
            type="button"
            className="button"
            disabled={!route}
            onClick={() => void openCitationSource(citation, queryClient)}
          >
            Open source
          </button>
        ) : null}
        {onInsert ? (
          <button type="button" className="button" onClick={onInsert}>
            Insert reference
          </button>
        ) : null}
        {onRemove ? (
          <button type="button" className="button" onClick={onRemove}>
            Remove
          </button>
        ) : null}
      </div>
      {route || citation.kind === "file" ? null : (
        <p className="citation-details__hint">
          No address was captured with this item, so it can't be reopened. The capture above is what
          will be sent.
        </p>
      )}
    </div>
  );
}

/**
 * What the last Open source could not do, on the page it opened: a source
 * that is gone, changed, or shown more than once. Leaving that page clears it.
 */
export function CitationSourceStatus() {
  const status = useCitationSourceStatus();
  const { pathname, search, hash } = useLocationSnapshot();
  const shown = status?.href === `${pathname}${search}${hash}` ? status : null;

  // The live region stays mounted so each new status is announced.
  return (
    <div className="citation-source-status" role="status">
      {shown ? (
        <>
          <p>{shown.text}</p>
          <button
            type="button"
            className="citation-source-status__dismiss"
            aria-label="Dismiss"
            onClick={dismissCitationSourceStatus}
          >
            ×
          </button>
        </>
      ) : null}
    </div>
  );
}

/** A sent message's citations, as they were captured. */
export function MessageCitations({ citations }: { citations?: ChatCitation[] }) {
  const [openID, setOpenID] = useState("");
  const panelID = useId();

  if (!citations?.length) return null;
  const open = citations.find((citation) => citation.id === openID);

  return (
    <div className="citation-list">
      <div className="citation-list__chips">
        {citations.map((citation) => (
          <CitationChip
            key={citation.id}
            citation={citation}
            expanded={citation.id === openID}
            controls={panelID}
            onToggle={() => setOpenID((current) => (current === citation.id ? "" : citation.id))}
          />
        ))}
      </div>
      {open ? <CitationDetails id={panelID} citation={open} /> : null}
    </div>
  );
}

/**
 * Puts the reference at the composer's caret and links it to its citation. The
 * browser's own insertion keeps typing undo; without it the text is set.
 */
function insertReference(
  draftKey: string,
  draft: ChatDraft,
  citation: ChatCitation,
  field: HTMLTextAreaElement | null,
) {
  const tag = citationReference(citation);
  const start = field?.selectionStart ?? draft.text.length;
  const end = field?.selectionEnd ?? start;

  if (field) {
    field.focus();
    field.setSelectionRange(start, end);
  }

  const inserted =
    field && isCallable(document.execCommand)
      ? document.execCommand("insertText", false, tag)
      : false;

  if (!inserted)
    setChatDraftText(
      draftKey,
      draft.text.slice(0, start) + tag + draft.text.slice(end),
      start + tag.length,
    );

  linkChatMention(draftKey, citation.id, start);
}

/**
 * The composer's attachments: `leading` (such as the page chip), then each
 * citation, and the open one's details.
 */
export function CitationTray({
  draftKey,
  draft,
  fieldRef,
  leading,
}: {
  draftKey: string;
  draft: ChatDraft;
  fieldRef: RefObject<HTMLTextAreaElement | null>;
  leading?: ReactNode;
}) {
  const [openID, setOpenID] = useState("");
  const panelID = useId();
  const open = draft.citations.find((citation) => citation.id === openID);

  if (!leading && !draft.citations.length && !draft.notice) return null;

  const remove = (citation: ChatCitation) => {
    removeChatCitation(draftKey, citation.id);
    fieldRef.current?.focus();
  };

  return (
    <div className="citation-tray">
      <div className="citation-tray__chips" role="group" aria-label="Attached to this message">
        {leading}
        {draft.citations.map((citation) => (
          <CitationChip
            key={citation.id}
            citation={citation}
            expanded={citation.id === openID}
            controls={panelID}
            onToggle={() => setOpenID((current) => (current === citation.id ? "" : citation.id))}
            onRemove={() => remove(citation)}
          />
        ))}
      </div>
      {draft.notice ? (
        <p className="citation-tray__notice" role="status">
          {draft.notice}
        </p>
      ) : null}
      {open ? (
        <CitationDetails
          id={panelID}
          citation={open}
          onNote={(note) => setChatCitationNote(draftKey, open.id, note)}
          onInsert={() => insertReference(draftKey, draft, open, fieldRef.current)}
          onRemove={() => remove(open)}
        />
      ) : null}
    </div>
  );
}
