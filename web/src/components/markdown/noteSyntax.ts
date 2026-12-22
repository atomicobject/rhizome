// A note's own notation, `#action-item assignee:: [[Ada]] due:: 2026-05-01 ^id`,
// said in words where the note is read. The file and the editors keep it.
import { readableDate } from "../ConfiguredTableCellReadOnly";
import { humanizeName } from "../../lib/labels";

type SyntaxNode = {
  type: string;
  value?: string;
  children?: SyntaxNode[];
  data?: { hName?: string; hProperties?: { className: string } };
};

/** A field's name, at the start of a line or after a space. `std::map` is not one. */
const FIELD = /(?:^|\s)([A-Za-z][\w-]*)::(?=\s|$)/;

const DATE = /^\s*(\d{4}-\d{2}-\d{2})\s*$/;

const BLOCK_ID = /\s\^[\w-]+\s*$/;

/** The tags a list item ends with, which say what kind of record it is. */
const END_TAGS = /(?:(?:^|\s+)#[A-Za-z][\w/-]*)+\s*$/;

const text = (value: string): SyntaxNode => ({ type: "text", value });

const span = (className: string, children: SyntaxNode[]): SyntaxNode => ({
  type: "noteField",
  data: { hName: "span", hProperties: { className } },
  children,
});

/** Edits the text a run of nodes ends with, and drops it when nothing is left. */
function trimEnd(nodes: SyntaxNode[], edit: (value: string) => string): SyntaxNode[] {
  const last = nodes.at(-1);

  if (last?.type !== "text") return nodes;
  const value = edit(last.value ?? "").trimEnd();

  return value ? [...nodes.slice(0, -1), text(value)] : nodes.slice(0, -1);
}

/** The words of a line, and the fields that follow them with their values. */
function split(nodes: SyntaxNode[]) {
  const words: SyntaxNode[] = [];
  const fields: { name: string; value: SyntaxNode[] }[] = [];

  for (const node of nodes) {
    let rest = node.type === "text" ? (node.value ?? "") : "";
    const into = () => fields.at(-1)?.value ?? words;

    if (!rest) into().push(node);

    while (rest) {
      const match = FIELD.exec(rest);
      const before = match ? rest.slice(0, match.index) : rest;

      if (before) into().push(text(before));

      if (match) fields.push({ name: match[1], value: [] });
      rest = match ? rest.slice(match.index + match[0].length) : "";
    }
  }

  return { words, fields };
}

function fieldNode(name: string, value: SyntaxNode[]): SyntaxNode {
  const date = value.length === 1 && DATE.exec(value[0].value ?? "")?.[1];

  return span("note-field", [
    span("note-field__name", [text(humanizeName(name))]),
    text(" "),
    ...(date ? [text(readableDate(date))] : value),
  ]);
}

function rewrite(paragraph: SyntaxNode, listItem: boolean): void {
  const nodes = trimEnd(paragraph.children ?? [], (value) => value.replace(BLOCK_ID, ""));
  const { words, fields } = split(nodes);

  // In running text only a line that opens with a field is one.
  if (fields.length === 0 || (!listItem && words.length > 0)) {
    paragraph.children = nodes;

    return;
  }

  const recorded = fields
    .map(({ name, value }) => ({ name, value: trimEnd(value, (each) => each) }))
    .filter(({ value }) => value.some((node) => node.type !== "text" || node.value?.trim()))
    // The spaces are for a copy and a screen reader; the page sets the fields apart.
    .flatMap(({ name, value }) => [text(" "), fieldNode(name, value)]);

  paragraph.children = [
    ...trimEnd(words, (value) => value.replace(END_TAGS, "")),
    ...(recorded.length > 0 ? [span("note-fields", recorded)] : []),
  ];
}

function walk(node: SyntaxNode, parent?: SyntaxNode): void {
  if (node.type === "paragraph") rewrite(node, parent?.type === "listItem");
  else node.children?.forEach((child) => walk(child, node));
}

export const noteSyntax = () => (tree: SyntaxNode) => walk(tree);
