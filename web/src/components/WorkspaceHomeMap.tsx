// Browse all notes: every way into the vault in one list. By type it shows the
// vault's areas, when it has an area-like note type, then each group's types;
// by folder it shows the top-level folders. The open row says what the place
// holds and leads to its full list.
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, FileText, Folder, FolderOpen, PanelsTopLeft } from "lucide-react";
import type { ReactNode } from "react";

import { getTree } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import { typeAccentColor } from "../lib/typeAccent";
import { sendToChatPane } from "./ChatDrawer";
import {
  Answer,
  Ask,
  Band,
  Count,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  Row,
  Section,
  sectionStatus,
  useLedgerSelection,
  type LedgerColumn,
} from "./ledger";
import { ROOT_LIMIT } from "./useWorkspaceHomeData";
import type { HomeContext } from "./WorkspaceHome";
import { NoteLeaf } from "./WorkspaceHomeLeaf";
import {
  BlockState,
  HomeIcon,
  ListNote,
  NoteLink,
  TextButton,
  homePartial,
  noteRow,
  type ListedNote,
} from "./WorkspaceHomeParts";
import {
  fmt,
  latestByFolder,
  plural,
  shortDate,
  sortFolders,
  typePhrase,
  type AreaNode,
  type ExploreGroup,
  type ExploreMember,
  type RecentNote,
} from "./workspaceHomeModel";

const FOLDER_ENTRIES = 12;

/** The untyped list's own name in the Notes URL. */
const UNTYPED = "__untyped__";

const typeId = (type: string) => `type:${type}`;

const typeColumns = (problems: boolean): LedgerColumn[] => [
  { label: "Type" },
  { label: problems ? "Problems" : "", width: "84px", align: "end", narrow: "hide" },
  { label: "Notes", width: "64px", align: "end" },
];

type PlacedArea = { area: AreaNode; depth: number };

const flatten = (areas: readonly AreaNode[], depth = 0): PlacedArea[] =>
  areas.flatMap((area) => [{ area, depth }, ...flatten(area.children, depth + 1)]);

export function WorkspaceHomeMap(context: HomeContext) {
  const { home, route, go } = context;
  const hasPlaces = home.areaKind !== null || home.groups.length > 0;

  const views = hasPlaces && (
    <div className="segmented" role="group" aria-label="List notes by">
      {(["areas", "folders"] as const).map((map) => (
        <button
          key={map}
          type="button"
          aria-pressed={route.map === map}
          onClick={() => go({ mode: "map", map }, true)}
        >
          {map === "folders" ? "Folders" : home.areaKind ? "Areas and types" : "Types"}
        </button>
      ))}
    </div>
  );

  // Folders stand in for types whenever the vault has none.
  return hasPlaces && route.map === "areas" ? (
    <Places context={context} views={views} />
  ) : (
    <Folders context={context} views={views} />
  );
}

function Places({ context, views }: { context: HomeContext; views: ReactNode }) {
  const { home, route, go, services } = context;
  const areas = flatten(home.areas);
  const untyped = home.summary?.untypedNotes ?? 0;
  const types = home.groups.flatMap((group) => group.members.map((member) => ({ group, member })));

  const listed = (area: AreaNode): ListedNote => ({
    path: area.path,
    title: area.title,
    type: home.areaKind?.name ?? null,
    updatedAt: home.indexed(area.path)?.updatedAt ?? null,
  });

  const ids = [
    ...areas.map(({ area }) => area.path),
    ...types.map(({ member }) => typeId(member.name)),
    ...(untyped > 0 ? [typeId(UNTYPED)] : []),
  ];

  const waiting = home.areaKind !== null && home.areaRecords.isPending;
  const select = (selected: string | null, replace = true) => go({ ...route, selected }, replace);

  const selection = useLedgerSelection({
    ids: waiting ? [] : ids,
    value: route.selected,
    onChange: (selected, { replace }) => select(selected, replace),
  });

  const open = areas.find(({ area }) => area.path === selection.selected)?.area;
  const type = types.find(({ member }) => typeId(member.name) === selection.selected);

  const leaf = open ? (
    <NoteLeaf note={listed(open)} context={context}>
      {open.children.length > 0 && (
        <Section title="Inside this area" count={open.children.length}>
          <ul>
            {open.children.map((child) => (
              <LeafItem key={child.path} detail={child.description}>
                <TextButton onClick={() => select(child.path)}>{child.title}</TextButton>
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </NoteLeaf>
  ) : type ? (
    <TypeLeaf group={type.group} member={type.member} context={context} />
  ) : (
    selection.selected === typeId(UNTYPED) && <UntypedLeaf count={untyped} context={context} />
  );

  const typed = home.summary?.typedNotes ?? 0;
  // Problems have a column only when a type has some.
  const problems = types.some(({ member }) => member.issueCount > 0);

  return (
    <Ledger
      label="All notes by type"
      columns={typeColumns(problems)}
      selection={selection}
      leaf={leaf}
      answer={
        <Answer
          verdict={home.total === null ? "All notes." : `${plural(home.total, "note")}.`}
          action={views}
        >
          {untyped > 0
            ? `${fmt(typed)} ${typed === 1 ? "has" : "have"} a type and ${fmt(untyped)} ${untyped === 1 ? "does" : "do"} not.`
            : "Every one has a type."}
        </Answer>
      }
      {...homePartial(home)}
    >
      {home.areaKind && (
        <Band title={home.areaKind.pluralLabel ?? "Areas"} count={fmt(home.areaKind.count)} />
      )}
      {home.areaKind && !home.areaRecords.isSuccess && (
        <BlockState status={sectionStatus(home.areaRecords)} what="the areas" />
      )}
      {areas.map(({ area, depth }) => (
        <Row
          key={area.path}
          id={area.path}
          mark={<Mark kind="type" color={typeAccentColor(home.areaKind?.name ?? "")} label="" />}
          {...noteRow(listed(area), context)}
          title={
            <span style={{ paddingInlineStart: depth * 18 }} data-depth={depth || undefined}>
              {area.title}
            </span>
          }
        />
      ))}
      {home.areasTruncated && (
        <ListNote>
          These are the first {plural(areas.length, "area")} of{" "}
          {fmt(home.areaKind?.count ?? areas.length)}. An area whose parent is not among them stands
          on its own.
        </ListNote>
      )}
      {home.groups.map((group) => [
        <Band key={group.name} title={group.label} count={fmt(group.count)} />,
        ...group.members.map((member) => (
          <Row
            key={typeId(member.name)}
            id={typeId(member.name)}
            mark={<Mark kind="type" color={typeAccentColor(member.name)} label="" />}
            title={pluralName(member, context)}
            onOpen={() => services.onSelectCollection?.(member.name)}
          >
            {member.issueCount > 0 && <Count tone="risk">{fmt(member.issueCount)}</Count>}
            {fmt(member.count)}
          </Row>
        )),
      ])}
      {untyped > 0 && [
        <Band key="none" title="Everything else" />,
        <Row
          key={UNTYPED}
          id={typeId(UNTYPED)}
          mark={<Mark kind="type" fill="ring" label="" />}
          title="Notes without a type"
          onOpen={() => services.onSelectCollection?.(UNTYPED)}
        >
          {null}
          {fmt(untyped)}
        </Row>,
      ]}
    </Ledger>
  );
}

function pluralName(member: ExploreMember, { home }: Pick<HomeContext, "home">) {
  const name = home.names.get(member.name)?.plural ?? member.label;

  return name.charAt(0).toUpperCase() + name.slice(1);
}

/** The newest notes of a place, from the recent changes Home already has. */
function Lately({ notes, context }: { notes: readonly RecentNote[]; context: HomeContext }) {
  if (context.home.fresh || !notes.length) return null;

  return (
    <Section title="Changed lately">
      <ul>
        {notes.slice(0, 6).map((note) => (
          <LeafItem
            key={note.path}
            note={note.updatedAt !== null && shortDate(note.updatedAt, context.now)}
          >
            <NoteLink note={note} context={context} />
          </LeafItem>
        ))}
      </ul>
    </Section>
  );
}

function TypeLeaf({
  group,
  member,
  context,
}: {
  group: ExploreGroup;
  member: ExploreMember;
  context: HomeContext;
}) {
  const { home, services } = context;
  const name = pluralName(member, context);
  const view = home.groupHomes.get(group.name);
  const others = group.members.filter((each) => each !== member);

  return (
    <Leaf
      className="workspace-home__leaf"
      sentence
      kind={
        <>
          <Mark kind="type" color={typeAccentColor(member.name)} label="" />
          Note type
        </>
      }
      title={name}
      lead={member.description}
      facts={[
        { label: "Notes", value: fmt(member.count) },
        {
          label: "Problems",
          value: member.issueCount > 0 && (
            <TextButton onClick={() => services.onOpenIssues?.({ kind: "type", key: member.name })}>
              {plural(member.issueCount, "problem")}
            </TextButton>
          ),
        },
        {
          label: "Group",
          value:
            others.length > 0
              ? `${group.label}, beside ${typePhrase(others, home.names, 4)}`
              : group.label,
        },
      ]}
      actions={
        <>
          <LeafAction
            icon={<HomeIcon icon={ArrowUpRight} />}
            shortcut="Enter"
            onClick={() => services.onSelectCollection?.(member.name)}
          >
            List them all
          </LeafAction>
          <LeafAction
            icon={<HomeIcon icon={PanelsTopLeft} />}
            shortcut="G"
            onClick={() =>
              view
                ? services.onOpenView?.(view.id, { kind: "group", group: group.name })
                : services.onSelectGroup?.(group.name)
            }
          >
            Open group
          </LeafAction>
          <Ask text={`About the ${name.toLowerCase()} in this vault: `} send={sendToChatPane} />
        </>
      }
    >
      <Lately
        notes={home.recentList.filter((note) => note.type === member.name)}
        context={context}
      />
    </Leaf>
  );
}

function UntypedLeaf({ count, context }: { count: number; context: HomeContext }) {
  const { home, services } = context;
  const ambiguous = home.summary?.ambiguousNotes ?? 0;

  return (
    <Leaf
      className="workspace-home__leaf"
      sentence
      kind={
        <>
          <Mark kind="type" fill="ring" label="" />
          No type
        </>
      }
      title="Notes without a type"
      lead="They are indexed and searchable. A type would give them fields, lists and views."
      facts={[
        { label: "Notes", value: fmt(count) },
        { label: "Unclear", value: ambiguous > 0 && `${fmt(ambiguous)} more than one type fits` },
      ]}
      actions={
        <>
          <LeafAction
            icon={<HomeIcon icon={ArrowUpRight} />}
            shortcut="Enter"
            onClick={() => services.onSelectCollection?.(UNTYPED)}
          >
            List them all
          </LeafAction>
          <Ask text="Which of the notes without a type should have one? " send={sendToChatPane} />
        </>
      }
    >
      <Lately notes={home.recentList.filter((note) => note.type === null)} context={context} />
    </Leaf>
  );
}

export const folderName = (folder: string) => (folder === "/" ? "Top folder" : folder);

function Folders({ context, views }: { context: HomeContext; views: ReactNode }) {
  const { home, route, go, services, now } = context;
  const latest = latestByFolder(home.recentList);
  const byLatest = route.sort === "latest";
  const folders = sortFolders(home.folders, latest, byLatest);
  const bounded = home.recentTotal > home.recentList.length;
  const count = folders.filter((entry) => entry.folder !== "/").length;

  const selection = useLedgerSelection({
    ids: folders.map((entry) => entry.folder),
    value: route.selected,
    onChange: (selected, { replace }) => go({ ...route, selected }, replace),
  });

  const newest = (folder: string) => latest.get(folder === "/" ? "" : folder);
  const sortBy = (sort: "name" | "latest") => go({ ...route, map: "folders", sort }, true);

  return (
    <Ledger
      label="All notes by folder"
      columns={[
        {
          label: "Folder",
          sort: byLatest ? undefined : "ascending",
          onSort: () => sortBy("name"),
        },
        {
          label: "Newest change",
          width: "minmax(0, 1.1fr)",
          narrow: "hide",
          sort: byLatest ? "descending" : undefined,
          onSort: () => sortBy("latest"),
        },
        { label: "Notes", width: "64px", align: "end" },
      ]}
      selection={selection}
      leaf={
        selection.selected !== undefined && (
          <FolderLeaf folder={selection.selected} context={context} />
        )
      }
      status={home.total === 0 ? undefined : sectionStatus(home.folderCounts)}
      what="folders"
      answer={
        <Answer
          verdict={`${home.total === null ? "Notes" : plural(home.total, "note")}${home.folderCounts.isSuccess ? ` in ${plural(count, "folder")}` : ""}.`}
          action={views}
        />
      }
      {...homePartial(home)}
    >
      {folders.map((entry) => {
        const note = newest(entry.folder);

        return (
          <Row
            key={entry.folder}
            id={entry.folder}
            mark={<HomeIcon icon={Folder} />}
            title={folderName(entry.folder)}
            onOpen={() => services.onOpenSearch?.({ folder: entry.folder })}
          >
            {note && !home.fresh ? (
              <span title={note.title}>
                {note.updatedAt !== null && `${shortDate(note.updatedAt, now)}, `}
                {note.title}
              </span>
            ) : (
              bounded && !home.fresh && `Before the newest ${fmt(home.recentList.length)} notes`
            )}
            {fmt(entry.count)}
          </Row>
        );
      })}
    </Ledger>
  );
}

export function FolderLeaf({ folder, context }: { folder: string; context: HomeContext }) {
  const { home, services } = context;
  const path = folder === "/" ? undefined : folder;
  // Home has read the top folder already; its folders are the rows beside this.
  const limit = path === undefined ? ROOT_LIMIT : FOLDER_ENTRIES + 1;

  const tree = useQuery({
    queryKey: queryKeys.files.tree(path, limit),
    queryFn: ({ signal }) => getTree(path, limit, { signal }),
  });

  const entry = home.folders.find((each) => each.folder === folder);

  // A folder whose name starts with a dot is an app's own, such as .obsidian.
  const entries = (tree.data?.entries ?? []).filter(
    (item) => item.kind === "note" || (path !== undefined && !item.name.startsWith(".")),
  );

  const list = () => services.onOpenSearch?.({ folder });

  return (
    <Leaf
      className="workspace-home__leaf"
      sentence
      kind={
        <>
          <HomeIcon icon={FolderOpen} />
          Folder
        </>
      }
      aside={entry && plural(entry.count, "note")}
      title={folderName(folder)}
      actions={
        <>
          <LeafAction icon={<HomeIcon icon={ArrowUpRight} />} shortcut="Enter" onClick={list}>
            List every note
          </LeafAction>
          <Ask
            text={`About the notes in ${folder === "/" ? "the top folder" : `the ${folder} folder`}: `}
            send={sendToChatPane}
          />
        </>
      }
    >
      <Section title="Inside" status={sectionStatus(tree)} what="this folder">
        <ul>
          {entries.slice(0, FOLDER_ENTRIES).map((item) =>
            item.kind === "dir" ? (
              <LeafItem key={item.path} mark={<HomeIcon icon={Folder} />}>
                <TextButton onClick={() => services.onOpenSearch?.({ folder: item.path })}>
                  {item.name}
                </TextButton>
              </LeafItem>
            ) : (
              <LeafItem key={item.path} mark={<HomeIcon icon={FileText} />}>
                <NoteLink
                  // shortcut: only recent, opened and pinned notes have display titles here; others show their file name until the tree carries titles.
                  note={{
                    path: item.path,
                    title: home.indexed(item.path)?.title ?? item.name.replace(/\.md$/i, ""),
                  }}
                  context={context}
                />
              </LeafItem>
            ),
          )}
        </ul>
        {entries.length > FOLDER_ENTRIES && (
          <p>
            <TextButton onClick={list}>Show all</TextButton>
          </p>
        )}
      </Section>
      <Lately
        notes={home.recentList.filter((note) => note.folder === (path ?? ""))}
        context={context}
      />
    </Leaf>
  );
}
