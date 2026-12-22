/** What every model record's description shares: its connections, its open questions, its facts. */
import type { ReactNode } from "react";
import { NodeLink, mermaid } from "@rhizome/kit";
import { ownerKey, refKey } from "../lib/knowledge.ts";
import { EVIDENCED_BY, isOpenFollowUpStatus, kindOf } from "../lib/model.ts";
import { MODEL_WORDS } from "../lib/relations.ts";
import { manyOf } from "../lib/labels.ts";
import { inWords, ownedByPerson, person, today } from "../lib/lenses.ts";
import type { People } from "../lib/lenses.ts";
import { fieldPath, linksOf, val, vals } from "./data.ts";
import type { Own, Rec } from "./data.ts";
import type { Ctx } from "./kind-parts.tsx";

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
  flows: "used in",
  screens: "shown on",
  "regions[].components": "made of",
  subject: "shows",
  governed_by: "governed by",
  masked_for: "masked for",
};
const fieldWords = (name: string) => {
  const path = fieldPath(name);
  return WORDS[path] ?? path.replace(/\[\]\./g, " ").replace(/[_-]+/g, " ");
};

type Conn = { out: boolean; label: string; rec: Rec };
/** One-hop relationships in both directions: this record's own reference fields, other
 * records' reference fields that name it, and native edges neither field covers
 * (containment, nested paths). Claims are left to "What it rests on". */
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
export function connectionsChart(own: Own, rows: Conn[], kind: (typeName: string) => string) {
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

/** A connection said from this record's side: "Reads", or "Reads it" for one that names this. */
const INBOUND: Record<string, string> = {
  "in app": "In it",
  "made of": "Made of it",
  "measured by": "Measured by it",
  shows: "Shows it",
  from: "Starts here",
  to: "Ends here",
  stage: "This is its stage",
};
export const connWords = ({ out, label }: Pick<Conn, "out" | "label">, kind: string) => {
  const words = label.replace(/^./, (c) => c.toUpperCase());
  if (out) return words;
  // A field named for this record's own kind is a noun: "This is its boundary".
  const own = kind.replace(/-/g, " ");
  if (label === own) return `This is its ${label}`;
  if (label === manyOf(own)) return `This is one of its ${label}`;
  return INBOUND[label] ?? `${words} it`;
};

export const RecLink = ({ rec, children }: { rec: Rec; children?: ReactNode }) => (
  <NodeLink node={rec.ref as never}>{children ?? inWords(rec.title)}</NodeLink>
);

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
      !val(s, "decision") &&
      !val(s, "settled") &&
      (vals(s, "touches").some((t) => tokenMatches(token, t)) ||
        linksOf(s, "governs").some((l) => l.ref && refKey(l.ref) === own.key)),
  );
  // The record's own gate, unless a question that gates it already names the same claim.
  const gated = val(own, "gated_by");
  const gate =
    gated && !closed?.has(gated) && !questions.some((q) => q.claimId === gated) ? gated : undefined;
  return {
    questions,
    scope,
    gate,
    claimIds: [...questions.map((q) => q.claimId), ...(gate ? [gate] : [])],
  };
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
  const late = !!due && due < today() && isOpenFollowUpStatus(status);
  return [
    { label: "horizon", value: val(own, "horizon") },
    { label: "status", value: status },
    { label: "agreement", value: val(own, "agreement") },
    { label: "stage", value: val(own, "stage") },
    { label: "kind", value: val(own, "kind") },
    { label: "owner", value: owner && (ownedByPerson(own.kind) ? person(owner, people) : owner) },
    {
      label: "due",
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
