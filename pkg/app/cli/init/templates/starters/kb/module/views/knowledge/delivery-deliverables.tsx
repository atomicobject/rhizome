import { useMemo } from "react";
import { Section } from "@rhizome/kit";
import { inProduct } from "./lib/decisions.ts";
import { REQUESTS, deliverables, phaseLabel } from "./lib/delivery.ts";
import type { Deliverable } from "./lib/delivery.ts";
import { RecordTitle } from "./site/data.tsx";
import { plural } from "./lib/labels.ts";
import { ChatAction, SelectAll, SelectBox, SentMark } from "./chat-action.tsx";
import type { ChatItem } from "./chat-action.tsx";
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
  const syncText = (r: Deliverable) =>
    r.sync === "none" ? "" : r.sync === "never" ? "never synced" : `${r.sync} ${day(r.artifact!.graphSyncedAt)}`;
  // A column that says the same thing on every row says nothing.
  const showSync = new Set(rows.map(syncText).filter(Boolean)).size > 1;
  // The one action a row offers, if any: write what is missing, or bring a written one in step.
  const action = (r: Deliverable, phase: string): ChatItem | undefined => {
    const id = r.artifact?.path ?? r.name;
    if (r.state === "missing" || r.state === "placeholder")
      return { id, title: r.label, task: "Generate", prompt: REQUESTS.generate(r, phase, product) };
    if (r.state === "present" && r.sync !== "current")
      return { id, title: r.label, task: "Bring in step", prompt: REQUESTS.syncArtifact(r) };
  };
  const batch = groups.flatMap((g) => g.rows.flatMap((r) => action(r, g.phase) ?? []));
  return (
    <Section
      title="Deliverables by phase"
      count={rows.length}
      caption={`What each phase expects against the artifacts read${extra ? `, plus ${plural(extra, "artifact")} the list does not expect` : ""}. ${count("present")} written, ${count("placeholder")} still a placeholder, ${d.artifactsComplete ? `${count("missing")} not started` : `${count("unknown")} not verified`}.`}
      controls={<SelectAll items={batch} />}
      empty={
        groups.length
          ? undefined
          : d.expected
            ? "No deliverables are expected and no artifacts exist."
            : "This KB lists no expected deliverables."
      }
    >
      {() => (
        <table className="ak-d-table">
          <thead>
            <tr>
              <th aria-label="Select" style={{ width: 24 }} />
              <th style={{ width: "30%" }}>Deliverable</th>
              <th>State</th>
              {showSync && <th>In step with the graph</th>}
              <th aria-label="Action" />
            </tr>
          </thead>
          {groups.map((g) => (
            <tbody key={g.phase}>
              <tr className="ak-d-grp">
                <th colSpan={showSync ? 5 : 4} scope="rowgroup">
                  <div className="ak-d-grp-head">
                    <b>{phaseLabel(g.phase)}</b>
                    <span className="ak-d-cnt">
                      {g.rows.filter((r) => r.artifact).length} of {g.rows.length} found
                    </span>
                  </div>
                </th>
              </tr>
              {g.rows.map((r) => {
                const act = action(r, g.phase);
                return (
                <tr key={r.name}>
                  <td>{act && <SelectBox item={act} />}</td>
                  <td>
                    {r.artifact ? (
                      <RecordTitle site={k.site} path={r.artifact.path}>
                        {r.label}
                      </RecordTitle>
                    ) : (
                      r.label
                    )}
                    {act && <SentMark id={act.id} />}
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
                  {showSync && <td>
                    {r.sync === "none" ? null : r.sync === "never" ? (
                      <span className="ak-d-muted">never synced</span>
                    ) : r.sync === "stale" ? (
                      <span className="ak-d-risk">
                        stale: synced {day(r.artifact!.graphSyncedAt)}, sources added {ingested}
                      </span>
                    ) : (
                      `synced ${day(r.artifact!.graphSyncedAt)}`
                    )}
                  </td>}
                  <td className="ak-d-right">
                    {act && <ChatAction variant="row" label={act.task} prompt={act.prompt} item={act} />}
                  </td>
                </tr>
                );
              })}
            </tbody>
          ))}
        </table>
      )}
    </Section>
  );
}
