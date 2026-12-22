import { describe, expect, it } from "vitest";

import type { WorkspaceContentNode } from "../api/types";
import {
  bandRecords,
  entryTitle,
  heldRecords,
  holderOf,
  introOf,
  noteSections,
  type RecordSource,
  recordListQuery,
} from "./recordPage";
import { workspaceWithEmbeddedRelation } from "./body/noteInfoFixtures.test-support";

const PATH = "docs/spec.md";

const NONE: ReadonlySet<string> = new Set();

const first = "- [ ] The list opens with its first record. #check owner:: [[Ana]]";

const second = "- [x] Empty lists say so.";

const loose = "- [ ] Outside any story.";

const storyOne = `### US1 - Read a list\n\n#### Acceptance criteria\n\nThe list MUST hold these:\n\n${first}\n`;

const storyTwo = `### US2 - Read an empty list\n\n#### Acceptance criteria\n\n${second}\n`;

const stories = `## User stories\n\n${storyOne}\n${storyTwo}`;

function node(
  id: string,
  kind: WorkspaceContentNode["kind"],
  title: string,
  markdown: string,
  more: Partial<WorkspaceContentNode["data"]> & { parentId?: string } = {},
): WorkspaceContentNode {
  const { status, capabilities } = workspaceWithEmbeddedRelation();
  const { parentId, ...data } = more;

  return {
    id,
    kind,
    parentId,
    ref: { kind: kind.toUpperCase(), notePath: PATH, nodeId: id },
    notePath: PATH,
    status,
    capabilities,
    data: { title, markdown, ...data },
  };
}

const criteria = (story: string, markdown: string) =>
  node(`${story}-criteria`, "section", "Acceptance criteria", markdown, {
    level: "H4",
    parentId: story,
  });

const note = {
  ...workspaceWithEmbeddedRelation(),
  nodes: [
    node("note", "note", "Spec", `# Spec\n\n${stories}\n${loose}\n`),
    node("stories", "section", "User stories", stories, { level: "H2" }),
    node("us1", "embedded", "US1 - Read a list", storyOne, {
      level: "H3",
      resolvedType: "UserStory",
      binding: { typeName: "UserStory", identifierField: "id", properties: { id: "SPEC-1-US1" } },
    }),
    node("us2", "embedded", "US2 - Read an empty list", storyTwo, {
      level: "H3",
      resolvedType: "UserStory",
    }),
    // A link to a story elsewhere is no record of this note.
    node("elsewhere", "embedded", "US9 - Another spec's", "", { resolvedType: "UserStory" }),
    criteria("us1", `#### Acceptance criteria\n\n${first}\n`),
    criteria("us2", `#### Acceptance criteria\n\n${second}\n`),
  ],
};

const item = (id: string, content: string, title = "Cut short"): RecordSource => ({
  ref: { kind: "EMBEDDED", notePath: PATH, nodeId: id },
  title,
  content,
  item: true,
});

describe("the records beside an open one", () => {
  it("takes the records a note's own read carries, and no references", () => {
    const held = heldRecords(note, "UserStory");

    expect(held.map(({ ref }) => ref.nodeId)).toEqual(["us1", "us2"]);
    // The id stands beside the name, so the name drops its own end of it.
    expect(entryTitle(held[0], NONE)).toBe("Read a list");
    expect(heldRecords(note, "Decision")).toEqual([]);
  });

  it("names an item by its whole sentence, without its metadata", () => {
    expect(entryTitle(item("a", first), new Set(["owner"]))).toBe(
      "The list opens with its first record.",
    );
    expect(entryTitle(item("b", "", "Served title"), NONE)).toBe("Served title");
  });

  it("bands items by the story that holds them, and the rest under a fallback", () => {
    const bands = bandRecords(
      note,
      [item("a", first), item("b", second), item("c", loose)],
      NONE,
      "Elsewhere in the note",
    );

    expect(bands.map(({ title, entries }) => [title, entries.map(({ id }) => id)])).toEqual([
      ["US1 - Read a list", ["a"]],
      ["US2 - Read an empty list", ["b"]],
      ["Elsewhere in the note", ["c"]],
    ]);
  });

  it("finds the deepest place that holds a record, and never the record itself", () => {
    const places = note.nodes.filter((each) => each.kind !== "note");

    expect(holderOf(places, first)?.id).toBe("us1-criteria");
    expect(holderOf(places, storyOne)?.id).toBe("stories");
    expect(holderOf(places, "")).toBeUndefined();
  });

  it("lists the note's top sections", () => {
    expect(noteSections(note).map(({ id }) => id)).toEqual(["stories"]);
  });
});

it("quotes the paragraph over an item's list, but not a heading or a field", () => {
  expect(introOf(storyOne, first)).toBe("The list MUST hold these");
  expect(introOf(storyTwo, second)).toBe("");
  expect(introOf(`owner:: Ana\n\n${second}`, second)).toBe("");
  expect(introOf(storyOne, "- [ ] Not here.")).toBe("");
});

it("reads one type's records in one note, with only the fields the type has", () => {
  expect(recordListQuery("ActionItem", { checkbox: "done" })).toContain(
    'records: actionItem(first: $first, filters: [{ field: "notePath", op: eq, value: $path }])',
  );
  expect(recordListQuery("ActionItem", { checkbox: "done" })).toContain("done: done");
  expect(recordListQuery("Decision", {})).not.toMatch(/done:|status:/);
});
