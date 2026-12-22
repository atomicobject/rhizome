import { expect, it } from "vitest";

import type { TypeProfile, ViewFieldCapability, ViewTableRow } from "../api/types";
import { editableFields, recordFacts, titleAndSummary } from "./recordFields";

const field = (key: string, extra: Partial<ViewFieldCapability> = {}): ViewFieldCapability => ({
  key,
  sortable: true,
  groupable: false,
  ...extra,
});

const edits = (name: string) => ({
  edit: { kind: "scalar", operation: "setField", field: name },
});

const row: ViewTableRow = {
  ref: { notePath: "efforts/one.md", kind: "NOTE" },
  path: "efforts/one.md",
  title: "Effort note",
  resolvedType: "Effort",
  fields: {
    id: "EFF-1",
    status: "active",
    kind: "effort",
    summary: "What it does.",
    label: "EffortNote",
    source: { path: "a.md" },
    due: "",
    stories: 4,
  },
};

const capabilities = [
  field("title", edits("title")),
  field("id", { semanticRole: "identifier" }),
  field("status", edits("status")),
  field("summary", edits("summary")),
  field("due", edits("due")),
  ...["kind", "label", "source", "stories"].map((key) => field(key)),
];

const profile: TypeProfile = {
  // oxlint-disable-next-line anti-slop/no-shape-in-symbol-names -- TypeProfile.shape is the generated API contract field.
  shape: "workflow",
  lifecycleField: "status",
  summaryField: "summary",
  primaryDateField: "due",
  reverseFields: ["stories"],
};

it("lists what the record fills in, without repeating the title, type, ID, or summary", () => {
  const columns = capabilities.map(({ key }) => ({ field: key }));
  const { filled, blank } = recordFacts({ row, profile, columns, capabilities });

  // `kind` repeats the type, `label` the title, and `source` is an object nobody can read.
  expect(filled.map(({ key }) => key)).toEqual(["status"]);
  expect(blank.map(({ key }) => key)).toEqual(["due"]);
});

it("leaves out a count of none, which its own section says", () => {
  const references = field("references", { semanticRole: "count" });

  const shown = (count: number) =>
    recordFacts({
      row: { ...row, fields: { ...row.fields, references: count } },
      profile,
      columns: [{ field: "references" }],
      capabilities: [references],
    }).filled.map(({ key }) => key);

  expect(shown(3)).toEqual(["references"]);
  expect(shown(0)).toEqual([]);
});

it("edits each field once, by its own name where it has one", () => {
  const keys = (extra: ViewFieldCapability[]) =>
    editableFields(row, profile, [...extra, ...capabilities]).map(({ key }) => key);

  expect(keys([field("frontmatter.status", edits("status"))])).toEqual([
    "title",
    "summary",
    "status",
    "due",
  ]);
  expect(keys([field("frontmatter.owner", edits("owner"))])).toContain("frontmatter.owner");
  expect(editableFields({ ...row, readOnlyReason: "Generated" }, profile, capabilities)).toEqual(
    [],
  );
});

it("names a record in full where its title is the start of its summary", () => {
  const statement = "Browser tests that share one port fail in ways that look like product bugs";

  // Cut mid-sentence: the statement's first sentence is the title.
  expect(titleAndSummary(statement.slice(0, 57), `${statement}. Give each run its own.`)).toEqual({
    title: statement,
    summary: "Give each run its own.",
  });
  expect(titleAndSummary("Browser tests…", statement)).toEqual({ title: statement, summary: "" });
  // A whole first sentence is not said twice.
  expect(titleAndSummary("Hub links count less", "Hub links count less. They say little.")).toEqual(
    {
      title: "Hub links count less",
      summary: "They say little.",
    },
  );
  expect(titleAndSummary("Decisions", "Decisions")).toEqual({ title: "Decisions", summary: "" });
  // A name that its summary happens to open with stays a name.
  expect(titleAndSummary("Efforts", "Efforts hold work in progress.")).toEqual({
    title: "Efforts",
    summary: "Efforts hold work in progress.",
  });
  expect(titleAndSummary("Rhizome", "A graph of notes")).toEqual({
    title: "Rhizome",
    summary: "A graph of notes",
  });
});
