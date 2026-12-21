// Every read All notes' Home makes, bounded and shared across its modes. Home
// derives everything it shows from these: the summary and catalog, recent
// changes, opened notes, the reader's pins and marker, and the guide's text.
// Folder counts and area records wait until a mode shows them, and the open
// row reads only its own note.
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";

import {
  findItems,
  getFileView,
  getFolderCounts,
  getNodePreview,
  getRecentNotes,
  getStatus,
  getTree,
  queryPublicGraphQLOperation,
} from "../api/client";
import { isFiniteNumber, type JsonValue } from "../api/parse";
import { queryKeys } from "../api/queryKeys";
import { type PreferenceDefinition, useScopedViewPreference } from "../viewPreferences/hooks";
import { hostPreferenceScope, type ViewRuntimeProps } from "../views/ViewHost";
import {
  summaryCountsKnown,
  useOntologySummaryQuery,
  useViewCatalogQuery,
} from "./useNotesQueries";
import {
  NO_PINS,
  areaTree,
  areaType,
  exploreGroups,
  folderEntries,
  isFreshCopy,
  isHomePins,
  noteHeading,
  recentNotes,
  rootIntroduction,
  typeNames,
  vaultNamedNote,
  vaultSlug,
  type AreaRecord,
} from "./workspaceHomeModel";

/** How many of the newest notes Home reads; lists built from them say so when the vault has more. */
export const RECENT_LIMIT = 100;

const OPENED_LIMIT = 8;

export const ROOT_LIMIT = 200;

/** The public GraphQL list's own cap; a vault with more areas is told the map is partial. */
const AREA_LIMIT = 5000;

const PINS = { defaultValue: NO_PINS, validate: isHomePins };

/** The reader's catch-up marker: a time in ms, or none. Only the reader moves it. */
const MARKER: PreferenceDefinition<number | null> = {
  defaultValue: null,
  validate: (value: JsonValue): value is number | null => value === null || isFiniteNumber(value),
};

const AREAS_QUERY = /* GraphQL */ `
  query HomeAreas($type: String!, $first: Int!) {
    notes(type: $type, first: $first) {
      nodes {
        path
        title
        frontmatter
        content
      }
      pageInfo {
        truncated
      }
    }
  }
`;

type AreasData = { notes?: { nodes?: AreaRecord[]; pageInfo?: { truncated?: boolean } } };

// The index's display titles (a headline or name field, not the file name) for many notes at once.
const TITLES_QUERY = /* GraphQL */ `
  query HomeTitles($refs: [String!]!, $first: Int!) {
    nodes(refs: $refs, first: $first) {
      items {
        requestedRef
        node {
          path
          title
          resolvedType
          ... on NoteNode {
            updatedAt
          }
        }
      }
    }
  }
`;

type NodeItems = {
  nodes?: {
    items?: {
      requestedRef: string;
      node: { title: string; resolvedType?: string | null; updatedAt?: string | null } | null;
    }[];
  };
};

/** What the index knows of a note that some other list names only by path. */
export type IndexedNote = { title: string; type: string | null; updatedAt: number | null };

/** A note's text, shared by the guide's row and every leaf. */
export function useNoteText(path: string | null, enabled = true) {
  return useQuery({
    queryKey: [...queryKeys.files.all(), "home-text", path ?? ""],
    queryFn: ({ signal }) => getFileView(path ?? "", { signal }),
    enabled: enabled && path !== null,
  });
}

/** A typed note's summary and key fields. */
export function useNoteFacts(path: string | null) {
  return useQuery({
    queryKey: [...queryKeys.ontology.all(), "home-facts", path ?? ""],
    queryFn: ({ signal }) => getNodePreview(path ?? "", undefined, { signal }),
    enabled: path !== null,
  });
}

export type WorkspaceHomeData = ReturnType<typeof useWorkspaceHomeData>;

export function useWorkspaceHomeData(props: ViewRuntimeProps, mapping: boolean) {
  const { active, services } = props;
  // HomeTab owns the summary and catalog reads and their retries; Home
  // follows the cache so a failed read is not fetched a second time.
  const summaryQuery = useOntologySummaryQuery(false);
  const summary = summaryQuery.data ?? null;
  const catalog = useViewCatalogQuery(false).data;

  // AppShell owns the status fetch; Home only reads its cached vault name.
  const status = useQuery({ queryKey: queryKeys.status(), queryFn: getStatus, enabled: false });

  const root = useQuery({
    queryKey: queryKeys.files.tree(undefined, ROOT_LIMIT),
    queryFn: ({ signal }) => getTree(undefined, ROOT_LIMIT, { signal }),
    enabled: active,
  });

  const recent = useQuery({
    queryKey: queryKeys.ontology.recent(RECENT_LIMIT),
    queryFn: ({ signal }) => getRecentNotes(RECENT_LIMIT, { signal }),
    enabled: active,
  });

  const recentList = useMemo(() => recentNotes(recent.data?.notes), [recent.data]);
  const recentTotal = recent.data?.count ?? recentList.length;
  const fresh = useMemo(() => isFreshCopy(recentList), [recentList]);

  // A large fresh copy has no dates to sort by and too many notes to list, so Home lists its folders.
  const folderCounts = useQuery({
    queryKey: queryKeys.ontology.folderCounts(),
    queryFn: ({ signal }) => getFolderCounts({ signal }),
    enabled:
      active &&
      Boolean(summary?.totalNotes) &&
      (mapping || (fresh && recentTotal > recentList.length)),
  });

  const opened = useQuery({
    queryKey: [...queryKeys.search.opened(), OPENED_LIMIT],
    staleTime: 0,
    queryFn: ({ signal }) =>
      findItems("", { kind: "note", opened: true, limit: OPENED_LIMIT, signal }),
    enabled: active,
  });

  const vaultKey = services.vaultKey ?? null;
  const scope = hostPreferenceScope(props);
  const pins = useScopedViewPreference(scope, vaultKey, "home.pins", PINS);
  const marker = useScopedViewPreference(scope, vaultKey, "home.caughtUp", MARKER);

  const vaultName = status.data?.vaultName;
  const indexing = status.data?.indexState === "initializing";
  const rootIntro = rootIntroduction(root.data?.entries);
  const nameQuery = vaultSlug(vaultName).replace(/-/g, " ");

  // Without a root README, a note named for the vault is the next best introduction.
  const named = useQuery({
    queryKey: [...queryKeys.search.all(), "home-named", nameQuery],
    queryFn: ({ signal }) => findItems(nameQuery, { kind: "note", limit: 8, signal }),
    enabled: active && root.isSuccess && !rootIntro && !pins.value.intro && nameQuery !== "",
  });

  const suggested =
    rootIntro ??
    vaultNamedNote(
      named.data?.items.map((item) => ({ path: item.path, title: item.title || item.path })),
      vaultName,
    );

  const intro = pins.value.skipIntro ? null : (pins.value.intro ?? suggested);

  const introFile = useNoteText(intro?.path ?? null, active);

  const guide = useMemo(
    () =>
      intro && {
        path: intro.path,
        title: noteHeading(introFile.data?.content ?? "") ?? intro.title,
      },
    [intro, introFile.data],
  );

  const wholeNotesOnly = summary?.schemaPresent === false;

  const areaKind = areaType(summary);

  const areaRecords = useQuery({
    queryKey: [...queryKeys.ontology.all(), "home-areas", areaKind?.name ?? ""],
    queryFn: ({ signal }) =>
      queryPublicGraphQLOperation<AreasData>(
        AREAS_QUERY,
        { type: areaKind?.name ?? "", first: AREA_LIMIT },
        "HomeAreas",
        undefined,
        { signal },
      ),
    enabled: active && mapping && Boolean(areaKind),
  });

  const areas = useMemo(
    () => areaTree(areaRecords.data?.data?.notes?.nodes ?? []),
    [areaRecords.data],
  );

  const groupLabels = useMemo(
    () =>
      new Map(
        (catalog?.targets ?? []).flatMap((target) =>
          target.kind === "group" && target.label ? [[target.name, target.label] as const] : [],
        ),
      ),
    [catalog?.targets],
  );

  const groups = useMemo(() => exploreGroups(summary, groupLabels), [summary, groupLabels]);
  const names = useMemo(() => typeNames(summary), [summary]);

  const folders = useMemo(
    () => folderEntries(folderCounts.data?.folders?.rows),
    [folderCounts.data],
  );

  const recentByPath = useMemo(
    () => new Map<string, IndexedNote>(recentList.map((note) => [note.path, note])),
    [recentList],
  );

  // Recent notes carry their title and date; only opened and pinned notes outside that list need a lookup.
  const titledPaths = useMemo(
    () =>
      [
        ...new Set([
          ...(opened.data?.items ?? []).map((item) => item.path),
          ...pins.value.notes.map((note) => note.path),
        ]),
      ]
        .filter((path) => !recentByPath.has(path))
        .sort(),
    [recentByPath, opened.data, pins.value.notes],
  );

  const titles = useQuery({
    queryKey: [...queryKeys.ontology.all(), "home-titles", titledPaths],
    queryFn: async ({ signal }) => {
      const result = await queryPublicGraphQLOperation<NodeItems>(
        TITLES_QUERY,
        { refs: titledPaths, first: titledPaths.length },
        "HomeTitles",
        undefined,
        { signal },
      );

      return new Map<string, IndexedNote>(
        (result.data?.nodes?.items ?? []).flatMap(({ requestedRef, node }) =>
          node?.title
            ? [
                [
                  requestedRef,
                  {
                    title: node.title,
                    type: node.resolvedType || null,
                    updatedAt: node.updatedAt ? Date.parse(node.updatedAt) || null : null,
                  },
                ] as const,
              ]
            : [],
        ),
      );
    },
    enabled:
      active &&
      !summaryQuery.isPending &&
      !wholeNotesOnly &&
      !recent.isPending &&
      titledPaths.length > 0,
    placeholderData: (previous) => previous,
  });

  const extraTitles =
    !summaryQuery.isPending && !wholeNotesOnly && titledPaths.length > 0 ? titles.data : undefined;

  /** Each group's default view, by group name: "Open Home" opens exactly that view. */
  const groupHomes = useMemo(
    () =>
      new Map(
        (catalog?.targets ?? []).flatMap((target) => {
          if (target.kind !== "group") return [];
          const choice = target.choices.find((each) => each.id === target.defaultChoiceId);

          return choice ? [[target.name, { id: choice.id, name: choice.name }] as const] : [];
        }),
      ),
    [catalog?.targets],
  );

  const total = summaryCountsKnown(summary) ? (summary?.totalNotes ?? null) : null;

  return {
    summary,
    summaryQuery,
    catalog,
    vaultName,
    validationAt: status.data?.validation?.computedAt,
    total,
    folderCounts,
    folders,
    recent,
    recentList,
    /** How many notes the vault has in all, when the recent list holds only the newest. */
    recentTotal,
    /** Every file read carries the same time, so dates say nothing here. */
    fresh,
    opened,
    pins,
    marker,
    canPin: vaultKey !== null,
    intro,
    /** The guide by its own first heading, once its text is read. */
    guide,
    /** The first index of a vault: its lists wait, but its files can be read. */
    indexing,
    /**
     * The guide, pins and opened notes settle together, so the first open note
     * does not change under the reader. The first index has no opened notes to wait for.
     */
    settled:
      !pins.loading && (indexing || !opened.isPending) && !root.isPending && !named.isLoading,
    wholeNotesOnly,
    areaKind,
    areaRecords,
    areas,
    areasTruncated: Boolean(areaRecords.data?.data?.notes?.pageInfo?.truncated),
    groups,
    groupHomes,
    names,
    typeLabel: (type: string | null) => (type ? names.get(type)?.label : undefined),
    /** What the index says of a note, for lists that name it only by path. */
    indexed: (path: string) => recentByPath.get(path) ?? extraTitles?.get(path),
  };
}
