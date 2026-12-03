// Decisions' other tabs: open questions for meeting prep, scope calls with their options, and the
// decision log beside the decision claims not yet in it.
import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Dash, NodeLink, NoteLink, Section, Segmented, useViewParams } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Button } from "@rhizome/ui";
import { REQUESTS, draftEntry, draftText, openQuestion, plain } from "./lib/decisions.ts";
import type { Claim, QuestionRow, ScopeCall } from "./lib/decisions.ts";
import { RecordTitle, plural } from "./site/data.tsx";
import { Request } from "./request.tsx";
import {
  CallButton,
  CallMark,
  ClaimLink,
  Confidence,
  Gates,
  LOG,
  Linked,
  NOT_STATED,
  Options,
  day,
  uniq,
} from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import type { Data } from "./decisions.tsx";

// ---- Open questions
const GROUPS = [
  { value: "who", label: "Who can answer" },
  { value: "gates", label: "What it holds up" },
];
const HOLDS = "Holds up model rows";

export function QuestionsTab({ k, rows }: { k: Shared; rows: QuestionRow[] }) {
  const [group, setGroup] = useState("who");
  const [checked, setChecked] = useState<Set<string>>(() => new Set());
  const open = rows.filter((r) => openQuestion(r.claim));
  const settled = rows.filter((r) => !openQuestion(r.claim));
  const keysOf = (r: QuestionRow) =>
    group === "who"
      ? r.who.length
        ? r.who
        : [NOT_STATED]
      : [r.gates.length ? HOLDS : "Holds up nothing in the model yet"];
  const size = (name: string) => open.filter((r) => keysOf(r).includes(name)).length;
  const last = (name: string) =>
    Number(name === NOT_STATED || (group === "gates" && name !== HOLDS));
  const order = uniq(open.flatMap(keysOf)).sort(
    (a, b) => last(a) - last(b) || size(b) - size(a) || a.localeCompare(b),
  );
  // A question several people can answer is listed once, under the first of them in group order.
  const home = (r: QuestionRow) => order.find((name) => keysOf(r).includes(name))!;
  const names = order.filter((name) => open.some((r) => home(r) === name));
  const picked = open.filter((r) => checked.has(r.claim.path));
  const set = (paths: string[], on: boolean) =>
    setChecked((prev) => {
      const next = new Set(prev);
      for (const p of paths) on ? next.add(p) : next.delete(p);
      return next;
    });
  const agenda = REQUESTS.agenda(picked, k.product);
  return (
    <>
      <Section
        title="Open questions"
        count={open.length}
        caption="Inside each group, the questions that hold up the most model rows come first. A question several people can answer is listed once, under the first of them. Check questions to build an agenda request for a meeting."
        controls={
          <Segmented
            label="Group by"
            showLabel
            value={group}
            onChange={setGroup}
            options={GROUPS}
          />
        }
        empty={open.length ? undefined : "No open questions match this product."}
      >
        {() => (
          <>
            <div className="ak-d-agenda">
              <span>
                {picked.length
                  ? `${plural(picked.length, "question")} checked`
                  : "No questions checked. Check some to draft an agenda."}
              </span>
              {picked.length > 0 && <Request label="Draft the meeting agenda" text={agenda} />}
              {picked.length > 0 && (
                <button
                  type="button"
                  className="ak-d-linkbtn"
                  onClick={() => setChecked(new Set())}
                >
                  Clear
                </button>
              )}
            </div>
            <table className="ak-d-table">
              <thead>
                <tr>
                  <th aria-label="Include in the agenda" />
                  <th style={{ width: "46%" }}>Question</th>
                  <th>Holds up</th>
                  <th>Raised</th>
                </tr>
              </thead>
              {names.map((name) => {
                const list = open.filter((r) => home(r) === name);
                const all = list.every((r) => checked.has(r.claim.path));
                return (
                  <tbody key={name}>
                    <tr className="ak-d-grp">
                      <th colSpan={4} scope="rowgroup">
                        <div className="ak-d-grp-head">
                          <b>{name}</b>
                          <span className="ak-d-cnt">{list.length}</span>
                          {group === "who" && (
                            <span className="ak-d-muted">
                              {name === NOT_STATED
                                ? "The question text names no person or role."
                                : "Named in the question text. Inferred, not a recorded field."}
                            </span>
                          )}
                          <button
                            type="button"
                            className="ak-d-linkbtn"
                            onClick={() =>
                              set(
                                list.map((r) => r.claim.path),
                                !all,
                              )
                            }
                          >
                            {all ? "Uncheck all" : "Check all"}
                          </button>
                        </div>
                      </th>
                    </tr>
                    {list.map((r) => (
                      <tr key={r.claim.path}>
                        <td>
                          <input
                            type="checkbox"
                            aria-label={`Include ${r.claim.headline}`}
                            checked={checked.has(r.claim.path)}
                            onChange={(e) => set([r.claim.path], e.target.checked)}
                          />
                        </td>
                        <td>
                          <RecordTitle site={k.site} path={r.claim.path} />
                          {r.claim.text && (
                            <span className="ak-d-sub ak-d-clamp">{plain(r.claim.text)}</span>
                          )}
                          {r.model?.note && (
                            <span className="ak-d-sub">
                              Model note:{" "}
                              <span style={{ color: "var(--text)" }}>{r.model.note}</span>
                            </span>
                          )}
                          {group === "gates" ? (
                            <span className="ak-d-sub">
                              Who can answer:{" "}
                              {r.who.length ? `${r.who.join(", ")} (inferred)` : NOT_STATED}
                            </span>
                          ) : (
                            r.who.length > 1 && (
                              <span className="ak-d-sub">
                                also: {r.who.filter((w) => w !== name).join(", ")}
                              </span>
                            )
                          )}
                        </td>
                        <td>
                          <Gates k={k} gates={r.gates} />
                          {r.calls.map((s) => (
                            <span key={s.id} className="ak-d-sub">
                              Scope call: <CallButton k={k} call={s} clamp />
                            </span>
                          ))}
                        </td>
                        <td className="ak-d-nowrap">
                          {r.claim.speaker ?? (
                            <span className="ak-d-muted">Speaker not recorded</span>
                          )}
                          <span className="ak-d-sub">{day(r.claim.date)}</span>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                );
              })}
            </table>
          </>
        )}
      </Section>
      {settled.length > 0 && (
        <details className="ak-d-fold">
          <summary>
            Settled questions <span className="ak-d-cnt">{settled.length}</span>
          </summary>
          <ul className="ak-d-rows">
            {settled.map((r) => (
              <li key={r.claim.path}>
                <RecordTitle site={k.site} path={r.claim.path} />
                <span className="ak-d-sub ak-d-list">
                  {r.claim.resolved
                    ? "Answered by"
                    : r.claim.supersededBy.length
                      ? "Superseded by"
                      : r.claim.status?.trim().toLowerCase() === "superseded"
                        ? "Superseded"
                        : "Withdrawn"}
                  {(r.claim.resolved ? r.claim.resolvedBy : r.claim.supersededBy).map((s) => (
                    <ClaimLink key={s} k={k} slug={s} className="ak-prose-link" />
                  ))}
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  );
}

// ---- Scope calls
export function ScopeTab({ k, calls }: { k: Shared; calls: ScopeCall[] }) {
  const params = useViewParams();
  const linked = useRef<HTMLLIElement>(null);
  useEffect(() => linked.current?.scrollIntoView({ block: "start" }), [params.item]);
  // Contested calls first, then open ones, then decided ones; a section takes its first call's place.
  const rank = (s: ScopeCall) => (s.decision ? 2 : s.contested || s.conflicts.length ? 0 : 1);
  const ordered = [...calls].sort(
    (a, b) => rank(a) - rank(b) || a.section.localeCompare(b.section) || a.id.localeCompare(b.id),
  );
  const sections = uniq(ordered.map((s) => s.section));
  return (
    <Section
      title="Scope calls"
      count={calls.length}
      caption="From scope-questions.yaml, contested calls first. Each lists its options; a tag marks the one the model suggests."
      empty={calls.length ? undefined : "No scope calls are modelled for this product."}
    >
      {() =>
        sections.map((section) => {
          const list = ordered.filter((s) => s.section === section);
          return (
            <div key={section}>
              <h3 className="ak-subhead">
                {section} <span className="ak-d-cnt">{list.length}</span>
              </h3>
              <ul className="ak-d-rows">
                {list.map((s) => (
                  <li key={s.id} ref={s.id === params.item ? linked : undefined}>
                    <div className="ak-d-rh">
                      <span className="ak-d-b">{s.q}</span>
                      <CallMark call={s} />
                    </div>
                    {s.why && <p className="ak-d-sub">{s.why}</p>}
                    <div className="ak-d-call">
                      <Options call={s} />
                      <dl className="ak-d-kv ak-d-kv-narrow">
                        <dt>Touches</dt>
                        <dd>
                          <Gates k={k} gates={s.touches} max={8} />
                        </dd>
                        {s.settles.length > 0 && (
                          <>
                            <dt>Settles</dt>
                            <dd className="ak-d-list">
                              {s.settles.map((q) => (
                                <ClaimLink key={q} k={k} slug={q} className="ak-prose-link" />
                              ))}
                            </dd>
                          </>
                        )}
                        {s.note && (
                          <>
                            <dt>Today</dt>
                            <dd className="ak-d-muted">{s.note}</dd>
                          </>
                        )}
                        <dt>Rests on</dt>
                        <dd>{plural(s.supportedBy.length, "claim")}</dd>
                        <dt>ID</dt>
                        <dd>
                          <NodeLink node={s.ref as ViewNodeRef} className="ak-mrow-id">
                            {s.id}
                          </NodeLink>
                        </dd>
                      </dl>
                    </div>
                    <div className="ak-d-btns">
                      <Request label="Prepare the ask" text={REQUESTS.scopeAsk(s, k.product)} />
                      <Request label="Record the call" text={REQUESTS.scopeRecord(s, k.product)} />
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          );
        })
      }
    </Section>
  );
}

// ---- Decision log
const LOG_GROUPS = [
  { value: "date", label: "By date" },
  { value: "speaker", label: "By who said it" },
];
const Gap = ({ children }: { children: ReactNode }) => (
  <span className="ak-d-risk">{children}</span>
);

/** A log entry drafted from one decision claim, with what the claim does not say marked. */
function DraftEntry({ k, claim, logPath }: { k: Shared; claim: Claim; logPath: string }) {
  const draft = draftEntry(claim);
  return (
    <div className="ak-d-drawer">
      <p className="ak-d-sub">Filled from the claim. Red marks what the claim does not say.</p>
      <p className="ak-d-draft">
        {draft.heading}
        {"\n\n"}**Why:** {draft.why}
        {"\n"}**Rejected:** {draft.rejected ?? <Gap>Not stated in the claim.</Gap>}
        {"\n"}**Revisit if:** {draft.revisitIf ?? <Gap>Not stated in the claim.</Gap>}
        {"\n"}**Confirmed by:** <Gap>Needs a name on the client's side.</Gap> Said by {draft.saidBy}
        .
      </p>
      {claim.connections.length > 0 && (
        <dl className="ak-d-kv">
          <dt>Linked claims</dt>
          <dd className="ak-d-list">
            {claim.connections.map((c) => (
              <span key={`${c.relation}:${c.slug}`}>
                <span className="ak-d-muted">{c.relation}</span>{" "}
                <ClaimLink k={k} slug={c.slug} className="ak-prose-link" />
              </span>
            ))}
          </dd>
        </dl>
      )}
      <div className="ak-d-btns" style={{ marginTop: 10 }}>
        <Request label="Draft this entry" text={REQUESTS.logDraft(claim, logPath)} />
        <Request label="Append this entry" text={REQUESTS.logAppend(claim, draftText(draft), logPath)} />
        <span className="ak-d-muted">The agent appends only after you name who confirmed it.</span>
      </div>
    </div>
  );
}

export function LogTab({ k, decisions, logs, logged }: {
  k: Shared;
  decisions: Claim[];
  logs: Data["logs"];
  logged: Set<string>;
}) {
  const [group, setGroup] = useState("date");
  const [drafting, setDrafting] = useState("");
  const log = logs
    .flatMap((file) => file.entries.map((entry, index) => ({ ...entry, path: file.path, index })))
    .sort((a, b) => b.date.localeCompare(a.date));
  const logPath = (claim: Claim) => {
    const [product, ...others] = claim.products.filter((name) => name !== "*");
    const selected = k.product || (others.length === 0 ? product : undefined) || k.d.selectedProduct;
    if (selected && selected === k.d.selectedProduct) return `products/${selected}/${LOG}`;
    return logs.find((file) => selected && file.product === selected)?.path ?? LOG;
  };
  const unlogged = decisions.filter((c) => !logged.has(c.slug));
  const keyOf = (c: Claim) => (group === "date" ? c.date : c.speaker) ?? "Not recorded";
  const keys = uniq(unlogged.map(keyOf)).sort((a, b) =>
    group === "date"
      ? b.localeCompare(a)
      : unlogged.filter((c) => keyOf(c) === b).length -
          unlogged.filter((c) => keyOf(c) === a).length || a.localeCompare(b),
  );
  const said = (role: string) => unlogged.filter((c) => c.role === role).length;
  return (
    <>
      <Section
        title="Logged decisions"
        count={log.length}
        caption="Newest first. Append-only."
        controls={logs.map((file) => <NoteLink key={file.path} path={file.path}>{file.path}</NoteLink>)}
        empty={
          log.length
            ? undefined
            : logs.length
              ? "No entries in these decision logs yet."
              : "This KB has no decisions.md."
        }
      >
        {() => (
          <ul className="ak-d-rows">
            {log.map((e) => (
              <li key={`${e.path}:${e.index}`}>
                <div className="ak-d-rh">
                  <span className="ak-d-b">{e.title}</span>
                  <span className="ak-d-muted">
                    {day(e.date)} · <NoteLink path={e.path}>{e.path}</NoteLink>
                  </span>
                </div>
                <dl className="ak-d-kv">
                  <dt>Why</dt>
                  <dd>{e.why ? <Linked k={k} text={e.why} /> : <Dash />}</dd>
                  <dt>Rejected</dt>
                  <dd>
                    {e.rejected ? <Linked k={k} text={e.rejected} /> : <Gap>Not recorded</Gap>}
                  </dd>
                  <dt>Revisit if</dt>
                  <dd>
                    {e.revisitIf ? <Linked k={k} text={e.revisitIf} /> : <Gap>Not recorded</Gap>}
                  </dd>
                  <dt>Confirmed by</dt>
                  <dd>{e.confirmedBy ?? <Gap>Not confirmed yet</Gap>}</dd>
                </dl>
              </li>
            ))}
          </ul>
        )}
      </Section>
      <Section
        title="Decision claims not yet logged"
        count={unlogged.length}
        caption={`Claims of kind decision that no log entry links. ${said("stakeholder")} were said by stakeholders and ${said("team")} by the team.`}
        controls={
          <Segmented label="Group" value={group} onChange={setGroup} options={LOG_GROUPS} />
        }
        empty={unlogged.length ? undefined : "Every decision claim for this product is in the log."}
      >
        {() => (
          <table className="ak-d-table">
            <thead>
              <tr>
                <th style={{ width: "44%" }}>Decision</th>
                <th>{group === "date" ? "Said by" : "Said on"}</th>
                <th>Confidence</th>
                <th aria-label="Draft" />
              </tr>
            </thead>
            {keys.map((key) => {
              const list = unlogged.filter((c) => keyOf(c) === key);
              return (
                <tbody key={key}>
                  <tr className="ak-d-grp">
                    <th colSpan={4} scope="rowgroup">
                      <div className="ak-d-grp-head">
                        <b>{group === "date" ? day(key) : key}</b>
                        <span className="ak-d-cnt">{list.length}</span>
                      </div>
                    </th>
                  </tr>
                  {list.flatMap((c) => [
                    <tr key={c.path}>
                      <td>
                        <RecordTitle site={k.site} path={c.path} />
                        {c.superseded && (
                          <span className="ak-d-sub">Superseded by a newer claim</span>
                        )}
                      </td>
                      <td>
                        {group === "date" ? (
                          <>
                            {c.speaker ?? "Not recorded"}
                            {c.role && <span className="ak-d-muted"> · {c.role}</span>}
                          </>
                        ) : (
                          day(c.date)
                        )}
                      </td>
                      <td>
                        <Confidence value={c.confidence} />
                      </td>
                      <td className="ak-d-right">
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-expanded={drafting === c.path}
                          onClick={() => setDrafting(drafting === c.path ? "" : c.path)}
                        >
                          {drafting === c.path ? "Close draft" : "Draft log entry"}
                        </Button>
                      </td>
                    </tr>,
                    drafting === c.path && (
                      <tr key={`${c.path}:draft`} className="ak-d-draftrow">
                        <td colSpan={4}>
                          <DraftEntry k={k} claim={c} logPath={logPath(c)} />
                        </td>
                      </tr>
                    ),
                  ])}
                </tbody>
              );
            })}
          </table>
        )}
      </Section>
    </>
  );
}
