import type { NodeWorkspace, NoteWorkspaceGroup, NoteWorkspaceLink } from "../../api/types";
import { publicWorkspaceRef } from "../../api/client";
import { displayTitle } from "../../lib/labels";
import { publicTypeName } from "../../lib/typeNames";
import type { TypeLabelFn } from "../typeLabels";
import type { InfoRow } from "./NoteInfoRows";

const NOTE_CONTENT_KINDS = new Set(["note", "section", "embedded"]);

export function isNoteContent(item: NoteWorkspaceLink): boolean {
  return NOTE_CONTENT_KINDS.has(item.kind);
}

// Only genuine code evidence belongs under Code. Section and embedded targets
// (headings, action items) are note content and stay with the note's links.
function isCodeGroup(group: NoteWorkspaceGroup): boolean {
  return group.key === "code" || group.items?.some((item) => !isNoteContent(item)) || false;
}

// Anchored items address a node inside a note; the shell opens `path#anchor`.
export function relationTarget(item: NoteWorkspaceLink): string {
  return item.anchor && !item.path.includes("#") ? `${item.path}#${item.anchor}` : item.path;
}

// Link kinds carry an index qualifier ("note_link:wikilink:basic"); readers
// only need the kind.
export function humanizeRelationName(name: string): string {
  const spaced = name
    .split(":", 1)[0]
    .trim()
    .replace(/[_-]+/g, " ")
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .toLowerCase();

  return spaced ? spaced[0].toUpperCase() + spaced.slice(1) : name;
}

// Servers before `direction` existed only marked backlinks.
function isIncoming(item: NoteWorkspaceLink): boolean {
  return item.direction ? item.direction !== "outgoing" : item.provenance === "backlink";
}

// The folder that holds a note, shown under an untyped link ("pkg/app/").
function folderOf(target: string): string {
  const path = target.split("#", 1)[0];
  const slash = path.lastIndexOf("/");

  return slash > 0 ? path.slice(0, slash + 1) : "";
}

export function infoRow(item: NoteWorkspaceLink, typeLabel: TypeLabelFn): InfoRow {
  const target = relationTarget(item);
  const type = publicTypeName(item.resolvedType || item.structuralNode?.typeName);

  return {
    target,
    label: displayTitle(item.title) || target,
    title: item.targetTitle || item.title || target,
    type,
    detail: type ? typeLabel(type) : folderOf(target),
    current: item.current,
    openable: isNoteContent(item),
  };
}

/** Section-valued fields that point into other notes; this note's own sections are on its page. */
function sectionLinks(workspace: NodeWorkspace, path: string): NoteWorkspaceLink[] {
  return (workspace.nodes || []).flatMap((node) =>
    node.kind === "field" && (!workspace.focusedNodeId || node.parentId === workspace.focusedNodeId)
      ? (node.field.sectionRefs || [])
          .filter((ref) => ref.notePath !== path)
          .map((ref) => ({
            path: publicWorkspaceRef(ref),
            title: ref.fragment || ref.nodeId || ref.notePath,
            kind: "section",
            relationName: node.field.name,
            structural: true,
          }))
      : [],
  );
}

/** Notes of the same kind together, the larger kinds first and untyped notes last. */
function byKind(rows: InfoRow[]): InfoRow[] {
  const sizes = new Map<string, number>();

  for (const { type } of rows) sizes.set(type, (sizes.get(type) ?? 0) + 1);

  return [...rows].sort(
    (a, b) =>
      Number(Boolean(b.type)) - Number(Boolean(a.type)) ||
      (sizes.get(b.type) ?? 0) - (sizes.get(a.type) ?? 0) ||
      a.type.localeCompare(b.type) ||
      a.detail.localeCompare(b.detail),
  );
}

export type NoteLinks = {
  /** A workspace's own members, such as an effort's plan and log. */
  materials: NoteWorkspaceGroup[];
  /** One row for each note that links here, with the field that does it. */
  from: InfoRow[];
  /** One row for each note this one links to, and that does not link back. */
  to: InfoRow[];
  code: InfoRow[];
};

/**
 * A note's links, each other note once. `facts` are the relation fields its page
 * already shows, as it does the file and records around a record. Null when the
 * page shows neither.
 */
export function noteLinks(
  workspace: NodeWorkspace,
  groups: NoteWorkspaceGroup[],
  typeLabel: TypeLabelFn,
  facts: ReadonlySet<string> | null,
): NoteLinks {
  const path = workspace.node?.notePath || workspace.content?.path || "";
  const listed = groups.filter((group) => !group.navigation);

  const items = [
    ...listed.filter((group) => !isCodeGroup(group)).flatMap((group) => group.items || []),
    ...sectionLinks(workspace, path),
  ]
    .filter((item) => !facts || item.provenance !== "containment")
    .sort((a, b) => Number(Boolean(b.structural)) - Number(Boolean(a.structural)));

  const from = new Map<string, InfoRow>();
  const to = new Map<string, InfoRow>();
  const relations = new Map<InfoRow, Set<string>>();

  for (const item of items) {
    const incoming = isIncoming(item);
    const target = relationTarget(item);
    const rows = incoming ? from : to;
    const row = rows.get(target) ?? infoRow(item, typeLabel);
    rows.set(target, row);

    if (item.structural && item.relationName) {
      const names = relations.get(row) ?? new Set();
      names.add(item.relationName);
      relations.set(row, names);
    }
  }

  for (const [target, row] of to) {
    const names = relations.get(row);

    if (from.has(target) || (names && [...names].every((name) => facts?.has(name))))
      to.delete(target);
  }

  for (const [row, names] of relations) {
    row.detail = [row.detail, ...Array.from(names, humanizeRelationName)]
      .filter(Boolean)
      .join(" · ");
  }

  return {
    materials: groups.filter((group) => group.navigation),
    from: byKind([...from.values()]),
    to: byKind([...to.values()]),
    code: listed
      .filter(isCodeGroup)
      .flatMap((group) => group.items || [])
      .map((item) => infoRow(item, typeLabel)),
  };
}
