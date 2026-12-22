// What every Decisions tab shares: what a tab knows, how names resolve to records, and the lines
// a leaf lists claims, model rows and options with.
import { useMemo } from "react";
import type { ReactNode } from "react";
import { LeafItem } from "@rhizome/kit";
import type { SectionStatus } from "@rhizome/kit";
import type { Site } from "./lib/site.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { fullNames } from "./lib/decisions.ts";
import type { Claim, Conflict } from "./lib/decisions.ts";
import { sentence } from "./lib/labels.ts";
import { KindMark } from "./leaves.tsx";
import { DateValue } from "./parts.tsx";
import { ClaimName, modelRows } from "./names.tsx";
import { useResolve } from "./site/data.tsx";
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
  /** The product menu, for the tab's own line of filters. */
  products?: ReactNode;
  /** The reads behind the tab, and what they left out. */
  status?: SectionStatus;
  partial?: string;
};

/** How this knowledge base's names resolve: model rows by `kind:id`, claims and notes by file name,
 * id or path, and people by their full names. */
export function useNames(site: Site, d: Data, model?: ModelRow[]) {
  const resolve = useResolve(site);
  const rowOf = useMemo(() => modelRows(model), [model]);
  const expand = useMemo(() => fullNames(d.claims), [d]);
  const pathOf = (target: string) => {
    const claim = d.claimOf(target);
    if (claim) return claim.path;
    if (site.byPath.has(target)) return target;
    return site.byPath.has(`${target}.md`) ? `${target}.md` : resolve?.(target);
  };
  return { site, d, rowOf, expand, pathOf };
}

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

const SETTLED: Record<string, string> = {
  "auto-superseded": "Settled by rule",
  "resolved-team": "Settled by the team",
  "closed-edge-removed": "Not a conflict",
};
export const conflictState = (c: Conflict) =>
  c.open ? (c.blocking ? "Blocking" : "Open") : (SETTLED[c.state] ?? sentence(c.state));
