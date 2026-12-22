// What Trace and Sections share on the Ledger (SPEC-0111): the states of the
// group's model, a record's mark, the "none has a problem" clause, and the
// open record with everything it links with.
import {
  Ask,
  Empty,
  Leaf,
  LeafAction,
  LeafItem,
  MoreToggle,
  NodeLink,
  NoteLink,
  RecordChip,
  RelativeTime,
  Section,
  StatusMark,
  openIssues,
  openNode,
  typeLabel,
  type LeafProps,
  type SectionStatus,
} from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";

import { RECORD_CAP } from "./api.ts";
import { lower, plural } from "./briefing-parts.tsx";
import { openMemberIssues } from "./components.tsx";
import { traceColumns, traceRow, type LinkGraph } from "./graph.ts";
import type { GroupModelState } from "./load.ts";
import {
  fieldLabel,
  fieldValue,
  isEmptyValue,
  isOutside,
  lifecycleValue,
  linkTargets,
  memberLabel,
  valueText,
  type FieldValue,
  type GroupModel,
  type GroupRecord,
  type LinkedNote,
  type Member,
  type MemberField,
} from "./model.ts";
import { wordsOf } from "./members.ts";
import { TypeDot } from "./overview-parts.tsx";

import "./trace-sections.css";

export const fmt = (count: number) => count.toLocaleString("en-US");

export const list = new Intl.ListFormat("en", { type: "conjunction" });

/** "3 work items", in the words a sentence uses. */
export const inWords = (model: GroupModel, member: Member, count: number) =>
  `${fmt(count)} ${lower(memberLabel(model, member, { count }))}`;

/** A Ledger's `status`, and what it says above rows that are not the whole group. */
type LedgerState = { status: SectionStatus; partial?: ReactNode };

export function ledgerState(state: GroupModelState): LedgerState {
  if (state.status === "error")
    return { status: { status: "error", error: state.error, retry: state.retry } };

  if (state.status !== "ready")
    return { status: { status: state.status === "loading" ? "loading" : "ready" } };

  const { model, refreshError } = state;
  const cut = model.members.filter((member) => member.truncated);

  const notes = [
    refreshError && `Could not refresh: ${refreshError.message}. Showing what loaded last.`,
    cut.length > 0 &&
      `Showing the ${fmt(RECORD_CAP)} most recently changed records of each type; ${list.format(
        cut.map((member) => memberLabel(model, member, { plural: true })),
      )} ${cut.length === 1 ? "has" : "have"} more.`,
  ].filter(Boolean);

  return { status: { status: "ready" }, partial: notes.length > 0 && notes.join(" ") };
}

/** Why a page has no group to show; nothing while there is one. */
export function MissingGroup({ state }: { state: GroupModelState }) {
  if (state.status !== "missing") return null;

  return state.name === null ? (
    <Empty title="No group is open">Open this view from a display group.</Empty>
  ) : (
    <Empty title={`No group named ${state.name}`}>
      It may have been renamed. The sidebar lists the groups there are.
    </Empty>
  );
}

/** "and none has a problem.", or how many problems the group's types have. */
export function GroupProblems({ model }: { model: GroupModel }) {
  const troubled = model.members.filter((member) => member.issueCount > 0);
  const count = troubled.reduce((sum, member) => sum + member.issueCount, 0);

  if (count === 0) return <>and none has a problem.</>;

  return (
    <>
      with{" "}
      <button
        type="button"
        className="rz-text-button"
        onClick={() => (troubled.length === 1 ? openMemberIssues(troubled[0]) : openIssues())}
      >
        {fmt(count)} {plural(count, "problem", "problems")}
      </button>
      .
    </>
  );
}

/** The record's status, or its type's dot when it has none. */
export function RowMark({ member, record }: { member: Member; record: GroupRecord }) {
  const value = lifecycleValue(member, record);

  return member.lifecycle && value !== null ? (
    <StatusMark value={value} values={member.lifecycle.values} hideLabel />
  ) : (
    <TypeDot type={record.type} />
  );
}

/** A title set in by its depth, which also names the record it is under. */
export function NestedTitle({
  record,
  depth,
  parent,
  children,
}: {
  record: GroupRecord;
  depth: number;
  parent: GroupRecord | null;
  children?: ReactNode;
}) {
  return (
    <>
      {depth > 0 && <span className="tr-indent" style={{ width: `${depth * 18}px` }} />}
      {record.title}
      {parent && <span className="sr-only">, under {parent.title}</span>}
      {children}
    </>
  );
}

/** A field's value as its enum labels it, or in plain words when it has no label. */
export function shownValue(field: MemberField, value: FieldValue | undefined) {
  const named = field.values.find((entry) => entry.name === value);

  return named ? (named.label ?? fieldLabel(named.name)) : valueText(value);
}

const ROWS = 8;

/** The first few lines of a list, and the rest on request. */
function Shortened<T>({
  items,
  children,
}: {
  items: readonly T[];
  children: (item: T) => ReactNode;
}) {
  const [open, setOpen] = useState(false);

  return (
    <>
      <ul>{(open ? items : items.slice(0, ROWS)).map(children)}</ul>
      {items.length > ROWS && (
        <MoreToggle hidden={items.length - ROWS} open={open} onToggle={() => setOpen(!open)} />
      )}
    </>
  );
}

/** What a record links with: records of each other member, then notes outside the group. */
function useConnections(model: GroupModel, graph: LinkGraph, member: Member, record: GroupRecord) {
  return useMemo(() => {
    const columns = traceColumns(model, graph, member.name);
    const row = traceRow(model, graph, columns, record);

    const members = columns.members.flatMap(({ member: name }) => {
      const other = model.memberIndex.get(name);
      const entries = row.get(name) ?? [];

      return other && entries.length > 0 ? [{ member: other, entries }] : [];
    });

    const seen = new Set<string>();

    const outside = [
      ...columns.outside.flatMap((link) =>
        linkTargets(record, link).map((note) => ({ note, by: fieldLabel(link.field) })),
      ),
      ...record.neighbors.map((note) => ({ note, by: null })),
    ].filter(({ note }) => {
      if (seen.has(note.key) || !isOutside(model, note)) return false;
      seen.add(note.key);

      return true;
    });

    return { members, outside };
  }, [model, graph, member, record]);
}

/** A type's label in words, for a type whose label is only its name too. */
export function typeName(model: GroupModel, type: string) {
  const labels = model.typeLabels.get(type);

  return labels && labels.label !== type ? typeLabel(labels) : wordsOf(type);
}

/** What the other end of a link outside the group is: the field that names it, or its type. */
function outsideKind(model: GroupModel, note: LinkedNote, by: string | null) {
  return by ?? (note.type === null ? "No type" : typeName(model, note.type));
}

/**
 * The open record: its status, its key fields, and everything it links with.
 * Pointing at a linked record lights the rows that hold it.
 */
export function RecordLeaf({
  model,
  graph,
  record,
}: {
  model: GroupModel;
  graph: LinkGraph;
  record: GroupRecord;
}) {
  const member = model.memberIndex.get(record.member);

  return member ? (
    <MemberRecord model={model} graph={graph} member={member} record={record} />
  ) : null;
}

function MemberRecord({
  model,
  graph,
  member,
  record,
}: {
  model: GroupModel;
  graph: LinkGraph;
  member: Member;
  record: GroupRecord;
}) {
  const { members, outside } = useConnections(model, graph, member, record);
  const type = typeName(model, record.type);
  const status = lifecycleValue(member, record);

  const fields = member.fields.flatMap((field) => {
    if (
      !field.key ||
      (field.kind !== "scalar" && field.kind !== "enum") ||
      field.name === member.lifecycle?.field ||
      field.name === member.summaryField
    )
      return [];

    const value = fieldValue(record, field);

    return isEmptyValue(value)
      ? []
      : [{ label: fieldLabel(field.name), value: shownValue(field, value) }];
  });

  const facts: LeafProps["facts"] = [
    {
      label: "Status",
      value: member.lifecycle && status !== null && (
        <StatusMark value={status} values={member.lifecycle.values} />
      ),
    },
    {
      label: "Problems",
      value: record.issueCount > 0 && (
        <button
          type="button"
          className="tr-problems"
          onClick={() => openIssues({ kind: "note", key: record.ref.notePath })}
        >
          {fmt(record.issueCount)} {plural(record.issueCount, "problem", "problems")}
        </button>
      ),
    },
    ...fields,
  ];

  return (
    <Leaf
      kind={
        <>
          <TypeDot type={record.type} />
          {type}
        </>
      }
      aside={
        record.updatedAt !== null && (
          <>
            Changed <RelativeTime value={record.updatedAt} />
          </>
        )
      }
      title={<NodeLink node={record.ref}>{record.title}</NodeLink>}
      lead={record.summary}
      facts={facts}
      actions={
        <>
          <LeafAction
            icon={<ArrowUpRight />}
            shortcut="Enter"
            onOpen={(options) => openNode(record.ref, options)}
          >
            Open
          </LeafAction>
          <Ask
            text={`Look at the ${lower(type)} "${record.title}" (${record.path}) and what it links with. Say where it stands and what it is missing.`}
          />
        </>
      }
    >
      {members.map(({ member: other, entries }) => (
        <Section
          key={other.name}
          title={memberLabel(model, other, { plural: true })}
          count={entries.length}
        >
          <Shortened items={entries}>
            {(entry) => (
              <LeafItem
                key={entry.record.key}
                mark={<RowMark member={other} record={entry.record} />}
                note={!entry.direct && "through another"}
              >
                <RecordChip
                  recordKey={entry.record.key}
                  title={entry.record.title}
                  indirect={!entry.direct}
                  onOpen={() => openNode(entry.record.ref)}
                  wrap
                  className="tr-link"
                >
                  {entry.record.title}
                </RecordChip>
              </LeafItem>
            )}
          </Shortened>
        </Section>
      ))}
      {outside.length > 0 && (
        <Section title="Outside the group" count={outside.length}>
          <Shortened items={outside}>
            {({ note, by }) => (
              <LeafItem key={note.key} note={outsideKind(model, note, by)}>
                <NoteLink path={note.path}>{note.title}</NoteLink>
              </LeafItem>
            )}
          </Shortened>
          {record.neighborsTruncated && (
            <p className="tr-quiet">More may link here than are listed.</p>
          )}
        </Section>
      )}
    </Leaf>
  );
}
