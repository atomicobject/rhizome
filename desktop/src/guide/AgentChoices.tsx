import type { SetupPlan } from "../api";
import { NO_AGENT_FILES, agentFilesOff } from "./choices";

const detected = { marker: "in this repository", installed: "installed" };

/** Desktop enables shared guidance when choosing named agents. A project
 * configured outside Desktop can have named agents alone. */
export function AgentChoices({
  agents,
  value,
  namedOnly = false,
  onChange,
}: {
  agents: SetupPlan["agents"];
  value: string[] | undefined;
  namedOnly?: boolean;
  onChange: (agents: string[]) => void;
}) {
  if (!value) {
    return (
      <div className="agent-choices">
        <p className="hint">
          This version of Rhizome doesn’t report whether shared guidance is on. Leave it unchanged
          or choose a setting to review.
        </p>
        <div className="actions">
          <button type="button" onClick={() => onChange([])}>
            Enable shared guidance
          </button>
          <button type="button" onClick={() => onChange(NO_AGENT_FILES)}>
            Turn off guidance
          </button>
        </div>
      </div>
    );
  }
  const shared = !namedOnly && !agentFilesOff(value);
  return (
    <div className="agent-choices">
      {namedOnly && (
        <p className="hint">
          This project uses separate agent files. Changing the agent list here also enables shared
          guidance for any agents you keep.
        </p>
      )}
      <label className="choice">
        <input
          type="checkbox"
          checked={shared}
          onChange={(e) =>
            onChange(e.target.checked ? value.filter((id) => id !== "none") : NO_AGENT_FILES)
          }
        />
        <span className="choice-label">Shared guidance</span>
        <span className="choice-detail">
          AGENTS.md and skills in .agents/, which most coding agents read.
        </span>
      </label>
      <div className="inline-choices">
        {agents.map((agent) => (
          <label key={agent.id}>
            <input
              type="checkbox"
              checked={value.includes(agent.id)}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...value.filter((v) => v !== "none" && v !== agent.id), agent.id]
                    : namedOnly && value.length === 1
                      ? NO_AGENT_FILES
                      : value.filter((v) => v !== agent.id),
                )
              }
            />
            {agent.label}
            {agent.detected && <span className="muted"> · {detected[agent.detected]}</span>}
          </label>
        ))}
      </div>
    </div>
  );
}
