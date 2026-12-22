/** What the kinds' descriptions share: the kinds they name, small readers, and the parts a record's
 * page and leaf are made of. */
import type { ReactNode } from "react";
import type { LeafFact } from "@rhizome/kit";
import { ownerKey } from "../lib/knowledge.ts";
import { inWords } from "../lib/lenses.ts";
import { entries, scalars } from "../lib/model.ts";
import type { SourceValue } from "../lib/model.ts";
import { findByKey } from "./data.ts";
import type { Asks, Claim, ModelIndex, Own, Rec } from "./data.ts";

/** The AO kinds that get a description of their own, by the name used here. */
export const T = {
  agent: "agent",
  action: "action",
  app: "app",
  collection: "collection",
  component: "component",
  connection: "connection",
  enumType: "enum",
  event: "event",
  flow: "flow",
  indicator: "indicator",
  job: "worker-job",
  node: "node",
  screen: "screen",
  service: "service",
  set: "status-set",
  transition: "transition",
  user: "user",
  nonUser: "non-user",
};

/** What a description knows about its record and the model around it. */
export type Ctx = {
  own: Own;
  index: ModelIndex;
  asks: Asks;
  label: (typeName: string) => string;
  /** `kind:key`, the token questions and scope calls use to name this record. */
  token: string;
};

/** One thing a part names. A record opens its own leaf; `leaf` is for one that is not a record. */
export type Line = {
  id: string;
  rec?: Rec;
  /** The note it stands for, when it is not a model record. */
  ref?: Claim["ref"];
  mark?: ReactNode;
  title: ReactNode;
  /** What it is, in a word or two. */
  what?: ReactNode;
  /** How it stands. */
  state?: ReactNode;
  detail?: ReactNode;
  leaf?: () => ReactNode;
};
export type Part = { id: string; title: string; rows: Line[]; note?: ReactNode };
export type Fact = LeafFact & { wide?: boolean };
/** What a kind adds to the shared description. */
export type KindSays = {
  /** What is missing that should not be, in a sentence. */
  missing?: string[];
  facts?: Fact[];
  parts: Part[];
};

export const join = (...parts: (string | undefined | null | false)[]) =>
  parts.filter(Boolean).join(", ");
/** Records reached through native edges of one relation, optionally only of one kind. */
export const edged = (ctx: Ctx, out: boolean, relation: string, kind?: string) =>
  (out ? ctx.own.out : ctx.own.in).edges.flatMap((e) => {
    const rec = e.relation === relation ? ctx.index.byKey.get(ownerKey(e.target)) : undefined;
    return rec && (!kind || rec.kind === kind) ? [rec] : [];
  });
export const unique = (recs: Rec[]) => [...new Map(recs.map((r) => [r.key, r])).values()];
export const entry = (value: SourceValue | null | undefined, key: string) =>
  entries(value).find((e) => e.key === key)?.value;
export const text = (value: SourceValue | null | undefined, key: string) =>
  scalars(entry(value, key)).join(", ");
/** People by name, where the model stores their codes. */
export const namesOf = (index: ModelIndex, codes: string[]) =>
  codes.map((code) => findByKey(index, T.user, code)?.title ?? code).join(", ");

type Say = { what?: (r: Rec) => ReactNode; detail?: (r: Rec) => ReactNode };
export const recLine = (r: Rec, say: Say = {}): Line => {
  const detail = say.detail?.(r);
  return {
    id: r.key,
    rec: r,
    title: inWords(r.title),
    what: say.what?.(r),
    // A record titled by its own statement has already said it.
    detail: detail && detail !== r.title ? detail : undefined,
  };
};
/** The records of one labelled relation. */
export const part = (id: string, title: string, recs: Rec[], say?: Say): Part => ({
  id,
  title,
  rows: unique(recs).map((r) => recLine(r, say)),
});
