// Small pieces the Briefing and Overview blocks share: running-text labels,
// the block frame and its loading body, and the "+N more" toggle.
import { MoreToggle, Section as Block, SectionBody as BlockBody, typeLabel } from "@rhizome/kit";
import type { ReactNode } from "react";

import type { GroupModelState } from "./load.ts";
import type { BlockStatus } from "./scope-load.ts";
import { fieldLabel, memberLabel, type GroupModel, type GroupRecord } from "./model.ts";

/** A label lowercased for running text, unless it starts with an acronym. */
export const lower = (label: string) =>
  /^[A-Z][a-z]/.test(label) ? label.charAt(0).toLowerCase() + label.slice(1) : label;

export const plural = (count: number, one: string, many: string) => (count === 1 ? one : many);

/** What a scope block says instead of counts while the index rebuilds. */
export const Rebuilding = () => (
  <p className="gv-quiet" role="status">
    The index is rebuilding; counts appear when it finishes.
  </p>
);

export const memberOf = (model: GroupModel, name: string) => model.memberIndex.get(name);

/** A record's type label: its concrete type's, else its member's. */
export function typeLabelOf(model: GroupModel, record: GroupRecord) {
  const labels = model.typeLabels.get(record.type);

  if (labels) return typeLabel(labels, { count: 1 });
  const member = memberOf(model, record.member);

  return member ? memberLabel(model, member, { count: 1 }) : fieldLabel(record.type);
}

/** A note type's label outside the records, or "untyped note". */
export function outsideLabel(model: GroupModel, type: string | null, count: number) {
  if (type === null) return plural(count, "untyped note", "untyped notes");
  const labels = model.typeLabels.get(type);

  return lower(labels ? typeLabel(labels, { count }) : fieldLabel(type));
}

const STAMPED = /^\d{4}-\d{2}-\d{2}(?:[-_T]\d{2}[-:]?\d{2})?[-_ ]+(?=\S)/;

/** "2026-09-05-11-42-starter-skill-consolidation" reads "Starter skill consolidation"; other titles stay. */
export function readableTitle(title: string) {
  if (!STAMPED.test(title)) return null;
  const rest = title.replace(STAMPED, "").replace(/\.md$/i, "").replace(/[-_]+/g, " ").trim();

  return rest ? rest.charAt(0).toUpperCase() + rest.slice(1) : null;
}

// Blocks, their loading and failure bodies, and "+N more" are the kit's page
// primitives; the names stay for the views written against them.
export { Block, BlockBody, MoreToggle };

function modelStatus(state: GroupModelState): BlockStatus {
  if (state.status === "ready") return { status: "ready" };

  if (state.status === "error") return { status: "error", error: state.error, retry: state.retry };

  if (state.status === "missing")
    return { status: "error", error: new Error("No such display group"), retry: () => {} };

  return { status: "loading" };
}

/** A block over the group model: its heading at once, its body once the records load. */
export function ModelBlock({
  state,
  title,
  what,
  children,
}: {
  state: GroupModelState;
  title: string;
  what: string;
  children: (model: GroupModel) => ReactNode;
}) {
  if (state.status === "ready") return children(state.model);

  return (
    <Block title={title}>
      <BlockBody status={modelStatus(state)} what={what}>
        {() => null}
      </BlockBody>
    </Block>
  );
}
