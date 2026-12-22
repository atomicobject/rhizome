// Pieces the spec and effort pages share: the GraphQL ref argument, a decision as a note records it,
// a Markdown section whose links open their notes, and the parts of a record's page: the line of links
// to its bands, the part that is open, and a section read as text.
import { createContext, useContext, useEffect, useMemo, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Leaf, usePageNavigation, type LedgerSelection } from "@rhizome/kit";
import { useOpenRow } from "./parts.tsx";
import { MarkdownDocument, type MarkdownLinkTo } from "@rhizome/kit/markdown";

/** The `node(ref:)` argument for a view context ref. */
export const refArg = (ref: object | null) =>
  !ref ? "" : "ref" in ref && typeof ref.ref === "string" ? ref.ref : JSON.stringify(ref);

export type DecisionItem = {
  title: string;
  status?: string | null;
  decided?: string | null;
  question?: string | null;
  why?: string | null;
  supersedes?: string | null;
  by?: { displayName?: string | null } | null;
  ref: { ref: string };
};

/** The note a record page's Markdown sections were authored in; their links resolve from it. */
export const LinkSource = createContext<string | undefined>(undefined);

type Resolved = Map<string, { notePath: string; kind: "NOTE"; fragment?: string }>;
const NO_LINKS: Resolved = new Map();

/**
 * The internal links in the note at `from` that the host resolved to notes, keyed by the target
 * as authored. Undefined while they load, so links show as plain labels rather than unresolved.
 */
function useLinkResolver(from: string | undefined) {
  const read = useQuery({
    queryKey: ["agentic-engineering", "note-links", from],
    enabled: !!from,
    queryFn: async (): Promise<Resolved> => {
      const response = await fetch(`/api/v1/files/view?path=${encodeURIComponent(from ?? "")}`);
      const data = response.ok ? await response.json() : null;
      const out: Resolved = new Map();
      for (const l of [...(data?.links ?? []), ...(data?.linkDefinitions ?? [])])
        if (l?.text && l.resolvedNotePath)
          out.set(l.text, {
            notePath: l.resolvedNotePath,
            kind: "NOTE",
            ...(l.anchor ? { fragment: l.anchor } : {}),
          });
      return out;
    },
  });
  const links = read.data ?? (read.isError ? NO_LINKS : undefined);
  return useMemo(
    () =>
      links &&
      ((target: string, url?: string): MarkdownLinkTo | undefined => {
        const hit = (url !== undefined && links.get(url)) || links.get(target);
        return hit ? { node: hit } : undefined;
      }),
    [links],
  );
}

/** A section's Markdown body, without its heading; `from` overrides the page's link source. */
export function MarkdownBody({ source, from }: { source: string; from?: string }) {
  const page = useContext(LinkSource);
  const resolveLink = useLinkResolver(from ?? page);
  return (
    <MarkdownDocument className="aed-prose" source={source} resolveLink={resolveLink} skipTitle />
  );
}

// ---- A record's page ----

/** The columns every record page lays its parts on: the part, what it belongs to, and a date or count. */
export const recordColumns = (label: ReactNode) => [
  { label },
  { width: "minmax(0, 0.42fr)", narrow: "hide" as const },
  { width: "84px", align: "end" as const },
];

/**
 * The part of the record that is open. A link from elsewhere names one in `focus`; it moves to the
 * `part` param, so a later choice on the page is not undone by where the reader came from.
 * Until the page is `settled`, a read still to come could put another part first, so nothing opens unasked.
 */
export function useOpenPart(
  ids: string[],
  first: string | undefined,
  focus: Record<string, string | undefined>,
  settled = true,
) {
  const nav = usePageNavigation();
  const named = Object.values(focus).find(Boolean);
  const selection = useOpenRow({ ids, first: named ?? first, param: "part", settled });
  const known = named !== undefined && ids.includes(named);
  const keys = Object.keys(focus).join(" ");
  useEffect(() => {
    if (!known) return;
    const clear = Object.fromEntries(keys.split(" ").map((key) => [key, null]));
    nav.setViewParams({ ...clear, part: named }, { replace: true });
  }, [known, named, keys, nav]);
  return selection;
}

export type JumpTo = { label: string; count?: number; id: string | undefined };

/** Links to a record's bands, at the head of its list: each opens the band's first part. */
export function JumpLinks({ to, selection }: { to: JumpTo[]; selection: LedgerSelection }) {
  return (
    <span className="aed-jump" role="navigation" aria-label="Parts of this record">
      {to
        .filter((j) => j.id !== undefined)
        .map((j) => (
          <button key={j.label} type="button" onClick={() => selection.select(j.id!)}>
            {j.label}
            {j.count !== undefined && <span> {j.count}</span>}
          </button>
        ))}
    </span>
  );
}

/** One section of a note as text on the leaf, in the note's own words. */
export function TextLeaf({
  body,
  from,
  empty,
  children,
  ...leaf
}: Omit<Parameters<typeof Leaf>[0], "children"> & {
  body: string | null | undefined;
  /** The note the text is from, when it is not the page's own. */
  from?: string;
  /** Said when the section holds nothing. */
  empty?: string;
  children?: ReactNode;
}) {
  return (
    <Leaf {...leaf}>
      {body ? (
        <MarkdownBody source={body} from={from} />
      ) : (
        empty && <p className="aed-quiet">{empty}</p>
      )}
      {children}
    </Leaf>
  );
}
