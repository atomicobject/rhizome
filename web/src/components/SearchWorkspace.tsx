import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, FileCode2 } from "lucide-react";
import { useEffect, useId, useMemo, useState } from "react";

import { ApiError, searchWorkspace } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type {
  OntologyTypeSummary,
  WorkspaceSearchMatch,
  WorkspaceSearchResponse,
} from "../api/types";
import { humanizeName } from "../lib/labels";
import { useTypeAccentKey } from "../lib/typeAccent";
import type { StagedSession } from "../staging/stagedQuery";
import { useRecordLocation } from "../views/recordLocation";
import { ViewHeader } from "./ConfiguredViewHeader";
import { HeaderTabs } from "./HeaderTabs";
import { InfoTip } from "./InfoTip";
import {
  Answer,
  Empty,
  Ledger,
  Row,
  RowAction,
  sectionStatus,
  useLedgerSelection,
  type LedgerColumn,
} from "./ledger";
import { MiddleTruncate } from "./MiddleTruncate";
import { recordTarget } from "./nativeCitation";
import { CodeLeaf } from "./search/CodeLeaf";
import { FolderNotes } from "./search/FolderNotes";
import {
  Excerpt,
  excerptParts,
  fromMatch,
  Highlighted,
  isNoteMatch,
  kindLabel,
  matchLine,
  noteTarget,
  pathTail,
  openCodeSource,
  plainText,
  resultLabel,
  typeMark,
} from "./search/matches";
import { NoteLeaf } from "./search/NoteLeaf";
import { SearchFilter } from "./search/SearchFilter";
import {
  folderLabel,
  normalizeSearchFilters,
  resultList,
  useSearchScrollRestoration,
  type SearchFilters,
} from "./searchState";
import type { OpenMode, SearchTab } from "./useNoteTabs";

const PAGE_SIZE = 40;

const TARGET_STATUS_LABELS = new Map([
  ["explicit_path", "Exact path"],
  ["inferred_path", "Exact path"],
  ["inferred_symbol", "Exact symbol"],
  ["ambiguous", "Ambiguous target"],
  ["downgraded", "Target downgraded"],
  ["unresolved", "Target unresolved"],
]);

const SCOPES = [
  { id: "all", label: "All" },
  { id: "notes", label: "Notes" },
  { id: "code", label: "Code" },
] as const;

const COLUMNS: LedgerColumn[] = [
  { label: "Result" },
  { label: "Source", width: "minmax(170px, .6fr)" },
];

const NO_COLUMNS = [{}];

const NO_IDS: string[] = [];

export type SearchWorkspaceProps = {
  tab: SearchTab;
  active: boolean;
  restoreReady?: boolean;
  types: OntologyTypeSummary[];
  editSession?: StagedSession;
  onRefineSearch: (id: string, filters: Partial<SearchFilters>, query?: string) => void;
  onOpenNote: (target: string, mode?: OpenMode) => void;
  onScrollPosition: (id: string, scrollTop: number) => void;
};

/** A search tab with no query lists its folder's notes instead of running ranked search. */
export function SearchWorkspace(props: SearchWorkspaceProps) {
  return props.tab.query ? <RankedSearchWorkspace {...props} /> : <FolderNotes {...props} />;
}

function RankedSearchWorkspace({
  tab,
  active,
  restoreReady = true,
  types,
  onRefineSearch,
  onOpenNote,
  onScrollPosition,
}: SearchWorkspaceProps) {
  const id = useId();
  // Type colours follow the ontology summary, which can load after the results.
  useTypeAccentKey();
  const queryClient = useQueryClient();

  const request = useMemo(
    () => ({
      scope: tab.filters.scope,
      noteType: tab.filters.noteType,
      folder: tab.filters.folder,
      limit: PAGE_SIZE,
    }),
    [tab.filters.folder, tab.filters.noteType, tab.filters.scope],
  );

  const queryKey = queryKeys.search.workspace(tab.query, request);

  const query = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam, signal }) =>
      searchWorkspace(tab.query, { ...request, continuationToken: pageParam || null }, { signal }),
    initialPageParam: "",
    getNextPageParam: (lastPage) => lastPage.continuationToken || undefined,
    enabled: active,
  });

  // The full search waits for the embedding provider, so matches on the words themselves show first.
  const preview = useQuery({
    queryKey: [...queryKey, "preview"],
    queryFn: ({ signal }) => searchWorkspace(tab.query, { ...request, preview: true }, { signal }),
    enabled: active && query.isPending,
    retry: false,
  });

  const early = query.isPending ? preview.data?.matches : undefined;
  const previewing = Boolean(early?.length);

  const pageRef = useSearchScrollRestoration(tab, active, restoreReady && Boolean(query.data));

  const pages = query.data?.pages ?? [];

  const results = useMemo(
    () =>
      (early ?? (query.data?.pages ?? []).flatMap((page) => page.matches ?? [])).map((match) => ({
        // What the server tells results apart by, so a URL finds the same one again. It gives
        // a section's structural hash only some of the time.
        id: `${match.path}#${match.nodeRef?.fragment || match.nodeID || match.fqn || ""}`,
        match,
      })),
    [early, query.data],
  );

  const ids = useMemo(() => results.map(({ id }) => id), [results]);
  const location = useRecordLocation(tab.viewParams, active);

  // The full search or a later page can still hold the linked result, so nothing else opens until
  // every page is read.
  const seeking =
    location.record !== null && (previewing || query.hasNextPage) && !ids.includes(location.record);

  const { fetchNextPage } = query;

  useEffect(() => {
    if (active && seeking && !query.isFetching && !query.isError) void fetchNextPage();
  }, [active, seeking, query.isFetching, query.isError, fetchNextPage]);

  const selection = {
    ...useLedgerSelection({
      // Nothing opens by itself from the early matches, as the full search may put another first.
      ids: seeking || (previewing && location.record === null) ? NO_IDS : ids,
      // While results are missing, one the reader chose can still come on a later page.
      list: previewing || query.hasNextPage ? JSON.stringify(queryKey) : undefined,
      value: location.record,
      onChange: location.onRecordChange,
    }),
    // The keys wait for the full order, then move through the results on screen even while seeking.
    ids: previewing ? NO_IDS : ids,
  };

  const open = results.find(({ id }) => id === selection.selected)?.match;
  const response = pages.at(-1);
  const hasMore = query.hasNextPage;

  const continuationStale =
    query.isFetchNextPageError &&
    query.error instanceof ApiError &&
    query.error.code === "CONTINUATION_STALE";

  const degradedLanes =
    response?.lanes?.filter((lane) =>
      ["timed_out", "degraded", "canceled", "unknown"].includes(lane.status),
    ) ?? [];

  const displayWarnings =
    response?.warnings?.filter(
      (warning) => warning.code !== "scope_filter_applied" && warning.kind !== "result_shaping",
    ) ?? [];

  const availabilityWarnings = displayWarnings.filter((warning) =>
    ["retrieval_error", "retrieval_config", "index_unavailable", "index_state"].includes(
      warning.kind || "",
    ),
  );

  const incomplete = degradedLanes.length > 0 || availabilityWarnings.length > 0;

  // A single missing source is named by its warning's first clause ("Code
  // embeddings are unavailable"); the full message stays behind Details.
  const missingSources = availabilityWarnings.flatMap((warning) =>
    warning.message ? [warning.message.split(/[;.]/, 1)[0].trim()] : [],
  );

  // A source whose whole message is its first clause has nothing more to say in Details.
  const notices = [
    ...new Set([
      ...(incomplete
        ? [
            `${
              missingSources.length === 1 && degradedLanes.length === 0
                ? missingSources[0]
                : "Some search sources are unavailable"
            }.${results.length > 0 ? " Showing the usable results." : ""}`,
          ]
        : []),
      ...displayWarnings.flatMap((warning) => (warning.message ? [warning.message] : [])),
    ]),
  ];

  const refreshFailed = query.isError && !query.isFetchNextPageError && results.length > 0;
  const noteTypes = types.filter((type) => type.role === "note");
  const { scope, noteType, folder } = tab.filters;
  const hasFilters = Boolean(noteType) || Boolean(folder);
  const refine = (filters: SearchFilters) => onRefineSearch(tab.id, filters);
  const clearFilters = () => refine({ ...normalizeSearchFilters(), scope });

  const openMatch = (match: WorkspaceSearchMatch, beside: boolean) => {
    if (isNoteMatch(match)) onOpenNote(noteTarget(match), beside ? "beside" : "activate");
    else openCodeSource(match.path || "", matchLine(match));
  };

  const searched = [
    noteType
      ? `${noteTypes.find((type) => type.name === noteType)?.label || noteType} notes`
      : scope === "all"
        ? "notes and code"
        : scope,
    folder && `under ${folderLabel(folder)}`,
  ]
    .filter(Boolean)
    .join(" ");

  const more = () => {
    if (continuationStale)
      return (
        <button
          type="button"
          className="rz-text-button"
          onClick={() => void queryClient.resetQueries({ queryKey })} // the preview's key starts with it
        >
          Results changed. Refresh search
        </button>
      );

    if (query.isFetchNextPageError)
      return (
        <button type="button" className="rz-text-button" onClick={() => void query.fetchNextPage()}>
          Retry loading more
        </button>
      );

    if (hasMore)
      return (
        <button
          type="button"
          className="rz-text-button"
          disabled={query.isFetchingNextPage}
          onClick={() => void query.fetchNextPage()}
        >
          {query.isFetchingNextPage ? "Loading…" : "Load more results"}
        </button>
      );

    return pages.length > 1 && "End of results";
  };

  const end = results.length > 0 && more();

  return (
    <main
      ref={pageRef}
      className="search-workspace"
      aria-label={`Search results for ${tab.query}`}
      onScrollCapture={(event) => {
        // Keeping the scroll container local to each retained tab means tab switches do not
        // disturb another search's position. The tab model remains serializable and reload-safe.
        const list = resultList(event.currentTarget);

        if (active && list && event.target === list) onScrollPosition(tab.id, list.scrollTop);
      }}
    >
      <ViewHeader
        title="Search results"
        facts={
          <span className="view-header__fact" title={tab.query}>
            for “{tab.query}”
          </span>
        }
        tabs={
          <HeaderTabs
            id={id}
            label="Search in"
            tabs={SCOPES}
            active={scope}
            onSelect={(next) =>
              refine({ ...tab.filters, scope: next, noteType: next === "notes" ? noteType : null })
            }
          />
        }
        tools={
          <SearchFilter
            filters={tab.filters}
            types={scope === "code" ? [] : noteTypes}
            onChange={refine}
            onClear={clearFilters}
          />
        }
      />
      <div
        id={`${id}-panel`}
        role="tabpanel"
        aria-labelledby={`${id}-${scope}`}
        className="search-body"
      >
        <Ledger
          label="Search results"
          columns={results.length > 0 || query.isPending ? COLUMNS : NO_COLUMNS}
          selection={selection}
          status={
            seeking && !query.isError
              ? { status: "loading" }
              : query.data || previewing
                ? { status: "ready" }
                : sectionStatus(query)
          }
          what="search results"
          partial={
            (refreshFailed || notices.length > 0) && (
              <>
                {refreshFailed && "Search refresh failed. The previous results remain visible."}{" "}
                {notices.length > 0 && <Notice messages={notices} />}
              </>
            )
          }
          onRetry={refreshFailed ? () => void query.refetch() : undefined}
          onLoadMore={
            hasMore && !query.isFetchingNextPage && !query.isFetchNextPageError
              ? () => void query.fetchNextPage()
              : undefined
          }
          answer={
            previewing ? (
              <div role="group" aria-label="Search status">
                <Answer
                  verdict="Still searching"
                  // As tall as the full answer, so the rows stay put when it arrives.
                  after={
                    <div className="answer-line">
                      <span>These match your words. The full results replace them.</span>
                    </div>
                  }
                >
                  in {searched}.
                </Answer>
              </div>
            ) : (
              results.length > 0 && (
                <SearchAnswer
                  shown={results.length}
                  searched={searched}
                  // Confidence, target resolution, and coverage describe the whole search, so they
                  // come from the first page rather than whichever page happens to be loaded last.
                  response={pages[0]}
                  refreshing={query.isFetching && !query.isFetchingNextPage}
                  onClearFilters={hasFilters ? clearFilters : undefined}
                />
              )
            )
          }
          leaf={
            open && (
              <ResultLeaf
                key={selection.selected}
                match={open}
                query={tab.query}
                onOpenNote={onOpenNote}
              />
            )
          }
        >
          {results.map(({ id, match }) => (
            <ResultRow
              key={id}
              id={id}
              match={match}
              query={tab.query}
              onOpen={(beside) => openMatch(match, beside)}
            />
          ))}
          {end && (
            <div key="more" role="row" className="ledger-more rz-grid">
              <div role="cell">{end}</div>
            </div>
          )}
          {query.data && results.length === 0 && (
            <Empty key="empty" title={incomplete ? "Search incomplete" : "No matches"}>
              <p>
                {incomplete
                  ? `Nothing matches “${tab.query}” in the sources that answered.`
                  : `Nothing indexed in ${searched} matches “${tab.query}”.`}
              </p>
              {(hasFilters || scope !== "all") && (
                <p>
                  <button
                    type="button"
                    className="rz-text-button"
                    onClick={
                      hasFilters ? clearFilters : () => refine({ ...tab.filters, scope: "all" })
                    }
                  >
                    {hasFilters ? "Clear filters" : "Search notes and code"}
                  </button>
                </p>
              )}
            </Empty>
          )}
        </Ledger>
      </div>
    </main>
  );
}

/** How much was found and where, then how far to trust it. */
function SearchAnswer({
  shown,
  searched,
  response,
  refreshing,
  onClearFilters,
}: {
  shown: number;
  searched: string;
  response: WorkspaceSearchResponse;
  refreshing: boolean;
  onClearFilters?: () => void;
}) {
  const total = response.total ?? shown;
  const target = TARGET_STATUS_LABELS.get(response.targetStatus ?? "");
  const { level, reason } = response.confidence ?? {};
  const missing = response.coverage?.missing ?? [];
  const facts = Boolean(level || target || missing.length || refreshing || onClearFilters);

  return (
    <div role="group" aria-label="Search status">
      <Answer
        verdict={`${total} ${total === 1 ? "result" : "results"}`}
        after={
          facts && (
            <div className="answer-line">
              {level && (
                <span>
                  {humanizeName(level)} confidence
                  <InfoTip label="About search confidence">
                    Confidence is how much independent evidence supports the top results.
                    {reason && ` Here: ${reason}.`}
                  </InfoTip>
                </span>
              )}
              {target && <span>{target}</span>}
              {missing.length > 0 && (
                <span>Missing: {missing.map((name) => name.replaceAll("_", " ")).join(", ")}</span>
              )}
              {refreshing && <span>Refreshing…</span>}
              {onClearFilters && (
                <button type="button" className="rz-text-button" onClick={onClearFilters}>
                  Clear filters
                </button>
              )}
            </div>
          )
        }
      >
        in {searched}
        {total === response.policy?.candidateWindow && ", the most one search returns"}.
      </Answer>
    </div>
  );
}

/** A server message, with the commands it puts in backticks drawn as code. */
const withCode = (message: string) =>
  message
    .split("`")
    // oxlint-disable-next-line react/no-array-index-key -- the pieces only have their order
    .map((part, index) => (index % 2 === 1 ? <code key={index}>{part}</code> : part));

/** What the search could not use, with each source's own message behind Details. */
function Notice({ messages: [message, ...details] }: { messages: string[] }) {
  const [open, setOpen] = useState(false);
  const id = useId();

  if (details.length === 0) return withCode(message);

  return (
    <>
      {withCode(message)}{" "}
      <button
        type="button"
        className="rz-text-button"
        aria-expanded={open}
        aria-controls={id}
        onClick={() => setOpen((shown) => !shown)}
      >
        {open ? "Hide details" : "Details"}
      </button>
      <span id={id} className="search-notice" hidden={!open}>
        {details.map((detail) => (
          <span key={detail}>{withCode(detail)}</span>
        ))}
      </span>
    </>
  );
}

function ResultRow({
  id,
  match,
  query,
  onOpen,
}: {
  /** The Ledger reads it to find the open row. */
  id: string;
  match: WorkspaceSearchMatch;
  query: string;
  onOpen: (beside: boolean) => void;
}) {
  const label = resultLabel(match);
  const note = isNoteMatch(match);
  const parts = excerptParts(match);
  const excerpt = parts && plainText(parts);
  const path = match.path || (note ? "Note" : "Code");
  const line = matchLine(match);
  const place = note || !line ? path : `${path}:${line}`;
  const title = <Highlighted text={label} query={query} />;

  return (
    <Row
      id={id}
      mark={
        note ? (
          typeMark(match.noteType, kindLabel(match))
        ) : (
          <FileCode2 size={14} strokeWidth={1.5} absoluteStrokeWidth aria-label="Code" />
        )
      }
      title={note ? title : <code className="search-symbol">{title}</code>}
      // An excerpt that only repeats the title would show the match twice.
      detail={
        excerpt &&
        excerpt !== label && <Highlighted text={fromMatch(excerpt, query)} query={query} />
      }
      onOpen={({ beside }) => onOpen(beside)}
      data-rhizome-cite={
        note && match.path
          ? JSON.stringify(
              recordTarget(label, match.nodeRef ?? { kind: "NOTE", notePath: match.path }),
            )
          : undefined
      }
      actions={
        <RowAction
          icon={<ArrowUpRight size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
          label={note ? "Open note" : "Open source"}
          onClick={() => onOpen(false)}
        />
      }
    >
      <span className="search-place">
        <span>{kindLabel(match)}</span>
        <MiddleTruncate text={place} tail={pathTail(place)} />
      </span>
    </Row>
  );
}

function ResultLeaf({
  match,
  query,
  onOpenNote,
}: {
  match: WorkspaceSearchMatch;
  query: string;
  onOpenNote: SearchWorkspaceProps["onOpenNote"];
}) {
  if (!isNoteMatch(match)) return <CodeLeaf match={match} onOpenNote={onOpenNote} />;
  const parts = excerptParts(match);

  return (
    <NoteLeaf
      target={noteTarget(match)}
      title={resultLabel(match)}
      path={match.path ?? ""}
      kind={kindLabel(match)}
      excerpt={
        parts && { text: plainText(parts), content: <Excerpt parts={parts} query={query} /> }
      }
      query={query}
      onOpenNote={onOpenNote}
    />
  );
}
