// The built-in Files panel (SPEC-0136 R6, SPEC-0128): native host UI docked
// at the bottom of the Notes sidebar, showing the vault's folders and note
// files as an expandable tree. A note opens in Notes; the active note is
// selected and its folders open to reveal it.

import { useQuery } from "@tanstack/react-query";
import { type CSSProperties, useEffect, useLayoutEffect, useMemo, useState } from "react";

import { getNoteFolders } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type { FolderOverview } from "../api/types";
import { DisclosureChevron } from "./DisclosureChevron";
import { buildFolderTree, filePath, type Folder, type FolderTree } from "./folderTree";
import { notifyLocationChange } from "./locationStore";
import { buildNotesLocation, parseNotesLocation } from "./notesRoute";
import { useRail } from "./RailTree";
import { PanelBarItems, usePanelOpen } from "./SidebarPanelSlot";

/** The Files panel's identity, which keeps its height and minimised state. */
export const FILES_PANEL_IDENTITY = "builtin:files";

const EXPANDED_KEY = "rhizome:notes:files-panel:expanded:v1";

export type FileRow = {
  kind: "folder" | "note";
  path: string;
  name: string;
  depth: number;
  /** The notes in a folder and below it. */
  notes?: number;
  /** A folder's expansion; false for a note. */
  open: boolean;
  /** The active note. */
  current: boolean;
};

const basename = (path: string) => path.slice(path.lastIndexOf("/") + 1);

/** The folders holding `notePath`, from the top. */
export function noteFolders(notePath: string): string[] {
  const parts = notePath.replace(/^\/+/, "").split("/").slice(0, -1);

  return parts.map((_, index) => parts.slice(0, index + 1).join("/"));
}

/**
 * The rows the tree shows: under each open folder, its subfolders that hold
 * notes, then its notes, each sorted by name. Code files are left out.
 */
export function fileTreeRows(
  tree: FolderTree,
  isOpen: (folder: string) => boolean,
  currentNote: string | null,
): FileRow[] {
  const current = currentNote?.replace(/^\/+/, "") ?? null;
  const rows: FileRow[] = [];

  const visit = (folder: Folder, depth: number) => {
    for (const child of folder.folders) {
      if (child.notes === 0) continue;
      const open = isOpen(child.path);
      rows.push({
        kind: "folder",
        path: child.path,
        name: basename(child.path),
        depth,
        notes: child.notes,
        open,
        current: false,
      });

      if (open) visit(child, depth + 1);
    }

    const notes = folder.direct
      .flatMap((node) => (node.kind === "note" ? [filePath(node)] : []))
      .sort((a, b) => basename(a).localeCompare(basename(b)));

    for (const path of notes)
      rows.push({
        kind: "note",
        path,
        name: basename(path),
        depth,
        open: false,
        current: path === current,
      });
  };

  visit(tree.root, 0);

  return rows;
}

function openNote(path: string) {
  const current = parseNotesLocation(
    window.location.pathname,
    window.location.search,
    window.location.hash,
  );

  window.history.pushState(
    {},
    "",
    buildNotesLocation({ selection: current.selection, note: path }),
  );
  notifyLocationChange();
}

const NOTE_ICON = "M4 2.5h5.5L12 5v8.5H4zM9.5 2.5V5H12M6 8h4M6 10.5h4";

const LOCATE_ICON =
  "M8 12.5a4.5 4.5 0 1 0 0-9 4.5 4.5 0 0 0 0 9zM8 9a1 1 0 1 0 0-2 1 1 0 0 0 0 2zM8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2";

function Icon({ path, className }: { path: string; className?: string }) {
  return (
    <svg
      className={className}
      viewBox="0 0 16 16"
      aria-hidden="true"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.4"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={path} />
    </svg>
  );
}

type DepthStyle = CSSProperties & { "--files-depth": number };

export function FilesPanel({
  notePath,
  active = true,
  onOpenNote = openNote,
  graph: providedGraph,
  loading = false,
  error = false,
  persistState = true,
}: {
  /** The active note, selected and revealed; null when no note is active. */
  notePath: string | null;
  active?: boolean;
  /** Opens a note in the workspace; without it, the URL names the note. */
  onOpenNote?: (path: string) => void;
  /** Pre-loaded folder graph (e.g. Cloud snapshot); when passed, skips the local API query. */
  graph?: FolderOverview | null;
  loading?: boolean;
  error?: boolean;
  /** Remember folder expansion in localStorage; false keeps expansion in memory only. */
  persistState?: boolean;
}) {
  const open = usePanelOpen();
  const useProvided = providedGraph !== undefined;

  const graph = useQuery({
    queryKey: queryKeys.graph.noteFolders(),
    queryFn: ({ signal }) => getNoteFolders({ signal }),
    enabled: active && open && !useProvided,
  });

  const overview = useProvided ? providedGraph : graph.data;
  const isPending = useProvided ? loading : graph.isPending;
  const isError = useProvided ? error : graph.isError;

  const tree = useMemo(() => (overview ? buildFolderTree(overview) : null), [overview]);
  const { isExpanded, toggle, railProps } = useRail(persistState ? EXPANDED_KEY : null, [], null);

  // Passing open=false to toggle opens the folder.
  const openFolders = () => {
    for (const folder of notePath ? noteFolders(notePath) : []) toggle(folder, false);
  };

  // Opening a note opens the folders above it, as an editor's explorer does;
  // only a new note reveals, or the title row's button.
  useEffect(openFolders, [notePath]);
  const [located, setLocated] = useState(0);

  const rows = tree ? fileTreeRows(tree, (folder) => isExpanded(folder), notePath) : null;
  const currentShown = rows?.some((row) => row.current) ?? false;

  // Once its folders open, a note outside the card's view scrolls to the
  // middle, among its siblings; one already in view stays under the pointer.
  useLayoutEffect(() => {
    const row = currentShown
      ? railProps.ref.current?.querySelector<HTMLElement>('[aria-current="page"]')
      : null;

    const view = row?.closest(".sidebar-panel__body")?.getBoundingClientRect();
    const box = row?.getBoundingClientRect();

    if (!view || !box || (box.top >= view.top && box.bottom <= view.bottom)) return;
    row?.scrollIntoView?.({ block: "center" });
  }, [notePath, located, currentShown, railProps.ref]);

  if (!rows || rows.length === 0) {
    return (
      <p className={`files-panel__state${isPending ? " is-pending" : ""}`}>
        {isPending ? "Loading files…" : isError ? "The files could not be read." : "No notes yet."}
      </p>
    );
  }

  return (
    <nav className="files-panel" aria-label="Files" {...railProps}>
      {notePath && (
        <PanelBarItems
          tools={[
            {
              id: "locate",
              label: "Show the open note",
              icon: <Icon path={LOCATE_ICON} />,
              onSelect: () => {
                openFolders();
                setLocated((times) => times + 1);
              },
            },
          ]}
        />
      )}
      {rows.map((row) => {
        const style: DepthStyle = { "--files-depth": row.depth };
        const folder = row.kind === "folder";

        return (
          <button
            key={`${row.kind}:${row.path}`}
            type="button"
            data-rail-row
            className={`files-panel__row files-panel__row--${row.kind}${row.current ? " is-selected" : ""}`}
            style={style}
            aria-label={folder ? `${row.name} (${row.notes})` : undefined}
            aria-expanded={folder ? row.open : undefined}
            aria-current={row.current ? "page" : undefined}
            title={row.path}
            onClick={() => (folder ? toggle(row.path, row.open) : onOpenNote(row.path))}
          >
            {/* A note's icon takes the caret's slot, so it lines up with its folder siblings. */}
            {folder ? (
              <DisclosureChevron open={row.open} />
            ) : (
              <Icon path={NOTE_ICON} className="files-panel__icon" />
            )}
            <span className="files-panel__label">{row.name.replace(/\.md$/, "")}</span>
            {folder && <span className="files-panel__count">{row.notes}</span>}
          </button>
        );
      })}
    </nav>
  );
}
