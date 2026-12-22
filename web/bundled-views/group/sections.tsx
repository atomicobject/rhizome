// Sections (SPEC-0111): each member of the group as one band of the Ledger,
// with its most advanced, then newest, records under it. Hierarchical members
// nest. A member without records has no band. The leaf holds the open record,
// its other fields, and what it links with.
import {
  Answer,
  Band,
  Dash,
  Empty,
  HighlightProvider,
  Ledger,
  MoreToggle,
  Names,
  NoteLink,
  RelativeTime,
  Row,
  openCollection,
  openNode,
  orderedEnumValues,
  useLedgerSelection,
  type LedgerColumn,
  type ViewModuleProps,
} from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { useMemo, type ReactNode } from "react";

import { lower, plural } from "./briefing-parts.tsx";
import { openMemberIssues } from "./components.tsx";
import {
  linkGraph,
  sectionColumns,
  sectionOrder,
  sectionRows,
  type SectionColumn,
} from "./graph.ts";
import {
  GroupProblems,
  MissingGroup,
  NestedTitle,
  RecordLeaf,
  RowMark,
  fmt,
  inWords,
  ledgerState,
  list,
  shownValue,
  typeName,
} from "./group-ledger.tsx";
import { useGroupModel } from "./load.ts";
import {
  fieldLabel,
  fieldValue,
  isEmptyValue,
  lifecycleValue,
  linkTargets,
  memberLabel,
  type GroupModel,
  type GroupRecord,
  type Member,
} from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";

import "./trace-sections.css";

/** Rows shown per member before "Show N more". */
export const SECTION_ROWS = 8;

/** Fields shown beside the title; the leaf has the others. */
const DETAILS = 2;

/** Members the answer names before it only counts them. */
const NAMED = 5;

type DetailColumn = Exclude<SectionColumn, { kind: "lifecycle" }>;

/** True when one concrete type holds more than 90% of the member's records. */
function oneTypeDominates(member: Member) {
  const counts = new Map<string, number>();

  for (const record of member.records) counts.set(record.type, (counts.get(record.type) ?? 0) + 1);

  return Math.max(0, ...counts.values()) > member.records.length * 0.9;
}

/** The fields beside a member's titles. Its status is the mark before them. */
const detailColumns = (member: Member, shown: readonly GroupRecord[]) =>
  sectionColumns(member, shown)
    .filter(
      (column): column is DetailColumn =>
        column.kind === "field" || (column.kind === "type" && !oneTypeDominates(member)),
    )
    .slice(0, DETAILS);

function Detail({
  model,
  record,
  column,
}: {
  model: GroupModel;
  record: GroupRecord;
  column: DetailColumn;
}) {
  if (column.kind === "type") return typeName(model, record.type);

  const { field } = column;

  if (field.kind === "link") {
    const notes = linkTargets(record, { field: field.name, declaredBy: field.declaredBy });

    if (notes.length === 0) return <Dash />;

    return notes.length === 1 ? (
      <NoteLink path={notes[0].path} className="tr-chip">
        {notes[0].title}
      </NoteLink>
    ) : (
      <Names names={notes.map((note) => note.title)} />
    );
  }

  const value = fieldValue(record, field);

  return isEmptyValue(value) ? <Dash /> : shownValue(field, value);
}

/** "4 active, 112 complete, 1 archived": the statuses the member's records hold, in lifecycle order. */
function stages(member: Member) {
  const counts = new Map<string | null, number>();

  for (const record of member.records) {
    const value = lifecycleValue(member, record);
    counts.set(value, (counts.get(value) ?? 0) + 1);
  }

  return orderedEnumValues(member.lifecycle?.values ?? [])
    .flatMap(({ name, label }) => {
      const count = counts.get(name);

      return count ? [`${fmt(count)} ${lower(label ?? fieldLabel(name))}`] : [];
    })
    .join(", ");
}

function SectionsAnswer({ model, members }: { model: GroupModel; members: readonly Member[] }) {
  const total = members.reduce((sum, member) => sum + member.count, 0);

  const verdict =
    members.length > NAMED
      ? `${fmt(total)} notes in ${members.length} types,`
      : `${list.format(members.map((member) => inWords(model, member, member.count)))},`;

  return (
    <Answer
      verdict={verdict}
      after={
        model.guide && (
          <p className="tr-quiet">
            Guide: <NoteLink path={model.guide.path}>{model.guide.title}</NoteLink>
          </p>
        )
      }
    >
      <GroupProblems model={model} />
    </Answer>
  );
}

function Sections({ model, partial }: { model: GroupModel; partial: ReactNode }) {
  const graph = useMemo(() => linkGraph(model), [model]);

  const members = useMemo(
    () =>
      sectionOrder(model, graph).filter((member) => member.count > 0 || member.records.length > 0),
    [model, graph],
  );

  const expanded = useRememberedOpen("sections.expanded");
  const folded = useRememberedOpen("sections.open");

  const sections = members.map((member) => {
    const rows = sectionRows(member);
    // A lone member has the page to itself.
    const all = members.length === 1 || expanded.isOpen(member.name, false);
    const shown = all ? rows : rows.slice(0, SECTION_ROWS);

    return {
      member,
      rows,
      all,
      open: folded.isOpen(member.name, true),
      shown,
      details: detailColumns(
        member,
        shown.map((node) => node.record),
      ),
    };
  });

  const ids = sections.flatMap(({ open, shown }) =>
    open ? shown.map((node) => node.record.key) : [],
  );

  const selection = useLedgerSelection({ ids, param: "open" });

  const record =
    selection.selected === undefined ? undefined : model.records.get(selection.selected);

  const width = Math.max(0, ...sections.map(({ details }) => details.length));

  const columns = useMemo(
    (): LedgerColumn[] => [
      { label: "Note", width: "minmax(0, 1.7fr)" },
      ...Array.from({ length: width }, (_, index): LedgerColumn => ({
        // Each band names its own.
        label: "",
        width: "minmax(0, 1fr)",
        narrow: index > 0 ? "hide" : undefined,
      })),
      { label: "Changed", width: "58px", align: "end" },
    ],
    [width],
  );

  return (
    <HighlightProvider>
      <Ledger
        label={`${model.name} by type`}
        columns={columns}
        selection={selection}
        leaf={record && <RecordLeaf model={model} graph={graph} record={record} />}
        what="the group"
        partial={partial}
        answer={members.length > 0 && <SectionsAnswer model={model} members={members} />}
      >
        {sections.flatMap(({ member, rows, all, open, shown, details }) => {
          const label = memberLabel(model, member, { plural: true });
          const held = stages(member);
          const total = Math.max(member.count, rows.length);

          return [
            <Band
              key={`band:${member.name}`}
              title={label}
              count={fmt(member.count)}
              note={
                (held || member.issueCount > 0) && (
                  <>
                    {/* First, so a narrow band cuts the stages and never the problems. */}
                    {member.issueCount > 0 && (
                      <button
                        type="button"
                        className="tr-problems"
                        onClick={() => openMemberIssues(member)}
                      >
                        {fmt(member.issueCount)} {plural(member.issueCount, "problem", "problems")}
                      </button>
                    )}
                    {held && member.issueCount > 0 && ", "}
                    {held}
                  </>
                )
              }
              open={open}
              onToggle={() => folded.setOpen(member.name, !open)}
            >
              {Array.from({ length: width }, (_, index) => {
                const column = details.at(index);

                return column && (column.kind === "type" ? "Type" : column.label);
              })}
              <button
                type="button"
                className="tr-open"
                aria-label={`Open the list of ${lower(label)}`}
                title={`Open the list of ${lower(label)}`}
                onClick={() => openCollection(member.name)}
              >
                <ArrowUpRight aria-hidden="true" />
              </button>
            </Band>,
            ...(open ? shown : []).map(({ record: each, depth, parent }) => (
              <Row
                key={each.key}
                id={each.key}
                mark={<RowMark member={member} record={each} />}
                title={<NestedTitle record={each} depth={depth} parent={parent} />}
                onOpen={(options) => openNode(each.ref, options)}
              >
                {Array.from({ length: width }, (_, index) => {
                  const column = details.at(index);

                  return column && <Detail model={model} record={each} column={column} />;
                })}
                {each.updatedAt !== null && <RelativeTime value={each.updatedAt} />}
              </Row>
            )),
            open &&
              (rows.length > shown.length ||
                (all && members.length > 1 && rows.length > SECTION_ROWS)) && (
                <div key={`more:${member.name}`} role="row" className="rz-grid tr-more">
                  <div role="cell" />
                  <div role="cell">
                    <MoreToggle
                      hidden={rows.length - SECTION_ROWS}
                      open={all}
                      onToggle={() => expanded.setOpen(member.name, !all)}
                    />
                    {all && total > rows.length && (
                      <button
                        type="button"
                        className="rz-text-button rz-more"
                        onClick={() => openCollection(member.name)}
                      >
                        Open all {fmt(total)}
                      </button>
                    )}
                  </div>
                </div>
              ),
          ];
        })}
        {members.length === 0 && (
          <Empty title={`No notes in ${model.name} yet`}>
            It holds{" "}
            {list.format(
              model.members.map((member) => lower(memberLabel(model, member, { plural: true }))),
            )}
            . Overview says what each one is for.
          </Empty>
        )}
      </Ledger>
    </HighlightProvider>
  );
}

const WAITING: readonly LedgerColumn[] = [{ label: "" }];

export default function SectionsView(_props: ViewModuleProps) {
  const state = useGroupModel();
  const { status, partial } = ledgerState(state);

  return (
    <main aria-busy={(state.status === "ready" && state.refreshing) || undefined}>
      {state.status === "ready" ? (
        <Sections model={state.model} partial={partial} />
      ) : (
        <Ledger label="Notes by type" columns={WAITING} status={status} what="the group">
          <MissingGroup state={state} />
        </Ledger>
      )}
    </main>
  );
}
