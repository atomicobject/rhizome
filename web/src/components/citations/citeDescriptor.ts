// The declared data for one citable element, shared by native and hosted views.
import { isJsonObject, isString } from "../../api/parse";
import type { ElementInspection, NodeRef } from "../../api/types";
import { isNotePath } from "../chat/citation";

export type { ElementInspection };

/** The attribute shared by native rows, kit components and static HTML. */
export const CITE_DESCRIPTOR_ATTRIBUTE = "data-rhizome-cite";

/** What a renderer declares about the element that owns a row or card. */
export type CiteTarget = { label: string; inspection?: Omit<ElementInspection, "provenance"> };

/** The attribute `citeTarget` returns, to spread on an element. */
export type CiteTargetProps = { "data-rhizome-cite": string };

/**
 * Declares an element as one citable target: spread the result on the row or
 * card. The host adds where the page came from and how far to trust it.
 */
export function citeTarget(target: CiteTarget): CiteTargetProps {
  return { "data-rhizome-cite": JSON.stringify({ v: 1, ...target }) };
}

export const LIMITS = {
  label: 120,
  heading: 200,
  context: 64,
  text: 8000,
  descriptor: 16 * 1024,
  values: 16 * 1024,
} as const;

/** True when `value` holds a control character; line breaks and tabs pass when `lines` allows them. */
export function hasControlCharacters(value: string, lines = false): boolean {
  return Array.from(value).some((character) => {
    const code = character.codePointAt(0) ?? 0;

    if (lines && (code === 9 || code === 10 || code === 13)) return false;

    return code < 32 || code === 127;
  });
}

// ---- the declared descriptor ---------------------------------------------

/* oxlint-disable anti-slop/no-runtime-typeof, anti-slop/no-unsafe-dictionary-type, anti-slop/require-safety-comment-for-type-assertion, anti-slop/no-unknown-parameters -- The descriptor is page-authored JSON, parsed at this trust boundary. */
type Json = Record<string, unknown>;

const isObject = (value: unknown): value is Json =>
  typeof value === "object" && value !== null && !Array.isArray(value);

const safeString = (value: unknown, max: number): value is string =>
  isString(value) && value.length > 0 && value.length <= max && !hasControlCharacters(value);

const NODE_REF_STRINGS = ["fragment", "nodeId", "typeName", "parentId", "structuralFingerprint"];

/** A canonical node reference, or null; unknown fields are dropped. */
export function parseNodeRef(value: unknown): NodeRef | null {
  if (!isObject(value) || !safeString(value.notePath, 1024) || !safeString(value.kind, 64))
    return null;

  if (!isNotePath(value.notePath)) return null;

  const ref: NodeRef = { notePath: value.notePath, kind: value.kind };

  for (const key of NODE_REF_STRINGS) {
    const field = value[key];

    if (safeString(field, 1024)) Object.assign(ref, { [key]: field });
  }

  for (const key of ["startByte", "endByte"] as const) {
    const field = value[key];

    if (typeof field === "number" && Number.isSafeInteger(field) && field >= 0) ref[key] = field;
  }

  return ref;
}

const jsonSize = (value: unknown) => {
  try {
    return JSON.stringify(value).length;
  } catch {
    return Number.POSITIVE_INFINITY;
  }
};

function parseInspection(value: unknown, provenance: string): ElementInspection {
  const inspection: ElementInspection = { provenance };
  const omitted = new Set<string>();

  if (!isObject(value)) return inspection;

  if (value.subject === "diagnostic" || value.subject === "field" || value.subject === "record")
    inspection.subject = value.subject;

  const primary = value.primary === undefined ? null : parseNodeRef(value.primary);

  if (primary) inspection.primary = primary;
  else if (value.primary !== undefined) omitted.add("primary");

  if (safeString(value.field, 200)) inspection.field = value.field;

  if (Array.isArray(value.related)) {
    const related = value.related.slice(0, 50).flatMap((entry) => {
      const ref = isObject(entry) ? parseNodeRef(entry.ref) : null;

      return ref && isObject(entry) && safeString(entry.role, 64)
        ? [{ role: entry.role, ref }]
        : [];
    });

    if (related.length) inspection.related = related;

    if (related.length < value.related.length) omitted.add("related");
  }

  if (isJsonObject(value.values)) {
    if (jsonSize(value.values) <= LIMITS.values) inspection.values = value.values;
    else omitted.add("values");
  } else if (value.values !== undefined) omitted.add("values");

  if (Array.isArray(value.lookups)) {
    const lookups = value.lookups
      .slice(0, 10)
      .flatMap((entry) =>
        isObject(entry) &&
        entry.tool === "ontology_query" &&
        isJsonObject(entry.arguments) &&
        jsonSize(entry.arguments) <= 4096
          ? [{ tool: entry.tool, arguments: entry.arguments }]
          : [],
      );

    if (lookups.length) inspection.lookups = lookups;

    if (lookups.length < value.lookups.length) omitted.add("lookups");
  }

  if (value.coverage === "complete" || value.coverage === "partial" || value.coverage === "unknown")
    inspection.coverage = value.coverage;

  if (Array.isArray(value.omitted))
    for (const entry of value.omitted.slice(0, 32)) if (safeString(entry, 64)) omitted.add(entry);

  if (omitted.size) {
    inspection.omitted = [...omitted];

    if (inspection.coverage === "complete") inspection.coverage = "partial";
  }

  return inspection;
}

/**
 * Reads a `data-rhizome-cite` descriptor: `{v: 1, label, inspection?}`. The
 * host's `provenance` replaces anything the page says about where its
 * references came from. A descriptor that does not parse is ignored.
 */
export function parseCiteDescriptor(
  raw: string,
  provenance: string,
): { label: string; inspection?: ElementInspection } | null {
  if (raw.length > LIMITS.descriptor) return null;
  let value: unknown;

  try {
    value = JSON.parse(raw);
  } catch {
    return null;
  }

  if (!isObject(value) || value.v !== 1 || !safeString(value.label, 500)) return null;

  return value.inspection === undefined
    ? { label: value.label }
    : { label: value.label, inspection: parseInspection(value.inspection, provenance) };
}
/* oxlint-enable anti-slop/no-runtime-typeof, anti-slop/no-unsafe-dictionary-type, anti-slop/require-safety-comment-for-type-assertion, anti-slop/no-unknown-parameters */
