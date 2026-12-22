import { Search } from "lucide-react";
import { useRef } from "react";
import type { GraphResponse, SearchResponse } from "../api/types";
import { HeaderTool, ViewHeader } from "./ConfiguredViewHeader";
import { folderCoverage } from "./explorerNavigation";

type Props = {
  graph: GraphResponse;
  focusedPath?: string;
  graphScopeLabel: string;
  /** Back from a folder to the whole vault. */
  onShowAll: () => void;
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
  graphScopeLabel,
  onShowAll,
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

    const count = (kind: string, one: string) => {
      const total = nodes.filter((n) => n.kind === kind).length;

      return `${total.toLocaleString("en-US")} ${one}${total === 1 ? "" : "s"}`;
    };

    return (
      <>
        <span>{count("note", "note")}</span> <span>· {count("code", "code file")}</span>
      </>
    );
  };

  return (
    <ViewHeader
      className="explorer-header"
      lead={
        focusedPath && (
          <>
            <button type="button" className="view-header__back" onClick={onShowAll}>
              Explorer
            </button>
            <span className="view-header__crumb" aria-hidden="true">
              /
            </span>
          </>
        )
      }
      title={focusedPath ? focusedPath.split("/").at(-1) : "Explorer"}
      titleHint={focusedPath}
      count={graph.nodes.length ? counts(focusedPath) : undefined}
      about={
        <>
          <span>{`${graphScopeLabel}. ${folderCoverage(graph)}`}</span>
          {focusedPath && <span>{counts()} in all.</span>}
        </>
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
                    <span className="explorer-suggestions__name">
                      {suggestion.path?.split("/").at(-1)}
                    </span>{" "}
                    <span className="explorer-suggestions__path" title={suggestion.path}>
                      {suggestion.path?.split("/").slice(0, -1).join("/")}
                    </span>{" "}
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
