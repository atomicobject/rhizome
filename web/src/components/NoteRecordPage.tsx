import { type ReactElement, type ReactNode, useMemo, useState } from "react";

import { publicWorkspaceRef, queryPublicGraphQLOperation } from "../api/client";
import type {
  NodeFieldEnumOption,
  NodeRef,
  NodeWorkspace,
  OntologyEditSessionResponse,
} from "../api/types";
import { displayTitle, enumLabel } from "../lib/labels";
import { useTypePalette } from "../lib/typeAccent";
import { publicTypeName } from "../lib/typeNames";
import { typeColor } from "../lib/typePalette";
import { useStagedQuery } from "../staging/stagedQuery";
import { parseViewNodeRef } from "../views/context";
import { fieldLinkLabel, fieldLinksForValues } from "./FieldLinkValues";
import { Band, Ledger, Mark, Row } from "./ledger";
import { InfoLinks } from "./body/NoteInfoRows";
import { noteLinks } from "./body/noteInfoBuckets";
import {
  bandRecords,
  contentNodes,
  heldRecords,
  holderOf,
  introOf,
  noteSections,
  recordId,
  recordListQuery,
  type RecordFields,
  type RecordSource,
} from "./recordPage";
import { effectiveFieldCapability, hasValue, pickIdentityFields } from "./ontologyFieldPicking";
import { StatusIcon, statusWordTone } from "./StatusMark";
import { TypeChip } from "./TypeChip";
import { type TypeLabelFn, useTypeLabel } from "./typeLabels";
import { selectWorkspaceRelationGroups } from "./workspaceGraph";

/** The note an open record is part of. */
export type RecordNote = {
  workspace: NodeWorkspace;
  /** The record the page is for, and its name, which show while it loads. */
  requested: NodeRef | null;
  title: string;
  /** Shows another of the note's records in this page. */
  onSelect: (ref: NodeRef, title: string) => void;
  /** Opens a note, or a section of this one. */
  onOpen: (target: string, beside: boolean) => void;
};

/** The open record, and what its fields say about the others of its type. */
export type OpenRecord = {
  source: RecordSource;
  typeName: string;
  fields: RecordFields;
  /** The fields its rows leave out of a sentence, from `fieldNames`. */
  known: ReadonlySet<string>;
  statuses?: readonly NodeFieldEnumOption[];
};

const NO_FIELDS: ReadonlySet<string> = new Set();

/** Enough for every note seen; a note with more says so. */
const RECORD_LIMIT = 200;

type RecordRow = {
  title?: string | null;
  content?: string | null;
  ref: Parameters<typeof parseViewNodeRef>[0];
  done?: boolean | string | null;
  status?: string | null;
};

/**
 * The records of the open one's type in its note. The note's read holds the
 * ones with headings; those written as list items take one read of their own.
 */
function useNoteRecords(
  note: NodeWorkspace,
  open: OpenRecord | null,
  session: OntologyEditSessionResponse | null,
) {
  const typeName = open?.typeName ?? "";
  const held = useMemo(() => heldRecords(note, typeName), [note, typeName]);
  const path = note.node.notePath;

  const read = useStagedQuery({
    subject: ["note-records", path, typeName],
    refinement: note.version,
    session,
    enabled: Boolean(typeName) && held.length === 0,
    queryFn: async ({ signal, editSession }) => {
      const { data } = await queryPublicGraphQLOperation<{ records?: RecordRow[] | null }>(
        recordListQuery(typeName, open?.fields ?? {}),
        { path, first: RECORD_LIMIT },
        "NoteRecords",
        { signal, editSession },
      );

      return (data?.records ?? []).flatMap((row): RecordSource[] => {
        const ref = parseViewNodeRef(row.ref);

        return ref
          ? [
              {
                ref,
                title: row.title ?? "",
                content: row.content ?? "",
                item: true,
                status: row.status ?? undefined,
                done: open?.fields.checkbox ? String(row.done) === "true" : undefined,
              },
            ]
          : [];
      });
    },
  });

  return {
    records: held.length > 0 ? held : (read.data ?? []),
    settled: held.length > 0 || (!read.isFetching && !read.isPending),
    failed: read.isError,
    retry: () => void read.refetch(),
  };
}

function RowMark({
  entry,
  color,
  typeLabel,
  statuses,
}: {
  entry: { done?: boolean; status?: string };
  color: string;
  typeLabel: string;
  statuses?: readonly NodeFieldEnumOption[];
}) {
  if (entry.done !== undefined)
    return (
      <Mark
        kind="commitment"
        fill={entry.done ? "done" : "ring"}
        label={entry.done ? "Done" : "Open"}
      />
    );

  if (!entry.status) return <Mark kind="type" color={color} label={typeLabel} />;
  const option = statuses?.find((each) => each.value === entry.status);
  const label = enumLabel(entry.status, option?.label);

  return (
    <span className="rz-mark" title={label}>
      <StatusIcon tone={statusWordTone(label, option?.tone)} />
      <span className="sr-only">{label}</span>
    </span>
  );
}

/** What the note is, over the list of its records. It opens the note. */
function NoteHead({ note, onOpen }: { note: NodeWorkspace; onOpen: RecordNote["onOpen"] }) {
  const typeLabel = useTypeLabel();
  const type = publicTypeName(note.node.resolvedType);

  const { identifier, status } = pickIdentityFields(
    (note.nodes ?? []).flatMap((node) =>
      node.kind === "field" && node.parentId === note.focusedNodeId ? [node] : [],
    ),
  );

  const statusValue = status?.field.values?.[0];

  const statusName =
    statusValue &&
    enumLabel(
      statusValue,
      status?.field.capability?.enumOptions?.find((option) => option.value === statusValue)?.label,
    );

  return (
    <div className="record-page__note">
      <div className="record-page__note-kind">
        <TypeChip name={type}>{type ? typeLabel(type) : "Note"}</TypeChip>
        {identifier?.field.values?.[0] && <code>{identifier.field.values[0]}</code>}
        {statusName && <span className="record-page__note-status">{statusName}</span>}
      </div>
      <button
        type="button"
        className="record-page__note-title"
        onClick={(event) => onOpen(note.node.notePath, event.metaKey || event.ctrlKey)}
      >
        {displayTitle(note.content.title || note.node.title) || note.node.notePath}
      </button>
    </div>
  );
}

const FactRow = ({ label, children }: { label: string; children: ReactNode }) => (
  <div className="ontology-properties__row">
    <dt className="ontology-properties__key">{label}</dt>
    <dd className="ontology-properties__value">{children}</dd>
  </div>
);

/**
 * What the page knows about a record besides its fields: the record it is part
 * of, the notes that link to it, and for one written as a list item, the words
 * over its list and what its note is for.
 */
export function recordContext({
  note,
  workspace,
  item,
  links,
  typeLabel,
  prose,
}: {
  note: RecordNote;
  workspace: NodeWorkspace;
  item: boolean;
  /** Whether to list the notes that link here, which the right pane also does. */
  links: boolean;
  typeLabel: TypeLabelFn;
  prose: (markdown: string) => ReactNode;
}): ReactElement[] {
  const rows: ReactElement[] = [];
  const { parentRef, parentTitle } = workspace.node;
  const root = note.workspace;

  if (parentRef && parentRef.kind !== "NOTE") {
    const type = publicTypeName(parentRef.typeName);

    rows.push(
      <FactRow key="parent" label={type ? typeLabel(type) : "Part of"}>
        <InfoLinks
          rows={[
            { target: publicWorkspaceRef(parentRef), label: displayTitle(parentTitle) || "Open" },
          ]}
          from={workspace.node.notePath}
          onOpen={(target, mode) => note.onOpen(target, mode === "beside")}
        />
      </FactRow>,
    );
  }

  const from = links
    ? noteLinks(
        workspace,
        selectWorkspaceRelationGroups(workspace, workspace.focusedNodeId),
        typeLabel,
        NO_FIELDS,
      ).from
    : [];

  for (const type of new Set(from.map((row) => row.type))) {
    const linked = from.filter((row) => row.type === type);

    rows.push(
      <FactRow
        key={`from:${type}`}
        label={type ? typeLabel(type, linked.length > 1) : "Linked from"}
      >
        <InfoLinks
          rows={linked}
          from={workspace.node.notePath}
          onOpen={(target, mode) => note.onOpen(target, mode === "beside")}
        />
      </FactRow>,
    );
  }

  if (!item) return rows;
  const markdown = workspace.content.markdown ?? "";
  const holder = holderOf(contentNodes(root), markdown);
  const intro = introOf(holder?.data.markdown ?? "", markdown);

  if (intro)
    rows.push(
      <FactRow key="says" label="The note says">
        {prose(intro)}
      </FactRow>,
    );

  const summary = (root.nodes ?? []).find(
    (node) =>
      node.kind === "field" &&
      node.parentId === root.focusedNodeId &&
      node.field.name === "summary",
  );

  const purpose = summary?.kind === "field" ? summary.field.values?.[0] : undefined;
  const type = publicTypeName(root.node.resolvedType);

  if (purpose)
    rows.push(
      <FactRow key="note" label={type ? typeLabel(type) : "Note"}>
        {prose(purpose)}
      </FactRow>,
    );

  return rows;
}

/** The notes a note points at with a field of its own, such as an effort's specs. */
function relatedNotes(note: NodeWorkspace) {
  return (note.nodes ?? []).flatMap((node) => {
    if (node.kind !== "field" || node.parentId !== note.focusedNodeId || !hasValue(node)) return [];
    const { valueKind, targetType } = effectiveFieldCapability(node);

    // A person is something the note says of itself, not somewhere its work goes on.
    if (valueKind !== "relation" || targetType === "Person") return [];
    const links = fieldLinksForValues(node.field.values ?? [], node.field.links);

    return [{ name: node.field.name, links: links.filter((link) => link.ref) }];
  });
}

/**
 * A record that is part of a note: the note's records of the same kind on the
 * sheet, with the notes it points at and its other sections, and the open one
 * on the leaf. Below 900px the leaf is the page, and its bar leads to the list.
 */
export function NoteRecordPage({
  note,
  record,
  session,
  children,
}: {
  note: RecordNote;
  /** Null while another record of the note loads. */
  record: OpenRecord | null;
  session: OntologyEditSessionResponse | null;
  /** The open record, a `Leaf`. */
  children: ReactNode;
}) {
  const { workspace, requested, onSelect, onOpen } = note;
  const typeLabel = useTypeLabel();
  const palette = useTypePalette();
  // The page opens on its record, and Back shows the note's list.
  const [reading, setReading] = useState(true);
  // The list outlives the record that is open.
  const [open, setOpen] = useState(record);

  if (record && record !== open) setOpen(record);

  const { records, settled, failed, retry } = useNoteRecords(workspace, open, session);
  const typeName = open?.typeName ?? publicTypeName(requested?.typeName);
  const plural = typeLabel(typeName, true);

  const { bands, sections, selected } = useMemo(() => {
    const current = open?.source;
    const wanted = record ? current?.ref : (requested ?? current?.ref);
    const id = wanted ? recordId(wanted) : undefined;

    // The open record's own read is the newest word on it.
    const list = records.map((each) =>
      current && recordId(each.ref) === recordId(current.ref) ? { ...each, ...current } : each,
    );

    if (current && settled && !list.some((each) => recordId(each.ref) === recordId(current.ref)))
      list.push(current);

    const grouped = bandRecords(workspace, list, open?.known ?? NO_FIELDS, plural);
    const holders = new Set(grouped.map((band) => band.id));

    return {
      bands: grouped,
      sections: noteSections(workspace).filter(
        (section) =>
          !holders.has(section.id) &&
          !(workspace.nodes ?? []).some(
            (node) => holders.has(node.id) && node.parentId === section.id,
          ),
      ),
      selected: id,
    };
  }, [open, plural, record, records, requested, settled, workspace]);

  const entries = bands.flatMap((band) => band.entries);
  const at = entries.findIndex((entry) => entry.id === selected);
  const color = typeColor(palette, typeName);
  const noteTitle = displayTitle(workspace.content.title || workspace.node.title);

  return (
    <Ledger
      className="record-page"
      label={`Records in ${noteTitle}`}
      columns={[{}]}
      answer={<NoteHead note={workspace} onOpen={onOpen} />}
      back={
        <span className="record-page__back">
          <span>{noteTitle}</span>
          {at >= 0 && entries.length > 1 && (
            <span>
              {at + 1} of {entries.length}
            </span>
          )}
        </span>
      }
      partial={failed && "The note's other records could not be read."}
      onRetry={retry}
      selection={{
        ids: entries.map((entry) => entry.id),
        // The page always has its record, also before the list knows it.
        selected: selected ?? "",
        reading,
        select: (id) => {
          const entry = entries.find((each) => each.id === id);

          setReading(true);

          if (entry && id !== selected) onSelect(entry.ref, entry.title);
        },
        close: () => setReading(false),
      }}
      leaf={children}
    >
      {bands.map((band) => {
        const undone = band.entries.filter((entry) => entry.done === false).length;
        const checks = band.entries.some((entry) => entry.done !== undefined);

        return [
          <Band
            key={`band:${band.id}`}
            title={band.title}
            count={checks ? (undone ? `${undone} open` : "All done") : band.entries.length}
          />,
          ...band.entries.map((entry) => (
            <Row
              key={entry.id}
              id={entry.id}
              title={entry.title}
              wrap={entry.item}
              mark={
                <RowMark
                  entry={entry}
                  color={color}
                  typeLabel={typeLabel(typeName)}
                  statuses={open?.statuses}
                />
              }
            />
          )),
        ];
      })}
      {records.length === RECORD_LIMIT && (
        <p className="record-page__limit">
          The note has more records. These are the first {RECORD_LIMIT}.
        </p>
      )}
      {relatedNotes(workspace).map(({ name, links }) => [
        <Band key={`links:${name}`} title={typeLabel(name)} count={links.length} />,
        ...links.map((link, index) => (
          <Row
            key={`${name}:${link.value}:${index}`}
            id={`${name}:${link.value}`}
            away
            title={fieldLinkLabel(link)}
            mark={
              <Mark
                kind="type"
                fill="solid"
                color={typeColor(palette, publicTypeName(link.ref?.typeName))}
                label={typeLabel(link.ref?.typeName) || "Note"}
              />
            }
            onOpen={({ beside }) => link.ref && onOpen(publicWorkspaceRef(link.ref), beside)}
          />
        )),
      ])}
      {sections.length > 0 && (
        <Band
          title="In the note"
          count={`${sections.length} ${bands.length > 0 ? "other " : ""}${sections.length === 1 ? "section" : "sections"}`}
        />
      )}
      {sections.map((section) => (
        <Row
          key={section.id}
          id={section.id}
          away
          title={displayTitle(section.data.title)}
          mark={
            <span aria-hidden="true" className="record-page__hash">
              #
            </span>
          }
          onOpen={({ beside }) => onOpen(publicWorkspaceRef(section.ref), beside)}
        />
      ))}
    </Ledger>
  );
}
