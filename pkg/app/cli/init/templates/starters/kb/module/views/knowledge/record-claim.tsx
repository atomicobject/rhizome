// A model claim's page (risk, tension, opportunity, decision, hypothesis, option, assertion): what
// it says, its sides or options, who raised or decided it, what it affects, and its source passage.
import { idOf, ids, lookup } from "./lib/records.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import type { KbClaimRow } from "./lib/modeling.ts";
import { ClaimCard } from "./record-evidence.tsx";
import { Block, RecLink, Sev, Shell, fieldValues } from "./record-ui.tsx";
import { sentence, words } from "./lib/labels.ts";
import type { Field } from "./record-ui.tsx";

export function claimKindLabel(c: KbClaimRow): string {
  const kind = (c.kind ?? "").toLowerCase();
  const sub = (c.subkind ?? "").toLowerCase();
  if ((kind === "tension" || kind === "hypothesis") && (sub === "risk" || sub === "opportunity")) return sentence(sub);
  if (kind === "assertion" || !kind) return "Claim";
  if (kind === "specimen") return "Example";
  return sentence(kind);
}


const day = (v?: string | null) => {
  if (!v) return "";
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? v : d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
};

/** Subjects and objects as short phrases grouped by what they are. */
function Named({ snap, list }: { snap: Snapshot; list: string[] }) {
  const rows = list.map((id) => ({ id, rec: lookup(snap, id) }));
  return (
    <ul className="rp-rows">
      {rows.map(({ id, rec }) => {
        const kind = rec ? String((rec as { kind?: string }).kind || (rec as { ruleKind?: string }).ruleKind || (rec as { checkKind?: string }).checkKind || "") : "";
        return (
          <li key={id}>
            {rec ? <RecLink record={rec} /> : <span title={id}>{id}</span>}
            {kind && <span className="rp-faint"> · {words(kind)}</span>}
          </li>
        );
      })}
    </ul>
  );
}

export function ClaimRecord({ snap, found, fields }: { snap: Snapshot; found: FoundRecord & { type: "claim" }; fields?: Field[] }) {
  const c = found.row;
  const label = claimKindLabel(c);
  const isDecision = (c.kind ?? "").toLowerCase() === "decision";
  const siblings = c.optionGroup
    ? snap.claims.filter((x) => x.optionGroup === c.optionGroup && idOf(x) !== idOf(c))
    : [];
  const objects = ids(c.objectIds);
  const subjects = ids(c.subjectIds);
  const observed = fieldValues(fields, "observed")[0];
  const expected = fieldValues(fields, "expected")[0];
  const reopen = c.reopeningCondition;
  const deciders = ids(c.deciders);
  const predicate = (c.predicate ?? "").toLowerCase();
  return (
    <Shell
      snap={snap}
      found={found}
      fields={fields}
      chip={label}
      tone={label === "Risk" || label === "Tension" ? "risk" : "claim"}
      title={c.headline || c.title || idOf(c)}
      facts={[
        c.severity && <Sev key="s" value={c.severity} />,
        c.status && sentence(c.status),
        c.confidence && sentence(c.confidence),
        !isDecision && c.provenanceSpeaker && `Raised by ${c.provenanceSpeaker}`,
        isDecision && deciders.length > 0 && `Decided by ${deciders.join(", ")}`,
        isDecision && c.decidedOn && day(c.decidedOn),
      ]}
      summary={c.statement && c.statement !== c.headline ? c.statement : undefined}
      action={{
        label: isDecision ? "Review decision" : label === "Risk" || label === "Tension" ? "Plan approach" : "Investigate",
        ask: isDecision
          ? "Check whether its reopening condition has been met and whether newer evidence contradicts it."
          : "Say what the evidence settles, what is still open, and who should decide. Propose model updates.",
      }}
    >
      {reopen && (
        <div className="rp-callout rp-callout-plain">
          <div>
            <div className="rp-callout-h">Reopen if</div>
            {reopen}
          </div>
        </div>
      )}
      {(observed || expected) && (
        <div className="rp-whenthen">
          {observed && (
            <div>
              <div className="rp-wt-h">Observed</div>
              {observed}
            </div>
          )}
          {expected && (
            <div>
              <div className="rp-wt-h">Expected</div>
              {expected}
            </div>
          )}
        </div>
      )}
      {objects.length > 0 && (
        <Block title={predicate === "chooses" ? "Chooses" : predicate === "violates" ? "Breaks" : predicate === "supports" ? "Supports" : predicate === "competes_with" ? "Competes with" : "About"} count={objects.length}>
          <Named snap={snap} list={objects} />
        </Block>
      )}
      {siblings.length > 0 && (
        <Block title="Other sides of this choice" count={siblings.length}>
          <ul className="rp-rows">
            {siblings.map((s) => (
              <li key={idOf(s)}>
                <RecLink record={s} />
                <span className="rp-faint"> · {claimKindLabel(s).toLowerCase()}{s.status ? `, ${words(s.status)}` : ""}</span>
              </li>
            ))}
          </ul>
        </Block>
      )}
      {subjects.length > 0 && (
        <Block title="Affects" count={subjects.length}>
          <Named snap={snap} list={subjects} />
        </Block>
      )}
      {c.provenanceSource && (
        <Block title="Source" note={c.provenanceSpeaker ? `Said by ${c.provenanceSpeaker}` : undefined}>
          <ClaimCard claim={c} bare />
        </Block>
      )}
    </Shell>
  );
}
