import { Search } from "lucide-react";
import { useRef } from "react";
import type { GraphResponse, SearchResponse } from "../api/types";
import { HeaderTool, ViewHeader } from "./ConfiguredViewHeader";
import { folderCoverage } from "./explorerNavigation";

type Props = {
  graph: GraphResponse;
  focusedPath?: string;
  filePath?: string;
  graphScopeLabel: string;
  displaySlot: (element: HTMLDivElement | null) => void;
  searchActive: boolean;
  searching: boolean;
  searchError: boolean;
  matchCount: number;
  searchOnlyMatches: boolean;
  setSearchOnlyMatches: (value: boolean) => void;
  query: string;
  setQuery: (value: string) => void;
  clearSearch: () => void;
  runSearch: () => void;
  showSuggestions: boolean;
  setShowSuggestions: (value: boolean) => void;
  suggestions: NonNullable<SearchResponse["matches"]>;
  onSelectFile: (path: string, kind?: string) => void;
  retrySearch: () => void;
};

export function ExplorerHeader({
  graph,
  focusedPath,
  filePath,
  graphScopeLabel,
  displaySlot: setDisplaySlot,
  searchActive,
  searching,
  searchError,
  matchCount,
  searchOnlyMatches,
  setSearchOnlyMatches,
  query,
  setQuery,
  clearSearch,
  runSearch,
  showSuggestions,
  setShowSuggestions,
  suggestions,
  onSelectFile,
  retrySearch,
}: Props) {
  const inputRef = useRef<HTMLInputElement>(null);

  const counts = (path?: string) => {
    const nodes = path
      ? graph.nodes.filter((n) => (n.notePath || n.path || "").startsWith(`${path}/`))
      : graph.nodes;

    const count = (kind: string) =>
      nodes.filter((n) => n.kind === kind).length.toLocaleString("en-US");

    return (
      <>
        <span>{count("note")} notes</span> <span>· {count("code")} code files</span>
      </>
    );
  };

  return (
    <ViewHeader
      className="explorer-header"
      title="Explorer"
      count={graph.nodes.length ? counts(focusedPath) : undefined}
      about={
        <>
          <span>{`${graphScopeLabel}. ${folderCoverage(graph)}`}</span>
          {focusedPath && <span>{counts()} in all.</span>}
        </>
      }
      facts={
        (filePath || focusedPath) && (
          <span className="view-header__fact" title={filePath ?? focusedPath}>
            {filePath
              ? `${filePath.split("/").pop()} neighbourhood`
              : focusedPath?.split("/").join(" / ")}
          </span>
        )
      }
      tools={
        <>
          <div className="explorer-bar__display" ref={setDisplaySlot} />
          <div
            className="explorer-bar__search"
            onBlur={(event) => {
              if (!event.currentTarget.contains(event.relatedTarget)) setShowSuggestions(false);
            }}
          >
            {searchActive && !searching && !searchError ? (
              <span className="explorer-bar__matches" role="status">
                {matchCount} {matchCount === 1 ? "match" : "matches"}
              </span>
            ) : null}
            {searchActive ? (
              <label className="explorer-bar__filter">
                <input
                  type="checkbox"
                  checked={searchOnlyMatches}
                  onChange={(e) => setSearchOnlyMatches(e.target.checked)}
                />
                Only matches
              </label>
            ) : null}
            <div className="configured-view__find-wrap">
              <HeaderTool
                className="configured-view__find-toggle"
                icon={<Search size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
                label="Find"
                aria-label="Find notes and code"
                tabIndex={-1}
                onClick={() => inputRef.current?.focus()}
              />
              <label className="configured-view__find">
                <Search size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />
                <input
                  ref={inputRef}
                  className="configured-view__search"
                  type="search"
                  aria-label="Search notes and code"
                  value={query}
                  onChange={(e) => {
                    setQuery(e.target.value);

                    if (e.target.value.trim() === "") {
                      clearSearch();
                    }
                  }}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      runSearch();
                      setShowSuggestions(false);
                    }

                    if (e.key === "Escape") {
                      setQuery("");
                      setShowSuggestions(false);
                      clearSearch();
                    }
                  }}
                  onFocus={() => {
                    setShowSuggestions(true);
                  }}
                  placeholder={searching ? "Searching…" : "Search notes and code"}
                />
              </label>
            </div>
            {showSuggestions && suggestions.length > 0 && (
              <div className="explorer-suggestions">
                {suggestions.map((suggestion) => (
                  <button
                    type="button"
                    key={suggestion.path}
                    onMouseDown={(e) => {
                      e.preventDefault();
                    }}
                    onClick={() => {
                      if (suggestion.path) onSelectFile(suggestion.path, suggestion.kind);
                      setShowSuggestions(false);
                    }}
                  >
                    <span className="explorer-suggestions__path">{suggestion.path}</span>
                    <span className="explorer-suggestions__kind">{suggestion.kind}</span>
                  </button>
                ))}
              </div>
            )}
            {searchError ? (
              <div className="explorer-bar__search-error" role="alert">
                Search unavailable.{" "}
                <button type="button" onClick={() => retrySearch()}>
                  Retry
                </button>
              </div>
            ) : null}
          </div>
        </>
      }
    />
  );
}
