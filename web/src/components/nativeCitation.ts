import { publicWorkspaceRef } from "../api/client";
import type { NodeRef, ValidationDiagnostic, ViewTableRow } from "../api/types";

// This query uses the same locator as Open record. Keep the locator in variables
// so a path containing quotes or GraphQL punctuation remains a literal value.
const nodeQuery = `query SelectedRecord($ref: String!) {
  node(ref: $ref) {
    title ref { kind notePath fragment nodeId }
    neighborhood(first: 10) {
      edges { direction relation source { notePath fragment } target { notePath fragment } }
      truncated
    }
  }
}`;

type CapturedValues = NonNullable<ViewTableRow["fields"]>;

type Related = { role: string; ref: NodeRef };

function lookup(ref: NodeRef) {
  return {
    tool: "ontology_query",
    arguments: { query: nodeQuery, variables: { ref: publicWorkspaceRef(ref) } },
  };
}

// Preserve whole fields rather than serializing a clipped JSON string. The
// omission list tells the agent which values it must read from the live source.
function boundedValues(raw: CapturedValues) {
  const values: CapturedValues = {};
  const omitted: string[] = [];
  let remaining = 2048;

  for (const [key, value] of Object.entries(raw)) {
    if (value === undefined) continue;
    const size = new TextEncoder().encode(JSON.stringify({ [key]: value })).length;

    if (size > remaining) {
      if (omitted.length < 12) omitted.push(key);
      else if (omitted.length === 12) omitted.push("additional fields");
      continue;
    }

    remaining -= size;
    values[key] = value;
  }

  return { values, omitted: omitted.length ? omitted : undefined };
}

export function recordTarget(
  label: string,
  primary: NodeRef,
  values: CapturedValues = {},
  related: Related[] = [],
  field?: string,
  unresolved = false,
) {
  const limited = related.slice(0, 8);

  return {
    v: 1,
    label,
    inspection: {
      primary,
      field,
      ...boundedValues(values),
      related: limited,
      coverage:
        unresolved || limited.length < related.length
          ? ("partial" as const)
          : ("complete" as const),
      lookups: [lookup(primary)],
      provenance: "native",
    },
  };
}

export function rowTarget(row: ViewTableRow, label = row.title || row.path || row.ref.notePath) {
  const related: Related[] = [];
  let unresolved = false;

  for (const [role, links] of Object.entries(row.relationValues ?? {})) {
    for (const link of links) {
      if (link.ref) related.push({ role, ref: link.ref });
      else unresolved = true;
    }
  }

  return recordTarget(
    label,
    row.ref,
    {
      title: row.title,
      ...row.fields,
      relationValues: row.relationValues,
    },
    related,
    undefined,
    unresolved,
  );
}

export function diagnosticTarget(issue: ValidationDiagnostic, label: string) {
  const notes = new Set(issue.affectedNotePaths);
  const primaryPath = issue.primaryPath || issue.affectedPaths?.[0];
  const paths = [...new Set([...(issue.affectedPaths ?? []), ...notes])];
  const noteRef = (notePath: string) => ({ kind: "NOTE", notePath });
  const primary = primaryPath && notes.has(primaryPath) ? noteRef(primaryPath) : undefined;
  const affected = paths.filter((path) => path !== primaryPath && notes.has(path));

  return {
    v: 1,
    label,
    inspection: {
      primary,
      field: issue.location?.field || issue.field,
      ...boundedValues({ ...issue }),
      related: affected.slice(0, 8).map((path) => ({ role: "affected note", ref: noteRef(path) })),
      coverage:
        affected.length > 8 || paths.some((path) => !notes.has(path)) ? "partial" : "complete",
      lookups: primary
        ? [lookup(primary)]
        : primaryPath
          ? [{ tool: "file_context", arguments: { files: [primaryPath] } }]
          : [],
      provenance: "native",
    },
  };
}
