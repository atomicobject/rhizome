// Every other record kind (entity, attribute, behavior, state, event, check, transition, and kinds
// this page does not know): the shared shell with its connections written as short phrases.
import {
  checkState,
  ids,
  idOf,
  inboundOf,
  lookup,
  openRisksFor,
  isSevere,
  parentChain,
} from "./lib/records.ts";
import type { FoundRecord, Snapshot } from "./lib/records.ts";
import type { KbAttributeRow, KbCheckRow, KbItemRow, KbTransitionRow } from "./lib/modeling.ts";
import { Block, CheckMark, Links, RecLink, Shell, fieldValues, riskRow } from "./record-ui.tsx";
import { sentence, words } from "./lib/labels.ts";
import type { AttentionRow, Field } from "./record-ui.tsx";
import type { ReactNode } from "react";

type Phrase = [string, readonly string[] | null | undefined];

function outbound(found: FoundRecord): Phrase[] {
  switch (found.type) {
    case "item": {
      const r = found.row;
      return [
        ["Part of", r.parentIds],
        ["Handled by", r.handledByIds],
        ["Depends on", r.dependsOnIds],
        ["Enforces", r.enforcesIds],
        ["Governed by", r.governedByIds],
      ];
    }
    case "attribute":
      return [["References", found.row.referencesEntityIds]];
    case "transition": {
      const t = found.row;
      return [
        ["From", t.fromStateIds],
        ["On", t.eventIds],
        ["To", t.toStateIds],
        ["Emitted by", t.emittedByIds],
        ["Handled by", t.handledByIds],
        ["Enforces", t.enforcesIds],
      ];
    }
    case "check":
      return [
        ["Verifies", found.row.verifiesIds],
        ["Tests", found.row.subjectIds],
      ];
    default:
      return [];
  }
}

/** Connections as "Phrase: link · link" lines, outbound first. */
function Connections({ snap, found, skip }: { snap: Snapshot; found: FoundRecord; skip: Set<string> }) {
  const id = idOf(found.row);
  const lines: [string, ReturnType<typeof lookup>[]][] = [
    ...outbound(found).map(([label, v]): [string, ReturnType<typeof lookup>[]] => [label, ids(v).map((x) => lookup(snap, x) ?? { kbId: x })]),
    ...[...inboundOf(snap, id).entries()],
  ].filter(([label, rs]) => rs.length > 0 && !skip.has(label));
  if (!lines.length) return null;
  return (
    <Block title="Connections">
      <dl className="rp-conn">
        {lines.map(([label, rs]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>
              <Links records={rs.slice(0, 5).filter((r): r is NonNullable<typeof r> => !!r)} />
              {rs.length > 5 && <span className="rp-faint"> and {rs.length - 5} more</span>}
            </dd>
          </div>
        ))}
      </dl>
    </Block>
  );
}

export function Attributes({ snap, entityIds }: { snap: Snapshot; entityIds: string[] }) {
  const attrs = snap.attributes.filter((a) => ids(a.ownerIds).some((o) => entityIds.includes(o)));
  if (!attrs.length) return null;
  return (
    <Block title="Attributes" count={attrs.length}>
      <table className="rp-table">
        <thead>
          <tr>
            <th>Name</th>
            <th>Type</th>
            <th>Key</th>
            <th>About</th>
          </tr>
        </thead>
        <tbody>
          {attrs.map((a) => {
            const refs = ids(a.referencesEntityIds).map((r) => lookup(snap, r) ?? { kbId: r });
            return (
              <tr key={idOf(a)}>
                <td>
                  <RecLink record={a} className="rp-title-link" />
                </td>
                <td className="rp-muted">{[a.dataType, a.cardinality].filter(Boolean).join(", ")}</td>
                <td className="rp-muted">
                  {keyWord(a)}
                  {refs.length > 0 && (
                    <>
                      {" to "}
                      <Links records={refs} />
                    </>
                  )}
                </td>
                <td className="rp-small rp-muted">{a.summary}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </Block>
  );
}

const keyWord = (a: KbAttributeRow) => {
  const k = (a.keyRole ?? "").toLowerCase();
  if (["pk", "primary", "primary_key"].includes(k)) return "Primary key";
  if (["fk", "foreign", "foreign_key"].includes(k) || ids(a.referencesEntityIds).length) return "Reference";
  return words(a.keyRole);
};

export function GenericRecord({ snap, found, fields }: { snap: Snapshot; found: FoundRecord; fields?: Field[] }) {
  const row = found.row;
  const id = idOf(row);
  const kind =
    found.type === "item" ? String((row as KbItemRow).kind || "record") : found.type;
  const chip = sentence(kind) || "Record";
  const parents = parentChain(snap, found);
  const risks = openRisksFor(snap, id);
  const attention: AttentionRow[] = risks.filter((r) => isSevere(r.severity)).map((r) => riskRow(r));
  const facts: ReactNode[] = [];
  if (parents.length) facts.push(<span key="p">Part of <RecLink record={parents[parents.length - 1]} /></span>);
  let summary: string | null | undefined;
  let body: ReactNode = null;
  const skip = new Set<string>();

  if (found.type === "item") {
    const i = found.row;
    summary = i.summary;
    facts.push(i.subkind && <b key="k">{sentence(i.subkind)}</b>, sentence(i.mode), sentence(i.status), i.canonicalKey && `Key: ${i.canonicalKey}`, i.protocol && `Protocol: ${i.protocol}`);
    if (i.lifecycleStates?.length) facts.push(`States: ${i.lifecycleStates.join(", ")}`);
    if (kind === "entity") {
      body = <Attributes snap={snap} entityIds={[id]} />;
      skip.add("Attributes");
    }
  } else if (found.type === "attribute") {
    const a = found.row;
    summary = a.summary;
    facts.push(a.dataType && <b key="t">{a.dataType}</b>, a.cardinality, keyWord(a), a.nullable === false ? "Required" : a.nullable ? "Optional" : null);
    const cols = ids(a.sourceColumns);
    if (cols.length)
      body = (
        <Block title="Stored in">
          <ul className="rp-rows rp-code">
            {cols.map((c) => (
              <li key={c}>
                <code>{c}</code>
              </li>
            ))}
          </ul>
        </Block>
      );
  } else if (found.type === "transition") {
    const t = found.row as KbTransitionRow;
    facts.push(sentence(t.transitionKind));
    body = (t.guard || t.effect) && (
      <div className="rp-whenthen">
        {t.guard && (
          <div>
            <div className="rp-wt-h">Allowed when</div>
            <code className="rp-wrap">{t.guard}</code>
          </div>
        )}
        {t.effect && (
          <div>
            <div className="rp-wt-h">Then</div>
            {t.effect}
          </div>
        )}
      </div>
    );
  } else if (found.type === "check") {
    const c = found.row as KbCheckRow;
    const state = checkState(c);
    const grader = fieldValues(fields, "graderKind")[0];
    facts.push(<CheckMark key="s" state={state} />, sentence(c.checkKind), grader && sentence(grader), c.latestRun && `Last run ${c.latestRun}`, fieldValues(fields, "score")[0]);
    if (state === "failing") attention.unshift({ key: "failing", tally: "failing check", label: <span className="rp-bad">Failing</span>, what: c.observed || "This check is failing" });
    else if (state === "not run") attention.unshift({ key: "unrun", tally: "check not run", label: <span className="rp-muted">Not run</span>, what: "This check has not run yet" });
    summary = c.method;
    body = (c.targetBar || (c.observed && state !== "not run") || fieldValues(fields, "metric")[0]) && (
      <dl className="rp-conn">
        {fieldValues(fields, "metric")[0] && (
          <div>
            <dt>Measures</dt>
            <dd>{words(fieldValues(fields, "metric")[0])}</dd>
          </div>
        )}
        {c.targetBar && (
          <div>
            <dt>Target</dt>
            <dd>{c.targetBar}</dd>
          </div>
        )}
        {c.observed && (
          <div>
            <dt>Observed</dt>
            <dd>{c.observed}</dd>
          </div>
        )}
      </dl>
    );
  }

  return (
    <Shell
      snap={snap}
      found={found}
      fields={fields}
      chip={chip}
      tone={found.type === "check" ? "check" : "other"}
      title={String((row as { name?: string | null }).name || row.title || id)}
      facts={facts}
      summary={summary}
      attention={attention}
      action={{ label: "Investigate", ask: "Check it against the evidence and the records it connects to. Say what is wrong or missing and propose model fixes." }}
    >
      {body}
      <Connections snap={snap} found={found} skip={skip} />
    </Shell>
  );
}

