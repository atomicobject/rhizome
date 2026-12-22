import { expect, it } from "vitest";

import type { TypeProfile, ViewFieldCapability, ViewTableRow } from "../api/types";
import { editableFields, recordFacts } from "./recordFields";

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
