// The list beside an open record: the records of its kind in the same note,
// under the sections that hold them, then where else the note goes.
import type { NodeRef, NodeWorkspace, WorkspaceContentNode } from "../api/types";
import { isContentNode } from "../api/types";
import { displayTitle } from "../lib/labels";
import { itemText, splitHeadline, withoutIdPrefix } from "./noteText";

/** One record as the note holds it. */
export type RecordSource = {
  ref: NodeRef;
  title: string;
  /** Its Markdown, which finds its section and, for a list item, its sentence. */
  content: string;
  /** A record with a heading has a name; one written as a list item is a sentence. */
  item: boolean;
  /** Its own id, such as SPEC-0126-US5. */
  identifier?: string;
  status?: string;
  /** Whether its checkbox is ticked; undefined without one. */
  done?: boolean;
};

export type RecordEntry = {
  id: string;
  ref: NodeRef;
  title: string;
  item: boolean;
  status?: string;
  done?: boolean;
};

export type RecordBand = { id: string; title: string; entries: RecordEntry[] };

export const recordId = (ref: NodeRef) => ref.nodeId || `${ref.notePath}#${ref.fragment ?? ""}`;

export function contentNodes(workspace: NodeWorkspace): WorkspaceContentNode[] {
  return (workspace.nodes ?? []).filter(isContentNode);
}

/** The note's top sections, in order. */
export function noteSections(note: NodeWorkspace): WorkspaceContentNode[] {
  const nodes = contentNodes(note).filter((node) => node.kind === "section");
  const levels = nodes.map((node) => Number(node.data.level?.slice(1)) || 9);
  const top = Math.min(...levels);

  return nodes.filter((_, index) => levels[index] === top);
}

/** The records of a type that the note's own read already carries, such as a spec's stories. */
export function heldRecords(note: NodeWorkspace, typeName: string): RecordSource[] {
  return contentNodes(note).flatMap(({ kind, ref, data }) =>
    // Without its Markdown it is only a reference to a record.
    kind === "embedded" &&
    data.markdown &&
    (data.binding?.typeName || data.resolvedType) === typeName
      ? [
          {
            ref,
            title: data.title ?? "",
            content: data.markdown ?? "",
            item: !data.level,
            identifier: data.binding?.properties?.[data.binding.identifierField || "id"],
            status: data.binding?.properties?.status,
          },
        ]
      : [],
  );
}

/** What a row calls a record: its first sentence, or its name without its id's end. */
export function entryTitle(source: RecordSource, known: ReadonlySet<string>): string {
  if (!source.item) return displayTitle(withoutIdPrefix(source.title, source.identifier));

  return (
    displayTitle(splitHeadline(itemText(source.content, known).headline).title) ||
    displayTitle(source.title)
  );
}

/** The deepest of the note's sections and records that has `content` in it. */
export function holderOf(
  places: readonly WorkspaceContentNode[],
  content: string,
): WorkspaceContentNode | undefined {
  const text = content.trim();

  if (!text) return undefined;

  // The shortest that has it is the deepest.
  return places
    .filter(({ kind, data }) => kind !== "note" && data.markdown?.includes(text))
    .sort((a, b) => (a.data.markdown?.length ?? 0) - (b.data.markdown?.length ?? 0))
    .find(({ data }) => data.markdown?.trim() !== text);
}

/**
 * Bands the records by the section that holds each, in the note's order. A
 * record in no section the note names goes under `fallback`. Sections with one
 * name, such as the "Acceptance criteria" of every story, take their parent's.
 */
export function bandRecords(
  note: NodeWorkspace,
  records: readonly RecordSource[],
  known: ReadonlySet<string>,
  fallback: string,
): RecordBand[] {
  const nodes = contentNodes(note);
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const own = new Set(records.map((record) => recordId(record.ref)));

  const places = nodes.filter((node) => !own.has(recordId(node.ref)));

  const bands = new Map<string, RecordBand & { holder?: WorkspaceContentNode }>();

  for (const record of records) {
    const holder = holderOf(places, record.content);
    const id = holder?.id ?? "";

    const band = bands.get(id) ?? {
      id,
      holder,
      title: displayTitle(holder?.data.title) || fallback,
      entries: [],
    };

    band.entries.push({
      id: recordId(record.ref),
      ref: record.ref,
      title: entryTitle(record, known),
      item: record.item,
      status: record.status,
      done: record.done,
    });
    bands.set(id, band);
  }

  const list = [...bands.values()];
  const shared = (title: string) => list.filter((band) => band.title === title).length > 1;

  const titles = list.map(({ title, holder }) => {
    const parent = shared(title) && holder?.parentId ? byId.get(holder.parentId) : undefined;

    return parent && parent.kind !== "note" ? displayTitle(parent.data.title) || title : title;
  });

  return list.map(({ id, entries }, index) => ({ id, entries, title: titles[index] }));
}

/**
 * The paragraph that introduces the list an item is in, or "" when a heading
 * or another block stands between them.
 */
export function introOf(section: string, item: string): string {
  const at = section.indexOf(item.trim());

  if (at < 0) return "";
  const before = section.slice(0, at).split(/\r?\n/);
  const isList = (line: string) => /^\s*(?:[-*+]|\d+[.)])\s/.test(line) || /^\s+\S/.test(line);

  while (before.length && (!before.at(-1)?.trim() || isList(before.at(-1) ?? ""))) before.pop();

  const lines =
    before
      .join("\n")
      .split(/\n\s*\n/)
      .at(-1)
      ?.split("\n") ?? [];

  return lines.some((line) => /^\s*(?:#|\||>|```|~~~|:::|[\w-]+::)/.test(line))
    ? ""
    : lines.join(" ").trim().replace(/:$/, "");
}

/** The checkbox and status fields a type's rows read; a type without them has neither. */
export type RecordFields = { checkbox?: string; status?: string };

/** Records of one type in one note. A GraphQL root is its type's name with a lower first letter. */
export function recordListQuery(typeName: string, { checkbox, status }: RecordFields): string {
  const root = typeName.charAt(0).toLowerCase() + typeName.slice(1);

  return `query NoteRecords($path: String!, $first: Int!) {
  records: ${root}(first: $first, filters: [{ field: "notePath", op: eq, value: $path }]) {
    title
    content
    ref { ref kind notePath path fragment nodeId structural typeName }
    ${checkbox ? `done: ${checkbox}` : ""}
    ${status ? `status: ${status}` : ""}
  }
}`;
}
