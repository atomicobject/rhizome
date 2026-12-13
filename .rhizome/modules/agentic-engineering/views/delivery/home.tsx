// Delivery Home, the project's checks (SPEC-0143 US1): the checks that need a person, with their
// owners and a filter, and the efforts still marked active. Beside them, story review opens the exact Drift sets, the project's areas, and what this
// view could read. Assigned-to-you is a filter and a mark, never the only view.
import { useEffect, useRef, useState } from "react";
import {
  Section,
  sectionStatus,
  useActionQuery,
  useMarkReady,
  usePageNavigation,
  useViewHeader,
} from "@rhizome/kit";
import {
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  ChevronRight,
  Files,
  GitFork,
  GitPullRequest,
  CircleHelp,
  Info,
  ListFilter,
  MousePointer2,
  Search,
  type LucideIcon,
} from "lucide-react";
import {
  driftGrid,
  humanOnly,
  liveEntry,
  owedChecks,
  personMatches,
  statusOnDefault,
} from "./lib/model.mjs";
import { owedCheck, startSpecifying } from "./lib/requests.mjs";
import { useCurrentUser, useDelivery, type Context, type LiveRead, type User } from "./data.tsx";
import type { OwedRow } from "./owed.tsx";
import {
  ActLink,
  Block,
  Btn,
  ChatLink,
  Heading,
  Icon,
  InlineText,
  Notices,
  Page,
  Reading,
  RecordAct,
  RecordLink,
  Row,
  RowRequest,
  Sep,
  Split,
  VIEW,
  commonFolder,
  plural,
} from "./parts.tsx";

/** Assigned to the reader by name; an unassigned check needs a person but is nobody's yet. */
const assignedTo = (r: OwedRow, user: User) =>
  Boolean(r.item.assignee) && personMatches(r.item.assignee, user.path);

const KIND: Record<string, { label: string; icon: LucideIcon }> = {
  decision: { label: "Decision", icon: GitFork },
  "click-through": { label: "Walkthrough", icon: MousePointer2 },
};

type Owner = { key: string; label: string; rows: OwedRow[] };

/**
 * The owner filter's choices: everyone, the reader's own when a current user is set, each other
 * named owner, and checks with no owner when there are any.
 */
function owners(rows: OwedRow[], user: User | null): Owner[] {
  const named = new Map<string, OwedRow[]>();
  for (const r of rows) {
    const name = r.item.assignee?.name;
    if (!name || (user && assignedTo(r, user))) continue;
    named.set(name, [...(named.get(name) ?? []), r]);
  }
  const nobody = rows.filter((r) => !r.item.assignee);
  return [
    { key: "all", label: "Everyone", rows },
    ...(user
      ? [{ key: "mine", label: "Assigned to you", rows: rows.filter((r) => assignedTo(r, user)) }]
      : []),
    ...[...named]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, list]) => ({ key: `person:${name}`, label: name, rows: list })),
    ...(nobody.length ? [{ key: "none", label: "No owner", rows: nobody }] : []),
  ];
}

function OwnerMenu({
  options,
  value,
  onChange,
}: {
  options: Owner[];
  value: Owner;
  onChange: (key: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent | KeyboardEvent) => {
      if (
        e instanceof KeyboardEvent ? e.key === "Escape" : !box.current?.contains(e.target as Node)
      )
        setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);
  return (
    <div className="aed-menu" ref={box}>
      <Btn icon={ListFilter} expanded={open} onClick={() => setOpen(!open)}>
        {value.key === "all" ? "Filter by owner" : value.label}
      </Btn>
      {open && (
        <div className="aed-menu-list" role="menu" aria-label="Owner">
          {options.map((o) => (
            <button
              key={o.key}
              type="button"
              role="menuitemradio"
              aria-checked={o.key === value.key}
              onClick={() => {
                onChange(o.key);
                setOpen(false);
              }}
            >
              <span>{o.label}</span>
              <span className="aed-num">{o.rows.length}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** What the people-only checks call for, in words, from the kinds present. */
function callsFor(rows: OwedRow[]) {
  const kinds = new Set(rows.map((r) => r.kind));
  const parts = [
    kinds.has("decision") && "a decision",
    kinds.has("click-through") && "a walk through the app",
  ].filter(Boolean);
  return parts.length ? parts.join(" or ") : "a person";
}

/** The checks no agent can do, everyone's by default, with their owners and the first few shown. */
function Checks({ ctx, owed, user }: { ctx: Context; owed: OwedRow[]; user: User | null }) {
  const [ownerKey, setOwner] = useState("all");
  if (!ctx.reads.owed)
    return (
      <Block>
        <Reading title="Owed checks were not read">{ctx.reads.owedReason}</Reading>
      </Block>
    );
  const human = owed.filter((r) => humanOnly(r.kind));
  const all = (
    <ActLink view={VIEW.work} params={{ tab: "owed", who: "everyone" }}>
      All {plural(owed.length, "check")}
    </ActLink>
  );
  if (!human.length)
    return (
      <Block>
        <Reading title="No check needs a person" actions={owed.length ? all : undefined}>
          {owed.length
            ? `None of the ${plural(owed.length, "owed check")} calls for a decision or a walk through the app.`
            : "No landed effort has an open check."}
        </Reading>
      </Block>
    );
  const options = owners(human, user);
  const owner = options.find((o) => o.key === ownerKey) ?? options[0];
  const list = owner.rows;
  const showing =
    owner.key === "all"
      ? "Showing checks for everyone in the project."
      : owner.key === "none"
        ? "Showing checks with no owner."
        : `Showing checks assigned to ${owner.key === "mine" ? "you" : owner.label}.`;
  return (
    <>
      <Block>
        <Reading
          title={`${plural(human.length, "check")} ${human.length === 1 ? "needs" : "need"} a person`}
          actions={
            <>
              <ActLink
                view={VIEW.work}
                params={{ tab: "owed", only: "you", who: "everyone" }}
                icon={ArrowRight}
              >
                See all {human.length}
              </ActLink>
              {owed.length > human.length && all}
            </>
          }
        >
          These checks call for {callsFor(human)}. {showing}
        </Reading>
      </Block>
      <Block>
        <Heading
          title="Checks to review"
          tail={<OwnerMenu options={options} value={owner} onChange={setOwner} />}
        />
        {!list.length ? (
          <p className="aed-subtle">None of these checks is assigned to {owner.label}.</p>
        ) : (
          list.slice(0, 3).map((r) => {
            const kind = KIND[r.kind] ?? KIND["click-through"];
            const who =
              user && assignedTo(r, user) ? "Yours" : (r.item.assignee?.name ?? "No owner");
            return (
              <Row
                key={r.item.ref}
                size="lg"
                icon={kind.icon}
                name={
                  <span className="aed-clamp1" title={r.text}>
                    <InlineText text={r.text} />
                  </span>
                }
                detail={
                  <>
                    {kind.label}
                    <Sep />
                    {r.effort.name}
                    <Sep />
                    {who}
                    {r.overdue && (
                      <>
                        <Sep />
                        <span className="aed-warn">Overdue</span>
                      </>
                    )}
                  </>
                }
                edge={
                  r.kind === "decision" ? (
                    <RecordAct path={r.effort.path}>Read context</RecordAct>
                  ) : (
                    <ChatLink
                      text={owedCheck(
                        { id: r.effort.id, title: r.effort.name, path: r.effort.path },
                        r.text,
                        r.kind,
                      )}
                    >
                      Get steps
                    </ChatLink>
                  )
                }
              />
            );
          })
        )}
        {list.length > 3 && (
          <p className="aed-subtle">
            {plural(list.length - 3, "more check")} in{" "}
            <ActLink view={VIEW.work} params={{ tab: "owed", only: "you", who: "everyone" }}>
              Work
            </ActLink>
            .
          </p>
        )}
      </Block>
    </>
  );
}

/**
 * Efforts the default branch still marks planned or active, oldest first. One a pull request or
 * branch is changing says so beside its id.
 */
function StillActive({ ctx }: { ctx: Context }) {
  const active = ctx.efforts
    .filter((e) => {
      const status = statusOnDefault(e, ctx);
      return e.onDefault && status !== "complete" && status !== "archived";
    })
    .sort((a, b) => String(a.createdAt ?? "").localeCompare(String(b.createdAt ?? "")));
  if (!active.length) return null;
  return (
    <Block>
      <Heading
        title="Efforts still marked active"
        tail={
          <ActLink view={VIEW.work} params={{ tab: "inflight" }} icon={ArrowUpRight}>
            Open Work
          </ActLink>
        }
      />
      {active.slice(0, 4).map((e) => {
        const pr = liveEntry(e, ctx)?.ref.pr;
        return (
          <Row
            key={e.path}
            icon={Files}
            name={e.name}
            detail={
              <>
                <span className="aed-mono">{e.id}</span>
                {pr && (
                  <>
                    <Sep />
                    In review in #{pr.number}
                  </>
                )}
              </>
            }
            edge={<RecordAct path={e.path}>Review effort</RecordAct>}
          />
        );
      })}
      {active.length > 4 && (
        <p className="aed-subtle">
          {plural(active.length - 4, "more effort")} in{" "}
          <ActLink view={VIEW.work} params={{ tab: "inflight" }}>
            Work
          </ActLink>
          .
        </p>
      )}
    </Block>
  );
}

const DRIFT_WORD: Record<string, [string, string]> = {
  ready: ["ready", "ready"],
  draft: ["draft", "drafts"],
};

/**
 * Stories a completed effort included that are still draft or ready, split by authored status;
 * each link opens Settle narrowed to exactly that set.
 */
function StoryReview({ ctx }: { ctx: Context }) {
  const grid = driftGrid(ctx);
  const cells = grid.drift
    .map(([r, c]) => ({ row: r, cell: `${r}:${c}`, ids: grid.cells[r][c] }))
    .sort((a, b) => Number(b.row === "ready") - Number(a.row === "ready"));
  const ids = cells.flatMap((c) => c.ids);
  const specs = new Set(ids.map((id) => ctx.storiesById.get(id)?.specId)).size;
  return (
    <Block>
      <Heading
        title="Story review"
        tail={
          <ActLink view={VIEW.upkeep} params={{ tab: "drift" }}>
            Open Drift
          </ActLink>
        }
      />
      {ids.length ? (
        <Reading
          title={`${plural(ids.length, "story", "stories")} in ${plural(specs, "spec")}`}
          actions={cells.map((c) => (
            <ActLink key={c.cell} view={VIEW.upkeep} params={{ tab: "settle", cell: c.cell }}>
              Review {c.ids.length} {DRIFT_WORD[c.row]?.[c.ids.length === 1 ? 0 : 1] ?? c.row}
            </ActLink>
          ))}
        >
          A completed effort included these stories. Check the criteria before changing their
          status.
        </Reading>
      ) : (
        <Reading title="No story waits for review">
          Every story a completed effort included is marked satisfied.
        </Reading>
      )}
    </Block>
  );
}

function Explore({ ctx }: { ctx: Context }) {
  const p = ctx.portfolio;
  const go = <Icon of={ChevronRight} />;
  return (
    <Block>
      <Heading title="Explore the project" />
      <Row
        icon={BookOpen}
        name={plural(p.specs.length, "spec")}
        detail={plural(p.stories.length, "story", "stories")}
        edge={go}
        view={VIEW.specs}
      />
      <Row
        icon={GitPullRequest}
        name={plural(ctx.efforts.length, "effort")}
        detail="Work and delivery history"
        edge={go}
        view={VIEW.work}
      />
      <Row
        icon={GitFork}
        name="Decision log"
        detail={
          p.decisions.length
            ? `${plural(p.decisions.length, "recorded decision")} and open questions`
            : "Recorded decisions and open questions"
        }
        edge={go}
        view={VIEW.decisions}
      />
    </Block>
  );
}

const ABOUT = [
  "Home starts with the checks an effort left for a person: decisions to make and walkthroughs of the app. The rest of the open checks are in Work.",
  "Story review counts the stories a completed effort included that are still written as draft or ready. Each opens in Upkeep one at a time. Reviewing changes nothing: a status change is only previewed here, and applying it is a separate request.",
  "Explore the project opens the specs, the efforts and the decision log. What this view can see says which sources were read.",
];

/**
 * About this view: what each part of Home reads and where it leads. Its link and Find sit in the
 * workspace header when it shows one (`inline` false), else above the page.
 */
function About({
  open,
  toggle,
  find,
  inline,
}: {
  open: boolean;
  toggle: () => void;
  find: () => void;
  inline: boolean;
}) {
  return (
    <>
      {inline && (
        <div className="aed-about">
          <ActLink icon={Search} onClick={find}>
            Find a spec or effort
          </ActLink>
          <ActLink icon={CircleHelp} onClick={toggle}>
            {open ? "Hide about this view" : "About this view"}
          </ActLink>
        </div>
      )}
      {open && (
        <div className="aed-explain aed-about-text">
          {ABOUT.map((p) => (
            <p key={p}>{p}</p>
          ))}
        </div>
      )}
    </>
  );
}

const sentenceList = (xs: string[]) =>
  xs.length > 1 ? `${xs.slice(0, -1).join(", ")} and ${xs[xs.length - 1]}` : (xs[0] ?? "");

/** What the page read, as one sentence, with each source behind Show details. */
function CanSee({ ctx, live, history }: { ctx: Context; live: LiveRead; history: string | null }) {
  const [open, setOpen] = useState(false);
  const missing = [
    history || !ctx.reads.git ? "Git history" : null,
    live.git ? "active branches" : null,
    live.git || live.gh ? "pull requests" : null,
    ctx.reads.owed ? null : "owed checks",
  ].filter((x): x is string => Boolean(x));
  const unread = sentenceList(missing);
  const sentence = live.pending
    ? "Using records on the default branch. Reading branches and pull requests…"
    : missing.length
      ? `Using records on the default branch. ${unread[0].toUpperCase()}${unread.slice(1)} ${missing.length > 1 || missing[0].endsWith("s") ? "were" : "was"} not read.`
      : "Using records on the default branch, Git history, active branches and pull requests.";
  const p = ctx.portfolio;
  const rows: [string, string][] = [
    [
      "Records",
      `${plural(p.specs.length, "spec")}, ${plural(p.stories.length, "story", "stories")}, ${plural(ctx.efforts.length, "effort")}, ${plural(p.decisions.length, "decision")}`,
    ],
    ["Branches", live.pending ? "reading…" : live.git ? `not read: ${live.git}` : "read"],
    [
      "Pull requests",
      live.pending ? "reading…" : live.git ? "not read" : live.gh ? `not read: ${live.gh}` : "read",
    ],
    [
      "Landing history",
      history ? `not read: ${history}` : ctx.reads.git ? "read from Git" : "not read",
    ],
    ["Owed checks", ctx.reads.owed ? "read" : `not read: ${ctx.reads.owedReason}`],
  ];
  return (
    <Block>
      <Heading title="What this view can see" />
      <p className="aed-subtle">{sentence}</p>
      <div className="aed-actions">
        <ActLink icon={Info} onClick={() => setOpen(!open)}>
          {open ? "Hide details" : "Show details"}
        </ActLink>
      </div>
      {open && (
        <dl className="aed-sources">
          {rows.map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd className={v.startsWith("not read") ? "aed-muted" : undefined}>{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </Block>
  );
}

type Status = { setupGaps?: { file: string; line: number | null; text: string }[] };

/** A first-day repository: one start card and the policy placeholders still to fill in. */
function FirstDay() {
  const status = useActionQuery<Status>(
    "agentic-engineering/status",
    {},
    { refetchInterval: false, retry: false },
  );
  const gaps = status.data?.setupGaps ?? [];
  return (
    <>
      <section className="aed-start" aria-label="Start">
        <h2>No specs or efforts yet</h2>
        <p className="aed-muted">
          This fills in as you write specs in docs/specs and open efforts in docs/efforts. Start
          with the outcome you want; an agent drafts the first spec with you.
        </p>
        <div className="aed-acts">
          <RowRequest shown text={startSpecifying()} label="Write the first spec" />
        </div>
      </section>
      {gaps.length > 0 && (
        <Section
          title="Setup still to settle"
          count={gaps.length}
          caption="Bracketed placeholders in the team's engineering policy."
        >
          <ul className="aed-rows">
            {gaps.map((g) => (
              <li key={`${g.file}:${g.line}:${g.text}`} className="aed-row-head">
                <RecordLink path={g.file}>{g.text}</RecordLink>
                <span className="aed-id">
                  {g.file}
                  {g.line ? `:${g.line}` : ""}
                </span>
              </li>
            ))}
          </ul>
        </Section>
      )}
    </>
  );
}

export default function Home() {
  const { ctx, query, notices, live, history } = useDelivery({
    live: true,
    history: true,
    readNotices: false,
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx && !live.read.pending) markReady();
  }, [ctx, live.read.pending, markReady]);
  const empty = ctx && !ctx.portfolio.specs.length && !ctx.efforts.length;
  const user = useCurrentUser();
  const owed = ctx ? owedChecks(ctx) : [];
  const nav = usePageNavigation();
  const [about, setAbout] = useState(false);
  const toggle = () => setAbout((open) => !open);
  // Search where the specs and efforts live; the vault root when they share no folder.
  const find = () =>
    nav.openSearch({
      folder:
        (ctx && commonFolder([...ctx.portfolio.specs, ...ctx.efforts].map((r) => r.path))) || "/",
    });
  const header = useViewHeader(
    ctx && !empty
      ? {
          actions: [
            { id: "find", label: "Find a spec or effort", icon: "search", onSelect: find },
            {
              id: "about",
              label: about ? "Hide about this view" : "About this view",
              icon: "circle-help",
              place: "tabs",
              onSelect: toggle,
            },
          ],
        }
      : null,
  );
  return (
    <Page>
      <h1 className="aed-sr">Agentic Engineering</h1>
      <Notices items={notices} />
      {!ctx ? (
        <Section title="Checks" status={sectionStatus(query)} what="the portfolio">
          {() => null}
        </Section>
      ) : empty ? (
        <FirstDay />
      ) : (
        <div className="aed-home">
          <About open={about} toggle={toggle} find={find} inline={!header.shown} />
          <Split
            label="Story review and the project"
            main={
              <>
                <Checks ctx={ctx} owed={owed} user={user} />
                <StillActive ctx={ctx} />
              </>
            }
            side={
              <>
                <StoryReview ctx={ctx} />
                <Explore ctx={ctx} />
                <CanSee ctx={ctx} live={live.read} history={history.reason} />
              </>
            }
          />
        </div>
      )}
    </Page>
  );
}
