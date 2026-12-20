// Every read All notes' Home makes, bounded and shared across its modes. Home
// derives everything it shows from these: the summary and catalog, recent
// changes, opened notes, the reader's pins and marker, the introduction
// note's text, and area records when the vault has an area-like note type.
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";

import {
  findItems,
  getFileView,
  getFolderCounts,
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
  introContent,
  isHomePins,
  noteDescription,
  recentNotes,
  resolveQuestions,
  rootIntroduction,
  typeNames,
  vaultNamedNote,
  vaultSlug,
  viewSections,
  type AreaRecord,
} from "./workspaceHomeModel";

/** How many of the newest notes Home reads; lists built from them say so when the vault has more. */
export const RECENT_LIMIT = 100;

const OPENED_LIMIT = 8;

const ROOT_LIMIT = 200;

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
        }
      }
    }
  }
`;

// A few notes with their text, to resolve short links and say what each note is about.
const FACTS_QUERY = /* GraphQL */ `
  query HomeNotes($refs: [String!]!, $first: Int!) {
    nodes(refs: $refs, first: $first) {
      items {
        requestedRef
        node {
          path
          title
          resolvedType
          ... on Note {
            format
            frontmatter
            content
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
      node: {
        path: string;
        title: string;
        resolvedType?: string | null;
        format?: string;
        frontmatter?: JsonValue;
        content?: string;
      } | null;
    }[];
  };
};

/** A note as the index resolved it from a link or path: its full path, title, type, and description. */
export type NoteFact = {
  path: string;
  title: string;
  type: string | null;
  description: string | null;
};

const readNodes = (query: string, refs: readonly string[], signal: AbortSignal) =>
  queryPublicGraphQLOperation<NodeItems>(
    query,
    { refs: [...refs], first: refs.length },
    query === TITLES_QUERY ? "HomeTitles" : "HomeNotes",
    undefined,
    { signal },
  );

/**
 * Resolves a few links or paths (short wiki links included) to the notes they
 * name, with each note's description. Unresolved refs are simply absent.
 */
export function useNoteFacts(refs: readonly string[], enabled = true) {
  const sorted = useMemo(() => [...new Set(refs)].sort(), [refs]);

  return useQuery({
    queryKey: [...queryKeys.ontology.all(), "home-notes", sorted],
    queryFn: async ({ signal }) => {
      const result = await readNodes(FACTS_QUERY, sorted, signal);

      const facts = new Map<string, NoteFact>();

      for (const { requestedRef, node } of result.data?.nodes?.items ?? []) {
        if (!node) continue;
        facts.set(requestedRef, {
          path: node.path,
          title: node.title,
          type: node.resolvedType || null,
          // Only Markdown has a lead sentence; a data file's text is not a description.
          description: noteDescription(
            node.frontmatter,
            node.format === "markdown" ? node.content : undefined,
            node.title,
          ),
        });
      }

      return facts;
    },
    enabled: enabled && sorted.length > 0,
  });
}

export type WorkspaceHomeData = ReturnType<typeof useWorkspaceHomeData>;

export function useWorkspaceHomeData(props: ViewRuntimeProps, needsAreas: boolean) {
  const { active, services } = props;
  // HomeTab owns the summary and catalog reads and their retries; Home
  // follows the cache so a failed read is not fetched a second time.
  const summaryQuery = useOntologySummaryQuery(false);
  const summary = summaryQuery.data ?? null;
  const catalog = useViewCatalogQuery(false).data;

  // AppShell owns the status fetch; Home only reads its cached vault name.
  const status = useQuery({ queryKey: queryKeys.status(), queryFn: getStatus, enabled: false });

  const folderCounts = useQuery({
    queryKey: queryKeys.ontology.folderCounts(),
    queryFn: ({ signal }) => getFolderCounts({ signal }),
    enabled: active && Boolean(summary?.totalNotes),
  });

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

  const introFile = useQuery({
    queryKey: [...queryKeys.files.all(), "home-intro", intro?.path ?? ""],
    queryFn: ({ signal }) => getFileView(intro?.path ?? "", { signal }),
    enabled: active && Boolean(intro),
  });

  const wholeNotesOnly = summary?.schemaPresent === false;

  // Questions arrive with the server's resolution of the note's links, so none opens unresolved.
  const introText = useMemo(() => {
    if (!intro || !introFile.data?.content) return null;
    const content = introContent(introFile.data.content, intro.path);

    return {
      ...content,
      questions: resolveQuestions(content.questions, introFile.data.links, wholeNotesOnly),
    };
  }, [intro, introFile.data, wholeNotesOnly]);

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
    enabled: active && needsAreas && Boolean(areaKind),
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

  const sections = useMemo(
    () => viewSections(catalog?.views, new Set(groups.map((group) => group.name))),
    [catalog?.views, groups],
  );

  const folders = useMemo(
    () => folderEntries(folderCounts.data?.folders?.rows),
    [folderCounts.data],
  );

  const recentList = useMemo(() => recentNotes(recent.data?.notes), [recent.data]);

  const recentByPath = useMemo(
    () =>
      new Map(
        recentList.map((note) => [note.path, { title: note.title, type: note.type }] as const),
      ),
    [recentList],
  );

  // Recent notes carry display titles from the server; only opened and pinned notes outside that list need a title lookup.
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
      const result = await readNodes(TITLES_QUERY, titledPaths, signal);

      return new Map(
        (result.data?.nodes?.items ?? []).flatMap(({ requestedRef, node }) =>
          node?.title
            ? [[requestedRef, { title: node.title, type: node.resolvedType || null }] as const]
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

  /** Standalone views mounted inside each display group, such as a group's boards. */
  const groupViews = useMemo(() => {
    const byGroup = new Map<string, { id: string; name: string; description?: string }[]>();

    const sorted = [...(catalog?.views ?? [])].sort(
      (a, b) => (a.mount.order ?? 0) - (b.mount.order ?? 0),
    );

    for (const view of sorted) {
      const { kind, group, hidden } = view.mount;

      if (kind !== "standalone" || !group || hidden) continue;
      byGroup.set(group, [
        ...(byGroup.get(group) ?? []),
        { id: view.id, name: view.name, description: view.description },
      ]);
    }

    return byGroup;
  }, [catalog?.views]);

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
    recentTotal: recent.data?.count ?? recentList.length,
    opened,
    pins,
    marker,
    canPin: vaultKey !== null,
    intro,
    introSuggested: Boolean(intro) && !pins.value.intro,
    introFile,
    introText,
    areaKind,
    areaRecords,
    areas,
    areasTruncated: Boolean(areaRecords.data?.data?.notes?.pageInfo?.truncated),
    groups,
    groupHomes,
    groupViews,
    sections,
    names,
    typeLabel: (type: string | null) => (type ? names.get(type)?.label : undefined),
    /** A note's display title from the index, when the list it came from named it by file. */
    titleOf: (path: string, fallback: string) =>
      recentByPath.get(path)?.title ?? extraTitles?.get(path)?.title ?? fallback,
    /** A note's type from the index, for notes outside the recent list. */
    indexed: (path: string) => recentByPath.get(path) ?? extraTitles?.get(path),
    hasCatalogView: (id: string) => Boolean(catalog?.views.some((view) => view.id === id)),
  };
}
