import { useEffect, useState } from "react";
import {
  DisclosureIcon,
  SectionBody,
  sectionStatus,
  useMarkReady,
  usePageNavigation,
  useViewActive,
  useViewLocation,
  useViewParams,
  workspaceViewHref,
} from "@rhizome/kit";
import { ArrowUpRight, LayoutDashboard, Map as MapIcon, Search, ChevronRight } from "lucide-react";
import { step } from "./boards/model.ts";
import { GROUP } from "./lib/contexts.ts";
import type { DirectoryGroup } from "./lib/directory.ts";
import { byKindGroup, type OAssertion, type OConcept, type Site } from "./lib/site.ts";
import { Incomplete, ListLink, RefLink, plural, useSite } from "./site/data.tsx";
import { useDirectory } from "./site/directory.ts";
import { useHomeHeader } from "./home-header.ts";
import "./knowledge.css";
import "./decision.css";
import "./reader.css";

function Topic({ topic, site }: { topic: OConcept; site: Site }) {
  const [open, setOpen] = useState(false);
  const title = topic.name || topic.title;
  const members = site.members.get(topic.path) ?? [];
  const examples = open
    ? byKindGroup(site, members)
        .slice(0, 3)
        .map((g) => site.byPath.get(g.items[0]) as OAssertion)
    : [];
  return (
    <div className="kx-topic">
      <RefLink record={topic} className="kx-topic-link">
        <span className="link-title">{title}</span>
        {topic.headline && topic.headline !== title && (
          <span className="kx-summary">{topic.headline}</span>
        )}
      </RefLink>
      {members.length > 0 && (
        <button
          type="button"
          className="kx-members"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          aria-label={`${plural(members.length, "claim")} in ${title}`}
        >
          {plural(members.length, "claim")}
          <DisclosureIcon open={open} />
        </button>
      )}
      {open && (
        <div className="kx-examples">
          <strong>Example claims</strong>
          {examples.map((row) => (
            <div key={row.path} className="kx-example">
              <span>{row.kind || "Kind not recorded"}</span>
              <RefLink record={row}>{row.headline || row.title}</RefLink>
            </div>
          ))}
          <ListLink view="kb.assertions" params={{ concept: topic.path }} className="kb-act">
            See all {plural(members.length, "claim")}
            <ArrowUpRight size={14} aria-hidden />
          </ListLink>
        </div>
      )}
    </div>
  );
}

function ReadingList({
  group,
  site,
  topics,
}: {
  group: DirectoryGroup;
  site: Site;
  topics: Map<string, OConcept>;
}) {
  return (
    <section className="kx-reading">
      <div className="kb-heading">
        <h2 className="kx-title">{group.title}</h2>
        {group.area && (
          <>
            <ListLink
              view="kb.explore"
              params={{ mode: "boards", board: step.area(group.area) }}
              className="kb-act"
            >
              <LayoutDashboard size={15} aria-hidden />
              Open in Boards
              <ArrowUpRight size={14} aria-hidden />
            </ListLink>
            <ListLink
              view="kb.explore"
              params={{ mode: "atlas", area: group.area }}
              className="kb-act"
            >
              <MapIcon size={15} aria-hidden />
              Open in Atlas
              <ArrowUpRight size={14} aria-hidden />
            </ListLink>
          </>
        )}
      </div>
      {group.sections.map((s) => (
        <section className="kx-shelf" key={s.area}>
          <h3>{s.area === group.area ? "Topics" : s.title}</h3>
          {s.concepts.map((path) => (
            <Topic key={path} topic={topics.get(path)!} site={site} />
          ))}
        </section>
      ))}
    </section>
  );
}

export default function Reader() {
  const { params, tabId } = useViewLocation();
  const active = useViewActive();
  const legacy = "find" in params || "concept" in params;
  useEffect(() => {
    if (!active || !legacy) return;
    // The old Home omitted the presentation ID. Pushing a new URL traps Back on this redirect.
    const workspace = tabId ? window.parent : window;
    workspace.location.replace(workspaceViewHref("kb.home", GROUP, params));
  }, [active, legacy, params, tabId]);

  return legacy ? null : <AreaReader />;
}

function AreaReader() {
  const { site, query } = useSite();
  const { area } = useViewParams();
  const { setViewParams } = usePageNavigation();
  const [find, setFind] = useState("");
  const input = useHomeHeader<HTMLInputElement>();
  const { areas, byPath, groups, shown, tone } = useDirectory(site, find);
  const current = shown.find((g) => (g.area || "unfiled") === area) ?? shown[0];
  const ready = useMarkReady();
  useEffect(() => {
    if (!query.isPending && !areas.query.isPending) ready();
  }, [query.isPending, areas.query.isPending, ready]);

  return (
    <main className="ak-page ak-site">
      <SectionBody status={sectionStatus(query, areas.query)} what="the topics and areas">
        {() =>
          site && (
            <>
              <Incomplete site={site} />
              <Incomplete site={areas} />
              <div className="kx-spread">
                <aside aria-label="Explore areas">
                  <label className="kx-search">
                    <Search size={16} aria-hidden />
                    <input
                      type="search"
                      ref={input}
                      aria-label="Find a topic"
                      placeholder={`Search ${plural(byPath.size, "topic")}`}
                      value={find}
                      onChange={(event) => setFind(event.target.value)}
                    />
                  </label>
                  <div className="kx-index">
                    {shown.map((g) => (
                      <button
                        type="button"
                        key={g.area}
                        aria-pressed={current === g}
                        onClick={() => setViewParams({ area: g.area || "unfiled" })}
                      >
                        <i className="kb-dot" data-tone={tone(g)} aria-hidden />
                        {g.title}
                        <span>{plural(g.concepts.length, "topic")}</span>
                        <ChevronRight size={15} aria-hidden />
                      </button>
                    ))}
                  </div>
                  {groups.some((g) => g.area) && (
                    <div className="kb-actions">
                      <ListLink view="kb.explore" params={{ mode: "boards" }} className="kb-act">
                        All boards <ArrowUpRight size={14} aria-hidden />
                      </ListLink>
                      <ListLink view="kb.explore" params={{ mode: "atlas" }} className="kb-act">
                        Full Atlas <ArrowUpRight size={14} aria-hidden />
                      </ListLink>
                    </div>
                  )}
                </aside>
                {current ? (
                  <ReadingList key={current.area} group={current} site={site} topics={byPath} />
                ) : (
                  <p className="kx-note">
                    {byPath.size ? "No topics match this search." : "No topics yet."}
                  </p>
                )}
              </div>
            </>
          )
        }
      </SectionBody>
    </main>
  );
}
