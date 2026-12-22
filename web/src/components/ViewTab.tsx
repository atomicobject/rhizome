import { isJsonObject } from "../api/parse";
import { isConfiguredViewVariant } from "./ConfiguredViewModel";
import { memo, useEffect, useMemo } from "react";
import { ViewHost, ViewPreferenceReset, type ViewServices } from "../views/ViewHost";
import { ViewSelector } from "../views/ViewSelector";
import { useRecordLocation } from "../views/recordLocation";
import { useViewSelection } from "../views/useViewSelection";
import { ApiError } from "../api/client";
import type { ViewChoice, ViewTarget } from "../api/types";
import type { ViewTab as ViewTabModel } from "./useNoteTabs";
import { Empty, Ledger, sectionStatus } from "./ledger";
import { isNarrow } from "./ledger/ledgerKeys";
import { useHiddenViewQuery, useViewCatalogQuery } from "./useNotesQueries";
import { useTypeLabel, viewDisplayName } from "./typeLabels";
import { useViewHeaderSlotRefs, ViewHeader, ViewHeaderSlotsProvider } from "./ConfiguredViewHeader";

type Props = {
  tab: ViewTabModel;
  active: boolean;
  editSession: Pick<
    ViewServices,
    "session" | "readLifecycle" | "vaultKey" | "busy" | "unacknowledged" | "onStartEditing"
  >;
  onOpenNote: ViewServices["onOpenNote"];
  onOpenNode?: ViewServices["onOpenNode"];
  onOpenView?: ViewServices["onOpenView"];
  onStageOps: ViewServices["onStageOps"];
  onOpenIssues: NonNullable<ViewServices["onOpenIssues"]>;
  onSelectCollection?: ViewServices["onSelectCollection"];
  onOpenSearch?: ViewServices["onOpenSearch"];
  onTitle: (id: string, title: string) => void;
};

const isMissing = (error: Error | null) => error instanceof ApiError && error.status === 404;

export const ViewTab = memo(function ViewTab({
  tab,
  active,
  editSession,
  onOpenNote,
  onOpenNode,
  onOpenView,
  onStageOps,
  onOpenIssues,
  onSelectCollection,
  onOpenSearch,
  onTitle,
}: Props) {
  const catalog = useViewCatalogQuery(active);
  const listed = catalog.data?.views.find((view) => view.id === tab.viewId);
  const hidden = useHiddenViewQuery(tab.viewId, active && Boolean(catalog.data) && !listed);
  const entry = listed ?? hidden.data ?? null;

  const target = catalog.data?.targets?.find(
    (target) => target.kind === "standalone" && target.name === tab.viewId,
  );

  const fallback: ViewTarget = useMemo(() => {
    const variant = entry?.defaults?.variant ?? "";

    const choice: ViewChoice = {
      id: tab.viewId,
      name: entry?.name ?? tab.title,
      viewId: tab.viewId,
      renderer: entry?.source.kind === "custom" ? "custom" : "table",
      variant: isConfiguredViewVariant(variant) ? variant : undefined,
    };

    return {
      kind: "standalone",
      name: tab.viewId,
      choices: [choice],
      defaultChoiceId: choice.id,
      panel: { kind: "none" },
    };
  }, [entry, tab.title, tab.viewId]);

  const header = useViewHeaderSlotRefs();
  const { onRecordChange } = useRecordLocation(tab.viewParams, active);

  const selected = useViewSelection({
    target: target ?? fallback,
    views: catalog.data?.views,
    vaultKey: editSession.vaultKey ?? null,
    onSelect: () => {
      // On a narrow page the open record covers the layout just asked for.
      if (isNarrow(header.slots.tools?.closest<HTMLElement>(".view-header") ?? null))
        onRecordChange(null, { replace: true });
    },
  });

  const typeLabel = useTypeLabel();
  const name = entry ? viewDisplayName(entry, typeLabel) : null;
  useEffect(() => {
    if (name && name !== tab.title) onTitle(tab.id, name);
  }, [name, tab.id, tab.title, onTitle]);

  if (!entry)
    return hidden.isError ? (
      <>
        <ViewHeader title={tab.title} />
        <Ledger
          label={tab.title}
          columns={[{}]}
          status={isMissing(hidden.error) ? undefined : sectionStatus(hidden)}
          what="this view"
        >
          <Empty key="gone" title="This view is no longer available">
            Its file was renamed or removed. Close this tab, or choose another view in the sidebar.
          </Empty>
        </Ledger>
      </>
    ) : null;

  const choice = selected.choice ?? fallback.choices[0];
  const viewTarget = target ?? fallback;

  const sourceType = entry.source.type || entry.source.interface;

  return (
    <ViewHeaderSlotsProvider value={header.slots}>
      <ViewHeader
        title={name}
        titleHint={name ?? undefined}
        about={
          <>
            {entry.description ? (
              <span>{entry.description}</span>
            ) : (
              !entry.generated && sourceType && <span>{typeLabel(sourceType)}</span>
            )}
            <span className="view-header__subtitle" ref={header.subtitleRef} />
          </>
        }
        countRef={header.countRef}
        toolsRef={header.toolsRef}
        tabToolsRef={header.tabToolsRef}
        tabsRef={viewTarget.choices.length > 1 ? undefined : header.tabsRef}
        tabs={
          <ViewSelector
            target={viewTarget}
            selectedId={choice.id}
            onSelect={selected.select}
            status={selected}
            trailing={
              <ViewPreferenceReset
                choice={choice}
                definition={entry}
                context={{ kind: "standalone" }}
                vaultKey={editSession.vaultKey}
              />
            }
          />
        }
      />
      {selected.loading && viewTarget.choices.length > 1 ? (
        <p role="status">Loading view…</p>
      ) : (
        <ViewHost
          view={{ id: choice.viewId ?? choice.id, name: choice.name }}
          choice={choice}
          definition={entry}
          configuration={isJsonObject(entry.configuration) ? entry.configuration : undefined}
          context={{ kind: "standalone" }}
          viewParams={tab.viewParams}
          active={active}
          services={{
            ...editSession,
            onOpenNote,
            onOpenNode,
            onOpenView,
            onStageOps,
            onOpenIssues,
            onSelectCollection,
            onOpenSearch,
          }}
        />
      )}
    </ViewHeaderSlotsProvider>
  );
});
