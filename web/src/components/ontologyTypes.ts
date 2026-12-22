import type { OntologyAtlasResponse, TypeDoc, TypeFieldDoc } from "../api/types";
import type { RailGroup, RailNode } from "./noteRailGroups";

/** A type or an interface of the schema, or a section of one, as the list and the leaf need it. */
export type OntologyEntry = {
  name: string;
  doc: TypeDoc;
  kind: "note" | "embedded" | "interface" | "section";
  /** Its records; for an interface, those of the types that implement it. */
  count: number;
  /** Its records that fail validation. */
  problems: number;
};

type SchemaReference = {
  from: string;
  field: TypeFieldDoc;
};

/** A field that points at other records rather than holding a value. */
export function isRelation(field: TypeFieldDoc): boolean {
  return (
    field.kind === "link" ||
    field.kind === "reverse" ||
    field.kind === "neighbor" ||
    field.kind === "section"
  );
}

/** Every type and interface the atlas knows. Sections are parts of a type, not types. */
export function ontologyEntries(atlas: OntologyAtlasResponse | null): OntologyEntry[] {
  const types = (atlas?.types ?? []).flatMap((entry): OntologyEntry[] =>
    entry.type?.name
      ? [
          {
            name: entry.type.name,
            doc: entry.type,
            kind: entry.type.locator === "EMBEDDED" ? "embedded" : "note",
            count: entry.count ?? 0,
            problems: entry.issueCount ?? 0,
          },
        ]
      : [],
  );

  const interfaces = (atlas?.interfaces ?? []).flatMap((doc): OntologyEntry[] => {
    const { name } = doc;

    if (!name) return [];
    const members = types.filter((type) => type.doc.implements?.includes(name));

    return [
      {
        name,
        doc,
        kind: "interface",
        count: members.reduce((sum, type) => sum + type.count, 0),
        problems: members.reduce((sum, type) => sum + type.problems, 0),
      },
    ];
  });

  return [...types, ...interfaces];
}

/** The types that declare `implements` this interface. */
export function implementors(entries: readonly OntologyEntry[], name: string): OntologyEntry[] {
  return entries.filter((entry) => entry.doc.implements?.includes(name));
}

/** The fields of other types, interfaces, and sections that point at this type. */
export function referencesTo(atlas: OntologyAtlasResponse | null, name: string): SchemaReference[] {
  const docs = [
    ...(atlas?.types ?? []).flatMap((entry) => (entry.type ? [entry.type] : [])),
    ...(atlas?.interfaces ?? []),
    ...(atlas?.sections ?? []),
  ];

  return docs
    .flatMap((doc) => {
      const from = doc.name;

      if (!from || from === name) return [];

      return (doc.fields ?? []).flatMap((field) =>
        isRelation(field) && field.typeName === name ? [{ from, field }] : [],
      );
    })
    .sort(
      (left, right) =>
        left.from.localeCompare(right.from) ||
        (left.field.name ?? "").localeCompare(right.field.name ?? ""),
    );
}

const nodeName = (node: RailNode) => (node.kind === "type" ? node.type.name : node.interface.name);

function namesIn(nodes: readonly RailNode[]): string[] {
  return nodes.flatMap((node) => [nodeName(node), ...namesIn(node.children)]);
}

/** The entries in the sidebar's groups and order. What no group claims comes last, as "Other". */
export function groupEntries(
  entries: readonly OntologyEntry[],
  groups: readonly RailGroup[],
): { title: string; entries: OntologyEntry[] }[] {
  const byName = new Map(entries.map((entry) => [entry.name, entry]));
  const bands = new Map<string, OntologyEntry[]>();

  const add = (title: string, entry: OntologyEntry) =>
    bands.set(title, [...(bands.get(title) ?? []), entry]);

  for (const group of groups) {
    for (const name of namesIn(group.children)) {
      const entry = byName.get(name);

      if (!entry) continue;
      byName.delete(name);
      add(group.label || group.name, entry);
    }
  }

  for (const entry of byName.values()) add("Other", entry);

  return [...bands].map(([title, list]) => ({ title, entries: list }));
}
