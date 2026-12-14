import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { NodeLink, NoteLink, Section, SectionBody, sectionStatus, Segmented, useViewParams } from "@rhizome/kit";
import { noteRef } from "./lib/queries.ts";
import type { ViewNodeRef } from "@rhizome/kit";
import { Button } from "@rhizome/ui";
import { REQUESTS, draftEntry, draftText } from "./lib/decision-requests.ts";
import { claimBody, logEntryKey } from "./lib/decisions.ts";
import type { Claim } from "./lib/decisions.ts";
import { isRestrictedSensitivityValue } from "./lib/modeling.ts";
import type { KbClaimRow } from "./lib/modeling.ts";
import { RecordTitle, useOwnRecord } from "./site/data.tsx";
import { ChatAction } from "./chat-action.tsx";
import { sentence } from "./lib/labels.ts";
import { ClaimLink, Confidence, LOG, Linked, day, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import type { Data } from "./decisions.tsx";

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
  const body = useOwnRecord(noteRef(claim.path), "... on Assertion { content }");
  return (
    <SectionBody status={sectionStatus(body)} what="the decision text">
      {() => {
        const content = body.data?.node?.content;
        return content == null ? (
          <p role="alert">Decision text unavailable.</p>
        ) : (
          <Draft k={k} claim={{ ...claim, ...claimBody(content) }} logPath={logPath} />
        );
      }}
    </SectionBody>
  );
}

function Draft({ k, claim, logPath }: { k: Shared; claim: Claim; logPath: string }) {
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
        <ChatAction label="Draft entry" prompt={REQUESTS.logDraft(claim, logPath)} />
        <ChatAction label="Append entry" prompt={REQUESTS.logAppend(claim, draftText(draft), logPath)} />
        <span className="ak-d-muted">The agent appends only after you name who confirmed it.</span>
      </div>
    </div>
  );
}

export function LogTab({
  k,
  decisions,
  nativeDecisions = [],
  inactiveNativeDecisions = [],
  logs,
  logged,
}: {
  k: Shared;
  decisions: Claim[];
  nativeDecisions?: KbClaimRow[];
  inactiveNativeDecisions?: KbClaimRow[];
  logs: Data["logs"];
  logged: Set<string>;
}) {
  const [group, setGroup] = useState("date");
  // A link to one entry (`item`, as `logEntryKey` spells it) opens the log scrolled to it.
  const params = useViewParams();
  const item = typeof params.item === "string" ? params.item : "";
  useEffect(() => {
    if (item)
      document
        .querySelector(`[data-log-entry="${CSS.escape(item)}"]`)
        ?.scrollIntoView({ block: "start" });
  }, [item]);
  const [drafting, setDrafting] = useState("");
  const log = logs
    .flatMap((file) => file.entries.map((entry, index) => ({ ...entry, path: file.path, index })))
    .sort((a, b) => b.date.localeCompare(a.date));
  const sortNative = (rows: KbClaimRow[]) =>
    [...rows].sort(
      (a, b) =>
        String(b.decidedOn ?? "").localeCompare(String(a.decidedOn ?? "")) ||
        String(a.kbId ?? a.id ?? "").localeCompare(String(b.kbId ?? b.id ?? "")),
    );
  const sortedNative = sortNative(nativeDecisions);
  const sortedInactiveNative = sortNative(inactiveNativeDecisions);
  const totalLogged = log.length + sortedNative.length;
  const logPath = (claim: Claim) => {
    const [product, ...others] = claim.products.filter((name) => name !== "*");
    const selected = k.product || (others.length === 0 ? product : undefined) || k.d.selectedProduct;
    if (selected && selected === k.d.selectedProduct) return `products/${selected}/${LOG}`;
    return logs.find((file) => selected && file.product === selected)?.path ?? LOG;
  };
  const unlogged = decisions.filter((c) => !logged.has(c.path));
  const showUnloggedSection = !(k.native?.isNative && unlogged.length === 0);
  const keyOf = (c: Claim) => (group === "date" ? c.date : c.speaker) ?? "Not recorded";
  const keys = uniq(unlogged.map(keyOf)).sort((a, b) =>
    group === "date"
      ? b.localeCompare(a)
      : unlogged.filter((c) => keyOf(c) === b).length -
          unlogged.filter((c) => keyOf(c) === a).length || a.localeCompare(b),
  );
  /** A decision's target by name, the id in its title; undefined when nothing resolves it. */
  const target = (tid: string) => {
    const rec = k.native?.byId.get(tid);
    if (rec?.ref?.notePath && rec.ref.kind)
      return (
        <NodeLink key={tid} node={rec.ref as ViewNodeRef} className="ak-prose-link" title={tid}>
          {rec.name || rec.title || rec.headline || tid}
        </NodeLink>
      );
    const path = k.pathOf(tid);
    return path ? <ClaimLink key={tid} k={k} slug={path} className="ak-prose-link" /> : undefined;
  };
  const said = (role: string) => unlogged.filter((c) => c.role === role).length;
  return (
    <>
      <Section
        title="Logged decisions"
        count={totalLogged}
        caption={
          sortedNative.length > 0 && logs.length === 0
            ? "Active decided approaches recorded in model/ (newest first)."
            : "Newest first. Append-only."
        }
        controls={logs.map((file) => <NoteLink key={file.path} path={file.path}>{file.path}</NoteLink>)}
        empty={
          totalLogged
            ? undefined
            : logs.length
              ? "No entries in these decision logs yet."
              : k.native?.isNative
                ? "No decided approaches recorded in model/ yet."
                : "This KB has no decisions.md."
        }
      >
        {() => (
          <ul className="ak-d-rows">
            {sortedNative.map((dec) => {
              const id = String(dec.kbId ?? dec.id ?? dec.notePath ?? "");
              const deciders = (dec.deciders ?? []).filter(Boolean).join(", ");
              const targets = (dec.objectIds ?? []).flatMap((tid) => target(tid) ?? []);
              return (
                <li key={`native:${id}`}>
                  <div className="ak-d-rh">
                    <span className="ak-d-b" title={id}>
                      {dec.ref?.notePath && dec.ref.kind ? (
                        <NodeLink node={dec.ref as ViewNodeRef} className="link-title">
                          {dec.headline || dec.title || id}
                        </NodeLink>
                      ) : (
                        dec.headline || dec.title || id
                      )}
                      {isRestrictedSensitivityValue(dec.sensitivity) && (
                        <>
                          {" "}
                          <span className="ak-tag ak-tag-risk">{sentence(dec.sensitivity)}</span>
                        </>
                      )}
                    </span>
                    <span className="ak-d-muted">
                      {dec.decidedOn ? day(dec.decidedOn) : "Date not recorded"}
                    </span>
                  </div>
                  <dl className="ak-d-kv">
                    {dec.statement && (
                      <>
                        <dt>Decided approach</dt>
                        <dd>
                          <Linked k={k} text={dec.statement} />
                        </dd>
                      </>
                    )}
                    {targets.length > 0 && (
                      <>
                        <dt>{dec.predicate === "resolves" ? "Resolves" : "Targets / rejected"}</dt>
                        <dd className="ak-d-list">{targets}</dd>
                      </>
                    )}
                    <dt>Revisit if</dt>
                    <dd>
                      {dec.reopeningCondition ? (
                        <Linked k={k} text={dec.reopeningCondition} />
                      ) : (
                        <Gap>Not recorded</Gap>
                      )}
                    </dd>
                    <dt>Confirmed by</dt>
                    <dd>{deciders || <Gap>Not confirmed yet</Gap>}</dd>
                  </dl>
                </li>
              );
            })}
            {log.map((e) => (
              <li
                key={`${e.path}:${e.index}`}
                data-log-entry={logEntryKey(e)}
                aria-current={item === logEntryKey(e) ? "true" : undefined}
                className={item === logEntryKey(e) ? "ak-d-current" : undefined}
              >
                <div className="ak-d-rh">
                  <span className="ak-d-b">{e.title}</span>
                  <span className="ak-d-muted">
                    {day(e.date)} · <NoteLink path={e.path}>{e.path}</NoteLink>
                  </span>
                </div>
                <dl className="ak-d-kv">
                  {e.why && (
                    <>
                      <dt>Why</dt>
                      <dd>
                        <Linked k={k} text={e.why} />
                      </dd>
                    </>
                  )}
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
      {sortedInactiveNative.length > 0 && (
        <details className="ak-fold">
          <summary>
            Superseded &amp; inactive decisions ({sortedInactiveNative.length})
          </summary>
          <ul className="ak-d-rows" style={{ marginTop: 10 }}>
            {sortedInactiveNative.map((dec) => {
              const id = String(dec.kbId ?? dec.id ?? dec.notePath ?? "");
              return (
                <li key={`inactive:${id}`}>
                  <div className="ak-d-rh">
                    <span className="ak-d-b" title={id}>
                      {dec.ref?.notePath && dec.ref.kind ? (
                        <NodeLink node={dec.ref as ViewNodeRef} className="link-title">
                          {dec.headline || dec.title || id}
                        </NodeLink>
                      ) : (
                        dec.headline || dec.title || id
                      )}{" "}
                      <span className="ak-tag ak-tag-muted">{dec.status || "inactive"}</span>
                    </span>
                    <span className="ak-d-muted">
                      {dec.decidedOn ? day(dec.decidedOn) : "Date not recorded"}
                    </span>
                  </div>
                  {dec.statement && (
                    <p className="ak-d-sub">
                      <Linked k={k} text={dec.statement} />
                    </p>
                  )}
                </li>
              );
            })}
          </ul>
        </details>
      )}
      {showUnloggedSection && (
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
      )}
    </>
  );
}
