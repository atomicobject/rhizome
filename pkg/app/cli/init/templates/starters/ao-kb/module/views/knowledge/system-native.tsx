// Native graph System view (SPEC-0144 v5): visual workflow swimlanes, components by surface,
// behavior transitions, logical data model, and full model catalog from model/.
import { useMemo, useState } from "react";
import { Dash, Fact, Facts, NodeLink, Section, Segmented, usePageNavigation, useViewParams } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Incomplete, plural } from "./site/data.tsx";
import { AreaHeader, AreaTabs } from "./area-tabs.tsx";
import { Request } from "./request.tsx";
import { agentPrompt, isRestrictedSensitivityValue } from "./lib/modeling.ts";
import type {
  BehaviorSummary,
  BehaviorTransitionEdge,
  KbCheckRow,
  KbRecordBase,
  KbRuleRow,
  LogicalAttributeSummary,
  LogicalEntitySummary,
  NativeModelSnapshotResult,
  WorkflowHandoff,
  WorkflowStepSummary,
  WorkflowSwimlane,
} from "./lib/modeling.ts";
import "./system.css";

type NamedRecord = KbRecordBase & {
  name?: string | null;
  title?: string | null;
  headline?: string | null;
};

const NATIVE_SURFACE_LABELS: Record<string, string> = {
  web_ui: "Web UI",
  mcp_server: "MCP server",
  mcp_tool: "MCP tool",
  api: "API",
  cli: "CLI",
  sdk: "SDK",
  agent: "Agent",
  unassigned: "Other components",
};

function nativeSurfaceLabel(surface: string): string {
  if (NATIVE_SURFACE_LABELS[surface]) return NATIVE_SURFACE_LABELS[surface];
  const words = surface.replace(/[_-]+/g, " ").trim();
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : surface;
}

function formatMode(mode: string | null | undefined): string | null {
  const m = (mode ?? "").trim().toLowerCase().replace(/_/g, "-");
  return m || null;
}

function ruleToneClass(severity: string | null | undefined): string {
  const s = (severity ?? "").trim().toLowerCase();
  if (s === "critical" || s === "high" || s === "hard") return "sm-rule-chip sm-rule-risk";
  if (s === "medium") return "sm-rule-chip sm-rule-warn";
  return "sm-rule-chip";
}

function isPkRole(role: string | null | undefined): boolean {
  const r = (role ?? "").trim().toLowerCase();
  return r === "pk" || r === "primary" || r === "primary_key";
}

function isFkRole(attr: LogicalAttributeSummary): boolean {
  const r = (attr.keyRole ?? "").trim().toLowerCase();
  return r === "fk" || r === "foreign" || r === "foreign_key" || attr.referencesEntityIds.length > 0;
}

function isPassingCheck(check: KbCheckRow): boolean {
  const s = (check.evalStatus ?? "").trim().toLowerCase();
  return s === "passing" || s === "pass" || s === "passed" || s === "verified";
}

function isFailingOrStaleCheck(check: KbCheckRow): boolean {
  const s = (check.evalStatus ?? "").trim().toLowerCase();
  return s === "stale" || s === "failing" || s === "fail" || s === "failed" || s === "broken";
}

function labelForId(byId: Map<string, NamedRecord>, id: string): string {
  const rec = byId.get(id);
  return rec?.name || rec?.title || rec?.headline || id;
}

function NativeNodeLink({
  record,
  fallback,
  className = "link-title",
}: {
  record?: NamedRecord;
  fallback: string;
  className?: string;
}) {
  const text = record?.name || record?.title || record?.headline || fallback;
  if (record?.ref?.notePath && record.ref.kind) {
    return (
      <NodeLink node={record.ref as ViewNodeRef} className={className}>
        {text}
      </NodeLink>
    );
  }
  return <span className="ak-key">{text}</span>;
}

function RuleChip({
  rule,
  byId,
}: {
  rule: KbRuleRow | { aoId: string; missing: true } | string;
  byId: Map<string, NamedRecord>;
}) {
  if (typeof rule === "string") {
    const rec = byId.get(rule) as KbRuleRow | undefined;
    return (
      <span className={ruleToneClass(rec?.severity)}>
        <NativeNodeLink record={rec} fallback={rule} />
      </span>
    );
  }
  if ("missing" in rule) {
    return (
      <span className="sm-rule-chip">
        <span className="ak-key">{rule.aoId}</span>
      </span>
    );
  }
  return (
    <span className={ruleToneClass(rule.severity)}>
      <NativeNodeLink record={rule} fallback={String(rule.aoId ?? rule.id ?? "")} />
    </span>
  );
}

function HandoffConnector({
  handoff,
  byId,
}: {
  handoff: WorkflowHandoff;
  byId: Map<string, NamedRecord>;
}) {
  const parts: string[] = [];
  if (handoff.crossActor) {
    parts.push(`${handoff.fromActor || "Unassigned"} → ${handoff.toActor || "Unassigned"}`);
  }
  if (handoff.crossComponent) {
    const fromNames =
      handoff.fromHandlers.length > 0
        ? handoff.fromHandlers.map((id) => labelForId(byId, id)).join(", ")
        : "Unassigned";
    const toNames =
      handoff.toHandlers.length > 0
        ? handoff.toHandlers.map((id) => labelForId(byId, id)).join(", ")
        : "Unassigned";
    parts.push(`${fromNames} → ${toNames}`);
  }
  if (parts.length === 0) {
    parts.push(`${handoff.fromLane} → ${handoff.toLane}`);
  }
  return (
    <div className="sm-wf-handoff" role="note" aria-label={`Handoff: ${parts.join("; ")}`}>
      <span className="sm-wf-handoff-arrow" aria-hidden="true">
        ↓
      </span>
      <span className="sm-wf-handoff-label">Handoff</span>
      <span className="sm-wf-handoff-detail">{parts.join(" · ")}</span>
    </div>
  );
}

function WorkflowStepCard({
  step,
  index,
  byId,
}: {
  step: WorkflowStepSummary;
  index: number;
  byId: Map<string, NamedRecord>;
}) {
  const mode = formatMode(step.item.mode);
  const stepClass = [
    "sm-wf-step",
    step.contested ? "is-contested" : "",
    !step.grounded ? "is-ungrounded" : "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <div className={stepClass}>
      <span className="sm-wf-num" aria-label={`Step ${step.order ?? index + 1}`}>
        {step.order ?? index + 1}
      </span>
      <div className="sm-wf-step-body">
        <div className="sm-wf-step-head">
          <NativeNodeLink record={step.item} fallback={step.name} />
          {mode && <span className={`sm-pill sm-mode-${mode}`}>{mode}</span>}
          {step.status && <span className="ak-tag">{step.status}</span>}
          {step.contested && (
            <span className="ak-tag ak-tag-risk">
              Contested
              {step.challengingClaims.length > 1 ? ` (${step.challengingClaims.length})` : ""}
            </span>
          )}
          {!step.grounded && <span className="sm-pill sm-pill-muted">Ungrounded</span>}
          {isRestrictedSensitivityValue(step.item.sensitivity) && (
            <span className="ak-tag ak-tag-risk">{step.item.sensitivity}</span>
          )}
        </div>
        {(step.actor || step.handledByIds.length > 0) && (
          <div className="sm-wf-meta">
            {step.actor && (
              <span className="sm-badge">
                <span className="sm-badge-k">Actor</span> {step.actor}
              </span>
            )}
            {step.handledByIds.length > 0 && (
              <span className="sm-badge">
                <span className="sm-badge-k">Handler</span>{" "}
                {step.handledByIds.map((hid, i) => (
                  <span key={hid}>
                    {i > 0 && ", "}
                    <NativeNodeLink record={byId.get(hid)} fallback={hid} />
                  </span>
                ))}
              </span>
            )}
          </div>
        )}
        {step.rules.length > 0 && (
          <div className="sm-wf-rules" aria-label="Enforced rules">
            {step.rules.map((r, i) => (
              <RuleChip key={"missing" in r ? r.aoId : (r.aoId ?? r.id ?? i)} rule={r} byId={byId} />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

function WorkflowCard({
  workflow,
  byId,
}: {
  workflow: WorkflowSwimlane;
  byId: Map<string, NamedRecord>;
}) {
  const mode = formatMode(workflow.item.mode);
  const handoffByPair = new Map<string, WorkflowHandoff>(
    workflow.handoffs.map((h) => [`${h.fromStepId}->${h.toStepId}`, h]),
  );

  return (
    <article className="sm-wf-card" aria-label={workflow.name}>
      <header className="sm-wf-head">
        <div className="sm-wf-title">
          <NativeNodeLink record={workflow.item} fallback={workflow.name} />
          {mode && <span className={`sm-pill sm-mode-${mode}`}>{mode}</span>}
          {workflow.status && <span className="ak-tag">{workflow.status}</span>}
          {isRestrictedSensitivityValue(workflow.item.sensitivity) && (
            <span className="ak-tag ak-tag-risk">{workflow.item.sensitivity}</span>
          )}
        </div>
        <span className="sm-wf-counts">
          {plural(workflow.steps.length, "step")} · {plural(workflow.handoffs.length, "handoff")}
          {workflow.lanes.length > 1 ? ` · ${plural(workflow.lanes.length, "lane")}` : ""}
        </span>
      </header>
      {workflow.item.summary && <p className="sm-wf-summary">{workflow.item.summary}</p>}
      {workflow.rules.length > 0 && (
        <div className="sm-wf-rules" aria-label="Workflow rules">
          {workflow.rules.map((r, i) => (
            <RuleChip key={"missing" in r ? r.aoId : (r.aoId ?? r.id ?? i)} rule={r} byId={byId} />
          ))}
        </div>
      )}
      {workflow.steps.length > 0 ? (
        <ol className="sm-wf-steps">
          {workflow.steps.map((step, i) => {
            const next = workflow.steps[i + 1];
            const handoff = next ? handoffByPair.get(`${step.id}->${next.id}`) : undefined;
            return (
              <li key={step.id} className="sm-wf-step-item">
                <WorkflowStepCard step={step} index={i} byId={byId} />
                {handoff && <HandoffConnector handoff={handoff} byId={byId} />}
              </li>
            );
          })}
        </ol>
      ) : (
        <p className="ak-empty">No steps linked to this workflow yet.</p>
      )}
    </article>
  );
}

function BehaviorTransitionRow({
  edge,
  byId,
}: {
  edge: BehaviorTransitionEdge;
  byId: Map<string, NamedRecord>;
}) {
  const hasStates = edge.fromStateIds.length > 0 || edge.toStateIds.length > 0;
  const hasEventOrGuard = edge.eventIds.length > 0 || Boolean(edge.guard);

  return (
    <li className="sm-beh-edge">
      <div className="sm-beh-edge-head">
        <NativeNodeLink record={edge.transition} fallback={edge.name} />
        {edge.handledByIds.length > 0 && (
          <span className="sm-badge">
            <span className="sm-badge-k">Handler</span>{" "}
            {edge.handledByIds.map((hid, i) => (
              <span key={hid}>
                {i > 0 && ", "}
                <NativeNodeLink record={byId.get(hid)} fallback={hid} />
              </span>
            ))}
          </span>
        )}
      </div>
      {(hasStates || hasEventOrGuard) && (
        <div className="sm-beh-flow">
          <span className="sm-beh-state">
            {edge.fromStateIds.length > 0 ? (
              edge.fromStateIds.map((sid, i) => (
                <span key={sid}>
                  {i > 0 && ", "}
                  <NativeNodeLink record={byId.get(sid)} fallback={sid} />
                </span>
              ))
            ) : (
              <span className="sm-pill-muted">Any</span>
            )}
          </span>
          <span className="sm-beh-arrow">
            —[
            {edge.eventIds.length > 0 ? (
              edge.eventIds.map((eid, i) => (
                <span key={eid}>
                  {i > 0 && ", "}
                  <NativeNodeLink record={byId.get(eid)} fallback={eid} />
                </span>
              ))
            ) : (
              <span>{edge.transitionKind || "transition"}</span>
            )}
            {edge.guard && <span className="sm-beh-guard"> / {edge.guard}</span>}]→
          </span>
          <span className="sm-beh-state">
            {edge.toStateIds.length > 0 ? (
              edge.toStateIds.map((sid, i) => (
                <span key={sid}>
                  {i > 0 && ", "}
                  <NativeNodeLink record={byId.get(sid)} fallback={sid} />
                </span>
              ))
            ) : (
              <span className="sm-pill-muted">End</span>
            )}
          </span>
        </div>
      )}
      {edge.effect && <p className="sm-beh-effect">Effect: {edge.effect}</p>}
      {edge.enforcesIds.length > 0 && (
        <div className="sm-wf-rules" aria-label="Enforced rules">
          {edge.enforcesIds.map((rid) => (
            <RuleChip key={rid} rule={rid} byId={byId} />
          ))}
        </div>
      )}
    </li>
  );
}

function BehaviorCard({
  behavior,
  checks,
  byId,
}: {
  behavior: BehaviorSummary;
  checks: KbCheckRow[];
  byId: Map<string, NamedRecord>;
}) {
  const relatedChecks = useMemo(() => {
    const ids = new Set([behavior.id, ...behavior.transitions.map((t) => t.id)]);
    const seen = new Set<string>();
    const out: KbCheckRow[] = [];
    for (const c of [...behavior.proofs, ...checks]) {
      const cid = String(c.aoId ?? c.id ?? "");
      if (!cid || seen.has(cid)) continue;
      const targets = [...(c.subjectIds ?? []), ...(c.verifiesIds ?? [])];
      const matchesSpec =
        Boolean(c.formalSpecRef) && behavior.formalSpecRefs.includes(c.formalSpecRef ?? "");
      if (behavior.proofs.includes(c) || matchesSpec || targets.some((t) => ids.has(t))) {
        seen.add(cid);
        out.push(c);
      }
    }
    return out;
  }, [behavior, checks]);

  const passing = relatedChecks.filter(isPassingCheck).length;
  const staleOrFailing = relatedChecks.filter(isFailingOrStaleCheck).length;

  return (
    <article className="sm-beh-card" aria-label={behavior.name}>
      <header className="sm-wf-head">
        <div className="sm-wf-title">
          <NativeNodeLink record={behavior.item} fallback={behavior.name} />
          {behavior.status && <span className="ak-tag">{behavior.status}</span>}
          {relatedChecks.length > 0 && (
            <span className={staleOrFailing > 0 ? "ak-tag ak-tag-risk" : "sm-pill sm-pill-ok"}>
              {passing}/{relatedChecks.length} checks passing
            </span>
          )}
        </div>
        <span className="sm-wf-counts">{plural(behavior.transitions.length, "transition")}</span>
      </header>
      {behavior.lifecycleStates.length > 0 && (
        <div className="sm-beh-states">
          <span className="sm-badge-k">States</span>{" "}
          {behavior.lifecycleStates.map((st, i) => (
            <span key={st}>
              {i > 0 && " → "}
              <span className="sm-mono">{st}</span>
            </span>
          ))}
        </div>
      )}
      {behavior.transitions.length > 0 ? (
        <ul className="sm-beh-transitions">
          {behavior.transitions.map((edge) => (
            <BehaviorTransitionRow key={edge.id} edge={edge} byId={byId} />
          ))}
        </ul>
      ) : (
        <p className="ak-empty">No transitions attached to this behavior yet.</p>
      )}
    </article>
  );
}

function EntityCard({
  entity,
  hasCollision,
  byId,
}: {
  entity: LogicalEntitySummary;
  hasCollision: boolean;
  byId: Map<string, NamedRecord>;
}) {
  const sortedAttrs = useMemo(
    () =>
      [...entity.attributes].sort((a, b) => {
        const rank = (x: LogicalAttributeSummary) => (isPkRole(x.keyRole) ? 0 : isFkRole(x) ? 1 : 2);
        return rank(a) - rank(b) || a.name.localeCompare(b.name);
      }),
    [entity.attributes],
  );

  return (
    <article className="sm-er-card" aria-label={entity.name}>
      <header className="sm-er-head">
        <div className="sm-wf-title">
          <NativeNodeLink record={entity.record ?? undefined} fallback={entity.name} />
          {entity.canonicalKey && <span className="sm-mono">{entity.canonicalKey}</span>}
        </div>
        <div className="sm-er-flags">
          {hasCollision && <span className="ak-tag ak-tag-risk">DATA_MODEL_COLLISION</span>}
          {!entity.hasPrimaryKey && entity.attributes.length > 0 && (
            <span className="sm-pill sm-pill-muted">No PK</span>
          )}
        </div>
      </header>
      {sortedAttrs.length > 0 ? (
        <ul className="sm-er-attrs">
          {sortedAttrs.map((attr) => {
            const pk = isPkRole(attr.keyRole);
            const fk = isFkRole(attr);
            const meta = [
              attr.dataType,
              attr.cardinality,
              attr.nullable === false ? "not null" : null,
            ].filter(Boolean);
            return (
              <li key={attr.id} className="sm-er-attr">
                <div className="sm-er-attr-main">
                  {pk && <span className="sm-key-badge sm-key-pk">PK</span>}
                  {fk && <span className="sm-key-badge sm-key-fk">FK</span>}
                  <NativeNodeLink record={attr.attribute} fallback={attr.name} />
                  {attr.referencesEntityIds.length > 0 && (
                    <span className="sm-er-fk">
                      {" "}
                      →{" "}
                      {attr.referencesEntityIds.map((tid, i) => (
                        <span key={tid}>
                          {i > 0 && ", "}
                          <NativeNodeLink record={byId.get(tid)} fallback={tid} />
                        </span>
                      ))}
                    </span>
                  )}
                  {isRestrictedSensitivityValue(attr.sensitivity) && (
                    <span className="ak-tag ak-tag-risk">{attr.sensitivity}</span>
                  )}
                </div>
                {meta.length > 0 && <span className="sm-er-meta">{meta.join(" · ")}</span>}
              </li>
            );
          })}
        </ul>
      ) : (
        <p className="ak-empty">No attributes recorded yet.</p>
      )}
    </article>
  );
}

const NATIVE_CATALOG_KINDS = [
  { value: "", label: "All" },
  { value: "component", label: "Components" },
  { value: "workflow", label: "Workflows" },
  { value: "behavior", label: "Behaviors" },
  { value: "entity", label: "Entities" },
  { value: "rule", label: "Rules" },
  { value: "check", label: "Checks" },
];

export function NativeSystemBody({ native }: { native: NativeModelSnapshotResult }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const [kindFilter, setKindFilter] = useState("");
  const tab = params.tab === "overview" ? "overview" : "map";
  const open = (t: string) => setViewParams({ tab: t === "map" ? null : t });

  const systemMap = native.systemMap;
  const workflows = native.workflows?.workflows ?? [];
  const unassignedSteps = native.workflows?.unassignedSteps ?? [];
  const behaviors = native.behaviors;
  const logicalDataModel = native.logicalDataModel;

  const surfaceEntries = Object.entries(systemMap?.surfaceGroups ?? {}).sort(([a], [b]) =>
    a.localeCompare(b),
  );
  const totalRecords =
    native.items.length +
    native.rules.length +
    native.attributes.length +
    native.transitions.length +
    native.checks.length;
  const ungrounded = (native.thinIce?.findings ?? []).filter(
    (f) => f.code === "UNGROUNDED_DESIGN_NODE" || f.code === "UNGROUNDED_STEP",
  ).length;

  const unscopedTransitions = useMemo(
    () => (behaviors?.edges ?? []).filter((e) => e.behaviorIds.length === 0),
    [behaviors],
  );
  const orphanBehaviorNodes = useMemo(
    () => (behaviors?.nodes ?? []).filter((n) => !n.connected && n.kind !== "behavior"),
    [behaviors],
  );
  const showBehaviors =
    (behaviors?.behaviors.length ?? 0) > 0 ||
    (behaviors?.edges.length ?? 0) > 0 ||
    orphanBehaviorNodes.length > 0;

  const collisionRefs = useMemo(() => {
    const refs = new Set<string>();
    for (const f of logicalDataModel?.flags ?? []) {
      if (f.code !== "DATA_MODEL_COLLISION") continue;
      if (f.subjectRef) refs.add(f.subjectRef);
      for (const e of f.evidenceRefs) refs.add(e);
    }
    return refs;
  }, [logicalDataModel]);

  const catalogRows = useMemo(() => {
    const out: Array<{
      id: string;
      category: string;
      kindLabel: string;
      status: string | null;
      sensitivity: string | null;
      summary: string | null;
      record: NamedRecord;
    }> = [];
    for (const item of native.items) {
      const k = (item.kind ?? "item").toLowerCase();
      const cat =
        k === "step"
          ? "workflow"
          : k === "state" || k === "event" || k === "command" || k === "policy"
            ? "behavior"
            : k === "contract"
              ? "component"
              : k;
      out.push({
        id: String(item.aoId ?? item.id ?? ""),
        category: cat,
        kindLabel: item.surfaceKind ? `${k} · ${nativeSurfaceLabel(item.surfaceKind)}` : k,
        status: item.status ?? null,
        sensitivity: item.sensitivity ?? null,
        summary: item.summary ?? null,
        record: item,
      });
    }
    for (const rule of native.rules) {
      out.push({
        id: String(rule.aoId ?? rule.id ?? ""),
        category: "rule",
        kindLabel: rule.ruleKind ?? "rule",
        status: rule.severity ?? rule.confirmationStatus ?? null,
        sensitivity: rule.sensitivity ?? null,
        summary: rule.condition ?? rule.action ?? null,
        record: rule,
      });
    }
    for (const check of native.checks) {
      out.push({
        id: String(check.aoId ?? check.id ?? ""),
        category: "check",
        kindLabel: check.checkKind ?? "check",
        status: check.evalStatus ?? null,
        sensitivity: check.sensitivity ?? null,
        summary: check.method ?? check.targetBar ?? null,
        record: check,
      });
    }
    return out.sort((a, b) => a.category.localeCompare(b.category) || a.id.localeCompare(b.id));
  }, [native.items, native.rules, native.checks]);

  const filteredCatalog = kindFilter
    ? catalogRows.filter((r) => r.category === kindFilter)
    : catalogRows;

  return (
    <>
      <AreaHeader title="System">
        The graph model: workflows, components, behaviors, data model, rules, and checks from
        model/.
      </AreaHeader>
      {native.truncated && <Incomplete site={{ incomplete: native.incomplete }} />}
      <Facts>
        <Fact value={totalRecords}>model records</Fact>
        {workflows.length > 0 && <Fact value={workflows.length}>workflows</Fact>}
        <Fact value={systemMap?.components.length ?? 0}>components</Fact>
        <Fact value={native.rules.length}>rules</Fact>
        <Fact value={native.checks.length}>checks</Fact>
        <Fact value={ungrounded} tone={ungrounded ? "risk" : undefined}>
          ungrounded nodes
        </Fact>
      </Facts>
      <AreaTabs
        label="System perspective"
        value={tab}
        onChange={open}
        options={[
          { value: "map", label: "Map" },
          { value: "overview", label: "Overview", count: catalogRows.length },
        ]}
      />
      {tab === "map" ? (
        <>
          {(workflows.length > 0 || unassignedSteps.length > 0) && (
            <Section
              title="Workflows"
              count={workflows.length}
              caption="Ordered steps, actors, handlers, enforced rules, and handoffs authored in model/."
            >
              {() => (
                <div className="sm-wf-list">
                  {workflows.map((wf) => (
                    <WorkflowCard key={wf.id} workflow={wf} byId={native.byId} />
                  ))}
                  {unassignedSteps.length > 0 && (
                    <article className="sm-wf-card" aria-label="Unassigned workflow steps">
                      <header className="sm-wf-head">
                        <div className="sm-wf-title">Unassigned steps</div>
                        <span className="sm-wf-counts">
                          {plural(unassignedSteps.length, "step")}
                        </span>
                      </header>
                      <ol className="sm-wf-steps">
                        {unassignedSteps.map((step, i) => (
                          <li key={step.id} className="sm-wf-step-item">
                            <WorkflowStepCard step={step} index={i} byId={native.byId} />
                          </li>
                        ))}
                      </ol>
                    </article>
                  )}
                </div>
              )}
            </Section>
          )}
          <Section
            title="Components by surface"
            count={systemMap?.components.length ?? 0}
            caption="Grouped by surfaceKind from model/ records. Select any record to open it."
            controls={
              <Request
                label="Model a component"
                text={agentPrompt(
                  native.isNative,
                  "/ao-kb:system-model add a component to the product model.",
                  "Using the ao-kb skill (references/model.md), propose a new KbItem component, its enforced KbRules, and verifying KbChecks in model/. Write nothing until I confirm.",
                )}
              />
            }
            empty={
              surfaceEntries.length ? undefined : "No components recorded under model/ yet."
            }
          >
            {() => (
              <div className="sm-table-scroll">
                <table className="sm-table">
                  <thead>
                    <tr>
                      <th>Surface</th>
                      <th>Component</th>
                      <th>Enforces</th>
                      <th>Checks</th>
                      <th>Status</th>
                    </tr>
                  </thead>
                  <tbody>
                    {surfaceEntries.flatMap(([surface, comps]) =>
                      comps.map((comp) => (
                        <tr key={comp.id}>
                          <td>{nativeSurfaceLabel(surface)}</td>
                          <td>
                            <NativeNodeLink record={comp.item} fallback={comp.name} />
                            {isRestrictedSensitivityValue(comp.item.sensitivity) && (
                              <>
                                {" "}
                                <span className="ak-tag ak-tag-risk">{comp.item.sensitivity}</span>
                              </>
                            )}
                          </td>
                          <td>
                            {comp.enforcedRules.length ? (
                              comp.enforcedRules.map((r, i) => {
                                const rec = "missing" in r ? undefined : r;
                                return (
                                  <span key={r.aoId ?? i}>
                                    {i > 0 && ", "}
                                    <NativeNodeLink record={rec} fallback={r.aoId ?? ""} />
                                  </span>
                                );
                              })
                            ) : (
                              <Dash />
                            )}
                          </td>
                          <td>
                            {comp.checks.length ? (
                              `${comp.passingCheckCount} / ${comp.checks.length} passing`
                            ) : (
                              <Dash />
                            )}
                          </td>
                          <td>{comp.status ?? <Dash />}</td>
                        </tr>
                      )),
                    )}
                  </tbody>
                </table>
              </div>
            )}
          </Section>
          {showBehaviors && behaviors && (
            <Section
              title="Behaviors & transitions"
              count={behaviors.edges.length}
              caption="State transitions, guards, enforced rules, and formal verification status from model/."
            >
              {() => (
                <div className="sm-beh-list">
                  {behaviors.behaviors.map((b) => (
                    <BehaviorCard
                      key={b.id}
                      behavior={b}
                      checks={native.checks}
                      byId={native.byId}
                    />
                  ))}
                  {unscopedTransitions.length > 0 && (
                    <article className="sm-beh-card" aria-label="Other transitions">
                      <header className="sm-wf-head">
                        <div className="sm-wf-title">Other transitions</div>
                        <span className="sm-wf-counts">
                          {plural(unscopedTransitions.length, "transition")}
                        </span>
                      </header>
                      <ul className="sm-beh-transitions">
                        {unscopedTransitions.map((edge) => (
                          <BehaviorTransitionRow key={edge.id} edge={edge} byId={native.byId} />
                        ))}
                      </ul>
                    </article>
                  )}
                  {orphanBehaviorNodes.length > 0 && (
                    <div className="sm-beh-orphans" role="note" aria-label="Orphan behavior nodes">
                      <span className="ak-tag ak-tag-risk">
                        Orphan states & nodes ({orphanBehaviorNodes.length})
                      </span>
                      <ul className="sm-chips">
                        {orphanBehaviorNodes.map((node) => (
                          <li key={node.id}>
                            <NativeNodeLink record={node.item} fallback={node.name} />{" "}
                            <span className="sm-pill-muted">({node.kind})</span>
                          </li>
                        ))}
                      </ul>
                    </div>
                  )}
                </div>
              )}
            </Section>
          )}
          {logicalDataModel && logicalDataModel.entities.length > 0 && (
            <Section
              title="Logical data model"
              count={logicalDataModel.entities.length}
              caption="Entities, primary keys, foreign-key references, and attributes from model/."
            >
              {() => (
                <div className="sm-er-grid">
                  {logicalDataModel.entities.map((entity) => {
                    const hasCollision =
                      collisionRefs.has(entity.id) ||
                      entity.attributes.some((a) => collisionRefs.has(a.id));
                    return (
                      <EntityCard
                        key={entity.id}
                        entity={entity}
                        hasCollision={hasCollision}
                        byId={native.byId}
                      />
                    );
                  })}
                </div>
              )}
            </Section>
          )}
        </>
      ) : (
        <Section
          title="Model catalog"
          count={filteredCatalog.length}
          caption="All graph records in model/, filterable by kind."
          controls={
            <Segmented
              label="Record kind"
              value={kindFilter}
              onChange={setKindFilter}
              options={NATIVE_CATALOG_KINDS}
            />
          }
          empty={filteredCatalog.length ? undefined : "No records match this kind filter."}
        >
          {() => (
            <div className="sm-table-scroll">
              <table className="sm-table">
                <thead>
                  <tr>
                    <th>Record</th>
                    <th>Kind</th>
                    <th>Status</th>
                    <th>Summary</th>
                  </tr>
                </thead>
                <tbody>
                  {filteredCatalog.map((row) => (
                    <tr key={`${row.category}:${row.id}`}>
                      <td>
                        <NativeNodeLink record={row.record} fallback={row.id} />
                        {isRestrictedSensitivityValue(row.sensitivity) && (
                          <>
                            {" "}
                            <span className="ak-tag ak-tag-risk">{row.sensitivity}</span>
                          </>
                        )}
                      </td>
                      <td>
                        <span className="ak-tag">{row.kindLabel}</span>
                      </td>
                      <td>{row.status ?? <Dash />}</td>
                      <td>{row.summary ?? <Dash />}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Section>
      )}
    </>
  );
}
