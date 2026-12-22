// The knowledge base's topics on the Ledger, for Home and Knowledge: filed under their areas, or
// ranked by how many claims they hold under Knowledge's map, with the open topic beside them.
import { Fragment } from "react";
import type { ReactNode, Ref } from "react";
import {
  Band,
  Empty,
  Ledger,
  Row,
  sectionStatus,
  useLedgerSelection,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { step } from "./boards/model.ts";
import { conceptCite } from "./lib/cite.ts";
import type { DirectoryGroup } from "./lib/directory.ts";
import { KIND_GROUPS, cmp } from "./lib/kinds.ts";
import { byKindGroup, type OAssertion, type OConcept, type Site } from "./lib/site.ts";
import { DateValue, NoMatch } from "./parts.tsx";
import { BoardsIcon, PageAction, PageLink, TopicLeaf } from "./leaves.tsx";
import { Count, Find, Pick, Tools } from "./sheet.tsx";
import { incompleteNote, plural, useSite } from "./site/data.tsx";
import { useDirectory } from "./site/directory.ts";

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

/** The kind colours every bar and circle on these pages uses. */
export const KindKey = () =>
  KIND_GROUPS.map((g) => (
    <span key={g.id} className="ak-kinds">
      <i style={{ background: `var(--kind-${g.id})` }} aria-hidden="true" />
      {g.label}
    </span>
  ));

const none = <span className="ak-none">None</span>;
const unfiled = (g: DirectoryGroup) => g.area || "unfiled";

type Read = { site: Site | undefined; query: ReturnType<typeof useSite>["query"] };

/** `chart` draws the topics above the rows, which then follow its order and not the areas'. */
export function TopicLedger({
  read: { site, query },
  areas: directory,
  findParam = "find",
  searchRef,
  product = "",
  picks,
  links,
  answer,
  chart,
  foot,
  leaf,
}: {
  read: Read;
  areas: ReturnType<typeof useDirectory>;
  findParam?: string;
  searchRef?: Ref<HTMLInputElement>;
  product?: string;
  picks?: ReactNode;
  links?: ReactNode;
  /** The sentence above the list, while nothing narrows it. */
  answer?: ReactNode;
  chart?: (chosen: string | undefined, choose: (path: string) => void) => ReactNode;
  foot?: ReactNode;
  /** What this page adds to the open topic. */
  leaf?: (topic: OConcept) => ReactNode;
}) {
  const params = useViewParams();
  const { setViewParams } = usePageNavigation();
  const { areas, byPath, groups, shown } = directory;
  const find = typeof params[findParam] === "string" ? params[findParam] : "";
  const only = groups.find((g) => unfiled(g) === params.area);
  const listed = only ? shown.filter((g) => unfiled(g) === unfiled(only)) : shown;
  const members = (path: string) => site?.members.get(path) ?? [];
  const nameOf = (path: string) => byPath.get(path)?.name || byPath.get(path)?.title || path;

  // A topic two areas list has one row in each, so its id names the area too.
  const filed = listed.flatMap((group) =>
    group.sections.flatMap((section) =>
      section.concepts.map((path) => ({ id: `${path}@${section.area}`, path, group, section })),
    ),
  );
  const ranked = chart && [...new Map(filed.map((r) => [r.path, { ...r, id: r.path }])).values()];
  ranked?.sort(
    (a, b) =>
      members(b.path).length - members(a.path).length || cmp(nameOf(a.path), nameOf(b.path)),
  );
  const rows = ranked ?? filed;
  // `concept` names a topic in either order; a list by area also says which area's row.
  const named = params.concept;
  const selection = useLedgerSelection({
    ids: rows.map((r) => r.id),
    first: rows.find((r) => r.path === named)?.id,
    param: chart ? "concept" : "record",
  });
  const open = rows.find((r) => r.id === selection.selected);
  const most = Math.max(1, ...[...byPath.keys()].map((path) => members(path).length));
  const inAreas = groups.some((g) => g.area);
  const notes = [site, areas].flatMap((part) => (part && incompleteNote(part)) || []);

  const row = ({ id, path }: { id: string; path: string }) => {
    const concept = byPath.get(path)!;
    const claims = members(path);
    const related = site!.related.get(path)?.length;
    const title = nameOf(path);
    const latest = latestSource(site!, claims);
    return (
      <Row
        key={id}
        id={id}
        node={concept.ref as ViewNodeRef}
        view="kb.concept"
        title={title}
        detail={concept.headline !== title && concept.headline}
        {...conceptCite(
          { id: path, title, headline: concept.headline, members: claims.length },
          { claims, product },
        )}
      >
        {claims.length > 0 ? <Holds site={site!} claims={claims} most={most} /> : null}
        {related || none}
        {latest ? <DateValue value={latest} short /> : null}
        {claims.length || none}
      </Row>
    );
  };

  return (
    <Ledger
      label={chart ? "Topics by number of claims" : "Topics by area"}
      what="the topics and areas"
      status={sectionStatus(query, areas.query)}
      partial={notes.length ? notes.join(" ") : undefined}
      markWidth={0}
      selection={selection}
      columns={[
        { label: "Topic" },
        { label: "What it holds", width: "minmax(80px, 0.3fr)", narrow: "hide" },
        { label: "Related", width: "56px", align: "end", narrow: "hide" },
        { label: "Latest source", width: "92px", align: "end", narrow: "hide" },
        { label: "Claims", width: "54px", align: "end" },
      ]}
      answer={
        <>
          {!only && !find && answer}
          {site && chart?.(open?.path, (path) => selection.select(path, { push: true }))}
          <Tools>
            <Find
              ref={searchRef}
              label="Find a topic"
              placeholder={
                byPath.size ? `Find one of ${plural(byPath.size, "topic")}` : "Find a topic"
              }
              value={find}
              onChange={(value) => setViewParams({ [findParam]: value || null }, { replace: true })}
            />
            {picks}
            <Pick
              label="Area"
              clear="the area filter"
              all="All areas"
              value={only ? unfiled(only) : ""}
              shown={only?.title}
              options={
                inAreas
                  ? groups.map((g) => ({
                      value: unfiled(g),
                      label: g.title,
                      count: g.concepts.length,
                    }))
                  : []
              }
              onChange={(value) => setViewParams({ area: value })}
            />
            {find || only ? (
              <Count n={new Set(rows.map((r) => r.path)).size} one="topic" />
            ) : (
              links && <span className="ak-tools-end">{links}</span>
            )}
          </Tools>
        </>
      }
      foot={
        site &&
        site.assertions.length + site.concepts.length > 0 && (
          <>
            {/* The map says the colours under itself. */}
            {!chart && (
              <span className="ak-kinds-wide">
                <KindKey />
              </span>
            )}
            {foot && <span className="ak-foot-end">{foot}</span>}
          </>
        )
      }
      leaf={
        open &&
        site && (
          <TopicLeaf
            key={open.path}
            topic={site.byPath.get(open.path) as OConcept}
            site={site}
            product={product}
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
          >
            {leaf?.(site.byPath.get(open.path) as OConcept)}
          </TopicLeaf>
        )
      }
    >
      {site &&
        (ranked
          ? ranked.map(row)
          : listed.map((group) => (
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
                    {section.concepts.map((path) => row({ id: `${path}@${section.area}`, path }))}
                  </Fragment>
                ))}
              </Fragment>
            )))}
      {site &&
        rows.length === 0 &&
        (byPath.size ? (
          <NoMatch what="topics" />
        ) : product ? (
          <Empty title="No topic has a claim for this product">
            The claims themselves are in the list of all claims.
          </Empty>
        ) : (
          <Empty title="No topics yet">
            Ask Rhizome chat to ingest a source. Its claims are filed under topics here, and topics
            under areas.
          </Empty>
        ))}
    </Ledger>
  );
}
