// A component's page: when it hands a decision to a person, the steps it handles, the rules it
// enforces with their check coverage, the checks that touch it, and what it depends on.
import {
  checkState,
  checksTouching,
  dependentsOf,
  gapsOfHandler,
  ids,
  idOf,
  isSevere,
  itemById,
  openRisksFor,
  rulesEnforcedBy,
  stepsHandledBy,
} from "./lib/records.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import type { KbItemRow } from "./lib/modeling.ts";
import { Block, CheckMark, Gap, Icon, Links, RecLink, RecordsAside, Sev, Shell, fieldValues, riskRow } from "./record-ui.tsx";
import { sentence, words } from "./lib/labels.ts";
import type { AttentionRow, Field } from "./record-ui.tsx";

const statusWords = (i: KbItemRow) => [words(i.mode), words(i.status)].filter(Boolean).join(", ");

const STATE_SENTENCE: Record<string, string> = {
  "not run": "None of these has a check that has run.",
  "no check": "None of these has a check.",
  passing: "Every one has a passing check.",
  failing: "Every one has a failing check.",
};

export function ComponentRecord({ snap, found, fields }: { snap: Snapshot; found: FoundRecord & { type: "item" }; fields?: Field[] }) {
  const item = found.row;
  const id = idOf(item);
  const risks = openRisksFor(snap, id);
  const rules = rulesEnforcedBy(snap, item);
  const ruleIds = rules.map((r) => idOf(r.rule));
  const checks = checksTouching(snap, id, ruleIds);
  // Checks on its rules show in the rules table; this list holds the rest.
  const otherChecks = checks.filter((c) => !ids(c.verifiesIds).some((r) => ruleIds.includes(r)));
  const gaps = gapsOfHandler(snap, id);
  const steps = stepsHandledBy(snap, id);
  const deps = ids(item.dependsOnIds).map((d) => itemById(snap, d) ?? { kbId: d });
  const users = dependentsOf(snap, id);
  const humanGate = item.humanGate || fieldValues(fields, "humanGate")[0];
  const failing = checks.filter((c) => checkState(c) === "failing");
  const attention: AttentionRow[] = [
    ...risks.filter((r) => isSevere(r.severity)).map((r) => riskRow(r)),
    ...failing.map((c) => ({ key: idOf(c), tally: "failing check", label: <span className="rp-bad">Failing check</span>, what: <RecLink record={c} />, meta: c.observed })),
    ...gaps.map((g) => ({
      key: `${g.step.id}-${idOf(g.rule)}`,
      tally: "rule gap",
      label: <Gap>Rule gap</Gap>,
      what: (
        <>
          Records no enforcement of <RecLink record={g.rule} />, which step {g.step.order ?? ""} requires
        </>
      ),
      meta: <RecLink record={g.workflow.item} />,
    })),
  ];
  const sameSev = rules.length > 1 && rules.every((r) => r.rule.severity === rules[0].rule.severity);
  const sameState = rules.length > 1 && rules.every((r) => r.state === rules[0].state);
  const above = [
    sameSev && rules[0].rule.severity && `All ${words(rules[0].rule.severity)} severity.`,
    sameState && STATE_SENTENCE[rules[0].state],
  ].filter(Boolean);
  return (
    <Shell
      snap={snap}
      found={found}
      fields={fields}
      chip="Component"
      tone="component"
      title={item.name || idOf(item)}
      facts={[
        item.surfaceKind && <b key="k">{sentence(item.surfaceKind)}</b>,
        sentence(item.mode),
        sentence(item.status),
        sentence(item.autonomy),
        item.protocol && `Protocol: ${item.protocol}`,
        item.owner && `Owner: ${item.owner}`,
      ]}
      summary={item.summary}
      callout={
        humanGate && (
          <div className="rp-callout">
            <Icon name="hand" />
            <div>
              <div className="rp-callout-h">Hands to a person when</div>
              {humanGate}
            </div>
          </div>
        )
      }
      attention={attention}
      action={{ label: "Investigate", ask: "Check what it handles and enforces against the evidence, and whether its checks test its rules. Say what is wrong or missing and propose fixes." }}
      asideTopCount={risks.filter((r) => !isSevere(r.severity)).length}
      asideTop={<RecordsAside title="Other open risks" records={risks.filter((r) => !isSevere(r.severity))} meta={(r) => sentence((r as { severity?: string }).severity)} />}
    >
      {steps.length > 0 && (
        <Block title="Steps it handles" count={steps.reduce((n, g) => n + g.steps.length, 0)}>
          {steps.map(({ workflow, steps: list }) => (
            <div key={workflow.id} className="rp-group">
              <div className="rp-group-h">
                <RecLink record={workflow.item} />
              </div>
              <table className="rp-table">
                <tbody>
                  {list.map((st) => {
                    const others = st.handledByIds.filter((h) => h !== id).map((h) => itemById(snap, h) ?? { kbId: h });
                    return (
                      <tr key={st.id}>
                        <td className="rp-num">{st.order}</td>
                        <td>
                          <RecLink record={st.item} className="rp-title-link" />
                        </td>
                        <td className="rp-muted">{st.actor}</td>
                        <td className="rp-small">
                          {others.length > 0 && (
                            <>
                              With <Links records={others} />
                            </>
                          )}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          ))}
        </Block>
      )}
      {rules.length > 0 && (
        <Block title="Rules it enforces" count={rules.length}>
          {above.length > 0 && <p className="rp-muted rp-small rp-above">{above.join(" ")}</p>}
          <table className="rp-table">
            <thead>
              <tr>
                <th>Rule</th>
                {!sameSev && <th>Severity</th>}
                {!sameState && <th>Coverage</th>}
              </tr>
            </thead>
            <tbody>
              {rules.map(({ rule, state, checks: rc }) => (
                <tr key={idOf(rule)}>
                  <td>
                    <RecLink record={rule} className="rp-title-link" />
                    {sameState && rc.length > 0 && (
                      <span className="rp-m">
                        <Links records={rc} />
                      </span>
                    )}
                  </td>
                  {!sameSev && (
                    <td>
                      <Sev value={rule.severity} />
                    </td>
                  )}
                  {!sameState && (
                    <td>
                      <CheckMark state={state} />
                      {rc.length > 0 && (
                        <span className="rp-m">
                          <Links records={rc} />
                        </span>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </Block>
      )}
      {otherChecks.length > 0 && (
        <Block title={rules.length ? "Other checks on it" : "Checks on it"} count={otherChecks.length}>
          <ul className="rp-rows">
            {otherChecks.map((c) => {
              return (
                <li key={idOf(c)}>
                  <CheckMark state={checkState(c)} /> <RecLink record={c} />
                  {c.observed && checkState(c) !== "not run" && <span className="rp-m">{c.observed}</span>}
                  {checkState(c) === "passing" && rules.length > 0 && (
                    <span className="rp-m">It tests none of the rules this component enforces.</span>
                  )}
                </li>
              );
            })}
          </ul>
        </Block>
      )}
      {deps.length > 0 && (
        <Block title="Depends on" count={deps.length}>
          <ul className="rp-rows">
            {deps.map((d) => (
              <li key={idOf(d)}>
                <RecLink record={d} />
                {statusWords(d as KbItemRow) && <span className="rp-faint"> · {statusWords(d as KbItemRow)}</span>}
              </li>
            ))}
          </ul>
        </Block>
      )}
      {users.length > 0 && (
        <Block title="Used by" count={users.length}>
          <ul className="rp-rows">
            {users.map((u) => (
              <li key={idOf(u)}>
                <RecLink record={u} />
                {statusWords(u) && <span className="rp-faint"> · {statusWords(u)}</span>}
              </li>
            ))}
          </ul>
        </Block>
      )}
    </Shell>
  );
}
