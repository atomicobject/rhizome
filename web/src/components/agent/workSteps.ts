// How a tool call or thought reads in the transcript's work log.
import { isJsonObject, isString, type JsonValue } from "../../api/parse";
import type { AgentEvent } from "../../api/types";
import { humanizeName } from "../../lib/labels";

export type StepKind = "edit" | "run" | "read" | "search" | "tool" | "thought" | "approval";

export type StepLine = {
  kind: StepKind;
  /** "Ran", or "Running" while it does. */
  verb: string;
  target: string;
  /** The target is a command or a pattern, not a name. */
  code: boolean;
  failed: boolean;
};

const VERBS: Record<StepKind, [live: string, done: string]> = {
  edit: ["Editing", "Edited"],
  run: ["Running", "Ran"],
  read: ["Reading", "Read"],
  search: ["Searching for", "Searched for"],
  tool: ["Using", "Used"],
  thought: ["Thinking", "Thought"],
  approval: ["Allowed", "Allowed"],
};

const basename = (path: string) => path.split("/").pop() || path;

/** The command a harness ran, without the login shell it wrapped it in. */
export function displayCommand(command: string): string {
  const wrapped = /^\/bin\/(?:ba|z)?sh -lc (['"])([\s\S]*)\1$/.exec(command);

  return wrapped?.[2] ?? command;
}

const field = (input: JsonValue | undefined, ...names: string[]) => {
  if (!isJsonObject(input)) return "";

  for (const name of names) {
    const value = input[name];

    if (isString(value) && value) return value;
  }

  return "";
};

/** A tool's own name: `mcp__notes__find_page` and `notes/find_page` are both "find_page". */
const toolName = (event: AgentEvent) =>
  (event.result?.name || event.toolName || "").split(/__|\//).pop() || "a tool";

const FILES_SHOWN = 3;

function filesTarget(paths: string[]) {
  const names = [...new Set(paths)].map(basename);
  const more = names.length - FILES_SHOWN;

  return more > 0 ? `${names.slice(0, FILES_SHOWN).join(", ")} and ${more} more` : names.join(", ");
}

/** The files a step read or changed. */
export function stepPaths(event: AgentEvent): string[] {
  if (event.result?.paths?.length) return event.result.paths;
  const path = field(event.result?.input, "file_path", "notebook_path", "path");

  return path ? [path] : [];
}

function describe(event: AgentEvent): Pick<StepLine, "kind" | "target" | "code"> {
  const { result } = event;

  switch (event.type) {
    case "reasoning":
      return { kind: "thought", target: "", code: false };
    case "approval-requested":
      return {
        kind: "approval",
        target: result?.name || event.toolName || "an action",
        code: false,
      };
    case "command-execution":
      return {
        kind: "run",
        target: result?.command ? displayCommand(result.command) : "a command",
        code: Boolean(result?.command),
      };
    case "file-change":
      return { kind: "edit", target: filesTarget(stepPaths(event)) || "files", code: false };
  }

  const name = toolName(event);

  // Antigravity names it mcp_rhizome_session_page_text.
  if (/(^|_)page_text$/.test(name)) return { kind: "read", target: "the page", code: false };
  const paths = stepPaths(event);

  if (/^(read|read_file|view)$/i.test(name) && paths.length)
    return { kind: "read", target: filesTarget(paths), code: false };
  const query = field(result?.input, "pattern", "query", "q");

  if (query && /search|grep|glob|find/i.test(name))
    return { kind: "search", target: query, code: true };

  return { kind: "tool", target: humanizeName(name), code: false };
}

export const stepFailed = ({ result }: AgentEvent) =>
  result?.phase === "failed" || (result?.exitCode ?? 0) !== 0;

export function stepLine(event: AgentEvent, live: boolean, denied = false): StepLine {
  const described = describe(event);
  const finished = ["completed", "failed", "declined"].includes(event.result?.phase ?? "");

  return {
    ...described,
    verb: denied ? "Denied" : VERBS[described.kind][live && !finished ? 0 : 1],
    failed: stepFailed(event),
  };
}

const plural = (count: number, one: string) => `${count} ${one}${count === 1 ? "" : "s"}`;

/** "Edited 2 files, ran 3 commands and read 1 file". */
export function summarizeSteps(steps: AgentEvent[]): string {
  const lines = steps.map((step) => ({ step, kind: describe(step).kind }));
  const acted = lines.filter(({ kind }) => kind !== "thought" && kind !== "approval");

  const only = acted.length === 1 ? acted[0] : undefined;

  if (only) {
    const line = stepLine(only.step, false);

    return `${line.verb} ${line.target}`;
  }

  if (!acted.length) return lines.some(({ kind }) => kind === "thought") ? "Thought" : "Approved";

  const clauses = (["edit", "run", "read", "search", "tool"] as const).flatMap((kind) => {
    const of = acted.filter((line) => line.kind === kind);

    if (!of.length) return [];
    const files = new Set(of.flatMap(({ step }) => stepPaths(step))).size || of.length;

    switch (kind) {
      case "edit":
        return [`edited ${plural(files, "file")}`];
      case "run":
        return [`ran ${plural(of.length, "command")}`];
      case "read":
        return [`read ${plural(files, "file")}`];
      case "search":
        return [`searched ${of.length === 1 ? "once" : `${of.length} times`}`];
      case "tool":
        return [`used ${plural(of.length, "tool")}`];
    }
  });

  const text =
    clauses.length > 1 ? `${clauses.slice(0, -1).join(", ")} and ${clauses.at(-1)}` : clauses[0];

  return text ? text.charAt(0).toUpperCase() + text.slice(1) : "";
}
