import { useMemo } from "react";
import { Dash, Section } from "@rhizome/kit";
import { inProduct } from "./lib/decisions.ts";
import { REQUESTS, deliverables, phaseLabel, writer } from "./lib/delivery.ts";
import type { Deliverable } from "./lib/delivery.ts";
import { RecordTitle, plural } from "./site/data.tsx";
import { Request } from "./request.tsx";
import { Mark, day } from "./delivery-parts.tsx";
import type { K } from "./delivery-parts.tsx";

// ---- Deliverables
const DONE = /^(final|approved|complete|published|validated)/i;
function StateMark({ row }: { row: Deliverable }) {
  if (row.state === "unknown") return <Mark tone="muted" label="not verified" />;
  if (row.state === "missing") return <Mark tone="muted" label="not started" />;
  if (row.state === "placeholder") return <Mark tone="warning" label="placeholder" />;
  const status = row.artifact?.status || "written";
  return <Mark tone={DONE.test(status) ? "success" : "progress"} label={status} />;
}

export function DeliverablesTab({ k }: { k: K }) {
  const { d, product } = k;
  const groups = useMemo(
    () =>
      deliverables(
        d.expected ?? [],
        d.arts.filter((a) => inProduct(a.products, product)),
        d.state?.lastIngestion,
        d.artifactsComplete,
      ),
    [d, product],
  );
  const rows = groups.flatMap((g) => g.rows);
  const count = (state: Deliverable["state"]) => rows.filter((r) => r.state === state).length;
  const extra = rows.filter((r) => !r.expected).length;
  const ingested = day(d.state?.lastIngestion);
  return (
    <Section
      title="Deliverables by phase"
      count={rows.length}
      caption={`What each phase expects (.kb/config/expected-artifacts.yaml) against the artifacts read${extra ? `, plus ${plural(extra, "artifact")} the list does not expect` : ""}. ${count("present")} written, ${count("placeholder")} still a placeholder, ${d.artifactsComplete ? `${count("missing")} not started` : `${count("unknown")} not verified`}.`}
      empty={
        groups.length
          ? undefined
          : d.expected
            ? "No deliverables are expected and no artifacts exist."
            : "This KB has no .kb/config/expected-artifacts.yaml, so nothing is expected."
      }
    >
      {() => (
        <table className="ak-d-table">
          <thead>
            <tr>
              <th style={{ width: "30%" }}>Deliverable</th>
              <th>State</th>
              <th>In step with the graph</th>
              <th>Written by</th>
              <th aria-label="Request" />
            </tr>
          </thead>
          {groups.map((g) => (
            <tbody key={g.phase}>
              <tr className="ak-d-grp">
                <th colSpan={5} scope="rowgroup">
                  <div className="ak-d-grp-head">
                    <b>{phaseLabel(g.phase)}</b>
                    <span className="ak-d-cnt">
                      {g.rows.filter((r) => r.artifact).length} of {g.rows.length} found
                    </span>
                  </div>
                </th>
              </tr>
              {g.rows.map((r) => (
                <tr key={r.name}>
                  <td>
                    {r.artifact ? (
                      <RecordTitle site={k.site} path={r.artifact.path}>
                        {r.label}
                      </RecordTitle>
                    ) : (
                      r.label
                    )}
                    {!r.expected && <span className="ak-d-sub">Not in the expected list</span>}
                    {r.state === "placeholder" && r.artifact!.claimRefs > 0 && (
                      <span className="ak-d-sub">
                        Cites {plural(r.artifact!.claimRefs, "claim")} but is still flagged a
                        placeholder
                      </span>
                    )}
                  </td>
                  <td>
                    <StateMark row={r} />
                  </td>
                  <td>
                    {r.sync === "none" ? (
                      <Dash />
                    ) : r.sync === "never" ? (
                      <span className="ak-d-muted">never synced</span>
                    ) : r.sync === "stale" ? (
                      <span className="ak-d-risk">
                        stale: synced {day(r.artifact!.graphSyncedAt)}, sources added {ingested}
                      </span>
                    ) : (
                      `synced ${day(r.artifact!.graphSyncedAt)}`
                    )}
                  </td>
                  <td className="ak-dl-id">{writer(r.name)}</td>
                  <td className="ak-d-right">
                    {r.state === "missing" || r.state === "placeholder" ? (
                      <Request label="Generate" text={REQUESTS.generate(r, g.phase, product)} />
                    ) : (
                      r.state === "present" && r.sync !== "current" && (
                        <Request label="Bring in step" text={REQUESTS.syncArtifact(r)} />
                      )
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          ))}
        </table>
      )}
    </Section>
  );
}
