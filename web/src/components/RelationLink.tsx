import type { ViewTableRow } from "../api/types";
import { publicWorkspaceRef } from "../api/client";
import { relationTargetRow } from "./ConfiguredTableCellReadOnly";
import { NoteLinkPreview } from "./notePreview/NoteLinkPreview";
import { RelationStatus } from "./RelationStatus";
import type { OpenMode } from "./useNoteTabs";
import { type RelationFact, relationTitle } from "./viewProfile";

type OpenRow = (row: ViewTableRow, mode?: OpenMode) => void;

/** A linked record: its status mark and its title. */
export function RelationLink({
  row,
  value,
  onOpenRow,
}: {
  row: ViewTableRow;
  value: RelationFact["values"][number];
  onOpenRow: OpenRow;
}) {
  const title = relationTitle(value);
  const target = value.ref ? publicWorkspaceRef(value.ref) : "";
  const status = <RelationStatus status={value.status} />;

  if (!target) {
    return (
      <span>
        {status}
        {title}
      </span>
    );
  }

  return (
    // A link inside a draggable card must not start the card's drag.
    <span className="link-secondary" data-configured-relation-link>
      {status}
      <NoteLinkPreview
        target={target}
        from={row.ref.notePath || row.path}
        open={(next, mode) =>
          onOpenRow(
            relationTargetRow(next, next === target ? title : undefined, value.ref),
            mode === "beside" ? "beside" : "activate",
          )
        }
      >
        {title}
      </NoteLinkPreview>
    </span>
  );
}
