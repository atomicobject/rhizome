import type { ViewTableRow } from "../api/types";
import { displayTitle } from "../lib/labels";
import { relationTargetRow } from "./ConfiguredTableCellReadOnly";
import { NoteLinkPreview } from "./notePreview/NoteLinkPreview";
import type { OpenMode } from "./useNoteTabs";

/** The note an embedded record is written in, as a quiet link. Its path stays in the tooltip. */
export function SourceNoteLink({
  row,
  onOpen,
}: {
  row: ViewTableRow;
  onOpen?: (row: ViewTableRow, mode?: OpenMode) => void;
}) {
  const path = row.ref.notePath;

  if (!path) return null;

  const title = sourceNoteTitle(row);

  return (
    <span
      className="configured-view__source-link"
      data-configured-relation-link
      title={path}
      onClick={(event) => event.stopPropagation()}
    >
      {onOpen ? (
        <NoteLinkPreview
          target={path}
          open={(target, mode) =>
            onOpen(relationTargetRow(target), mode === "beside" ? "beside" : "activate")
          }
        >
          {title}
        </NoteLinkPreview>
      ) : (
        title
      )}
    </span>
  );
}

/** A note's title as the list read it, or one made from its file's name. */
export const sourceNoteTitle = (row: ViewTableRow) =>
  displayTitle(row.noteTitle) || fileTitle(row.ref.notePath);

/** "docs/2026-10-07-17-15-desktop-unified-toolbar.md" reads as "Desktop unified toolbar". */
export function fileTitle(path: string) {
  const name = path
    .replace(/^.*\//, "")
    .replace(/\.[a-z0-9]+$/i, "")
    .replace(/^\d{4}-\d{2}-\d{2}(?:-\d{2}-\d{2})?-/, "")
    .replace(/[-_]+/g, " ")
    .trim();

  return name ? name.charAt(0).toUpperCase() + name.slice(1) : path;
}
