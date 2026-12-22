import type { AgentViewContext } from "../../api/types";
import { CONTEXT_KIND_LABELS } from "./viewContext";

/** The page a message is about. */
export function ContextChip({
  context,
  onRemove,
}: {
  context: AgentViewContext;
  onRemove?: () => void;
}) {
  return (
    <span className="chat-context" title={context.path ?? context.detail ?? context.route}>
      <span className="chat-context__kind">{CONTEXT_KIND_LABELS[context.kind]}</span>
      <span className="chat-context__label">{context.title}</span>
      {onRemove ? (
        <button type="button" aria-label="Don't attach what I'm looking at" onClick={onRemove}>
          ×
        </button>
      ) : null}
    </span>
  );
}
