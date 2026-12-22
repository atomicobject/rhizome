// Plain words for the model's deterministic check codes and severities. Views show these and keep
// the codes for title attributes and requests.

import { shortDate } from "./replacements.ts";

type CheckLabel = { short: string; sentence: string };

/** Every deterministic check code in lib/modeling-core.mjs, as a short label and a sentence. */
const CHECK_LABELS: Record<string, CheckLabel> = {
  VIOLATED_INVARIANT: { short: "Rule broken", sentence: "A rule has active claims that break it." },
  UNCOVERED_INVARIANT: { short: "Rule not enforced everywhere", sentence: "A rule is not enforced on every surface it applies to." },
  UNLINKED_INVARIANT: { short: "Rule never checked", sentence: "No transition enforces this rule and no check verifies it." },
  UNRESOLVED_HIGH_TENSION: { short: "Risk still open", sentence: "A high-severity risk or tension is still unresolved." },
  FAILING_OR_UNRUN_CHECK: { short: "Check not passing", sentence: "A verification check has failed or has never run." },
  STALE_PROOF: { short: "Proof not passing", sentence: "A formal proof is failing or out of date." },
  MISSING_ACTOR: { short: "Step has no owner", sentence: "A workflow step names no actor and no component that handles it." },
  UNGROUNDED_STEP: { short: "Step lacks evidence", sentence: "A workflow step has no grounded claim behind it." },
  CONTESTED_STEP: { short: "Step is contested", sentence: "A workflow step has open claims that challenge it." },
  NON_MONOTONIC_ORDER: { short: "Step order missing", sentence: "A step has no order number while its siblings do." },
  MISSING_GUARD_ENFORCEMENT: { short: "Guard not tied to a rule", sentence: "A transition has a guard that enforces no rule." },
  ORPHAN_BEHAVIOR_NODE: { short: "State not connected", sentence: "A behavior state takes part in no transition." },
  MISSING_CONTRACT_TARGET: { short: "Contract has no target", sentence: "A contract points at no valid component." },
  UNCONSTRAINED_AGENT_OR_MCP: { short: "Agent without guardrails", sentence: "An agent or tool server has no enforced rule and no passing check." },
  MISSING_PK: { short: "No primary key", sentence: "An entity has no primary key attribute." },
  DATA_MODEL_COLLISION: { short: "Conflicting attribute", sentence: "An entity defines the same attribute in conflicting ways." },
  DUPLICATE_ORIGIN_INFLATION: { short: "Evidence counted twice", sentence: "Several claims for an option cite the same source passage." },
  SINGLE_SPEAKER_CONCENTRATION: { short: "One voice only", sentence: "All the evidence for an option comes from one speaker." },
  PREMATURE_COMMITMENT: { short: "Chosen with open risk", sentence: "An option was chosen while a high-severity tension on it is still open." },
  CROSS_PRODUCT_LEAK: { short: "Crosses products", sentence: "A record references something outside its product's scope." },
  UNGROUNDED_DESIGN_NODE: { short: "Design lacks evidence", sentence: "A design record has no grounded claim behind it." },
  UNVERIFIED_QUOTE: { short: "Quote not verified", sentence: "A cited passage has not been matched to its source." },
  UNSUPPORTED_LOCATOR_SCHEME: { short: "Passage can't be verified", sentence: "Some records cite passages in a form that cannot be checked." },
  DANGLING_RESOLUTION: { short: "Resolved but still open", sentence: "A decision resolves a risk that is still marked open." },
  CIRCULAR_GROUNDING: { short: "Decision rests on its risk", sentence: "A decision cites the same passage as the risk it resolves." },
  TRUNCATED_READ: { short: "Read was cut short", sentence: "Not every record was read, so these checks may be incomplete." },
};

/** "SOME_CODE" or "some-code" as "Some code". */
export function sentenceCase(code: string): string {
  const words = code.replace(/[_-]+/g, " ").trim().toLowerCase();
  return words ? words[0].toUpperCase() + words.slice(1) : "";
}

export const checkLabel = (code: string) => CHECK_LABELS[code]?.short ?? sentenceCase(code);
export const checkSentence = (code: string) => CHECK_LABELS[code]?.sentence ?? `${sentenceCase(code)}.`;

type SeverityTone = "risk" | "warning" | "neutral";

/** A severity as a dot tone and a word: critical and high are red, medium amber, the rest grey. */
export function severity(value?: string | null): { tone: SeverityTone; word: string; level: string } {
  const level = (value ?? "").trim().toLowerCase();
  const tone: SeverityTone =
    level === "critical" || level === "high" ? "risk" : level === "medium" ? "warning" : "neutral";
  return { tone, word: level ? sentenceCase(level) : "", level };
}

// ---- Shared text helpers: one copy for every KB view.

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;
/** A link to everything of a kind: "All 12 claims", or "The claim" when there is one. */
export const allOf = (n: number, one: string) => (n === 1 ? `The ${one}` : `All ${plural(n, one)}`);

const SPECIAL_WORDS: Record<string, string> = {
  web_ui: "web UI", mcp_server: "MCP server", mcp_tool: "MCP tool", api: "API", cli: "CLI", sdk: "SDK",
  as_is: "as-is", to_be: "to-be", llm_judge: "LLM judge",
};
/** An authored code as words: `web_ui` -> "web UI", `to_be` -> "to-be". */
export function words(v: string | null | undefined): string {
  const s = (v ?? "").trim();
  if (!s) return "";
  return SPECIAL_WORDS[s.toLowerCase()] ?? s.replace(/[_]+/g, " ").replace(/-/g, " ");
}
/** Prose with its first letter raised, and nothing else changed. */
export const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
/** `words`, capitalized: "Web UI", "To-be". */
export const sentence = (v: string | null | undefined) => {
  const w = words(v);
  return w ? w.charAt(0).toUpperCase() + w.slice(1) : "";
};

const SURFACES: Record<string, string> = { datastore: "Data store", unassigned: "Other" };
/** A surface kind as a heading: "Web UI", "MCP server", "Data store". */
export const surfaceLabel = (surface: string) => SURFACES[surface] ?? sentence(surface);

const SYNCED = /^graphSyncedAt (\S+) is older than (\[\[[^\]]+\]\]) updatedAt (\S+)$/;
/** A line a script wrote, as a reader should see it: links by their records' names, times as days. */
export const plainNote = (text: string, nameOf: (target: string) => string | undefined) =>
  text
    .replace(SYNCED, "synced $1, before $2 changed on $3")
    .replace(/\[\[([^\]|#]+)[^\]|]*(?:\|([^\]]+))?\]\]/g, (_, target: string, alias?: string) =>
      `\u201c${alias ?? nameOf(target.trim()) ?? words(target.split("/").pop())}\u201d`)
    .replace(/\b\d{4}-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d)/g, (time) => shortDate(time) ?? time);
