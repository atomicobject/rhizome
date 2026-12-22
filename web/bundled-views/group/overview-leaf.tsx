// What the Overview's leaf says about the open row (SPEC-0117 US2–US4, US6): a
// type, a type outside the group, a folder of notes without a type, a type
// written inside other notes, or a type with no notes yet. A type's own facts
// come from the counts the page already holds, plus one read of its
// documentation, its guide, and its newest notes.
import {
  Ask,
  Leaf,
  LeafAction,
  LeafItem,
  MoreToggle,
  NodeLink,
  NoteLink,
  RelativeTime,
  Section,
  StatusMark,
  openCollection,
  openIssues,
  openSearch,
  openView,
  sectionStatus,
  useGraphQL,
  useTypeDocs,
  type LeafProps,
} from "@rhizome/kit";
import { ArrowUpRight, Folder, Search, Waypoints } from "lucide-react";
import { useMemo, useState, type ReactNode } from "react";

import { boundary } from "./activity.ts";
import { UNTYPED, type LinkPair, type TypeSummary } from "./aggregate.ts";
import { isJsonObject, isString, parseNotes, type JsonObject } from "./api.ts";
import { lower, plural } from "./briefing-parts.tsx";
import { useGroupModel, type GroupRead } from "./load.ts";
import {
  lifecycleSegments,
  linkedNotes,
  missingFields,
  type FolderLine,
  type NamedCount,
} from "./members.ts";
import { fieldLabel, fileTitle, firstSentence } from "./model.ts";
import { Bars, TypeDot, type Bar, fmt } from "./overview-parts.tsx";
import {
  relationUse,
  typeLinks,
  type OutsideType,
  type ScopeModel,
  type TypeNode,
} from "./scope.ts";

/** Types a leaf lists before "Show N more". */
const LINK_ROWS = 6;

const NEWEST = 5;

/** What every leaf reads: the scope, the links, and how to name and open a type. */
export type LeafContext = {
  model: ScopeModel;
  pairs: readonly LinkPair[];
  summaries: ReadonlyMap<string, TypeSummary>;
  /** The map or the Matrix, above the record. */
  cover: ReactNode;
  labelOf: (type: string) => string;
  /** Opens a type's own row, or its list when this page has no row for it. */
  onType: (type: string) => void;
};

const openList = (type: string) => (
  <LeafAction icon={<ArrowUpRight />} shortcut="Enter" onClick={() => openCollection(type)}>
    Open the list
  </LeafAction>
);

/** "Type in Knowledge", with the colour the type has everywhere. */
function Kind({ type, children }: { type: string; children: ReactNode }) {
  return (
    <>
      <TypeDot type={type} />
      {children}
    </>
  );
}

/** Links by the type at the other end, each opening that type. */
function LinkBars({
  links,
  context,
}: {
  links: readonly { type: string; links: number; title?: string }[];
  context: LeafContext;
}) {
  const [open, setOpen] = useState(false);

  const bars = links.map((entry): Bar => ({
    key: entry.type,
    mark: <TypeDot type={entry.type} />,
    label: context.labelOf(entry.type),
    count: entry.links,
    title: entry.title,
    onOpen: () => context.onType(entry.type),
  }));

  return (
    <>
      <Bars bars={open ? bars : bars.slice(0, LINK_ROWS)} />
      {bars.length > LINK_ROWS && (
        <MoreToggle hidden={bars.length - LINK_ROWS} open={open} onToggle={() => setOpen(!open)} />
      )}
    </>
  );
}

/** A type's links by the type at the other end, and those among its own notes. */
function Links({ type, context }: { type: string; context: LeafContext }) {
  const { own, others } = useMemo(() => typeLinks(type, context.pairs), [type, context.pairs]);
  const total = others.reduce((sum, link) => sum + link.links, 0);

  const links = others.map((link) => ({
    ...link,
    title: [
      ...link.fields.map((field) => `${fieldLabel(field.field)} ${fmt(field.count)}`),
      ...(link.plainLinks > 0 ? [`In the text ${fmt(link.plainLinks)}`] : []),
    ].join(", "),
  }));

  if (total + own === 0) return null;

  return (
    <Section title="Links" count={total > 0 ? fmt(total) : undefined}>
      {total > 0 && <LinkBars links={links} context={context} />}
      {own > 0 && (
        <p className="ov-note">
          {fmt(own)} {total > 0 ? "more " : ""}
          {plural(own, "link", "links")} among themselves
        </p>
      )}
    </Section>
  );
}

const GUIDE_AND_NEWEST = (type: string, guide: boolean) =>
  `query OverviewType${guide ? "($guide: String)" : ""} {
  newest: ${type.charAt(0).toLowerCase()}${type.slice(1)}(first: ${NEWEST}, sort: [{ field: "updatedAt", direction: desc }]) {
    ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }
    path title updatedAt
  }${guide ? "\n  guide: note(path: $guide) { path title }" : ""}
}`;

/** A type's documentation, and one read for its guide's title and its newest notes. */
function useTypeDetail(type: string) {
  const names = useMemo(() => [type], [type]);
  const docs = useTypeDocs(names);
  const doc = docs.docs[type];
  const guide = doc?.companionDocs?.[0]?.path ?? null;
  const ready = doc !== undefined || docs.error !== null;

  const query = useGraphQL<JsonObject>(
    GUIDE_AND_NEWEST(type, guide !== null),
    guide === null ? undefined : { guide },
    { enabled: ready, partial: true },
  );

  const note = query.data?.guide;

  return {
    doc,
    docError: docs.error,
    guide:
      guide === null
        ? null
        : {
            path: guide,
            title: isJsonObject(note) && isString(note.title) ? note.title : fileTitle(guide),
          },
    newest: useMemo(() => parseNotes(query.data?.newest), [query.data]),
    status: ready ? sectionStatus(query) : ({ status: "loading" } as const),
  };
}

function Newest({ detail }: { detail: ReturnType<typeof useTypeDetail> }) {
  return (
    <Section title="Newest changes" status={detail.status} what="the newest notes">
      <ul>
        {detail.newest.map((note) => (
          <LeafItem
            key={note.key}
            note={note.updatedAt !== null && <RelativeTime value={note.updatedAt} />}
          >
            <NodeLink node={note.ref}>{note.title}</NodeLink>
          </LeafItem>
        ))}
      </ul>
    </Section>
  );
}

function place({ model }: LeafContext, type: string) {
  const group = model.scope.kind === "group" ? model.scope.group : model.groupOf.get(type);

  return group === undefined ? "Type" : `Type in ${group}`;
}

/** The interfaces that gather a type with others, each opening its own list. */
function Families({ context, type }: { context: LeafContext; type: string }) {
  const families = context.model.families.get(type) ?? [];

  return families.map((family, index) => (
    <span key={family.name}>
      {index > 0 && ", "}
      <button type="button" className="gv-link" onClick={() => openCollection(family.name)}>
        {family.label}
      </button>
    </span>
  ));
}

export function TypeLeaf({ node, context }: { node: TypeNode; context: LeafContext }) {
  const { model, pairs, summaries, cover } = context;
  const detail = useTypeDetail(node.id);
  const { doc, guide } = detail;
  const group = model.scope.kind === "group" ? model.scope.group : null;
  const stats = node.stats;

  const values =
    doc?.fields.find((entry) => entry.name === stats?.lifecycle?.field)?.enum?.values ?? [];

  const stages = stats ? lifecycleSegments(stats, values) : [];

  const relations = useMemo(
    () => (doc ? relationUse(doc, pairs, summaries) : []),
    [doc, pairs, summaries],
  );

  const used = relations.filter((relation) => relation.count > 0);
  const unused = relations.filter((relation) => relation.count === 0);
  const linked = stats ? linkedNotes(stats, summaries) : 0;
  const missing = stats ? missingFields(stats) : [];
  const one = lower(node.one);
  const many = lower(node.label);

  const facts: LeafProps["facts"] = [
    {
      label: "Problems",
      value: node.issueCount > 0 && (
        <button
          type="button"
          className="ov-problems"
          onClick={() => openIssues({ kind: "type", key: node.id })}
        >
          {fmt(node.issueCount)} {plural(node.issueCount, "problem", "problems")}
        </button>
      ),
    },
    {
      label: "Status",
      value: stages.length > 0 && (
        <span className="ov-stages">
          {stages.map((stage) => (
            <span key={stage.name}>
              <StatusMark
                value={stage.name}
                values={values}
                label={
                  values.find((value) => value.name === stage.name)?.label ?? fieldLabel(stage.name)
                }
              />
              <span>{fmt(stage.count)}</span>
            </span>
          ))}
        </span>
      ),
    },
    {
      label: "Linked",
      value:
        node.count > 1 &&
        (linked === node.count
          ? "Every one links with another type"
          : linked === 0
            ? "None links with another type"
            : `${fmt(linked)} of ${fmt(node.count)} link with another type`),
    },
    {
      label: "Relations",
      value: relations.length > 0 && (
        <>
          {used
            .map((relation) => `${fieldLabel(relation.field)} ${fmt(relation.count)}`)
            .join(", ")}
          {unused.length > 0 && (
            <span className="ov-quiet">
              {used.length > 0 && ". "}
              Not used yet: {unused.map((relation) => lower(fieldLabel(relation.field))).join(", ")}
            </span>
          )}
        </>
      ),
    },
    {
      label: "Left empty",
      value:
        missing.length > 0 &&
        missing
          .map((field) => `${field.label} on ${fmt(field.empty)} of ${fmt(node.count)}`)
          .join(", "),
    },
    {
      label: "Listed in",
      value: (model.families.get(node.id)?.length ?? 0) > 0 && (
        <Families context={context} type={node.id} />
      ),
    },
    { label: "Guide", value: guide && <NoteLink path={guide.path}>{guide.title}</NoteLink> },
  ];

  const traceable =
    group !== null &&
    pairs.some(
      (pair) =>
        pair.relationLinks > 0 &&
        pair.a !== pair.b &&
        (pair.a === node.id || pair.b === node.id) &&
        model.types.has(pair.a) &&
        model.types.has(pair.b),
    );

  return (
    <Leaf
      cover={cover}
      kind={<Kind type={node.id}>{place(context, node.id)}</Kind>}
      aside={
        node.lastChanged !== null && (
          <>
            Changed <RelativeTime value={node.lastChanged} />
          </>
        )
      }
      title={
        node.count === 0 ? `No ${many} yet` : `${fmt(node.count)} ${node.count === 1 ? one : many}`
      }
      sentence
      lead={
        node.description && <span title={node.description}>{firstSentence(node.description)}</span>
      }
      partial={detail.docError && "The type's fields and guide could not be read."}
      facts={facts}
      actions={
        <>
          {openList(node.id)}
          {traceable && (
            <LeafAction
              icon={<Waypoints />}
              shortcut="T"
              onClick={() => openView("group.trace", { kind: "group", group })}
            >
              Trace
            </LeafAction>
          )}
          <Ask
            text={
              node.count === 0
                ? `Help me write the first ${one} (type ${node.id}). Say what belongs in it.`
                : `Look at the ${fmt(node.count)} ${many} (type ${node.id}). Say what is moving, what has stopped, and what needs a look.`
            }
          />
        </>
      }
    >
      <Links type={node.id} context={context} />
      {node.count > 0 && <Newest detail={detail} />}
    </Leaf>
  );
}

/**
 * The neighbors of each member's newest notes, at most 200 notes per member
 * however many it has, plus their typed links and the guide to leave out.
 */
const OUTSIDE_READ: GroupRead = { scalars: false, perMember: 20, neighborCap: 10 };

const OUTSIDE_ROWS = 8;

function OutsideNotes({ type, group }: { type: string; group: string }) {
  const state = useGroupModel({ views: false, read: OUTSIDE_READ });
  const [open, setOpen] = useState(false);
  const model = state.status === "ready" ? state.model : null;

  const found = useMemo(() => {
    if (!model) return null;
    const outside = boundary(model);

    return {
      notes: outside.notes.filter((note) => (note.type ?? UNTYPED) === type),
      partial: outside.incomplete || model.truncated,
    };
  }, [model, type]);

  const status =
    state.status === "error"
      ? ({ status: "error", error: state.error, retry: state.retry } as const)
      : ({ status: found ? "ready" : "loading" } as const);

  const notes = found?.notes ?? [];

  return (
    <Section
      title="Linked most"
      info={`From the newest notes of each type in ${group}.`}
      status={status}
      what="the linked notes"
      empty={found && notes.length === 0 && "None of them link with this group's newest notes."}
    >
      <ul>
        {(open ? notes : notes.slice(0, OUTSIDE_ROWS)).map((note) => (
          <LeafItem
            key={note.key}
            note={`${note.touches.length} ${plural(note.touches.length, "note", "notes")}`}
          >
            <NoteLink path={note.path}>{note.title}</NoteLink>
          </LeafItem>
        ))}
      </ul>
      {notes.length > OUTSIDE_ROWS && (
        <MoreToggle
          hidden={notes.length - OUTSIDE_ROWS}
          open={open}
          onToggle={() => setOpen(!open)}
        />
      )}
      {found?.partial && (
        <p className="ov-note">
          More may link here than are listed.{" "}
          <button
            type="button"
            className="rz-text-button"
            onClick={() => openSearch({ folder: "" })}
          >
            Search all notes
          </button>
        </p>
      )}
    </Section>
  );
}

/** A type outside the group whose notes link with the group's. */
export function OutsideLeaf({ outside, context }: { outside: OutsideType; context: LeafContext }) {
  const group = context.model.scope.kind === "group" ? context.model.scope.group : "";
  const label = lower(context.labelOf(outside.type));
  const what = outside.type === UNTYPED ? "notes that have no type" : label;

  return (
    <Leaf
      cover={context.cover}
      kind={<Kind type={outside.type}>Outside {group}</Kind>}
      title={`${fmt(outside.links)} ${plural(outside.links, "link", "links")} with ${what}`}
      sentence
      actions={
        <>
          {openList(outside.type)}
          <Ask
            text={`How do the ${what} connect with the notes in ${group}? Name the ones that matter most.`}
          />
        </>
      }
    >
      {outside.byMember.length > 1 && (
        <Section title={`By type in ${group}`}>
          <LinkBars links={outside.byMember} context={context} />
        </Section>
      )}
      <OutsideNotes type={outside.type} group={group} />
    </Leaf>
  );
}

const named = (counts: readonly NamedCount[], context: LeafContext) =>
  counts.map(({ type, count }) => `${context.labelOf(type)} ${fmt(count)}`).join(", ");

/** A top-level folder, by the notes in it that have no type. */
export function FolderLeaf({ line, context }: { line: FolderLine; context: LeafContext }) {
  const name = line.folder || "the top folder";
  // Notes at the vault root sit in no folder; "/" names the root.
  const folder = line.folder || "/";
  const typed = line.total - line.untyped;
  const links = line.linksTo.map(({ type, count }) => ({ type, links: count }));

  return (
    <Leaf
      cover={context.cover}
      kind={
        <>
          <Folder size={15} aria-hidden="true" /> Folder
        </>
      }
      title={`${fmt(line.untyped)} ${plural(line.untyped, "note", "notes")} in ${name} ${plural(line.untyped, "has", "have")} no type`}
      sentence
      lead={
        typed > 0
          ? `${fmt(typed)} more ${plural(typed, "has", "have")} one.`
          : "No note here has a type."
      }
      facts={[{ label: "Types here", value: named(line.typed, context) }]}
      actions={
        <>
          <LeafAction icon={<Search />} shortcut="Enter" onClick={() => openSearch({ folder })}>
            Search this folder
          </LeafAction>
          <Ask
            text={`Look at the notes in ${name} that have no type. Which existing types fit them, and which are fine without one?`}
          />
        </>
      }
    >
      {links.length > 0 && (
        <Section title="They link with">
          <LinkBars links={links} context={context} />
        </Section>
      )}
    </Leaf>
  );
}

/** A type whose records are items inside other notes, so the map does not draw it. */
export function EmbeddedLeaf({ type, context }: { type: TypeSummary; context: LeafContext }) {
  const label = lower(context.labelOf(type.name));

  return (
    <Leaf
      cover={context.cover}
      kind={<Kind type={type.name}>Written inside other notes</Kind>}
      title={`${fmt(type.count)} ${label}`}
      sentence
      lead={
        type.description && <span title={type.description}>{firstSentence(type.description)}</span>
      }
      actions={
        <>
          {openList(type.name)}
          <Ask
            text={`Look at the ${fmt(type.count)} ${label} (type ${type.name}). Say what is moving, what has stopped, and what needs a look.`}
          />
        </>
      }
    />
  );
}
