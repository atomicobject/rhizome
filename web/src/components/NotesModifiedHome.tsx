import { ArrowUpRight, Undo2 } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

import { diffOntologyEditSession } from "../api/publicClient";
import type {
  ModifiedNoteEntry,
  ModifiedNotesResponse,
  OntologyConflict,
  OntologyEditOp,
  OntologyEditSessionResponse,
} from "../api/types";
import { useRecordLocation } from "../views/recordLocation";
import { ChangeLeaf, opName } from "./changes/ChangeLeaf";
import { ViewHeader } from "./ConfiguredViewHeader";
import { DiffStat } from "./FileDiff";
import {
  Answer,
  Band,
  Empty,
  Ledger,
  Names,
  Row,
  RowAction,
  useLedgerSelection,
  type LedgerColumn,
} from "./ledger";
import { normalizeNotePath } from "./notesRoute";
import { StatusIcon } from "./StatusMark";

type Props = {
  session: OntologyEditSessionResponse | null;
  /** The page's view params, which name the open note. */
  viewParams?: string | null;
  active?: boolean;
  onOpenNote: (path: string) => void;
  onReplaceOps: (ops: OntologyEditOp[]) => void;
};

const ICON = {
  size: 16,
  strokeWidth: 1.5,
  absoluteStrokeWidth: true,
  "aria-hidden": true,
} as const;

const COLUMNS: LedgerColumn[] = [
  { label: "Note" },
  { label: "What changes", width: "minmax(130px, .6fr)" },
  { label: "Lines", width: "92px", align: "end" },
];

const NO_NOTES: ModifiedNoteEntry[] = [];

const NO_CONFLICTS: OntologyConflict[] = [];

const plural = (count: number, word: string) => `${count} ${word}${count === 1 ? "" : "s"}`;

/** A path without its place in the note, so an item's edits count for their file. */
const filePath = (path: string) => normalizeNotePath(path.split("#", 1)[0] || path);

/** The value on disk that "Keep mine" accepts as the one it replaces. */
function currentWitness({ currentValues = [], currentValueKind }: OntologyConflict) {
  if (currentValueKind === "list") return { kind: "list" as const, items: currentValues };

  if (currentValueKind === "unset") return { kind: "unset" as const };

  return { kind: "scalar" as const, scalar: currentValues[0] || "" };
}

/** The staged edits' diff, read again after each edit; the last one stays until the next arrives. */
function useStagedDiff(session: OntologyEditSessionResponse | null) {
  const [data, setData] = useState<ModifiedNotesResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<Error | null>(null);
  const [attempt, setAttempt] = useState(0);
  const latestRequest = useRef(0);

  useEffect(() => {
    const ticket = ++latestRequest.current;
    const current = () => latestRequest.current === ticket;

    setError(null);

    if (!session?.sessionId || !session.revision) {
      setData(null);
      setLoading(false);

      return;
    }

    setLoading(true);
    diffOntologyEditSession(
      session.sessionId,
      session.readSnapshot ?? {
        version: 3,
        revision: session.revision || 0,
        sessionId: session.sessionId,
        ops: session.ops || [],
        baseFingerprints: session.baseFingerprints || {},
        baseDocuments: session.baseDocuments || [],
      },
    )
      .then((response) => current() && setData(response))
      .catch(
        (failure) =>
          current() && setError(failure instanceof Error ? failure : new Error("Request failed")),
      )
      .finally(() => current() && setLoading(false));
  }, [session, attempt]);

  return { data, loading, error, retry: () => setAttempt((count) => count + 1) };
}

/** Every note with staged edits: which wait on a choice, and the diff each one saves. */
export function NotesModifiedHome({
  session,
  viewParams,
  active = true,
  onOpenNote,
  onReplaceOps,
}: Props) {
  const { data, loading, error, retry } = useStagedDiff(session);
  const totals = data?.totals;
  const notes = data?.notes ?? NO_NOTES;
  const conflicts = data?.conflicts ?? NO_CONFLICTS;
  const fieldCount = (totals?.setField ?? 0) + (totals?.setLinkField ?? 0);

  const groups = useMemo(() => {
    const known = new Set(notes.map((entry) => entry.path));
    const conflicted = new Set(conflicts.map((conflict) => conflict.notePath));

    // A conflict can name a file that none of the readable edits do.
    const others = [...conflicted].flatMap((path): ModifiedNoteEntry[] =>
      known.has(path) ? [] : [{ path, hasMaterialChange: false }],
    );

    return [
      {
        title: "Needs a choice",
        entries: [...notes.filter((entry) => conflicted.has(entry.path)), ...others],
      },
      {
        title: "Changed on disk since",
        entries: notes.filter((entry) => entry.rebased && !conflicted.has(entry.path)),
      },
      {
        title: "Ready to save",
        entries: notes.filter((entry) => !entry.rebased && !conflicted.has(entry.path)),
      },
    ].filter((group) => group.entries.length > 0);
  }, [conflicts, notes]);

  const entries = useMemo(() => groups.flatMap((group) => group.entries), [groups]);

  const localPaths = useMemo(() => {
    if (data || loading || (session?.revision && !error)) return [];

    return [...new Set(session?.ops?.map((op) => filePath(op.path)))];
  }, [data, loading, session, error]);

  const ids = useMemo(
    () => (localPaths.length ? localPaths : entries.map((entry) => entry.path)),
    [entries, localPaths],
  );

  const location = useRecordLocation(viewParams, active);

  const selection = useLedgerSelection({
    ids,
    value: location.record,
    onChange: location.onRecordChange,
  });

  const open = entries.find((entry) => entry.path === selection.selected);
  const conflictsOf = (path: string) => conflicts.filter((conflict) => conflict.notePath === path);
  const staged = session?.ops ?? [];

  const discardFile = (path: string) =>
    onReplaceOps(staged.filter((op) => filePath(op.path) !== filePath(path)));

  const discardOp = (path: string, id: string | undefined, index: number) => {
    const nth = staged.filter((op) => filePath(op.path) === filePath(path))[index];

    onReplaceOps(staged.filter((op) => (id ? op.id !== id : op !== nth)));
  };

  const keepMine = (conflict: OntologyConflict) =>
    onReplaceOps(
      staged.map((op) =>
        op.id === conflict.operationId
          ? { ...op, expected: { ...op.expected, field: currentWitness(conflict) } }
          : op,
      ),
    );

  const changes = `${plural(totals?.ops ?? 0, "change")} in ${plural(notes.length, "note")}`;

  return (
    <section className="changes-workspace" aria-label="Changes">
      <ViewHeader
        title="Changes"
        count={totals?.ops || undefined}
        about={
          <>
            <span>Edits you staged and have not saved.</span>
            {notes.length > 0 && (
              <span>
                {[
                  plural(notes.length, "note"),
                  plural(totals?.ops ?? 0, "change"),
                  totals?.setNarrative ? `${totals.setNarrative} narrative` : "",
                  fieldCount ? plural(fieldCount, "field") : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
            )}
          </>
        }
      />
      <div className="changes-body">
        <Ledger
          label="Staged changes"
          columns={COLUMNS}
          selection={selection}
          what="staged changes"
          status={
            data || localPaths.length || (!loading && !error)
              ? { status: "ready" }
              : error
                ? { status: "error", error, retry }
                : { status: "loading" }
          }
          partial={
            error &&
            (data
              ? `These changes are from before your last edit. ${error.message}`
              : localPaths.length > 0 && `Showing local edits without a diff. ${error.message}`)
          }
          onRetry={retry}
          answer={
            entries.length > 0 &&
            (conflicts.length > 0 ? (
              <Answer
                live
                mark={<StatusIcon tone="risk" />}
                verdict={`${plural(conflicts.length, "conflict")} ${conflicts.length === 1 ? "needs" : "need"} a choice.`}
              >
                Saving waits until you keep your edit or the version on disk.
              </Answer>
            ) : (
              <Answer live verdict={changes}>
                {totals?.ops === 1 ? "is" : "are"} not saved yet.
              </Answer>
            ))
          }
          leaf={
            open && (
              <ChangeLeaf
                key={open.path}
                entry={open}
                conflicts={conflictsOf(open.path)}
                onOpen={() => onOpenNote(open.path)}
                onDiscardFile={() => discardFile(open.path)}
                onDiscardOp={(id, index) => discardOp(open.path, id, index)}
                onKeepMine={keepMine}
              />
            )
          }
        >
          {groups.flatMap((group) => [
            groups.length > 1 && (
              <Band key={group.title} title={group.title} count={group.entries.length} />
            ),
            ...group.entries.map((entry) => (
              <Row
                key={entry.path}
                id={entry.path}
                mark={
                  conflictsOf(entry.path).length > 0 ? (
                    <StatusIcon tone="risk" />
                  ) : (
                    entry.rebased && <StatusIcon tone="warning" />
                  )
                }
                title={entry.title || entry.path}
                detail={entry.title && entry.path}
                onOpen={() => onOpenNote(entry.path)}
                actions={
                  <>
                    <RowAction
                      icon={<Undo2 {...ICON} />}
                      label={`Discard all changes to ${entry.path}`}
                      onClick={() => discardFile(entry.path)}
                    />
                    <RowAction
                      icon={<ArrowUpRight {...ICON} />}
                      label="Open note"
                      onClick={() => onOpenNote(entry.path)}
                    />
                  </>
                }
              >
                <Names names={[...new Set((entry.ops ?? []).map(opName))]} />
                {entry.diff && <DiffStat diff={entry.diff} />}
              </Row>
            )),
          ])}
          {localPaths.map((path) => (
            <Row
              key={path}
              id={path}
              title={path}
              onOpen={() => onOpenNote(path)}
              actions={
                <RowAction
                  icon={<Undo2 {...ICON} />}
                  label={`Discard all changes to ${path}`}
                  onClick={() => discardFile(path)}
                />
              }
            >
              Local edits
            </Row>
          ))}
          {!loading &&
            !error &&
            entries.length === 0 &&
            (staged.length > 0 ? (
              <Empty key="pending" title="Waiting for the server to confirm your edits">
                {plural(staged.length, "change")} in this tab. The diff will appear after staging.
              </Empty>
            ) : (
              <Empty key="empty" title="Nothing staged">
                Edits you stage in notes and views collect here, each with its diff, for review
                before you save them.
              </Empty>
            ))}
        </Ledger>
      </div>
    </section>
  );
}
