import type { SetupPlan } from "../api";
import { NO_AGENT_FILES, agentFilesOff } from "./choices";

const detected = { marker: "in this repository", installed: "installed" };

/** Agent guidance: the shared AGENTS.md and skills, and each agent's own
 * files, which need the shared ones. */
export function AgentChoices({
  agents,
  value,
  onChange,
}: {
  agents: SetupPlan["agents"];
  value: string[] | undefined;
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
  const shared = !agentFilesOff(value);
  return (
    <div className="agent-choices">
      <label className="choice">
        <input
          type="checkbox"
          checked={shared}
          onChange={(e) => onChange(e.target.checked ? [] : NO_AGENT_FILES)}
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
              checked={shared && value.includes(agent.id)}
              onChange={(e) =>
                onChange(
                  e.target.checked
                    ? [...value.filter((v) => v !== "none" && v !== agent.id), agent.id]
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
