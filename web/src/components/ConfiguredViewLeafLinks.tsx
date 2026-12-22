import { Code, FileText } from "lucide-react";
import { type ReactNode, useEffect, useMemo, useState } from "react";

import { getNodeWorkspace, publicWorkspaceRef } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import type {
  NodeWorkspace,
  NoteWorkspaceLink,
  OntologyEditSessionResponse,
  TypeProfile,
  ViewCatalogEntry,
  ViewFieldCapability,
  ViewTableRow,
} from "../api/types";
import { displayTitle, enumLabel } from "../lib/labels";
import { useStagedQuery } from "../staging/stagedQuery";
import { humanizeRelationName, isNoteContent, relationTarget } from "./body/noteInfoBuckets";
import { cellValues, fieldValue, rawFieldValue } from "./ConfiguredTableCellHelpers";
import {
  relationDisplayValue,
  relationTargetRow,
  relationValuesForField,
} from "./ConfiguredTableCellReadOnly";
import { capabilityLabel, fieldCapability } from "./ConfiguredViewModel";
import { LeafItem, Section, sectionStatus, type SectionStatus } from "./ledger";
import { NoteLinkPreview } from "./notePreview/NoteLinkPreview";
import { TypeDot, type TypeColor } from "./CollectionMark";
import { StatusIcon, statusWordTone } from "./StatusMark";
import { type TypeLabelFn, useTypeLabel } from "./typeLabels";
import {
  useOntologySummaryQuery,
  useOntologyTypeMetadataQuery,
  useViewExecutionQuery,
} from "./useNotesQueries";
import type { OpenMode } from "./useNoteTabs";
import { selectWorkspaceRelationGroups } from "./workspaceGraph";

type Props = {
  row: ViewTableRow;
  profile?: TypeProfile;
  capabilities: ViewFieldCapability[];
  source: ViewCatalogEntry["source"];
  editSession?: OntologyEditSessionResponse | null;
  onOpenRow: (row: ViewTableRow, mode?: OpenMode) => void;
  typeColor: TypeColor;
};

type LinkedRecord = {
  target: string;
  title: string;
  open?: ViewTableRow;
  mark?: ReactNode;
  note?: string;
};

type LinkGroup = { key: string; label: string; records: LinkedRecord[]; total?: number };

/** Records listed in a section before it offers the rest. */
const SHOWN = 5;

/** Records read for each field that links to an embedded record. */
const REVERSE_LIMIT = 8;

/** Moving through a list with J held down reads only the record it stops on. */
const SETTLE_MS = 150;

/**
 * The records the open one is linked with. A note gets them all from one read
 * of its own context. That read knows nothing about a record inside a note,
 * so for those each field that links to them is read as a short view.
 */
export function ConfiguredViewLeafLinks(props: Props) {
  const [settled, setSettled] = useState(false);

  // The leaf mounts again for every record, so this runs once for each.
  useEffect(() => {
    const timer = window.setTimeout(() => setSettled(true), SETTLE_MS);

    return () => window.clearTimeout(timer);
  }, []);

  if (props.row.ref.kind !== "EMBEDDED") return <NoteLinks {...props} settled={settled} />;

  return (props.profile?.reverseFields ?? []).map((field) => (
    <ReverseRecords key={field} {...props} field={field} settled={settled} />
  ));
}

function NoteLinks({
  row,
  editSession,
  onOpenRow,
  typeColor,
  settled,
}: Props & { settled: boolean }) {
  const typeLabel = useTypeLabel();
  const path = row.path || row.ref.notePath;

  const query = useStagedQuery({
    subject: [...queryKeys.all, "nodes", "workspace", path],
    session: editSession ?? null,
    enabled: settled && path !== "",
    queryFn: ({ signal, editSession: session }) =>
      getNodeWorkspace(path, { signal, editSession: session }),
  });

  const workspace = query.displayData;

  const groups = useMemo(
    () => (workspace ? noteLinkGroups(workspace, row, typeLabel, typeColor) : []),
    [row, typeColor, typeLabel, workspace],
  );

  if (query.isError)
    return (
      <Section
        title="Linked notes"
        what="the linked notes"
        status={{
          status: "error",
          error: query.error ?? new Error("Request failed"),
          retry: () => void query.refetch(),
        }}
      />
    );

  if (!workspace)
    return <Section title="Linked notes" what="linked notes" status={{ status: "loading" }} />;

  const issues = workspace.content?.assessment?.issues ?? [];

  return (
    <>
      {groups.map((group) => (
        <LinkSection key={group.key} group={group} from={path} onOpenRow={onOpenRow} />
      ))}
      {issues.length > 0 && (
        <Section title="Problems" count={issues.length}>
          <ul>
            {issues.slice(0, SHOWN).map((issue) => (
              <LeafItem key={`${issue.code ?? ""}:${issue.message ?? ""}`}>
                {issue.message || issue.code || "Unknown problem"}
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
      {groups.length === 0 && issues.length === 0 && (
        <p className="collection-leaf__note">No other note links to this one yet.</p>
      )}
    </>
  );
}

/**
 * A note's links, most telling first: the records whose fields point here,
 * named by their type; then its own links the facts leave out; then the notes
 * that only mention it; then code.
 */
export function noteLinkGroups(
  workspace: NodeWorkspace,
  row: ViewTableRow,
  typeLabel: TypeLabelFn,
  typeColor: TypeColor,
): LinkGroup[] {
  const groups = selectWorkspaceRelationGroups(workspace, workspace.focusedNodeId);
  const isCode = (item: NoteWorkspaceLink) => !isNoteContent(item);

  // The facts already name these.
  const listed = new Set(
    Object.values(row.relationValues ?? {})
      .flat()
      .flatMap((value) => (value.ref ? [publicWorkspaceRef(value.ref)] : [])),
  );

  // Some links reach the list only as the text that wrote them.
  const written = new Set(
    Object.keys(row.fields ?? {})
      .flatMap((field) => cellValues(rawFieldValue(row, field)))
      .flatMap((value) => (value.startsWith("[[") ? [relationDisplayValue(value)] : [])),
  );

  const sections = new Map<string, LinkGroup & { rank: number }>();

  const add = (rank: number, key: string, label: string, item: NoteWorkspaceLink) => {
    const target = relationTarget(item);
    const id = `${rank}:${key}`;
    const section = sections.get(id) ?? { key: id, label, records: [], rank };

    sections.set(id, section);

    if (section.records.some((record) => record.target === target)) return;
    const type = item.resolvedType || item.structuralNode?.typeName;

    section.records.push({
      target,
      title: displayTitle(item.title) || target,
      open: isCode(item) ? undefined : relationTargetRow(target, item.title),
      mark: isCode(item) ? (
        <Code aria-hidden />
      ) : type ? (
        <TypeDot typeName={type} typeColor={typeColor} />
      ) : undefined,
    });
  };

  const items = groups.flatMap((group) => (group.navigation ? [] : (group.items ?? [])));

  const incoming = (item: NoteWorkspaceLink) =>
    item.direction ? item.direction === "incoming" : item.provenance === "backlink";

  for (const item of items) {
    const type = item.resolvedType || item.structuralNode?.typeName || "";

    if (isCode(item)) add(5, "code", "Code", item);
    else if (!item.structural) continue;
    else if (incoming(item))
      add(1, type || "notes", type ? typeLabel(type, true) : "Linked from", item);
    else if (!listed.has(relationTarget(item))) {
      const name = item.relationName || "relation";
      add(2, name, humanizeRelationName(name), item);
    }
  }

  for (const group of groups)
    if (group.navigation)
      for (const item of group.items ?? []) add(3, group.key, group.label, item);

  const placed = new Set([
    ...listed,
    ...[...sections.values()].flatMap((section) => section.records.map((record) => record.target)),
  ]);

  for (const item of items)
    if (
      !item.structural &&
      !isCode(item) &&
      !placed.has(relationTarget(item)) &&
      !written.has(displayTitle(item.title))
    )
      add(4, "linked", "Linked notes", item);

  return [...sections.values()]
    .map((section) => ({ ...section, records: withFolders(section.records) }))
    .sort((a, b) => a.rank - b.rank || b.records.length - a.records.length);
}

/** Two notes with one title are told apart by the folder each is in. */
function withFolders(records: LinkedRecord[]) {
  return records.map((record) => {
    const twin = records.some((other) => other !== record && other.title === record.title);

    return twin ? { ...record, note: record.target.split("/").at(-2) } : record;
  });
}

/** A section of links: the first few, then the rest on request. */
function LinkSection({
  group,
  from,
  status,
  onOpenRow,
}: {
  group: LinkGroup;
  from: string;
  status?: SectionStatus;
  onOpenRow: Props["onOpenRow"];
}) {
  const [open, setOpen] = useState(false);
  const { records } = group;
  const total = group.total ?? records.length;
  // One hidden record would take as much room as the control that shows it.
  const shown = open || records.length <= SHOWN + 1 ? records : records.slice(0, SHOWN);

  return (
    <Section
      title={group.label}
      count={status?.status === "loading" ? undefined : total}
      status={status}
      what={group.label.toLowerCase()}
    >
      <ul>
        {shown.map((record) => (
          <LeafItem
            key={record.target}
            mark={record.mark ?? <FileText aria-hidden />}
            note={record.note}
          >
            {record.open ? (
              <NoteLinkPreview
                target={record.target}
                from={from}
                open={(target, mode) =>
                  onOpenRow(
                    target === record.target && record.open
                      ? record.open
                      : relationTargetRow(target),
                    mode === "beside" ? "beside" : "activate",
                  )
                }
              >
                {record.title}
              </NoteLinkPreview>
            ) : (
              record.title
            )}
          </LeafItem>
        ))}
      </ul>
      {shown.length < records.length && (
        <button type="button" className="rz-text-button" onClick={() => setOpen(true)}>
          Show {records.length - shown.length} more
        </button>
      )}
      {shown.length === records.length && total > records.length && (
        <p className="rz-quiet">
          {total - records.length} {records.length > 0 ? "more " : ""}not listed here
        </p>
      )}
    </Section>
  );
}

/**
 * Records that link to this one, with their status. A reverse field reads
 * them through the target type's generated view, filtered by its forward
 * link. An inbound neighbour field has no forward link to filter by, so it
 * reads them from this row's own card or board execution, which lists each
 * row's linking records.
 */
function ReverseRecords({
  field,
  row,
  source,
  profile,
  capabilities,
  editSession,
  onOpenRow,
  settled,
}: Props & { field: string; settled: boolean }) {
  const typeLabel = useTypeLabel();
  const session = editSession ?? null;
  const capability = fieldCapability(capabilities, field);
  const counted = fieldValue(row, capability?.key ?? field);
  const known = relationValuesForField(row, capability?.key ?? field, capability);
  // The list already counted them: none to read.
  const none = counted === "0" && known.length === 0;
  const sourceName = source.type || source.interface;
  const typeQuery = useOntologyTypeMetadataQuery(sourceName, session);
  const summary = useOntologySummaryQuery().data;
  const doc = typeQuery.data?.type?.fields?.find((item) => item.name === field);
  const target = doc?.typeName;
  const forward = doc?.reverseField;
  const targetIsInterface = summary?.interfaces?.some((item) => item.name === target) ?? false;
  const ref = publicWorkspaceRef(row.ref);

  const viewID =
    target && forward
      ? `generated.${targetIsInterface ? "interface" : "type"}.${target}.table`
      : null;

  const ownVariant = profile?.summaryField ? "card" : profile?.lifecycleField ? "kanban" : "";

  const ownViewID =
    doc && !forward && sourceName && ownVariant
      ? `generated.${source.type ? "type" : "interface"}.${sourceName}.table`
      : null;

  const state = useMemo(
    () => ({
      filters: [{ field: forward ?? "", op: "eq", value: ref }],
      page: { offset: 0, first: REVERSE_LIMIT },
    }),
    [forward, ref],
  );

  // The server filters by note, so this reads the records of one note.
  const ownState = useMemo(
    () => ({
      variant: ownVariant,
      filters: [{ field: "path", op: "eq", value: row.ref.notePath }],
    }),
    [ownVariant, row.ref.notePath],
  );

  const wanted = settled && !none;
  const reverseQuery = useViewExecutionQuery(viewID, state, session, wanted && Boolean(viewID));

  const ownQuery = useViewExecutionQuery(
    ownViewID,
    ownState,
    session,
    wanted && Boolean(ownViewID),
  );

  const query = viewID ? reverseQuery : ownQuery;
  const result = reverseQuery.displayData;
  const lifecycle = fieldCapability(result?.capabilities ?? [], result?.profile?.lifecycleField);
  const ownRow = ownQuery.displayData?.rows.find((item) => publicWorkspaceRef(item.ref) === ref);

  const listed = viewID ? [] : (ownRow?.relationValues?.[field] ?? known);

  const records: LinkedRecord[] = viewID
    ? (result?.rows ?? []).map((item) => {
        const value = lifecycle ? cellValues(rawFieldValue(item, lifecycle.key))[0] : "";
        const option = lifecycle?.enumValues?.find((candidate) => candidate.value === value);

        return {
          target: publicWorkspaceRef(item.ref),
          title: displayTitle(item.title) || item.path || item.ref.notePath,
          open: item,
          ...statusOf(value, option?.label, option?.tone),
        };
      })
    : listed.map((relation) => {
        const linked = relation.ref ? publicWorkspaceRef(relation.ref) : relation.value;

        return {
          target: linked,
          title: displayTitle(relation.title) || relationDisplayValue(relation.value),
          open: relationTargetRow(linked, relation.title, relation.ref),
          ...statusOf(relation.status?.value, relation.status?.label, relation.status?.tone),
        };
      });

  const label = target ? typeLabel(target, true) : capability ? capabilityLabel(capability) : field;
  // The list leaves out a count it does not show; the record's own read has it.
  const ownCount = ownRow ? Number(fieldValue(ownRow, field)) : 0;

  const total =
    result?.pageInfo.total ?? Math.max(Number(counted) || 0, ownCount || 0, records.length);

  if (none || (total === 0 && !query.isLoading && !query.isError && !typeQuery.isLoading))
    return (
      <p className="collection-leaf__note">
        {settled || none ? `No ${label.toLowerCase()} link to this one yet.` : null}
      </p>
    );

  return (
    <LinkSection
      group={{ key: field, label, records, total }}
      from={ref}
      onOpenRow={onOpenRow}
      status={
        records.length > 0
          ? undefined
          : sectionStatus(
              {
                isPending: typeQuery.isLoading,
                error: typeQuery.error,
                refetch: () => void typeQuery.refetch(),
              },
              {
                // Without a view that lists them, the count is all there is.
                isPending: (viewID ?? ownViewID) !== null && query.isPending,
                error: query.error,
                refetch: () => void query.refetch(),
              },
            )
      }
    />
  );
}

function statusOf(value: string | undefined, label?: string, tone?: string) {
  if (!value) return {};
  const word = enumLabel(value, label);

  return { mark: <StatusIcon tone={statusWordTone(word, tone)} />, note: word };
}
