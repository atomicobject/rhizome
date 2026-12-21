// The Knowledge panel (SPEC-0135 US7): the sidebar panel the Knowledge experience shows while
// it presents the active tab's subject. It stays mounted across subjects, so find text and
// scroll survive navigation; the Recent list lives in sessionStorage, so it also survives the
// panel frame being evicted. Everything it counts comes from the site library.
import { useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  NodeLink,
  getViewInvocation,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useTypeDocs,
  useViewActive,
  useViewLocation,
} from "@rhizome/kit";
import type { ViewContext, ViewNodeRef } from "@rhizome/kit";
import {
  drawable,
  folderCounts,
  folderLabel,
  kbTitle,
  layout,
  sourceCandidates,
} from "./lib/site.ts";
import type { ArtifactRead, CitationRead, Link, Root, Scope, Site } from "./lib/site.ts";
import {
  addRecent,
  findByTitle,
  kindCounts,
  locatorBox,
  locatorScope,
  parseRecent,
  recentEntry,
  recentKey,
  titleIndex,
} from "./lib/panel.ts";
import type { RecentEntry } from "./lib/panel.ts";
import { folderNote, withArtifactNames } from "./lib/artifact-name.ts";
import { artifactScopeQuery, sourceScopeQuery } from "./lib/queries.ts";
import { cmp } from "./lib/kinds.ts";
import { kindLabel, useModel } from "./lib/lenses.ts";
import { kindOf } from "./lib/model.ts";
import {
  ListLink,
  RefLink,
  VIEW_OF,
  label,
  readCitations,
  useKbFacts,
  useSite,
} from "./site/data.tsx";
import "./panel.css";

/** Records by label, artifacts by name: AO's placeholder headline is not a title. */
const shown = withArtifactNames(label);

// ---- Recent, per window: sessionStorage keyed by vault and experience (R6) ----
function storageKey() {
  const { vaultKey, view } = getViewInvocation();
  return recentKey(vaultKey ?? "", view.experienceKey ?? view.id);
}
function readStored(key: string) {
  try {
    return parseRecent(window.sessionStorage.getItem(key));
  } catch {
    return [];
  }
}

function useRecent(context: ViewContext) {
  const [key] = useState(storageKey);
  const [list, setList] = useState(() => readStored(key));
  // The entry as text, so a new context object for the same subject changes nothing.
  const entry = JSON.stringify(recentEntry(context));
  useEffect(() => {
    // Another frame of this window may have written since; add to what is stored.
    setList(addRecent(readStored(key), JSON.parse(entry) as RecentEntry | null));
  }, [key, entry]);
  useEffect(() => {
    try {
      window.sessionStorage.setItem(key, JSON.stringify(list));
    } catch {
      // Storage refused (private mode or full): Recent lasts as long as this frame.
    }
  }, [key, list]);
  return { list, current: (JSON.parse(entry) as RecentEntry | null)?.key };
}

// ---- The locator (R4's highlight rule in R6's panel colours) ----
const MIN_R = 10;

function LocatorMap({ site, scope }: { site: Site; scope: Scope }) {
  const l = layout(site);
  const box = locatorBox(l.nodes.map((n) => ({ ...n, r: Math.max(n.r, MIN_R) + 6 })))!;
  return (
    <svg
      className="akp-map"
      viewBox={`${box.x} ${box.y} ${box.w} ${box.h}`}
      role="img"
      aria-label={`Topic map with ${scope.topics.size} of ${l.nodes.length} concepts highlighted`}
    >
      {l.edges.map(([a, b]) => {
        const on = scope.topics.has(l.nodes[a].path) && scope.topics.has(l.nodes[b].path);
        return (
          <line
            key={`${a}-${b}`}
            className={on ? "akp-edge akp-on" : "akp-edge"}
            x1={l.nodes[a].x}
            y1={l.nodes[a].y}
            x2={l.nodes[b].x}
            y2={l.nodes[b].y}
          />
        );
      })}
      {l.nodes.map((n) => {
        const on = scope.topics.has(n.path);
        const r = Math.max(n.r, MIN_R);
        return (
          <g key={n.path}>
            <circle
              className={`akp-node${on ? " akp-on" : ""}${n.hollow ? " akp-hollow" : ""}`}
              cx={n.x}
              cy={n.y}
              r={r}
            />
            {scope.mark === n.path && <circle className="akp-ring" cx={n.x} cy={n.y} r={r + 6} />}
          </g>
        );
      })}
    </svg>
  );
}

function Locator({ site, context }: { site: Site; context: ViewContext }) {
  const active = useViewActive();
  const path = context.kind === "node" ? context.ref.notePath : "";
  const isSource = site.dates.has(path);
  const isArtifact = site.artifacts.some((a) => a.path === path);
  // The record's scope read, as its page runs it. An artifact's batched follow-up read only
  // adds sources, and the locator draws concepts, so the panel skips it.
  const source = useGraphQL<{ node: { linkingAssertions: (Link & CitationRead)[] } | null }>(
    sourceScopeQuery(path),
    undefined,
    { enabled: isSource },
  );
  const linking = source.data?.node?.linkingAssertions;
  const extra = linking
    ? sourceCandidates(site, path, linking).filter((p) => !linking.some((l) => l.path === p))
    : [];
  const provenance = useQuery({
    queryKey: ["ao-kb", "source-provenance", path, extra],
    enabled: active && !!linking,
    queryFn: ({ signal }) => readCitations(extra, signal),
  });
  const artifact = useGraphQL<{ node: ArtifactRead | null }>(artifactScopeQuery(path), undefined, {
    enabled: isArtifact,
  });
  const scope = locatorScope(site, context, {
    source: linking && provenance.data ? [...linking, ...provenance.data.nodes] : undefined,
    artifact: artifact.data ? (artifact.data.node ?? { path }) : undefined,
  });
  const ready = scope !== undefined;
  const markReady = useMarkReady();
  useEffect(() => {
    if (ready) markReady();
  }, [ready, markReady]);

  // A page the locator cannot place, or a record with no concept in its scope, shows no locator.
  if (scope === null || (scope && scope.topics.size === 0)) return null;
  // The open record is on its own page already; the list names what it connects to.
  const topics = scope
    ? [...scope.topics]
        .filter((p) => p !== path)
        .sort(
          (a, b) =>
            cmp(
              label(site.byPath.get(a)!).toLowerCase(),
              label(site.byPath.get(b)!).toLowerCase(),
            ) || cmp(a, b),
        )
    : [];
  return (
    <section className="akp-section" aria-label="Connects to">
      <h2 className="akp-head">
        Connects to {topics.length > 0 && <span className="akp-count">{topics.length}</span>}
      </h2>
      {scope === undefined ? (
        <p className="akp-note">
          {source.error || provenance.error || artifact.error
            ? "Could not read this record's scope."
            : "Reading where this record sits…"}
        </p>
      ) : (
        <>
          <ul className="akp-list" aria-label="Concepts in this record's scope">
            {topics.map((p) => (
              <li key={p}>
                <RefLink record={site.byPath.get(p)!} className="akp-row">
                  <span className="akp-name">{label(site.byPath.get(p)!)}</span>
                </RefLink>
              </li>
            ))}
          </ul>
          {drawable(site).map ? (
            <LocatorMap site={site} scope={scope} />
          ) : (
            <p className="akp-note">The topic map needs at least 3 concepts.</p>
          )}
        </>
      )}
    </section>
  );
}

// ---- Find by title ----
function openRecord(nav: ReturnType<typeof usePageNavigation>, r: Root) {
  const ref = r.ref as ViewNodeRef | undefined;
  if (ref) nav.openNode(ref, { view: VIEW_OF[ref.typeName ?? ""] });
}

function Find({ site }: { site: Site }) {
  const nav = usePageNavigation();
  const [text, setText] = useState("");
  const index = useMemo(() => titleIndex(site, shown), [site]);
  const matches = findByTitle(index, text);
  const searchAll = () => nav.openSearch({ query: text.trim() });
  return (
    <div className="akp-find">
      <form
        role="search"
        aria-label="Find by title"
        onSubmit={(e) => {
          e.preventDefault();
          if (matches[0]) openRecord(nav, site.byPath.get(matches[0].path)!);
          else if (text.trim()) searchAll();
        }}
      >
        <input
          type="search"
          className="akp-input"
          aria-label="Find by title"
          placeholder="Find by title"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </form>
      {text.trim() && (
        <>
          <ul className="akp-list" aria-label="Title matches">
            {matches.map((m) => (
              <li key={m.path}>
                <RefLink record={site.byPath.get(m.path)!} className="akp-row">
                  <span className="akp-name">{m.label}</span>
                  {m.alias && <span className="akp-aside">also {m.alias}</span>}
                </RefLink>
              </li>
            ))}
          </ul>
          {!matches.length && <p className="akp-note">No title or alias matches.</p>}
          <button type="button" className="akp-row akp-button" onClick={searchAll}>
            <span className="akp-name">Search all text for “{text.trim()}”</span>
          </button>
        </>
      )}
    </div>
  );
}

// ---- The panel ----
function Group({
  title,
  count,
  open,
  children,
}: {
  title: string;
  count?: number;
  open?: boolean;
  children: ReactNode;
}) {
  return (
    <details className="akp-group" open={open}>
      <summary>
        <svg className="akp-caret" viewBox="0 0 16 16" aria-hidden="true">
          <path d="M6 4l4 4-4 4" />
        </svg>
        <span className="akp-name">{title}</span>
        {count !== undefined && <span className="akp-count">{count}</span>}
      </summary>
      {children}
    </details>
  );
}

function Row({ children, count }: { children: ReactNode; count: number }) {
  return (
    <>
      <span className="akp-name">{children}</span>
      <span className="akp-count">{count.toLocaleString("en-US")}</span>
    </>
  );
}

const isModel = (type: string) => type.startsWith("AOKBModel_");
const refKeyOf = (ref: { notePath: string; fragment?: string | null }) =>
  ref.fragment ? `${ref.notePath}#${ref.fragment}` : ref.notePath;
/** `AOKBModel_follow_2d_up_single` → `Follow-up`, until the type's own label loads. */
const fallbackLabel = (type: string) => (isModel(type) ? kindLabel(kindOf(type)) : type);

/** A model record by the row headline the System view shows: its text when the title is an ID. */
function ModelName({ entry }: { entry: Extract<RecentEntry, { kind: "node" }> }) {
  const model = useModel();
  const key = refKeyOf(entry.ref);
  const row = model.data?.rows.find((r) => refKeyOf(r.ref) === key);
  if (row) return <>{row.headline || row.title}</>;
  return <>{model.isPending ? "Reading title…" : entry.ref.notePath.split("/").pop()}</>;
}

function RecentList({ site, list }: { site: Site; list: RecentEntry[] }) {
  const nav = usePageNavigation();
  const typeNames = [...new Set(list.map((e) => (e.kind === "node" ? e.type : e.name)))].sort();
  const names = useMemo(() => typeNames, [typeNames.join("|")]);
  const docs = useTypeDocs(names).docs;
  const typeLabel = (name: string, plural = false) => {
    const doc = docs[name];
    const one = doc?.label ?? fallbackLabel(name);
    if (!plural) return one;
    // The type docs fall back to the singular when no plural is declared.
    return doc?.pluralLabel && doc.pluralLabel !== one
      ? doc.pluralLabel
      : /s$/.test(one)
        ? one
        : `${one}s`;
  };
  // Records the site index does not hold and that are not model records: their indexed title.
  const others = list.flatMap((e) =>
    e.kind === "node" && !site.byPath.has(e.ref.notePath) && !isModel(e.type)
      ? [refKeyOf(e.ref)]
      : [],
  );
  const titles = useGraphQL<Record<string, { title: string } | null>>(
    others.length
      ? `{ ${others.map((ref, i) => `n${i}: node(ref: ${JSON.stringify(ref)}) { title }`).join(" ")} }`
      : "{ __typename }",
    undefined,
    { enabled: others.length > 0 },
  );
  const titleOf = (ref: string) => titles.data?.[`n${others.indexOf(ref)}`]?.title;
  return (
    <ul className="akp-list" aria-label="Recent">
      {list.map((e) => {
        if (e.kind !== "node")
          return (
            <li key={e.key}>
              <button
                type="button"
                className="akp-row akp-button"
                onClick={() => nav.openCollection(e.name)}
              >
                <span className="akp-name">{typeLabel(e.name, true)}</span>
                <span className="akp-aside">list</span>
              </button>
            </li>
          );
        const r = site.byPath.get(e.ref.notePath);
        const file = e.ref.notePath.split("/").pop()!.replace(/\.md$/, "");
        return (
          <li key={e.key}>
            <NodeLink className="akp-row" node={e.ref} view={VIEW_OF[e.type]}>
              <span className="akp-name">
                {r ? (
                  shown(r)
                ) : isModel(e.type) ? (
                  <ModelName entry={e} />
                ) : (
                  (titleOf(refKeyOf(e.ref)) ?? file)
                )}
              </span>
              <span className="akp-aside">{typeLabel(e.type)}</span>
            </NodeLink>
          </li>
        );
      })}
    </ul>
  );
}

function Contents({ site, context }: { site: Site; context: ViewContext }) {
  const facts = useKbFacts();
  const { list, current } = useRecent(context);
  // The open record is the page itself, so Recent starts with the one before it.
  const recent = list.filter((e) => e.key !== current);
  const concepts = [...site.concepts].sort(
    (a, b) => cmp(label(a).toLowerCase(), label(b).toLowerCase()) || cmp(a.path, b.path),
  );
  const sources = folderCounts(site.sources.map((s) => s.path));
  const artifacts = folderCounts(site.artifacts.filter((a) => !folderNote(a)).map((a) => a.path));
  const kinds = kindCounts(site);
  return (
    <>
      {/* The card's title row already names the panel; the KB's own title stays for screen readers. */}
      <h1 className="akp-title sr-only">
        {kbTitle(site.mocs, facts.data?.vault ?? "This KB").title}
      </h1>
      {site.incomplete.length > 0 && (
        <p className="akp-note" role="alert">
          Some records were not read; counts cover only what was.
        </p>
      )}
      <Find site={site} />
      <Locator site={site} context={context} />
      {recent.length > 0 && (
        <section className="akp-section" aria-label="Recent">
          <h2 className="akp-head">Recent</h2>
          <RecentList site={site} list={recent} />
        </section>
      )}
      <Group title="Browse">
        <Group title="Concepts" count={concepts.length}>
          <ul className="akp-list">
            {concepts.map((c) => (
              <li key={c.path}>
                <RefLink record={c} className="akp-row">
                  <Row count={site.members.get(c.path)!.length}>{label(c)}</Row>
                </RefLink>
              </li>
            ))}
          </ul>
        </Group>
        <Group title="Source folders" count={sources.length}>
          <ul className="akp-list">
            {sources.map((f) => (
              <li key={f.folder}>
                <ListLink
                  view="ao-kb.sources"
                  params={{ recordFolder: f.folder }}
                  className="akp-row"
                  label={`${f.folder || "Vault root"}, ${f.count} sources`}
                >
                  <Row count={f.count}>{folderLabel(f.folder)}</Row>
                </ListLink>
              </li>
            ))}
          </ul>
        </Group>
        <Group title="Artifact folders" count={artifacts.length}>
          <ul className="akp-list">
            {artifacts.map((f) => (
              <li key={f.folder}>
                <ListLink
                  view="ao-kb.artifacts"
                  params={{ recordFolder: f.folder }}
                  className="akp-row"
                  label={`${f.folder || "Vault root"}, ${f.count} artifacts`}
                >
                  <Row count={f.count}>{folderLabel(f.folder)}</Row>
                </ListLink>
              </li>
            ))}
          </ul>
        </Group>
        <Group title="Assertion kinds" count={kinds.length}>
          <ul className="akp-list">
            {kinds.map((k) => (
              <li key={k.kind}>
                <ListLink
                  view="ao-kb.assertions"
                  params={{ assertionKind: k.kind }}
                  className="akp-row"
                >
                  <Row count={k.count}>{k.kind}</Row>
                </ListLink>
              </li>
            ))}
          </ul>
        </Group>
      </Group>
    </>
  );
}

export default function KnowledgePanel() {
  const { context } = useViewLocation();
  const { query, site } = useSite();
  return (
    <div className="akp-panel">
      {site ? (
        <Contents site={site} context={context} />
      ) : query.error ? (
        <p className="akp-note akp-failed" role="alert">
          Could not read the KB: {String((query.error as Error).message ?? query.error)}
        </p>
      ) : (
        <p className="akp-note">Reading the KB…</p>
      )}
    </div>
  );
}
