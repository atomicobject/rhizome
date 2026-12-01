// The attention dock above the composer (SPEC-0142 US5): every open approval
// and question from the root and its subagents, oldest first, one at a time.
// It is the one place to answer; the transcript keeps a line per request.
import { useEffect, useRef, useState } from "react";

import { ApiError } from "../../api/client";
import { answerAgentRequest } from "../../api/internalAgentClient";
import type {
  AgentApprovalDecision,
  AgentInputRequest,
  AgentRequestAnswer,
  AgentSubagentNode,
} from "../../api/types";
import { preview } from "./AgentTimeline";
import {
  closeRequest,
  dropDrafts,
  EMPTY_DRAFT,
  focusRequest,
  setQuestionDraft,
  useAttention,
} from "./attentionStore";
import { QuestionCard } from "./QuestionCard";
import { requestKey } from "./subagentTree";

export function approvalTitle(request: Pick<AgentInputRequest, "event">) {
  return request.event.result?.name || request.event.toolName || "An action needs your approval";
}

function ApprovalCard({
  request,
  busy,
  onDecide,
}: {
  request: AgentInputRequest;
  busy: boolean;
  onDecide: (decision: AgentApprovalDecision) => void;
}) {
  const result = request.event.result;

  return (
    <section className="chat-approval" aria-label="Approval requested">
      <strong>{approvalTitle(request)}</strong>
      {result?.reason ? <span>{result.reason}</span> : null}
      {result?.command ? <code>{result.command}</code> : null}
      {result?.paths?.length ? <span>{result.paths.join(", ")}</span> : null}
      {/* An edit's new text or a file's contents: read before allowing. */}
      {result?.input !== undefined ? <pre>{preview(result.input)}</pre> : null}
      <div className="chat-approval__buttons">
        <button
          type="button"
          className="button button--primary"
          disabled={busy}
          onClick={() => onDecide("allow")}
        >
          Allow
        </button>
        <button type="button" className="button" disabled={busy} onClick={() => onDecide("deny")}>
          Deny
        </button>
        {result?.allowForSession ? (
          <button
            type="button"
            className="button"
            disabled={busy}
            onClick={() => onDecide("allow-for-session")}
          >
            Allow for this chat
          </button>
        ) : null}
      </div>
    </section>
  );
}

export function AttentionDock({
  rootID,
  requests,
  nodes,
  openID,
  onInspect,
}: {
  rootID: string;
  requests: AgentInputRequest[];
  nodes: AgentSubagentNode[];
  /** The subagent shown now, which needs no Inspect link. */
  openID?: string;
  onInspect: (node: AgentSubagentNode) => void;
}) {
  const { drafts, focus } = useAttention();
  const [busyKey, setBusyKey] = useState("");
  const [error, setError] = useState({ key: "", text: "" });
  const shownBefore = useRef({ rootID, keys: new Set<string>() });

  // A request that leaves this root's open list reached a final state
  // (answered elsewhere, withdrawn, expired, its turn ended), so its draft
  // goes too. One merely out of view stays in the list and keeps its draft.
  // ponytail: a request that closes while no dock for its root is mounted
  // keeps its draft in memory until reload; prune by root once the tree and
  // events report when they are loaded.
  useEffect(() => {
    const open = new Set(requests.map(requestKey));
    const before = shownBefore.current;

    if (before.rootID === rootID) dropDrafts([...before.keys].filter((key) => !open.has(key)));
    shownBefore.current = { rootID, keys: open };
  });

  if (requests.length === 0) return null;

  // The request shown before, in any view of this root; once it closes, the
  // next one takes its place.
  const remembered = focus.get(rootID);
  const found = remembered ? requests.findIndex((item) => requestKey(item) === remembered.key) : -1;
  const shown = found >= 0 ? found : Math.min(remembered?.index ?? 0, requests.length - 1);
  const request = requests[shown];

  const show = (index: number) => {
    const next = requests[index];

    if (next) focusRequest(rootID, { key: requestKey(next), index });
  };

  if (!request) return null;
  const key = requestKey(request);

  // A root's own CLI subagent asks through the root, naming its item.
  const parentItemID = request.event.result?.parentItemId;

  const node = parentItemID
    ? nodes.find(
        (item) =>
          item.origin === "native" && item.id === `native:${request.sessionId}:${parentItemID}`,
      )
    : request.sessionId === rootID
      ? undefined
      : nodes.find((item) => item.origin === "delegated" && item.sessionId === request.sessionId);

  const fromSubagent = request.sessionId !== rootID || Boolean(parentItemID);

  const title = node?.title || request.title || "";

  const answer = async (body: AgentRequestAnswer) => {
    setBusyKey(key);
    setError({ key: "", text: "" });

    try {
      await answerAgentRequest(request.sessionId, request.id, body);
      closeRequest(key);
    } catch (cause) {
      // The first answer wins: one from another window or view closes this card.
      if (cause instanceof ApiError && cause.status === 409) closeRequest(key);
      else setError({ key, text: cause instanceof Error ? cause.message : String(cause) });
    } finally {
      setBusyKey((current) => (current === key ? "" : current));
    }
  };

  const busy = busyKey === key;

  return (
    <section className="attention-dock" aria-label="Needs your attention">
      {fromSubagent || requests.length > 1 || openID ? (
        <header className="attention-dock__head">
          {!fromSubagent && openID ? (
            // While a subagent shows, the root's own requests say where they come from.
            <span className="attention-dock__from">
              <span>Main conversation</span>
            </span>
          ) : null}
          {fromSubagent ? (
            <span className="attention-dock__from">
              <span>Subagent · {title || "Untitled"}</span>
              {node && node.id !== openID ? (
                <button
                  type="button"
                  className="attention-dock__inspect"
                  onClick={() => {
                    // The dock keeps this request in view while the subagent opens.
                    focusRequest(rootID, { key, index: shown });
                    onInspect(node);
                  }}
                >
                  Inspect
                </button>
              ) : null}
            </span>
          ) : null}
          {requests.length > 1 ? (
            <span className="attention-dock__stepper">
              <button
                type="button"
                aria-label="Previous request"
                disabled={shown === 0}
                onClick={() => show(shown - 1)}
              >
                ‹
              </button>
              <span aria-live="polite">
                {shown + 1} of {requests.length}
              </span>
              <button
                type="button"
                aria-label="Next request"
                disabled={shown === requests.length - 1}
                onClick={() => show(shown + 1)}
              >
                ›
              </button>
            </span>
          ) : null}
        </header>
      ) : null}
      {request.kind === "question" ? (
        <QuestionCard
          key={key}
          questions={request.event.result?.questions ?? []}
          draft={drafts.get(key) ?? EMPTY_DRAFT}
          busy={busy}
          onDraft={(draft) => setQuestionDraft(key, draft)}
          onSubmit={(answers) => void answer({ answers })}
          onDecline={() => void answer({ decision: "deny" })}
        />
      ) : (
        <ApprovalCard
          key={key}
          request={request}
          busy={busy}
          onDecide={(decision) => void answer({ decision })}
        />
      )}
      {error.key === key && error.text ? (
        <p className="chat-error" role="alert">
          {error.text}
        </p>
      ) : null}
    </section>
  );
}
