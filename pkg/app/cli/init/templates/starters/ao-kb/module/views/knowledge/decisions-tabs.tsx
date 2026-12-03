// Open questions for meeting prep and scope calls with their options.
import { useEffect, useRef, useState } from "react";
import { NodeLink, Section, Segmented, useViewParams } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { REQUESTS } from "./lib/decision-requests.ts";
import { openQuestion, plain } from "./lib/decisions.ts";
import type { QuestionRow, ScopeCall } from "./lib/decisions.ts";
import { RecordTitle, plural } from "./site/data.tsx";
import { Request } from "./request.tsx";
import { CallButton, CallMark, ClaimLink, Gates, NOT_STATED, Options, day, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";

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
