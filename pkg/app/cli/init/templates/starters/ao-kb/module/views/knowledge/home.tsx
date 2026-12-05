// Home: where the project stands and what to do about it, in priority order. Standing, the next
// moves (each with its reason), the open tensions, the products side by side, one line per area,
// and, lowest, what the last ingestion recorded. Every number opens the view that holds it, and
// counts the same records that view counts: tensions, conflicts, questions and the decision log
// come from the Decisions area's read, deliverables from Definition & delivery's.
import { useEffect } from "react";
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Section, SectionBody, SendToChatButton, sectionStatus, useMarkReady } from "@rhizome/kit";
import { GAPS, gap, kbTitle } from "./lib/site.ts";
import type { Site } from "./lib/site.ts";
import { readVaultText } from "./lib/passage.ts";
import { unsupported, useModel } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { deliverables } from "./lib/delivery.ts";
import {
  GapLink,
  Incomplete,
  ListLink,
  RecordTitle,
  plural,
  useKbFacts,
  useSite,
} from "./site/data.tsx";
import { useDecisions } from "./decisions.tsx";
import { ModelFreshness } from "./parts.tsx";
import { inboxNotice, readInbox } from "./lib/inbox.ts";
import type { Data } from "./decisions.tsx";
import { readDeliverableInputs } from "./delivery-parts.tsx";
import {
  Products,
  Tensions,
  dateOf,
  detailOf,
  inSystem,
  isFollowUp,
  isOpen,
  isOverdue,
  isScope,
  phaseLabel,
  unloggedOf,
} from "./home-parts.tsx";
import "./knowledge.css";
import "./areas.css";
import "./home.css";

const PHASE_STATE = ".kb/config/phase-state.md";

/** The `**field**: value` lines the process and curate skills keep in phase-state.md. */
function parseFields(text: string): Record<string, string> {
  const fields: Record<string, string> = {};
  for (const [, key, value] of text.matchAll(/^\*\*([a-z_]+)\*\*:\s*(.*)$/gm))
    fields[key] ??= value.trim();
  return fields;
}

// ponytail: phase-state.md and the inbox are read as files until AO KB gives them ontology types.
function useHomeFiles() {
  return useQuery({
    queryKey: ["ao-kb", "home-phase-fields-and-inbox"],
    queryFn: async () => {
      const [state, inbox] = await Promise.all([readVaultText(PHASE_STATE), readInbox()]);
      return { fields: state ? parseFields(state) : null, inbox };
    },
  });
}

function Standing({ fields, model }: { fields: Record<string, string>; model?: ModelRow[] }) {
  const f = fields;
  const records = model?.filter((r) => !isFollowUp(r)).length;
  const cells: [string, ReactNode][] = [
    [
      "Center of mass",
      <>
        {phaseLabel(f.phase)} <span className="ak-standing-sub">since {f.entered || "—"}</span>
      </>,
    ],
    ["Iterations", f.iterations_completed || "0"],
    ["Last ingestion", dateOf(f.last_ingestion)],
    ["Last curation", dateOf(f.last_curation)],
    ["Product model", records === undefined ? "—" : plural(records, "record")],
    [
      "Last briefing",
      f.last_briefing && f.last_briefing !== "none" ? dateOf(f.last_briefing) : "None yet",
    ],
  ];
  return (
    <dl className="ak-standing ak-standing-strip">
      {cells.map(([label, value]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

type Move = { title: string; why: ReactNode; open?: ReactNode; request?: string };

function NextUp({ moves }: { moves: Move[] }) {
  return (
    <Section
      title="Next up"
      count={moves.length}
      caption="From the KB's own signals, most pressing first: blocking conflicts, overdue follow-ups, unlogged decisions, the inbox."
      empty={
        moves.length
          ? undefined
          : "Nothing pressing: no blocking conflicts, overdue follow-ups, unlogged decisions or inbox files."
      }
    >
      {() => (
        <ol className="ak-moves">
          {moves.map((m, i) => (
            <li key={i}>
              <span className="ak-move-n">{i + 1}</span>
              <div>
                <p className="ak-move-title">{m.title}</p>
                <p className="ak-move-why">{m.why}</p>
                {(m.open || m.request) && (
                  <p className="ak-move-actions">
                    {m.open}
                    {m.request && <SendToChatButton text={m.request} size="sm" />}
                  </p>
                )}
              </div>
            </li>
          ))}
        </ol>
      )}
    </Section>
  );
}
type Made = Awaited<ReturnType<typeof readDeliverableInputs>>;

function Pulse({
  site,
  d,
  model,
  kinds,
  made,
  inbox,
  inboxTruncated,
}: {
  site: Site;
  d: Data;
  model: ModelRow[];
  /** The model kinds this KB declares; undefined while they load. */
  kinds?: Set<string>;
  made?: Made;
  inbox: number;
  inboxTruncated: boolean;
}) {
  const unlinked = site.assertions.filter((a) => !site.conceptsOf.get(a.path)?.length).length;
  const open = d.conflicts.filter((c) => c.open).length;
  const system = model.filter(inSystem);
  const scope = model.filter(isScope).length;
  const bare = system.filter(unsupported).length;
  const followUps = model.filter((r) => isFollowUp(r) && isOpen(r));
  const overdue = followUps.filter(isOverdue).length;
  // A KB with no follow-up kind owes none, so the line leaves them out.
  const owed = !kinds || kinds.has("follow-up");
  const rows = made?.artifactsComplete
    ? deliverables(made.expected ?? [], made.arts).flatMap((g) => g.rows)
    : [];
  const gaps = GAPS.filter((g) => !g.sub)
    .map((g) => gap(site, g.id)!.count)
    .filter(Boolean);
  const lines: [string, string, ReactNode][] = [
    [
      "Knowledge",
      "ao-kb.overview",
      <>
        {plural(site.assertions.length, "claim")}, {plural(site.concepts.length, "concept")},{" "}
        {plural(site.sources.length, "source")}
        {unlinked ? (
          <>
            {" "}
            · <GapLink id="assertion-no-concept">{unlinked} in no concept</GapLink>
          </>
        ) : null}
      </>,
    ],
    [
      "Decisions",
      "ao-kb.decisions",
      <>
        {plural(open, "open conflict")} ·{" "}
        <ListLink view="ao-kb.decisions" params={{ tab: "log" }}>
          {plural(unloggedOf(d).length, "decision claim")} not in the log
        </ListLink>
      </>,
    ],
    [
      "System",
      "ao-kb.system",
      <>
        {plural(system.length, "record")} in its perspectives
        {bare ? (
          <>
            {" "}
            · <span className="ak-risk">{bare} cite no claims</span>
          </>
        ) : null}
        {scope ? (
          <>
            {" · "}
            <ListLink view="ao-kb.delivery">
              {plural(scope, "scope record")} in Definition & delivery
            </ListLink>
          </>
        ) : null}
      </>,
    ],
    [
      "Definition & delivery",
      "ao-kb.delivery",
      <>
        {made && (
          <ListLink view="ao-kb.delivery" params={{ tab: "deliverables" }}>
            {made.artifactsComplete
              ? `${rows.filter((r) => r.state === "present").length} of ${plural(rows.length, "deliverable")} written`
              : "Deliverable coverage incomplete"}
          </ListLink>
        )}
        {made && owed && " · "}
        {owed && (
          <ListLink view="ao-kb.delivery" params={{ tab: "followups" }}>
            {plural(followUps.length, "open follow-up")}
          </ListLink>
        )}
        {overdue ? (
          <>
            {" "}
            · <span className="ak-risk">{overdue} overdue</span>
          </>
        ) : null}
      </>,
    ],
    [
      "Curation",
      "ao-kb.review",
      <>
        <ListLink view="ao-kb.review" params={{ tab: "inbox" }}>
          {inboxTruncated ? "Inbox list incomplete" : inbox ? `${plural(inbox, "file")} in the inbox` : "inbox empty"}
        </ListLink>
        {" · "}
        <ListLink view="ao-kb.review" params={{ tab: "gaps" }}>
          {gaps.length
            ? `${plural(gaps.length, "gap")} holding ${plural(
                gaps.reduce((a, b) => a + b, 0),
                "record",
              )}`
            : "no gaps"}
        </ListLink>
      </>,
    ],
  ];
  return (
    <Section title="Areas">
      {() => (
        <dl className="ak-pulse">
          {lines.map(([name, view, body]) => (
            <div key={name}>
              <dt>
                <ListLink view={view}>{name}</ListLink>
              </dt>
              <dd>{body}</dd>
            </div>
          ))}
        </dl>
      )}
    </Section>
  );
}

function SinceIngestion({ site, fields }: { site: Site; fields: Record<string, string> }) {
  const f = fields;
  const recent = [...site.dated].slice(-6).reverse();
  return (
    <Section
      title="Since the last ingestion"
      caption={
        <>
          What the last inbox run and curation recorded, in their own words and as of that run.
          Today the KB holds {plural(site.assertions.length, "claim")},{" "}
          {plural(site.concepts.length, "concept")} and {plural(site.sources.length, "source")}.
        </>
      }
    >
      {() => (
        <>
          <dl className="ak-pulse">
            {f.last_ingestion && (
              <div>
                <dt>Ingestion {dateOf(f.last_ingestion)}</dt>
                <dd>
                  <span className="ak-mrow-label">Recorded at that run: </span>
                  {detailOf(f.last_ingestion)}
                </dd>
              </div>
            )}
            {f.last_curation && (
              <div>
                <dt>Curation {dateOf(f.last_curation)}</dt>
                <dd>
                  <span className="ak-mrow-label">Recorded at that run: </span>
                  {detailOf(f.last_curation)}
                </dd>
              </div>
            )}
          </dl>
          {recent.length > 0 && (
            <ul className="ak-recent">
              {recent.map((path) => (
                <li key={path}>
                  <span className="ak-mrow-label">{site.dates.get(path)?.date}</span>{" "}
                  <RecordTitle site={site} path={path} />
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </Section>
  );
}

function HomeBody({ site, vault }: { site: Site; vault: string }) {
  const files = useHomeFiles(),
    decisions = useDecisions(),
    made = useQuery({ queryKey: ["ao-kb", "deliverable-inputs"], queryFn: () => readDeliverableInputs() }),
    model = useModel();
  const rows = model.data?.rows ?? [];
  const fields = files.data?.fields ?? {};
  const inbox = files.data?.inbox.files ?? [];
  const inboxTruncated = files.data?.inbox.truncated ?? false;

  return (
    <>
      <header className="ak-site-head">
        <h1>{kbTitle(site.mocs, vault).title}</h1>
      </header>
      <Incomplete site={site} />
      {model.data && <Incomplete site={model.data} />}
      {decisions.data && <Incomplete site={decisions.data} />}
      {made.data && <Incomplete site={made.data} />}
      {inboxTruncated && <p role="alert" className="ak-incomplete">{inboxNotice(files.data?.inbox.omitted ?? 0)}</p>}
      <ModelFreshness className="ak-incomplete" />
      <Standing fields={fields} model={model.data?.rows} />
      <SectionBody status={sectionStatus(files, decisions, model)} what="the KB's signals">
        {() => {
          const d = decisions.data!;
          const blocking = d.conflicts.filter((c) => c.open && c.blocking);
          const overdue = rows
            .filter((r) => isFollowUp(r) && isOpen(r) && isOverdue(r))
            .sort((a, b) =>
              (a.facts.find((f) => f.label === "due")?.value ?? "").localeCompare(
                b.facts.find((f) => f.label === "due")?.value ?? "",
              ),
            );
          const unlogged = unloggedOf(d);
          const moves: Move[] = [];
          if (blocking.length)
            moves.push({
              title: `Settle ${plural(blocking.length, "blocking conflict")}: ${blocking.map((c) => c.id).join(", ")}`,
              why: (
                <>
                  They are held open until someone with authority decides.
                  {blocking.some((c) => c.dependents.length)
                    ? " Some already have work resting on them."
                    : ""}
                </>
              ),
              open: <ListLink view="ao-kb.decisions">Open the tensions</ListLink>,
              request: `/ao-kb:curate Prepare a decision brief for ${blocking.map((c) => c.id).join(", ")}: both sides with who said each and when, what rests on each, and who can decide.`,
            });
          if (overdue.length)
            moves.push({
              title: `Chase ${plural(overdue.length, "overdue follow-up")}`,
              why: <>The oldest: “{overdue[0].headline ?? overdue[0].title}”.</>,
              open: (
                <ListLink view="ao-kb.delivery" params={{ tab: "followups" }}>
                  Open follow-ups
                </ListLink>
              ),
            });
          if (unlogged.length)
            moves.push({
              title: `Log decisions: ${plural(unlogged.length, "decision claim")} not in decisions.md`,
              why: (
                <>
                  The log has {plural(d.log?.length ?? 0, "entry", "entries")}. Entries need the
                  person who decided to confirm them.
                </>
              ),
              open: (
                <ListLink view="ao-kb.decisions" params={{ tab: "log" }}>
                  Open the decision log
                </ListLink>
              ),
              request:
                "/ao-kb:process Draft decision-log entries for the decision claims not yet in decisions.md, newest first, each with why, rejected options, revisit-if and who must confirm. Append nothing until I confirm.",
            });
          if (inbox.length || inboxTruncated)
            moves.push({
              title: inboxTruncated ? "Process the inbox" : `Process ${plural(inbox.length, "inbox file")}`,
              why: inboxTruncated ? "The view only read part of the inbox." : (
                <>
                  {inbox
                    .slice(0, 3)
                    .map((file) => file.path.split("/").pop())
                    .join(", ")}
                  {inbox.length > 3 ? ", …" : ""}
                </>
              ),
              request: inboxTruncated
                ? "/ao-kb:process process inbox. List the full inbox on disk first. The view only read part of it."
                : "/ao-kb:process process inbox",
            });
          return (
            <>
              <NextUp moves={moves.slice(0, 3)} />
              <Tensions site={site} d={d} />
              <Products d={d} model={rows} />
              <Pulse
                site={site}
                d={d}
                model={rows}
                kinds={model.data?.kinds}
                made={made.data}
                inbox={inbox.length}
                inboxTruncated={inboxTruncated}
              />
              <SinceIngestion site={site} fields={fields} />
            </>
          );
        }}
      </SectionBody>
    </>
  );
}

export default function Home() {
  const { query, site } = useSite(),
    facts = useKbFacts(),
    markReady = useMarkReady();
  useEffect(() => {
    if (site && facts.data) markReady();
  }, [site, facts.data, markReady]);
  return (
    <main className="ak-page ak-site">
      <SectionBody status={sectionStatus(query)} what="the KB home">
        {() => site && <HomeBody site={site} vault={facts.data?.vault ?? ""} />}
      </SectionBody>
    </main>
  );
}
