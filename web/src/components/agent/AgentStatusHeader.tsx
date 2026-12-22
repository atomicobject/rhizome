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
  messageCount: number;
};

const harnessName = (kind: AgentHarnessKind) => HARNESS_LABELS[kind];

const installHint = (kind?: AgentHarnessKind) =>
  kind === "claude" ? "Install Claude Code to use chat." : "Install the Codex CLI to use chat.";

export function AgentStatusHeader({ session, harness, status, messageCount, action, lead }: Props) {
  let state = "Checking harness status…";

  if (session?.readOnly) {
    state = "Pre-harness history";
  } else if (status) {
    if (!status.installed) {
      state = installHint(harness);
    } else if (status.lastError) {
      state = status.lastError;
    } else if (!status.loggedIn) {
      state = "Login required";
    } else {
      state = "Ready";
    }
  }

  const shown = session?.harness || harness;

  // The version and account are diagnostics: in the title's info tip, and the
  // version only when the state line does not already name it.
  const version =
    status?.version && !(status.lastError ?? "").includes(status.version) ? status.version : "";

  return (
    <ViewHeader
      className="agent-thread__head"
      lead={lead}
      title={session?.title || "Rhizome agent"}
      titleHint={session?.title}
      count={session ? messageCount : undefined}
      about={
        <>
          {session && (
            <span>
              {messageCount} {messageCount === 1 ? "message" : "messages"}
            </span>
          )}
          {shown && (
            <span>
              {harnessName(shown)}
              {state === "Ready" && " · Ready"}
            </span>
          )}
          {!session?.readOnly && (version || status?.account) && (
            <dl>
              {version ? (
                <>
                  <dt>Version</dt>
                  <dd>
                    <code>{version}</code>
                  </dd>
                </>
              ) : null}
              {status?.account ? (
                <>
                  <dt>Account</dt>
                  <dd>{status.account}</dd>
                </>
              ) : null}
            </dl>
          )}
        </>
      }
      // A ready agent needs no words on the line; what stops a chat does.
      facts={
        state !== "Ready" && (
          <span className="view-header__fact" title={state}>
            {shown || session?.readOnly ? state : "Chat not set up"}
          </span>
        )
      }
      tools={action}
    />
  );
}
