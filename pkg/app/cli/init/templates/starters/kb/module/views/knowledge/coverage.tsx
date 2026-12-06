// Invariant coverage tab for Curation (SPEC-0144 v5): deterministic cross-surface
// coverage matrix computed from authored KbRule, KbItem(kind: component), KbTransition,
// KbCheck, and KbClaim records. Read-only; every gap offers a chat action.
import { useEffect } from "react";
import { NodeLink, Section, sectionStatus, useMarkReady } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Incomplete } from "./site/data.tsx";
import { ChatAction, SeverityMark } from "./chat-action.tsx";
import { plural, surfaceLabel } from "./lib/labels.ts";
import { useInvariantCoverage } from "./lib/modeling.ts";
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

/** A column heading; behavior coverage comes from transitions. */
const columnLabel = (surface: string) => (surface === "behavior" ? "Transitions" : surfaceLabel(surface));

function recordId(record: KbRecordBase): string {
  return String(record.kbId ?? record.id ?? record.ref?.notePath ?? "");
}

function recordLabel(record: KbRecordBase & { name?: string | null; title?: string | null; headline?: string | null }): string {
  return (record.name || record.title || record.headline || recordId(record)) as string;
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

function coverageRequest(row: InvariantCoverageRow): string {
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
  return `Using the kb skill (references/challenge.md), resolve the invariant coverage gap for rule ${ruleLabel}: propose how to ${summary}, citing the exact model/ records. Write nothing until I confirm.`;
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
      const names = cell.transitionIds.map((tid) => transitionsById.get(tid)).filter(Boolean).map((t) => recordLabel(t!));
      return (
        <td title={names.join("\n")} style={{ whiteSpace: "nowrap" }}>
          {plural(cell.transitionIds.length, "transition")}
        </td>
      );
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
        <span className="ak-risk text-risk">Planned</span>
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
        <span className="ak-risk text-risk">Missing</span>
      </td>
    );
  }

  return (
    <td>
      <span className="sr-only">Not applicable</span>
    </td>
  );
}

function CoverageTable({ matrix }: { matrix: InvariantCoverageData }) {
  const showActions = matrix.rows.some((row) => row.coverageStatus !== "covered");
  // Only surfaces some rule applies to, or that something enforces, get a column.
  const surfaces = matrix.surfaces.filter((s) =>
    matrix.rows.some(
      (r) => r.requiredSurfaces.includes(s) || r.surfaces[s]?.covered || r.surfaces[s]?.plannedComponentIds?.length,
    ),
  );
  return (
    <div className="sm-table-scroll">
      <table className="sm-table">
        <thead>
          <tr>
            <th scope="col">Rule</th>
            {surfaces.map((surface) => (
              <th key={surface} scope="col">
                {columnLabel(surface)}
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
                    minWidth: 240,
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
                  </div>
                  <span className="akc-meta">
                    <SeverityMark value={row.severity} />
                    {row.unverifiedByChecks && <span>No passing check</span>}
                  </span>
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
                    <span className="ak-meta">Surfaces not declared, so all are assumed.</span>
                  )}
                </th>
                {surfaces.map((surface) => (
                  <CoverageCell key={surface} row={row} surface={surface} />
                ))}
                {showActions && (
                  <td>
                    {row.coverageStatus !== "covered" && (
                      <ChatAction variant="row" label="Add coverage" prompt={coverageRequest(row)} />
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
        {() => coverage.data && <CoverageTable matrix={coverage.data} />}
      </Section>
    </main>
  );
}
