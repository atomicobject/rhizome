// Small pieces every Home list shares: a note's type cell, its pin, a link to
// a note, a block's own loading or failed line, and the rows of what changed.
import { useQuery } from "@tanstack/react-query";
import {
  ArrowUpRight,
  Bookmark,
  BookOpen,
  BookmarkCheck,
  Check,
  CheckCheck,
  Layers2,
  type LucideIcon,
} from "lucide-react";
import { useState, type MouseEvent, type ReactNode } from "react";

import { findItems } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import { buildNoteWebHref } from "../lib/content";
import { typeAccentColor } from "../lib/typeAccent";
import { recordTarget } from "./nativeCitation";
import {
  Band,
  DayTile,
  LeafItem,
  Mark,
  Row,
  RowAction,
  SectionBody,
  type LedgerColumn,
  type SectionStatus,
} from "./ledger";
import type { WorkspaceHomeData } from "./useWorkspaceHomeData";
import type { HomeContext } from "./WorkspaceHome";
import {
  MAX_PINS,
  clockTime,
  composition,
  fmt,
  latestChange,
  leadNote,
  localDay,
  plural,
  savedEvents,
  shortDate,
  splitAtMarker,
  type HomeNote,
  type RecentNote,
  type SavedEvent,
} from "./workspaceHomeModel";
import { BESIDE_PAGE } from "../query/indexHold";

const ICON = { size: 16, strokeWidth: 1.5, absoluteStrokeWidth: true, "aria-hidden": true };

export const HomeIcon = ({ icon: Icon }: { icon: LucideIcon }) => <Icon {...ICON} />;

/**
 * A note as a Home list shows it, whichever read it came from. Its type is null
 * when it has none, and undefined until Home has looked it up.
 */
export type ListedNote = HomeNote & {
  type: string | null | undefined;
  updatedAt: number | null;
};

/** The folder that holds a note, in full, or "" at the top level. */
export const folderOf = (path: string) => path.split("/").slice(0, -1).join("/");

/** "pkg/…/references": the two ends of a deep folder say more than its start. */
function shortFolder(path: string) {
  const parts = folderOf(path).split("/");

  return parts.length > 2 ? `${parts[0]}/…/${parts.at(-1)}` : parts.join("/");
}

/** A note's type in its colour; the folder says more for a note without one. */
export function TypeCell({ type, path, home }: Pick<ListedNote, "type" | "path"> & Homed) {
  if (type === undefined) return null;

  const label = home.typeLabel(type);

  if (type && label)
    return <Mark kind="type" color={typeAccentColor(type)} label={label} showLabel />;

  return (
    <span className="workspace-home__folder" title={folderOf(path) || undefined}>
      <Mark kind="type" fill="ring" label="No type" />
      {folderOf(path) ? <code>{shortFolder(path)}</code> : "Top folder"}
    </span>
  );
}

type Homed = Pick<HomeContext, "home">;

export const GuideMark = () => <HomeIcon icon={BookOpen} />;

/**
 * The mark column's bookmark: solid for a pinned note, and there to pin any
 * other on hover. `resting` is what an unpinned note shows until then.
 */
export function PinMark({
  note,
  context,
  resting,
}: {
  note: HomeNote;
  context: HomeContext;
  resting?: "ring";
}) {
  const pinned = context.pinned.has(note.path);
  const ring = resting && !pinned && <Mark kind="type" fill="ring" label="No type" />;

  if (!context.home.canPin) return ring || null;

  return (
    <button
      type="button"
      className="workspace-home__pin"
      aria-pressed={pinned}
      aria-label={`${pinned ? "Unpin" : "Pin"} ${note.title}`}
      title={pinned ? "Unpin" : pinHint(context)}
      disabled={!pinned && pinsFull(context)}
      onClick={() => context.togglePin(note)}
    >
      <Bookmark {...ICON} fill={pinned ? "currentColor" : "none"} />
      {ring}
    </button>
  );
}

export const pinsFull = (context: Pick<HomeContext, "pinned">) => context.pinned.size >= MAX_PINS;

export const pinHint = (context: Pick<HomeContext, "pinned">) =>
  pinsFull(context) ? `${MAX_PINS} notes are pinned. Unpin one to pin another.` : "Pin";

/** What chat reads when someone attaches a note from Home. */
export function citeNote(note: ListedNote, typeLabel: string | undefined) {
  const values: Record<string, string> = {};

  if (typeLabel) values.type = typeLabel;

  if (note.updatedAt !== null) values.changed = new Date(note.updatedAt).toISOString();

  return JSON.stringify(recordTarget(note.title, { notePath: note.path, kind: "NOTE" }, values));
}

/** What every row that is a note shares: its link, its opening, and what chat reads. */
export const noteRow = (note: ListedNote, context: HomeContext) => ({
  title: note.title,
  href: buildNoteWebHref(note.path),
  onOpen: (options: { beside: boolean }) => context.open(note.path, options),
  "data-rhizome-cite": citeNote(note, context.home.typeLabel(note.type)),
});

/** A note named in a leaf. */
export function NoteLink({ note, context }: { note: HomeNote; context: HomeContext }) {
  return (
    <a
      href={buildNoteWebHref(note.path)}
      title={note.path}
      onClick={(event: MouseEvent) => {
        if (event.shiftKey || event.altKey) return;
        event.preventDefault();
        context.open(note.path, { beside: event.metaKey || event.ctrlKey });
      }}
    >
      {note.title}
    </a>
  );
}

export const NoteItems = ({
  notes,
  context,
}: {
  notes: readonly HomeNote[];
  context: HomeContext;
}) => (
  <ul>
    {notes.map((note) => (
      <LeafItem key={note.path}>
        <NoteLink note={note} context={context} />
      </LeafItem>
    ))}
  </ul>
);

/** A block that is still loading or failed, in the column where its titles would be. */
export function BlockState({ status, what }: { status: SectionStatus; what: string }) {
  return (
    <div role="row" className="rz-grid workspace-home__state">
      <div role="cell">
        <SectionBody status={status} what={what} />
      </div>
    </div>
  );
}

/** One quiet line after a list, in the column where its titles sit. */
export const ListNote = ({ children }: { children: ReactNode }) => (
  <div role="row" className="rz-grid workspace-home__state">
    <div role="cell">{children}</div>
  </div>
);

/** The quieter line under an answer: what moved, or what to do next. */
export const Moved = ({ children }: { children: ReactNode }) => (
  <p className="workspace-home__moved">{children}</p>
);

export const TextButton = ({ onClick, children }: { onClick: () => void; children: ReactNode }) => (
  <button type="button" className="rz-text-button" onClick={onClick}>
    {children}
  </button>
);

/** A quiet button on a band or beside the answer. */
export function QuietButton({
  icon,
  onClick,
  disabled,
  title,
  children,
}: {
  icon?: LucideIcon;
  onClick: () => void;
  disabled?: boolean;
  title?: string;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      className="workspace-home__tool"
      title={title}
      disabled={disabled}
      onClick={onClick}
    >
      {icon && <HomeIcon icon={icon} />}
      <span>{children}</span>
    </button>
  );
}

const pinnedNote = (note: HomeNote, context: HomeContext) => context.pinned.has(note.path);

const together = (event: SavedEvent) => event.notes.length > 1;

/**
 * What changed, newest first. A day's date hangs once beside its first row,
 * and notes saved together share one row; their leaf lists them all.
 */
export function changedRows(
  events: readonly SavedEvent[],
  context: HomeContext,
  onCaughtUp?: (time: number) => void,
) {
  let last = "";

  return events.map((event) => {
    const day = event.at === null ? "" : localDay(event.at);
    const first = day !== last;
    last = day;
    const { at } = event;

    const shared = {
      id: event.key,
      mark: first && day ? <DayTile date={day} /> : undefined,
    };

    const caughtUp = onCaughtUp && at !== null && (
      <RowAction
        icon={<HomeIcon icon={BookmarkCheck} />}
        label="Caught up to here"
        onClick={() => onCaughtUp(at)}
      />
    );

    const time = at !== null && (
      <time dateTime={new Date(at).toISOString()} title={new Date(at).toLocaleString()}>
        {clockTime(at)}
      </time>
    );

    if (!together(event)) {
      const [note] = event.notes;

      return (
        <Row
          key={event.key}
          {...shared}
          {...noteRow(note, context)}
          actions={
            <>
              {caughtUp}
              {context.home.canPin && (
                <RowAction
                  icon={
                    <Bookmark
                      {...ICON}
                      fill={pinnedNote(note, context) ? "currentColor" : "none"}
                    />
                  }
                  label={pinnedNote(note, context) ? "Unpin" : pinHint(context)}
                  disabled={!pinnedNote(note, context) && pinsFull(context)}
                  onClick={() => context.togglePin(note)}
                />
              )}
              <RowAction
                icon={<HomeIcon icon={ArrowUpRight} />}
                label={`Open ${note.title}`}
                onClick={() => context.open(note.path, { beside: false })}
              />
            </>
          }
        >
          <TypeCell type={note.type} path={note.path} home={context.home} />
          {time}
        </Row>
      );
    }

    const lead = leadNote(event.notes);

    return (
      <Row
        key={event.key}
        {...shared}
        title={
          <span className="workspace-home__pair">
            <span>{lead.title}</span> <span>and {fmt(event.notes.length - 1)} more</span>
          </span>
        }
        detail={eventDetail(event.notes, lead, context)}
        actions={caughtUp || undefined}
      >
        <span className="workspace-home__together">
          <HomeIcon icon={Layers2} />
          Together
        </span>
        {time}
      </Row>
    );
  });
}

const eventDetail = (notes: readonly RecentNote[], lead: RecentNote, { home }: Homed) =>
  notes.some((note) => note.type)
    ? composition(notes, home.names)
    : notes
        .filter((note) => note !== lead)
        .slice(0, 6)
        .map((note) => note.title)
        .join(", ");

/** Where the reader said they were caught up. */
export const MarkerBand = ({ marker, now }: { marker: number; now: number }) => (
  <Band
    title="You were caught up here"
    mark={<HomeIcon icon={Check} />}
    note={localDay(marker) === localDay(now) ? clockTime(marker) : shortDate(marker, now)}
  />
);

/** A vault without types shows each note's folder in their place. */
export const noteColumns = (home: WorkspaceHomeData): LedgerColumn[] => [
  { label: "Note" },
  {
    label: home.summary && !home.groups.length ? "Folder" : "Type",
    width: "148px",
    narrow: "hide",
  },
  { label: "Changed", width: "64px", align: "end" },
];

/** What Home could not read for the whole page. A block that failed says so itself. */
export function homePartial(home: WorkspaceHomeData) {
  const failed = [
    home.pins.error && {
      text: "Your pins and guide could not be read or saved.",
      retry: () => void home.pins.retry(),
    },
    home.marker.error && {
      text: "Your place in the changes could not be read or saved.",
      retry: () => void home.marker.retry(),
    },
    home.summaryQuery.isError && {
      text: "Counts and types could not be loaded.",
      retry: () => void home.summaryQuery.refetch(),
    },
  ].filter((each) => each !== false && each !== null);

  return failed.length
    ? {
        partial: failed.map((each) => each.text).join(" "),
        onRetry: () => {
          for (const each of failed) each.retry();
        },
      }
    : {};
}

/** The reader's marker, and moving it to a time a read showed. */
export function useCaughtUp({ home }: Pick<HomeContext, "home">) {
  const marker = home.marker.value;
  // Only a settled read that succeeded can say nothing changed or move the marker:
  // a refresh in flight may hold changes the cached list does not show.
  const loaded = home.recent.isSuccess && !home.recent.isFetching;
  // Caught up means up to the newest change this read showed, never the clock.
  const latest = latestChange(home.recentList, marker);
  const upToDate = latest === null || latest === marker;

  const catchUp = (time: number) => void home.marker.update(() => time).catch(() => {});

  return {
    marker,
    catchUp: home.canPin && loaded ? catchUp : undefined,
    button: home.canPin && (
      <QuietButton
        icon={CheckCheck}
        disabled={!loaded || upToDate}
        title={
          !loaded
            ? "Available once recent changes load"
            : upToDate
              ? "You are caught up with everything listed here"
              : "Remember this point, so the next changes stand out"
        }
        onClick={() => latest !== null && catchUp(latest)}
      >
        Mark caught up
      </QuietButton>
    ),
  };
}

/** The recent notes as events, on each side of the reader's marker. */
export function changedEvents(notes: readonly RecentNote[], marker: number | null) {
  const { after, before } = splitAtMarker(notes, marker);

  return { after: savedEvents(after), before: savedEvents(before) };
}

/** The bounded list says so, and every other note is one step away. */
export const OlderChanges = ({ home, go }: Pick<HomeContext, "home" | "go">) =>
  home.recentTotal > home.recentList.length && (
    <ListNote>
      These are the newest {fmt(home.recentList.length)} of {plural(home.recentTotal, "note")}.{" "}
      <TextButton onClick={() => go({ mode: "map", map: "folders" })}>
        Every note by folder
      </TextButton>
    </ListNote>
  );

/** Finds a note by name, to choose it. */
export function NotePicker({
  label,
  onChoose,
}: {
  label: string;
  onChoose: (note: HomeNote) => void;
}) {
  const [query, setQuery] = useState("");
  const trimmed = query.trim();

  const matches = useQuery({
    queryKey: [...queryKeys.search.all(), "home-pick", trimmed],
    queryFn: ({ signal }) => findItems(trimmed, { kind: "note", limit: 8, signal }),
    enabled: trimmed !== "",
    placeholderData: (previous) => previous,
    meta: BESIDE_PAGE,
  });

  const items = trimmed === "" ? [] : (matches.data?.items ?? []);

  return (
    <div className="workspace-home__picker">
      <input
        type="search"
        // The picker opens on request, so typing starts at once.
        autoFocus
        aria-label={label}
        placeholder="Find a note"
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      {matches.isError && (
        <SectionBody
          status={{ status: "error", error: matches.error, retry: () => void matches.refetch() }}
          what="matching notes"
        />
      )}
      {items.length > 0 && (
        <ul aria-label="Matching notes">
          {items.map((item) => (
            <li key={item.path}>
              <button
                type="button"
                onClick={() => onChoose({ path: item.path, title: item.title || item.path })}
              >
                <span>{item.title || item.path}</span>
                <code>{item.path}</code>
              </button>
            </li>
          ))}
        </ul>
      )}
      {trimmed !== "" && matches.isSuccess && !matches.isFetching && items.length === 0 && (
        <p className="rz-quiet">No note has that name.</p>
      )}
    </div>
  );
}
