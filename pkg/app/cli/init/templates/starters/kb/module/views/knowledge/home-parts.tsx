// Orientation rows Home and System share: a two-line row (title linking to its record, then a
// quiet facts line), the facts for a workflow or a component, and the grey open-risk count.
// Counts come from lib/records.ts so they match the record pages.
import type { ReactNode } from "react";
import { NodeLink } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { plural } from "./lib/labels.ts";
import { openRisksFor, stepsHandledBy, workflowScope } from "./lib/records.ts";
import type { Snapshot } from "./lib/records.ts";
import type { KbItemRow, KbRecordBase, WorkflowSwimlane } from "./lib/modeling.ts";
import "./home.css";

const norm = (v: string | null | undefined) => (v ?? "").trim().toLowerCase().replace(/_/g, "-");
/** "To-be", "As-is", or nothing. */
export const modeLabel = (mode: string | null | undefined) => {
  const m = norm(mode);
  return m ? m.charAt(0).toUpperCase() + m.slice(1) : "";
};
/** Statuses worth showing: everything but the ordinary running state. */
export const exceptionStatus = (status: string | null | undefined) => {
  const s = norm(status);
  return s && s !== "active" ? s.replace(/-/g, " ") : "";
};
export const isRetired = (status: string | null | undefined) =>
  ["deprecated", "retired", "removed", "archived"].includes(norm(status));

/** A record name up to its first parenthesis: "Billing Account (Tenant Boundary)" -> "Billing Account". */
export const shortName = (name: string) => name.split(" (")[0].trim() || name;

export function RecordLink({ record, children }: { record: KbRecordBase; children: ReactNode }) {
  return record.ref?.notePath && record.ref.kind ? (
    <NodeLink node={record.ref as ViewNodeRef} className="link-title">
      {children}
    </NodeLink>
  ) : (
    <span>{children}</span>
  );
}

/** Grey "N open risks" with a small red dot; nothing at zero. */
export const riskCount = (n: number) => (n ? <span className="kb-risks">{plural(n, "open risk")}</span> : "");

/** Facts joined by middots, skipping empty ones, the first one capitalised. */
export function Meta({ parts }: { parts: ReactNode[] }) {
  const shown = parts
    .filter((p) => p !== "" && p !== null && p !== undefined && p !== false)
    .map((p, i) => (i === 0 && typeof p === "string" ? p.charAt(0).toUpperCase() + p.slice(1) : p));
  return (
    <span className="kb-orow-meta">
      {shown.map((p, i) => (
        <span key={i}>
          {i > 0 && " · "}
          {p}
        </span>
      ))}
    </span>
  );
}

/** A two-line row: the title, then its facts. */
export function OrientRow({
  record,
  title,
  meta,
  muted,
}: {
  record: KbRecordBase;
  title: string;
  meta: ReactNode[];
  muted?: boolean;
}) {
  return (
    <li className={`kb-orow${muted ? " is-muted" : ""}`}>
      <span className="kb-orow-title">
        <RecordLink record={record}>{title}</RecordLink>
      </span>
      <Meta parts={meta} />
    </li>
  );
}

export function WorkflowRow({ snap, wf }: { snap: Snapshot; wf: WorkflowSwimlane }) {
  return (
    <OrientRow
      record={wf.item}
      title={wf.name}
      meta={[
        modeLabel(wf.item.mode),
        exceptionStatus(wf.status),
        wf.steps.length ? plural(wf.steps.length, "step") : "",
        riskCount(openRisksFor(snap, workflowScope(wf)).length),
      ]}
    />
  );
}

/** Steps a component handles across every workflow. */
export const stepCount = (snap: Snapshot, id: string) =>
  stepsHandledBy(snap, id).reduce((n, g) => n + g.steps.length, 0);

/** A component's exceptions: to-be mode, then a status other than active. */
export const componentFacts = (item: KbItemRow) => [
  norm(item.mode) === "to-be" ? modeLabel(item.mode) : "",
  exceptionStatus(item.status),
];
