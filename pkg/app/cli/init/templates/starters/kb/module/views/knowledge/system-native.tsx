// System: how the product is put together. The Map tab orients and links: components grouped by
// surface, workflows, data entities, and a one-line rules summary. Depth lives on each record's
// page.
import { useMemo } from "react";
import { Section } from "@rhizome/kit";
import { Incomplete, ListLink } from "./site/data.tsx";
import { AreaHeader } from "./area-tabs.tsx";
import { ChatTray } from "./chat-action.tsx";
import { plural, surfaceLabel } from "./lib/labels.ts";
import type { KbRecordBase, NativeModelSnapshotResult, SystemComponentSummary } from "./lib/modeling.ts";
import { openRisksFor, ruleGaps, rulesWithFailingCheck } from "./lib/records.ts";
import {
  Meta,
  OrientRow,
  RecordLink,
  riskCount,
  WorkflowRow,
  componentFacts,
  isRetired,
  shortName,
} from "./home-parts.tsx";
import "./system.css";

/** Surfaces outside the product (mail, spreadsheets, manual work) share one group. */
const OUTSIDE = new Set(["email", "manual", "spreadsheet", "external", "saas", "desktop"]);
const groupOf = (surface: string) => (OUTSIDE.has(surface) ? "Outside tools" : surfaceLabel(surface));

function Components({ native }: { native: NativeModelSnapshotResult }) {
  const groups = useMemo(() => {
    const out = new Map<string, SystemComponentSummary[]>();
    for (const c of native.systemMap?.components ?? []) {
      const g = groupOf(c.surfaceKind || "unassigned");
      out.set(g, [...(out.get(g) ?? []), c]);
    }
    return [...out].sort(([a, x], [b, y]) => y.length - x.length || a.localeCompare(b));
  }, [native.systemMap]);
  if (!groups.length) return null;
  return (
    <Section
      title="Components"
      count={native.systemMap?.components.length}
      caption="Grouped by where each one runs."
    >
      {() => (
        <div className="sys-groups">
          {groups.map(([label, comps]) => (
            <section key={label} className="sys-group" aria-label={label}>
              <h3>
                {label} <span className="sys-count">{comps.length}</span>
              </h3>
              <ul>
                {comps.map((c) => (
                  <li key={c.id} className={isRetired(c.status) ? "is-muted" : undefined}>
                    <RecordLink record={c.item}>{shortName(c.name)}</RecordLink>
                    <Meta
                      parts={[
                        ...componentFacts(c.item),
                        riskCount(openRisksFor(native, c.id).length),
                      ]}
                    />
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
    </Section>
  );
}

function NameList({ title, records }: { title: string; records: { id: string; name: string; record: KbRecordBase }[] }) {
  if (!records.length) return null;
  return (
    <Section title={title} count={records.length}>
      {() => (
        <ul className="sys-names">
          {records.map((r) => (
            <li key={r.id}>
              <RecordLink record={r.record}>{shortName(r.name)}</RecordLink>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}

function MapTab({ native }: { native: NativeModelSnapshotResult }) {
  const workflows = native.workflows?.workflows ?? [];
  const entities = (native.logicalDataModel?.entities ?? []).flatMap((e) =>
    e.record ? [{ id: e.id, name: e.name, record: e.record }] : [],
  );
  const behaviors = (native.behaviors?.behaviors ?? []).map((b) => ({ id: b.id, name: b.name, record: b.item }));
  const gaps = ruleGaps(native).length;
  const failing = rulesWithFailingCheck(native).length;
  return (
    <>
      <Components native={native} />
      {workflows.length > 0 && (
        <Section title="Workflows" count={workflows.length}>
          {() => (
            <ul className="kb-orows sys-workflows">
              {workflows.map((wf) => (
                <WorkflowRow key={wf.id} snap={native} wf={wf} />
              ))}
            </ul>
          )}
        </Section>
      )}
      <NameList title="Data" records={entities} />
      <NameList title="Behaviors" records={behaviors} />
      {native.rules.length > 0 && (
        <Section title="Rules">
          {() => (
            <p className="sys-rules">
              {plural(native.rules.length, "rule")}
              {gaps > 0 && (
                <>
                  {" · "}
                  <ListLink view="kb.review" params={{ tab: "coverage" }}>
                    {gaps} with gaps
                  </ListLink>
                </>
              )}
              {failing > 0 && <> · {failing} with a failing check</>}
            </p>
          )}
        </Section>
      )}
    </>
  );
}

export function NativeSystemBody({ native }: { native: NativeModelSnapshotResult }) {
  // An authored summary on the system's root record, when the model has one.
  const root = native.items.find((i) => ["system", "product"].includes((i.kind ?? "").toLowerCase()) && i.summary);
  return (
    <>
      <AreaHeader title="System">How the product is put together: surfaces, workflows, data, and rules.</AreaHeader>
      {root?.summary && <p className="sys-summary">{root.summary}</p>}
      {native.truncated && <Incomplete site={{ incomplete: native.incomplete }} />}
      <MapTab native={native} />
      <ChatTray />
    </>
  );
}
