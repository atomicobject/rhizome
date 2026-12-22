// The Markdown records as leaves: what a claim, a topic, a source or an artifact shows beside any
// list that names it. Each reads its own record when it opens and takes what every list already
// has (its title, kind and links) from the site, so a leaf is never empty while it reads.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Ask,
  Leaf,
  LeafAction,
  LeafItem,
  Mark,
  NodeLink,
  Section,
  sectionStatus,
  useGraphQL,
  usePageNavigation,
  workspaceViewHref,
} from "@rhizome/kit";
import type { LeafFact, ViewNodeRef, ViewParamValue } from "@rhizome/kit";
import { MarkdownDocument } from "@rhizome/kit/markdown";
import { ArrowUpRight, GitCompareArrows, LayoutGrid, Network, Waypoints } from "lucide-react";
import { artifactCite, claimCite, conceptCite, sourceCite } from "./lib/cite.ts";
import { contextOf } from "./lib/contexts.ts";
import { artifactName, notWritten } from "./lib/artifact-name.ts";
import { unlink } from "./lib/delivery.ts";
import { COVERAGE, COVERAGE_LABEL, claimText, refKey } from "./lib/knowledge.ts";
import type { Coverage, Ref } from "./lib/knowledge.ts";
import { NO_KIND, cmp, groupOf } from "./lib/kinds.ts";
import { allOf, plural, sentence } from "./lib/labels.ts";
import { noteBody } from "./lib/locators.ts";
import { artifactScopeQuery, noteRef, sourceScopeQuery } from "./lib/queries.ts";
import { laterThan, replacementsOf, shortDate } from "./lib/replacements.ts";
import type { Replacement } from "./lib/replacements.ts";
import { artifactScope, byKindGroup, sourceFollowUp, sourceScope } from "./lib/site.ts";
import type { ArtifactRead, CitationRead, OAssertion, OConcept, Root, Site } from "./lib/site.ts";
import { ClaimProse } from "./prose.tsx";
import { inlineState, useCitationStates } from "./citations.tsx";
import type { CitationStateRow } from "./citations.tsx";
import { DateValue } from "./parts.tsx";
import { Share } from "./sheet.tsx";
import { useAssertionEvidence, useUniverse } from "./record-data.tsx";
import { Body, VIEW_OF, citationsNote, label, readCitations, useOwnRecord } from "./site/data.tsx";

const LIST_MAX = 8;
export const kindColor = (kind?: string | null) => `var(--kind-${groupOf(kind)})`;
/** A claim's mark in a list: a dot in its kind group's colour. */
export const KindMark = ({ kind }: { kind?: string | null }) => (
  <Mark kind="type" color={kindColor(kind)} label={kind ? sentence(kind) : NO_KIND} />
);
const typeColor = { Concept: "var(--type-2)", Source: "var(--type-4)", Artifact: "var(--type-6)" };
export const TypeMark = ({ type }: { type: keyof typeof typeColor }) => (
  <Mark kind="type" color={typeColor[type]} label={type === "Concept" ? "Topic" : type} />
);

/** A record's name as a link among a leaf's words. */
export function LeafLink({ record, children }: { record: Root; children?: ReactNode }) {
  const ref = record.ref as ViewNodeRef | undefined;
  return ref ? (
    <NodeLink node={ref} view={VIEW_OF[ref.typeName ?? ""]}>
      {children ?? label(record)}
    </NodeLink>
  ) : (
    <span className="ak-key">{record.path}</span>
  );
}

/** Records in a leaf, the first few named and the rest one click away in their list. */
export function LeafLinks({
  site,
  paths,
  note,
  rest,
}: {
  site: Site;
  paths: string[];
  note?: (path: string) => ReactNode;
  rest?: ReactNode;
}) {
  const shown = paths.slice(0, LIST_MAX);
  return (
    <>
      <ul>
        {shown.map((path) => {
          const r = site.byPath.get(path) as OAssertion | undefined;
          const kind = r?.ref as Ref | undefined;
          return (
            <LeafItem
              key={path}
              mark={kind?.typeName === "Assertion" ? <KindMark kind={r?.kind} /> : undefined}
              note={note?.(path)}
            >
              {r ? <LeafLink record={r} /> : <span className="ak-key">{path}</span>}
            </LeafItem>
          );
        })}
      </ul>
      {paths.length > shown.length && (
        <p>{rest ?? `and ${(paths.length - shown.length).toLocaleString("en-US")} more`}</p>
      )}
    </>
  );
}

/** A foot action that opens another of this KB's pages. */
export function PageAction({
  view,
  params,
  icon,
  shortcut,
  children,
}: {
  view: string;
  params?: Record<string, ViewParamValue>;
  icon: ReactNode;
  shortcut?: string;
  children: ReactNode;
}) {
  const { openView } = usePageNavigation();
  return (
    <LeafAction
      icon={icon}
      shortcut={shortcut}
      href={workspaceViewHref(view, contextOf(view), params)}
      onOpen={() => openView(view, contextOf(view), params)}
    >
      {children}
    </LeafAction>
  );
}
/** The same place as a link among the leaf's words. */
export function PageLink({
  view,
  params,
  children,
}: {
  view: string;
  params?: Record<string, ViewParamValue>;
  children: ReactNode;
}) {
  const { openView } = usePageNavigation();
  return (
    <a
      href={workspaceViewHref(view, contextOf(view), params)}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        openView(view, contextOf(view), params);
      }}
    >
      {children}
    </a>
  );
}

const Open = ({ record, keys = true }: { record: Root; keys?: boolean }) =>
  record.ref ? (
    <LeafAction
      icon={<ArrowUpRight />}
      shortcut={keys ? "Enter" : undefined}
      node={record.ref as ViewNodeRef}
      view={VIEW_OF[(record.ref as Ref).typeName ?? ""]}
    >
      Open
    </LeafAction>
  ) : null;
/** `keys` is off where another record on the page has the keys. */
export const TraceAction = ({ record, keys = true }: { record: Root; keys?: boolean }) =>
  record.ref ? (
    <PageAction
      view="kb.trace"
      params={{ focus: refKey(record.ref as Ref) }}
      icon={<Waypoints />}
      shortcut={keys ? "T" : undefined}
    >
      Trace
    </PageAction>
  ) : null;

// ---- Claims

/** One citation: the source and its date, the words it recorded, and where they are. */
export function Cited({ row, claim, site }: { row: CitationStateRow; claim: string; site?: Site }) {
  const { openView } = usePageNavigation();
  const { citation: c, passage: p } = row;
  const date = c.source && site?.dates.get(c.source.path)?.date;
  const source = c.source && {
    context: { kind: "node", type: "Source", ref: c.source.ref as ViewNodeRef } as const,
    params: { assertion: claim },
  };
  return (
    <li>
      <div className="ak-cited-head">
        {c.source ? (
          <LeafLink record={c.source} />
        ) : (
          <span className="ak-key">{unlink(c.raw) || "Source not recorded"}</span>
        )}
        <span>{date ? shortDate(date) : c.source ? "No date" : ""}</span>
      </div>
      {p.status === "resolved" && p.lines.some((line) => line.trim()) && (
        <blockquote className="ak-quote">
          <MarkdownDocument className="ak-claim" source={p.lines.join("\n")} />
        </blockquote>
      )}
      <div className="ak-quote-at">
        <span
          className="ak-state"
          data-tone={row.state === "unresolved" || p.status === "malformed" ? "risk" : undefined}
        >
          {p.status === "resolved"
            ? p.startLine === p.endLine
              ? `Line ${p.startLine}`
              : `Lines ${p.startLine} to ${p.endLine}`
            : inlineState(row)}
        </span>
        {!c.origin && <span>Also cited</span>}
        {source && (
          <a
            href={workspaceViewHref("kb.source", source.context, source.params)}
            onClick={(e) => {
              if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
              e.preventDefault();
              openView("kb.source", source.context, source.params);
            }}
          >
            Open in source
          </a>
        )}
      </div>
    </li>
  );
}

export function Citations({ path, site }: { path: string; site?: Site }) {
  const evidence = useAssertionEvidence(path);
  const { rows, status } = useCitationStates(evidence.data, useUniverse());
  return (
    <Section
      title="Where it comes from"
      count={rows?.length || undefined}
      status={evidence.data === null ? undefined : evidence.data ? status : sectionStatus(evidence)}
      what="its sources"
      empty={
        evidence.data === null || rows?.length === 0
          ? "No source is recorded for this claim."
          : undefined
      }
    >
      {() => (
        <ul className="ak-cited">
          {rows?.map((row, i) => (
            <Cited key={i} row={row} claim={path} site={site} />
          ))}
        </ul>
      )}
    </Section>
  );
}

/** What replaced this claim, or what it replaced, and which record is the latest. */
function Replaced({ path, all }: { path: string; all: Replacement[] }) {
  const mine = replacementsOf(path, all);
  const chain = laterThan(path, all);
  const head = chain.length > 1 ? chain.at(-1)!.current : undefined;
  return (
    <ul>
      {mine.map((r) => {
        const other = r.current.path === path ? r.replaced : r.current;
        return (
          <LeafItem
            key={`${r.current.path}>${r.replaced.path}`}
            note={other.validFrom ? shortDate(other.validFrom) : undefined}
            detail={
              <PageLink
                view="kb.assertions"
                params={{ compare: r.current.path, with: r.replaced.path, mode: "compare" }}
              >
                Compare both
              </PageLink>
            }
          >
            <LeafLink record={other} />
          </LeafItem>
        );
      })}
      {head && (
        <LeafItem detail="The latest in its line">
          <LeafLink record={head} />
        </LeafItem>
      )}
    </ul>
  );
}

/** A claim's words after the heading and the sentence that are its title again. */
export function afterTitle(text: string, title: string) {
  const body = text.replace(/^#\s.*\n+/, "").trim();
  return body.startsWith(title) ? body.slice(title.length).replace(/^[.!?]?\s*/, "") : body;
}

export type ClaimRow = OAssertion & {
  status?: string | null;
  priority?: string | null;
  horizon?: string | null;
  updatedAt?: string | null;
  validFrom?: string | null;
  validUntil?: string | null;
};

export function ClaimLeaf({
  claim,
  site,
  all = [],
  states = [],
  facts: more = [],
  actions,
  ask,
  keys = true,
  children,
}: {
  claim: ClaimRow;
  site: Site;
  /** Every recorded replacement the list knows, to say what this claim replaced. */
  all?: Replacement[];
  /** "Superseded", "Expired": what the list's badges say. */
  states?: string[];
  /** What this list knows of it, ahead of the claim's own facts. */
  facts?: LeafFact[];
  actions?: ReactNode;
  /** The request this list offers, in place of the plain "Ask". */
  ask?: ReactNode;
  /** Off where the claim is not a list's open record, so no key reaches its actions. */
  keys?: boolean;
  children?: ReactNode;
}) {
  const evidence = useAssertionEvidence(claim.path);
  const universe = useUniverse();
  const a = evidence.data?.a;
  const topics = (site.conceptsOf.get(claim.path) ?? []).flatMap((p) => site.byPath.get(p) ?? []);
  const title = label(claim);
  const text = a ? afterTitle(claimText(a), title) : "";
  const mine = replacementsOf(claim.path, all);
  const replaced = mine.some((r) => r.replaced.path === claim.path);
  const priority = claim.priority && claim.priority !== "unset" ? claim.priority : undefined;
  const facts: LeafFact[] = [
    { label: "State", value: states.join(", ") },
    ...more,
    { label: "Confidence", value: claim.confidence && sentence(claim.confidence) },
    {
      label: "Status",
      value: claim.status && !states.includes(sentence(claim.status)) && sentence(claim.status),
    },
    {
      label: "Topics",
      count: topics.length,
      value: topics.length > 0 && (
        <ul>
          {topics.map((c) => (
            <LeafItem key={c.path}>
              <LeafLink record={c} />
            </LeafItem>
          ))}
        </ul>
      ),
    },
    { label: "Holds from", value: claim.validFrom && <DateValue value={claim.validFrom} /> },
    { label: "Holds until", value: claim.validUntil && <DateValue value={claim.validUntil} /> },
    { label: "Priority", value: priority && sentence(priority) },
    { label: "Horizon", value: claim.horizon && sentence(claim.horizon) },
    {
      label: replaced ? "Replaced by" : "Replaces",
      value: mine.length > 0 && <Replaced path={claim.path} all={all} />,
    },
  ];
  return (
    <Leaf
      {...claimCite({ ...claim, title, conceptIds: site.conceptsOf.get(claim.path) })}
      kind={
        <>
          <KindMark kind={claim.kind} /> {claim.kind ? sentence(claim.kind) : NO_KIND}
          {claim.kbId && <code className="ak-key">{claim.kbId}</code>}
        </>
      }
      aside={
        claim.updatedAt && (
          <>
            Updated <DateValue value={claim.updatedAt} />
          </>
        )
      }
      title={title}
      sentence
      lead={text && <ClaimProse text={text} graph={universe.universe?.graph} />}
      facts={facts}
      actions={
        <>
          <Open record={claim} keys={keys} />
          {!ask && <TraceAction record={claim} keys={keys} />}
          {actions}
          {ask ?? (
            <Ask
              text={`Using the kb skill, help me with the claim "${title}" (${claim.path}): `}
              shortcut={keys ? "A" : null}
            />
          )}
        </>
      }
    >
      <Citations path={claim.path} site={site} />
      {children}
    </Leaf>
  );
}

// ---- Topics

/** The words a topic's note opens with, for a topic that records no headline. */
export const opening = (content: string) =>
  noteBody(content)
    .split(/\n\s*\n/)
    .map((p) => p.trim())
    .find((p) => p && !/^(#|<!--|[-*|>])/.test(p)) ?? "";

/** How a set of claims is cited, as one bar with its counts named. */
export const CoverageBar = ({ counts }: { counts: Map<Coverage, number> }) => (
  <>
    <Share counts={counts} />
    <p className="ak-share-key">
      {COVERAGE.filter((c) => counts.get(c)).map((c) => (
        <span key={c}>
          <i data-coverage={c} aria-hidden="true" />
          <span>
            <b>{counts.get(c)!.toLocaleString("en-US")}</b> {COVERAGE_LABEL[c].toLocaleLowerCase()}
          </span>
        </span>
      ))}
    </p>
  </>
);

export function TopicLeaf({
  topic,
  site,
  area,
  areaPath,
  product,
  facts = [],
  cited,
  actions,
  ask,
  children,
}: {
  topic: OConcept;
  site: Site;
  area?: ReactNode;
  areaPath?: string;
  product?: string;
  facts?: LeafFact[];
  /** How its claims are cited, on a page that reads their citations. */
  cited?: ReactNode;
  actions?: ReactNode;
  /** The request this list offers, in place of the plain "Ask". */
  ask?: ReactNode;
  children?: ReactNode;
}) {
  const name = topic.name || topic.title;
  const headline = topic.headline && topic.headline !== name ? topic.headline : undefined;
  // Its note is read only when no headline says what it is.
  const own = useOwnRecord<OConcept & { abstract?: string | null; content?: string | null }>(
    topic.path,
    "... on Concept { abstract content }",
    !headline,
  );
  const members = site.members.get(topic.path) ?? [];
  const related = site.related.get(topic.path) ?? [];
  const scope = { concept: topic.path, ...(product ? { product } : {}) };
  const node = own.data?.node;
  const lead = headline ?? (node?.abstract?.trim() || opening(node?.content ?? ""));
  return (
    <Leaf
      {...conceptCite(
        { id: topic.path, title: name, headline: topic.headline, members: members.length },
        { claims: members, product },
      )}
      kind={
        <>
          <TypeMark type="Concept" /> Topic
          {topic.kbId && <code className="ak-key">{topic.kbId}</code>}
        </>
      }
      aside={
        members.length > 0 && (
          <PageLink view="kb.assertions" params={scope}>
            {plural(members.length, "claim")}
          </PageLink>
        )
      }
      title={name}
      lead={lead && <MarkdownDocument className="ak-claim" source={lead} />}
      facts={[
        { label: "Area", value: area },
        { label: "Also called", value: topic.aliases?.join(", ") },
        ...facts,
        {
          label: "Related",
          count: related.length,
          value: related.length > 0 && <LeafLinks site={site} paths={related} />,
        },
      ]}
      actions={
        <>
          <Open record={topic} />
          <PageAction
            view="kb.explore"
            params={{ mode: "atlas", concept: topic.path, ...(areaPath ? { area: areaPath } : {}) }}
            icon={<Network />}
            shortcut="M"
          >
            Atlas
          </PageAction>
          {actions}
          {ask ?? (
            <Ask text={`Using the kb skill, help me with the topic "${name}" (${topic.path}): `} />
          )}
        </>
      }
    >
      {cited}
      {members.length === 0 ? (
        <Section
          title="Claims"
          empty={
            site.incomplete.length
              ? "No claim that was read links this topic."
              : "No claim links this topic yet."
          }
        />
      ) : (
        byKindGroup(site, members).map((g) => (
          <Section key={g.id} title={g.label} count={g.items.length}>
            <LeafLinks
              site={site}
              paths={g.items}
              rest={
                <PageLink view="kb.assertions" params={scope}>
                  {allOf(members.length, "claim")}
                </PageLink>
              }
            />
          </Section>
        ))
      )}
      {children}
    </Leaf>
  );
}

// ---- Sources

export const DATE_BASIS = {
  recorded: "recorded in the source",
  file: "from its file name",
  none: "",
};

type SourceOwn = Root & {
  content?: string | null;
  kind?: string | null;
  speakerRole?: string | null;
  ingestedAt?: string | null;
  sourcePaths?: string[] | null;
};

export function SourceLeaf({
  source,
  site,
  facts = [],
  ask,
  children,
}: {
  source: Root;
  site: Site;
  /** What this list knows of it, ahead of the source's own facts. */
  facts?: LeafFact[];
  /** The request this list offers, in place of the plain "Ask". */
  ask?: ReactNode;
  children?: ReactNode;
}) {
  const own = useOwnRecord<SourceOwn>(
    noteRef(source.path),
    "... on Source { content kind speakerRole ingestedAt sourcePaths }",
  );
  const read = useGraphQL<{ node: { linkingAssertions: CitationRead[] } | null }>(
    sourceScopeQuery(source.path),
  );
  const linking = read.data?.node?.linkingAssertions;
  const extra = linking ? sourceFollowUp(site, source.path, linking) : [];
  const provenance = useQuery({
    queryKey: ["kb", "source-provenance", source.path, extra],
    enabled: !!linking,
    queryFn: ({ signal }) => readCitations(extra, signal),
  });
  const citing = provenance.data
    ? sourceScope(site, source.path, [...(linking ?? []), ...provenance.data.nodes]).citing
    : [];
  const extraction = site.extraction.get(source.path) ?? { resolved: [], unresolved: [] };
  const cites = new Set(citing);
  const status = sectionStatus(read, provenance);
  // Only when every claim that may cite it was read can one be said not to.
  const whole = status.status === "ready" && !!provenance.data?.complete && !site.incomplete.length;
  const uncited = whole ? extraction.resolved.filter((p) => !cites.has(p)) : [];
  const unresolved = site.incomplete.length ? [] : extraction.unresolved;
  const date = site.dates.get(source.path);
  const s = own.data?.node;
  const paths = (s?.sourcePaths ?? []).filter(Boolean);
  return (
    <Leaf
      {...sourceCite({
        id: source.path,
        title: label(source),
        kind: s?.kind,
        date: date?.date,
        claims: citing.length || undefined,
        kbId: source.kbId,
      })}
      kind={
        <>
          <TypeMark type="Source" /> {s?.kind ? sentence(s.kind) : "Source"}
          {source.kbId && <code className="ak-key">{source.kbId}</code>}
        </>
      }
      aside={date?.date ? <DateValue value={date.date} /> : "No date"}
      title={label(source)}
      partial={citationsNote(provenance.data, "claims that cite this source may be missing")}
      lead={s?.content && <MarkdownDocument className="ak-claim" source={opening(s.content)} />}
      facts={[
        ...facts,
        { label: "Date", value: date?.date && date.basis === "file" && "Taken from its file name" },
        {
          label: "Unreadable date",
          value: date?.unreadable && "A date is recorded that is not a date",
        },
        { label: "Speaker", value: s?.speakerRole && sentence(s.speakerRole) },
        { label: "Ingested", value: s?.ingestedAt && <DateValue value={s.ingestedAt} /> },
        {
          label: "Files",
          count: paths.length,
          value: paths.length > 0 && (
            <ul>
              {paths.map((p, i) => (
                <LeafItem key={i}>
                  <span className="ak-key">{p}</span>
                </LeafItem>
              ))}
            </ul>
          ),
        },
      ]}
      actions={
        <>
          <Open record={source} />
          {!ask && <TraceAction record={source} />}
          {ask ?? (
            <Ask
              text={`Using the kb skill (references/ingest.md), help me with the source "${label(source)}" (${source.path}): `}
            />
          )}
        </>
      }
    >
      {children}
      <Section
        title="Claims that cite it"
        count={citing.length || undefined}
        status={status}
        what="the claims that cite it"
        empty={
          provenance.data && !citing.length
            ? whole
              ? "No claim cites this source."
              : "No claim that cites it was found in what was read."
            : undefined
        }
      >
        {() => <LeafLinks site={site} paths={citing} />}
      </Section>
      {provenance.data && (uncited.length > 0 || unresolved.length > 0) && (
        <Section title="Extracted, but not citing it" count={uncited.length + unresolved.length}>
          <LeafLinks site={site} paths={uncited} />
          {unresolved.length > 0 && (
            <ul>
              {unresolved.map((id, i) => (
                <LeafItem key={i} note="Matches no claim">
                  <span className="ak-key">{id}</span>
                </LeafItem>
              ))}
            </ul>
          )}
        </Section>
      )}
    </Leaf>
  );
}

// ---- Artifacts

export function ArtifactLeaf({
  artifact,
  site,
  facts = [],
  ask,
  children,
}: {
  artifact: Root;
  site: Site;
  /** What this list knows of it, ahead of the artifact's own facts. */
  facts?: LeafFact[];
  /** The request this list offers, in place of the plain "Ask". */
  ask?: ReactNode;
  children?: ReactNode;
}) {
  const own = useOwnRecord<Root & { content?: string | null; headline?: string | null }>(
    artifact.path,
    "... on Artifact { content headline }",
  );
  const read = useGraphQL<{ node: ArtifactRead | null }>(artifactScopeQuery(artifact.path));
  const scope = read.data?.node && artifactScope(site, read.data.node, []);
  const a = own.data?.node;
  const name = artifactName(artifact);
  const blank = notWritten(artifact as Root & { headline?: string | null });
  const headline = !blank && a?.headline && a.headline !== name ? a.headline : undefined;
  const byTitle = (x: string, y: string) =>
    cmp(
      label(site.byPath.get(x) ?? { path: x, title: x }),
      label(site.byPath.get(y) ?? { path: y, title: y }),
    );
  return (
    <Leaf
      {...artifactCite(artifact.path, name)}
      kind={
        <>
          <TypeMark type="Artifact" /> Artifact
          {artifact.kbId && <code className="ak-key">{artifact.kbId}</code>}
        </>
      }
      aside={blank && "Not written yet"}
      title={name}
      lead={headline}
      facts={[
        ...facts,
        { label: "File", value: <span className="ak-key">{artifact.path}</span> },
        {
          label: "Topics",
          count: scope?.concepts.length,
          value: !!scope?.concepts.length && (
            <LeafLinks site={site} paths={[...scope.concepts].sort(byTitle)} />
          ),
        },
      ]}
      actions={
        <>
          <Open record={artifact} />
          {!ask && <TraceAction record={artifact} />}
          {ask ?? (
            <Ask
              text={`Using the kb skill, help me with the artifact "${name}" (${artifact.path}): `}
            />
          )}
        </>
      }
    >
      <Section
        title="Supported by"
        count={(scope && scope.supported.length + scope.unresolved.length) || undefined}
        status={sectionStatus(read)}
        what="its support"
        empty={
          scope && !scope.supported.length && !scope.unresolved.length
            ? "It names no supporting claim."
            : undefined
        }
      >
        {() =>
          scope && (
            <>
              <LeafLinks site={site} paths={[...scope.supported].sort(byTitle)} />
              {scope.unresolved.length > 0 && (
                <ul>
                  {scope.unresolved.map((id, i) => (
                    <LeafItem key={i} note="Matches no claim">
                      <span className="ak-key">{id}</span>
                    </LeafItem>
                  ))}
                </ul>
              )}
            </>
          )
        }
      </Section>
      {!!scope?.links.length && (
        <Section title="Also refers to" count={scope.links.length}>
          <LeafLinks site={site} paths={[...scope.links].sort(byTitle)} />
        </Section>
      )}
      <Section title="Text" status={sectionStatus(own)} what="its text">
        {() => <Body text={noteBody(a?.content ?? "")} site={site} from={artifact.path} />}
      </Section>
      {children}
    </Leaf>
  );
}

/** The leaf for a record of any of the four types, by path. */
export function RecordLeaf({
  path,
  site,
  ...about
}: {
  path: string;
  site: Site;
  facts?: LeafFact[];
  ask?: ReactNode;
  children?: ReactNode;
}) {
  const r = site.byPath.get(path);
  switch ((r?.ref as Ref | undefined)?.typeName) {
    case "Assertion":
      return <ClaimLeaf claim={r as ClaimRow} site={site} {...about} />;
    case "Concept":
      return <TopicLeaf topic={r as OConcept} site={site} {...about} />;
    case "Source":
      return <SourceLeaf source={r!} site={site} {...about} />;
    case "Artifact":
      return <ArtifactLeaf artifact={r!} site={site} {...about} />;
    default:
      return null;
  }
}

export { GitCompareArrows as CompareIcon, LayoutGrid as BoardsIcon };
