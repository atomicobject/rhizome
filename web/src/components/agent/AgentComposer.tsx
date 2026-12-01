import { interruptAgentSession } from "../../api/internalAgentClient";
import { useLayoutEffect, type RefObject } from "react";
import { type ChatAgent, ChatAgentControls } from "./ChatAgentControls";
import { ChatAgentNotice } from "./ChatAgentNotice";
import { useSkillAutocomplete } from "./SkillAutocomplete";

export function AgentComposer({
  runningID,
  onError,
  draft,
  onChange,
  onSubmit,
  composerRef,
  busy,
  blocked,
  readOnly,
  agent,
  onStop,
}: {
  runningID: string;
  onError: (message: string) => void;
  draft: string;
  onChange: (text: string) => void;
  onSubmit: (text: string) => void;
  composerRef: RefObject<HTMLTextAreaElement | null>;
  busy: boolean;
  blocked: boolean;
  readOnly: boolean;
  agent: ChatAgent;
  /** Set while a message waits to be sent; Stop takes Send's place. */
  onStop?: () => void;
}) {
  const canSend = !busy && !blocked && Boolean(draft.trim()) && !readOnly;

  const skills = useSkillAutocomplete({
    draft,
    onChange,
    composerRef,
    agent,
    disabled: busy || readOnly,
  });

  // The composer grows with its message; CSS caps it, then it scrolls.
  useLayoutEffect(() => {
    const field = composerRef.current;

    if (!field) return;
    field.style.height = "auto";
    field.style.height = `${field.scrollHeight}px`;
  }, [draft, composerRef]);

  return (
    <>
      {runningID ? (
        <button
          type="button"
          onClick={async () => {
            try {
              await interruptAgentSession(runningID);
            } catch (cause) {
              onError(cause instanceof Error ? cause.message : String(cause));
            }
          }}
        >
          Interrupt
        </button>
      ) : null}
      <form
        className="agent-composer"
        onSubmit={(event) => {
          event.preventDefault();
          onSubmit(draft);
        }}
      >
        {readOnly ? null : <ChatAgentNotice agent={agent} />}
        <div className="agent-composer__frame">
          <textarea
            ref={composerRef}
            value={draft}
            aria-label="Message"
            placeholder="Ask Rhizome… ($ or / for skills)"
            rows={3}
            disabled={busy || readOnly}
            {...skills.ariaProps}
            onFocus={(event) => skills.onFocus(event.currentTarget)}
            onBlur={(event) => skills.onBlur(event.relatedTarget)}
            onSelect={(event) => skills.onSelect(event.currentTarget)}
            onChange={(event) => {
              onChange(event.target.value);
              skills.onChangeSelection(event.currentTarget);
            }}
            onKeyDown={(event) => {
              if (skills.handleKeyDown(event)) return;

              if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
                event.preventDefault();
                onSubmit(draft);
              }
            }}
          />
          {skills.popover}
          <div className="agent-composer__bar">
            {readOnly ? (
              <p className="agent-muted">This pre-harness session is read-only.</p>
            ) : (
              <ChatAgentControls agent={agent} />
            )}
            {onStop ? (
              <button type="button" className="button" onClick={onStop}>
                Stop
              </button>
            ) : (
              <button
                type="submit"
                className={`button${canSend ? " button--primary" : ""}`}
                disabled={!canSend}
              >
                Send
              </button>
            )}
          </div>
        </div>
      </form>
    </>
  );
}
