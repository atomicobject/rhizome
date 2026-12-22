import { expect, it } from "vitest";

import { AGGREGATE, SUMMARIES } from "./__fixtures__/aggregate.ts";
import { TYPE_DOCS } from "./__fixtures__/groups.ts";
import {
  embeddedTypes,
  folderLines,
  lifecycleSegments,
  linkedNotes,
  missingFields,
  pluralLabelOf,
  stageText,
} from "./members.ts";

const members = AGGREGATE.members!;

const figures = (type: string) => members.types.get(type)!;

const STAGES = TYPE_DOCS.Story.fields.find((field) => field.name === "stage")!.enum!.values;

it("says how far a type's notes are by its two most common statuses", () => {
  expect(stageText(figures("Story"))).toEqual({ text: "2 doing, 1 backlog", more: 1 });
  expect(stageText(figures("Bug"))).toEqual({ text: "1 blocked, 1 doing", more: 0 });
  expect(stageText(figures("Area"))).toEqual({ text: "", more: 0 });
  expect(stageText(null)).toEqual({ text: "", more: 0 });
});

it("lists the statuses notes hold in lifecycle order, then any the schema does not know", () => {
  const names = (values: Record<string, number>) =>
    lifecycleSegments(
      {
        ...figures("Story"),
        lifecycle: {
          field: "stage",
          values: Object.entries(values).map(([name, count]) => ({ name, count })),
        },
      },
      STAGES,
    ).map((value) => value.name);

  expect(names({ done: 9, doing: 1, backlog: 3, blocked: 0 })).toEqual([
    "backlog",
    "doing",
    "done",
  ]);
  expect(names({ odd: 9, done: 1 })).toEqual(["done", "odd"]);
});

it("lists the fields some notes leave empty, the most often empty first", () => {
  expect(missingFields(figures("Story"))).toEqual([
    { label: "Area", empty: 2 },
    { label: "Next step", empty: 1 },
  ]);
  expect(missingFields(figures("Checklist"))).toEqual([]);
});

it("counts the notes that link with another type, the untyped notes included", () => {
  // Three stories link with an area and one only with a note without a type.
  expect(linkedNotes(figures("Story"), SUMMARIES)).toBe(4);
  expect(linkedNotes(figures("Bug"), SUMMARIES)).toBe(1);
  expect(
    linkedNotes(
      {
        ...figures("Story"),
        targetSets: [
          { types: ["Story"], records: 2 },
          { types: ["Task"], records: 1 },
        ],
      },
      SUMMARIES,
    ),
  ).toBe(0);
});

it("lists folders with untyped notes, most first, with the note types they hold and link with", () => {
  expect(folderLines(AGGREGATE.folders!, SUMMARIES)).toEqual([
    {
      folder: "Notes",
      untyped: 12,
      total: 30,
      typed: [{ type: "Meeting", count: 5 }],
      linksTo: [
        { type: "Meeting", count: 4 },
        { type: "Person", count: 2 },
        { type: "Story", count: 1 },
      ],
    },
    { folder: "Inbox", untyped: 8, total: 8, typed: [], linksTo: [] },
  ]);
});

it("names the types whose records are written inside other notes", () => {
  expect(embeddedTypes(SUMMARIES).map((type) => [type.name, type.count])).toEqual([["Task", 7]]);
});

it("names unlabelled types in plain English", () => {
  expect(pluralLabelOf("AcceptanceCriterion", "AcceptanceCriterion")).toBe("Acceptance criteria");
  expect(pluralLabelOf("UserStory", undefined)).toBe("User stories");
  expect(pluralLabelOf("ActionItem", "ActionItem")).toBe("Action items");
  expect(pluralLabelOf("Task", "Tasks")).toBe("Tasks");
});
