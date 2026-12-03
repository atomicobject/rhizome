import "../../citations.css";

import { type CSSProperties, useEffect, useRef } from "react";
import { createPortal } from "react-dom";

import { useViewContext } from "../chat/viewContext";
import { watchWindow } from "./captureDocuments";
import { pageSource } from "./captureRoots";
import {
  attachPicks,
  type CaptureState,
  citeProposal,
  clearProposal,
  type Hover,
  removePick,
  setPicking,
  setPickNote,
  togglePicking,
  useCaptureState,
  type ViewportRect,
} from "./citeCapture";

const VIEWPORT_GAP = 8;

function actionStyle(rect: ViewportRect): CSSProperties {
  const below = rect.top + rect.height + 6;
  const top = below + 32 > window.innerHeight ? Math.max(VIEWPORT_GAP, rect.top - 34) : below;

  const left = Math.min(
    Math.max(VIEWPORT_GAP, rect.left + rect.width - 32),
    window.innerWidth - 80,
  );

  return { top, left };
}

const boxStyle = ({ left, top, width, height }: ViewportRect): CSSProperties => ({
  left,
  top,
  width,
  height,
});

const named = (hover: Hover) =>
  hover.candidate.heading
    ? `${hover.candidate.heading} · ${hover.candidate.label}`
    : hover.candidate.label;

function QuoteIcon() {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" fill="currentColor">
      <path d="M3 9.5C3 7 4.3 5 6.5 4l.5 1c-1.2.7-1.8 1.6-1.9 2.6H7v3.9H3zm6 0C9 7 10.3 5 12.5 4l.5 1c-1.2.7-1.8 1.6-1.9 2.6H13v3.9H9z" />
    </svg>
  );
}

function PointerIcon() {
  return (
    <svg
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinejoin="round"
    >
      <path d="M4 2.5 12.5 9l-3.8.6 2.1 3.9-1.6.8-2.1-3.9L4 12.8z" />
    </svg>
  );
}

function Outline({ hover, picked }: { hover: Hover; picked?: number }) {
  const rect = hover.measure?.() ?? hover.rect;

  return (
    <div
      data-cite-ui
      className={`cite-outline${picked ? " is-picked" : ""}`}
      style={{ ...boxStyle(rect), visibility: rect.width && rect.height ? undefined : "hidden" }}
      aria-hidden="true"
    >
      <span className="cite-outline__label">
        {picked ? `${picked} · ` : ""}
        {named(hover)}
      </span>
    </div>
  );
}

function PickTray({ capture }: { capture: CaptureState }) {
  const { picks, hover } = capture;

  return (
    <section data-cite-ui className="cite-tray" aria-label="Select for chat">
      <div className="cite-tray__head">
        <strong>Select for chat</strong>
        <span>
          {picks.length
            ? `${picks.length} selected`
            : "Click an item to select it, or select text to quote part of it."}
        </span>
      </div>
      {picks.length ? (
        <ol className="cite-tray__picks">
          {picks.map((pick, index) => (
            <li key={pick.key} className="cite-tray__pick">
              <div className="cite-tray__title">
                <span className="cite-tray__number">{index + 1}</span>
                <span className="cite-tray__label">{pick.candidate.label}</span>
                {pick.candidate.heading ? (
                  <span className="cite-tray__heading">{pick.candidate.heading}</span>
                ) : null}
                <button
                  type="button"
                  className="cite-tray__remove"
                  aria-label={`Remove ${pick.candidate.label}`}
                  onClick={() => removePick(pick.key)}
                >
                  ×
                </button>
              </div>
              <p className="cite-tray__preview">{pick.candidate.text}</p>
              <input
                className="cite-tray__note"
                aria-label={`Note for ${pick.candidate.label}`}
                placeholder="Add a note (optional)"
                value={pick.note}
                onChange={(event) => setPickNote(pick.key, event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                    event.preventDefault();
                    attachPicks();
                  }
                }}
              />
            </li>
          ))}
        </ol>
      ) : null}
      <div className="cite-tray__actions">
        <button type="button" onClick={() => setPicking(false)}>
          Cancel
        </button>
        <button
          type="button"
          className="is-primary"
          data-cite-attach
          disabled={picks.length === 0}
          onClick={attachPicks}
        >
          {picks.length > 1 ? `Attach ${picks.length}` : "Attach"}
        </button>
      </div>
      <p className="sr-only" aria-live="polite">
        {hover ? named(hover) : ""}
      </p>
    </section>
  );
}

/** Draws the host's capture controls over the page, from the capture state. */
export function CaptureOverlay() {
  const capture = useCaptureState();
  const { proposal, picking, hover, picks } = capture;

  return createPortal(
    <>
      {proposal?.valid() ? (
        <button
          type="button"
          data-cite-ui
          data-cite-action
          className="cite-action"
          style={actionStyle(proposal.rect)}
          disabled={proposal.tooLong}
          aria-label={proposal.tooLong ? "Shorten selection" : "Cite selection in chat"}
          title={
            proposal.tooLong
              ? "Select a shorter passage to quote"
              : "Add this quote to the chat draft"
          }
          // Keeps the page's selection while the pointer presses Cite.
          onMouseDown={(event) => event.preventDefault()}
          onClick={() => citeProposal()}
          onKeyDown={(event) => {
            if (event.key === "Escape") clearProposal(proposal.owner);
          }}
        >
          <QuoteIcon />
          {proposal.tooLong ? "Shorten selection" : "Cite"}
        </button>
      ) : null}
      {picking
        ? picks.map((pick, index) =>
            pick.measure && pick.valid() ? (
              <Outline key={pick.key} hover={pick} picked={index + 1} />
            ) : null,
          )
        : null}
      {picking &&
      hover?.valid() &&
      !picks.some((pick) => pick.owner === hover.owner && pick.identity === hover.identity) ? (
        <Outline hover={hover} />
      ) : null}
      {picking ? <PickTray capture={capture} /> : null}
    </>,
    document.body,
  );
}

/** The capture layer for the workbench: watches the window and draws its controls. */
export function CitationCapture() {
  const context = useViewContext();
  const page = useRef(pageSource(context));
  page.current = {
    ...pageSource(context),
    route: window.location.pathname + window.location.search + window.location.hash,
  };

  useEffect(() => watchWindow(() => page.current), []);

  return <CaptureOverlay />;
}

/** The page toolbar's switch into pick mode. Off while the page is being edited. */
export function CitePickToggle({ disabled = false }: { disabled?: boolean }) {
  const { picking } = useCaptureState();

  useEffect(() => {
    if (disabled) setPicking(false);
  }, [disabled]);

  return (
    <button
      type="button"
      data-cite-ui
      className="cite-pick-toggle"
      aria-pressed={picking}
      disabled={disabled}
      title={
        disabled
          ? "Finish editing to select items for chat"
          : picking
            ? "Stop selecting (Esc)"
            : "Select items on this page to attach to chat"
      }
      onClick={togglePicking}
    >
      <PointerIcon />
      Select for chat
    </button>
  );
}
