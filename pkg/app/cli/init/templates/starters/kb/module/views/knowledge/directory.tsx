// The topic directory (Knowledge > Topics > Directory): every concept filed under the area tree,
// each named by its own stored headline with its member assertions and related topics, and an
// inspector for the chosen topic. The map stays one click away on the same tab. The chosen topic,
// the search and the open groups live in the view's params, so Back returns to the same place.
// Reads: the site (orientation query), the area tree, and for the chosen topic its own record and
// the decision scope read of its members; no other bodies (SPEC-0135 R5).
import { Fragment, useEffect, useMemo, useRef, useState } from "react";
import type { ViewNodeRef } from "@rhizome/kit";
import { SectionBody, sectionStatus, usePageNavigation, useViewParams } from "@rhizome/kit";
import {
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  FileText,
  FolderOpen,
  GitCompareArrows,
  MessageCircleQuestion,
  Network,
  Search,
  X,
} from "lucide-react";
import {
  chosenTopic,
  directory,
  filterDirectory,
  placeOf,
  topicAlias,
  topicQuestions,
  topicTitle,
} from "./lib/directory.ts";
import type { DirectoryArea, DirectoryConcept } from "./lib/directory.ts";
import type { OAssertion, OConcept, Site } from "./lib/site.ts";
import { noteBody } from "./lib/locators.ts";
import { plain } from "./lib/decisions.ts";
import {
  Incomplete,
  ListLink,
  plural,
  useAreas,
  useDecisionScope,
  useOwnRecord,
} from "./site/data.tsx";
import "./decision.css";

const TONES = 6;
const text = (v: unknown) => (typeof v === "string" ? v : "");

/** The first paragraph of a concept's body, wikilinks as plain text. */
const summary = (content?: string | null) =>
  plain(
    noteBody(content ?? "")
      .split(/\n\s*\n/)
      .map((p) => p.trim())
      .find((p) => p && !p.startsWith("#") && !p.startsWith("<!--")) ?? "",
  );

function Inspector({
  site,
  path,
  crumbs,
  product,
}: {
  site: Site;
  path: string;
  crumbs: string[];
  product: string;
}) {
  const { setViewParams } = usePageNavigation();
  const c = site.byPath.get(path) as OConcept | undefined;
  const own = useOwnRecord<OConcept & { abstract?: string | null; content?: string | null }>(
    path,
    "... on Concept { abstract content }",
  );
  const about = own.data?.node?.abstract?.trim() || summary(own.data?.node?.content);
  const members = site.members.get(path) ?? [];
  const { all } = useDecisionScope(members, site);
  const related = site.related.get(path) ?? [];
  const scope: Record<string, string> = product ? { product } : {};
  const { rows: questions, questions: asked } = useMemo(() => {
    const rows = members.flatMap((m) => {
      const a = site.byPath.get(m) as OAssertion | undefined;
      return a ? [{ path: m, kind: a.kind, headline: a.headline, title: a.title }] : [];
    });
    return topicQuestions(path, rows, all, product);
  }, [all, members, path, site, product]);
  if (!c) return null;
  return (
    <>
      <div className="kb-block">
        <p className="kb-crumbs">
          {crumbs.map((t, i) => (
            <span key={i} className="kb-crumb">
              {i > 0 && <ChevronRight size={14} aria-hidden />}
              {t}
            </span>
          ))}
        </p>
        <div className="kb-reading kb-small">
          <h3>{topicTitle(c)}</h3>
          {about && <p>{about}</p>}
          <div className="kb-actions">
            {c.ref ? (
              <ListLink
                className="kb-act"
                node={c.ref as ViewNodeRef}
                view="kb.concept"
                params={scope}
              >
                Open topic
                <ArrowUpRight size={14} aria-hidden />
              </ListLink>
            ) : null}
            <ListLink view="kb.assertions" params={{ concept: path, ...scope }} className="kb-act">
              {plural(members.length, "assertion")}
            </ListLink>
          </div>
        </div>
      </div>
      {questions.length > 0 && (
        <div className="kb-block">
          <div className="kb-heading kb-ruled">
            <h2 className="kb-h2">Questions in this topic</h2>
            {asked > questions.filter((q) => q.kind === "question").length && (
              <ListLink
                view="kb.assertions"
                params={{ concept: path, assertionKind: "question", ...scope }}
                className="kb-act"
              >
                All {asked}
              </ListLink>
            )}
          </div>
          <ul className="kb-rows">
            {questions.map((q) => {
              const body = (
                <>
                  <span className="kb-sym" aria-hidden>
                    {q.kind === "question" ? (
                      <MessageCircleQuestion size={16} />
                    ) : (
                      <GitCompareArrows size={16} />
                    )}
                  </span>
                  <span className="kb-grow">
                    <span className="kb-rowname">{q.title}</span>
                    <span className="kb-detail">
                      {q.kind === "question"
                        ? "A question recorded in this topic."
                        : "Compare the earlier position with its replacement."}
                    </span>
                  </span>
                  <ChevronRight size={16} className="kb-chev" aria-hidden />
                </>
              );
              const ref = site.byPath.get(q.path)?.ref as ViewNodeRef | undefined;
              return (
                <li key={q.key}>
                  {q.kind === "replacement" ? (
                    <ListLink
                      view="kb.assertions"
                      params={q.params}
                      className="kb-listrow kb-linkrow"
                    >
                      {body}
                    </ListLink>
                  ) : ref ? (
                    <ListLink
                      node={ref}
                      view="kb.assertion"
                      params={q.params}
                      className="kb-listrow kb-linkrow"
                    >
                      {body}
                    </ListLink>
                  ) : (
                    <span className="kb-listrow">{body}</span>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      )}
      <div className="kb-block">
        <div className="kb-heading kb-ruled">
          <h2 className="kb-h2">More ways to explore</h2>
        </div>
        <ul className="kb-rows">
          {related.length > 0 && (
            <li>
              <button
                type="button"
                className="kb-listrow kb-linkrow"
                onClick={() => setViewParams({ layout: "map", concept: path })}
              >
                <Network size={16} className="kb-sym" aria-hidden />
                <span className="kb-grow">
                  <span className="kb-rowname">View connected topics</span>
                  <span className="kb-detail">
                    Inspect the {plural(related.length, "recorded relationship")}.
                  </span>
                </span>
                <ChevronRight size={16} className="kb-chev" aria-hidden />
              </button>
            </li>
          )}
          <li>
            <button
              type="button"
              className="kb-listrow kb-linkrow"
              onClick={() => setViewParams({ tab: "sources", layout: null })}
            >
              <FileText size={16} className="kb-sym" aria-hidden />
              <span className="kb-grow">
                <span className="kb-rowname">Find the source material</span>
                <span className="kb-detail">Browse dated evidence.</span>
              </span>
              <ChevronRight size={16} className="kb-chev" aria-hidden />
            </button>
          </li>
        </ul>
      </div>
    </>
  );
}

/** The search box: its text is the `find` param, written after a pause like the list filters. */
function useFind() {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const find = text(params.find);
  const [draft, setDraft] = useState(find);
  useEffect(() => setDraft(find), [find]);
  useEffect(() => {
    if (draft === find) return;
    // A new search opens the groups it matches, so the remembered expansion is dropped.
    const timer = setTimeout(() => setViewParams({ find: draft || null, open: null }), 300);
    return () => clearTimeout(timer);
  }, [draft, find]);
  return { find, draft, setDraft };
}

export function TopicDirectory({ site, product }: { site: Site; product: string }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const areas = useAreas();
  const { find, draft, setDraft } = useFind();
  const field = useRef<HTMLInputElement>(null);
  const concepts = site.concepts as DirectoryConcept[];
  const byPath = useMemo(() => new Map(concepts.map((c) => [c.path, c])), [concepts]);
  const members = (p: string) => site.members.get(p)?.length ?? 0;
  const groups = useMemo(() => {
    const rows: DirectoryArea[] = (areas.areas ?? []).map((a) => ({
      path: a.path,
      title: a.title,
      parent: a.parent?.path ?? null,
      concepts: (a.concepts ?? []).map((c) => c.path),
    }));
    return directory(rows, concepts, members);
  }, [areas.areas, concepts, site]);
  const shown = useMemo(() => filterDirectory(groups, byPath, find), [groups, byPath, find]);
  // The chosen topic is always one the list shows: the `concept` param when listed, else the
  // listed topic with the most assertions, else none.
  const chosen = chosenTopic(shown, text(params.concept), members);
  const place = chosen ? placeOf(groups, chosen) : undefined;
  // Open groups: the `open` param once a reader toggles one; before that, the groups a search
  // matches, or only the chosen topic's group.
  const opened = useMemo(() => {
    if (typeof params.open === "string") return new Set(params.open.split(",").filter(Boolean));
    if (find.trim()) return new Set(shown.map((g) => g.area || "rest"));
    return new Set(place ? [place.group.area || "rest"] : []);
  }, [params.open, find, shown, place?.group.area]);
  const toggle = (key: string) => {
    const next = new Set(opened);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setViewParams({ open: [...next].join(",") });
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "f") {
        e.preventDefault();
        field.current?.focus();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  const inspector = chosen ? (
    <Inspector
      site={site}
      path={chosen}
      product={product}
      crumbs={[
        ...(place?.group.area ? [place.group.title] : []),
        byPath.get(chosen)?.name || byPath.get(chosen)?.title || "",
      ]}
    />
  ) : undefined;
  const untopiced = site.assertions.filter((a) => !site.conceptsOf.get(a.path)?.length).length;
  const mac = typeof navigator !== "undefined" && /Mac/.test(navigator.platform);
  return (
    <div className="kb-grid kb-browse">
      <section>
        <div className="kb-block">
          <div className="kb-heading">
            <h2 className="kb-h2">Browse topics</h2>
            <label className="kb-term kb-term-sm kb-findtopic">
              <Search size={14} aria-hidden />
              <input
                ref={field}
                type="search"
                aria-label="Find a topic"
                placeholder="Find a topic"
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") setViewParams({ find: draft || null, open: null });
                }}
              />
              {draft ? (
                <button
                  type="button"
                  aria-label="Clear the search"
                  onClick={() => {
                    setDraft("");
                    setViewParams({ find: null, open: null });
                  }}
                >
                  <X size={13} aria-hidden />
                </button>
              ) : (
                <kbd>{mac ? "⌘ F" : "Ctrl F"}</kbd>
              )}
            </label>
          </div>
          <Incomplete site={areas} />
          <SectionBody status={sectionStatus(areas.query)} what="the areas">
            {() =>
              shown.length ? (
                <div className="kb-topics">
                  {shown.map((g, gi) => {
                    const key = g.area || "rest";
                    const expanded = opened.has(key);
                    return (
                      <div key={key} className="kb-topicgroup">
                        <button
                          type="button"
                          className="kb-listrow kb-tight kb-grouprow"
                          aria-expanded={expanded}
                          onClick={() => toggle(key)}
                        >
                          <span
                            className="kb-dot"
                            data-tone={
                              g.area ? groups.findIndex((x) => x.area === g.area) % TONES : "rest"
                            }
                            aria-hidden
                          />
                          <span className="kb-grow kb-rowname">{g.title}</span>
                          <span className="kb-detail kb-groupcount">
                            {plural(g.concepts.length, "topic")}
                          </span>
                          {expanded ? (
                            <ChevronDown size={15} className="kb-chev" aria-hidden />
                          ) : (
                            <ChevronRight size={15} className="kb-chev" aria-hidden />
                          )}
                        </button>
                        {expanded && (
                          <div className="kb-inside" role="table" aria-label={`${g.title} topics`}>
                            {g.sections.map((s) => (
                              <div key={s.area || `rest-${gi}`} role="rowgroup">
                                <div className="kb-topicrow kb-th" role="row">
                                  <span role="columnheader">{s.title}</span>
                                  <span role="columnheader">Assertions</span>
                                  <span role="columnheader">Related topics</span>
                                  <span />
                                </div>
                                {s.concepts.map((p) => {
                                  const c = byPath.get(p)!;
                                  const row = (
                                    <button
                                      key={p}
                                      type="button"
                                      role="row"
                                      className="kb-topicrow"
                                      aria-pressed={p === chosen}
                                      onClick={() => setViewParams({ concept: p })}
                                    >
                                      <span role="cell" className="kb-grow">
                                        <span className="kb-rowname">{topicTitle(c)}</span>
                                        {topicAlias(c) && (
                                          <span className="kb-detail">{topicAlias(c)}</span>
                                        )}
                                      </span>
                                      <span role="cell">{members(p)}</span>
                                      <span role="cell">{site.related.get(p)?.length ?? 0}</span>
                                      <ChevronRight size={15} className="kb-chev" aria-hidden />
                                    </button>
                                  );
                                  // Narrow layouts hide the side column and open the inspector
                                  // here, beneath the chosen row (CSS decides which one shows).
                                  return p === chosen ? (
                                    <Fragment key={p}>
                                      {row}
                                      <div role="row">
                                        <div role="cell" className="kb-inline-inspector">
                                          {inspector}
                                        </div>
                                      </div>
                                    </Fragment>
                                  ) : (
                                    row
                                  );
                                })}
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              ) : (
                <p className="kb-subtle">
                  {find.trim() ? `No topic name contains “${find.trim()}”.` : "No topics yet."}
                </p>
              )
            }
          </SectionBody>
        </div>
        {untopiced > 0 && (
          <div className="kb-block">
            <div className="kb-notice">
              <FolderOpen size={16} aria-hidden />
              <span className="kb-grow">
                {plural(untopiced, "assertion")} {untopiced === 1 ? "has" : "have"} no topic.
              </span>
              <ListLink
                view="kb.assertions"
                params={{ gap: "assertion-no-concept", ...(product ? { product } : {}) }}
                className="kb-act"
              >
                {untopiced === 1
                  ? "View it"
                  : untopiced === 2
                    ? "View both"
                    : `View all ${untopiced}`}
              </ListLink>
            </div>
          </div>
        )}
      </section>
      {/* Sticky, so choosing a topic low in a long list keeps its inspector in view. */}
      {/* When the chosen row is folded away, narrow layouts keep the side column instead. */}
      <section
        className={`kb-side kb-sticky${place && opened.has(place.group.area || "rest") ? "" : " kb-keep"}`}
      >
        {inspector ?? <p className="kb-subtle kb-block">No topic is selected.</p>}
      </section>
    </div>
  );
}
