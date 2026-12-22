import { useId, useState } from "react";

import type { OntologyAtlasResponse } from "../api/types";
import { ViewHeader } from "./ConfiguredViewHeader";
import { HeaderTabs } from "./HeaderTabs";
import { Empty, Leaf, Ledger, sectionStatus } from "./ledger";
import { Markdown } from "./markdown/Markdown";
import type { RailGroup } from "./noteRailGroups";
import { OntologyTypeLeaf } from "./OntologyTypeLeaf";
import { type NavigateOntology, TYPE_COLUMNS, typeBands } from "./OntologyTypeList";
import { SchemaPanel } from "./OntologyTypeSchema";
import { groupEntries, type OntologyEntry, ontologyEntries } from "./ontologyTypes";
import { useTypeLabel } from "./typeLabels";
import { useOntologyTypeQuery } from "./useNotesQueries";
import { useActiveEditSession } from "./useOntologyEditSession";

const TABS = [
  { id: "overview", label: "Overview" },
  { id: "guide", label: "Authoring guide" },
  { id: "schema", label: "Schema" },
] as const;

type DetailTab = (typeof TABS)[number]["id"];

type Props = {
  name: string;
  atlas: OntologyAtlasResponse | null;
  groups?: readonly RailGroup[];
  onNavigate: NavigateOntology;
};

/** One type's page: what it is, how to write one, and its whole schema. */
export function OntologyTypeDetail({ name, atlas, groups = [], onNavigate }: Props) {
  const [chosen, setChosen] = useState<{ name: string; tab: DetailTab }>({ name, tab: "overview" });
  const tab = chosen.name === name ? chosen.tab : "overview";
  const id = useId();
  const typeLabel = useTypeLabel();
  const query = useOntologyTypeQuery(name, useActiveEditSession());
  const { data } = query;
  const entries = ontologyEntries(atlas);
  const known = entries.find((entry) => entry.name === name);
  const fromTypes = window.history.state?.from === "types";

  const lead = (
    <>
      <button
        type="button"
        className="view-header__back"
        onClick={() => onNavigate(fromTypes ? { kind: "types", open: name } : { kind: "atlas" })}
      >
        {fromTypes ? "Types" : "Atlas"}
      </button>
      <span className="view-header__crumb" aria-hidden="true">
        /
      </span>
    </>
  );

  // The atlas names every type and interface, so a name it lacks is not worth a retry.
  if (query.error && !data && atlas && !known)
    return (
      <>
        <ViewHeader lead={lead} title={typeLabel(name)} titleHint={name} />
        <Ledger label="Types" columns={TYPE_COLUMNS.map((column) => ({ ...column, label: "" }))}>
          <Empty title={`No type named “${name}”`}>
            The schema does not declare it. It may have been renamed or removed.
            {entries.length > 0 && " The types it does declare are below."}
          </Empty>
          {typeBands(groupEntries(entries, groups), typeLabel, onNavigate)}
        </Ledger>
      </>
    );

  // The atlas knows the type before its own read arrives, and stands in for it.
  const doc = data?.type ?? known?.doc;

  const role = doc?.role?.toLowerCase();

  const entry: OntologyEntry = {
    name,
    doc: doc ?? {},
    kind:
      role === "interface" || known?.kind === "interface"
        ? "interface"
        : role === "section"
          ? "section"
          : doc?.locator === "EMBEDDED"
            ? "embedded"
            : "note",
    count: data?.count ?? known?.count ?? 0,
    problems: data?.issueCount ?? known?.problems ?? 0,
  };

  const reading = {
    status: data ? undefined : sectionStatus(query),
    partial: data && query.error && "This type could not be refreshed, so it may be out of date.",
    onRetry: () => void query.refetch(),
  };

  return (
    <>
      <ViewHeader
        lead={lead}
        title={typeLabel(name)}
        titleHint={name}
        count={data && entry.kind !== "section" && entry.count.toLocaleString("en-US")}
        tabs={
          <HeaderTabs
            id={id}
            label="Type view"
            tabs={TABS}
            active={tab}
            onSelect={(next) => setChosen({ name, tab: next })}
          />
        }
      />
      <div
        id={`${id}-panel`}
        role="tabpanel"
        aria-labelledby={`${id}-${tab}`}
        className="rz-leaf-page type-page"
      >
        {tab === "overview" && (
          <OntologyTypeLeaf entry={entry} atlas={atlas} notes={data?.notes} {...reading} />
        )}
        {tab === "guide" && (
          <Leaf {...reading} what="this type" title={typeLabel(name)} className="type-guide">
            {data?.authoringGuide?.trim() ? (
              <Markdown>{data.authoringGuide}</Markdown>
            ) : (
              <p className="rz-quiet">
                This type has no authoring guide. Add <code>authoring</code> guidance to it in the
                schema.
              </p>
            )}
          </Leaf>
        )}
        {tab === "schema" && <SchemaPanel type={entry.doc} title={typeLabel(name)} {...reading} />}
      </div>
    </>
  );
}
