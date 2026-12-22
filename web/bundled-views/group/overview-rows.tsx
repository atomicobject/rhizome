// The Overview's table: its headings, and one row for each type, each outside
// type, and each folder of notes without a type.
import { Flag, RelativeTime, Row, openCollection, openSearch } from "@rhizome/kit";
import { Folder } from "lucide-react";

import type { TypeSummary } from "./aggregate.ts";
import { plural } from "./briefing-parts.tsx";
import { stageText, type FolderLine } from "./members.ts";
import { TypeDot, fmt } from "./overview-parts.tsx";
import type { OutsideType, ScopeBand, ScopeModel, TypeNode } from "./scope.ts";

/** What an open row is. Its id is also what the URL keeps. */
export type Entry = { id: string } & (
  | { kind: "type"; node: TypeNode; band: string | null }
  | { kind: "outside"; outside: OutsideType }
  | { kind: "folder"; line: FolderLine }
  | { kind: "embedded"; type: TypeSummary }
);

type Heading = {
  key: string;
  title: string;
  count?: number;
  band?: ScopeBand;
  open: boolean;
  entries: readonly Entry[];
};

const typeEntry = (node: TypeNode, band: string | null, seen: Set<string>): Entry => {
  // A type two bands hold keeps its own id in the first.
  const id = seen.has(node.id) ? `${band}/${node.id}` : node.id;
  seen.add(id);

  return { id, kind: "type", node, band };
};

/** The table's headings and rows, in order. A heading without rows is left out. */
export function headingsOf(
  model: ScopeModel,
  isOpen: (band: ScopeBand) => boolean,
  outside: readonly OutsideType[],
  folders: readonly FolderLine[],
  embedded: readonly TypeSummary[],
): Heading[] {
  const seen = new Set<string>();
  const workspace = model.scope.kind === "workspace";

  const headings: Heading[] = [
    ...model.bands.map((band) => ({
      key: band.id,
      title: band.label,
      count: band.count,
      band,
      open: isOpen(band),
      entries: band.members.map((node) => typeEntry(node, band.id, seen)),
    })),
    {
      key: "loose",
      // Types alone on the page need no heading over them.
      title: workspace ? "No group" : model.bands.length ? "Other types" : "",
      count: model.loose.reduce((sum, node) => sum + node.count, 0),
      open: true,
      entries: model.loose.map((node) => typeEntry(node, null, seen)),
    },
    {
      key: "outside",
      title: "Outside the group",
      open: true,
      entries: outside.map((entry) => ({
        id: `outside:${entry.type}`,
        kind: "outside",
        outside: entry,
      })),
    },
    {
      key: "folders",
      title: "No type, by folder",
      count: folders.reduce((sum, line) => sum + line.untyped, 0),
      open: true,
      entries: folders.map((line) => ({
        id: `folder:${line.folder || "/"}`,
        kind: "folder",
        line,
      })),
    },
    {
      key: "embedded",
      title: "Written inside other notes",
      open: true,
      entries: embedded.map((type) => ({ id: type.name, kind: "embedded", type })),
    },
    {
      key: "empty",
      title: "No notes yet",
      open: true,
      entries: model.empty.map(({ node }) => typeEntry(node, null, seen)),
    },
  ];

  return headings.filter((heading) => heading.entries.length > 0);
}

/** The status cell: what is wrong first, then how far the notes are. */
function Stage({ node }: { node: TypeNode }) {
  const { text, more } = stageText(node.stats);

  return (
    <>
      {node.issueCount > 0 && (
        <Flag tone="risk" label={`${node.label} have problems`}>
          {fmt(node.issueCount)} {plural(node.issueCount, "problem", "problems")}
        </Flag>
      )}
      {node.issueCount > 0 && text && ", "}
      {text}
      {more > 0 && ` +${more}`}
    </>
  );
}

/** One row of the table. */
export function entryRow(entry: Entry, model: ScopeModel, labelOf: (type: string) => string) {
  switch (entry.kind) {
    case "type": {
      const { node } = entry;

      const group =
        node.count === 0 && model.scope.kind === "workspace" && model.groupOf.get(node.id);

      return (
        <Row
          key={entry.id}
          id={entry.id}
          mark={<TypeDot node={node} />}
          title={node.label}
          onOpen={() => openCollection(node.id)}
          className={node.count === 0 ? "ov-empty-type" : undefined}
        >
          {fmt(node.count)}
          {node.count === 0 ? group && `in ${group}` : <Stage node={node} />}
          {node.lastChanged !== null && <RelativeTime value={node.lastChanged} />}
        </Row>
      );
    }

    case "outside":
      return (
        <Row
          key={entry.id}
          id={entry.id}
          mark={<TypeDot type={entry.outside.type} />}
          title={labelOf(entry.outside.type)}
          onOpen={() => openCollection(entry.outside.type)}
        >
          {null}
          {`${fmt(entry.outside.links)} ${plural(entry.outside.links, "link", "links")}`}
          {null}
        </Row>
      );
    case "folder": {
      const { line } = entry;
      const typed = line.total - line.untyped;

      return (
        <Row
          key={entry.id}
          id={entry.id}
          mark={<Folder strokeWidth={1.5} aria-hidden="true" />}
          title={line.folder || "Top folder"}
          onOpen={() => openSearch({ folder: line.folder || "/" })}
        >
          {fmt(line.untyped)}
          {typed > 0 && `${fmt(typed)} more ${plural(typed, "has", "have")} a type`}
          {null}
        </Row>
      );
    }

    case "embedded":
      return (
        <Row
          key={entry.id}
          id={entry.id}
          mark={<TypeDot type={entry.type.name} />}
          title={labelOf(entry.type.name)}
          onOpen={() => openCollection(entry.type.name)}
        >
          {fmt(entry.type.count)}
          {null}
          {null}
        </Row>
      );
  }
}
