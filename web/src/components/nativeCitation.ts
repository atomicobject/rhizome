import { CITED_RECORD_QUERY, CITED_WARNING_QUERY } from "../api/graphql/operations";
import { isFiniteNumber } from "../api/parse";
import { publicWorkspaceRef } from "../api/client";
import type {
  NodeRef,
  ValidationDiagnostic,
  ViewFieldCapability,
  ViewTableRow,
} from "../api/types";

/** Asks a collection's list to open the record a citation names, by its row key. */
export const SELECT_RECORD_FOR_CITATION = "rhizome:select-record-for-citation";

type CapturedValues = NonNullable<ViewTableRow["fields"]>;

type Related = { role: string; ref: NodeRef };

function lookup(ref: NodeRef) {
  return {
    tool: "ontology_query",
    arguments: { query: CITED_RECORD_QUERY, variables: { ref: publicWorkspaceRef(ref) } },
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
  const captured = boundedValues(values);

  return {
    v: 1,
    label,
    inspection: {
      subject: field ? ("field" as const) : ("record" as const),
      primary,
      field,
      ...captured,
      related: limited,
      coverage:
        unresolved || captured.omitted || limited.length < related.length
          ? ("partial" as const)
          : ("complete" as const),
      lookups: [lookup(primary)],
      provenance: "native",
    },
  };
}

export function rowTarget(
  row: ViewTableRow,
  capabilities: ViewFieldCapability[] = [],
  label = row.title || row.path || row.ref.notePath,
) {
  const related: Related[] = [];
  let unresolved = false;

  for (const [role, links] of Object.entries(row.relationValues ?? {})) {
    for (const link of links) {
      if (link.ref) related.push({ role, ref: link.ref });
      else unresolved = true;
    }
  }

  const counts = capabilities.filter(
    (field) =>
      field.semanticRole === "count" &&
      field.sourceKind === "computed" &&
      isFiniteNumber(row.fields?.[field.key]),
  );

  // Tables receive counts without their members. Cards may already have some
  // member refs. A numeric snapshot cannot establish historical membership.
  const missingMembers = counts.some(
    (field) => related.filter((item) => item.role === field.key).length !== row.fields?.[field.key],
  );

  const { frontmatter, ...fieldsShown } = row.fields ?? {};

  const target = recordTarget(
    label,
    row.ref,
    {
      title: row.title,
      ...fieldsShown,
      frontmatter,
    },
    related,
    undefined,
    unresolved || missingMembers,
  );

  const type = row.ref.typeName || row.resolvedType;
  const graphName = /^[_A-Za-z][_0-9A-Za-z]*$/;

  const fields = counts.flatMap((field) => {
    const key = field.canonicalField || field.key;

    return graphName.test(key) ? [key] : [];
  });

  if (type && graphName.test(type) && fields.length) {
    target.inspection.lookups.push({
      tool: "ontology_query",
      arguments: {
        query: `query CurrentMembers($ref: String!) { node(ref: $ref) { ... on ${type} { ${fields
          .slice(0, 8)
          .map((name) => `${name}(first: 25) { title ref { notePath fragment nodeId } }`)
          .join(" ")} } } }`,
        variables: { ref: publicWorkspaceRef(row.ref) },
      },
    });
  }

  return target;
}

export function diagnosticTarget(issue: ValidationDiagnostic, label: string) {
  const notes = new Set(issue.affectedNotePaths);
  const primaryPath = issue.primaryPath || issue.affectedPaths?.[0];
  const paths = [...new Set([...(issue.affectedPaths ?? []), ...notes])];
  const noteRef = (notePath: string) => ({ kind: "NOTE", notePath });
  const primary = primaryPath && notes.has(primaryPath) ? noteRef(primaryPath) : undefined;
  const affected = paths.filter((path) => path !== primaryPath && notes.has(path));

  const captured = boundedValues({ ...issue });

  const statusLookup = {
    tool: "ontology_query",
    arguments: {
      query: CITED_WARNING_QUERY,
      variables: {
        check: issue.check,
        kind: primary ? "note" : primaryPath ? "file" : "global",
        key: primaryPath,
      },
    },
  };

  return {
    v: 1,
    label,
    inspection: {
      primary,
      subject: "diagnostic" as const,
      field: issue.location?.field || issue.field,
      ...captured,
      related: affected.slice(0, 8).map((path) => ({ role: "affected note", ref: noteRef(path) })),
      coverage:
        captured.omitted || affected.length > 8 || paths.some((path) => !notes.has(path))
          ? "partial"
          : "complete",
      lookups: [statusLookup, ...(primary ? [lookup(primary)] : [])],
      provenance: "native",
    },
  };
}
