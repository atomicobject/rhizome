/** What the dedicated kind sections share: the kinds they name, and small readers and marks. */
import type { ReactNode } from "react";
import { Section } from "@rhizome/kit";
import { ownerKey } from "../lib/knowledge.ts";
import { entries, scalars } from "../lib/model.ts";
import type { SourceValue } from "../lib/model.ts";
import type { Rec } from "./data.ts";
import type { Ctx } from "./shared.tsx";

/** The AO kinds that get dedicated sections, by the name used here. */
export const T = {
  agent: "agent",
  action: "action",
  app: "app",
  collection: "collection",
  component: "component",
  connection: "connection",
  endpoint: "endpoint",
  enumType: "enum",
  event: "event",
  flow: "flow",
  indicator: "indicator",
  job: "worker-job",
  node: "node",
  notification: "notification",
  quality: "quality",
  requirement: "requirement",
  screen: "screen",
  service: "service",
  set: "status-set",
  status: "status",
  transition: "transition",
  user: "user",
  nonUser: "non-user",
};

export const join = (...parts: (string | undefined | null | false)[]) =>
  parts.filter(Boolean).join(" · ");
export const Risk = ({ children }: { children: ReactNode }) => (
  <span className="text-risk">{children}</span>
);
export const Code = ({ children }: { children?: ReactNode }) =>
  children ? <code className="ak-key">{children}</code> : null;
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

export function Contract({
  title,
  caption,
  children,
}: {
  title: string;
  caption?: string;
  children: ReactNode;
}) {
  return (
    <Section title={title} caption={caption}>
      <dl className="ak-r-rows ak-r-contract">{children}</dl>
    </Section>
  );
}
