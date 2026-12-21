import { ArrowUpRight, ChevronLeft, ChevronRight, Wrench } from "lucide-react";
import type { ReactNode } from "react";

import type { ValidationActionSnapshot, ValidationDiagnostic } from "../../api/types";
import { sendToChatPane } from "../ChatDrawer";
import { Ask, Leaf, LeafAction, Section } from "../ledger";
import { diagnosticTarget } from "../nativeCitation";
import { candidateTypes, checkLabel, issueHelp, issueLabel, safetyLabel } from "./issueLabels";
import { diagnosticNoteTarget } from "./issueNavigation";

const ICON = {
  size: 16,
  strokeWidth: 1.5,
  absoluteStrokeWidth: true,
  "aria-hidden": true,
} as const;

/** Repairs the browser can stage; the rest are guidance for an agent. */
export const isStageable = (action: ValidationActionSnapshot | undefined) =>
  action !== undefined && action.safety !== "agent_required";

/** One finding: what the check says, where it is, why it matters, and how to fix it. */
export function FindingLeaf({
  diagnostic,
  actions,
  updating,
  canReview,
  staging,
  selectedActions,
  onToggleAction,
  onReview,
  onOpenNote,
  onOpenCase,
  position,
  total,
  onPrevious,
  onNext,
}: {
  diagnostic: ValidationDiagnostic;
  actions: ValidationActionSnapshot[];
  /** A newer result is loading, so this finding's repairs may be gone. */
  updating: boolean;
  /** The browser can review repairs; without a repair plan it only lists them. */
  canReview: boolean;
  staging: boolean;
  selectedActions: ReadonlySet<string>;
  onToggleAction: (id: string) => void;
  onReview: (actionIds: string[]) => void;
  onOpenNote: (path: string) => void;
  /** Opens the case this finding belongs to, where a type can be chosen for all of it. */
  onOpenCase?: () => void;
  position: number;
  total: number;
  onPrevious: () => void;
  onNext: () => void;
}) {
  const target = diagnosticNoteTarget(diagnostic);
  const path = diagnostic.primaryPath || diagnostic.affectedPaths?.[0];
  const help = issueHelp(diagnostic.code);
  const kind = issueLabel(diagnostic.code);
  const message = diagnostic.message || "This item does not satisfy the selected validation check.";
  const others = diagnostic.affectedPaths?.filter((other) => other !== path) ?? [];
  const stageable = actions.filter(isStageable);
  const types = candidateTypes(diagnostic);

  return (
    <Leaf
      kind={checkLabel(diagnostic.check)}
      aside={
        <nav className="problems-nav" aria-label="Issue navigation">
          <button
            type="button"
            onClick={onPrevious}
            disabled={position <= 0}
            aria-label="Previous issue"
            title="Previous issue (K)"
          >
            <ChevronLeft {...ICON} />
          </button>
          <span>
            {position + 1} / {total}
          </span>
          <button
            type="button"
            onClick={onNext}
            disabled={position >= total - 1}
            aria-label="Next issue"
            title="Next issue (J)"
          >
            <ChevronRight {...ICON} />
          </button>
        </nav>
      }
      title={kind}
      sentence
      lead={
        <p
          data-cite-issue-key={diagnostic.issueKey}
          data-rhizome-cite={JSON.stringify(diagnosticTarget(diagnostic, kind))}
        >
          {message}
        </p>
      }
      facts={[
        {
          label: "File",
          value: path && (
            <button
              type="button"
              className="problems-path"
              disabled={!target}
              onClick={() => target && onOpenNote(target)}
            >
              {path}
            </button>
          ),
        },
        { label: "Where", value: diagnostic.location && formatLocation(diagnostic.location) },
        { label: "Field", value: diagnostic.field && <code>{diagnostic.field}</code> },
        {
          label: "Case",
          value: diagnostic.variant?.label !== diagnostic.target && diagnostic.variant?.label,
        },
        { label: "Target", value: diagnostic.target && <code>{diagnostic.target}</code> },
        {
          label: "Source",
          value: diagnostic.source !== path && diagnostic.source,
        },
        { label: "Also in", value: others.length > 0 && others.join(", ") },
      ]}
      actions={
        <>
          {target && (
            <LeafAction
              icon={<ArrowUpRight {...ICON} />}
              shortcut="Enter"
              onClick={() => onOpenNote(target)}
            >
              {target.includes("#issue:") ? "Open at issue" : "Open"}
            </LeafAction>
          )}
          {canReview && !updating && stageable.length > 0 && (
            <LeafAction
              icon={<Wrench {...ICON} />}
              shortcut="F"
              disabled={staging}
              onClick={() => onReview(stageable.map((action) => action.id))}
            >
              Review fix
            </LeafAction>
          )}
          <Ask text={question(diagnostic, kind, message, path)} send={sendToChatPane} />
        </>
      }
    >
      {help && (
        <Section title="What it means">
          <p>
            <IssueHelpText text={help.meaning} />
          </p>
        </Section>
      )}
      <Section title="How to fix">
        {help && (
          <p>
            <IssueHelpText text={help.fix} />
          </p>
        )}
        {types.length > 0 && onOpenCase && (
          <p>
            <button type="button" className="rz-text-button" onClick={onOpenCase}>
              Choose a type for every note in this case
            </button>
          </p>
        )}
        {updating ? (
          <p role="status">
            Updating this finding. Repair actions will appear when current results load.
          </p>
        ) : actions.length ? (
          <div className="problems-repairs">
            {actions.map((action) => (
              <RepairAction
                key={action.id}
                action={action}
                selected={selectedActions.has(action.id)}
                onToggle={onToggleAction}
              />
            ))}
          </div>
        ) : (
          <p className="problems-quiet">No automatic repair is available for this one.</p>
        )}
      </Section>
    </Leaf>
  );
}

function question(diagnostic: ValidationDiagnostic, kind: string, message: string, path?: string) {
  const line = diagnostic.location?.unit === "line" ? `, line ${diagnostic.location.start}` : "";

  return [
    `Help me fix this validation finding${path ? ` in ${path}${line}` : ""}.`,
    `${kind}: ${message}`,
  ].join("\n\n");
}

/** One repair. A stageable one can join a review of several; agent guidance only explains. */
function RepairAction({
  action,
  selected,
  onToggle,
}: {
  action: ValidationActionSnapshot;
  selected: boolean;
  onToggle: (id: string) => void;
}) {
  const issues = action.instanceCount ?? action.issueKeys?.length ?? 1;
  const files = action.affectedPaths?.length ?? 0;
  const [summary, command] = splitNextCommand(action.summary);

  const description = (
    <span>
      <strong>{action.title}</strong>
      <small>
        {safetyLabel(action.safety)}, {issues} {issues === 1 ? "issue" : "issues"}
        {files > 0 && ` in ${files} ${files === 1 ? "file" : "files"}`}
      </small>
      {summary && <span>{summary}</span>}
      {command && <code>{command}</code>}
    </span>
  );

  if (!isStageable(action))
    return (
      <div className="problems-repair" role="note">
        {description}
      </div>
    );

  return (
    <label className="problems-repair">
      <input type="checkbox" checked={selected} onChange={() => onToggle(action.id)} />
      {description}
    </label>
  );
}

/** Agent guidance ends with "Next: <command>"; show the command as code. */
function splitNextCommand(summary?: string): [string, string | null] {
  const match = /^(.*?)\s*Next:\s*(rzm .+)$/s.exec(summary ?? "");

  return match ? [match[1], match[2]] : [summary ?? "", null];
}

function formatLocation(location: NonNullable<ValidationDiagnostic["location"]>) {
  if (location.unit === "line")
    return `Line ${location.start}${location.end > location.start ? `–${location.end}` : ""}`;

  return `Bytes ${location.start}–${location.end}`;
}

export function IssueHelpText({ text }: { text: string }): ReactNode {
  // Odd segments sit between backticks.
  return text.split("`").map((part, index) => (index % 2 ? <code key={index}>{part}</code> : part));
}
