import { type RefObject, useLayoutEffect, useState } from "react";
import type {
  ViewExecuteRequest,
  ViewExecuteResponse,
  ViewFieldCapability,
  ViewTableColumn,
  ViewTableRow,
} from "../api/types";
import { enumLabel } from "../lib/labels";
import {
  booleanCellValue,
  cellValues,
  fieldValue,
  rawFieldValue,
} from "./ConfiguredTableCellHelpers";
import {
  readableDate,
  relationDisplayValue,
  relationValuesForField,
} from "./ConfiguredTableCellReadOnly";
import { sourceNoteTitle } from "./SourceNoteLink";
import { capabilityFor, groupValueLabel } from "./ConfiguredViewModel";
import type { ReorderGroup } from "./useViewReorder";
import { viewFieldControl } from "./viewFieldControls";

type ServerGroup = NonNullable<ViewExecuteResponse["groups"]>[number];

export type ConfiguredTableGroup = {
  field: string;
  key: string;
  label: string;
  value: string;
  count: number;
  tone?: string;
  depth: number;
  rowStart: number;
  rowEnd: number;
  collapsedByDefault: boolean;
  children: ConfiguredTableGroup[];
};

export const UNGROUPED = "__all__";

/** Leaf groups with their group-field path, or one group holding every row. */
export function leafReorderGroups(
  groups: ConfiguredTableGroup[],
  rows: ViewTableRow[],
  capabilities: ViewFieldCapability[],
): ReorderGroup[] {
  if (groups.length === 0) return [{ id: UNGROUPED, label: "", path: [], rows }];

  const leaves: ReorderGroup[] = [];

  const visit = (group: ConfiguredTableGroup, path: ReorderGroup["path"]) => {
    const here = [...path, { field: group.field, value: group.value }];

    if (group.children.length > 0) {
      for (const child of group.children) visit(child, here);

      return;
    }

    leaves.push({
      id: group.key,
      label: groupValueLabel(capabilityFor(capabilities, group.field), group.value, group.label),
      path: here,
      rows: rows.slice(group.rowStart, group.rowEnd),
    });
  };

  for (const group of groups) visit(group, []);

  return leaves;
}

export function columnClassName(column: ViewTableColumn, capabilities: ViewFieldCapability[]) {
  const capability = capabilityFor(capabilities, column.field);
  const kind = viewFieldControl(capability).kind;
  const classes = ["configured-view__cell"];

  if (column.field === "notePath") {
    classes.push("configured-view__cell--source");
  } else if (
    capability?.semanticRole === "identifier" ||
    column.field === "path" ||
    /(^|\.)id$/i.test(column.field)
  ) {
    classes.push("configured-view__cell--identifier");

    if (column.field !== "path") classes.push("configured-view__cell--id");
  }

  if (kind === "date" || kind === "datetime" || column.field === "updatedAt") {
    classes.push("configured-view__cell--date");

    // A due date can be overdue, so it gets room for that label.
    if (isDeadlineField(capability?.canonicalField ?? column.field))
      classes.push("configured-view__cell--deadline");
  }

  // The change time renders as a relative age, so it needs less room than a date.
  if (column.field === "updatedAt") classes.push("configured-view__cell--age");

  if (
    kind === "number" ||
    column.field === "validationIssues" ||
    column.field === "hasIssues" ||
    /count$/i.test(column.field)
  ) {
    classes.push("configured-view__cell--numeric");
  }

  if (kind === "enum" || kind === "boolean" || kind === "relation") {
    classes.push(`configured-view__cell--${kind}`);
  }

  // One person's name needs less room than a linked record's title.
  if (kind === "relation" && capability?.edit?.targetType === "Person" && !capability.edit.list)
    classes.push("configured-view__cell--person");

  if (column.field === "hasIssues") classes.push("configured-view__cell--flag");

  return classes.join(" ");
}

/** A date field that names when something is due, such as `due` or `deadline`. */
export function isDeadlineField(field: string) {
  return /^(due|due[-_]?date|deadline)$/i.test(field.replace(/^.*\./, ""));
}

/**
 * True when an open row's due date is before today. A row is closed when its
 * `done` flag is set or a staged field, such as its lifecycle, is at a done or
 * dropped stage; a date-only value compares by calendar day.
 */
export function isOverdue(
  row: ViewTableRow,
  value: string,
  capabilities: ViewFieldCapability[],
  today = localDay(new Date()),
) {
  const done = row.fields?.done;

  if (done === true || done === "true") return false;

  const closed = capabilities.some((capability) => {
    const current = fieldValue(row, capability.key);
    const stage = capability.enumValues?.find((option) => option.value === current)?.stage;

    return stage === "done" || stage === "dropped";
  });

  if (closed) return false;

  return /^\d{4}-\d{2}-\d{2}/.test(value) && value.slice(0, 10) < today;
}

function localDay(date: Date) {
  const pad = (part: number) => String(part).padStart(2, "0");

  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

export function primaryColumn(columns: ViewTableColumn[], capabilities: ViewFieldCapability[]) {
  const semanticTitle = columns.findIndex(
    (column) => capabilityFor(capabilities, column.field)?.semanticRole === "title",
  );

  if (semanticTitle >= 0) return semanticTitle;
  const namedTitle = columns.findIndex((column) => ["title", "name"].includes(column.field));

  return namedTitle >= 0 ? namedTitle : 0;
}

export type SortSpec = NonNullable<ViewExecuteRequest["sort"]>[number];

/** The reader's sort, else the one the view ran with. */
export function effectiveSort(state: ViewExecuteRequest, executed: ViewExecuteRequest) {
  return state.sort ?? executed.sort ?? [];
}

export function sortDirection(sort: SortSpec[], field: string) {
  const direction = sort.find((item) => item.field === field)?.direction;

  return direction === "asc" || direction === "desc" ? direction : null;
}

/**
 * A plain header click sorts by that column alone, flipping its direction;
 * a shift-click adds it as the next key, flips it, or removes it after
 * descending.
 */
export function nextSort(sort: SortSpec[], field: string, additive: boolean): SortSpec[] {
  const current = sort.find((item) => item.field === field);

  if (!additive) return [{ field, direction: current?.direction === "asc" ? "desc" : "asc" }];

  if (!current) return [...sort, { field, direction: "asc" }];

  if (current.direction === "asc")
    return sort.map((item) => (item.field === field ? { ...item, direction: "desc" } : item));

  return sort.filter((item) => item.field !== field);
}

/** The groups the rows here fall in. One group of blanks says nothing, so those rows stand alone. */
export function normalizeTableGroups(groups: ServerGroup[], rows: ViewTableRow[]) {
  const shown = normalizeGroupsForRowCount(groups, rows.length);

  return shown.length === 1 && shown[0]?.value === "" ? [] : shown;
}

function normalizeGroupsForRowCount(groups: ServerGroup[], rowCount: number) {
  return groups.flatMap((group, index) => {
    const normalized = normalizeGroup(group, rowCount, index);

    return normalized ? [normalized] : [];
  });
}

function normalizeGroup(
  group: ServerGroup,
  rowCount: number,
  fallbackIndex: number,
): ConfiguredTableGroup | null {
  if (!group.field) return null;
  const rowStart = clamp(group.rowStart, 0, rowCount);
  const rowEnd = clamp(group.rowEnd, rowStart, rowCount);

  if (rowStart >= rowEnd) return null;

  return {
    field: group.field,
    key: group.key || `${group.field}:${group.value}:${rowStart}:${rowEnd}:${fallbackIndex}`,
    label: group.label ?? "",
    value: group.value,
    count: group.totalCount ?? group.count,
    tone: group.tone,
    depth: group.depth,
    rowStart,
    rowEnd,
    collapsedByDefault: group.collapsedByDefault ?? false,
    children: normalizeGroupsForRowCount(group.children ?? [], rowCount),
  };
}

export function groupTone(
  capabilities: ViewFieldCapability[],
  group: Pick<ConfiguredTableGroup, "field" | "value">,
) {
  const capability = capabilityFor(capabilities, group.field);

  return capability?.enumValues?.find((option) => option.value === group.value)?.tone;
}

/** Each value of a cell in the words the list shows, such as a linked record's title. */
export function cellWords(
  row: ViewTableRow,
  field: string,
  capability: ViewFieldCapability | undefined,
): string[] {
  const { kind } = viewFieldControl(capability);
  const value = fieldValue(row, field);

  if (field === "notePath") return value ? [sourceNoteTitle(row)] : [];

  if (kind === "relation") {
    const relations = relationValuesForField(row, field, capability);

    if (relations.length > 0)
      return relations.map((relation) => relation.title || relationDisplayValue(relation.value));

    return cellValues(rawFieldValue(row, field)).filter(Boolean).map(relationDisplayValue);
  }

  if (!value) return [];

  if (kind === "enum")
    return cellValues(rawFieldValue(row, field)).map((each) =>
      enumLabel(each, capability?.enumValues?.find((option) => option.value === each)?.label),
    );

  if (kind === "boolean") return [booleanCellValue(rawFieldValue(row, field)) ? "Yes" : "No"];

  return (kind === "date" || kind === "datetime") && /^\d{4}-\d{2}-\d{2}(T|$)/.test(value)
    ? [readableDate(value)]
    : [value];
}

function clamp(value: number, min: number, max: number) {
  return Math.max(min, Math.min(max, value));
}

/** A list's scrolling part, inside `root`. */
export const sheetOf = (root: HTMLElement | null) =>
  root?.querySelector<HTMLElement>(".rz-sheet") ?? null;

/** The columns stop growing here. Matches --ledger-max. */
const LEDGER_MAX = 1360;

/** The gutter before the marks, and the padding after the last column. */
const LEDGER_PADDING = 22 + 16;

/**
 * The room a list has for its columns, and the tallest it has been, so a
 * window that shrinks never closes a group the reader is in. Before it is
 * measured the width is Infinity and the height 0.
 */
export function useSheetSize(root: RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ width: Number.POSITIVE_INFINITY, height: 0 });

  // Measured before the first paint, so columns never leave under the reader's eyes.
  useLayoutEffect(() => {
    const sheet = sheetOf(root.current);

    if (!sheet) return;

    const measure = () => {
      // A hidden list measures zero; it keeps its columns until it shows.
      if (sheet.clientWidth === 0) return;
      const full = root.current?.clientWidth ?? sheet.clientWidth;
      const gutter = Math.max(0, (full - LEDGER_MAX) / 2);
      const width = sheet.clientWidth - LEDGER_PADDING - gutter;

      setSize((last) =>
        last.width === width && last.height >= sheet.clientHeight
          ? last
          : { width, height: Math.max(last.height, sheet.clientHeight) },
      );
    };

    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(sheet);

    return () => observer.disconnect();
  }, [root]);

  return size;
}
