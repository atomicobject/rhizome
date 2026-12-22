// A request for an agent as a split button. Its main part does the person's
// chosen action, sending the request to Rhizome chat or copying it; its menu
// offers both, and picking one makes it the default of every request button.
// Where there is no chat, as on a standalone page, sending copies instead.
import { useEffect, useRef, useState, type ReactNode } from "react";

import type { ChatMode } from "../../lib/customViewMessages";
import { setRequestAction, useRequestAction, type RequestAction } from "./requestAction";

type Outcome = { alert: boolean; message: string; manual?: string };

export type RequestButtonProps = {
  /** The request, or a function that builds it on click; its rejection is shown. */
  text: string | (() => Promise<string>);
  /** `send`, the default, submits the request; `draft` leaves it in the composer to finish. */
  mode?: ChatMode;
  /** How many items the request covers, shown after the label. */
  count?: number;
  /** The task, e.g. "Investigate", shown on the main part in place of the action's name. */
  label?: string;
  disabled?: boolean;
  /** Shown before the label. */
  icon?: ReactNode;
  /** The key that clicks the main part, as `aria-keyshortcuts`; `hint` shows it after the label. */
  shortcut?: string;
  hint?: ReactNode;
  /** Classes for the two buttons, in the caller's button style. */
  buttonClassName: string;
  /** Called once chat has the request or it is on the clipboard. */
  onSent?: () => void;
  /** Hands the request to chat; rejects where there is no chat. */
  send: (text: string, mode: ChatMode) => Promise<void>;
};

export function RequestButton({
  text,
  mode = "send",
  count,
  label,
  disabled = false,
  icon,
  shortcut,
  hint,
  buttonClassName,
  onSent,
  send,
}: RequestButtonProps) {
  const action = useRequestAction();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const root = useRef<HTMLSpanElement>(null);
  // Cleared when the button goes away, as when the person switches tabs.
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;

    return () => {
      mounted.current = false;
    };
  }, []);
  const suffix = count === undefined ? "" : ` (${count})`;

  const labels: Record<RequestAction, string> = {
    chat: `${mode === "draft" ? "Draft in" : "Send to"} Rhizome chat${suffix}`,
    copy: `Copy request${suffix}`,
  };

  // A new request clears what happened to the last one.
  const shown = text instanceof Function ? null : text;

  useEffect(() => setOutcome(null), [shown]);

  // The menu takes focus, and closes on Escape or a click outside it.
  useEffect(() => {
    if (!open) return;
    root.current?.querySelector<HTMLElement>("[role=menuitemradio]")?.focus();

    const close = (event: Event) => {
      const outside = !(event.target instanceof Node && root.current?.contains(event.target));

      if (event instanceof KeyboardEvent ? event.key !== "Escape" : !outside) return;
      setOpen(false);

      // Escape gives focus back to the button that opened the menu.
      if (event instanceof KeyboardEvent)
        root.current?.querySelector<HTMLElement>(".rz-split-arrow")?.focus();
    };

    document.addEventListener("pointerdown", close);
    document.addEventListener("keydown", close);

    return () => {
      document.removeEventListener("pointerdown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);

  const run = async (chosen: RequestAction) => {
    setOpen(false);
    setOutcome(null);
    setBusy(true);

    // A request built after the person moved on would go with the wrong page.
    const page = window.location.href;

    try {
      let request: string;

      try {
        request = text instanceof Function ? await text() : text;
      } catch (error) {
        const reason = error instanceof Error ? error.message : String(error);

        setOutcome({ alert: true, message: `Could not build the request: ${reason}` });

        return;
      }

      let copied = "Copied.";

      if (chosen === "chat" && (!mounted.current || window.location.href !== page)) {
        setOutcome({ alert: true, message: "The page changed, so the request was not sent." });

        return;
      }

      if (chosen === "chat") {
        try {
          await send(request, mode);
          onSent?.();
          setOutcome({
            alert: false,
            message: mode === "draft" ? "Drafted in Rhizome chat." : "Sent to Rhizome chat.",
          });

          return;
        } catch {
          copied = "Rhizome chat is not available here, so the request was copied.";
        }
      }

      try {
        await navigator.clipboard.writeText(request);
        onSent?.();
        setOutcome({ alert: false, message: copied });
      } catch {
        setOutcome({
          alert: true,
          message: "Could not copy. Copy the request from here.",
          manual: request,
        });
      }
    } finally {
      setBusy(false);
    }
  };

  const choose = (chosen: RequestAction) => {
    setRequestAction(chosen);
    void run(chosen);
  };

  const off = disabled || busy;

  // A request disabled while its menu is open, as when its records go stale, closes the menu.
  useEffect(() => {
    if (off) setOpen(false);
  }, [off]);

  return (
    <span className="rz-request">
      <span className="rz-split" ref={root}>
        <button
          type="button"
          className={buttonClassName}
          disabled={off}
          title={label ? labels[action] : undefined}
          aria-keyshortcuts={shortcut}
          onClick={() => void run(action)}
        >
          {icon}
          {label ? `${label}${suffix}` : labels[action]}
          {hint}
        </button>
        <button
          type="button"
          className={`${buttonClassName} rz-split-arrow`}
          disabled={off}
          aria-label="More ways to use this request"
          aria-haspopup="menu"
          aria-expanded={open}
          onClick={() => setOpen((value) => !value)}
        >
          <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true">
            <path d="M2 3.5 5 6.5 8 3.5" fill="none" stroke="currentColor" strokeWidth="1.4" />
          </svg>
        </button>
        {open ? (
          <span role="menu" className="rz-split-menu">
            {(["chat", "copy"] as const).map((each) => (
              <button
                key={each}
                type="button"
                role="menuitemradio"
                aria-checked={each === action}
                onClick={() => choose(each)}
              >
                {labels[each]}
              </button>
            ))}
          </span>
        ) : null}
      </span>
      {outcome ? (
        <span role={outcome.alert ? "alert" : "status"} className="rz-request-note">
          {outcome.message}
        </span>
      ) : null}
      {outcome?.manual ? (
        <textarea
          className="rz-request-manual"
          aria-label="Request"
          readOnly
          rows={6}
          value={outcome.manual}
          onFocus={(event) => event.currentTarget.select()}
        />
      ) : null}
    </span>
  );
}
