// The shared shell of every model record page: kind chip, title, facts, summary,
// "Needs attention", the kind's body, an aside (decisions, evidence, code, concepts), and the
// record's authored fields collapsed at the bottom. Sections with nothing to show do not render.
import { useState } from "react";
import type { ReactNode } from "react";
import { Fact, Facts, NodeLink, RecordPage } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ChatAction, ChatTray } from "./chat-action.tsx";
import { RelatedFollowUps } from "./follow-ups.tsx";
import { plural, sentence } from "./lib/labels.ts";
import { conceptsOf, decisionsFor, evidenceFor, ids, idOf, nameOf } from "./lib/records.ts";
import type { EvidenceRow, FoundRecord, Snapshot } from "./lib/records.ts";
import type { KbClaimRow, KbRecordBase } from "./lib/modeling.ts";
import "./record-page.css";

export type Field = { name: string; values: string[] };
type Named = KbRecordBase & { name?: string | null; headline?: string | null };

export const fieldValues = (fields: Field[] | undefined, name: string) =>
  fields?.find((f) => f.name === name)?.values.filter(Boolean) ?? [];

/** A record's title as a link to its page, or plain text when it has no node. */
export function RecLink({ record, children, className = "rp-link" }: { record?: Named | null; children?: ReactNode; className?: string }) {
  const text = children ?? nameOf(record);
  if (record?.ref?.notePath && record.ref.kind)
    return (
      <NodeLink node={record.ref as ViewNodeRef} className={className} title={idOf(record) || undefined}>
        {text}
      </NodeLink>
    );
  return <span>{text}</span>;
}

/** A list of record links separated by dots. */
export function Links({ records }: { records: Named[] }) {
  return (
    <>
      {records.map((r, i) => (
        <span key={idOf(r) || i}>
          {i > 0 && <span className="rp-faint"> · </span>}
          <RecLink record={r} />
        </span>
      ))}
    </>
  );
}

export function Sev({ value, suffix = "" }: { value?: string | null; suffix?: string }) {
  const v = (value ?? "").trim().toLowerCase();
  if (!v) return null;
  return <span className={`rp-sev rp-sev-${v}`}>{sentence(v)}{suffix}</span>;
}

export const Gap = ({ children }: { children: ReactNode }) => <span className="rp-gap">{children}</span>;

export function Icon({ name }: { name: "person" | "link" | "rule" | "hand" | "check" | "clock" | "cross" | "down" | "code" | "file" }) {
  const paths: Record<string, ReactNode> = {
    person: <><path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2" /><circle cx="12" cy="7" r="4" /></>,
    link: <><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71" /><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71" /></>,
    rule: <path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z" />,
    hand: <><path d="M18 11V6a2 2 0 0 0-4 0v5" /><path d="M14 10V4a2 2 0 0 0-4 0v6" /><path d="M10 10.5V6a2 2 0 0 0-4 0v8" /><path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.86-5.99-2.34l-3.6-3.6a2 2 0 0 1 2.83-2.82L7 15" /></>,
    check: <path d="M20 6 9 17l-5-5" />,
    clock: <><circle cx="12" cy="12" r="9" strokeDasharray="3 3" /></>,
    cross: <><path d="M18 6 6 18" /><path d="m6 6 12 12" /></>,
    down: <><path d="M12 5v14" /><path d="m19 12-7 7-7-7" /></>,
    code: <><path d="m16 18 6-6-6-6" /><path d="m8 6-6 6 6 6" /></>,
    file: <><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z" /><path d="M14 2v4a2 2 0 0 0 2 2h4" /></>,
  };
  return (
    <svg className="rp-icon" viewBox="0 0 24 24" aria-hidden="true">
      {paths[name]}
    </svg>
  );
}

/** One check's state as an icon and a word. */
export function CheckMark({ state }: { state: "passing" | "failing" | "not run" | "no check" }) {
  if (state === "passing") return <span className="rp-ok"><Icon name="check" />Passing</span>;
  if (state === "failing") return <span className="rp-bad"><Icon name="cross" />Failing</span>;
  if (state === "no check") return <span className="rp-muted">No check</span>;
  return <span className="rp-muted"><Icon name="clock" />Not run</span>;
}

/** A heading with an optional count and a right-side note. */
export function Block({ title, count, note, children, className }: { title: ReactNode; count?: number; note?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={`rp-sec ${className ?? ""}`}>
      <h2 className="rp-sec-h">
        {title}
        {count !== undefined && <span className="rp-cnt">{count}</span>}
        {note && <span className="rp-sec-note">{note}</span>}
      </h2>
      {children}
    </section>
  );
}

/** `tally` is the singular noun the heading counts the row under: "open risk", "gap". */
export type AttentionRow = { key: string; tally: string; label: ReactNode; what: ReactNode; meta?: ReactNode };

/** What is wrong with the record, most serious first; three rows until "See all". */
export function Attention({ rows, cap = 3 }: { rows: AttentionRow[]; cap?: number }) {
  const [all, setAll] = useState(false);
  if (!rows.length) return null;
  const shown = all ? rows : rows.slice(0, cap);
  return (
    <div className="rp-attn" role="region" aria-label="Needs attention">
      <div className="rp-attn-h">
        <span>
          Needs attention
          {[...new Set(rows.map((r) => r.tally))].map((t) => (
            <span key={t} className="rp-faint"> · {plural(rows.filter((r) => r.tally === t).length, t)}</span>
          ))}
        </span>
        {rows.length > cap && (
          <button type="button" className="rp-more" onClick={() => setAll(!all)} aria-expanded={all}>
            {all ? "Show fewer" : `See all ${rows.length}`}
          </button>
        )}
      </div>
      {shown.map((r) => (
        <div className="rp-attn-row" key={r.key}>
          <span className="rp-attn-lbl">{r.label}</span>
          <div className="rp-attn-what">
            {r.what}
            {r.meta && <span className="rp-attn-meta">{r.meta}</span>}
          </div>
        </div>
      ))}
    </div>
  );
}

/** An open risk as an attention row. */
export const riskRow = (c: KbClaimRow, meta?: ReactNode): AttentionRow => ({
  key: idOf(c),
  tally: `${(c.severity || "open").toLowerCase()} ${c.kind === "tension" && c.subkind !== "risk" ? "tension" : "risk"}`,
  label: <Sev value={c.severity || "open"} suffix={c.kind === "tension" && c.subkind !== "risk" ? " tension" : " risk"} />,
  what: <RecLink record={c} className="rp-title-link" />,
  meta,
});

function AsideList({ title, items, cap = 3 }: { title: string; items: { key: string; body: ReactNode; meta?: ReactNode }[]; cap?: number }) {
  const [all, setAll] = useState(false);
  if (!items.length) return null;
  const shown = all ? items : items.slice(0, cap);
  return (
    <section className="rp-aside-sec">
      <h3 className="rp-aside-h">
        {title} {items.length > 1 && <span className="rp-cnt">{items.length}</span>}
      </h3>
      <ul className="rp-alist">
        {shown.map((i) => (
          <li key={i.key}>
            {i.body}
            {i.meta && <span className="rp-m">{i.meta}</span>}
          </li>
        ))}
        {items.length > cap && (
          <li>
            <button type="button" className="rp-more rp-faint" onClick={() => setAll(!all)} aria-expanded={all}>
              {all ? "Show fewer" : `${items.length - cap} more`}
            </button>
          </li>
        )}
      </ul>
    </section>
  );
}

const claimMeta = (c?: KbClaimRow) =>
  c ? [c.kind && c.kind !== "assertion" ? sentence(c.subkind || c.kind) : "", c.provenanceSpeaker].filter(Boolean).join(" · ") : "";

export function EvidenceAside({ rows }: { rows: EvidenceRow[] }) {
  return (
    <AsideList
      title="Evidence"
      items={rows.map((e) => ({ key: e.id, body: <RecLink record={e.record} />, meta: claimMeta(e.claim) || (e.assertion ? "Assertion" : "") }))}
    />
  );
}

export function RecordsAside({ title, records, meta }: { title: string; records: Named[]; meta?: (r: Named) => ReactNode }) {
  return <AsideList title={title} cap={5} items={records.map((r, i) => ({ key: idOf(r) || String(i), body: <RecLink record={r} />, meta: meta?.(r) }))} />;
}

const HIDDEN_FIELDS = /Ids$/;
function AllFields({ fields }: { fields?: Field[] }) {
  const shown = (fields ?? []).filter((f) => f.values.some(Boolean) && !(HIDDEN_FIELDS.test(f.name) && fields?.some((g) => g.name === f.name.replace(/Ids$/, "") || g.name === f.name.replace(/Ids$/, "s"))));
  if (!shown.length) return null;
  return (
    <details className="rp-raw">
      <summary>
        All fields <span className="rp-faint">{shown.map((f) => f.name).join(", ")}</span>
      </summary>
      <dl>
        {shown.map((f) => (
          <div key={f.name}>
            <dt>{f.name}</dt>
            <dd>{f.values.join(", ")}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}

/** The ask an agent gets from a record page's header action. */
export function recordPrompt(task: string, kind: string, found: FoundRecord, ask: string) {
  const r = found.row as Named;
  return `${task}: the ${kind.toLowerCase()} "${nameOf(r)}" (id ${idOf(r)}, in ${r.ref?.notePath ?? r.notePath ?? "the KB model"}). ${ask} Use the kb skill; cite the model records and sources you rely on.`;
}

export type ShellProps = {
  snap: Snapshot;
  found: FoundRecord;
  fields?: Field[];
  chip: string;
  tone?: string;
  title: string;
  facts: ReactNode[];
  summary?: string | null;
  callout?: ReactNode;
  attention?: AttentionRow[];
  action: { label: string; ask: string };
  /** Replaces the header's one action, for a record kind with requests of its own. */
  actions?: ReactNode;
  /** Aside sections before the shared ones. */
  asideTop?: ReactNode;
  /** How many rows `asideTop` shows; the aside column is dropped when nothing fills it. */
  asideTopCount?: number;
  /** Ids whose decisions and evidence the aside lists; the record's own id by default. */
  scope?: string[];
  /** `false` hides the aside's evidence (the body shows it). */
  evidence?: EvidenceRow[] | false;
  /** A trail above the header, for a record kind that lives on a list. */
  crumbs?: ReactNode;
  children?: ReactNode;
};

export function Shell(p: ShellProps) {
  const id = idOf(p.found.row);
  const scope = p.scope ?? [id];
  const row = p.found.row as { conceptIds?: string[] | null; evidenceIds?: string[] | null };
  const decisions = decisionsFor(p.snap, scope).filter((d) => idOf(d) !== id);
  const evidence = p.evidence === false ? [] : (p.evidence ?? evidenceFor(p.snap, scope, ids(row.evidenceIds)));
  const concepts = conceptsOf(p.snap, ids(row.conceptIds));
  const code = fieldValues(p.fields, "codeRefs");
  const facts = p.facts.filter(Boolean);
  const prompt = recordPrompt(p.action.label, p.chip, p.found, p.action.ask);
  const hasAside = !!(p.asideTopCount || decisions.length || evidence.length || code.length || concepts.length);
  const aside = hasAside && (
    <>
      {p.asideTop}
      <RecordsAside title="Decisions" records={decisions} meta={(d) => ids((d as KbClaimRow).deciders).join(", ")} />
      <EvidenceAside rows={evidence} />
      {code.length > 0 && (
        <section className="rp-aside-sec">
          <h3 className="rp-aside-h">Code</h3>
          <ul className="rp-alist rp-code">
            {code.map((c) => (
              <li key={c}>
                <Icon name="code" />
                <code>{c}</code>
              </li>
            ))}
          </ul>
        </section>
      )}
      {concepts.length > 0 && (
        <section className="rp-aside-sec">
          <h3 className="rp-aside-h">Concepts</h3>
          <p className="rp-inline">
            <Links records={concepts} />
          </p>
        </section>
      )}
    </>
  );
  return (
    <main className="ak-page rp-page">
      {p.crumbs}
      <RecordPage
        className="rp-record"
        wrapTitle
        kind={<span className={`rp-kind rp-kind-${p.tone ?? "other"}`}>{p.chip}</span>}
        title={p.title}
        facts={
          facts.length > 0 && (
            <Facts>
              {facts.map((f, i) => (
                <Fact key={i}>{f}</Fact>
              ))}
            </Facts>
          )
        }
        actions={p.actions ?? <ChatAction label={p.action.label} prompt={prompt} item={{ id, title: p.title, task: p.action.label, prompt }} />}
        aside={aside || undefined}
      >
        {p.summary && <p className="rp-lede">{p.summary}</p>}
        {p.callout}
        <Attention rows={p.attention ?? []} />
        {p.children}
        <RelatedFollowUps here={(l) => l.id === id} />
      </RecordPage>
      <AllFields fields={p.fields} />
      <ChatTray />
    </main>
  );
}

