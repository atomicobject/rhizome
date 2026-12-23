import { ViewHeader } from "../ConfiguredViewHeader";
import type { AgentHarnessKind, AgentHarnessStatus, AgentSession } from "../../api/types";
import { HARNESS_LABELS } from "./chatAgent";

type Props = {
  action?: React.ReactNode;
  /** The way back to the list of chats, for a chat opened from it. */
  lead?: React.ReactNode;
  session: AgentSession | null;
  harness: AgentHarnessKind | undefined;
  status: AgentHarnessStatus | undefined;
};

/**
 * The chat's title line. What stops a chat shows where it can be acted on: in
 * the transcript, or above the composer (ChatAgentNotice). The agent's
 * version, account, and last status error are diagnostics, behind the title's
 * info mark.
 */
export function AgentStatusHeader({ session, harness, status, action, lead }: Props) {
  const shown = session?.harness || harness;

  const diagnostics = [
    ["Agent", shown ? HARNESS_LABELS[shown] : ""],
    ["Version", status?.version],
    ["Account", status?.account],
    ["Last status check", status?.lastError],
  ].filter(([, value]) => value);

  return (
    <ViewHeader
      className="agent-thread__head"
      lead={lead}
      title={session?.title || "Rhizome agent"}
      titleHint={session?.title}
      about={
        !session?.readOnly && diagnostics.length ? (
          <dl>
            {diagnostics.map(([name, value]) => (
              <div key={name}>
                <dt>{name}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
        ) : null
      }
      tools={action}
    />
  );
}
