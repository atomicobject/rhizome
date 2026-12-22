// Home: where the project stands and what to do about it, in priority order. The next moves lead,
// then the open tensions, the products side by side, a line per page, and what the last runs
// recorded. Every number opens the page that holds it and counts the records that page counts:
// tensions, questions and the log come from Decisions' read, deliverables from Definition &
// delivery's.
import { Fragment, useEffect, useMemo } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Answer,
  Band,
  Flag,
  LeafItem,
  Ledger,
  Mark,
  NodeLink,
  Row,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Inbox } from "lucide-react";
import { useDecisions } from "./decisions.tsx";
import type { Data } from "./decisions.tsx";
import { TensionLeaf } from "./decisions-brief.tsx";
import { conflictState, uniq, useNames } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { tensionItems } from "./decisions-tensions.tsx";
import type { Item } from "./decisions-tensions.tsx";
import { readDeliverableInputs } from "./delivery-parts.tsx";
import {
  AreaLeaf,
  AreaMark,
  MoveLeaf,
  ProductLeaf,
  ProductMark,
  RunLeaf,
  RunMark,
  dateOf,
  detailOf,
  inSystem,
  isFollowUp,
  isScope,
  productRows,
  sureness,
  unloggedOf,
} from "./home-parts.tsx";
import type { Area, Move, Run } from "./home-parts.tsx";
import { PageLink, SourceLeaf, TypeMark } from "./leaves.tsx";
import { inboxNotice, readInbox } from "./lib/inbox.ts";
import { deliverables, phaseLabel } from "./lib/delivery.ts";
import { plain, productLabel } from "./lib/decisions.ts";
import { capital, listed, plural } from "./lib/labels.ts";
import { unsupported, useModel } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { readVaultText } from "./lib/passage.ts";
import { shortDate } from "./lib/replacements.ts";
import { GAPS, gap, kbTitle } from "./lib/site.ts";
import type { Site } from "./lib/site.ts";
import { isOpen, isOverdue, rowTitle } from "./model-rows.tsx";
import { ClaimName } from "./names.tsx";
import { DateValue, FileLink, useFreshnessNote } from "./parts.tsx";
import { useProductLabels } from "./products.tsx";
import { PageHead } from "./sheet.tsx";
import { incompleteNote, useKbFacts, useSite } from "./site/data.tsx";

const ABOUT = "Where the project stands, and what to do about it next.";
const PHASE_STATE = ".kb/config/phase-state.md";
/** How many of its records a next move names. */
const NAMED = 8;
/** How many of the newest sources Home lists. */
const RECENT = 6;

/** The `**field**: value` lines the process and curate skills keep in phase-state.md. */
function parseFields(text: string): Record<string, string> {
  const fields: Record<string, string> = {};
  for (const [, key, value] of text.matchAll(/^\*\*([a-z_]+)\*\*:\s*(.*)$/gm))
    fields[key] ??= value.trim();
  return fields;
}

// shortcut: phase-state.md and the inbox are read as files until AO KB gives them ontology types.
function useHomeFiles() {
  return useQuery({
    queryKey: ["ao-kb", "home-phase-fields-and-inbox"],
    queryFn: async () => {
      const [state, inbox] = await Promise.all([readVaultText(PHASE_STATE), readInbox()]);
      return { fields: state ? parseFields(state) : {}, inbox };
    },
  });
}
type Files = NonNullable<ReturnType<typeof useHomeFiles>["data"]>;
type Made = Awaited<ReturnType<typeof readDeliverableInputs>>;

const dueOf = (r: ModelRow) => r.facts.find((f) => f.label === "due")?.value;

/** The knowledge base's own signals as next moves, most pressing first. */
function movesOf(k: Shared, model: ModelRow[], { inbox }: Files, open: Item[]): Move[] {
  const { d } = k;
  const blocking = d.conflicts.filter((c) => c.open && c.blocking);
  const overdue = model
    .filter((r) => isFollowUp(r) && isOpen(r) && isOverdue(r))
    .sort((a, b) => (dueOf(a) ?? "").localeCompare(dueOf(b) ?? ""));
  const unlogged = unloggedOf(d).sort((a, b) => (b.date ?? "").localeCompare(a.date ?? ""));
  const files = inbox.files;
  const moves: (Move | false)[] = [
    blocking.length > 0 && {
      id: "move:conflicts",
      title: `Settle ${plural(blocking.length, "blocking conflict")}`,
      said: plural(blocking.length, "blocking conflict"),
      why: `${blocking.length === 1 ? "It is" : "They are"} held open until someone with authority decides.${
        blocking.some((c) => c.dependents.length) ? " Work already rests on both sides." : ""
      }`,
      place: { view: "ao-kb.decisions", name: "Decisions" },
      request: `/ao-kb:curate Prepare a decision brief for ${blocking.map((c) => c.id).join(", ")}: both sides with who said each and when, what rests on each, and who can decide.`,
      mark: <Mark kind="decision" fill="ring" label="Conflict" />,
      count: blocking.length,
      items: blocking.slice(0, NAMED).map((c) => {
        const item = open.find((i) => i.conflicts.includes(c));
        return (
          <LeafItem
            key={c.id}
            note={<code className="ak-key">{c.id}</code>}
            detail={c.pair.map((slug, i) => (
              <Fragment key={slug}>
                {i > 0 && " against "}
                <ClaimName k={k} slug={slug} />
              </Fragment>
            ))}
          >
            <PageLink view="ao-kb.decisions" params={{ item: item?.key ?? c.id }}>
              {item?.tension ? item.title : "Open the conflict"}
            </PageLink>
          </LeafItem>
        );
      }),
    },
    overdue.length > 0 && {
      id: "move:follow-ups",
      title: `Chase ${plural(overdue.length, "overdue follow-up")}`,
      said: plural(overdue.length, "overdue follow-up"),
      why: `The oldest was due ${shortDate(dueOf(overdue[0])) ?? "before today"}.`,
      place: {
        view: "ao-kb.delivery",
        name: "Follow-ups",
        params: { tab: "followups" },
      },
      mark: <Mark kind="commitment" fill="ring" label="Follow-up" />,
      count: overdue.length,
      items: overdue.slice(0, NAMED).map((r) => (
        <LeafItem
          key={r.title}
          note={
            <Flag tone="risk" label="Past its date">
              {shortDate(dueOf(r))}
            </Flag>
          }
        >
          <NodeLink node={r.ref as ViewNodeRef}>{rowTitle(r)}</NodeLink>
        </LeafItem>
      )),
    },
    unlogged.length > 0 && {
      id: "move:log",
      title: `Log ${plural(unlogged.length, "decision")}`,
      said: `${plural(unlogged.length, "decision")} not in the log`,
      why: `The log has ${plural(d.log?.length ?? 0, "entry", "entries")}. An entry needs the person who decided to confirm it.`,
      place: { view: "ao-kb.decisions", name: "Decision log", params: { tab: "log" } },
      request:
        "/ao-kb:process Draft decision-log entries for the decision claims not yet in decisions.md, newest first, each with why, rejected options, revisit-if and who must confirm. Append nothing until I confirm.",
      mark: <Mark kind="decision" fill="done" label="Decision" />,
      count: unlogged.length,
      items: unlogged.slice(0, NAMED).map((c) => (
        <LeafItem key={c.path} note={c.date && <DateValue value={c.date} short />}>
          <ClaimName k={k} slug={c.path} />
        </LeafItem>
      )),
    },
    (files.length > 0 || inbox.truncated) && {
      id: "move:inbox",
      title: inbox.truncated
        ? "Process the inbox"
        : `Process ${plural(files.length, "inbox file")}`,
      said: inbox.truncated
        ? "an inbox this page read only part of"
        : `${plural(files.length, "file")} in the inbox`,
      why: inbox.truncated
        ? "This page read only part of the inbox."
        : "Nothing in them counts until they are processed.",
      place: { view: "ao-kb.review", name: "Inbox", params: { tab: "inbox" } },
      request: inbox.truncated
        ? "/ao-kb:process process inbox. List the full inbox on disk first. The view only read part of it."
        : "/ao-kb:process process inbox",
      mark: <Inbox size={15} aria-label="Inbox" />,
      count: files.length,
      items: files
        .slice(0, NAMED)
        .map(({ path, note }) => (
          <LeafItem key={path}>
            {note ? (
              <FileLink path={path}>{path.replace(/^_inbox\//, "")}</FileLink>
            ) : (
              path.replace(/^_inbox\//, "")
            )}
          </LeafItem>
        )),
    },
  ];
  return moves.filter((m) => m !== false);
}

/** A line per page of the knowledge base, with the counts that page shows. */
function areasOf(
  site: Site,
  d: Data,
  model: ModelRow[],
  kinds: Set<string> | undefined,
  made: Made | undefined,
  inbox: Files["inbox"],
): Area[] {
  const unlinked = site.assertions.filter((a) => !site.conceptsOf.get(a.path)?.length).length;
  const conflicts = d.conflicts.filter((c) => c.open).length;
  const unlogged = unloggedOf(d).length;
  const system = model.filter(inSystem),
    scope = model.filter(isScope).length,
    bare = system.filter(unsupported).length;
  const owed = model.filter((r) => isFollowUp(r) && isOpen(r)),
    late = owed.filter(isOverdue).length;
  const written = made?.artifactsComplete
    ? deliverables(made.expected ?? [], made.arts).flatMap((g) => g.rows)
    : undefined;
  const done = written?.filter((r) => r.state === "present").length;
  const gaps = GAPS.filter((g) => !g.sub)
    .map((g) => gap(site, g.id)!.count)
    .filter(Boolean);
  const inboxLine = inbox.truncated
    ? "the inbox was read only in part"
    : inbox.files.length
      ? `${plural(inbox.files.length, "file")} in the inbox`
      : "the inbox is empty";
  const delivery = "ao-kb.delivery",
    decisions = "ao-kb.decisions";
  const lines = (...all: (Area["lines"][number] | false)[]) => all.filter((l) => l !== false);
  return [
    {
      view: "ao-kb.overview",
      name: "Knowledge",
      about:
        "The topics this knowledge base holds, how they connect, and the evidence behind them.",
      holds: plural(site.assertions.length, "claim"),
      lines: lines(
        {
          text: plural(site.assertions.length, "claim"),
          held: true,
          place: { view: "ao-kb.assertions", name: "Claims" },
        },
        {
          text: plural(site.concepts.length, "topic"),
          place: { view: "ao-kb.concepts", name: "Topics" },
        },
        {
          text: plural(site.sources.length, "source"),
          place: { view: "ao-kb.sources", name: "Sources" },
        },
        unlinked > 0 && {
          text: `${plural(unlinked, "claim")} in no topic`,
          place: {
            view: "ao-kb.assertions",
            name: "Claims",
            params: { gap: "assertion-no-concept" },
          },
        },
      ),
    },
    {
      view: decisions,
      name: "Decisions",
      about: "What is waiting on a call, on whom, and what it holds up.",
      holds: plural(conflicts, "open conflict"),
      lines: lines(
        {
          text: plural(conflicts, "open conflict"),
          held: true,
          place: { view: decisions, name: "Decisions" },
        },
        {
          text: `${plural(unlogged, "decision")} not in the log`,
          place: { view: decisions, name: "Decision log", params: { tab: "log" } },
        },
      ),
    },
    {
      view: "ao-kb.system",
      name: "System",
      about: "What the project is building: its parts, screens, data and the people who use them.",
      holds: plural(system.length, "record"),
      lines: lines(
        {
          text: plural(system.length, "record"),
          held: true,
          place: { view: "ao-kb.system", name: "System" },
        },
        bare > 0 && {
          text: `${plural(bare, "record")} ${bare === 1 ? "cites" : "cite"} no claim`,
          place: { view: "ao-kb.system", name: "System", params: { tab: "overview" } },
        },
      ),
    },
    {
      view: delivery,
      name: "Definition & delivery",
      about: "What is in scope and when, whether the project can move on, and what is owed.",
      holds: !written
        ? made
          ? "Read in part"
          : "Not read"
        : written.length
          ? `${done} of ${written.length} written`
          : "",
      lines: lines(
        scope > 0 && { text: plural(scope, "scope record"), place: { view: delivery, name: "" } },
        written?.length !== 0 && {
          text: written
            ? `${done} of ${plural(written.length, "deliverable")} written`
            : "deliverables could not all be read",
          held: !!written,
          place: { view: delivery, name: "", params: { tab: "deliverables" } },
        },
        // A KB with no follow-up kind owes none, so the line leaves them out.
        (!kinds || kinds.has("follow-up")) && {
          text: `${plural(owed.length, "open follow-up")}${late ? `, ${late} overdue` : ""}`,
          place: { view: delivery, name: "", params: { tab: "followups" } },
        },
      ),
    },
    {
      view: "ao-kb.review",
      name: "Curation",
      about: "What to fix in the knowledge base itself, and what waits to go into it.",
      holds: gaps.length ? plural(gaps.length, "gap") : "No gaps",
      lines: lines(
        { text: inboxLine, place: { view: "ao-kb.review", name: "", params: { tab: "inbox" } } },
        {
          text: gaps.length
            ? `${plural(gaps.length, "gap")} holding ${plural(
                gaps.reduce((a, b) => a + b, 0),
                "record",
              )}`
            : "no gaps",
          held: true,
          place: { view: "ao-kb.review", name: "", params: { tab: "gaps" } },
        },
      ),
    },
  ];
}

/** The phase the project is in and when each run last happened, for the list's foot. */
function standing(f: Record<string, string>) {
  const runs = [
    { what: "sources added", on: f.last_ingestion },
    { what: "curated", on: f.last_curation },
    { what: "briefed", on: f.last_briefing === "none" ? undefined : f.last_briefing },
  ].filter((r) => r.on);
  if (!f.phase && !runs.length) return null;
  return (
    <span>
      {f.phase && (
        <>
          In {phaseLabel(f.phase)}
          {f.entered && (
            <>
              {" "}
              since <DateValue value={f.entered} short />
            </>
          )}
          {f.iterations_completed &&
            `, ${plural(Number(f.iterations_completed) || 0, "iteration")} completed`}
          .{" "}
        </>
      )}
      {runs.map(({ what, on }, i) => (
        <Fragment key={what}>
          {i > 0 && ", "}
          {i ? what : capital(what)} <DateValue value={dateOf(on)} short />
        </Fragment>
      ))}
      {runs.length > 0 && "."}
    </span>
  );
}

const COLUMNS = [{ label: "" }, { label: "", width: "148px", align: "end" as const }];

function Body({
  site,
  d,
  model,
  kinds,
  made,
  files,
  partial,
}: {
  site: Site;
  d: Data;
  model: ModelRow[];
  kinds?: Set<string>;
  made?: Made;
  files: Files;
  partial?: string;
}) {
  const labels = useProductLabels();
  const k: Shared = { ...useNames(site, d, model), product: "" };
  const open = useMemo(() => tensionItems(d).open, [d]);
  const moves = movesOf(k, model, files, open);
  const tensions = open.filter((i) => i.tension);
  const products = productRows(d, model, (slug) => productLabel(labels, slug));
  // A knowledge base that holds nothing yet says what each page is for, not a row of noughts.
  const bare = !site.assertions.length && !site.sources.length && !model.length;
  const areas = areasOf(site, d, model, kinds, made, files.inbox).map((a) =>
    bare ? { ...a, holds: "", lines: [] } : a,
  );
  const { fields } = files;
  const runs: Run[] = (
    [
      ["Ingestion", fields.last_ingestion],
      ["Curation", fields.last_curation],
    ] as const
  ).flatMap(([title, value]) =>
    value
      ? [{ id: `run:${title}`, title, date: dateOf(value), text: capital(detailOf(value) ?? "") }]
      : [],
  );
  const recent = [...site.dated].slice(-RECENT).reverse();
  const selection = useLedgerSelection({
    ids: [
      ...moves.map((m) => m.id),
      ...tensions.map((i) => `tension:${i.key}`),
      ...products.map((p) => `product:${p.slug}`),
      ...areas.map((a) => `page:${a.view}`),
      ...runs.map((r) => r.id),
      ...recent,
    ],
    param: "item",
  });
  const id = selection.selected ?? "";
  const move = moves.find((m) => m.id === id),
    tension = tensions.find((i) => `tension:${i.key}` === id),
    product = products.find((p) => `product:${p.slug}` === id),
    area = areas.find((a) => `page:${a.view}` === id),
    run = runs.find((r) => r.id === id),
    source = recent.includes(id) ? site.byPath.get(id) : undefined;
  const [first, ...later] = moves;
  const holds = `${plural(site.assertions.length, "claim")}, ${plural(site.concepts.length, "topic")}, ${plural(site.sources.length, "source")}`;
  const leaf: ReactNode = move ? (
    <MoveLeaf key={id} move={move} />
  ) : tension ? (
    <TensionLeaf key={id} k={k} item={tension} />
  ) : product ? (
    <ProductLeaf key={id} product={product} />
  ) : area ? (
    <AreaLeaf key={id} area={area} />
  ) : run ? (
    <RunLeaf key={id} run={run} facts={[{ label: "It now holds", value: holds }]} />
  ) : source ? (
    <SourceLeaf key={id} source={source} site={site} />
  ) : undefined;
  return (
    <Ledger
      label="Where the project stands"
      what="the knowledge base"
      partial={partial}
      selection={selection}
      columns={COLUMNS}
      answer={
        <Answer
          mark={
            <Mark
              kind="commitment"
              fill={first ? "ring" : "done"}
              label="Where the project stands"
            />
          }
          verdict={
            first
              ? `${capital(first.said)} ${first.count === 1 ? "comes" : "come"} first.`
              : bare
                ? "Nothing is in this knowledge base yet."
                : "Nothing is pressing."
          }
          after={
            first
              ? later.length > 0 && `Then ${listed(later.map((m) => m.said))}.`
              : bare
                ? "Put a transcript or a document in _inbox and ask an agent to process it."
                : "No blocking conflicts, overdue follow-ups, unlogged decisions or inbox files."
          }
        />
      }
      foot={standing(fields)}
      leaf={leaf}
    >
      {moves.length > 0 && <Band title="Next up" count={moves.length} />}
      {moves.map((m) => (
        <Row key={m.id} id={m.id} mark={m.mark} title={m.title} detail={m.why} wrap>
          {m.place.name}
        </Row>
      ))}
      {tensions.length > 0 && <Band title="Open tensions" count={tensions.length} />}
      {tensions.map((i) => {
        const state = uniq(i.conflicts.map(conflictState));
        return (
          <Row
            key={i.key}
            id={`tension:${i.key}`}
            mark={<Mark kind="decision" fill="ring" label="Open" />}
            title={i.title}
            detail={plain(i.sub)}
            wrap
          >
            {state.includes("Blocking") ? (
              <Flag tone="risk" label="Other records wait on it">
                Blocking
              </Flag>
            ) : (
              listed(state) || null
            )}
          </Row>
        );
      })}
      {products.length > 0 && <Band title="Products" count={products.length} />}
      {products.map((p) => (
        <Row
          key={p.slug}
          id={`product:${p.slug}`}
          mark={<ProductMark />}
          title={p.label}
          detail={sureness(p)}
        >
          {plural(p.claims, "claim")}
        </Row>
      ))}
      <Band title="Pages" count={areas.length} />
      {areas.map((a) => (
        <Row
          key={a.view}
          id={`page:${a.view}`}
          mark={<AreaMark />}
          title={a.name}
          detail={
            bare
              ? a.about
              : capital(
                  a.lines
                    .filter((l) => !l.held)
                    .map((l) => l.text)
                    .join(", "),
                )
          }
        >
          {a.holds}
        </Row>
      ))}
      {runs.length + recent.length > 0 && <Band title="Since the last ingestion" />}
      {runs.map((r) => (
        <Row key={r.id} id={r.id} mark={<RunMark />} title={r.title} detail={r.text || undefined}>
          <DateValue value={r.date} short />
        </Row>
      ))}
      {recent.map((path) => {
        const s = site.byPath.get(path)!;
        return (
          <Row
            key={path}
            id={path}
            node={s.ref as ViewNodeRef}
            view="ao-kb.source"
            mark={<TypeMark type="Source" />}
            title={s.title}
          >
            <DateValue value={site.dates.get(path)?.date} short />
          </Row>
        );
      })}
    </Ledger>
  );
}

export default function Home() {
  const { query, site } = useSite(),
    facts = useKbFacts(),
    files = useHomeFiles(),
    decisions = useDecisions(),
    made = useQuery({
      queryKey: ["ao-kb", "deliverable-inputs"],
      queryFn: () => readDeliverableInputs(),
    }),
    model = useModel(),
    freshness = useFreshnessNote(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && facts.data) markReady();
  }, [site, facts.data, markReady]);
  const inbox = files.data?.inbox;
  const partial = [
    ...[site, model.data, decisions.data, made.data].map((read) => read && incompleteNote(read)),
    inbox?.truncated && inboxNotice(inbox.omitted),
    freshness,
  ]
    .filter(Boolean)
    .join(" ");
  const title = site ? kbTitle(site.mocs, facts.data?.vault ?? "").title : "Knowledge Base";
  return (
    <main className="ak-sheet">
      <PageHead title={title} about={ABOUT} />
      {site && files.data && decisions.data && model.data ? (
        <Body
          site={site}
          d={decisions.data}
          model={model.data.rows}
          kinds={model.data.kinds}
          made={made.data}
          files={files.data}
          partial={partial || undefined}
        />
      ) : (
        <Ledger
          label="Where the project stands"
          what="the knowledge base"
          columns={COLUMNS}
          status={sectionStatus(query, files, decisions, model)}
        />
      )}
    </main>
  );
}
