import { type ReactNode, useMemo } from "react";

import type { NodeWorkspace } from "../api/types";
import { InfoBand, InfoRows, type OpenFn } from "./body/NoteInfoRows";
import { infoRow, noteLinks } from "./body/noteInfoBuckets";
import { effectiveFieldCapability, hasValue } from "./ontologyFieldPicking";
import { useTypeLabel } from "./typeLabels";
import { selectWorkspaceRelationGroups } from "./workspaceGraph";

// "In this effort" names its members as "Effort materials".
function materialsLabel(label: string): string {
  const owner = /^In this (.+)$/.exec(label)?.[1];

  return owner ? `${owner[0].toUpperCase()}${owner.slice(1)} materials` : label;
}

const NONE: ReadonlySet<string> = new Set();

/**
 * What a note is connected to: its workspace's other notes, the notes that
 * link to it, the ones it links to, and its problems. The page itself is not
 * repeated: with `factsShown`, a relation among the page's facts is left out.
 */
export function NotesSidebarInfo({
  workspace,
  onOpen,
  factsShown = false,
  quiet = false,
  before,
}: {
  workspace: NodeWorkspace;
  onOpen: OpenFn;
  factsShown?: boolean;
  /** Shows nothing at all when the note is connected to nothing. */
  quiet?: boolean;
  /** What comes first, such as the page's outline. */
  before?: ReactNode;
}) {
  const typeLabel = useTypeLabel();

  const { materials, from, to, code, onPage } = useMemo(() => {
    const groups = selectWorkspaceRelationGroups(workspace, workspace.focusedNodeId);

    const facts = new Set(
      (workspace.nodes ?? []).flatMap((node) =>
        node.kind === "field" &&
        hasValue(node) &&
        effectiveFieldCapability(node).valueKind === "relation"
          ? [node.field.name]
          : [],
      ),
    );

    return {
      ...noteLinks(workspace, groups, typeLabel, factsShown ? facts : NONE),
      onPage: factsShown && facts.size > 0,
    };
  }, [factsShown, typeLabel, workspace]);

  const path = workspace.node?.notePath || workspace.content?.path || workspace.requestedRef;
  const issues = workspace.content?.assessment?.issues || [];
  const what = workspace.content.source ? "record" : "note";
  const linksOut = to.length > 0 || code.length > 0 || materials.length > 0 || onPage;

  if (quiet && !from.length && !to.length && !code.length && !materials.length && !issues.length)
    return null;

  return (
    <div className="note-info">
      {before}
      {/* An effort's own notes (overview, plan, log) are its most useful group.
          An HTML page links them itself, so there they start closed. */}
      {materials.map((group) => (
        <InfoBand
          key={group.key}
          title={materialsLabel(group.label)}
          count={group.items?.length ?? 0}
          open={group.label === "In this effort" && workspace.content?.format !== "html"}
        >
          {group.ownerTitle && <p className="note-info__owner">{group.ownerTitle}</p>}
          <InfoRows
            rows={(group.items ?? []).map((item) => infoRow(item, typeLabel))}
            from={path}
            onOpen={onOpen}
          />
        </InfoBand>
      ))}
      {from.length > 0 && (
        <InfoBand title="Linked from" count={from.length}>
          <InfoRows rows={from} from={path} onOpen={onOpen} />
        </InfoBand>
      )}
      {to.length > 0 && (
        <InfoBand title="Links to" count={to.length}>
          <InfoRows rows={to} from={path} onOpen={onOpen} />
        </InfoBand>
      )}
      {code.length > 0 && (
        <InfoBand title="Code" count={code.length}>
          <InfoRows rows={code} from={path} onOpen={onOpen} />
        </InfoBand>
      )}
      {issues.length > 0 && (
        <InfoBand title="Problems" count={issues.length}>
          <ul>
            {issues.slice(0, 5).map((issue) => (
              <li
                key={`${issue.code || "issue"}-${issue.message || ""}`}
                className="note-info__problem"
                title={issue.code}
              >
                {issue.message || issue.code || "Unknown issue"}
              </li>
            ))}
          </ul>
        </InfoBand>
      )}
      {from.length === 0 && (
        <p className="note-info__none">
          {linksOut
            ? "Nothing links here."
            : `Nothing links here, and it links to no other ${what}.`}
        </p>
      )}
      {from.length > 0 && !linksOut && (
        <p className="note-info__none">It links to no other {what}.</p>
      )}
    </div>
  );
}
