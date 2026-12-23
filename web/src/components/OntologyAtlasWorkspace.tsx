import { useQuery } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";

import { getOntologyAtlas } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import { IndexingContent } from "./IndexingCover";
import { OntologyAtlasHome } from "./OntologyAtlasHome";
import { sectionStatus } from "./ledger";
import { OntologyTypeDetail } from "./OntologyTypeDetail";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import { buildRailGroups, groupLabel } from "./noteRailGroups";
import { buildOntologyPath, parseOntologyRoute } from "./ontologyRoute";
import type { NavigateOntology } from "./OntologyTypeList";
import { RailIcon, TypeTree, useRail } from "./RailTree";
import {
  summaryCountsKnown,
  useOntologySummaryQuery,
  useViewCatalogQuery,
} from "./useNotesQueries";
import { WorkbenchSidebar } from "./WorkbenchSidebar";
import { useWorkbenchSidebar } from "./sidebarState";

const EXPANDED_KEY = "rhizome:ontology:sidebar:expanded:v1";

export function OntologyAtlasWorkspace({
  sidebarTitle,
  sidebarHint,
}: {
  sidebarTitle?: string | null;
  sidebarHint?: string | null;
}) {
  const { pathname, search } = useLocationSnapshot();
  const selection = parseOntologyRoute(pathname, search);
  const selected = selection.kind === "type" ? selection.name : null;
  const sidebarShown = !useWorkbenchSidebar().collapsed;
  const summaryQuery = useOntologySummaryQuery();
  const catalogQuery = useViewCatalogQuery();
  const summary = summaryQuery.data ?? null;

  const groups = useMemo(() => {
    const labels = new Map<string, string>();

    for (const target of catalogQuery.data?.targets ?? []) {
      if (target.kind === "group" && target.label) labels.set(target.name, target.label);
    }

    return buildRailGroups(summary, { includeEmbedded: true })
      .map((group) => {
        const display = labels.get(group.name);

        return display ? { ...group, label: display } : group;
      })
      .sort((left, right) =>
        left.name === "Other"
          ? 1
          : right.name === "Other"
            ? -1
            : groupLabel(left).localeCompare(groupLabel(right)),
      );
  }, [summary, catalogQuery.data?.targets]);

  const { railProps, ...expansion } = useRail(EXPANDED_KEY, groups, selected);

  const atlasQuery = useQuery({
    queryKey: queryKeys.ontology.atlas(),
    queryFn: ({ signal }) => getOntologyAtlas({ signal }),
  });

  const atlas = atlasQuery.data ?? null;

  const navigate = useCallback<NavigateOntology>((next, { replace, from, beside } = {}) => {
    const url = buildOntologyPath(next);

    if (beside) {
      window.open(url, "_blank", "noopener,noreferrer");

      return;
    }

    if (url !== `${window.location.pathname}${window.location.search}`)
      window.history[replace ? "replaceState" : "pushState"]({ from }, "", url);

    notifyLocationChange();
  }, []);

  const onSelectType = useCallback((name: string) => navigate({ kind: "type", name }), [navigate]);
  const onBack = useCallback(() => navigate({ kind: "atlas" }), [navigate]);

  return (
    <div className="workspace workbench">
      <WorkbenchSidebar title={sidebarTitle} titleHint={sidebarHint}>
        <aside className="notes-left-rail" aria-label="Ontology navigation" {...railProps}>
          <div className="notes-left-rail__collections">
            <div className="ontology-type-list">
              <div className="ontology-type-row-wrap">
                <button
                  type="button"
                  data-rail-row
                  className={`ontology-type-row ontology-type-row--pseudo${selected === null ? " is-selected" : ""}`}
                  aria-current={selected === null ? "page" : undefined}
                  onClick={onBack}
                >
                  <RailIcon name="atlas" />
                  <span className="ontology-type-row__label">Atlas</span>
                </button>
              </div>
              {!summary && summaryQuery.isError ? (
                <p className="notes-left-rail__state" role="status">
                  Types unavailable.{" "}
                  <button type="button" onClick={() => void summaryQuery.refetch()}>
                    Retry
                  </button>
                </p>
              ) : null}
              <TypeTree
                groups={groups}
                expansion={expansion}
                active={sidebarShown}
                selected={selected}
                showCounts={summaryCountsKnown(summary)}
                onSelect={onSelectType}
                selectEmbedded
              />
            </div>
          </div>
        </aside>
      </WorkbenchSidebar>
      <div className="workbench__panel">
        <div className="ontology-atlas-workspace">
          <IndexingContent>
            {selection.kind === "type" ? (
              <OntologyTypeDetail
                name={selection.name}
                atlas={atlas}
                groups={groups}
                onNavigate={navigate}
              />
            ) : (
              <OntologyAtlasHome
                atlas={atlas}
                status={atlas ? undefined : sectionStatus(atlasQuery)}
                groups={groups}
                view={selection}
                onNavigate={navigate}
              />
            )}
          </IndexingContent>
        </div>
      </div>
    </div>
  );
}
