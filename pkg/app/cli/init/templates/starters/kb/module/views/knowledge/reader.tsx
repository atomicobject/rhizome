// Home: every topic the KB keeps, filed under its area, with the open topic's claims beside it.
import { Fragment, useEffect } from "react";
import {
  Answer,
  Band,
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
  usePageNavigation,
  useViewActive,
  useViewLocation,
  useViewParams,
  workspaceViewHref,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { step } from "./boards/model.ts";
import { conceptCite } from "./lib/cite.ts";
import { GROUP } from "./lib/contexts.ts";
import type { DirectoryGroup } from "./lib/directory.ts";
import { KIND_GROUPS } from "./lib/kinds.ts";
import { byKindGroup, type OAssertion, type OConcept, type Site } from "./lib/site.ts";
import { DateValue, NoMatch } from "./parts.tsx";
import { BoardsIcon, LeafLink, PageAction, PageLink, TopicLeaf } from "./leaves.tsx";
import { Count, Find, Pick, SheetPage, Tools } from "./sheet.tsx";
import { incompleteNote, plural, useSite } from "./site/data.tsx";
import { useDirectory } from "./site/directory.ts";
import { useHomeHeader } from "./home-header.ts";

export default function Reader() {
  const { params, tabId } = useViewLocation();
  const active = useViewActive();
  // Decision check has these params; Home names its own search `topic`.
  const legacy = "find" in params || "concept" in params;
  useEffect(() => {
    if (!active || !legacy) return;
    // The old Home omitted the presentation ID. Pushing a new URL traps Back on this redirect.
    const workspace = tabId ? window.parent : window;
    workspace.location.replace(workspaceViewHref("kb.home", GROUP, params));
  }, [active, legacy, params, tabId]);

  return legacy ? null : <AreaReader />;
}

/** The newest dated source any of these claims was drawn from. */
function latestSource(site: Site, claims: readonly string[]) {
  let latest = "";
  for (const path of claims) {
    const raw = (site.byPath.get(path) as OAssertion | undefined)?.provenanceSource;
    const date = raw ? site.dates.get(site.resolveSource(raw) ?? "")?.date : undefined;
    if (date && date > latest) latest = date;
  }
  return latest;
}

/** What kinds of claim a topic holds, as long as it holds many. */
function Holds({ site, claims, most }: { site: Site; claims: string[]; most: number }) {
  const groups = byKindGroup(site, claims);
  const words = groups.map((g) => `${g.items.length} ${g.label.toLocaleLowerCase()}`).join(", ");
  return (
    <span className="ak-holds" role="img" aria-label={words} title={words}>
      {groups.map((g) => (
        <i
          key={g.id}
          style={{
            width: `${(g.items.length / most) * 100}%`,
            background: `var(--kind-${g.id})`,
          }}
        />
      ))}
    </span>
  );
}

const unfiled = (g: DirectoryGroup) => g.area || "unfiled";

function AreaReader() {
  const { site, query } = useSite();
  const { area, topic } = useViewParams();
  const { setViewParams } = usePageNavigation();
  const { searchRef, ...header } = useHomeHeader<HTMLInputElement>();
  const find = typeof topic === "string" ? topic : "";
  const { areas, byPath, groups, shown } = useDirectory(site, find);
  const only = typeof area === "string" ? groups.find((g) => unfiled(g) === area) : undefined;
  const listed = only ? shown.filter((g) => unfiled(g) === unfiled(only)) : shown;
  const ready = useMarkReady();
  useEffect(() => {
    if (!query.isPending && !areas.query.isPending) ready();
  }, [query.isPending, areas.query.isPending, ready]);

  // A topic two areas list has one row in each, so its id names the area too.
  const rows = listed.flatMap((group) =>
    group.sections.flatMap((section) =>
      section.concepts.map((path) => ({ id: `${path}@${section.area}`, path, group, section })),
    ),
  );
  const selection = useLedgerSelection({ ids: rows.map((r) => r.id), param: "record" });
  const open = rows.find((r) => r.id === selection.selected);
  const members = (path: string) => site?.members.get(path) ?? [];
  const most = Math.max(1, ...[...byPath.keys()].map((path) => members(path).length));
  const newest = site?.dated.at(-1);
  const filed = groups.filter((g) => g.area).length;
  const notes = [site, areas].flatMap((read) => (read && incompleteNote(read)) || []);

  return (
    <SheetPage title="Knowledge Base" {...header}>
      <Ledger
        label="Topics by area"
        what="the topics and areas"
        status={sectionStatus(query, areas.query)}
        partial={notes.length ? notes.join(" ") : undefined}
        markWidth={0}
        selection={selection}
        columns={[
          { label: "Topic" },
          { label: "What it holds", width: "minmax(90px, 0.3fr)", narrow: "hide" },
          { label: "Claims", width: "54px", align: "end" },
          { label: "Latest source", width: "92px", align: "end", narrow: "hide" },
        ]}
        answer={
          <>
            {site && site.assertions.length > 0 && !only && !find && (
              <Answer
                verdict={`${plural(site.assertions.length, "claim")} from ${plural(site.sources.length, "source")}.`}
              >
                They cover {plural(site.concepts.length, "topic")}
                {filed > 0 && ` in ${plural(filed, "area")}`}.
                {newest && (
                  <>
                    {" "}
                    The latest source is <LeafLink record={site.byPath.get(newest)!} />, from{" "}
                    <DateValue value={site.dates.get(newest)!.date} short />.
                  </>
                )}
              </Answer>
            )}
            <Tools>
              <Find
                ref={searchRef}
                label="Find a topic"
                placeholder={byPath.size ? `Find one of ${plural(byPath.size, "topic")}` : "Find a topic"}
                value={find}
                onChange={(value) => setViewParams({ topic: value || null }, { replace: true })}
              />
              <Pick
                label="Area"
                clear="the area filter"
                all="All areas"
                value={only ? unfiled(only) : ""}
                shown={only?.title}
                options={
                  filed
                    ? groups.map((g) => ({
                        value: unfiled(g),
                        label: g.title,
                        count: g.concepts.length,
                      }))
                    : []
                }
                onChange={(value) => setViewParams({ area: value })}
              />
              {find ? (
                <Count n={new Set(rows.map((r) => r.path)).size} one="topic" />
              ) : (
                filed > 0 && (
                  <span className="ak-tools-end">
                    <PageLink view="kb.explore" params={{ mode: "boards" }}>
                      All boards
                    </PageLink>
                    <PageLink view="kb.explore" params={{ mode: "atlas" }}>
                      Full Atlas
                    </PageLink>
                  </span>
                )
              )}
            </Tools>
          </>
        }
        foot={
          site &&
          KIND_GROUPS.map((g) => (
            <span key={g.id} className="ak-kinds">
              <i style={{ background: `var(--kind-${g.id})` }} aria-hidden="true" />
              {g.label}
            </span>
          ))
        }
        leaf={
          open &&
          site && (
            <TopicLeaf
              key={open.path}
              topic={site.byPath.get(open.path) as OConcept}
              site={site}
              areaPath={open.group.area || undefined}
              area={
                open.group.area ? (
                  <>
                    {open.group.title}
                    {open.section.area !== open.group.area && `, ${open.section.title}`}
                  </>
                ) : (
                  "In no area"
                )
              }
              actions={
                open.section.area && (
                  <PageAction
                    view="kb.explore"
                    params={{ mode: "boards", board: step.area(open.section.area) }}
                    icon={<BoardsIcon />}
                    shortcut="B"
                  >
                    Board
                  </PageAction>
                )
              }
            />
          )
        }
      >
        {site &&
          listed.map((group) => (
            <Fragment key={group.area}>
              <Band
                title={group.title}
                record={!!group.area}
                count={group.concepts.length}
                note={
                  group.area && (
                    <span className="ak-band-links">
                      <PageLink
                        view="kb.explore"
                        params={{ mode: "boards", board: step.area(group.area) }}
                      >
                        Open in Boards
                      </PageLink>
                      <PageLink view="kb.explore" params={{ mode: "atlas", area: group.area }}>
                        Open in Atlas
                      </PageLink>
                    </span>
                  )
                }
              />
              {group.sections.map((section) => (
                <Fragment key={section.area}>
                  {section.area !== group.area && (
                    <Band title={section.title} depth={1} count={section.concepts.length} />
                  )}
                  {section.concepts.map((path) => {
                    const concept = byPath.get(path)!;
                    const claims = members(path);
                    const title = concept.name || concept.title;
                    return (
                      <Row
                        key={path}
                        id={`${path}@${section.area}`}
                        node={concept.ref as ViewNodeRef}
                        view="kb.concept"
                        title={title}
                        detail={concept.headline !== title && concept.headline}
                        {...conceptCite(
                          { id: path, title, headline: concept.headline, members: claims.length },
                          { claims },
                        )}
                      >
                        {claims.length > 0 ? (
                          <Holds site={site} claims={claims} most={most} />
                        ) : null}
                        {claims.length || <span className="ak-none">None</span>}
                        {latestSource(site, claims) ? (
                          <DateValue value={latestSource(site, claims)} short />
                        ) : null}
                      </Row>
                    );
                  })}
                </Fragment>
              ))}
            </Fragment>
          ))}
        {site &&
          rows.length === 0 &&
          (byPath.size ? (
            <NoMatch what="topics" />
          ) : (
            <Empty title="No topics yet">
              Ask Rhizome chat to ingest a source. Its claims are filed under topics here, and topics
              under areas.
            </Empty>
          ))}
      </Ledger>
    </SheetPage>
  );
}
