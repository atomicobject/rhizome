// The Knowledge panel (SPEC-0135 US7): the sidebar panel the Knowledge experience shows while
// it presents the active tab's subject. It stays mounted across subjects, so find text and
// scroll survive navigation; the Recent list lives in sessionStorage, so it also survives the
// panel frame being evicted. Everything it counts comes from the site library.
import { useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Panel,
  PanelFind,
  PanelGroup,
  PanelMessage,
  PanelRow,
  PanelSection,
  getViewInvocation,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useTypeDocs,
  useViewActive,
  useViewLocation,
  workspaceViewHref,
} from "@rhizome/kit";
import type { ViewContext, ViewNodeRef, ViewParamValue } from "@rhizome/kit";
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
import { VIEW_OF, contextOf, label, readCitations, useKbFacts, useSite } from "./site/data.tsx";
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
  if (scope === undefined)
    return source.error || provenance.error || artifact.error ? (
      <PanelMessage
        tone="risk"
        onRetry={() => {
          for (const read of [source, provenance, artifact]) if (read.error) void read.refetch();
        }}
      >
        Could not read this record's scope.
      </PanelMessage>
    ) : (
      <PanelMessage>Reading where this record sits…</PanelMessage>
    );
  return (
    <>
      {topics.length > 0 ? (
        <PanelSection title="Connects to" count={topics.length}>
          {topics.map((p) => (
            <RecordRow key={p} record={site.byPath.get(p)!}>
              {label(site.byPath.get(p)!)}
            </RecordRow>
          ))}
        </PanelSection>
      ) : (
        <PanelMessage>This record connects to no concepts.</PanelMessage>
      )}
      {drawable(site).map ? (
        <LocatorMap site={site} scope={scope} />
      ) : (
        <PanelMessage>The topic map needs at least 3 concepts.</PanelMessage>
      )}
    </>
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
    <>
      <PanelFind
        label="Find by title"
        value={text}
        onChange={(e) => setText(e.target.value)}
        onSubmit={() => {
          if (matches[0]) openRecord(nav, site.byPath.get(matches[0].path)!);
          else if (text.trim()) searchAll();
        }}
      />
      {text.trim() && (
        <>
          {matches.length > 0 ? (
            <PanelSection title="Matches" count={matches.length}>
              {matches.map((m) => (
                <RecordRow
                  key={m.path}
                  record={site.byPath.get(m.path)!}
                  note={m.alias && `also ${m.alias}`}
                >
                  {m.label}
                </RecordRow>
              ))}
            </PanelSection>
          ) : (
            <PanelMessage>No title or alias matches.</PanelMessage>
          )}
          <ul className="akp-list">
            <PanelRow onOpen={searchAll}>Search all text for “{text.trim()}”</PanelRow>
          </ul>
        </>
      )}
    </>
  );
}

// ---- The panel ----
/** A record's row, which opens the record in its own view. */
function RecordRow({
  record,
  note,
  children,
}: {
  record: Root;
  note?: ReactNode;
  children: ReactNode;
}) {
  const ref = record.ref as ViewNodeRef | undefined;
  if (!ref) return null;
  return (
    <PanelRow node={ref} view={VIEW_OF[ref.typeName ?? ""]} note={note}>
      {children}
    </PanelRow>
  );
}

/** A list's row, which opens the list with its filter on. */
function ListRow({
  view,
  params,
  count,
  label,
  children,
}: {
  view: string;
  params: Record<string, ViewParamValue>;
  count: number;
  label?: string;
  children: ReactNode;
}) {
  const nav = usePageNavigation();
  const href = workspaceViewHref(view, contextOf(view), params);
  return (
    <PanelRow
      href={href}
      onOpen={({ beside }) =>
        beside
          ? void window.open(href, "_blank", "noopener")
          : nav.openView(view, contextOf(view), params)
      }
      note={count.toLocaleString("en-US")}
      label={label}
    >
      {children}
    </PanelRow>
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
    <PanelSection title="Recent">
      {list.map((e) => {
        if (e.kind !== "node")
          return (
            <PanelRow key={e.key} onOpen={() => nav.openCollection(e.name)} note="list">
              {typeLabel(e.name, true)}
            </PanelRow>
          );
        const r = site.byPath.get(e.ref.notePath);
        const file = e.ref.notePath.split("/").pop()!.replace(/\.md$/, "");
        return (
          <PanelRow key={e.key} node={e.ref} view={VIEW_OF[e.type]} note={typeLabel(e.type)}>
            {r ? (
              shown(r)
            ) : isModel(e.type) ? (
              <ModelName entry={e} />
            ) : (
              (titleOf(refKeyOf(e.ref)) ?? file)
            )}
          </PanelRow>
        );
      })}
    </PanelSection>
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
      <h1 className="sr-only">{kbTitle(site.mocs, facts.data?.vault ?? "This KB").title}</h1>
      {site.incomplete.length > 0 && (
        <PanelMessage tone="risk">
          Some records were not read; counts cover only what was.
        </PanelMessage>
      )}
      <Find site={site} />
      <Locator site={site} context={context} />
      {recent.length > 0 && <RecentList site={site} list={recent} />}
      <PanelGroup title="Browse">
        <PanelGroup title="Concepts" count={concepts.length}>
          <ul>
            {concepts.map((c) => (
              <RecordRow
                key={c.path}
                record={c}
                note={site.members.get(c.path)!.length.toLocaleString("en-US")}
              >
                {label(c)}
              </RecordRow>
            ))}
          </ul>
        </PanelGroup>
        <PanelGroup title="Source folders" count={sources.length}>
          <ul>
            {sources.map((f) => (
              <ListRow
                key={f.folder}
                view="ao-kb.sources"
                params={{ recordFolder: f.folder }}
                count={f.count}
                label={`${f.folder || "Vault root"}, ${f.count} sources`}
              >
                {folderLabel(f.folder)}
              </ListRow>
            ))}
          </ul>
        </PanelGroup>
        <PanelGroup title="Artifact folders" count={artifacts.length}>
          <ul>
            {artifacts.map((f) => (
              <ListRow
                key={f.folder}
                view="ao-kb.artifacts"
                params={{ recordFolder: f.folder }}
                count={f.count}
                label={`${f.folder || "Vault root"}, ${f.count} artifacts`}
              >
                {folderLabel(f.folder)}
              </ListRow>
            ))}
          </ul>
        </PanelGroup>
        <PanelGroup title="Assertion kinds" count={kinds.length}>
          <ul>
            {kinds.map((k) => (
              <ListRow
                key={k.kind}
                view="ao-kb.assertions"
                params={{ assertionKind: k.kind }}
                count={k.count}
              >
                {k.kind}
              </ListRow>
            ))}
          </ul>
        </PanelGroup>
      </PanelGroup>
    </>
  );
}

export default function KnowledgePanel() {
  const { context } = useViewLocation();
  const { query, site } = useSite();
  return (
    <Panel label="Knowledge Base">
      {site ? (
        <Contents site={site} context={context} />
      ) : query.error ? (
        <PanelMessage tone="risk" onRetry={query.refetch}>
          Could not read the KB: {String((query.error as Error).message ?? query.error)}
        </PanelMessage>
      ) : (
        <PanelMessage>Reading the KB…</PanelMessage>
      )}
    </Panel>
  );
}
