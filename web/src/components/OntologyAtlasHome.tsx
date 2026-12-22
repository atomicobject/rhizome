import { lazy, Suspense, useState } from "react";

import type { OntologyAtlasResponse } from "../api/types";
import { ViewHeader } from "./ConfiguredViewHeader";
import { HeaderTabs } from "./HeaderTabs";
import { Empty, Ledger, SectionBody, type SectionStatus } from "./ledger";
import type { RailGroup } from "./noteRailGroups";
import type { OntologyRouteSelection } from "./ontologyRoute";
import { type NavigateOntology, OntologyTypeList, ontologySurvey } from "./OntologyTypeList";
import { ontologyEntries } from "./ontologyTypes";

const OntologyGraph = lazy(() =>
  import("./OntologyGraph").then((m) => ({ default: m.OntologyGraph })),
);

const TABS = [
  { id: "atlas", label: "Map" },
  { id: "types", label: "Types" },
] as const;

type Props = {
  atlas: OntologyAtlasResponse | null;
  /** The atlas's read, until there is one to show. */
  status?: SectionStatus;
  groups?: readonly RailGroup[];
  view?: Exclude<OntologyRouteSelection, { kind: "type" }>;
  onNavigate: NavigateOntology;
};

/** The whole ontology, as a map of how types relate or as a list of what each is. */
export function OntologyAtlasHome({
  atlas,
  status,
  groups = [],
  view = { kind: "atlas" },
  onNavigate,
}: Props) {
  const [tools, setTools] = useState<HTMLElement | null>(null);
  const survey = atlas?.schemaPresent ? ontologySurvey(ontologyEntries(atlas)) : null;

  const header = (
    <ViewHeader
      title="Ontology Atlas"
      about={survey && `${survey.types}, for ${survey.records}`}
      tabs={
        survey && (
          <HeaderTabs
            label="Atlas views"
            tabs={TABS}
            active={view.kind}
            onSelect={(kind) => onNavigate({ kind })}
          />
        )
      }
      toolsRef={setTools}
    />
  );

  if (!atlas)
    return (
      <>
        {header}
        <Ledger label="Types" what="the ontology" columns={[{ label: "" }]} status={status} />
      </>
    );

  if (!survey)
    return (
      <>
        {header}
        <Ledger label="Types" columns={[{ label: "" }]}>
          <Empty title="No ontology yet">
            Add a <code>.rhizome/ontology/*.graphql</code> file that declares types of notes, their
            fields, and how they relate. Every type then shows here, as a list and on a map.
          </Empty>
        </Ledger>
      </>
    );

  if (view.kind === "types")
    return (
      <>
        {header}
        <OntologyTypeList atlas={atlas} groups={groups} open={view.open} onNavigate={onNavigate} />
      </>
    );

  return (
    <>
      {header}
      <div className="ontology-atlas__map">
        <Suspense fallback={<SectionBody status={{ status: "loading" }} what="the map" />}>
          <OntologyGraph atlas={atlas} tools={tools} />
        </Suspense>
      </div>
    </>
  );
}
