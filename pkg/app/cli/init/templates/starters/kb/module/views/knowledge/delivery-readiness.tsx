// Definition & delivery's Readiness tab: the current phase's exit criteria and what each rests on,
// the next phase's entry criteria, and the requests that check readiness.
import { Dash, Section } from "@rhizome/kit";
import { inProduct } from "./lib/decisions.ts";
import { CONFIDENCES, REQUESTS, coverage, phaseLabel, phaseSlug } from "./lib/delivery.ts";
import type { Phase } from "./lib/delivery.ts";
import { ChatAction } from "./chat-action.tsx";
import { Confidence, Mark, Standing, day } from "./delivery-parts.tsx";
import type { Data, K } from "./delivery-parts.tsx";

const MET = /^(met|locked|validated)/i;

/** The current phase from phase-state.md, and its exit criteria met out of those phases.md lists. */
export function standing(d: Data) {
  const current = d.state?.phase ? phaseSlug(d.state.phase) : undefined;
  const now = d.phases.find((p) => p.slug === current);
  const met = now
    ? now.locks.filter((l) => MET.test(d.tracked.get(l.slug)?.status ?? "")).length
    : 0;
  return { current, now, met };
}

// ---- Readiness
export function ReadinessTab({ k }: { k: K }) {
  const { d, product } = k;
  const { current, now, met } = standing(d);
  const next = now && d.phases[d.phases.indexOf(now) + 1];
  const claims = d.claims.filter((c) => inProduct(c.products, product));
  const rows = coverage(
    claims,
    d.phases.map((p) => p.slug),
  );
  const max = Math.max(1, ...rows.map((r) => r.total));
  const tracked = (p: Phase) => p.locks.filter((l) => d.tracked.has(l.slug)).length;
  const exit = d.state?.exit;
  const anyCriteria = rows.some((r) => d.phases.some((p) => p.slug === r.phase));
  return (
    <>
      <Standing
        facts={[
          [
            "Center of mass",
            current && (
              <>
                {phaseLabel(current)} {d.state?.entered && <small>since {day(d.state.entered)}</small>}
              </>
            ),
          ],
          ["Exit criteria met", now && `${met} of ${now.locks.length}`],
          ["Criteria tracked", now && `${tracked(now)} of ${now.locks.length}`],
          ["Iterations completed", d.state?.iterations],
          ["Last ingestion", day(d.state?.lastIngestion)],
        ]}
      />
      {(now || exit) && <p className="ak-d-note">
        {now &&
          `Met counts the ${phaseLabel(now.slug)} criteria in phases.md that phase-detail.md marks met. `}
        {exit && `phase-state.md's own line reads “${exit.met} of ${exit.of} exit criteria met”.`}
        {now &&
          tracked(now) === 0 &&
          ` No claim is linked to an exit criterion in phase-detail.md, so none of the ${now.locks.length} ${phaseLabel(now.slug)} criteria can be counted yet.`}
      </p>}
      {now && (
        <Section
          title={`${phaseLabel(now.slug)} exit criteria`}
          count={now.locks.length}
          caption={`From phases.md. ${now.exitTitle?.replace(/\s+when$/i, "") ?? "The project moves on"} when these hold.`}
          controls={
            <ChatAction
              label="Check readiness"
              prompt={REQUESTS.readiness(now.slug, next?.slug, product)}
            />
          }
        >
          {() => (
            <table className="ak-d-table">
              <thead>
                <tr>
                  <th style={{ width: "52%" }}>Criterion</th>
                  <th>Needs at least</th>
                  <th>Tracked in phase-detail.md</th>
                </tr>
              </thead>
              <tbody>
                {now.locks.map((c) => {
                  const t = d.tracked.get(c.slug);
                  return (
                    <tr key={c.slug}>
                      <td>
                        <span className="ak-d-b">{c.description}</span>
                        <span className="ak-d-sub ak-dl-id">{c.slug}</span>
                      </td>
                      <td>
                        <Confidence value={c.needs} />
                      </td>
                      <td>
                        {t ? (
                          <>
                            <Mark
                              tone={MET.test(t.status) ? "success" : "neutral"}
                              label={t.status || "tracked"}
                            />
                            <span className="ak-d-sub">
                              {[
                                t.confidence && `confidence ${t.confidence}`,
                                t.sources && `${t.sources} sources`,
                              ]
                                .filter(Boolean)
                                .join(" · ")}
                            </span>
                          </>
                        ) : (
                          <Mark tone="muted" label="not tracked" />
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </Section>
      )}
      <Section
        title="Where the claims sit"
        count={claims.length}
        caption="Claims by the phase each bears on, split by confidence. Bar length is the number of claims."
        empty={claims.length ? undefined : "No claims for this product."}
      >
        {() => (
          <>
            <table className="ak-d-table">
              <thead>
                <tr>
                  <th style={{ width: "18%" }}>Phase</th>
                  <th>Claims by confidence</th>
                  <th className="ak-dl-num">Claims</th>
                  <th className="ak-dl-num">Validated</th>
                  {anyCriteria && <th className="ak-dl-num">Criteria tracked</th>}
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => {
                  const phase = d.phases.find((p) => p.slug === r.phase);
                  return (
                    <tr key={r.phase}>
                      <td>
                        <span className="ak-d-b">{phaseLabel(r.phase)}</span>{" "}
                        {r.phase === current && (
                          <span className="ak-tag ak-h-now">center of mass</span>
                        )}
                      </td>
                      <td>
                        <span
                          className="ak-dl-bar"
                          style={{ width: `${(r.total / max) * 100}%` }}
                          role="img"
                          aria-label={CONFIDENCES.map((c) => `${r.by[c]} ${c}`).join(", ")}
                        >
                          {CONFIDENCES.filter((c) => r.by[c]).map((c) => (
                            <span
                              key={c}
                              className={`ak-dl-c-${c}`}
                              style={{ flex: r.by[c] }}
                              title={`${r.by[c]} ${c}`}
                            />
                          ))}
                        </span>
                      </td>
                      <td className="ak-dl-num">{r.total}</td>
                      <td className="ak-dl-num">
                        {r.total ? `${Math.round((r.by.validated / r.total) * 100)}%` : <Dash />}
                      </td>
                      {anyCriteria && (
                        <td className="ak-dl-num">
                          {phase ? (
                            `${tracked(phase)} of ${phase.locks.length}`
                          ) : (
                            <span className="ak-d-muted">none defined</span>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
            <p className="ak-dl-legend">
              {CONFIDENCES.map((c) => (
                <span key={c}>
                  <i className={`ak-dl-c-${c}`} />
                  {c}
                </span>
              ))}
            </p>
          </>
        )}
      </Section>
      {d.phases.length > 1 && (
        <Section
          title="Other phases"
          caption="What each asks, and what has to hold before the project moves past it."
        >
          {() => (
            <table className="ak-d-table">
              <thead>
                <tr>
                  <th style={{ width: "14%" }}>Phase</th>
                  <th style={{ width: "30%" }}>Asks</th>
                  <th>Moves on when</th>
                </tr>
              </thead>
              <tbody>
                {d.phases
                  .filter((p) => p !== now)
                  .map((p) => (
                    <tr key={p.slug}>
                      <td className="ak-d-b">{phaseLabel(p.slug)}</td>
                      <td className="ak-d-muted">{p.question}</td>
                      <td className="ak-d-muted">{p.exit.join(". ")}</td>
                    </tr>
                  ))}
              </tbody>
            </table>
          )}
        </Section>
      )}
    </>
  );
}
