// Invariant coverage tab for Curation (SPEC-0144 v5): deterministic cross-surface
// coverage matrix computed from authored KbRule, KbItem(kind: component), KbTransition,
// KbCheck, and KbClaim records. Read-only; every gap offers a Request to send to chat.
import { useEffect } from "react";
import { NodeLink, Section, sectionStatus, useMarkReady } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Incomplete } from "./site/data.tsx";
import { Request } from "./request.tsx";
import { agentPrompt, useInvariantCoverage } from "./lib/modeling.ts";
import type {
  InvariantCoverageData,
  InvariantCoverageRow,
  KbClaimRow,
  KbItemRow,
  KbRecordBase,
  KbTransitionRow,
} from "./lib/modeling.ts";
import "./knowledge.css";
import "./areas.css";
import "./curation.css";
import "./system.css";

const SURFACE_LABELS: Record<string, string> = {
  behavior: "Behavior (transitions)",
  web_ui: "Web UI",
  mcp_server: "MCP server",
  mcp_tool: "MCP tool",
  api: "API",
  cli: "CLI",
  sdk: "SDK",
};

function surfaceLabel(surface: string): string {
  if (SURFACE_LABELS[surface]) return SURFACE_LABELS[surface];
  const words = surface.replace(/[_-]+/g, " ").trim();
  return words ? words.charAt(0).toUpperCase() + words.slice(1) : surface;
}

function recordId(record: KbRecordBase): string {
  return String(record.aoId ?? record.id ?? record.ref?.notePath ?? "");
}

function recordLabel(record: KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null }): string {
  return (record.name || record.title || record.headline || recordId(record)) as string;
}

function isRiskSeverity(severity: string | null | undefined): boolean {
  const s = (severity ?? "").trim().toLowerCase();
  return s === "critical" || s === "high" || s === "hard";
}

function RecordLink({
  record,
  label,
}: {
  record: KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null };
  label?: string;
}) {
  const text = label ?? recordLabel(record);
  const ref = record.ref;
  if (ref && ref.notePath && ref.kind) {
    return (
      <NodeLink node={ref as ViewNodeRef} className="link-title">
        {text}
      </NodeLink>
    );
  }
  return <span className="ak-key">{text}</span>;
}

function coverageRequest(row: InvariantCoverageRow, isNative: boolean): string {
  const ruleLabel = row.title && row.title !== row.ruleId ? `${row.ruleId} (${row.title})` : row.ruleId;
  const asks: string[] = [];
  if (row.violatingClaims.length > 0) {
    const claims = row.violatingClaims.map((c) => recordId(c)).filter(Boolean);
    asks.push(`resolve active violation(s) (${claims.join(", ")})`);
  }
  if (row.missingSurfaces.length > 0) {
    asks.push(`add active enforcement on missing surface(s): ${row.missingSurfaces.join(", ")}`);
  } else if (row.coverageStatus === "planned_only") {
    asks.push("promote planned enforcement to active production enforcement");
  } else if (row.coverageStatus === "uncovered") {
    asks.push("add enforcement for this rule");
  }
  if (row.unverifiedByChecks) {
    asks.push("add a passing verification check");
  }
  const summary = asks.length > 0 ? asks.join(" and ") : "close the coverage gap";
  return agentPrompt(
    isNative,
    `/ao-kb:curate Invariant coverage gap for rule ${ruleLabel}: please propose how to ${summary}. Write nothing until I confirm.`,
    `Using the ao-kb skill, resolve the invariant coverage gap for rule ${ruleLabel}: propose how to ${summary}, citing the exact model/ records. Write nothing until I confirm.`,
  );
}

function CoverageCell({
  row,
  surface,
}: {
  row: InvariantCoverageRow;
  surface: string;
}) {
  const cell = row.surfaces[surface];
  if (cell?.covered) {
    const componentsById = new Map<string, KbItemRow>(
      row.enforcingComponents.map((c) => [recordId(c), c]),
    );
    const transitionsById = new Map<string, KbTransitionRow>(
      row.enforcingTransitions.map((t) => [recordId(t), t]),
    );
    const claimsById = new Map<string, KbClaimRow>(
      row.enforcingClaims.map((c) => [recordId(c), c]),
    );

    const targets: Array<
      KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null }
    > = [];
    const seen = new Set<string>();
    const pushUnique = (
      id: string,
      rec:
        | (KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null })
        | undefined,
    ) => {
      if (!rec || seen.has(id)) return;
      seen.add(id);
      targets.push(rec);
    };

    if (surface === "behavior") {
      for (const tid of cell.transitionIds) pushUnique(tid, transitionsById.get(tid));
    } else {
      for (const cid of cell.componentIds) pushUnique(cid, componentsById.get(cid));
      for (const tid of cell.transitionIds) pushUnique(tid, transitionsById.get(tid));
      if (targets.length === 0) {
        for (const clmId of cell.claimIds) pushUnique(clmId, claimsById.get(clmId));
      }
    }

    if (targets.length > 0) {
      return (
        <td>
          {targets.map((target, index) => (
            <span key={recordId(target) || index}>
              {index > 0 && ", "}
              <RecordLink record={target} />
            </span>
          ))}
        </td>
      );
    }
    return <td>Covered</td>;
  }

  if (cell?.plannedComponentIds?.length) {
    const componentsById = new Map<string, KbItemRow>(
      [...row.enforcingComponents, ...(row.plannedEnforcers ?? [])].map((c) => [recordId(c), c]),
    );
    const plannedTargets = cell.plannedComponentIds
      .map((cid) => componentsById.get(cid))
      .filter((c): c is KbItemRow => Boolean(c));
    return (
      <td>
        <span className="ak-risk text-risk">Planned only</span>
        {plannedTargets.length > 0 && (
          <span className="ak-meta">
            {" "}
            (
            {plannedTargets.map((target, index) => (
              <span key={recordId(target) || index}>
                {index > 0 && ", "}
                <RecordLink record={target} />
              </span>
            ))}
            )
          </span>
        )}
      </td>
    );
  }

  if (row.requiredSurfaces.includes(surface)) {
    return (
      <td>
        <span className="ak-risk text-risk">Uncovered</span>
      </td>
    );
  }

  return (
    <td>
      <span className="ak-footnote">
        <span aria-hidden="true">—</span>
        <span className="sr-only">Not applicable</span>
      </span>
    </td>
  );
}

function CoverageTable({ matrix, isNative }: { matrix: InvariantCoverageData; isNative: boolean }) {
  const showActions = matrix.rows.some((row) => row.coverageStatus !== "covered");
  return (
    <div className="sm-table-scroll">
      <table className="sm-table">
        <thead>
          <tr>
            <th scope="col">Rule</th>
            {matrix.surfaces.map((surface) => (
              <th key={surface} scope="col">
                {surfaceLabel(surface)}
              </th>
            ))}
            {showActions && <th scope="col">Action</th>}
          </tr>
        </thead>
        <tbody>
          {matrix.rows.map((row) => {
            const surfacesUndeclared = !(row.rule.appliesToSurfaceKinds?.length);
            return (
              <tr key={row.ruleId}>
                <th
                  scope="row"
                  style={{
                    whiteSpace: "normal",
                    fontSize: "13px",
                    fontWeight: 400,
                    color: "var(--text)",
                    borderBottom: "1px solid var(--border-faint)",
                    verticalAlign: "top",
                  }}
                >
                  <div className="ak-mrow-head">
                    <RecordLink record={row.rule} label={row.title || row.ruleId} />
                    {row.severity && (
                      <span
                        className={
                          isRiskSeverity(row.severity) ? "ak-tag ak-tag-risk" : "ak-tag"
                        }
                      >
                        {row.severity}
                      </span>
                    )}
                    {row.violatingClaims.length > 0 && (
                      <span className="ak-tag ak-tag-risk">Violated</span>
                    )}
                    {row.coverageStatus === "planned_only" && (
                      <span className="ak-tag ak-tag-risk">Planned only</span>
                    )}
                    {row.unverifiedByChecks && (
                      <span className="ak-tag">No passing check</span>
                    )}
                  </div>
                  {row.violatingClaims.length > 0 && (
                    <span className="ak-meta">
                      Violated by:{" "}
                      {row.violatingClaims.map((claim, index) => (
                        <span key={recordId(claim) || index}>
                          {index > 0 && ", "}
                          <RecordLink record={claim} />
                        </span>
                      ))}
                    </span>
                  )}
                  {surfacesUndeclared && (
                    <span className="ak-meta">Surfaces not declared — all assumed.</span>
                  )}
                </th>
                {matrix.surfaces.map((surface) => (
                  <CoverageCell key={surface} row={row} surface={surface} />
                ))}
                {showActions && (
                  <td>
                    {row.coverageStatus !== "covered" && (
                      <Request label="Request coverage" text={coverageRequest(row, isNative)} />
                    )}
                  </td>
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

export function CoverageTab() {
  const coverage = useInvariantCoverage();
  const markReady = useMarkReady();
  useEffect(() => {
    if (!coverage.loading) markReady();
  }, [coverage.loading, markReady]);

  return (
    <main className="ak-page ak-site akc-tab">
      {coverage.truncated && <Incomplete site={{ incomplete: coverage.incomplete }} />}
      <Section
        title="Invariant coverage"
        count={coverage.data ? coverage.data.rows.length : undefined}
        caption="Computed from authored rules, components, transitions and checks."
        status={sectionStatus(coverage.query)}
        what="invariant coverage"
        empty={
          coverage.data && !coverage.hasRules
            ? "No rules recorded under model/."
            : undefined
        }
      >
        {() => coverage.data && <CoverageTable matrix={coverage.data} isNative={coverage.isNative} />}
      </Section>
    </main>
  );
}
