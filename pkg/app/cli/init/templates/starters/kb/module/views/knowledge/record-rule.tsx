// A rule's page: when it applies and what must happen, where it is enforced by surface with gaps
// flagged, the checks that test the implementation, and the claims and passages that establish it.
import {
  checkState,
  checksVerifying,
  enforcersOf,
  ids,
  idOf,
  openRisksFor,
  stepsRequiring,
  supportOf,
} from "./lib/records.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import type { KbItemRow } from "./lib/modeling.ts";
import { ClaimCard } from "./record-evidence.tsx";
import { Block, CheckMark, Gap, Icon, Links, RecLink, RecordsAside, Sev, Shell, fieldValues } from "./record-ui.tsx";
import { plural, sentence, words } from "./lib/labels.ts";
import type { Field } from "./record-ui.tsx";

const joinWords = (xs: string[]) => (xs.length > 1 ? `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}` : xs[0] ?? "");

export function RuleRecord({ snap, found, fields }: { snap: Snapshot; found: FoundRecord & { type: "rule" }; fields?: Field[] }) {
  const rule = found.row;
  const id = idOf(rule);
  const surfaces = ids(rule.appliesToSurfaceKinds);
  const enforcers = enforcersOf(snap, id);
  // The coverage matrix decides which enforcers run now, so this page agrees with Curation.
  const cov = snap.thinIce?.layers.invariantCoverage.rows.find((r) => r.ruleId === id);
  const active = new Set((cov?.activeEnforcers ?? []).map(idOf));
  const planned = new Set((cov?.plannedEnforcers ?? []).map(idOf));
  const steps = stepsRequiring(snap, id);
  const gapSteps = steps.filter((s) => !s.coverage.covered);
  const checks = checksVerifying(snap, id);
  const states = checks.map(checkState);
  const { supports, breaks } = supportOf(snap, id);
  const risks = openRisksFor(snap, id);
  const category = fieldValues(fields, "category")[0];
  const exception = fieldValues(fields, "exception")[0];

  // Surfaces: the ones the rule applies to, then any other surface an enforcer runs on.
  const enforcerSurface = (i: KbItemRow) => String(i.surfaceKind || "other");
  const allSurfaces = [...new Set([...surfaces, ...enforcers.items.map(enforcerSurface)])];
  const missingBySurface = new Map<string, { handler: KbItemRow; steps: number[] }>();
  for (const s of gapSteps)
    for (const h of s.coverage.missing) {
      const key = `${enforcerSurface(h)}\0${idOf(h)}`;
      const e = missingBySurface.get(key) ?? { handler: h, steps: [] };
      e.steps.push(s.step.order ?? 0);
      missingBySurface.set(key, e);
    }

  const checkSummary = !checks.length
    ? "No check"
    : states.every((s) => s === "not run")
      ? `${plural(checks.length, "check")}, none run`
      : [
          states.filter((s) => s === "passing").length && `${states.filter((s) => s === "passing").length} passing`,
          states.filter((s) => s === "failing").length && `${states.filter((s) => s === "failing").length} failing`,
          states.filter((s) => s === "not run").length && `${states.filter((s) => s === "not run").length} not run`,
        ]
          .filter(Boolean)
          .join(", ");

  return (
    <Shell
      snap={snap}
      found={found}
      fields={fields}
      chip="Rule"
      tone="rule"
      title={rule.title || id}
      facts={[
        rule.severity && <Sev key="s" value={rule.severity} />,
        category && sentence(category),
        rule.confirmationStatus && sentence(rule.confirmationStatus),
        surfaces.length > 0 && `Applies to ${joinWords(surfaces.map(words))}`,
        <span key="c">
          {checkSummary}
          {gapSteps.length > 0 && <Gap>{` · ${plural(gapSteps.length, "gap")}`}</Gap>}
        </span>,
      ]}
      action={{ label: gapSteps.length ? "Close gaps" : "Investigate", ask: "Check where it is enforced and tested against the evidence. Close the gaps the model shows, or record why they are not gaps." }}
      evidence={false}
      asideTopCount={risks.length}
      asideTop={<RecordsAside title="Related risks" records={risks} meta={(r) => sentence((r as { severity?: string }).severity)} />}
    >
      {(rule.condition || rule.action) && (
        <div className="rp-whenthen">
          {rule.condition && (
            <div>
              <div className="rp-wt-h">When</div>
              {rule.condition}
            </div>
          )}
          {rule.action && (
            <div>
              <div className="rp-wt-h">Then</div>
              {rule.action}
            </div>
          )}
        </div>
      )}
      {exception && <p className="rp-small rp-muted">Except when {exception}</p>}

      {(allSurfaces.length > 0 || steps.length > 0) && (
        <Block title="Where it is enforced">
          {allSurfaces.map((surface) => {
            const here = enforcers.items.filter((i) => enforcerSurface(i) === surface);
            const missing = [...missingBySurface.entries()].filter(([k]) => k.startsWith(`${surface}\0`)).map(([, v]) => v);
            return (
              <div key={surface} className="rp-surf">
                <span className="rp-surf-k">{sentence(surface)}</span>
                <ul>
                  {here.map((i) => (
                    <li key={idOf(i)}>
                      {active.has(idOf(i)) ? (
                        <span className="rp-ok">
                          <Icon name="check" />
                        </span>
                      ) : (
                        planned.has(idOf(i)) && <span className="rp-faint">Planned </span>
                      )}
                      <RecLink record={i} />
                      {i.status && <span className="rp-faint"> · {words(i.status)}</span>}
                    </li>
                  ))}
                  {missing.map(({ handler, steps: nums }) => (
                    <li key={idOf(handler)}>
                      <Gap>No enforcement recorded</Gap> <RecLink record={handler} />
                      <span className="rp-faint"> · handles {nums.length === 1 ? "step" : "steps"} {nums.join(", ")}</span>
                    </li>
                  ))}
                  {!here.length && !missing.length && (
                    <li>
                      <Gap>No enforcer recorded</Gap>
                    </li>
                  )}
                </ul>
              </div>
            );
          })}
          {enforcers.transitions.length > 0 && (
            <div className="rp-surf">
              <span className="rp-surf-k">Transitions</span>
              <ul>
                {enforcers.transitions.map((t) => (
                  <li key={idOf(t)}>
                    <RecLink record={t} />
                  </li>
                ))}
              </ul>
            </div>
          )}
          {steps.length > 0 && (
            <div className="rp-surf">
              <span className="rp-surf-k">Steps</span>
              <ul>
                {steps.map(({ workflow, step, coverage }) => (
                  <li key={step.id}>
                    <RecLink record={step.item} />
                    <span className="rp-faint">
                      {" "}
                      · <RecLink record={workflow.item} className="rp-link rp-faint-link" /> step {step.order}
                    </span>
                    {!coverage.covered && <Gap> no handler enforces it</Gap>}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </Block>
      )}

      {checks.length > 0 && (
        <Block title="Checks" count={checks.length} note="Tests of the implementation">
          <ul className="rp-checks">
            {checks.map((c) => (
              <li key={idOf(c)}>
                <div>
                  <RecLink record={c} className="rp-title-link" />
                  {(c.targetBar || c.observed) && <span className="rp-m">{checkState(c) === "not run" ? c.targetBar && `Target: ${c.targetBar}` : c.observed}</span>}
                </div>
                <div className="rp-check-state">
                  <CheckMark state={checkState(c)} />
                  {c.checkKind && <span className="rp-m">{sentence(c.checkKind)}</span>}
                </div>
              </li>
            ))}
          </ul>
        </Block>
      )}

      {supports.length > 0 && (
        <Block title="Evidence" count={supports.length} note="What establishes the rule">
          {supports.map((c) => (
            <ClaimCard key={idOf(c)} claim={c} />
          ))}
        </Block>
      )}
      {breaks.length > 0 && (
        <Block title="Seen breaking it" count={breaks.length}>
          <ul className="rp-rows">
            {breaks.map((c) => (
              <li key={idOf(c)}>
                <RecLink record={c} />
                {c.observed && <span className="rp-m">{c.observed}</span>}
              </li>
            ))}
          </ul>
        </Block>
      )}
      <RuleLinks snap={snap} applies={ids(rule.appliesToIds)} />
    </Shell>
  );
}

/** Records the rule names that the sections above do not already show. */
function RuleLinks({ snap, applies }: { snap: Snapshot; applies: string[] }) {
  const shownKinds = new Set(["step", "component"]);
  const rest = applies.map((a) => snap.items.find((i) => idOf(i) === a)).filter((i): i is KbItemRow => !!i && !shownKinds.has(String(i.kind)));
  if (!rest.length) return null;
  return (
    <Block title="Also applies to" count={rest.length}>
      <p className="rp-rows">
        <Links records={rest} />
      </p>
    </Block>
  );
}
