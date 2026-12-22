// The site pages' shared reads and links (SPEC-0135 R5): the orientation query through the
// kit's cached reads, the site library built once per result, and the small pieces every
// page uses to name what it read and where a link goes.
import { useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  NodeLink,
  readNodes,
  typedRootCoverage,
  useGraphQL,
  usePageNavigation,
  workspaceViewHref,
  useViewHeader,
} from "@rhizome/kit";
import type { ViewNodeRef, ViewParamValue } from "@rhizome/kit";
import { MarkdownDocument } from "@rhizome/kit/markdown";
import type { MarkdownLinkTo, MarkdownMark } from "@rhizome/kit/markdown";
import {
  AREAS_QUERY,
  CITATION_SELECTION,
  DECISION_SELECTION,
  ORIENTATION_QUERY,
  RELATED_CONCEPTS_QUERY,
} from "../lib/queries.ts";
import { readDecisionChain, replacements, supersedesEdges } from "../lib/replacements.ts";
import type { Superseding } from "../lib/replacements.ts";
import { GAPS, buildSite, folderLabel } from "../lib/site.ts";
import type { CitationRead, OConcept, Orientation, Root, Site } from "../lib/site.ts";
import { makeResolver, resolvedNoteLinks } from "../lib/relations.ts";
import type { FileLink } from "../lib/relations.ts";
import { NO_KIND, groupOf } from "../lib/kinds.ts";
import { sentence } from "../lib/labels.ts";
import { readVaultText } from "../lib/passage.ts";
import { BINDING_MANIFESTS } from "../lib/model.ts";
import "./site.css";
import { artifactName, notWritten } from "../lib/artifact-name.ts";

import { GROUP, contextOf } from "../lib/contexts.ts";
export { GROUP, contextOf };

type RelatedConcepts = { concept: Pick<OConcept, "path" | "relatedConceptsSection">[] };

// One site per pair of results, shared by every page and the panel's page in a frame.
const sites = new WeakMap<Orientation, WeakMap<RelatedConcepts, Site>>();
function siteFor(orientation: Orientation, related: RelatedConcepts) {
  let byRelated = sites.get(orientation);
  if (!byRelated) sites.set(orientation, (byRelated = new WeakMap()));
  let site = byRelated.get(related);
  if (site) return site;
  const sections = new Map(related.concept.map((c) => [c.path, c.relatedConceptsSection]));
  const coverage = { ...typedRootCoverage(orientation) };
  const relatedCoverage = typedRootCoverage(related)?.concept;
  // The pairs read the concept root again; a short read leaves pairs out (R2c).
  if (relatedCoverage?.status !== "complete") coverage.concept = relatedCoverage;
  const concept = orientation.concept.map((c) => ({
    ...c,
    relatedConceptsSection: sections.get(c.path),
  }));
  byRelated.set(related, (site = buildSite({ ...orientation, concept }, coverage)));
  return site;
}

/** The orientation query, the Related Concepts read, and the site library over both. `query`
 * is one state for the two reads, as `sectionStatus` takes it. */
export function useSite() {
  const orientation = useGraphQL<Orientation>(ORIENTATION_QUERY);
  const related = useGraphQL<RelatedConcepts>(RELATED_CONCEPTS_QUERY);
  const query = {
    isPending: orientation.isPending || related.isPending,
    error: orientation.error ?? related.error,
    refetch: () => {
      for (const read of [orientation, related]) if (read.error) void read.refetch();
    },
  };
  const site =
    orientation.data && related.data ? siteFor(orientation.data, related.data) : undefined;
  return { query, site };
}

type Read = { incomplete: { root: string; status: string; returned: number }[] };
/** A typed root's coverage as the site's `Incomplete` notice reads it: a short or unreported read
 * is never taken as complete (R2c). */
function shortRoots(data: object | undefined, roots: string[]): Read["incomplete"] {
  if (!data) return [];
  const coverage = typedRootCoverage(data);
  return roots.flatMap((root) => {
    const c = coverage?.[root],
      status = c?.status ?? "not reported";
    const rows = (data as Record<string, unknown[] | undefined>)[root];
    return status === "complete"
      ? []
      : [{ root, status, returned: c?.returnedCount ?? rows?.length ?? 0 }];
  });
}

export type DecisionRecord = Superseding & {
  ref: ViewNodeRef;
  title: string;
  headline?: string | null;
  kind?: string | null;
  confidence?: string | null;
  validFrom?: string | null;
  provenanceSource?: string | null;
};
/** The decision scope read (R5) for `paths`: their dates and supersedes links, then the records at
 * the other end of each link, and so on along the chain, so every pair and the record holding the
 * position now are named. Raw links resolve against the orientation query's assertions.
 * shortcut: a frontmatter or declared-inverse link authored only on a record outside the read is
 * not found (no reverse field exists for those); add one to the ontology if vaults rely on them. */
export function useDecisionScope(paths: string[], site: Site | undefined) {
  const key = useMemo(() => [...new Set(paths)].sort(), [paths.join("\n")]);
  const universe = site?.assertions;
  const query = useQuery({
    queryKey: ["kb", "decision-scope", key],
    enabled: !!universe && key.length > 0,
    staleTime: 60_000,
    queryFn: ({ signal }) =>
      readDecisionChain(key, universe, (paths) =>
        readNodes<DecisionRecord>(paths, DECISION_SELECTION, { signal }),
      ),
  });
  const records = query.data?.records;
  const all = useMemo(
    () => (records && universe ? replacements(records, supersedesEdges(records, universe)) : []),
    [records, universe],
  );
  return { query, records, all, short: !!query.data?.short };
}

export type AreaRow = {
  path: string;
  title: string;
  parent?: { path: string } | null;
  concepts?: { path: string }[] | null;
};
/** The area tree, every area, with its coverage. */
export function useAreas() {
  const query = useGraphQL<{ area: AreaRow[] }>(AREAS_QUERY);
  return { query, areas: query.data?.area, incomplete: shortRoots(query.data, ["area"]) };
}

/** The Sources-section citations of `refs`, batched by the kit's `readNodes`. */
export function readCitations(refs: string[], signal?: AbortSignal) {
  return readNodes<CitationRead>(refs, CITATION_SELECTION, { signal });
}

// The binding compiler admits only simple, nonempty directory names as product slugs.
export const productSlug = (value: unknown): value is string =>
  typeof value === "string" && /^[A-Za-z0-9_-]+$/.test(value);

/** The recorded AO profile and shared product registry, plus the vault name. */
export function useKbFacts() {
  return useQuery({
    queryKey: ["kb", "kb-facts"],
    queryFn: async () => {
      const [context, status] = await Promise.all([
        readVaultText(BINDING_MANIFESTS.knowledge)
          .then((text) => {
            const manifest: unknown = JSON.parse(text ?? "null");
            if (manifest && typeof manifest === "object" && "context" in manifest) {
              return manifest.context;
            }
          })
          .catch(() => undefined),
        fetch("/api/v1/status").then((r) => (r.ok ? r.json() : {})) as Promise<{
          vaultName?: unknown;
        }>,
      ]);
      const data = context && typeof context === "object" ? context : undefined;
      const knownContext =
        !!data &&
        "accountRoot" in data &&
        data.accountRoot === "." &&
        "product" in data &&
        "productRoot" in data &&
        ((data.product === null && data.productRoot === ".") ||
          (productSlug(data.product) && data.productRoot === `products/${data.product}`));
      // The compiler omits products in a single or selected product context. A shared context
      // declares the registry, even when empty. A malformed or unreadable context proves neither.
      const includeUntagged = knownContext && !("products" in data);
      const products =
        knownContext &&
        data.product === null &&
        "products" in data &&
        Array.isArray(data.products) &&
        data.products.every(productSlug) &&
        new Set(data.products).size === data.products.length
          ? data.products
          : includeUntagged
            ? []
            : undefined;
      const selectedProduct = knownContext && productSlug(data.product) ? data.product : undefined;
      return {
        profile:
          data && "profile" in data && typeof data.profile === "string" ? data.profile : undefined,
        products,
        selectedProduct,
        knowledgeOwners: selectedProduct ? [selectedProduct] : (products ?? []),
        includeUntagged,
        // A vault registered by path shows its folder name, as the workspace shows it.
        vault:
          typeof status?.vaultName === "string"
            ? status.vaultName
                .replace(/[\\/]+$/, "")
                .split(/[\\/]/)
                .at(-1) || status.vaultName
            : "This KB",
      };
    },
    staleTime: 60_000,
  });
}

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${n.toLocaleString("en-US")} ${n === 1 ? one : many}`;

/** The presentation each record type opens in. Maps of content open as notes. */
export const VIEW_OF: Record<string, string | undefined> = {
  Assertion: "kb.assertion",
  Source: "kb.source",
  Concept: "kb.concept",
  Artifact: "kb.artifact",
};
const refOf = (r: Root) => r.ref as ViewNodeRef | undefined;

type Named = Root & { name?: string | null; headline?: string | null };
/** A record's label: its authored name or headline before the indexed title, which is often a
 * file name. Artifacts put the headline first, because AO writes their names as slugs. */
/** A record's display name. An artifact's headline leads unless it is AO's placeholder
 * "Not written yet"; then the artifact's name (or its file name in words) titles it. */
export const label = (r: Named) =>
  refOf(r)?.typeName === "Artifact"
    ? r.headline && !notWritten(r)
      ? r.headline
      : artifactName(r)
    : r.name || r.headline || r.title;

/** A record's title as a link to its page in the presentation its type opens in. */
export function RefLink({
  record,
  className = "link-title",
  tabIndex,
  children,
}: {
  record: Root;
  className?: string;
  tabIndex?: number;
  children?: ReactNode;
}) {
  const ref = refOf(record);
  if (!ref) return <span className="ak-path">{record.path}</span>;
  return (
    <NodeLink
      className={className}
      tabIndex={tabIndex}
      node={ref}
      view={VIEW_OF[ref.typeName ?? ""]}
    >
      {children ?? label(record)}
    </NodeLink>
  );
}

/** A record's title as a link, by path through the site's index. */
export function RecordTitle({
  site,
  path,
  ...rest
}: {
  site: Site;
  path: string;
  className?: string;
  tabIndex?: number;
  children?: ReactNode;
}) {
  const r = site.byPath.get(path);
  return r ? <RefLink record={r} {...rest} /> : <span className="ak-path">{path}</span>;
}

/** A link to one of the Knowledge group's lists with its params; the count it shows is the list's count. */
/** `node` opens a record page instead, so the link can carry params such as the product. */
export function ListLink({
  view,
  params,
  children,
  className = "ak-quiet-link",
  label,
  node,
}: {
  view: string;
  params?: Record<string, ViewParamValue>;
  children: ReactNode;
  className?: string;
  label?: string;
  node?: ViewNodeRef;
}) {
  const { openView } = usePageNavigation();
  const context = node
    ? ({ kind: "node", type: node.typeName ?? "", ref: node } as const)
    : contextOf(view);
  return (
    <a
      className={className}
      aria-label={label}
      href={workspaceViewHref(view, context, params)}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        openView(view, context, params);
      }}
    >
      {children}
    </a>
  );
}

/** A link to a gap's records in the list the gap belongs to. */
export const GapLink = ({ id, children }: { id: string; children: ReactNode }) => (
  <ListLink view={`kb.${GAPS.find((g) => g.id === id)!.list}`} params={{ gap: id }}>
    {children}
  </ListLink>
);

/** What a short read left out, said where its numbers appear (R2c). */
export const incompleteNote = (site: { incomplete: Read["incomplete"] }) =>
  site.incomplete.length
    ? `Incomplete: ${site.incomplete
        .map((r) => `${r.root} read ${plural(r.returned, "record")} (${r.status})`)
        .join("; ")}. Counts here cover only what was read.`
    : undefined;
export function Incomplete({ site }: { site: { incomplete: Read["incomplete"] } }) {
  const note = incompleteNote(site);
  return note ? (
    <p role="alert" className="ak-incomplete">
      {note}
    </p>
  ) : null;
}

/** R4's state for a visual without enough data: what is missing, and where to go instead. */
export function NotEnough({ children }: { children: ReactNode }) {
  return (
    <div className="ak-not-enough" role="note">
      <b>Not enough to draw yet</b> {children}
    </div>
  );
}

/** A resolver over every record the orientation query read, for links in record bodies. */
export function useResolve(site: Site | undefined) {
  return useMemo(
    () =>
      site
        ? makeResolver(
            [...site.byPath.values()].map((r) => ({ key: r.path, kbId: r.kbId, notePath: r.path })),
          )
        : undefined,
    [site],
  );
}

const NO_LINKS = resolvedNoteLinks([]);

/** The relative Markdown links in the note at `from` that the host resolved to vault notes. */
function useNoteLinks(from: string | undefined) {
  return useQuery({
    queryKey: ["kb", "note-links", from],
    enabled: !!from,
    queryFn: async () => {
      const response = await fetch(`/api/v1/files/view?path=${encodeURIComponent(from ?? "")}`);
      const data: unknown = response.ok ? await response.json() : undefined;
      if (!data || typeof data !== "object") return NO_LINKS;
      const links: FileLink[] = "links" in data && Array.isArray(data.links) ? data.links : [];
      const definitions: FileLink[] =
        "linkDefinitions" in data && Array.isArray(data.linkDefinitions)
          ? data.linkDefinitions
          : [];
      return resolvedNoteLinks([...links, ...definitions]);
    },
  });
}

/** Open a relative file link at its resolved path, using the record's view when it has one.
 * AO references without a resolved file use the canonical ID or a unique file name. */
export function useRecordLinks(site: Site | undefined, from?: string) {
  const resolve = useResolve(site);
  const noteLinks = useNoteLinks(from);
  const files = from ? (noteLinks.data ?? (noteLinks.isError ? NO_LINKS : undefined)) : undefined;
  return useMemo(() => {
    if (!site || !resolve || (from && !files)) return undefined;
    return (target: string, url?: string): MarkdownLinkTo | undefined => {
      const note = url === undefined ? undefined : files?.get(url);
      const record = site.byPath.get(note?.notePath ?? resolve(target) ?? "");
      const node = record && refOf(record);
      if (node) {
        return {
          node: note?.fragment ? { ...node, fragment: note.fragment } : node,
          view: VIEW_OF[node.typeName ?? ""],
        };
      }
      return note ? { node: note } : undefined;
    };
  }, [site, resolve, from, files]);
}

/** A record's authored body as one Markdown document, with links to records. The leading H1
 * is the note's title, which the page header already shows. `mark` highlights the block holding
 * one authored link, at the offset `markdownLinks` reported for it. */
export function Body({
  text,
  site,
  mark,
  from,
}: {
  text: string;
  site?: Site;
  mark?: MarkdownMark;
  from?: string;
}) {
  const resolveLink = useRecordLinks(site, from);
  if (!text.trim()) return <p className="ak-empty">No body recorded</p>;
  return (
    <MarkdownDocument
      className="ak-body"
      source={text}
      resolveLink={resolveLink}
      mark={mark}
      skipTitle
    />
  );
}

/** The list page's header: its name, the count it shows, and what it says about it. */
export function ListHead({
  title,
  count,
  about,
}: {
  title: string;
  count: number;
  about?: ReactNode;
}) {
  const { shown } = useViewHeader(null);
  return (
    <header className="ak-site-head">
      <h1 className={shown ? "sr-only" : undefined}>
        {title} <span className="ak-head-count">{count.toLocaleString("en-US")}</span>
      </h1>
      {about && (
        <p>
          {shown && `${count.toLocaleString("en-US")} ${title.toLowerCase()}. `}
          {about}
        </p>
      )}
    </header>
  );
}

/** A record folder in words: "Meetings" for `sources/meetings`. */
export const folderName = (folder: string) => sentence(folderLabel(folder));

/** Folder links with counts; the chosen folder is the list's `recordFolder` param. */
export function FolderFilter({
  view,
  folders,
  current,
  label,
  keep,
}: {
  view: string;
  folders: { folder: string; count: number }[];
  current: string;
  label: string;
  keep?: Record<string, string>;
}) {
  return (
    <nav className="ak-folders" aria-label={label}>
      <ListLink view={view} params={keep} className={current ? "ak-folder" : "ak-folder ak-on"}>
        All
      </ListLink>
      {folders.map(({ folder, count }) => (
        <ListLink
          key={folder}
          view={view}
          params={{ ...keep, recordFolder: folder }}
          className={folder === current ? "ak-folder ak-on" : "ak-folder"}
        >
          {folderLabel(folder)} <span className="ak-num">{count}</span>
        </ListLink>
      ))}
    </nav>
  );
}

/** The opened record's own fields and body (`content` goes in the type's fragment, since `Node` has none): read alone, so the page shows it before the orientation query answers (R5). */
export function useOwnRecord<T extends Root & { content?: string | null }>(
  path: string,
  fields: string,
) {
  return useGraphQL<{ node: T | null }>(
    `query Record($ref: String!) { node(ref: $ref) { ref { notePath kind fragment nodeId typeName structuralFingerprint: structural } path title ${fields} } }`,
    { ref: path },
  );
}

/** An assertion in a list: its title, raw kind with the kind group's colour, and stored confidence. */
export function AssertionItem({ site, path }: { site: Site; path: string }) {
  const a = site.byPath.get(path) as
    | (Root & { kind?: string | null; confidence?: string | null })
    | undefined;
  return (
    <li className="ak-assertion-item">
      <RecordTitle site={site} path={path} />
      <span className="ak-meta">
        <i
          className="ak-swatch"
          style={{ background: `var(--kind-${groupOf(a?.kind)})` }}
          aria-hidden="true"
        />
        {a?.kind ?? NO_KIND} · Stored confidence: {a?.confidence ?? "not recorded"}
      </span>
    </li>
  );
}
