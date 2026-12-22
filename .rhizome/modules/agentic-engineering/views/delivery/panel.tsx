// The In hand panel under the sidebar (SPEC-0143 D2): efforts in flight, what is left to decide,
// then what the open spec or effort connects to. It leaves out what the open page already shows, and
// it never lists the sidebar's pages. Find, in the panel's title row, covers specs, stories, and
// efforts by id, title, or authored alias, and starts from the records visited in this session.
// Recent visits live in sessionStorage keyed by vault and experience.
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import {
  Panel,
  PanelFind,
  PanelFooter,
  PanelMessage,
  PanelRow,
  PanelSection,
  getViewInvocation,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useViewHeader,
  useViewLocation,
  workspaceViewHref,
} from "@rhizome/kit";
import { CircleDotDashed, Diamond, FileText, GitBranch, GitPullRequest } from "lucide-react";
import { driftGrid, liveEntry } from "./lib/model.mjs";
import { age, openPullRequests, sharedSpecs, toDecide } from "./lib/panel.mjs";
import { useDelivery, type Context, type Effort } from "./data.tsx";
import { flightRows } from "./inflight.tsx";
import {
  InlineText,
  STANDALONE,
  VIEW,
  ViewLink,
  branchParams,
  day,
  noteRef,
  plural,
} from "./parts.tsx";
import "./panel.css";

/** Branches and pull requests change slowly beside a page that reads them each minute. */
const LIVE_EVERY_MS = 300_000;

/** An effort's opening day from its id (EFF-2026-12-04-00-41 → 4 Dec), which is shorter than the id. */
const effortDay = (id: string) => {
  const m = /^EFF-(\d{4}-\d{2}-\d{2})/.exec(id);
  return m ? day(m[1]) : id;
};

/** A spec's number, from its own id or a story's (SPEC-0137-US5-find-a-page → SPEC-0137). */
const specNumber = (id: string) => /^[A-Z]+-\d+/.exec(id)?.[0] ?? id;

type Hit = {
  key: string;
  path: string;
  id: string;
  title: string;
  kind: "spec" | "story" | "effort";
  story?: string;
};

function recentKey() {
  const { vaultKey, view } = getViewInvocation();
  return JSON.stringify(["agentic-engineering", "recent", vaultKey, view.experienceKey ?? view.id]);
}

function readRecent(key: string): string[] {
  try {
    const value: unknown = JSON.parse(sessionStorage.getItem(key) ?? "[]");
    return Array.isArray(value)
      ? value.filter((v): v is string => typeof v === "string").slice(0, 8)
      : [];
  } catch {
    return [];
  }
}

type AliasRead = { [root: string]: { ref?: { notePath: string }; frontmatter?: unknown }[] };

/** Authored aliases by note path, read once a search starts. */
function useAliases(enabled: boolean) {
  const read = useGraphQL<AliasRead>(
    `query AgenticEngineeringAliases {
      specLike(first: 5000) { ... on Note { ref { notePath } frontmatter } }
      effort(first: 5000) { ... on Note { ref { notePath } frontmatter } }
    }`,
    undefined,
    { enabled, partial: true },
  );
  return useMemo(() => {
    const out = new Map<string, string>();
    for (const rows of Object.values(read.data ?? {}))
      for (const r of rows ?? []) {
        const fm = r.frontmatter as { aliases?: unknown } | null | undefined;
        const aliases = Array.isArray(fm?.aliases) ? fm.aliases : fm?.aliases ? [fm.aliases] : [];
        if (r.ref?.notePath && aliases.length) out.set(r.ref.notePath, aliases.join(" "));
      }
    return out;
  }, [read.data]);
}

function index(ctx: Context): Hit[] {
  return [
    ...ctx.portfolio.specs.map((s) => ({
      key: s.path,
      path: s.path,
      id: s.id,
      title: s.title,
      kind: "spec" as const,
    })),
    ...ctx.efforts.map((e) => ({
      key: e.path,
      path: e.path,
      id: e.id,
      title: e.name,
      kind: "effort" as const,
    })),
    ...ctx.portfolio.stories.map((s) => ({
      key: s.id,
      path: s.path,
      id: s.id,
      title: s.title,
      kind: "story" as const,
      story: s.id,
    })),
  ];
}

/** A section's heading, which opens the whole list where one page holds it. */
const all = (title: string, tab: string) => (
  <ViewLink view={VIEW.work} params={{ tab }} className="">
    {title}
  </ViewLink>
);

/** An effort's row opens its note, or the branch reader while only a branch has it. */
function EffortRow({ ctx, effort, end }: { ctx: Context; effort: Effort; end?: string }) {
  const nav = usePageNavigation();
  const entry = liveEntry(effort, ctx);
  const pr = entry?.ref.pr;
  const Icon = pr ? GitPullRequest : entry ? GitBranch : CircleDotDashed;
  const branch =
    effort.onDefault === false && entry
      ? branchParams(effort.path, entry.ref.name, entry.ref.tip)
      : null;
  const href = branch ? workspaceViewHref(VIEW.branch, STANDALONE, branch) : undefined;
  const opens = branch
    ? {
        href,
        onOpen: ({ beside }: { beside: boolean }) =>
          beside
            ? void window.open(href, "_blank", "noopener")
            : nav.openView(VIEW.branch, STANDALONE, branch),
      }
    : { node: noteRef(effort.path) };
  return (
    <PanelRow
      {...opens}
      mark={<Icon strokeWidth={1.75} aria-hidden />}
      note={end ?? (pr ? `#${pr.number}` : age(entry?.ref.tipDate ?? effort.createdAt, ctx.now))}
      title={`${effort.name}\n${ctx.positions.get(effort.path)?.reason ?? effort.status}`}
    >
      {effort.name}
    </PanelRow>
  );
}

const SpecRow = ({ path, title, end }: { path: string; title: string; end?: ReactNode }) => (
  <PanelRow
    node={noteRef(path)}
    mark={<FileText strokeWidth={1.75} aria-hidden />}
    note={end}
    title={title}
  >
    {title}
  </PanelRow>
);

/** What the open spec or effort connects to that its own page does not name. */
function Connections({ ctx, path }: { ctx: Context; path: string }) {
  const spec = ctx.portfolio.specs.find((s) => s.path === path);
  const effort = ctx.effortsByPath.get(path);
  const shared = useMemo(() => (spec ? sharedSpecs(ctx, spec.id) : []), [ctx, spec]);
  if (shared.length)
    return (
      <PanelSection title="Shares efforts with" count={shared.length}>
        {shared.slice(0, 5).map((s) => (
          <SpecRow key={s.id} path={s.path} title={s.title} end={s.shared} />
        ))}
      </PanelSection>
    );
  if (!effort) return null;
  const specs = effort.governingSpecs.flatMap((id: string) => ctx.specsById.get(id) ?? []);
  const next = ctx.efforts.filter((e) => e.followsUp && e.followsUp === effort.id);
  return (
    <>
      {specs.length > 0 && (
        <PanelSection title="Governing specs" count={specs.length}>
          {specs.map((s) => (
            <SpecRow key={s.id} path={s.path} title={s.title} end={s.status} />
          ))}
        </PanelSection>
      )}
      {next.length > 0 && (
        <PanelSection title="Followed up by" count={next.length}>
          {next.map((e) => (
            <EffortRow key={e.path} ctx={ctx} effort={e} end={effortDay(e.id)} />
          ))}
        </PanelSection>
      )}
    </>
  );
}

/** The panel's lists, without the ones `page` shows itself. */
function InHand({ ctx, page, path }: { ctx: Context; page: string; path: string | null }) {
  const home = page === "home";
  // On a record the lists are shorter, so what it connects to stays in sight.
  const limit = path ? 2 : 4;
  const flights = flightRows(ctx).filter((r) => r.effort.path !== path);
  const decide = toDecide(ctx).filter((d) => d.path !== path);
  const pulls = home ? openPullRequests(ctx) : [];
  const listsFlights = !home && page !== VIEW.work;
  const none = !flights.length && !decide.length && !pulls.length;
  // With nothing in hand, the last work to land is the way back in.
  const landed = none
    ? ctx.efforts
        .filter((e) => e.closedAt)
        .sort((a, b) => String(b.closedAt).localeCompare(String(a.closedAt)))
        .slice(0, limit)
    : [];
  return (
    <>
      {none && (
        <PanelMessage>
          {ctx.efforts.length || ctx.portfolio.specs.length
            ? "Nothing in flight, and nothing to decide."
            : "No specs or efforts yet."}
        </PanelMessage>
      )}
      {landed.length > 0 && (
        <PanelSection title={all("Last landed", "shipped")} count={landed.length}>
          {landed.map((e) => (
            <EffortRow key={e.path} ctx={ctx} effort={e} end={day(e.closedAt)} />
          ))}
        </PanelSection>
      )}
      {pulls.length > 0 && (
        <PanelSection title="In review" count={pulls.length}>
          {pulls.map((pr) => (
            <PanelRow
              key={pr.number}
              href={pr.url}
              onOpen={() => void window.open(pr.url, "_blank", "noopener")}
              mark={<GitPullRequest strokeWidth={1.75} aria-hidden />}
              note={`#${pr.number}`}
              title={pr.title}
            >
              {pr.title}
            </PanelRow>
          ))}
        </PanelSection>
      )}
      {listsFlights && flights.length > 0 && (
        <PanelSection title={all("In flight", "inflight")} count={flights.length}>
          {flights.slice(0, limit).map((r) => (
            <EffortRow key={r.effort.path} ctx={ctx} effort={r.effort} />
          ))}
        </PanelSection>
      )}
      {!home && decide.length > 0 && (
        <PanelSection title={all("Decide", "owed")} count={decide.length}>
          {decide.slice(0, limit).map((d) => (
            <PanelRow
              key={d.key}
              node={noteRef(d.path)}
              mark={<Diamond strokeWidth={1.75} aria-hidden />}
              note={d.passed ? day(d.since) : age(d.since, ctx.now)}
              tone={d.passed ? "risk" : undefined}
              title={`${d.text}\nFrom ${d.from}`}
            >
              <InlineText text={d.text.replace(/^[a-z]/, (letter) => letter.toUpperCase())} />
            </PanelRow>
          ))}
        </PanelSection>
      )}
      {!home && !ctx.reads.owed && <PanelMessage>Owed checks were not read.</PanelMessage>}
      {path && <Connections ctx={ctx} path={path} />}
    </>
  );
}

/** The one upkeep line, unless the open page is where that upkeep happens. */
function Settle({ ctx, page }: { ctx: Context; page: string }) {
  const grid = driftGrid(ctx);
  const left = grid.drift.reduce((n, [row, col]) => n + grid.cells[row][col].length, 0);
  if (!left || page === "home" || page === VIEW.upkeep) return null;
  return (
    <PanelFooter>
      <ViewLink view={VIEW.upkeep} params={{ tab: "settle" }} className="">
        {plural(left, "story", "stories")} to settle
      </ViewLink>
    </PanelFooter>
  );
}

export default function DeliveryPanel() {
  const { context } = useViewLocation();
  const nav = usePageNavigation();
  const path = context.kind === "node" ? (context.ref.notePath ?? null) : null;
  const page =
    context.kind === "group"
      ? "home"
      : context.kind === "standalone"
        ? String((context as { view?: string }).view ?? "")
        : "";
  const { ctx, query, live } = useDelivery({ live: true, liveEvery: LIVE_EVERY_MS, last: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const [finding, setFinding] = useState(false);
  const [find, setFind] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const [key] = useState(recentKey);
  const [recent, setRecent] = useState(() => readRecent(key));
  const hits = useMemo(() => (ctx ? index(ctx) : []), [ctx]);
  const byKey = useMemo(() => new Map(hits.map((h) => [h.key, h])), [hits]);
  const here = path ? byKey.get(path) : undefined;
  useEffect(() => {
    if (!here) return;
    setRecent((prev) => {
      const next = [here.key, ...prev.filter((k) => k !== here.key)].slice(0, 8);
      try {
        sessionStorage.setItem(key, JSON.stringify(next));
      } catch {
        // Recent stays in this panel when browser storage is unavailable.
      }
      return next;
    });
  }, [here, key]);
  const q = find.trim().toLowerCase();
  const aliases = useAliases(q.length > 0);
  const matches = q
    ? hits
        .filter((h) =>
          `${h.id} ${h.title} ${h.kind === "story" ? "" : (aliases.get(h.path) ?? "")}`
            .toLowerCase()
            .includes(q),
        )
        .slice(0, 10)
    : [];
  const open = (h: Hit) => {
    const effort = h.kind === "effort" ? ctx?.effortsByPath.get(h.path) : null;
    // An effort only on another branch is not indexed; it opens from the branch it was read on.
    const entry = effort && ctx && !effort.onDefault ? liveEntry(effort, ctx) : null;
    if (entry && !ctx?.portfolio.efforts.some((e) => e.path === h.path))
      return nav.openView(
        VIEW.branch,
        { kind: "standalone" },
        branchParams(h.path, entry.ref.name, entry.ref.tip),
      );
    const spec =
      h.kind === "story" ? ctx?.specsById.get(ctx.storiesById.get(h.id)?.specId ?? "") : null;
    if (spec) {
      const view = {
        ProcessSpec: "process",
        ProductSpec: "product",
        TechnicalSpec: "technical",
        ExperienceSpec: "experience",
        OperationsSpec: "operations",
      }[spec.kind];
      if (view)
        return nav.openView(
          `agentic-engineering.spec.${view}`,
          { kind: "node", type: spec.kind, ref: noteRef(spec.path) },
          { story: h.id },
        );
    }
    nav.openNode(noteRef(h.path));
  };
  const waiting = ctx ? toDecide(ctx).length : 0;
  const flying = ctx ? flightRows(ctx).length : 0;
  // The area pages give the whole reason and its remedy; the panel says what is missing and why.
  const reason = (text: string) => text.split(";")[0];
  const unread = live.read.git
    ? `Branches were not read: ${reason(live.read.git)}.`
    : live.read.gh && `Pull requests were not read: ${reason(live.read.gh)}.`;
  const done = () => {
    setFinding(false);
    setFind("");
  };
  const header = useViewHeader({
    subtitle: query.error
      ? "Not read"
      : waiting
        ? `${waiting} to decide`
        : flying
          ? `${flying} in flight`
          : undefined,
    actions: [
      {
        id: "find",
        label: "Find a spec, story, or effort",
        icon: "search",
        onSelect: () => (finding ? done() : setFinding(true)),
      },
    ],
  });
  useEffect(() => {
    if (finding) input.current?.focus();
  }, [finding]);
  const HitRow = ({ h }: { h: Hit }) => {
    const effort = h.kind === "effort";
    const Icon = effort ? CircleDotDashed : FileText;
    return (
      <PanelRow
        onOpen={() => (done(), open(h))}
        mark={<Icon strokeWidth={1.75} aria-hidden />}
        note={effort ? effortDay(h.id) : specNumber(h.id)}
        title={effort ? h.title : `${h.id}\n${h.title}`}
      >
        {h.title}
      </PanelRow>
    );
  };
  const visited = recent.map((k) => byKey.get(k)).filter((h): h is Hit => !!h && h.key !== path);
  return (
    <Panel label="In hand">
      {(finding || !header.shown) && (
        <PanelFind
          ref={input}
          label="Find a spec, story, or effort"
          value={find}
          onFocus={() => setFinding(true)}
          onChange={(e) => setFind(e.target.value)}
          onKeyDown={(e) => e.key === "Escape" && (e.preventDefault(), done())}
          onSubmit={() => matches[0] && (done(), open(matches[0]))}
        />
      )}
      {query.error && (
        <PanelMessage tone="risk" onRetry={() => void query.refetch()}>
          Could not read the portfolio: {query.error.message}
        </PanelMessage>
      )}
      {!ctx && !query.error && (
        <div className="aep-wait" role="status">
          <PanelMessage>Reading what is in hand…</PanelMessage>
        </div>
      )}
      {ctx &&
        finding &&
        q &&
        (matches.length ? (
          <PanelSection title="Matches" count={matches.length}>
            {matches.map((h) => (
              <HitRow key={`${h.kind}:${h.key}`} h={h} />
            ))}
          </PanelSection>
        ) : (
          <PanelMessage>Nothing matches “{find.trim()}”.</PanelMessage>
        ))}
      {ctx &&
        finding &&
        !q &&
        (visited.length ? (
          <PanelSection title="Recent" count={visited.length}>
            {visited.map((h) => (
              <HitRow key={h.key} h={h} />
            ))}
          </PanelSection>
        ) : (
          <PanelMessage>Type an id, a title, or another name it goes by.</PanelMessage>
        ))}
      {ctx && !finding && (
        <>
          <InHand ctx={ctx} page={page} path={path} />
          {unread && (
            <PanelMessage title={live.read.git || live.read.gh || undefined}>{unread}</PanelMessage>
          )}
          <Settle ctx={ctx} page={page} />
        </>
      )}
    </Panel>
  );
}
