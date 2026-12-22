import { interruptAgentSession } from "../../api/internalAgentClient";
import type { RefObject } from "react";
import { canSubmitDraft, hasUnconfirmedSend } from "../chat/chatDraft";
import { setChatDraftText, useChatDraft, useChatPane, useEnterToSend } from "../chat/chatSession";
import { DraftField } from "../chat/DraftField";
import type { DraftFieldHandle } from "../chat/draftEditor";
import { type ChatAgent, ChatAgentControls } from "./ChatAgentControls";
import { StopButton } from "./StopButton";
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
  composerRef: RefObject<DraftFieldHandle | null>;
  /** Another message is on its way; a running turn takes more. */
  busy: boolean;
  blocked: boolean;
  readOnly: boolean;
  agent: ChatAgent;
  /** Set while a message waits to be sent, when Stop cancels it. */
  onStop?: () => void;
}) {
  const draft = useChatDraft(draftKey);
  const retry = hasUnconfirmedSend(draft);
  const canSend = !busy && !blocked && canSubmitDraft(draft) && !readOnly;

  const { sending } = useChatPane();

  const pressEnter = useEnterToSend(draftKey, busy || sending, () => {
    if (canSend) onSubmit();
  });

  const skills = useSkillAutocomplete({
    draft: draft.text,
    onChange: (text) => setChatDraftText(draftKey, text),
    composerRef,
    agent,
    disabled: readOnly,
  });

  const interrupt = async () => {
    try {
      await interruptAgentSession(runningID);
    } catch (cause) {
      onError(cause instanceof Error ? cause.message : String(cause));
    }
  };

  const stop = onStop ?? (runningID ? interrupt : undefined);

  return (
    <>
      <form
        className="agent-composer"
        onSubmit={(event) => {
          event.preventDefault();

          if (canSend) onSubmit();
        }}
      >
        {readOnly ? null : <ChatAgentNotice agent={agent} />}
        <DraftField
          draftKey={draftKey}
          fieldRef={composerRef}
          skills={skills}
          placeholder="Ask Rhizome… ($ or / for skills)"
          disabled={readOnly}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
              event.preventDefault();
              pressEnter();
            }
          }}
        >
          {readOnly ? (
            <p className="agent-muted">This pre-harness session is read-only.</p>
          ) : (
            <ChatAgentControls agent={agent} />
          )}
          {stop ? <StopButton onStop={stop} /> : null}
          {onStop ? null : (
            <button
              type="submit"
              className={`button${canSend ? " button--primary" : ""}`}
              disabled={!canSend}
            >
              {retry ? "Retry send" : "Send"}
            </button>
          )}
        </DraftField>
      </form>
    </>
  );
}
