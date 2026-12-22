// All notes' native Home: the first screen, with no setup in any vault. One
// sentence says whether anything needs fixing and what moved, then come the
// notes to go back to, what changed by day, and the vault's groups as one line.
// The open row reads beside the list. Recently changed and Browse all notes
// are Home's other two modes.
import { Folder, List, Search } from "lucide-react";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { vaultLabel } from "../lib/labels";
import type { ViewRuntimeProps } from "../views/ViewHost";
import { HeaderTool, useViewHeaderSlots } from "./ConfiguredViewHeader";
import { relativeAge } from "./ConfiguredTableCellReadOnly";
import { Band, Empty, Leaf, Ledger, Row, sectionStatus, useLedgerSelection } from "./ledger";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { useRecordFinderOpen } from "./useRecordFinderOpen";
import { useWorkspaceHomeData, type WorkspaceHomeData } from "./useWorkspaceHomeData";
import { FindingRows, HomeAnswer, useFindings } from "./WorkspaceHomeHealth";
import { FindingLeaf, GuidePicker, NoteLeaf, TogetherLeaf } from "./WorkspaceHomeLeaf";
import { FolderLeaf, WorkspaceHomeMap, folderName } from "./WorkspaceHomeMap";
import {
  BlockState,
  GuideMark,
  HomeIcon,
  ListNote,
  MarkerBand,
  OlderChanges,
  PinMark,
  QuietButton,
  TypeCell,
  changedEvents,
  changedRows,
  homePartial,
  noteColumns,
  noteRow,
  useCaughtUp,
  type ListedNote,
} from "./WorkspaceHomeParts";
import { WorkspaceHomeRecent } from "./WorkspaceHomeRecent";
import { GUIDE, homeHref, parseHomeRoute, type HomeRoute } from "./workspaceHomeRoute";
import { byFolder, fmt, plural, togglePin, type HomeNote } from "./workspaceHomeModel";

/** Rows Continue shows before "N more". */
const CONTINUE = 6;

/** Pins shown before "N more", so a long reading list never hides a new open. */
const CONTINUE_PINS = 3;

/** A fresh copy has no dates worth a column; its folders have counts. */
const COPY_COLUMNS = [
  { label: "" },
  { label: "", width: "148px", narrow: "hide" },
  { label: "", width: "64px", align: "end" },
] as const;

const folderId = (folder: string) => `folder:${folder}`;

export type HomeContext = {
  home: WorkspaceHomeData;
  services: ViewRuntimeProps["services"];
  route: HomeRoute;
  go: (route: Partial<HomeRoute>, replace?: boolean) => void;
  open: (path: string, options: { beside: boolean }) => void;
  now: number;
  pinned: ReadonlySet<string>;
  togglePin: (note: HomeNote) => void;
};

function navigate(url: string, replace: boolean) {
  const current = `${window.location.pathname}${window.location.search}${window.location.hash}`;

  if (url === current) return;
  window.history[replace ? "replaceState" : "pushState"]({}, "", url);
  notifyLocationChange();
}

/** Home's mode from the URL while its tab shows, held while another tab does. */
function useHomeRoute(active: boolean): HomeRoute {
  const { search } = useLocationSnapshot();
  const held = useRef(GUIDE);

  if (active) held.current = parseHomeRoute(search);

  return held.current;
}

// shortcut: Find a note replays ⌘P for the finder, which owns its open state; give the finder an open command if another caller needs one.
function openFinder() {
  const mac = /Mac|iPhone|iPad/.test(navigator.platform);
  window.dispatchEvent(new KeyboardEvent("keydown", { key: "p", metaKey: mac, ctrlKey: !mac }));
}

export function WorkspaceHome(props: ViewRuntimeProps) {
  const { active, services } = props;
  const route = useHomeRoute(active);
  const mapping = route.mode === "map";
  const home = useWorkspaceHomeData(props, mapping);
  const slots = useViewHeaderSlots();
  const recordOpen = useRecordFinderOpen();

  const context: HomeContext = {
    home,
    services,
    route,
    now: Date.now(),
    // A held key reports late; by then the URL may be another tab's.
    go: (next, replace = false) => active && navigate(homeHref(next), replace),
    open: (path, { beside }) => {
      services.onOpenNote(path, beside ? "beside" : "activate");

      if (beside) recordOpen(path);
    },
    pinned: new Set(home.pins.value.notes.map((note) => note.path)),
    togglePin: ({ path, title }) =>
      void home.pins.update((current) => togglePin(current, { path, title })).catch(() => {}),
  };

  return (
    <div className="workspace-home">
      {slots?.count && home.total !== null && createPortal(fmt(home.total), slots.count)}
      {slots?.subtitle && createPortal(<AboutCounts home={home} />, slots.subtitle)}
      {slots?.tools &&
        createPortal(
          <>
            <HeaderTool
              icon={<List size={16} strokeWidth={1.5} aria-hidden="true" />}
              label="Browse all notes"
              aria-pressed={mapping}
              onClick={() => context.go(mapping ? GUIDE : { mode: "map" })}
            />
            <HeaderTool
              icon={<Search size={16} strokeWidth={1.5} aria-hidden="true" />}
              label="Find a note"
              hint="⌘P"
              onClick={openFinder}
            />
          </>,
          slots.tools,
        )}
      {home.total === 0 ? (
        <Ledger label="Notes" columns={COPY_COLUMNS}>
          <Empty title="No notes yet">
            Add Markdown files to this vault and they appear here, with search, folders and recent
            changes.
          </Empty>
        </Ledger>
      ) : mapping ? (
        <WorkspaceHomeMap {...context} />
      ) : route.mode === "recent" ? (
        <WorkspaceHomeRecent {...context} />
      ) : (
        <HomeList {...context} />
      )}
    </div>
  );
}

/** Where Home's counts come from, and what they leave out. */
function AboutCounts({ home }: { home: WorkspaceHomeData }) {
  const untyped = home.summary?.typedNotes ? (home.summary.untypedNotes ?? 0) : 0;

  return (
    <>
      {home.total === null
        ? "Counts come from the notes Rhizome has indexed"
        : `Counts come from the ${plural(home.total, "note")} Rhizome has indexed`}
      {untyped > 0 && `, ${fmt(untyped)} of them without a type`}. A record inside a note counts
      with its note. Changed is when each file was last saved.
      {home.summary?.rebuilding && " The index is rebuilding, so counts may change."}
    </>
  );
}

/** The notes to go back to: the guide, then pins, then what was opened, each once. */
function continueNotes({ home, pinned }: HomeContext) {
  const { guide } = home;

  const listed = (note: HomeNote, type?: string): ListedNote => {
    const indexed = home.indexed(note.path);
    // Without a schema no note has a type, so there is none to look up.
    const unread = type ?? (home.wholeNotesOnly ? null : undefined);

    return {
      path: note.path,
      title: indexed?.title ?? note.title,
      type: indexed ? indexed.type : unread,
      updatedAt: indexed?.updatedAt ?? null,
    };
  };

  const pins = home.pins.value.notes
    .filter((note) => note.path !== guide?.path)
    .map((note) => listed(note));

  const opened = (home.opened.data?.items ?? [])
    .filter((item) => item.path !== guide?.path && !pinned.has(item.path))
    .map((item) => listed({ path: item.path, title: item.title || item.path }, item.type));

  const introduction = guide ? [{ ...listed(guide), title: guide.title }] : [];
  const room = CONTINUE - introduction.length;
  const shownPins = pins.slice(0, Math.max(CONTINUE_PINS, room - opened.length));
  const shown = [...introduction, ...shownPins, ...opened.slice(0, room - shownPins.length)];

  return { all: [...introduction, ...pins, ...opened], shown };
}

function HomeList(context: HomeContext) {
  const { home, route, go, now } = context;
  const { guide } = home;
  const [showAll, setShowAll] = useState(false);
  /** The row whose leaf is choosing the guide. */
  const [choosing, setChoosing] = useState<string | null>(null);
  const findings = useFindings();
  const { marker, button } = useCaughtUp(context);

  const { all, shown } = continueNotes(context);

  // Back, or a link, may name a row past the first few.
  const hidden = !shown.some((note) => note.path === route.selected);
  const expanded = showAll || (hidden && all.some((note) => note.path === route.selected));
  const notes = expanded ? all : shown;

  // A copy has one date for every file, so it is listed by folder: the notes in
  // each when Home has them all in hand, else the folders.
  const { fresh } = home;
  const whole = home.recentTotal <= home.recentList.length;
  const copied = fresh && whole ? byFolder(home.recentList) : [];
  const folders = fresh && !whole ? home.folders : [];
  const changed = changedEvents(fresh ? [] : home.recentList, marker);
  const events = [...changed.after, ...changed.before];
  const changedKey = (path: string) => `changed:${path}`;

  const ids = [
    ...findings.list.map((finding) => finding.id),
    ...notes.map((note) => note.path),
    ...copied.flatMap(([, members]) => members.map((note) => changedKey(note.path))),
    ...folders.map((entry) => folderId(entry.folder)),
    ...events.map((event) => event.key),
  ];

  // The guide is the first thing to read in a new vault; after that, whatever was open last.
  const lastOpened = home.opened.data?.items.at(0)?.path;
  const ready = home.settled && (notes.length > 0 || !home.recent.isPending);

  const selection = useLedgerSelection({
    ids: ready ? ids : LOADING,
    first: lastOpened && ids.includes(lastOpened) ? lastOpened : notes.at(0)?.path,
    value: route.selected,
    onChange: (selected, { replace }) => go({ ...route, selected }, replace),
  });

  const { selected } = selection;

  useEffect(() => setChoosing(null), [selected]);

  const setGuide = (note: HomeNote | null) => {
    setChoosing(null);

    // The new guide opens in its own row, so the choice is seen to have worked.
    if (note) selection.select(note.path);

    // No guide also turns off the suggested one, until the reader chooses again.
    void home.pins
      .update((current) => ({
        ...current,
        intro: note && { path: note.path, title: note.title },
        skipIntro: note === null,
      }))
      .catch(() => {});
  };

  const noteLeaf = (note: ListedNote) =>
    choosing === selected ? (
      <GuidePicker current={guide} onChoose={setGuide} onCancel={() => setChoosing(null)} />
    ) : (
      <NoteLeaf
        note={note}
        guide={note.path === guide?.path}
        context={context}
        onPickGuide={
          note.path === guide?.path
            ? () => setChoosing(selected ?? null)
            : guide
              ? undefined
              : () => setGuide(note)
        }
      />
    );

  const leaf = (): ReactNode => {
    const finding = findings.list.find((each) => each.id === selected);

    if (finding)
      return <FindingLeaf finding={finding} checked={findings.checked} context={context} />;
    const note = notes.find((each) => each.path === selected);

    if (note) return noteLeaf(note);

    const folder = folders.find((each) => folderId(each.folder) === selected);

    if (folder) return <FolderLeaf folder={folder.folder} context={context} />;

    const copy = copied
      .flatMap(([, members]) => members)
      .find((each) => changedKey(each.path) === selected);

    if (copy) return noteLeaf(copy);

    const event = events.find((each) => each.key === selected);

    if (!event)
      return ready ? null : <Leaf title="" status={{ status: "loading" }} what="your notes" />;

    return event.notes.length > 1 ? (
      <TogetherLeaf event={event} context={context} />
    ) : (
      noteLeaf(event.notes[0])
    );
  };

  const opening = home.pins.loading || home.opened.isPending;

  return (
    <Ledger
      label="Home"
      columns={fresh ? COPY_COLUMNS : noteColumns(home)}
      markWidth={22}
      selection={selection}
      leaf={leaf()}
      answer={<HomeAnswer context={context} findings={findings} marker={marker} whole={whole} />}
      foot={<VaultFoot {...context} />}
      {...homePartial(home)}
    >
      {FindingRows({ findings, context })}
      {(notes.length > 0 || opening || home.opened.isError) && (
        <Band title="Continue" count={all.length || undefined}>
          {null}
          {all.length > shown.length && (
            <QuietButton onClick={() => setShowAll(!expanded)}>
              {expanded ? "Show fewer" : `${fmt(all.length - shown.length)} more`}
            </QuietButton>
          )}
        </Band>
      )}
      {notes.map((note) => (
        <Row
          key={note.path}
          id={note.path}
          mark={
            note.path === guide?.path ? <GuideMark /> : <PinMark note={note} context={context} />
          }
          {...noteRow(note, context)}
        >
          {note.path === guide?.path ? (
            <span title={note.path}>Guide, {fileName(note.path)}</span>
          ) : (
            <TypeCell type={note.type} path={note.path} home={home} />
          )}
          {note.updatedAt !== null && !fresh && (
            <time
              dateTime={new Date(note.updatedAt).toISOString()}
              title={new Date(note.updatedAt).toLocaleString()}
            >
              {relativeAge(note.updatedAt, now)}
            </time>
          )}
        </Row>
      ))}
      {(opening || home.opened.isError) && (
        <BlockState
          key="opened"
          status={sectionStatus({ ...home.opened, isPending: opening })}
          what="the notes you opened"
        />
      )}
      {copied.map(([folder, members]) => [
        <Band key={folder} title={folderName(folder || "/")} count={fmt(members.length)} />,
        ...members.map((note) => (
          <Row
            key={note.path}
            id={changedKey(note.path)}
            mark={<PinMark note={note} context={context} resting="ring" />}
            {...noteRow(note, context)}
          >
            {note.type && <TypeCell type={note.type} path={note.path} home={home} />}
          </Row>
        )),
      ])}
      {fresh && !whole && (
        <>
          <Band title="Folders" />
          {folders.map((entry) => (
            <Row
              key={entry.folder}
              id={folderId(entry.folder)}
              mark={<HomeIcon icon={Folder} />}
              title={folderName(entry.folder)}
              onOpen={() => context.services.onOpenSearch?.({ folder: entry.folder })}
            >
              {null}
              {fmt(entry.count)}
            </Row>
          ))}
          {!home.folderCounts.isSuccess && (
            <BlockState status={sectionStatus(home.folderCounts)} what="the folders" />
          )}
        </>
      )}
      {!fresh && (
        <Band title="Changed">
          {null}
          {button}
        </Band>
      )}
      {!fresh &&
        (home.recent.data ? (
          <>
            {home.recent.isError && (
              <BlockState status={sectionStatus(home.recent)} what="newer changes" />
            )}
            {marker !== null && !changed.after.length && <MarkerBand marker={marker} now={now} />}
            {changedRows(changed.after, context)}
            {marker !== null && changed.after.length > 0 && changed.before.length > 0 && (
              <MarkerBand marker={marker} now={now} />
            )}
            {changedRows(changed.before, context)}
            {!events.length && <ListNote>Nothing has changed yet.</ListNote>}
            {OlderChanges({ home, go })}
          </>
        ) : (
          <BlockState status={sectionStatus(home.recent)} what="recent changes" />
        ))}
    </Ledger>
  );
}

/** Keeps the leaf's place while Home learns which note to open in it. */
const LOADING = ["loading"];

const fileName = (path: string) =>
  path
    .split("/")
    .at(-1)
    ?.replace(/\.[^.]+$/, "");

/** The vault's groups on one line, each opening its own page. */
function VaultFoot({ home, services }: HomeContext) {
  if (!home.summary) return null;

  if (!home.groups.length)
    return (
      <p className="workspace-home__foot">
        <b>No note has a type yet.</b> Types give notes fields, lists and views.
      </p>
    );

  const untyped = home.summary.untypedNotes ?? 0;

  return (
    <nav className="workspace-home__foot" aria-label="In this vault">
      <span>In this vault</span>
      {home.groups.map((group) => {
        const view = home.groupHomes.get(group.name);

        return (
          <button
            key={group.name}
            type="button"
            onClick={() =>
              view
                ? services.onOpenView?.(view.id, { kind: "group", group: group.name })
                : services.onSelectGroup?.(group.name)
            }
          >
            <b>{group.label}</b> {fmt(group.count)}
          </button>
        );
      })}
      {untyped > 0 && (
        <button type="button" onClick={() => services.onSelectCollection?.("__untyped__")}>
          <b>No type</b> {fmt(untyped)}
        </button>
      )}
    </nav>
  );
}

/** The vault's display title. */
export const vaultTitle = (name: string | undefined) => (name ? vaultLabel(name) : "All notes");
