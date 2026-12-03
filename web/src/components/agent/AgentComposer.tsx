import { interruptAgentSession } from "../../api/internalAgentClient";
import { useLayoutEffect, type RefObject } from "react";
import { hasUnconfirmedSend, isDraftEmpty } from "../chat/chatDraft";
import { setChatDraftText, useChatDraft } from "../chat/chatSession";
import { DraftField } from "../chat/DraftField";
import { type ChatAgent, ChatAgentControls } from "./ChatAgentControls";
import { ChatAgentNotice } from "./ChatAgentNotice";
import { useSkillAutocomplete } from "./SkillAutocomplete";

export function AgentComposer({
  runningID,
  onError,
  draftKey,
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
  /** The chat's draft in the shared store (`chatDraftKey`). */
  draftKey: string;
  onSubmit: () => void;
  composerRef: RefObject<HTMLTextAreaElement | null>;
  busy: boolean;
  blocked: boolean;
  readOnly: boolean;
  agent: ChatAgent;
  /** Set while a message waits to be sent; Stop takes Send's place. */
  onStop?: () => void;
}) {
  const draft = useChatDraft(draftKey);
  const retry = hasUnconfirmedSend(draft);
  const canSend = !busy && !blocked && (retry || !isDraftEmpty(draft)) && !readOnly;
  const editingDisabled = readOnly || (busy && draft.delivery?.status !== "sending");

  const skills = useSkillAutocomplete({
    draft: draft.text,
    onChange: (text) => setChatDraftText(draftKey, text),
    composerRef,
    agent,
    disabled: editingDisabled,
  });

  // The composer grows with its message; CSS caps it, then it scrolls.
  useLayoutEffect(() => {
    const field = composerRef.current;

    if (!field) return;
    field.style.height = "auto";
    field.style.height = `${field.scrollHeight}px`;
  }, [draft.text, composerRef]);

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
          onSubmit();
        }}
      >
        {readOnly ? null : <ChatAgentNotice agent={agent} />}
        <div className="agent-composer__frame">
          <DraftField
            draftKey={draftKey}
            fieldRef={composerRef}
            skills={skills}
            placeholder="Ask Rhizome… ($ or / for skills)"
            rows={3}
            disabled={editingDisabled}
            onKeyDown={(event) => {
              if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
                event.preventDefault();
                onSubmit();
              }
            }}
          />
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
                {retry ? "Retry send" : "Send"}
              </button>
            )}
          </div>
        </div>
      </form>
    </>
  );
}
