// The subagent panel (SPEC-0142 US3): current and active subagents above
// earlier ones. The Agent page shows it as a summary bar with a right rail on
// wide windows and a menu below them; the right pane's Chat as a strip that
// expands in place. Nothing shows without subagents.
import { useEffect, useRef, useState } from "react";

import { stopAllAgentSessions } from "../../api/internalAgentClient";
import type { AgentSubagentNode } from "../../api/types";
import { DisclosureChevron } from "../DisclosureChevron";
import { agentLabel, formatElapsed, SubagentStatus, useNow } from "./subagentTimeline";
import { isActive, panelSections, summarize } from "./subagentTree";

type ListProps = {
  nodes: AgentSubagentNode[];
  rootID: string;
  /** The subagent shown now. */
  openID?: string;
  onOpen: (node: AgentSubagentNode) => void;
};

function Row({
  node,
  clock,
  open,
  onOpen,
}: {
  node: AgentSubagentNode;
  clock: number;
  open: boolean;
  onOpen: (node: AgentSubagentNode) => void;
}) {
  const end = node.completedAt ? new Date(node.completedAt).getTime() : clock;
  const elapsed = end ? formatElapsed(end - new Date(node.createdAt).getTime()) : "";
  const facts = [agentLabel(node), elapsed].filter(Boolean).join(" · ");

  return (
    <li className={`subagent-row${open ? " is-open" : ""}${node.depth > 1 ? " is-nested" : ""}`}>
      <SubagentStatus node={node} />
      <button
        type="button"
        className="subagent-row__title"
        aria-current={open ? "page" : undefined}
        onClick={() => onOpen(node)}
      >
        {node.title || "Untitled subagent"}
      </button>
      {facts ? <span className="subagent-row__facts">{facts}</span> : null}
      {isActive(node) && node.activity ? (
        <span className="subagent-row__activity">{node.activity}</span>
      ) : null}
    </li>
  );
}

export function SubagentList({ nodes, rootID, openID, onOpen }: ListProps) {
  const clock = useNow(nodes.some(isActive));
  const { current, earlier } = panelSections(nodes, rootID);

  const rows = (items: AgentSubagentNode[]) => (
    <ul>
      {items.map((node) => (
        <Row key={node.id} node={node} clock={clock} open={node.id === openID} onOpen={onOpen} />
      ))}
    </ul>
  );

  return (
    <div className="subagent-list">
      {current.length ? (
        <section aria-label="Current & active">
          <h3 className="subagent-list__head">Current & active</h3>
          {rows(current)}
        </section>
      ) : null}
      {earlier.length ? (
        <details className="subagent-list__earlier">
          <summary>
            Earlier turns <span className="subagent-list__count">{earlier.length}</span>
          </summary>
          {rows(earlier)}
        </details>
      ) : null}
    </div>
  );
}

function StopAll({ rootID, onError }: { rootID: string; onError: (message: string) => void }) {
  const [stopping, setStopping] = useState(false);

  return (
    <button
      type="button"
      className="button subagent-stop-all"
      disabled={stopping}
      title="Stop this chat's turn and every running subagent"
      onClick={async () => {
        setStopping(true);

        try {
          await stopAllAgentSessions(rootID);
        } catch (cause) {
          onError(cause instanceof Error ? cause.message : String(cause));
        } finally {
          setStopping(false);
        }
      }}
    >
      Stop all
    </button>
  );
}

/**
 * The Agent page's summary bar above the thread. On a wide window its button
 * shows or hides the rail; on a narrow one it opens the panel as a menu.
 */
export function SubagentBar({
  nodes,
  rootID,
  openID,
  onOpen,
  onError,
  wide,
  railOpen,
  onToggleRail,
}: ListProps & {
  onError: (message: string) => void;
  wide: boolean;
  railOpen: boolean;
  onToggleRail: () => void;
}) {
  const [menuOpen, setMenuOpen] = useState(false);
  const bar = useRef<HTMLDivElement>(null);
  const expanded = wide ? railOpen : menuOpen;

  useEffect(() => {
    if (!menuOpen) return;

    const close = (event: PointerEvent | KeyboardEvent) => {
      if (
        event instanceof KeyboardEvent
          ? event.key === "Escape"
          : !bar.current?.contains(event.target instanceof Node ? event.target : null)
      )
        setMenuOpen(false);
    };

    document.addEventListener("pointerdown", close);
    document.addEventListener("keydown", close);

    return () => {
      document.removeEventListener("pointerdown", close);
      document.removeEventListener("keydown", close);
    };
  }, [menuOpen]);

  if (nodes.length === 0) return null;

  return (
    <div className="subagent-bar" ref={bar}>
      <button
        type="button"
        className="subagent-bar__toggle"
        aria-expanded={expanded}
        title={
          wide ? (railOpen ? "Hide the subagent panel" : "Show the subagent panel") : undefined
        }
        onClick={() => (wide ? onToggleRail() : setMenuOpen((open) => !open))}
      >
        <span>{summarize(nodes)}</span>
        <DisclosureChevron />
      </button>
      {nodes.some(isActive) ? <StopAll rootID={rootID} onError={onError} /> : null}
      {!wide && menuOpen ? (
        <div className="subagent-menu" role="dialog" aria-label="Subagents">
          <SubagentList
            nodes={nodes}
            rootID={rootID}
            openID={openID}
            onOpen={(node) => {
              setMenuOpen(false);
              onOpen(node);
            }}
          />
        </div>
      ) : null}
    </div>
  );
}

/** The Agent page's right rail, 260–320px, on windows at least 1280px wide. */
export function SubagentRail(props: ListProps) {
  if (props.nodes.length === 0) return null;

  return (
    <aside className="subagent-rail" aria-label="Subagents">
      <h2 className="subagent-rail__head">Subagents</h2>
      <SubagentList {...props} />
    </aside>
  );
}

/** The right pane's strip: a summary that expands the panel in place, above the conversation. */
export function SubagentStrip({
  nodes,
  rootID,
  openID,
  onOpen,
  onError,
}: ListProps & { onError: (message: string) => void }) {
  const [open, setOpen] = useState(false);

  if (nodes.length === 0) return null;

  return (
    <div className={`subagent-strip${open ? " is-open" : ""}`}>
      <div className="subagent-strip__bar">
        <button
          type="button"
          className="subagent-strip__toggle"
          aria-expanded={open}
          onClick={() => setOpen((current) => !current)}
        >
          <span>{summarize(nodes)}</span>
          <DisclosureChevron />
        </button>
        {nodes.some(isActive) ? <StopAll rootID={rootID} onError={onError} /> : null}
      </div>
      {open ? (
        <SubagentList
          nodes={nodes}
          rootID={rootID}
          openID={openID}
          onOpen={(node) => {
            // The opened transcript gets the pane's height back.
            setOpen(false);
            onOpen(node);
          }}
        />
      ) : null}
    </div>
  );
}
