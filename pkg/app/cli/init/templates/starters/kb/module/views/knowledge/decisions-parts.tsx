// What every Decisions tab shares: what a tab knows, how names resolve to records, and the lines
// a leaf lists claims, model rows and options with.
import type { ReactNode } from "react";
import { LeafItem, NodeLink } from "@rhizome/kit";
import type { SectionStatus, ViewNodeRef } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import type { ModelRow } from "./lib/lenses.ts";
import type { Claim, Conflict, ScopeCall } from "./lib/decisions.ts";
import type { NativeModelSnapshotResult } from "./lib/modeling.ts";
import { sentence } from "./lib/labels.ts";
import { KindMark, LeafLink, PageLink } from "./leaves.tsx";
import { DateValue } from "./parts.tsx";
import { modelName } from "./delivery-parts.tsx";
import type { Data } from "./decisions.tsx";

export const LOG = "decisions.md";
export const uniq = <T,>(xs: T[]) => [...new Set(xs)];

/** What every tab shares: the data, the product filter, and how names resolve to records. */
export type Shared = {
  site: Site;
  d: Data;
  product: string;
  rowOf: Map<string, ModelRow>;
  /** A wikilink target or file stem to the record's path. */
  pathOf: (target: string) => string | undefined;
  expand: (name: string) => string;
  native: NativeModelSnapshotResult;
  /** The product menu, for the tab's own line of filters. */
  products?: ReactNode;
  /** The reads behind the tab, and what they left out. */
  status?: SectionStatus;
  partial?: string;
};

/** Text with its `[[target|label]]` links opened as the records they name. */
export function Linked({ k, text }: { k: Shared; text: string }) {
  const parts: ReactNode[] = [];
  let at = 0;
  for (const m of text.matchAll(/\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|([^\]]+))?\]\]/g)) {
    parts.push(text.slice(at, m.index));
    parts.push(
      <ClaimName key={m.index} k={k} slug={m[1].trim()}>
        {m[2]}
      </ClaimName>,
    );
    at = m.index! + m[0].length;
  }
  parts.push(text.slice(at));
  return <>{parts}</>;
}

/** A claim or source by slug or path, as a link to its record. */
export function ClaimName({
  k,
  slug,
  children,
}: {
  k: Shared;
  slug: string;
  children?: ReactNode;
}) {
  const path = k.d.claimOf(slug)?.path ?? k.pathOf(slug);
  const record = path && k.site.byPath.get(path);
  return record ? (
    <LeafLink record={record}>{children}</LeafLink>
  ) : (
    <span className={children ? undefined : "ak-key"}>{children ?? slug}</span>
  );
}

/** Who said a claim: the named speaker with their side, else the side alone. */
export const saidBy = (c: Claim) =>
  c.speaker ? `${c.speaker}${c.role ? `, ${c.role}` : ""}` : sentence(c.role);

/** A claim in a leaf's list, with who said it, how sure the KB is, and when. */
export function ClaimItem({ k, slug, note }: { k: Shared; slug: string; note?: ReactNode }) {
  const claim = k.d.claimOf(slug);
  return (
    <LeafItem
      mark={claim && <KindMark kind={claim.kind} />}
      note={note ?? (claim?.date && <DateValue value={claim.date} short />)}
      detail={claim && [saidBy(claim), claim.confidence].map(sentence).filter(Boolean).join(", ")}
    >
      <ClaimName k={k} slug={slug} />
    </LeafItem>
  );
}

/** A model row a question or scope call names as `kind:id`, linked when the model has it. */
export function GateItem({ k, gate }: { k: Shared; gate: string }) {
  const { label, kind, row } = modelName(k.rowOf, gate);
  return (
    <LeafItem note={sentence(kind)}>
      {row ? <NodeLink node={row.ref as ViewNodeRef}>{label}</NodeLink> : <span>{label}</span>}
    </LeafItem>
  );
}

const SETTLED: Record<string, string> = {
  "auto-superseded": "Settled by rule",
  "resolved-team": "Settled by the team",
  "closed-edge-removed": "Not a conflict",
};
export const conflictState = (c: Conflict) =>
  c.open ? (c.blocking ? "Blocking" : "Open") : (SETTLED[c.state] ?? sentence(c.state));

export const callState = (s: ScopeCall) =>
  s.decision ? "Decided" : s.contested ? "Contested" : s.conflicts.length ? "In conflict" : "Open";

/** A scope call's options, the one the model suggests or the call chose named beside it. */
export const Options = ({ call }: { call: ScopeCall }) => (
  <ul>
    {call.options.map((o) => (
      <LeafItem
        key={o.id}
        note={
          o.id === call.decision
            ? "Chosen"
            : o.id === call.suggest
              ? "The model suggests"
              : undefined
        }
      >
        {o.t}
      </LeafItem>
    ))}
  </ul>
);

/** A scope call by its question, opened on the Scope calls tab. */
export const CallItem = ({ call }: { call: ScopeCall }) => (
  <LeafItem note={callState(call)}>
    <PageLink view="kb.decisions" params={{ tab: "scope", item: call.id }}>
      {call.q}
    </PageLink>
  </LeafItem>
);
