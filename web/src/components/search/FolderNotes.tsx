import { ArrowUpRight } from "lucide-react";
import { useMemo, useState } from "react";

import { publicOntologyListItemRef } from "../../api/client";
import { humanizeName } from "../../lib/labels";
import { useTypeAccentKey } from "../../lib/typeAccent";
import { publicTypeName } from "../../lib/typeNames";
import { useRecordLocation } from "../../views/recordLocation";
import { ConfiguredViewFind } from "../ConfiguredViewFind";
import { ViewHeader } from "../ConfiguredViewHeader";
import {
  Answer,
  Empty,
  Ledger,
  Row,
  RowAction,
  sectionStatus,
  useLedgerSelection,
  type LedgerColumn,
} from "../ledger";
import { MiddleTruncate } from "../MiddleTruncate";
import { recordTarget } from "../nativeCitation";
import { PSEUDO_TYPE_ALL } from "../notesRoute";
import {
  ROOT_FOLDER,
  UNTYPED_NOTES,
  folderLabel,
  inFolder,
  listsNotes,
  normalizeSearchQuery,
  resultList,
  useSearchScrollRestoration,
} from "../searchState";
import type { SearchWorkspaceProps } from "../SearchWorkspace";
import { useOntologyTypeQuery } from "../useNotesQueries";
import { shortDate } from "../workspaceHomeModel";
import { pathTail, typeMark } from "./matches";
import { NoteLeaf } from "./NoteLeaf";
import { SearchFilter } from "./SearchFilter";

const COLUMNS: LedgerColumn[] = [
  { label: "Note" },
  { label: "Type", width: "minmax(120px, .4fr)" },
  { label: "Changed", width: "76px", align: "end" },
];

/** Without a Type column, where every row would say the same. */
const UNTYPED_COLUMNS = COLUMNS.filter(({ label }) => label !== "Type");

const NO_COLUMNS = [{}];

const typeLabel = (note: { resolvedType?: string | null }) =>
  humanizeName(publicTypeName(note.resolvedType)) || "Untyped";

/** The notes in a folder, or the notes without a type, newest first. */
export function FolderNotes({
  tab,
  active,
  restoreReady = true,
  editSession = null,
  onRefineSearch,
  onOpenNote,
  onScrollPosition,
}: SearchWorkspaceProps) {
  // Type colours follow the ontology summary, which can load after the notes.
  useTypeAccentKey();
  const folder = tab.filters.folder || "";
  const untyped = tab.filters.noteType === UNTYPED_NOTES;
  const [search, setSearch] = useState("");

  const query = useOntologyTypeQuery(
    untyped ? UNTYPED_NOTES : PSEUDO_TYPE_ALL,
    editSession,
    active,
  );

  const pageRef = useSearchScrollRestoration(tab, active, restoreReady && Boolean(query.data));

  const notes = useMemo(
    () =>
      (query.data?.notes ?? [])
        .filter((note) => !folder || inFolder(note.path, folder))
        .sort((a, b) => (b.updatedAt || 0) - (a.updatedAt || 0)),
    [folder, query.data?.notes],
  );

  const ids = useMemo(() => notes.map((note) => note.path), [notes]);
  const location = useRecordLocation(tab.viewParams, active);

  const selection = useLedgerSelection({
    ids,
    value: location.record,
    onChange: location.onRecordChange,
  });

  const open = notes.find((note) => note.path === selection.selected);
  const where = folder ? ` in ${folderLabel(folder)}` : "";
  const columns = untyped ? UNTYPED_COLUMNS : COLUMNS;
  const title = `${untyped ? "Untyped notes" : "Notes"}${where}`;

  return (
    <main
      ref={pageRef}
      className="search-workspace"
      aria-label={title}
      onScrollCapture={(event) => {
        if (active && event.target === resultList(event.currentTarget))
          onScrollPosition(tab.id, resultList(event.currentTarget)?.scrollTop ?? 0);
      }}
    >
      <ViewHeader
        title={title}
        tools={
          <>
            <SearchFilter
              filters={tab.filters}
              onChange={(filters) => onRefineSearch(tab.id, filters)}
              accepts={listsNotes}
            />
            {/* Ranked search filters by path prefix, which cannot hold to the root's own
                notes, and by note type, which has no untyped filter. */}
            {folder !== ROOT_FOLDER && !untyped && (
              <ConfiguredViewFind
                active={active}
                label="Search this folder"
                placeholder="Search this folder"
                value={search}
                onChange={setSearch}
                onSubmit={() => {
                  if (normalizeSearchQuery(search)) onRefineSearch(tab.id, tab.filters, search);
                }}
              />
            )}
          </>
        }
      />
      <div className="search-body">
        <Ledger
          label={title}
          columns={notes.length > 0 || !query.data ? columns : NO_COLUMNS}
          selection={selection}
          status={query.data ? { status: "ready" } : sectionStatus(query)}
          what="notes"
          answer={
            notes.length > 0 && (
              <Answer verdict={`${notes.length} ${notes.length === 1 ? "note" : "notes"}`}>
                {untyped && "without a type"}
                {where}, newest first.
              </Answer>
            )
          }
          leaf={
            open && (
              <NoteLeaf
                key={open.path}
                target={publicOntologyListItemRef(open)}
                title={open.title || open.path}
                path={open.path}
                kind={typeLabel(open)}
                onOpenNote={onOpenNote}
              />
            )
          }
        >
          {notes.map((note) => {
            const target = publicOntologyListItemRef(note);
            const label = note.title || note.path;

            return (
              <Row
                key={note.path}
                id={note.path}
                mark={!untyped && typeMark(note.resolvedType, typeLabel(note))}
                title={label}
                detail={<MiddleTruncate text={note.path} tail={pathTail(note.path)} />}
                onOpen={({ beside }) => onOpenNote(target, beside ? "beside" : "activate")}
                data-rhizome-cite={JSON.stringify(
                  recordTarget(label, { kind: "NOTE", notePath: note.path }),
                )}
                actions={
                  <RowAction
                    icon={
                      <ArrowUpRight size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />
                    }
                    label="Open note"
                    onClick={() => onOpenNote(target, "activate")}
                  />
                }
              >
                {!untyped && typeLabel(note)}
                {note.updatedAt ? shortDate(note.updatedAt * 1000, Date.now()) : null}
              </Row>
            );
          })}
          {query.data && notes.length === 0 && (
            <Empty key="empty" title={`No ${untyped ? "untyped notes" : "notes"}${where}`}>
              {untyped
                ? "A note without a type shows here until it is given one."
                : "Notes saved in this folder, or in a folder under it, show here."}
            </Empty>
          )}
        </Ledger>
      </div>
    </main>
  );
}
