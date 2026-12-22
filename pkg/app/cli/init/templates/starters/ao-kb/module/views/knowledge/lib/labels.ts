// Shared text helpers: one copy for every KB view.

import { shortDate } from "./replacements.ts";

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;
/** The plural of a kind's name: "boundary" is "boundaries", "status" is "statuses". */
export const manyOf = (one: string) =>
  /[^aeiou]y$/.test(one) ? one.replace(/y$/, "ies") : /(s|x|ch|sh)$/.test(one) ? `${one}es` : `${one}s`;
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

/** "a, b and c". */
export const listed = (xs: string[]) =>
  xs.length < 2 ? (xs[0] ?? "") : `${xs.slice(0, -1).join(", ")} and ${xs.at(-1)}`;

const SYNCED = /^graphSyncedAt (\S+) is older than (\[\[[^\]]+\]\]) updatedAt (\S+)$/;
/** A line a script wrote, as a reader should see it: links by their records' names, times as days. */
export const plainNote = (text: string, nameOf: (target: string) => string | undefined) =>
  text
    .replace(SYNCED, "synced $1, before $2 changed on $3")
    .replace(/\[\[([^\]|#]+)[^\]|]*(?:\|([^\]]+))?\]\]/g, (_, target: string, alias?: string) =>
      `\u201c${alias ?? nameOf(target.trim()) ?? words(target.split("/").pop())}\u201d`)
    .replace(/\b\d{4}-\d\d-\d\dT[\d:.]+(?:Z|[+-]\d\d:\d\d)/g, (time) => shortDate(time) ?? time);
