/** The structure every model record page shares: connections, what we know, open questions. */
import type { ReactNode } from "react";
import { Diagram, NodeLink, Section, StatusMark, mermaid } from "@rhizome/kit";
import type { sectionStatus } from "@rhizome/kit";
import { ownerKey, refKey } from "../lib/knowledge.ts";
import { EVIDENCED_BY } from "../lib/model.ts";
import { MODEL_WORDS } from "../lib/relations.ts";
import { inWords, ownedByPerson, person, today } from "../lib/lenses.ts";
import { kindOf } from "../lib/model.ts";
import type { People } from "../lib/lenses.ts";
import { Record as ClaimLink } from "../parts.tsx";
import { evidenceLinks, fieldPath, linksOf, val, vals } from "./data.ts";
import type { Asks, Claim, ModelIndex, Own, Rec } from "./data.ts";

/** What a page knows about its record and the model around it. */
export type Ctx = {
  own: Own;
  index: ModelIndex;
  asks: Asks;
  label: (typeName: string) => string;
  /** `kind:key`, the token questions and scope calls use to name this record. */
  token: string;
};

// How a reference field reads as a sentence from the record that declares it.
const WORDS: Record<string, string> = {
  events: "starts on",
  timers: "starts on timer",
  emits: "emits",
  event: "emits",
  inputs: "reads",
  sources: "reads from",
  uses: "reads",
  writes: "writes",
  owns: "owns",
  checks: "checks",
  human_gate: "confirmed through",
  accuracy: "measured by",
  constraints: "bound by",
  service: "runs in",
  job: "dispatched by",
  deployable: "deployed on",
  hosts: "hosts",
  depends_on: "depends on",
  app: "in app",
  users: "for",
  user: "for",
  statuses: "moves to",
  capability: "serves",
  "regions[].components": "made of",
  subject: "shows",
  governed_by: "governed by",
  masked_for: "masked for",
};
export const fieldWords = (name: string) => {
  const path = fieldPath(name);
  return WORDS[path] ?? path.replace(/\[\]\./g, " ").replace(/[_-]+/g, " ");
};

export type Conn = { out: boolean; label: string; rec: Rec };
/** One-hop relationships in both directions: this record's own reference fields, other
 * records' reference fields that name it, and native edges neither field covers
 * (containment, nested paths). Claims are left to "What we know". */
export function connections({ own, index }: Ctx): Conn[] {
  const rows: Conn[] = [];
  const seen = new Set<string>();
  const covered = new Set<string>();
  const add = (out: boolean, label: string, rec: Rec | undefined) => {
    if (!rec || rec.key === own.key) return;
    covered.add(rec.key);
    const id = `${out}|${label}|${rec.key}`;
    if (!seen.has(id)) (rows.push({ out, label, rec }), seen.add(id));
  };
  for (const [name, f] of Object.entries(own.fields))
    for (const l of f.links)
      add(true, fieldWords(name), l.ref ? index.byKey.get(refKey(l.ref)) : undefined);
  for (const n of index.reverse.get(own.key) ?? []) add(false, fieldWords(n.field), n.from);
  for (const [out, edges] of [
    [true, own.out.edges],
    [false, own.in.edges],
  ] as const)
    for (const e of edges) {
      const rec = index.byKey.get(ownerKey(e.target));
      if (e.relation === EVIDENCED_BY || !rec || covered.has(rec.key)) continue;
      const words = MODEL_WORDS[e.relation];
      add(out, (words ? words[0] : e.relation).toLowerCase(), rec);
    }
  return rows;
}
/** Rows by direction, relation and kind, so one group never mixes kinds. */
const groups = (rows: Conn[]) => {
  const map = new Map<string, Conn[]>();
  for (const r of rows) {
    const key = `${r.out}|${r.label}|${r.rec.typeName}`;
    map.set(key, [...(map.get(key) ?? []), r]);
  }
  return [...map.values()];
};

/** The page's one-hop flowchart: incoming groups on the left, outgoing on the right. Each
 * relation's records sit in one row (a subgraph) behind a single labelled arrow, so the
 * chart grows by relation, not by record. */
function connectionsChart(own: Own, rows: Conn[], kind: (typeName: string) => string) {
  const PER_GROUP = 3;
  const self = mermaid.id(own.key);
  const lines = [`flowchart LR`, `${self}(["${mermaid.text(own.title)}"])`];
  const links: Record<string, Own["ref"]> = { [self]: own.ref };
  for (const group of groups(rows)) {
    const { out, label, rec: first } = group[0];
    const box = mermaid.id(`${own.key}|${out}|${label}|${first.typeName}`);
    lines.push(`subgraph ${box} ["${mermaid.text(kind(first.typeName))}"]`, "direction TB");
    for (const { rec } of group.slice(0, PER_GROUP)) {
      const id = mermaid.id(`${box}|${rec.key}`);
      lines.push(`${id}["${mermaid.text(rec.title)}"]`);
      links[id] = rec.ref;
    }
    if (group.length > PER_GROUP) lines.push(`${box}_more["+${group.length - PER_GROUP} more"]`);
    lines.push(
      "end",
      out
        ? `${self} -->|${mermaid.text(label)}| ${box}`
        : `${box} -->|${mermaid.text(label)}| ${self}`,
    );
  }
  return { source: lines.join("\n"), links };
}

export function RecLink({ rec, children }: { rec: Rec; children?: ReactNode }) {
  return (
    <NodeLink className="link-title" node={rec.ref}>
      {children ?? inWords(rec.title)}
    </NodeLink>
  );
}
/** The AO key when the title does not already show it. */
export function Key({ rec }: { rec: Rec }) {
  return rec.aoValue && rec.aoValue !== rec.title ? (
    <span className="ak-key">{rec.aoValue}</span>
  ) : null;
}
/** A linked record with an optional line under it. */
export function Item({ rec, note, aside }: { rec: Rec; note?: ReactNode; aside?: ReactNode }) {
  return (
    <li className="ak-r-item">
      <span className="ak-r-item-main">
        <RecLink rec={rec} /> <Key rec={rec} />
      </span>
      {aside && <span className="ak-r-item-aside">{aside}</span>}
      {/* A record titled by its own statement has already said it. */}
      {note && note !== rec.title && <span className="ak-r-item-note">{note}</span>}
    </li>
  );
}
export function Items({
  recs,
  note,
  aside,
}: {
  recs: Rec[];
  note?: (r: Rec) => ReactNode;
  aside?: (r: Rec) => ReactNode;
}) {
  return recs.length ? (
    <ul className="ak-r-items">
      {recs.map((r) => (
        <Item key={r.key} rec={r} note={note?.(r)} aside={aside?.(r)} />
      ))}
    </ul>
  ) : (
    <span className="ak-r-none">None recorded</span>
  );
}
/** One labelled row in a record's contract or facts. */
export function Row({ label, children }: { label: ReactNode; children?: ReactNode }) {
  return (
    <div className="ak-r-row">
      <dt>{label}</dt>
      <dd>{children ?? <span className="ak-r-none">Not recorded</span>}</dd>
    </div>
  );
}
/** A typed text value, or nothing when it is empty. */
export const Text = ({ value }: { value?: string | null }) =>
  value ? <p className="ak-r-text">{value}</p> : null;

export function Connections({ ctx }: { ctx: Ctx }) {
  const rows = connections(ctx);
  const chart = connectionsChart(ctx.own, rows, ctx.label);
  const truncated = ctx.own.out.truncated || ctx.own.in.truncated;
  const side = (out: boolean) => groups(rows.filter((r) => r.out === out));
  return (
    <Section
      title="Connections"
      count={new Set(rows.map((r) => r.rec.key)).size}
      caption={
        truncated
          ? "More native edges than one read returns; the edge-only rows may be incomplete."
          : "One hop in both directions, from typed reference fields and native edges."
      }
      empty={rows.length ? undefined : "No other model record names this one, and it names none."}
    >
      {() => (
        <>
          <Diagram
            label={`Connections of ${ctx.own.title}`}
            source={chart.source}
            links={chart.links}
            className="ak-r-chart ak-r-sides-chart"
          />
          <div className="ak-r-sides">
            {[true, false].map((out) =>
              side(out).length ? (
                <div key={String(out)}>
                  <h3 className="ak-r-subhead">{out ? "This record names" : "Named by"}</h3>
                  <dl className="ak-r-rows">
                    {side(out).map((group) => (
                      <Row
                        key={`${group[0].label}|${group[0].rec.typeName}`}
                        label={
                          <>
                            {group[0].label}{" "}
                            <span className="ak-r-kind">· {ctx.label(group[0].rec.typeName)}</span>
                          </>
                        }
                      >
                        <ul className="ak-r-chips">
                          {group.map(({ rec }) => (
                            <li key={rec.key}>
                              <RecLink rec={rec} />
                            </li>
                          ))}
                        </ul>
                      </Row>
                    ))}
                  </dl>
                </div>
              ) : null,
            )}
          </div>
        </>
      )}
    </Section>
  );
}

const CONFIDENCE = [
  { name: "validated", label: "Validated", tone: "success" },
  { name: "hypothesis", label: "Hypothesis", tone: "progress" },
  { name: "guess", label: "Guess", tone: "warning" },
];
const rank = (c?: string | null) => {
  const i = CONFIDENCE.findIndex((v) => v.name === c);
  return i < 0 ? CONFIDENCE.length : i;
};
export const Confidence = ({ value }: { value?: string | null }) =>
  value ? (
    <StatusMark value={value} values={CONFIDENCE} />
  ) : (
    <span className="ak-r-none">Not recorded</span>
  );
export function ClaimRow({ claim, id, label }: { claim?: Claim; id: string; label?: ReactNode }) {
  return (
    <li className="ak-r-item">
      <span className="ak-r-item-main">
        {label && <span className="ak-r-kind">{label} </span>}
        {claim ? (
          <ClaimLink record={claim} />
        ) : (
          <span className="text-risk">No claim with this ID</span>
        )}
      </span>
      <span className="ak-r-item-aside">
        {claim ? <Confidence value={claim.confidence} /> : null}
      </span>
      <span className="ak-r-item-note">
        <span className="ak-key">{id}</span>
        {claim?.kind && <> · {claim.kind}</>}
      </span>
    </li>
  );
}

/** The claims the record cites as evidence (`evidenceLinks`), strongest first. */
export function WhatWeKnow({
  own,
  claims,
  status,
}: {
  own: Own;
  claims?: Map<string, Claim>;
  status: ReturnType<typeof sectionStatus>;
}) {
  const links = evidenceLinks(own);
  const rows = links
    .map((l) => ({ id: l.value, claim: l.ref ? claims?.get(l.ref.notePath) : undefined }))
    .sort((a, b) => rank(a.claim?.confidence) - rank(b.claim?.confidence));
  const validated = rows.filter((r) => r.claim?.confidence === "validated").length;
  return (
    <Section
      title="What we know"
      count={rows.length}
      caption={
        rows.length && claims
          ? `${validated} of ${rows.length} validated. Claims the record cites as evidence.`
          : undefined
      }
      status={status}
      what="claims"
      empty={rows.length ? undefined : "No claims recorded for this record."}
    >
      {() => (
        <ul className="ak-r-items">
          {/* A claim listed twice keeps both rows, so the key is its position. */}
          {rows.map((r, i) => (
            <ClaimRow key={`${i}:${r.id}`} id={r.id} claim={r.claim} />
          ))}
        </ul>
      )}
    </Section>
  );
}

const ALIASES: Record<string, string> = { auth: "auth-scheme" };
const tokenMatches = (token: string, candidate: string) => {
  const [tag, ...rest] = candidate.split(":");
  return `${ALIASES[tag] ?? tag}:${rest.join(":")}` === token;
};
/** Open questions (`gates`), scope calls (`touches`, `governs`) and the record's own gate. */
export function openQuestions({ own, index, asks, token }: Ctx, closed?: Set<string>) {
  const questions = asks.questions
    .filter((q) => q.gates.some((g) => tokenMatches(token, g)))
    .flatMap((q) => {
      const rec = index.byKey.get(q.key);
      const claimId = q.claimId ?? rec?.title;
      return rec && claimId && !closed?.has(claimId) ? [{ rec, claimId }] : [];
    });
  const scope = (index.byKind.get("scope-question") ?? []).filter(
    (s) =>
      !val(s, "decision") && !val(s, "settled") &&
      (vals(s, "touches").some((t) => tokenMatches(token, t)) ||
        linksOf(s, "governs").some((l) => l.ref && refKey(l.ref) === own.key)),
  );
  // The record's own gate, unless a question that gates it already names the same claim.
  const gated = val(own, "gated_by");
  const gate = gated && !closed?.has(gated) && !questions.some((q) => q.claimId === gated)
    ? gated
    : undefined;
  return {
    questions,
    scope,
    gate,
    claimIds: [...questions.map((q) => q.claimId), ...(gate ? [gate] : [])],
  };
}
export function OpenQuestions({
  ctx, open, claims, status,
}: {
  ctx: Ctx;
  open: ReturnType<typeof openQuestions>;
  claims?: Map<string, Claim>;
  status?: ReturnType<typeof sectionStatus>;
}) {
  const { questions, scope, gate } = open;
  const count = questions.length + scope.length + (gate ? 1 : 0);
  return (
    <Section
      title="Open questions"
      count={status && status.status !== "ready" ? undefined : count}
      status={status}
      what="open questions"
      caption={
        count
          ? "Questions whose gates name this record, scope calls that touch it, and its own gate."
          : undefined
      }
      empty={count ? undefined : "No open question or scope call names this record."}
    >
      {() => (
        <ul className="ak-r-items">
          {gate && <ClaimRow id={gate} claim={claims?.get(gate)} label="Gated by" />}
          {questions.map(({ rec, claimId }) => (
            <li key={rec.key} className="ak-r-item">
              <span className="ak-r-item-main">
                {claims?.get(claimId) ? (
                  <ClaimLink record={claims.get(claimId)!} />
                ) : (
                  <RecLink rec={rec} />
                )}
              </span>
              <span className="ak-r-item-aside">
                <RecLink rec={rec}>Open question</RecLink>
              </span>
              <span className="ak-r-item-note">
                <span className="ak-key">{claimId}</span>
                {val(rec, "note") && <> · {val(rec, "note")}</>}
              </span>
            </li>
          ))}
          {scope.map((s) => (
            <Item
              key={s.key}
              rec={s}
              aside={
                <>
                  {ctx.label(s.typeName)} ·{" "}
                  {val(s, "settled")
                    ? `settled by ${val(s, "settled")}`
                    : (val(s, "agreement") ?? "open")}
                </>
              }
              note={val(s, "q")}
            />
          ))}
        </ul>
      )}
    </Section>
  );
}

/** The record's header facts from its typed values: where it stands, then who owes it and when. */
export function headerFacts(
  own: Own,
  people?: People,
): { label: string; value: string; tone?: "risk" }[] {
  const status = val(own, "status"),
    due = val(own, "due"),
    owner = val(own, "owner"),
    when = val(own, "when");
  const late = !!due && due < today() && status !== "done" && status !== "closed";
  return [
    { label: "horizon", value: val(own, "horizon") },
    { label: "status", value: status },
    { label: "agreement", value: val(own, "agreement") },
    { label: "stage", value: val(own, "stage") },
    { label: "kind", value: val(own, "kind") },
    { label: "owner", value: owner && (ownedByPerson(own.kind) ? person(owner, people) : owner) },
    {
      label: late ? "due (overdue)" : "due",
      value: due,
      tone: late ? ("risk" as const) : undefined,
    },
    { label: "when", value: when?.replace(/-/g, " ") },
    { label: "triage", value: val(own, "triage") },
  ].filter((f): f is { label: string; value: string; tone: "risk" | undefined } => !!f.value);
}
export const kindLabel = (typeName: string) =>
  kindOf(typeName)
    .replace(/-/g, " ")
    .replace(/^./, (c) => c.toUpperCase());
