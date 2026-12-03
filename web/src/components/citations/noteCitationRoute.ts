import type { NodeRef } from "../../api/types";
import { buildNotesLocation, parseNotesLocation } from "../notesRoute";
import { parseIssueTarget } from "../validation/issueNavigation";

/** The pane can show a child record, or a different note from the selected navigation item. */
export function noteCitationRoute(
  ref: NodeRef,
  presentation: string | undefined,
  query: string | undefined,
  location: Pick<Location, "pathname" | "search" | "hash">,
) {
  const active = parseNotesLocation(location.pathname, location.search, location.hash);
  const issue = parseIssueTarget(active.fragment);

  const sameNode =
    active.note === ref.notePath &&
    (!active.nodeKind || active.nodeKind === ref.kind) &&
    (active.nodeId
      ? active.nodeId === ref.nodeId
      : !ref.nodeId || active.fragment === ref.fragment) &&
    (!active.structural || active.structural === ref.structuralFingerprint) &&
    (!ref.fragment ||
      active.fragment === ref.fragment ||
      Boolean(active.nodeId && active.nodeId === ref.nodeId));

  if (sameNode && !issue) {
    const params = new URLSearchParams(location.search);

    if (presentation && !params.has("presentation")) params.set("presentation", presentation);

    return location.pathname + "?" + params + location.hash;
  }

  return buildNotesLocation({
    selection: { kind: "all" },
    note: ref.notePath,
    nodeId: ref.nodeId,
    nodeKind: ref.kind === "NOTE" ? undefined : ref.kind,
    structural: ref.structuralFingerprint,
    fragment: ref.fragment,
    presentation: issue ? undefined : presentation,
    query,
  });
}
