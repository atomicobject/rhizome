// The agent's thoughts and tool calls between its messages: one line showing
// the latest action while they happen, and what they came to afterwards. The
// line opens to its steps, and each step to its command, diff, or output.
import {
  Brain,
  ChevronRight,
  FileText,
  Search,
  ShieldCheck,
  SquarePen,
  Terminal,
  Wrench,
} from "lucide-react";
import { type ReactNode, useState } from "react";

import { isString, type JsonValue } from "../../api/parse";
import type { AgentEvent } from "../../api/types";
import { DiffStat, FileDiff } from "../FileDiff";
import { AssistantMarkdown } from "../markdown/AssistantMarkdown";
import type { RequestOutcome } from "./subagentTimeline";
import {
  displayCommand,
  stepFailed,
  type StepKind,
  type StepLine,
  stepLine,
  summarizeSteps,
} from "./workSteps";

const STEP_ICONS = {
  edit: SquarePen,
  run: Terminal,
  read: FileText,
  search: Search,
  tool: Wrench,
  thought: Brain,
  approval: ShieldCheck,
} satisfies Record<StepKind, typeof Wrench>;

export function preview(value: JsonValue | undefined): string {
  if (value === undefined || value === null) return "";

  if (isString(value)) return value;

  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

/** One line of the log. It is a button when there is more to show. */
function WorkRow({
  kind,
  live = false,
  failed,
  trailing,
  title,
  open,
  onToggle,
  children,
}: {
  kind: StepKind;
  live?: boolean;
  /** "failed", or how many of a group's steps did. */
  failed?: string;
  trailing?: ReactNode;
  title?: string;
  open: boolean;
  onToggle?: () => void;
  children: ReactNode;
}) {
  const Icon = STEP_ICONS[kind];

  const line = (
    <>
      <Icon className="work-row__icon" aria-hidden="true" />
      <span className="work-row__label">{children}</span>
      {trailing}
      {failed ? <span className="work-row__failed">{failed}</span> : null}
      {onToggle ? <ChevronRight className="work-row__chevron" aria-hidden="true" /> : null}
    </>
  );

  const className = `work-row${live ? " is-live" : ""}`;

  return onToggle ? (
    <button
      type="button"
      className={className}
      title={title}
      aria-expanded={open}
      onClick={onToggle}
    >
      {line}
    </button>
  ) : (
    <div className={className} title={title}>
      {line}
    </div>
  );
}

const StepLabel = ({ line }: { line: StepLine }) => (
  <>
    {line.verb}
    {line.target ? " " : null}
    {line.code ? <code>{line.target}</code> : line.target}
  </>
);

/** What a step did, or nothing when its line already says it all. */
function stepDetails(event: AgentEvent): ReactNode {
  const { result, content } = event;

  if (event.type === "reasoning")
    return content?.trim() ? (
      <div className="work-step__thought">
        <AssistantMarkdown>{content}</AssistantMarkdown>
      </div>
    ) : null;

  const command = event.type === "command-execution" ? displayCommand(result?.command ?? "") : "";
  const input = command || event.type === "file-change" ? "" : preview(result?.input);
  const output = preview(result?.output).trimEnd();

  if (!command && !input && !output && !result?.diff) return null;

  return (
    <div className="work-step__details">
      {command ? (
        <pre>
          <span className="work-step__prompt" aria-hidden="true">
            ${" "}
          </span>
          {command}
          {output ? <span className="work-step__output">{`\n${output}`}</span> : null}
        </pre>
      ) : null}
      {result?.diff ? <FileDiff diff={result.diff} /> : null}
      {input ? <pre>{input}</pre> : null}
      {output && !command ? <pre className="work-step__output">{output}</pre> : null}
      {result?.truncated ? <p>The rest of the output was not kept.</p> : null}
      {result?.exitCode ? <p>Exit code {result.exitCode}</p> : null}
    </div>
  );
}

function WorkStep({
  event,
  live,
  outcome,
}: { event: AgentEvent; live: boolean } & {
  outcome?: RequestOutcome;
}) {
  const [open, setOpen] = useState(false);
  const line = stepLine(event, live, outcome === "deny");
  const details = stepDetails(event);

  return (
    <div className="work-step">
      <WorkRow
        kind={line.kind}
        live={live}
        failed={line.failed ? "failed" : undefined}
        trailing={event.type === "file-change" ? <DiffStat diff={event.result?.diff} /> : null}
        title={event.result?.paths?.join("\n") || event.result?.cwd}
        open={open}
        onToggle={details ? () => setOpen(!open) : undefined}
      >
        <StepLabel line={line} />
      </WorkRow>
      {open ? details : null}
    </div>
  );
}

export function WorkLog({
  steps,
  live,
  outcomes,
}: {
  steps: AgentEvent[];
  live: boolean;
  outcomes: Map<string, RequestOutcome>;
}) {
  const [open, setOpen] = useState(false);
  const latest = steps.at(-1);

  if (!latest) return null;

  const step = (event: AgentEvent, isLive: boolean) => (
    <WorkStep
      key={event.id}
      event={event}
      live={isLive}
      outcome={outcomes.get(event.result?.requestId || "")}
    />
  );

  if (steps.length === 1) return <div className="work-log">{step(latest, live)}</div>;

  const line = live ? stepLine(latest, true) : undefined;
  const kinds = new Set(steps.map((event) => stepLine(event, false).kind));

  for (const quiet of ["thought", "approval"] as const) if (kinds.size > 1) kinds.delete(quiet);
  const [only = "tool"] = kinds;
  const failures = steps.filter(stepFailed).length;

  return (
    <div className="work-log">
      <WorkRow
        kind={line?.kind ?? (kinds.size === 1 ? only : "tool")}
        live={live}
        failed={failures && !live ? `${failures} failed` : undefined}
        open={open}
        onToggle={() => setOpen(!open)}
      >
        {line ? <StepLabel line={line} /> : summarizeSteps(steps)}
      </WorkRow>
      {open ? (
        <div className="work-log__steps">
          {steps.map((event) => step(event, live && event === latest))}
        </div>
      ) : null}
    </div>
  );
}
