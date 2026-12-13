// Home's vault map: the vault's areas (or groups, or folders) as a floor plan
// with the selected one open in an inspector beside it, so a reader can look
// inside a place without losing the map. Areas come from an area-like note
// type and its parent links; without one the map shows display groups.
import { useQuery } from "@tanstack/react-query";
import {
  ArrowUpRight,
  ChevronRight,
  Compass,
  Database,
  FileText,
  Folder,
  FolderOpen,
  Inbox,
  Layers3,
  LibraryBig,
  Milestone,
  PanelsTopLeft,
  type LucideIcon,
} from "lucide-react";
import { useRef, type ReactNode } from "react";

import { getTree } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type { HomeContext } from "./WorkspaceHome";
import { ActionLink, ICON, More, Retry, Row, Section, fmt, plural } from "./WorkspaceHomeParts";
import {
  latestByFolder,
  typePhrase,
  type AreaNode,
  type ExploreGroup,
  type TypeNames,
} from "./workspaceHomeModel";
import type { MapView } from "./workspaceHomeRoute";

const PLACE_ICONS: LucideIcon[] = [PanelsTopLeft, Layers3, Milestone, Compass, Inbox, Database];

const PLACE_NOTES = 4;

const FOLDER_ENTRIES = 12;

/** A place on the map: an area, a group, or a folder, in one shape. */
type Place = {
  key: string;
  title: string;
  description: string | null;
  items: { key: string; title: string; detail: string | null; count?: number }[];
  parent: string | null;
};

const areaPlace = (area: AreaNode, parent: AreaNode | null): Place => ({
  key: area.path,
  title: area.title,
  description: area.description,
  items: area.children.map((child) => ({
    key: child.path,
    title: child.title,
    detail: child.description,
  })),
  parent: parent?.title ?? null,
});

const groupPlace = (group: ExploreGroup, names: TypeNames): Place => ({
  key: group.name,
  title: group.label,
  description: typePhrase(group.members, names),
  items: group.members.map((member) => ({
    key: member.name,
    title: member.label,
    detail: null,
    count: member.count,
  })),
  parent: null,
});

function flatten(areas: readonly AreaNode[], parent: AreaNode | null = null): Place[] {
  return areas.flatMap((area) => [areaPlace(area, parent), ...flatten(area.children, area)]);
}

/** Each area's top-level area, so a selected subarea keeps its card highlighted. */
function topAreas(areas: readonly AreaNode[]): Map<string, string> {
  const tops = new Map<string, string>();

  const walk = (area: AreaNode, top: string) => {
    tops.set(area.path, top);

    for (const child of area.children) walk(child, top);
  };

  for (const area of areas) walk(area, area.path);

  return tops;
}

export function WorkspaceHomeMap(context: HomeContext) {
  const { home, route, go, services } = context;
  const byAreas = Boolean(home.areaKind);
  const hasPlaces = byAreas || home.groups.length > 0;
  const view: MapView = hasPlaces ? route.map : route.map === "areas" ? "folders" : route.map;

  const places = byAreas
    ? flatten(home.areas)
    : home.groups.map((group) => groupPlace(group, home.names));

  const top = byAreas ? home.areas.map((area) => areaPlace(area, null)) : places;
  const folders = home.folders;
  // Folders stand in for places whenever the vault has none, in List as well.
  const byFolder = view === "folders" || !hasPlaces;

  const selectedKey =
    route.selected ?? (byFolder ? (folders[0]?.folder ?? null) : (top[0]?.key ?? null));

  const selectedCard = byAreas
    ? (topAreas(home.areas).get(selectedKey ?? "") ?? selectedKey)
    : selectedKey;

  const inspector = useRef<HTMLDivElement>(null);

  const select = (key: string, nextView: MapView = view) => {
    go({ mode: "map", map: nextView, selected: key }, true);
    const shown = inspector.current;

    // Beside the list the inspector sticks in view; stacked below it, bring it to the reader.
    if (shown && getComputedStyle(shown).position !== "sticky")
      requestAnimationFrame(() => shown.scrollIntoView({ block: "start" }));
  };

  const keyKind = (each: MapView) => (hasPlaces && each !== "folders" ? "place" : "folder");

  const subareas = places.length - top.length;
  const noun = byAreas ? "area" : "group";

  const lead = byFolder
    ? `${plural(folders.filter((entry) => entry.folder !== "/").length, "folder")}. Choose a folder to see what it holds.`
    : byAreas
      ? `${plural(top.length, "main area")}${subareas ? ` and ${plural(subareas, "subarea")}` : ""}. Choose an area to see what it covers.`
      : `${plural(top.length, "group")}. Choose a group to see what it holds.`;

  // Untyped notes are "outside the type lists" only when the vault has type lists.
  const untyped = home.summary?.typedNotes ? (home.summary.untypedNotes ?? 0) : 0;
  const ambiguous = home.summary?.ambiguousNotes ?? 0;

  return (
    <div className="workspace-home__grid is-map">
      <div className="workspace-home__main">
        <Section
          title="Vault map"
          action={
            <div className="segmented" role="group" aria-label="Map view">
              {(hasPlaces
                ? (["areas", "folders", "list"] as const)
                : (["folders", "list"] as const)
              ).map((each) => (
                <button
                  key={each}
                  type="button"
                  aria-pressed={view === each}
                  onClick={() =>
                    go(
                      {
                        mode: "map",
                        map: each,
                        // Areas and List show the same places, so the choice carries over.
                        selected: keyKind(each) === keyKind(view) ? route.selected : null,
                      },
                      true,
                    )
                  }
                >
                  {each === "areas"
                    ? byAreas
                      ? "Areas"
                      : "Groups"
                    : each === "folders"
                      ? "Folders"
                      : "List"}
                </button>
              ))}
            </div>
          }
        >
          <p className="workspace-home__lead">{lead}</p>
          {byAreas && home.areaRecords.isError && (
            <Retry onRetry={() => void home.areaRecords.refetch()}>
              Areas could not be loaded.
            </Retry>
          )}
          {byAreas && home.areasTruncated && (
            <p role="status" className="workspace-home__hint">
              The map shows the first {plural(places.length, "area")} of{" "}
              {fmt(home.areaKind?.count ?? places.length)}. Areas whose parent is not shown appear
              at the top level.
            </p>
          )}
          {view === "areas" && (
            <ul className="workspace-home__floor" aria-label={`${noun}s`}>
              {top.map((place, index) => {
                const Icon = byAreas ? PLACE_ICONS[index % PLACE_ICONS.length] : LibraryBig;
                const selected = place.key === selectedCard;
                const shown = place.items.slice(0, PLACE_NOTES);

                return (
                  <li
                    key={place.key}
                    className={`workspace-home__place tone-${index % 6}${shown.length ? "" : " is-leaf"}`}
                    aria-current={selected || undefined}
                  >
                    <button type="button" aria-pressed={selected} onClick={() => select(place.key)}>
                      <Icon {...ICON} size={17} />
                      {place.title}
                    </button>
                    {shown.length > 0 && (
                      <ul>
                        {shown.map((item) => (
                          <li key={item.key}>{item.title}</li>
                        ))}
                        {place.items.length > shown.length && (
                          <li className="is-more">{fmt(place.items.length - shown.length)} more</li>
                        )}
                      </ul>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
          {view === "folders" && (
            <ul className="workspace-home__list">
              {folders.map((entry) => (
                <Row
                  key={entry.folder}
                  symbol={<Folder {...ICON} />}
                  title={entry.folder === "/" ? "Vault root" : entry.folder}
                  selected={entry.folder === selectedKey}
                  onOpen={() => select(entry.folder)}
                  edge={<span className="num">{plural(entry.count, "note")}</span>}
                />
              ))}
            </ul>
          )}
          {view === "list" && (
            <ul className="workspace-home__list">
              {(hasPlaces
                ? places
                : folders.map((entry) => ({
                    key: entry.folder,
                    title: entry.folder === "/" ? "Vault root" : entry.folder,
                    parent: null,
                    items: [],
                    description: null,
                  }))
              ).map((place) => (
                <Row
                  key={place.key}
                  title={place.title}
                  detail={
                    place.parent ??
                    (place.items.length
                      ? plural(place.items.length, byAreas ? "subarea" : "type")
                      : null)
                  }
                  selected={place.key === selectedKey}
                  onOpen={() => select(place.key)}
                  edge={<ChevronRight {...ICON} size={15} />}
                />
              ))}
            </ul>
          )}
        </Section>
        {(home.groups.length > 0 || untyped > 0) && (
          <Section
            title="Other ways in"
            action={
              view !== "folders" && (
                <More onClick={() => go({ mode: "map", map: "folders" }, true)}>Full index</More>
              )
            }
          >
            <ul className="workspace-home__list">
              {home.groups.map((group) => (
                <Row
                  key={group.name}
                  symbol={<LibraryBig {...ICON} />}
                  title={group.label}
                  detail={typePhrase(group.members, home.names)}
                  onOpen={() => services.onSelectGroup?.(group.name)}
                  edge={
                    <ActionLink onClick={() => services.onSelectGroup?.(group.name)}>
                      Browse types
                    </ActionLink>
                  }
                />
              ))}
              {untyped > 0 && (
                <Row
                  symbol={<FolderOpen {...ICON} />}
                  title="Notes outside the type lists"
                  detail={`${plural(untyped, "untyped note")}${ambiguous ? ` and ${fmt(ambiguous)} with an ambiguous type` : ""}`}
                  edge={
                    <ActionLink onClick={() => go({ mode: "map", map: "folders" }, true)}>
                      See folders
                    </ActionLink>
                  }
                />
              )}
            </ul>
          </Section>
        )}
      </div>
      <aside className="workspace-home__side is-inspector" aria-label="Selected place">
        <div ref={inspector} className="workspace-home__inspector">
          {byFolder ? (
            selectedKey && <FolderInspector folder={selectedKey} context={context} />
          ) : (
            <PlaceInspector
              place={places.find((place) => place.key === selectedKey) ?? null}
              byAreas={byAreas}
              context={context}
              onSelect={select}
            />
          )}
        </div>
      </aside>
    </div>
  );
}

function Crumbs({ parts }: { parts: (string | null)[] }) {
  const shown = parts.filter((part): part is string => Boolean(part));

  return (
    <div className="workspace-home__crumbs">
      {shown.map((part, index) => (
        <span key={`${index}-${part}`}>
          {index > 0 && <ChevronRight {...ICON} size={14} />}
          {part}
        </span>
      ))}
    </div>
  );
}

function Reading({ title, text, action }: { title: string; text: ReactNode; action: ReactNode }) {
  return (
    <div className="workspace-home__reading">
      <h2>{title}</h2>
      {text && <p>{text}</p>}
      <div className="workspace-home__actions">{action}</div>
    </div>
  );
}

function PlaceInspector({
  place,
  byAreas,
  context,
  onSelect,
}: {
  place: Place | null;
  byAreas: boolean;
  context: HomeContext;
  onSelect: (key: string) => void;
}) {
  const { home, open, services } = context;

  if (!place)
    return (
      <p className="workspace-home__hint">
        {home.areaRecords.isLoading ? "Loading…" : "Choose a place on the map."}
      </p>
    );

  const scope = byAreas
    ? (home.areaKind?.displayGroup ?? home.areaKind?.pluralLabel ?? "Areas")
    : "Groups";

  return (
    <>
      <Crumbs parts={[scope, place.parent, byAreas ? "Selected area" : "Selected group"]} />
      <Reading
        title={place.title}
        text={place.description}
        action={
          byAreas ? (
            <ActionLink icon={ArrowUpRight} onClick={(event) => open(place.key, event)}>
              Open area note
            </ActionLink>
          ) : (
            <GroupHomeLink group={place.key} context={context} />
          )
        }
      />
      {place.items.length > 0 && (
        <Section title={byAreas ? "Inside this area" : "Inside this group"}>
          <ul className="workspace-home__list">
            {place.items.map((item) => (
              <Row
                key={item.key}
                title={item.title}
                detail={
                  item.detail ?? (item.count !== undefined ? plural(item.count, "note") : null)
                }
                onOpen={() =>
                  byAreas ? onSelect(item.key) : services.onSelectCollection?.(item.key)
                }
                edge={<ChevronRight {...ICON} size={15} />}
              />
            ))}
          </ul>
        </Section>
      )}
    </>
  );
}

/** Opens a group at its default view by name, whatever the reader last chose there. */
function GroupHomeLink({ group, context }: { group: string; context: HomeContext }) {
  const { home, services } = context;
  const view = home.groupHomes.get(group);

  return (
    <ActionLink
      icon={ArrowUpRight}
      onClick={() =>
        view
          ? services.onOpenView?.(view.id, { kind: "group", group })
          : services.onSelectGroup?.(group)
      }
    >
      Open {view?.name ?? "group"}
    </ActionLink>
  );
}

function FolderInspector({ folder, context }: { folder: string; context: HomeContext }) {
  const { home, open, services } = context;
  const path = folder === "/" ? undefined : folder;

  const tree = useQuery({
    queryKey: queryKeys.files.tree(path, FOLDER_ENTRIES + 1),
    queryFn: ({ signal }) => getTree(path, FOLDER_ENTRIES + 1, { signal }),
  });

  const entry = home.folders.find((each) => each.folder === folder);
  const latest = latestByFolder(home.recentList).get(folder === "/" ? "" : folder);
  const entries = tree.data?.entries ?? [];
  // shortcut: only recent, opened and pinned notes have display titles here; others show their file name until the tree carries titles.
  const titles = new Map(home.recentList.map((note) => [note.path, note.title]));

  return (
    <>
      <Crumbs parts={["Folders", "Selected folder"]} />
      <Reading
        title={folder === "/" ? "Vault root" : folder}
        text={
          entry && (
            <>
              {plural(entry.count, "note")}
              {latest && `. Latest: ${latest.title}`}
            </>
          )
        }
        action={
          <ActionLink icon={ArrowUpRight} onClick={() => services.onOpenSearch?.({ folder })}>
            List every note
          </ActionLink>
        }
      />
      <Section title="Inside this folder">
        {tree.isError ? (
          <Retry onRetry={() => void tree.refetch()}>The folder could not be read.</Retry>
        ) : (
          <ul className="workspace-home__list">
            {entries.slice(0, FOLDER_ENTRIES).map((item) => (
              <Row
                key={item.path}
                symbol={item.kind === "dir" ? <Folder {...ICON} /> : <FileText {...ICON} />}
                title={
                  titles.get(item.path) ?? home.titleOf(item.path, item.name.replace(/\.md$/i, ""))
                }
                hint={item.path}
                onOpen={(event) =>
                  item.kind === "dir"
                    ? services.onOpenSearch?.({ folder: item.path })
                    : open(item.path, event)
                }
                edge={<ChevronRight {...ICON} size={15} />}
              />
            ))}
          </ul>
        )}
        {entries.length > FOLDER_ENTRIES && (
          <More onClick={() => services.onOpenSearch?.({ folder })}>Show all</More>
        )}
      </Section>
    </>
  );
}
