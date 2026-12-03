import { useEffect, useState } from "react";
import { failure, request, type SetupDecision } from "./api";
import { FileDiff } from "./FileDiff";

export type FileChoices = Record<string, "later" | "take" | "keep">;

type Summaries =
  | { state: "loading" }
  | { state: "ready"; model: string; byPath: Map<string, string> }
  | { state: "failed"; message: string };

const agentNames = { claude: "Claude Code", codex: "Codex", antigravity: "Antigravity" };
// Keeps the request under the bridge's 1 MiB limit and the prompt well inside
// a small model's context: 12 KB per file, 400 KB in all.
const summaryDiffLimit = (files: number) => Math.min(12_000, Math.floor(400_000 / files));

/** Renders a file's diff only while it is open; diffs can be large. */
function Comparison({ path, diff }: { path: string; diff: string }) {
  const [open, setOpen] = useState(false);
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)}>
      <summary>Compare with Rhizome's version</summary>
      {open && <FileDiff path={path} diff={diff} />}
    </details>
  );
}

export function UpgradeDecisions({
  decisions,
  choices,
  onChange,
}: {
  decisions: SetupDecision[];
  choices: FileChoices;
  onChange: (choices: FileChoices) => void;
}) {
  const [summaries, setSummaries] = useState<Summaries>({ state: "loading" });
  useEffect(() => {
    let live = true;
    setSummaries({ state: "loading" });
    const limit = summaryDiffLimit(decisions.length);
    request("change-summary", {
      changes: decisions.map(({ path, kind, diff }) => ({
        path,
        kind,
        diff:
          diff && diff.length > limit
            ? `${diff.slice(0, limit)}\n[diff truncated: the rest of this file's changes are not shown]`
            : diff,
      })),
    }).then(
      (result) => {
        if (!live) return;
        setSummaries({
          state: "ready",
          model: result.model ?? agentNames[result.provider],
          byPath: new Map(result.summaries.map(({ path, summary }) => [path, summary])),
        });
      },
      (cause) => {
        if (live) setSummaries({ state: "failed", message: failure(cause).message });
      },
    );
    return () => {
      live = false;
    };
  }, [decisions]);

  return (
    <div className="upgrade-group">
      <div className="upgrade-decisions-heading">
        <h2>Files to review</h2>
        <button
          onClick={() => onChange(Object.fromEntries(decisions.map(({ path }) => [path, "take"])))}
        >
          Use Rhizome's version for all
        </button>
      </div>
      <p className="hint" role="status">
        {summaries.state === "loading"
          ? "Summarizing the changes…"
          : summaries.state === "ready"
            ? `Summaries written by ${summaries.model}. Check the changes before you choose.`
            : `No summaries: ${summaries.message}`}
      </p>
      {decisions.map((decision) => (
        <div className="upgrade-decision" key={decision.path}>
          <label>
            <span className="path">{decision.path}</span>
            <select
              aria-label={`Choice for ${decision.path}`}
              value={choices[decision.path] ?? "later"}
              onChange={(event) => {
                const value = event.target.value;
                if (value === "later" || value === "take" || value === "keep") {
                  onChange({ ...choices, [decision.path]: value });
                }
              }}
            >
              <option value="later">Decide later</option>
              <option value="take">Use Rhizome's version</option>
              <option value="keep">Keep mine</option>
            </select>
          </label>
          {summaries.state === "loading" && (
            <p className="upgrade-summary" aria-hidden="true" data-loading />
          )}
          {summaries.state === "ready" &&
            (summaries.byPath.get(decision.path)?.trim() ? (
              <p className="upgrade-summary">
                {summaries.byPath
                  .get(decision.path)!
                  .split("`")
                  .map((part, index) => (index % 2 ? <code key={index}>{part}</code> : part))}
              </p>
            ) : (
              <p className="hint">No summary for this file.</p>
            ))}
          {decision.from && <p className="path">From {decision.from}</p>}
          {decision.kind === "remove" && <p>Rhizome's version removes this file.</p>}
          {!!decision.copies?.length && (
            <p className="hint">
              Also applies to{" "}
              {decision.copies.map((path, index) => (
                <span key={path}>
                  {index > 0 && ", "}
                  <span className="path">{path}</span>
                </span>
              ))}
            </p>
          )}
          {decision.diff && <Comparison path={decision.path} diff={decision.diff} />}
        </div>
      ))}
    </div>
  );
}
