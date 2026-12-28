import { memo, type ReactNode } from "react";

import type { ViewExecuteResponse, ViewTableRow } from "../api/types";
import { recordHref } from "../views/recordLocation";
import { countOf, displayTitle } from "../lib/labels";
import type { CollectionProps } from "./collectionProps";
import { titleWithoutId } from "./collectionRows";
import { ConfiguredTableCellContent, configuredTableRowHasChanges } from "./ConfiguredTableCell";
import { fieldValue, recordDisplayTitle } from "./ConfiguredTableCellHelpers";
import { ChangedCell } from "./ConfiguredTableCellReadOnly";
import { TagMenu } from "./TagMenu";
import { capabilityFor, columnLabel, isIssueColumn } from "./ConfiguredViewModel";
import { isDeadlineField, isOverdue } from "./ConfiguredViewTableModel";
import { RelationLink } from "./RelationLink";
import { Card, Flag, Initials } from "./ledger";
import { rowTarget } from "./nativeCitation";
import { TypeDot, type TypeColor } from "./CollectionMark";
import { recordIdentifier, titleAndSummary } from "./recordFields";
import { SourceNoteLink } from "./SourceNoteLink";
import { useTypeLabel } from "./typeLabels";
import {
  lifecycleTag,
  recordFacts,
  type RelationFact,
  relationTitle,
  STALE_DAYS,
} from "./viewProfile";

/** What every card of a layout shares. The layout keeps it stable while only the selection moves. */
export type CardContext = Pick<
  CollectionProps,
  | "capabilities"
  | "profile"
  | "viewID"
  | "vaultKey"
  | "editSession"
  | "onStageOps"
  | "onOpenRow"
  | "issueCounts"
  | "onOpenIssues"
> & {
  /** The card a view writes itself. It wins over the one its type's profile gives. */
  layout?: NonNullable<ViewExecuteResponse["card"]>;
  mode: "board" | "cards";
  /** The type most rows have. Only a card of another type names its own. */
  commonType?: string;
  /** Cards open with a line for a status or an ID. Without one, their age sits at the foot. */
  topped: boolean;
  /** Some card has facts for its last line, so every card keeps one. */
  footed: boolean;
  typeColor: TypeColor;
};

type Props = CardContext & {
  id: string;
  row: ViewTableRow;
  /** Fields a heading already states, such as a board's column. One space between each. */
  omitFields?: string;
  /** Only the title and its age. */
  compact?: boolean;
  /** In progress, and unchanged for a month. */
  stale?: boolean;
  /** Other lanes this record is in too. */
  otherLanes?: number;
  busy?: boolean;
  draggable?: boolean;
  dragging?: boolean;
  dropClass?: string;
  /** Such as a board's Move menu. */
  actions?: ReactNode;
};

/** A record as a card: what it is, its title and summary, and one line of facts. */
export const ConfiguredViewCard = memo(function ConfiguredViewCard(props: Props) {
  const { id, row, mode, layout, capabilities, profile, compact, editSession } = props;
  const omitted = (props.omitFields ?? "").split(" ");
  const dirty = configuredTableRowHasChanges(row, editSession);
  const facts = layout || !profile ? null : recordFacts(row, profile, capabilities);
  const titleField = layout?.title.field ?? "title";
  const identifier = recordIdentifier(row, capabilities);
  const { preview, eyebrow } = layout ?? {};
  // A note's compact card is its title and its age, on one line.
  const inline = compact && row.ref.kind !== "EMBEDDED";
  const showsTop = props.topped && !inline;

  const cut =
    titleWithoutId(
      recordDisplayTitle(row, titleField, displayTitle(fieldValue(row, titleField) || row.title)),
      showsTop && (!eyebrow || fieldValue(row, eyebrow.field) === identifier) ? identifier : "",
    ) || "Untitled";

  const { title, summary } = titleAndSummary(
    cut,
    facts?.summary ??
      (preview && !omitted.includes(preview.field) ? fieldValue(row, preview.field) : ""),
  );

  // A view may preview any field. Statuses and links keep their marks there.
  const kind = preview && capabilityFor(capabilities, preview.field)?.valueKind;

  return (
    <Card
      id={id}
      data-row-revision={row.rowRevision}
      href={recordHref(row)}
      onOpen={({ beside }) => props.onOpenRow(row, beside ? "beside" : "activate")}
      busy={props.busy}
      draggable={props.draggable && !props.busy}
      className={`configured-card configured-card--${mode}${compact ? " configured-card--compact" : ""}${inline ? " configured-card--inline" : ""}${dirty ? " is-staged" : ""}${props.dragging ? " is-dragging" : ""}${props.dropClass ?? ""}`}
      data-rhizome-cite={JSON.stringify(rowTarget(row, capabilities, title))}
      title={
        <span title={title} className="configured-card__title">
          {title}
          {dirty && (
            <span
              className="configured-view__staged-dot"
              role="img"
              aria-label="Staged changes"
              title="Staged changes"
            />
          )}
        </span>
      }
    >
      {(link) => (
        <>
          {showsTop && <CardTop {...props} omitted={omitted} identifier={identifier} />}
          {inline && row.resolvedType !== props.commonType && (
            <TypeDot typeName={row.resolvedType} typeColor={props.typeColor} />
          )}
          <div className="configured-card__text">
            {link}
            {summary && !compact && (
              <p>
                {preview && (kind === "enum" || kind === "relation") ? (
                  <LayoutValue {...props} field={preview.field} />
                ) : (
                  displayTitle(summary)
                )}
              </p>
            )}
          </div>
          {!compact && !keyInFoot(props) && <KeyText facts={facts} />}
          {layout && !compact && <LayoutFields {...props} layout={layout} omitted={omitted} />}
          {inline ? (
            <span className="configured-card__end">
              <LayoutGlance {...props} omitted={omitted} />
              <CardAge {...props} />
              <CardFlags {...props} />
            </span>
          ) : (
            props.footed && <CardFoot {...props} facts={compact ? null : facts} omitted={omitted} />
          )}
          {props.actions}
        </>
      )}
    </Card>
  );
});

type PartProps = Props & { omitted: string[] };

type Facts = ReturnType<typeof recordFacts> | null;

/** Cards with no first line have room for the key text at the foot, across from the age. */
const keyInFoot = (props: Props) => props.mode === "cards" && !props.topped;

/** The first filled key text field, by name. */
function KeyText({ facts }: { facts: Facts }) {
  const [fact] = facts?.keyTexts ?? [];

  return (
    fact && (
      <p className="configured-card__key-text" title={fact.value}>
        <span>{fact.label}</span> {fact.value}
      </p>
    )
  );
}

/** When a note changed, marked where its work has stood still. */
function CardAge({ row, stale }: Props) {
  if (row.ref.kind === "EMBEDDED" || !row.updatedAt) return null;

  return (
    <span
      className={`configured-card__age${stale ? " configured-card__stale" : ""}`}
      title={stale ? `Unchanged for ${STALE_DAYS}+ days` : undefined}
    >
      {stale && <span className="sr-only">Unchanged </span>}
      <ChangedCell value={row.updatedAt} />
    </span>
  );
}

/** Problems found in the record's note, and other lanes it is in. */
function CardFlags({ row, issueCounts, onOpenIssues, otherLanes = 0 }: Props) {
  const path = row.ref.notePath || row.path || "";
  const issues = issueCounts?.get(path) ?? 0;

  return (
    <>
      {issues > 0 && (
        <button
          type="button"
          className="configured-card__issues"
          aria-label={`Open ${issues} ${issues === 1 ? "problem" : "problems"} for ${path}`}
          onClick={() => onOpenIssues?.({ kind: "note", key: path })}
        >
          {issues} {issues === 1 ? "issue" : "issues"}
        </button>
      )}
      {otherLanes > 0 && (
        <span title={`Also in ${otherLanes} other ${otherLanes === 1 ? "lane" : "lanes"}`}>
          +{otherLanes} {otherLanes === 1 ? "lane" : "lanes"}
        </span>
      )}
    </>
  );
}

/** A card's first line: its status, or what it is where its heading states the status. */
function CardTop(props: PartProps & { identifier: string }) {
  const { row, layout, capabilities, profile, omitted, identifier } = props;
  const typeLabel = useTypeLabel();
  const eyebrow = layout?.eyebrow;
  const lifecycle = layout ? null : lifecycleTag(row, profile, capabilities);
  const status = lifecycle && !omitted.includes(lifecycle.field) ? lifecycle : null;

  return (
    <div className="configured-card__top">
      {eyebrow && !omitted.includes(eyebrow.field) && fieldValue(row, eyebrow.field) ? (
        <LayoutValue {...props} field={eyebrow.field} />
      ) : (
        status && (
          <TagMenu
            key={row.rowRevision}
            row={row}
            tag={status}
            editSession={props.editSession}
            onStageOps={props.onStageOps}
          />
        )
      )}
      {row.resolvedType !== props.commonType && (
        <span className="configured-card__type">
          <TypeDot typeName={row.resolvedType} typeColor={props.typeColor} />
          <span aria-hidden="true">{typeLabel(row.resolvedType)}</span>
        </span>
      )}
      {!eyebrow && identifier && <code className="configured-card__id">{identifier}</code>}
      <span className="configured-card__end">
        {row.ref.kind !== "EMBEDDED" && <ChangedCell value={row.updatedAt} />}
      </span>
    </div>
  );
}

/** A card's last line: how it ranks, what it links to, who it is with, and when it changed. */
function CardFoot(props: PartProps & { facts: Facts }) {
  const { row, facts, omitted } = props;
  const typeLabel = useTypeLabel();
  const tags = facts?.orderedTags.filter((tag) => !omitted.includes(tag.field)) ?? [];
  const relation = facts?.relations.find((fact) => !omitted.includes(fact.field));
  const people = facts?.people.filter((fact) => !omitted.includes(fact.field)) ?? [];

  return (
    <div className="configured-card__foot">
      {!props.topped && row.resolvedType !== props.commonType && (
        <span className="configured-card__type">
          <TypeDot typeName={row.resolvedType} typeColor={props.typeColor} />
          <span aria-hidden="true">{typeLabel(row.resolvedType)}</span>
        </span>
      )}
      {keyInFoot(props) && <KeyText facts={facts} />}
      {tags.map((tag) => (
        <TagMenu
          key={JSON.stringify([tag.field, row.rowRevision])}
          row={row}
          tag={tag}
          editSession={props.editSession}
          onStageOps={props.onStageOps}
        />
      ))}
      {row.ref.kind === "EMBEDDED" && !omitted.includes("notePath") && (
        <SourceNoteLink row={row} onOpen={props.onOpenRow} />
      )}
      {relation && <FirstRelation {...props} fact={relation} />}
      {facts?.reverse.map((fact) => (
        <span key={fact.field} className="configured-card__count">
          {countOf(fact.count, fact.label)}
        </span>
      ))}
      <span className="configured-card__end">
        <CardFlags {...props} />
        {props.compact && <LayoutGlance {...props} />}
        <People facts={people} />
        {!props.topped && <CardAge {...props} />}
      </span>
    </div>
  );
}

function People({ facts }: { facts: RelationFact[] }) {
  return facts.flatMap((fact) =>
    fact.values.map((value, index) => (
      <Initials key={`${fact.field}:${index}`} name={relationTitle(value)} />
    )),
  );
}

/** What a compact card keeps of its layout's fields: when the record is due, and who has it. */
function LayoutGlance(props: PartProps) {
  const { row, layout, capabilities, profile, omitted } = props;
  const named = (layout?.fields ?? []).filter(({ field }) => !omitted.includes(field));

  const due = named.find(
    ({ field }) =>
      isDeadlineField(capabilityFor(capabilities, field)?.canonicalField ?? field) &&
      fieldValue(row, field) !== "",
  );

  const people = profile
    ? recordFacts(row, profile, capabilities).people.filter((fact) =>
        named.some(({ field }) => field === fact.field),
      )
    : [];

  return (
    <>
      {due && <LayoutValue {...props} field={due.field} />}
      <People facts={people} />
    </>
  );
}

/** The first record a field links to, and how many more there are. The open record lists them. */
function FirstRelation({
  fact,
  row,
  onOpenRow,
  typeColor,
}: Pick<Props, "row" | "onOpenRow" | "typeColor"> & { fact: RelationFact }) {
  const [first] = fact.values;

  if (!first) return null;

  return (
    <span
      className="configured-card__relation"
      title={`${fact.label}: ${fact.values.map(relationTitle).join(", ")}`}
    >
      <span className="sr-only">{fact.label}: </span>
      {first.ref?.typeName && !first.status && (
        <TypeDot typeName={first.ref.typeName} typeColor={typeColor} />
      )}
      <RelationLink row={row} value={first} onOpenRow={onOpenRow} />
      {fact.values.length > 1 && <span>+{fact.values.length - 1}</span>}
    </span>
  );
}

/** One field a view's own card layout names, shown as a table cell shows it. */
function LayoutValue(props: Props & { field: string }) {
  const { row, field, capabilities } = props;
  const capability = capabilityFor(capabilities, field);

  const content = (
    <ConfiguredTableCellContent
      viewID={props.viewID}
      vaultKey={props.vaultKey}
      row={row}
      field={field}
      columnIndex={1}
      capability={capability}
      editSession={props.editSession}
      onOpenRelation={props.onOpenRow}
    />
  );

  return isDeadlineField(capability?.canonicalField ?? field) &&
    isOverdue(row, fieldValue(row, field), capabilities) ? (
    <Flag tone="risk" label="Overdue">
      {content}
    </Flag>
  ) : (
    content
  );
}

/** The fields a view's own card layout lists, blank ones left out. */
function LayoutFields(props: PartProps & { layout: NonNullable<Props["layout"]> }) {
  const { row, layout, capabilities, omitted, issueCounts } = props;

  const fields = (layout.fields ?? []).filter(
    ({ field }) =>
      !omitted.includes(field) &&
      fieldValue(row, field) !== "" &&
      !isIssueColumn(field, issueCounts),
  );

  if (fields.length === 0) return null;

  return (
    <dl className="configured-card__fields">
      {fields.map((column, index) => (
        <div key={`${column.field}:${index}`} title={columnLabel(column, capabilities)}>
          <dt>{columnLabel(column, capabilities)}</dt>
          <dd>
            <LayoutValue {...props} field={column.field} />
          </dd>
        </div>
      ))}
    </dl>
  );
}
