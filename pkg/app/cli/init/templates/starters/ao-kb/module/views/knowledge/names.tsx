// How the KB's pages name a record another record refers to: a claim by its slug, a model row by
// its `kind:id`, and a scope call by its question, each a link to where it is.
import type { ReactNode } from "react";
import { LeafItem, NodeLink } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { modelToken, readableId } from "./lib/decisions.ts";
import type { ScopeCall } from "./lib/decisions.ts";
import { sentence } from "./lib/labels.ts";
import { kindLabel } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import type { Site } from "./lib/site.ts";
import { LeafLink, PageLink } from "./leaves.tsx";

export type Names = {
  site: Site;
  /** A wikilink target or file stem to the record's path. */
  pathOf: (target: string) => string | undefined;
  rowOf: Map<string, ModelRow>;
};

/** Model rows by `kind:id`, the way questions, scope calls and constraints name them. */
export const modelRows = (rows?: ModelRow[]) =>
  new Map((rows ?? []).map((r) => [`${r.kind}:${r.id ?? r.title}`, r]));
/** What a model row is called: its own words, or its identifier made readable. */
export const rowName = (row: ModelRow) => row.headline ?? readableId(row.kind, row.title);
/** What a `kind:id` token names: a row's own words, "amount on Budget lines" for a field, or the
 * identifier made readable when the model has no such row. */
export function modelName(rowOf: Map<string, ModelRow>, name: string) {
  const token = modelToken(name);
  const row = rowOf.get(token.key);
  // A field names its collection briefly: the collection's title, or its identifier when the title is only that.
  const collection = row && !row.headline ? row.title : token.id.split(".")[0].replace(/_/g, " ");
  return {
    row,
    label: token.field
      ? `${token.field.replace(/_/g, " ")} on ${collection}`
      : row
        ? rowName(row)
        : readableId(token.kind, token.id),
    kind: token.field ? "field" : kindLabel(row?.kind ?? token.kind).toLowerCase(),
  };
}

/** A claim or source by slug or path, as a link to its record. */
export function ClaimName({
  k,
  slug,
  children,
}: {
  k: Pick<Names, "site" | "pathOf">;
  slug: string;
  children?: ReactNode;
}) {
  const path = k.pathOf(slug);
  const record = path && k.site.byPath.get(path);
  return record ? (
    <LeafLink record={record}>{children}</LeafLink>
  ) : (
    <span className={children ? undefined : "ak-key"}>{children ?? slug}</span>
  );
}

/** A model row a question or scope call names as `kind:id`, linked when the model has it. */
export function GateItem({ k, gate }: { k: Pick<Names, "rowOf">; gate: string }) {
  const { label, kind, row } = modelName(k.rowOf, gate);
  return (
    <LeafItem note={sentence(kind)}>
      {row ? <NodeLink node={row.ref as ViewNodeRef}>{label}</NodeLink> : <span>{label}</span>}
    </LeafItem>
  );
}

export const callState = (s: ScopeCall) =>
  s.decision ? "Decided" : s.contested ? "Contested" : s.conflicts.length ? "In conflict" : "Open";

/** A scope call by its question, opened on the Scope calls tab. */
export const CallItem = ({ call }: { call: ScopeCall }) => (
  <LeafItem note={callState(call)}>
    <PageLink view="ao-kb.decisions" params={{ tab: "scope", item: call.id }}>
      {call.q}
    </PageLink>
  </LeafItem>
);
