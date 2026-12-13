// Where each Knowledge Base view is mounted, so links open it with the right subject. Area views
// sit on the group; the record lists are their type's collection page under Types; trace is a
// hidden standalone page that record pages link to.
export const GROUP = { kind: "group", group: "Knowledge Base" } as const;
const TYPE_LISTS: Record<string, string> = {
  "kb.assertions": "Assertion",
  "kb.concepts": "Concept",
  "kb.sources": "Source",
  "kb.artifacts": "Artifact",
};
// Area views are standalone pages listed under the group in the sidebar; trace is hidden.
const STANDALONE = new Set([
  "kb.overview",
  "kb.explore",
  "kb.decisions",
  "kb.system",
  "kb.delivery",
  "kb.review",
  "kb.trace",
]);
export function contextOf(view: string) {
  if (TYPE_LISTS[view]) return { kind: "type", type: TYPE_LISTS[view] } as const;
  if (STANDALONE.has(view)) return { kind: "standalone" } as const;
  return GROUP;
}
