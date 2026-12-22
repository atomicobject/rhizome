import { Fragment, useId, useState } from "react";

import type { AgentMessage, AgentViewContext } from "../../api/types";
import { FileLink } from "../markdown/FileLink";
import { type ChatCitation, citationName, citeTarget } from "./citation";
import { CitationChip, CitationDetails } from "./CitationParts";
import { ContextChip } from "./ContextChip";
import { InlineChip } from "./InlineChip";
import { messageTokens } from "./messageTokens";

function runScope({ taskRunRef }: AgentMessage) {
  if (!taskRunRef) return "";

  if (taskRunRef.scope === "future") return "Future runs";

  return `Run · ${
    taskRunRef.at
      ? new Date(taskRunRef.at).toLocaleDateString(undefined, { month: "short", day: "numeric" })
      : taskRunRef.runId
  }`;
}

/**
 * What a person sent: skills, files, and citations in place in the text, and
 * the citations the text does not name after it. A citation opens to what was
 * captured.
 */
export function UserMessage({
  message,
  context,
}: {
  message: AgentMessage;
  context?: AgentViewContext;
}) {
  const [openID, setOpenID] = useState("");
  const panelID = useId();
  const citations = message.citations ?? [];
  const tokens = messageTokens(message.content, citations);
  const named = new Set(tokens.map((token) => token.kind === "citation" && token.citation.id));
  const loose = citations.filter(({ id }) => !named.has(id));
  const open = citations.find(({ id }) => id === openID);
  const scope = runScope(message);

  const toggle = ({ id }: ChatCitation) => setOpenID((current) => (current === id ? "" : id));

  return (
    <div className="user-message">
      {context || scope ? (
        <div className="user-message__about">
          {context ? <ContextChip context={context} /> : null}
          {scope ? <span>{scope}</span> : null}
        </div>
      ) : null}
      <div className="user-message__bubble">
        {message.content ? (
          <p {...citeTarget(message)}>
            {tokens.map((token, index) => {
              switch (token.kind) {
                case "text":
                  return <Fragment key={index}>{token.text}</Fragment>;
                case "skill":
                  return <InlineChip key={index} kind="skill" label={token.name} />;
                case "file":
                  return <FileLink key={index} path={token.path} line={token.line} />;
                case "citation":
                  return (
                    <button
                      key={index}
                      type="button"
                      className="inline-chip-link"
                      aria-label={citationName(token.citation)}
                      aria-expanded={token.citation.id === openID}
                      aria-controls={token.citation.id === openID ? panelID : undefined}
                      onClick={() => toggle(token.citation)}
                    >
                      <InlineChip kind={token.citation.kind} label={token.citation.label} />
                    </button>
                  );
              }
            })}
          </p>
        ) : null}
        {loose.length ? (
          <div className="citation-list__chips">
            {loose.map((citation) => (
              <CitationChip
                key={citation.id}
                citation={citation}
                expanded={citation.id === openID}
                controls={panelID}
                onToggle={() => toggle(citation)}
              />
            ))}
          </div>
        ) : null}
        {open ? <CitationDetails id={panelID} citation={open} /> : null}
      </div>
    </div>
  );
}
