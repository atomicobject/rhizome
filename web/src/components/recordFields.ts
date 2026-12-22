import type { TypeProfile, ViewFieldCapability, ViewTableColumn, ViewTableRow } from "../api/types";
import { isJsonObject } from "../api/parse";
import { fieldValue, rawFieldValue } from "./ConfiguredTableCellHelpers";
import { capabilityFor, fieldCapability } from "./ConfiguredViewModel";
import { relationValuesForField } from "./ConfiguredTableCellReadOnly";

/** What the open record already says outside its list of facts. */
const BUILT_INS = new Set([
  "title",
  "path",
  "notePath",
  "resolvedType",
  "updatedAt",
  "hasIssues",
  "validationIssues",
]);

/** The record's stable identifier, such as an effort or spec ID, when its type declares one. */
export function recordIdentifier(row: ViewTableRow, capabilities: ViewFieldCapability[]) {
  const field = identifierField(capabilities);

  return field ? fieldValue(row, field.key) : "";
}

/** The field that holds a record's stable ID, when its type declares one. */
export function identifierField(capabilities: ViewFieldCapability[]) {
  return capabilities.find(
    (capability) =>
      capability.semanticRole === "identifier" && capability.sourceKind !== "frontmatter",
  );
}

/** The record's fields in its type's order, or its key fields when the type declares none. */
function profileFields(profile: TypeProfile | undefined, capabilities: ViewFieldCapability[]) {
  const names = profile
    ? [
        profile.lifecycleField,
        ...(profile.orderedFields ?? []),
        ...(profile.categoryFields ?? []),
        ...(profile.keyTextFields ?? []),
        ...(profile.peopleFields ?? []),
        ...(profile.relationFields ?? []),
        profile.primaryDateField,
      ]
    : capabilities.flatMap((capability) =>
        capability.importance === "KEY" && capability.edit ? [capability.key] : [],
      );

  return names.flatMap((name) => fieldCapability(capabilities, name) ?? []);
}

/**
 * What the open record lists: its type's own fields first, then whatever else
 * the view reads. `blank` holds the type's fields this record leaves out. The
 * records that link here have sections of their own, so their counts stay out,
 * and so does a field that only says the title, the type, or the ID again.
 */
export function recordFacts({
  row,
  profile,
  columns,
  capabilities,
}: {
  row: ViewTableRow;
  profile: TypeProfile | undefined;
  columns: ViewTableColumn[];
  capabilities: ViewFieldCapability[];
}) {
  const reverse = (profile?.reverseFields ?? []).flatMap(
    (field) => fieldCapability(capabilities, field)?.key ?? field,
  );

  const skipped = new Set([
    ...BUILT_INS,
    ...reverse,
    ...[
      identifierField(capabilities)?.key,
      fieldCapability(capabilities, profile?.summaryField)?.key,
    ].filter((key) => key !== undefined),
  ]);

  const own = profileFields(profile, capabilities);

  const others = columns.flatMap((column) => {
    const capability = capabilityFor(capabilities, column.field);

    return capability && fieldValue(row, column.field) && readsAsText(row, column.field)
      ? [capability]
      : [];
  });

  const fields = [
    ...new Map([...own, ...others].map((field) => [field.key, field])).values(),
  ].filter((field) => !skipped.has(field.key));

  // A count of none says nothing that the open record's sections do not.
  const countsNone = (field: ViewFieldCapability) =>
    field.semanticRole === "count" && fieldValue(row, field.key) === "0";

  const isFilled = (field: ViewFieldCapability) =>
    fieldValue(row, field.key) !== "" || relationValuesForField(row, field.key, field).length > 0;

  const said = new Set(
    [row.title, row.resolvedType, recordIdentifier(row, capabilities)].flatMap((text) =>
      text ? [squash(text)] : [],
    ),
  );

  return {
    filled: fields.filter(
      (field) =>
        isFilled(field) && !countsNone(field) && !said.has(squash(fieldValue(row, field.key))),
    ),
    blank: fields.filter((field) => !isFilled(field)),
  };
}

/** Frontmatter can hold objects, which nobody reads as a fact. */
const readsAsText = (row: ViewTableRow, field: string) => {
  const value = rawFieldValue(row, field);

  return !(Array.isArray(value) ? value : [value]).some(isJsonObject);
};

/** "Effort note" and "EffortNote" say the same. */
const squash = (text: string) => text.replace(/[\s_-]+/g, "").toLowerCase();

/** Every field the record can change here, with the title and summary first. */
export function editableFields(
  row: ViewTableRow,
  profile: TypeProfile | undefined,
  capabilities: ViewFieldCapability[],
) {
  if (row.readOnlyReason) return [];
  const own = profileFields(profile, capabilities);

  const editable = new Map<string, ViewFieldCapability>();
  const fromSource = ({ key }: ViewFieldCapability) => /^(frontmatter|inline)\./.test(key);

  for (const capability of [
    fieldCapability(capabilities, "title"),
    fieldCapability(capabilities, profile?.summaryField),
    ...own,
    // A field goes by its own name, and by its key in the file only without one.
    ...capabilities.filter((item) => !fromSource(item)),
    ...capabilities.filter(fromSource),
  ]) {
    // Two keys can read one field; it is edited once.
    const field = capability?.edit?.field;

    if (capability && field && !editable.has(field)) editable.set(field, capability);
  }

  return [...editable.values()];
}

/** A title this long that its summary opens with, and goes on from mid-sentence, was cut. */
const CUT_TITLE = 40;

/**
 * What a record is called in full, and what its summary adds. Some notes take
 * their title from the first words of a statement they also hold whole, so the
 * statement's first sentence is the title and only the rest is the summary.
 */
export function titleAndSummary(title: string, summary: string) {
  const stem = title.replace(/\s*(…|\.{3})$/, "");
  const after = summary.slice(stem.length);

  if (!stem || !summary.startsWith(stem)) return { title, summary };

  if (/^[.;:!?]?(\s|$)/.test(after) && (/^[.;:!?]/.test(after) || !after.trim()))
    return { title: stem, summary: after.slice(1).trim() };

  if (stem === title && title.length < CUT_TITLE) return { title, summary };

  const end = after.search(/[.!?](\s|$)/);

  return end < 0
    ? { title: summary, summary: "" }
    : { title: stem + after.slice(0, end), summary: after.slice(end + 1).trim() };
}
