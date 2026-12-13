// All notes' native Home: where to start in any vault, with no setup. It
// introduces the vault from a note the reader chose (or its README), offers
// the questions that note asks, and ways in by area, group, or folder. The
// side column keeps reading, recent changes, and the note index close. The
// vault map and the catch-up list are Home's other two modes.
import {
  ArrowUpRight,
  BookOpen,
  FileText,
  Folder,
  GitCompareArrows,
  Info,
  LibraryBig,
  List,
  ListChecks,
  Network,
  NotebookTabs,
  PanelsTopLeft,
  Pin,
  Quote,
  Search,
  Boxes,
  TriangleAlert,
  Workflow,
  Layers3,
  ChevronRight,
  Compass,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { createPortal } from "react-dom";

import { isString } from "../api/parse";
import { vaultLabel } from "../lib/labels";
import type { ViewRuntimeProps } from "../views/ViewHost";
import { useViewHeaderSlots } from "./ConfiguredViewHeader";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { useRecordFinderOpen } from "./useRecordFinderOpen";
import { openModeFor } from "./useNoteTabs";
import {
  RECENT_LIMIT,
  useNoteFacts,
  useWorkspaceHomeData,
  type WorkspaceHomeData,
} from "./useWorkspaceHomeData";
import { WorkspaceHomeMap } from "./WorkspaceHomeMap";
import {
  ActionLink,
  BatchRow,
  Dot,
  Glyph,
  ICON,
  IntroductionPicker,
  More,
  CONTINUE,
  PinButton,
  ReadingSections,
  RecentNoteRow,
  Retry,
  Row,
  Section,
  fmt,
  noteDetail,
  plural,
  type OpenNote,
} from "./WorkspaceHomeParts";
import { WorkspaceHomeRecent } from "./WorkspaceHomeRecent";
import { GUIDE, homeHref, parseHomeRoute, type HomeRoute } from "./workspaceHomeRoute";
import {
  MAX_PINS,
  latestByFolder,
  questionTarget,
  recentBatches,
  sortFolders,
  togglePin,
  typeCount,
  typePhrase,
  type ExploreGroup,
  type HomeNote,
  type HomePins,
} from "./workspaceHomeModel";

/** How many recent notes the guide batches: the comps' "Latest 12 notes". */
const LATEST = 12;

const SIDE_BATCHES = 3;

const BARE_RECENT = 5;

const FROM_GROUP_ROWS = 3;

const QUESTIONS = 3;

const AREA_PREVIEW = 6;

const OVERVIEW_VIEW = "workspace.overview";

const QUESTION_ICONS = [GitCompareArrows, Workflow, Network];

const GROUP_ICONS: LucideIcon[] = [
  NotebookTabs,
  LibraryBig,
  BookOpen,
  Layers3,
  Compass,
  PanelsTopLeft,
];

const TYPE_ICONS = [FileText, Quote, Boxes];

export type HomeServices = ViewRuntimeProps["services"];

export type HomeContext = {
  home: WorkspaceHomeData;
  services: HomeServices;
  route: HomeRoute;
  go: (route: Partial<HomeRoute>, replace?: boolean) => void;
  open: OpenNote;
  now: number;
  pinButton: (note: HomeNote) => React.ReactNode;
  updatePins: (change: (current: HomePins) => HomePins) => void;
  /** Opened notes that are not on the reading list, newest first. */
  continueReading: HomeNote[];
  /** "Type · date" lines for opened and pinned notes. */
  continueDetails: ReadonlyMap<string, string>;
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
  const home = useWorkspaceHomeData(props, true);
  const slots = useViewHeaderSlots();
  const recordOpen = useRecordFinderOpen();
  const now = Date.now();

  const go = (next: Partial<HomeRoute>, replace = false) => navigate(homeHref(next), replace);

  const open: OpenNote = (path, event) => {
    const mode = openModeFor(event);

    services.onOpenNote(path, mode);

    if (mode === "beside") recordOpen(path);
  };

  const updatePins = (change: (current: HomePins) => HomePins) =>
    void home.pins.update(change).catch(() => {});

  const pinned = new Set(home.pins.value.notes.map((note) => note.path));

  const pinButton = (note: HomeNote) =>
    home.canPin && (
      <PinButton
        pinned={pinned.has(note.path)}
        title={note.title}
        full={pinned.size >= MAX_PINS}
        onToggle={() => updatePins((current) => togglePin(current, note))}
      />
    );

  const openedItems = home.opened.data?.items ?? [];

  // Opened notes get their own rows, so a full reading list never hides a new open.
  const continueReading: HomeNote[] = openedItems
    .filter((item) => !pinned.has(item.path))
    .slice(0, CONTINUE)
    .map((item) => ({ path: item.path, title: home.titleOf(item.path, item.title || item.path) }));

  const recentByPath = new Map(home.recentList.map((note) => [note.path, note]));
  const openedTypes = new Map(openedItems.map((item) => [item.path, item.type ?? null]));

  const continueDetails = new Map(
    [...continueReading, ...home.pins.value.notes].map((note) => {
      const recent = recentByPath.get(note.path);
      const indexed = home.indexed(note.path);
      const type = recent?.type ?? openedTypes.get(note.path) ?? indexed?.type ?? null;

      return [
        note.path,
        noteDetail(
          {
            type,
            folder: note.path.includes("/") ? note.path.split("/")[0] : "",
            updatedAt: recent?.updatedAt,
          },
          home.typeLabel(type),
          now,
        ),
      ] as const;
    }),
  );

  const context: HomeContext = {
    home,
    services,
    route,
    go,
    open,
    now,
    pinButton,
    updatePins,
    continueReading,
    continueDetails,
  };

  const bare = !home.areaKind && !home.groups.length;
  const searchInBody = bare && !home.intro;

  const header = (
    <>
      {slots?.count &&
        home.total !== null &&
        createPortal(
          <>
            {plural(home.total, "note")}
            {bare && home.folders.length > 0 && (
              <>
                <span className="workspace-home__sep" aria-hidden="true">
                  ·
                </span>
                {plural(home.folders.filter((entry) => entry.folder !== "/").length, "folder")}
              </>
            )}
          </>,
          slots.count,
        )}
      {slots?.tools &&
        createPortal(
          <div className="workspace-home__tools">
            {!searchInBody && (
              <button type="button" className="workspace-home__find" onClick={openFinder}>
                <Search {...ICON} size={15} />
                Find a note
                <kbd>⌘ P</kbd>
              </button>
            )}
            <button
              type="button"
              className="workspace-home__button"
              onClick={() =>
                go({ mode: "map", map: home.areaKind || home.groups.length ? "areas" : "folders" })
              }
            >
              <List {...ICON} size={15} />
              Browse all notes
            </button>
          </div>,
          slots.tools,
        )}
    </>
  );

  if (home.total === 0)
    return (
      <div className="workspace-home">
        {header}
        <div className="workspace-home__body">
          <div className="workspace-home__empty" role="status">
            <h3>No notes yet</h3>
            <p>
              Add Markdown files to this vault and they appear here, with search, folders, and
              recent changes.
            </p>
          </div>
        </div>
      </div>
    );

  return (
    <div className="workspace-home">
      {header}
      <div className={`workspace-home__body is-${route.mode}`}>
        {home.pins.error && (
          <Retry onRetry={() => void home.pins.retry()}>Personal settings are unavailable.</Retry>
        )}
        {home.summaryQuery.isError && (
          <Retry onRetry={() => void home.summaryQuery.refetch()}>
            Vault details could not be loaded.
          </Retry>
        )}
        {home.summary?.rebuilding && (
          <p role="status" className="workspace-home__hint">
            The vault index is rebuilding. Counts may change.
          </p>
        )}
        {route.mode === "map" ? (
          <WorkspaceHomeMap {...context} />
        ) : route.mode === "recent" ? (
          <WorkspaceHomeRecent {...context} />
        ) : (
          <Guide {...context} searchInBody={searchInBody} bare={bare} />
        )}
      </div>
    </div>
  );
}

function Guide(context: HomeContext & { searchInBody: boolean; bare: boolean }) {
  const { home, services, go, open, now, route, searchInBody, bare } = context;
  const latest = home.recentList.slice(0, LATEST);
  const untyped = latest.length > 0 && latest.every((note) => !note.type);
  const batches = useMemo(() => recentBatches(latest, home.names), [latest, home.names]);
  const questions = (home.introText?.questions ?? []).slice(0, QUESTIONS);
  // Groups without areas get the project layout: the largest group's findings beside the groups.
  const project = !home.areaKind && home.groups.length > 0;
  const shownBatches = batches.slice(0, SIDE_BATCHES);

  // Each linked note (or a lone recent change) says what it is about in its own words.
  const factRefs = useMemo(
    () => [
      ...questions
        .filter((question) => question.path !== home.intro?.path)
        .map((question) => question.path),
      ...(project || untyped
        ? []
        : shownBatches.flatMap((batch) => (batch.notes.length === 1 ? [batch.notes[0].path] : []))),
    ],
    [questions, home.intro?.path, project, untyped, shownBatches],
  );

  const facts = useNoteFacts(factRefs).data;

  const mainTypes = (home.summary?.types ?? [])
    .filter((type) => type.role !== "embedded" && type.count > 0)
    .sort((a, b) => b.count - a.count)
    .slice(0, 3);

  const allShown = home.recentList.length >= home.recentTotal;

  return (
    <>
      {searchInBody && <SearchField total={home.total} services={services} />}
      <div
        className={`workspace-home__grid${bare ? " is-bare" : ""}${project ? " is-project" : ""}`}
      >
        <div className="workspace-home__main">
          {home.intro && <Introduction home={home} services={services} open={open} />}
          {questions.length > 0 && (
            <Section
              title="Start with a question"
              action={
                (home.introText?.questions.length ?? 0) > QUESTIONS &&
                home.intro && (
                  <More onClick={() => services.onOpenNote(home.intro?.path ?? "")}>
                    More topics
                  </More>
                )
              }
            >
              <ul className="workspace-home__list">
                {questions.map((question, index) => {
                  const fact = facts?.get(question.path);
                  const target = questionTarget(question);

                  return (
                    <Row
                      key={target}
                      size="lg"
                      symbol={<Glyph icon={QUESTION_ICONS[index % QUESTION_ICONS.length]} />}
                      title={question.text}
                      detail={question.detail ?? fact?.description}
                      hint={target}
                      onOpen={(event) => open(target, event)}
                      edge={<ChevronRight {...ICON} />}
                    />
                  );
                })}
              </ul>
            </Section>
          )}
          <Explore home={home} services={services} go={go} route={route} />
        </div>
        <aside className="workspace-home__side">
          {project ? (
            <>
              <FromGroup home={home} services={services} />
              <ReadingSections context={context} limit={2} showEmptyList />
              <AvailableInformation home={home} />
            </>
          ) : (
            <>
              <ReadingSections context={context} />
              <Section
                title="Recently changed"
                action={
                  latest.length > 0 && (
                    <ActionLink onClick={() => go({ mode: "recent" })}>
                      {untyped
                        ? allShown
                          ? `View all ${fmt(home.recentTotal)}`
                          : `Newest ${fmt(home.recentList.length)}`
                        : `Latest ${plural(latest.length, "note")}`}
                    </ActionLink>
                  )
                }
              >
                {home.recent.isError ? (
                  <Retry onRetry={() => void home.recent.refetch()}>
                    Recent changes could not be loaded.
                  </Retry>
                ) : latest.length === 0 ? (
                  <p className="workspace-home__hint">
                    {home.recent.isLoading ? "Loading…" : "No changes yet."}
                  </p>
                ) : untyped ? (
                  <ul className="workspace-home__list">
                    {latest.slice(0, BARE_RECENT).map((note) => (
                      <RecentNoteRow key={note.path} note={note} now={now} onOpen={open} />
                    ))}
                  </ul>
                ) : (
                  <ul className="workspace-home__list">
                    {shownBatches.map((batch) => (
                      <BatchRow
                        key={batch.key}
                        batch={batch}
                        now={now}
                        onOpen={open}
                        detail={
                          batch.notes.length === 1
                            ? facts?.get(batch.notes[0].path)?.description
                            : null
                        }
                      />
                    ))}
                  </ul>
                )}
              </Section>
              {mainTypes.length > 0 && (
                <Section
                  title="Browse the vault"
                  action={
                    home.hasCatalogView(OVERVIEW_VIEW) && (
                      <ActionLink
                        onClick={() => services.onOpenView?.(OVERVIEW_VIEW, { kind: "workspace" })}
                      >
                        Open Overview
                      </ActionLink>
                    )
                  }
                >
                  <div className="workspace-home__compact">
                    {mainTypes.map((type, index) => {
                      const Icon = TYPE_ICONS[index % TYPE_ICONS.length];

                      return (
                        <button
                          key={type.name}
                          type="button"
                          onClick={() => services.onSelectCollection?.(type.name)}
                        >
                          <Icon {...ICON} size={15} />
                          <span className="num">
                            {typeCount(type.count, type.name, home.names)}
                          </span>
                        </button>
                      );
                    })}
                    <button type="button" onClick={() => go({ mode: "map", map: "folders" })}>
                      <Folder {...ICON} size={15} />
                      Files by folder
                    </button>
                  </div>
                </Section>
              )}
            </>
          )}
          {!home.intro && home.canPin && <StartingPoint home={home} />}
        </aside>
      </div>
    </>
  );
}

/**
 * The project's largest group, in its own words: where the index found
 * problems in its note types, else its largest types. Counts come from the
 * vault summary, so this needs nothing from the group's starter.
 */
function FromGroup({ home, services }: Pick<HomeContext, "home" | "services">) {
  const group = home.groups
    .filter((each) => each.name !== "Other")
    .reduce<ExploreGroup | null>(
      (best, each) => (!best || each.count > best.count ? each : best),
      null,
    );

  if (!group) return null;
  const view = home.groupHomes.get(group.name);

  const findings = group.members
    .filter((member) => member.issueCount > 0)
    .sort((a, b) => b.issueCount - a.issueCount)
    .slice(0, FROM_GROUP_ROWS);

  return (
    <Section
      title={`From ${group.label}`}
      action={
        view && (
          <ActionLink
            onClick={() => services.onOpenView?.(view.id, { kind: "group", group: group.name })}
          >
            Open {view.name}
          </ActionLink>
        )
      }
    >
      <ul className="workspace-home__list">
        {findings.length
          ? findings.map((member) => (
              <Row
                key={member.name}
                symbol={<TriangleAlert {...ICON} />}
                title={`${plural(member.issueCount, "issue")} in ${home.names.get(member.name)?.plural ?? member.label.toLowerCase()}`}
                detail={`${typeCount(member.count, member.name, home.names, member.label.toLowerCase())} in all. Review them in Problems.`}
                onOpen={() => services.onOpenIssues?.({ kind: "type", key: member.name })}
                edge={<ChevronRight {...ICON} size={15} />}
              />
            ))
          : group.members
              .slice(0, FROM_GROUP_ROWS)
              .map((member) => (
                <Row
                  key={member.name}
                  symbol={<ListChecks {...ICON} />}
                  title={typeCount(
                    member.count,
                    member.name,
                    home.names,
                    member.label.toLowerCase(),
                  )}
                  detail={member.description}
                  onOpen={() => services.onSelectCollection?.(member.name)}
                  edge={<ChevronRight {...ICON} size={15} />}
                />
              ))}
      </ul>
    </Section>
  );
}

/** Where Home's counts come from, and what they leave out. Nothing here is assumed about Git. */
function AvailableInformation({ home }: Pick<HomeContext, "home">) {
  const [open, setOpen] = useState(false);
  const untyped = home.summary?.typedNotes ? (home.summary.untypedNotes ?? 0) : 0;

  if (home.total === null) return null;

  return (
    <Section title="Available information">
      <p className="workspace-home__text">
        Counts come from the {plural(home.total, "note")} Rhizome has indexed
        {untyped ? `, ${fmt(untyped)} of them without a note type` : ""}.
      </p>
      <div className="workspace-home__actions">
        <ActionLink icon={Info} onClick={() => setOpen(!open)}>
          About these counts
        </ActionLink>
      </div>
      {open && (
        <ul className="workspace-home__facts">
          <li>Group counts include whole notes only. A record inside a note counts with it.</li>
          <li>Issue counts come from the last vault check. Problems lists each one.</li>
          <li>
            Recently changed orders notes by when each file last changed
            {home.recentTotal > home.recentList.length ? `, newest ${fmt(RECENT_LIMIT)} only` : ""}.
          </li>
        </ul>
      )}
    </Section>
  );
}

/** The introduction: the chosen note's heading and lead, and where to go next. */
function Introduction({ home, services, open }: Pick<HomeContext, "home" | "services" | "open">) {
  const [choosing, setChoosing] = useState(false);
  const chooser = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  const intro = home.intro;

  // Closing the picker hands focus back to the button that opened it.
  useEffect(() => {
    if (choosing || !returnFocus.current) return;
    returnFocus.current = false;
    chooser.current?.focus();
  }, [choosing]);

  if (!intro) return null;

  const close = () => {
    returnFocus.current = true;
    setChoosing(false);
  };

  // Clearing also turns off a suggested introduction, until the reader chooses one.
  const choose = (note: HomeNote | null) =>
    void home.pins
      .update((current) => ({ ...current, intro: note, skipIntro: note === null }))
      .catch(() => {});

  const groupHomes = home.groups.flatMap((group) => {
    const view = home.groupHomes.get(group.name);

    return view?.name === "Home" ? [{ group, view }] : [];
  });

  return (
    <section className="workspace-home__intro" aria-labelledby="workspace-home-intro">
      <h2 id="workspace-home-intro">{home.introText?.heading ?? intro.title}</h2>
      {home.introText?.summary && <p className="is-clamped">{home.introText.summary}</p>}
      {home.introFile.isError && (
        <Retry onRetry={() => void home.introFile.refetch()}>
          The introduction could not be loaded.
        </Retry>
      )}
      {choosing ? (
        <IntroductionPicker
          onChoose={(note) => {
            choose(note);
            close();
          }}
          onCancel={close}
        />
      ) : (
        <div className="workspace-home__credit">
          <BookOpen {...ICON} size={15} />
          <span>Vault guide</span>
          <span className="workspace-home__sep" aria-hidden="true">
            ·
          </span>
          <ActionLink onClick={(event) => open(intro.path, event)}>Open introduction</ActionLink>
          {groupHomes.slice(0, 2).map(({ group, view }) => (
            <span key={group.name} className="workspace-home__credit-item">
              <span className="workspace-home__sep" aria-hidden="true">
                ·
              </span>
              <ActionLink
                icon={ArrowUpRight}
                onClick={() => services.onOpenView?.(view.id, { kind: "group", group: group.name })}
              >
                {group.label} home
              </ActionLink>
            </span>
          ))}
          {home.canPin && (
            <>
              <span className="workspace-home__sep" aria-hidden="true">
                ·
              </span>
              <button
                ref={chooser}
                type="button"
                className="workspace-home__link is-quiet"
                onClick={() => setChoosing(true)}
              >
                Change
              </button>
              {(home.pins.value.intro || home.introSuggested) && (
                <button
                  type="button"
                  className="workspace-home__link is-quiet"
                  onClick={() => choose(null)}
                >
                  Clear
                </button>
              )}
            </>
          )}
        </div>
      )}
    </section>
  );
}

/** Ways in: areas when the vault has an area type, else its groups, else its folders. */
function Explore({
  home,
  services,
  go,
  route,
}: Pick<HomeContext, "home" | "services" | "go" | "route">) {
  if (home.areaKind) {
    const top = home.areas.slice(0, AREA_PREVIEW);

    return (
      <Section
        title="Explore by area"
        action={
          <More onClick={() => go({ mode: "map" })}>All {fmt(home.areaKind.count)} areas</More>
        }
      >
        {home.areaRecords.isError ? (
          <Retry onRetry={() => void home.areaRecords.refetch()}>Areas could not be loaded.</Retry>
        ) : (
          <ul className="workspace-home__pairs">
            {top.map((area, index) => (
              <li key={area.path}>
                <button type="button" onClick={() => go({ mode: "map", selected: area.path })}>
                  <Dot tone={index} />
                  {area.title}
                </button>
              </li>
            ))}
          </ul>
        )}
      </Section>
    );
  }

  if (home.groups.length)
    return (
      <>
        <Section
          title="Explore the vault"
          action={<More onClick={() => go({ mode: "map" })}>All groups</More>}
        >
          <ul className="workspace-home__list">
            {home.groups.map((group, index) => {
              const view = home.groupHomes.get(group.name);
              const views = home.groupViews.get(group.name) ?? [];

              return (
                <Row
                  key={group.name}
                  size="lg"
                  symbol={<Glyph icon={GROUP_ICONS[index % GROUP_ICONS.length]} />}
                  title={group.label}
                  detail={
                    views.length ? (
                      <ViewLinks views={views} services={services} />
                    ) : (
                      typePhrase(group.members, home.names)
                    )
                  }
                  hint={typePhrase(group.members, home.names)}
                  onOpen={() => services.onSelectGroup?.(group.name)}
                  edge={
                    <ActionLink
                      onClick={() =>
                        view
                          ? services.onOpenView?.(view.id, { kind: "group", group: group.name })
                          : services.onSelectGroup?.(group.name)
                      }
                    >
                      {view ? `Open ${view.name}` : "Open"}
                    </ActionLink>
                  }
                />
              );
            })}
            {home.sections.map((section) => (
              <Row
                key={section.name}
                size="lg"
                symbol={<Glyph icon={PanelsTopLeft} />}
                title={section.name}
                detail={<ViewLinks views={section.views} services={services} />}
              />
            ))}
          </ul>
        </Section>
        <Section
          title="Files and notes"
          action={
            home.hasCatalogView(OVERVIEW_VIEW) && (
              <ActionLink
                onClick={() => services.onOpenView?.(OVERVIEW_VIEW, { kind: "workspace" })}
              >
                Open Overview
              </ActionLink>
            )
          }
        >
          <ul className="workspace-home__list">
            <Row
              symbol={<FileText {...ICON} />}
              title={`All ${plural(home.total ?? 0, "note")}`}
              detail="Includes files outside the groups above."
              edge={
                <ActionLink onClick={() => go({ mode: "map", map: "folders" })}>
                  By folder
                </ActionLink>
              }
            />
          </ul>
        </Section>
      </>
    );

  return <FolderList home={home} services={services} go={go} route={route} />;
}

/** "Open Work, Specs or Upkeep.": a group's own views, each a link. */
function ViewLinks({
  views,
  services,
}: {
  views: readonly { id: string; name: string }[];
  services: HomeServices;
}) {
  return (
    <>
      Open{" "}
      {views.map((view, index) => (
        <span key={view.id}>
          {index > 0 && (index === views.length - 1 ? " or " : ", ")}
          <ActionLink onClick={() => services.onOpenView?.(view.id, { kind: "standalone" })}>
            {view.name}
          </ActionLink>
        </span>
      ))}
      .
    </>
  );
}

/**
 * The folders of a vault without note types, by name or by last change. The
 * sort lives in the URL, so Back returns to it.
 */
export function FolderList({
  home,
  services,
  go,
  route,
}: Pick<HomeContext, "home" | "services" | "go" | "route">) {
  const latest = latestByFolder(home.recentList);
  const byLatest = route.sort === "latest";
  const folders = sortFolders(home.folders, latest, byLatest);
  const bounded = home.recentTotal > home.recentList.length;
  const setByLatest = (value: boolean) => go({ ...route, sort: value ? "latest" : "name" }, true);

  return (
    <Section
      title="Folders"
      action={
        <div className="segmented" role="group" aria-label="Sort folders">
          <button type="button" aria-pressed={!byLatest} onClick={() => setByLatest(false)}>
            By name
          </button>
          <button type="button" aria-pressed={byLatest} onClick={() => setByLatest(true)}>
            Last changed
          </button>
        </div>
      }
    >
      {home.folderCounts.isError ? (
        <Retry onRetry={() => void home.folderCounts.refetch()}>Folders could not be loaded.</Retry>
      ) : (
        <ul className="workspace-home__list">
          {folders.map((entry) => {
            const note = latest.get(entry.folder === "/" ? "" : entry.folder);

            return (
              <Row
                key={entry.folder}
                size="lg"
                symbol={<Folder {...ICON} size={19} />}
                title={entry.folder === "/" ? "Vault root" : entry.folder}
                detail={
                  note ? (
                    <>
                      Latest note
                      <span className="workspace-home__sep" aria-hidden="true">
                        ·
                      </span>
                      {note.title}
                    </>
                  ) : (
                    bounded &&
                    `Last changed before the newest ${plural(home.recentList.length, "note")}`
                  )
                }
                onOpen={() => services.onOpenSearch?.({ folder: entry.folder })}
                edge={
                  <>
                    <span className="num">{plural(entry.count, "note")}</span>
                    <ChevronRight {...ICON} size={15} />
                  </>
                }
              />
            );
          })}
        </ul>
      )}
    </Section>
  );
}

function SearchField({ total, services }: { total: number | null; services: HomeServices }) {
  return (
    <form
      role="search"
      className="workspace-home__search"
      onSubmit={(event: FormEvent<HTMLFormElement>) => {
        event.preventDefault();
        const query = new FormData(event.currentTarget).get("q");

        if (isString(query) && query.trim()) services.onOpenSearch?.({ query: query.trim() });
      }}
    >
      <Search {...ICON} size={18} />
      <input
        name="q"
        type="search"
        aria-label="Search notes"
        placeholder={total ? `Search all ${plural(total, "note")}` : "Search notes"}
        autoComplete="off"
      />
      <kbd>⌘ K</kbd>
    </form>
  );
}

/** Asks for an introduction note when the vault has none. */
function StartingPoint({ home }: Pick<HomeContext, "home">) {
  const [choosing, setChoosing] = useState(false);

  return (
    <Section title="Make this your starting point">
      <p className="workspace-home__text">
        Choose a note to introduce the vault. You can change it at any time.
      </p>
      {choosing ? (
        <IntroductionPicker
          onChoose={(note) => {
            void home.pins
              .update((current) => ({ ...current, intro: note, skipIntro: false }))
              .catch(() => {});
            setChoosing(false);
          }}
          onCancel={() => setChoosing(false)}
        />
      ) : (
        <button
          type="button"
          className="workspace-home__button is-start"
          onClick={() => setChoosing(true)}
        >
          <Pin {...ICON} size={15} />
          Choose a note
        </button>
      )}
    </Section>
  );
}

/** The vault's display title. */
export const vaultTitle = (name: string | undefined) => (name ? vaultLabel(name) : "All notes");
