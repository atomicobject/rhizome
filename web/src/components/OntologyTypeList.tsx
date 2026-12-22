import type { OntologyAtlasResponse } from "../api/types";
import { Answer, Band, Flag, LeafAction, Ledger, Mark, Row, useLedgerSelection } from "./ledger";
import type { RailGroup } from "./noteRailGroups";
import { buildNotesPath } from "./notesRoute";
import { buildOntologyPath, type OntologyRouteSelection } from "./ontologyRoute";
import { firstSentence, KIND_LABELS, OntologyTypeLeaf } from "./OntologyTypeLeaf";
import { groupEntries, type OntologyEntry, ontologyEntries } from "./ontologyTypes";
import { typeAccentColor } from "../lib/typeAccent";
import type { TypeLabelFn } from "./typeLabels";
import { useTypeLabel } from "./typeLabels";

export type NavigateOntology = (
  next: OntologyRouteSelection,
  options?: { replace?: boolean; from?: "types"; beside?: boolean },
) => void;

export const TYPE_COLUMNS = [
  { label: "Type", width: "minmax(170px, 0.7fr)" },
  { label: "What it is", width: "minmax(0, 1.6fr)", narrow: "hide" as const },
  { label: "Kind", width: "96px" },
  { label: "Fields", width: "56px", align: "end" as const, narrow: "hide" as const },
  { label: "Records", width: "76px", align: "end" as const },
];

/** The rows of the type list, which an unknown type's page shows too. */
export function typeBands(
  bands: ReturnType<typeof groupEntries>,
  typeLabel: TypeLabelFn,
  onNavigate: NavigateOntology,
) {
  return bands.map(({ title, entries }) => [
    <Band key={title} title={title} count={entries.length} />,
    ...entries.map(({ name, doc, kind, count, problems }) => (
      <Row
        key={name}
        id={name}
        mark={<Mark kind="type" color={typeAccentColor(name)} label={KIND_LABELS[kind]} />}
        title={typeLabel(name)}
        href={buildOntologyPath({ kind: "type", name })}
        onOpen={({ beside }) => onNavigate({ kind: "type", name }, { beside, from: "types" })}
      >
        <span className="type-about">{firstSentence(doc.description).replaceAll("`", "")}</span>
        {KIND_LABELS[kind]}
        {doc.fields?.length ?? 0}
        {problems > 0 ? (
          <Flag tone="risk" label={`${problems} with problems`}>
            {count.toLocaleString("en-US")}
          </Flag>
        ) : (
          <span data-none={count === 0 || undefined}>{count.toLocaleString("en-US")}</span>
        )}
      </Row>
    )),
  ]);
}

const plural = (count: number, one: string, many: string) =>
  `${count.toLocaleString("en-US")} ${count === 1 ? one : many}`;

const sum = (entries: readonly OntologyEntry[], key: "count" | "problems") =>
  entries.reduce((total, entry) => total + entry[key], 0);

/** What the vault is made of, in one line: "457 notes and 3,056 items inside them". */
export function ontologySurvey(entries: readonly OntologyEntry[]) {
  const of = (kind: OntologyEntry["kind"]) => entries.filter((entry) => entry.kind === kind);
  const typeCount = entries.length - of("interface").length;
  const interfaces = of("interface").length;
  const embedded = sum(of("embedded"), "count");
  const concrete = [...of("note"), ...of("embedded")];

  return {
    types: `${plural(typeCount, "type", "types")}${interfaces ? ` and ${plural(interfaces, "interface", "interfaces")}` : ""}`,
    records: `${plural(sum(of("note"), "count"), "note", "notes")}${embedded ? ` and ${plural(embedded, "item", "items")} inside them` : ""}`,
    empty: concrete.filter((entry) => entry.count === 0).length,
    problems: sum(concrete, "problems"),
  };
}

export function OntologyTypeList({
  atlas,
  groups,
  open,
  onNavigate,
}: {
  atlas: OntologyAtlasResponse;
  groups: readonly RailGroup[];
  open?: string;
  onNavigate: NavigateOntology;
}) {
  const typeLabel = useTypeLabel();
  const entries = ontologyEntries(atlas);
  const bands = groupEntries(entries, groups);
  const survey = ontologySurvey(entries);

  const selection = useLedgerSelection({
    ids: bands.flatMap((band) => band.entries.map((entry) => entry.name)),
    value: open ?? null,
    onChange: (name, { replace }) =>
      onNavigate({ kind: "types", open: name ?? undefined }, { replace }),
  });

  const selected = entries.find((entry) => entry.name === selection.selected);

  return (
    <Ledger
      label="Types"
      columns={TYPE_COLUMNS}
      selection={selection}
      answer={
        <Answer
          verdict={
            survey.problems > 0
              ? `${plural(survey.problems, "record fails", "records fail")} validation.`
              : `${survey.types}.`
          }
        >
          {survey.problems > 0 && `${survey.types}: `}
          {survey.records}
          {survey.empty > 0 &&
            `. ${survey.empty === 1 ? "One type has" : `${survey.empty} types have`} no records yet`}
          .
        </Answer>
      }
      leaf={
        selected && (
          <OntologyTypeLeaf
            key={selected.name}
            entry={selected}
            atlas={atlas}
            actions={
              <>
                <LeafAction
                  shortcut="Enter"
                  href={buildOntologyPath({ kind: "type", name: selected.name })}
                  onOpen={({ beside }) =>
                    onNavigate({ kind: "type", name: selected.name }, { beside, from: "types" })
                  }
                >
                  Open type
                </LeafAction>
                {selected.count > 0 && (
                  <LeafAction href={buildNotesPath({ kind: "type", typeName: selected.name })}>
                    See records
                  </LeafAction>
                )}
              </>
            }
          />
        )
      }
    >
      {typeBands(bands, typeLabel, onNavigate)}
    </Ledger>
  );
}
