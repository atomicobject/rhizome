// Trace (hidden utility): one spec's or effort's chain on one page: its stories with their criteria and
// the efforts and pull requests behind them, the efforts themselves, and the code and tests that cite
// it. Opening a story shows its own route. Without a spec or effort in the address, it offers both.
import { useEffect } from "react";
import {
  Ask,
  Band,
  Empty,
  Leaf,
  LeafAction,
  Masthead,
  RecordLedger,
  Row,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { ArrowUpRight, FileCode2 } from "lucide-react";
import { deliveredWith, effortDate, liveEntry, storyState } from "./lib/model.mjs";
import { cap, listed } from "./lib/answers.mjs";
import { request } from "./lib/requests.mjs";
import { useDelivery, type Context, type Effort, type Story } from "./data.tsx";
import { STORY_TYPES } from "./evidence.tsx";
import { flightRows } from "./inflight.tsx";
import { EffortLeaf, ListedStory } from "./leaves.tsx";
import { PickList } from "./pick.tsx";
import { JumpLinks, recordColumns, useOpenPart } from "./record-parts.tsx";
import { StoryEfforts, storyDate } from "./stories.tsx";
import {
  EffortMark,
  Page,
  PrList,
  RecordLink,
  SpecMark,
  StoryBar,
  StoryMark,
  StoryName,
  VIEW,
  day,
  noteRef,
  plural,
  useOpenEffort,
  useOpenRecord,
  useOpenView,
  noticeOf,
} from "./parts.tsx";

type Criteria = {
  id: string;
  acceptanceCriteria?: { criteria?: { summary: string }[] | null } | null;
};
type CodePath = { path: string; title?: string | null; line?: number | null };
type Cited = { codeForNote?: { available: boolean; code: CodePath[]; tests: CodePath[] } } | null;
type Read = Record<string, Record<string, { stories?: Criteria[] | null } | null> | Cited | null>;

/** The specs one page reads code and criteria for; an effort rarely crosses more. */
const SPECS = 5;

/**
 * One aliased read per spec: its stories' criteria and the code that cites it. User stories are
 * aliased by spec type because the field is required in some types and optional in others.
 */
function traceQuery(n: number) {
  const vars = Array.from({ length: n }, (_, i) => `$r${i}: String!, $p${i}: String!`).join(", ");
  const parts = Array.from(
    { length: n },
    (_, i) =>
      `s${i}: node(ref: $r${i}) { ${STORY_TYPES.map((t) => `... on ${t} { ${t}: userStories { stories { id acceptanceCriteria { criteria { summary } } } } }`).join(" ")} }
    c${i}: code { codeForNote(path: $p${i}, first: 30) { available code { path title line } tests { path title line } } }`,
  );
  return `query AgenticEngineeringTrace(${vars}) {\n    ${parts.join("\n    ")}\n  }`;
}

/** The subject's specs and stories: a spec's own stories, or an effort's frozen ones. */
function subject(ctx: Context, path: string) {
  const spec = ctx.portfolio.specs.find((s) => s.path === path);
  if (spec)
    return {
      title: spec.title,
      id: spec.id,
      specs: [spec],
      stories: ctx.storiesBySpec.get(spec.id) ?? [],
      effort: null,
    };
  const effort = ctx.effortsByPath.get(path);
  if (!effort) return null;
  const stories = (effort.frozenStories ?? [])
    .map((id: string) => ctx.storiesById.get(id))
    .filter(Boolean) as Story[];
  const ids = new Set([...effort.governingSpecs, ...stories.map((s) => s.specId)]);
  return {
    title: effort.name,
    id: effort.id,
    specs: [...ids]
      .map((id) => ctx.specsById.get(id))
      .filter(Boolean) as Context["portfolio"]["specs"],
    stories,
    effort,
  };
}

/** Every pull request on an effort: its open one, the one it landed from, and the ones its note names. */
function prsOf(ctx: Context, e: Effort) {
  const live = liveEntry(e, ctx)?.ref.pr;
  const landed = ctx.history?.efforts?.[e.path]?.pr;
  return [
    ...new Set(
      [
        live && `#${live.number}`,
        landed && `#${landed}`,
        ...(e.pullRequests ?? []).map((n: string) => (String(n).startsWith("#") ? n : `#${n}`)),
        ...deliveredWith(e, ctx).pullRequests,
      ].filter((n): n is string => Boolean(n)),
    ),
  ];
}

const isTest = (path: string) => /(_test\.|\.test\.|\.spec\.|\/tests?\/)/.test(path);

function CodeLeaf({
  file,
  cites,
}: {
  file: CodePath;
  cites: { title: string; path: string; id: string }[];
}) {
  const openRecord = useOpenRecord();
  return (
    <Leaf
      kind={
        <>
          <CodeIcon /> {isTest(file.path) ? "Test" : "Code"}
        </>
      }
      title={file.path.split("/").pop()}
      sentence
      facts={[
        { label: "Path", value: <code>{file.path}</code> },
        { label: "Line", value: file.line },
        {
          label: "Cites",
          value: (
            <>
              {cites.map((c, i) => (
                <span key={c.id}>
                  {i > 0 && ", "}
                  <RecordLink path={c.path}>{c.title}</RecordLink>
                </span>
              ))}
            </>
          ),
        },
      ]}
      actions={
        <>
          <LeafAction icon={<ArrowUpRight />} shortcut="Enter" {...openRecord({ path: file.path })}>
            Open file
          </LeafAction>
          <Ask
            text={request({
              route: "status",
              ask: `Explain how ${file.path} meets what it cites.`,
              records: cites,
            })}
          />
        </>
      }
    />
  );
}
const CodeIcon = () => (
  <span className="aed-icon" aria-hidden="true">
    <FileCode2 size={15} strokeWidth={1.75} />
  </span>
);

function Chain({
  ctx,
  subj,
  path,
  notices,
}: {
  ctx: Context;
  subj: NonNullable<ReturnType<typeof subject>>;
  path: string;
  notices: string[];
}) {
  const params = useViewParams();
  const openTo = useOpenEffort();
  const openRecord = useOpenRecord();
  const specs = subj.specs.slice(0, SPECS);
  const read = useGraphQL<Read>(
    traceQuery(specs.length),
    Object.fromEntries(
      specs.flatMap((s, i) => [
        [`r${i}`, JSON.stringify(noteRef(s.path))],
        [`p${i}`, s.path],
      ]),
    ),
    { enabled: specs.length > 0, partial: true },
  );
  const { stories } = subj;
  const criteria = new Map<string, number>();
  const code = new Map<string, { file: CodePath; cites: typeof specs }>();
  let codeRead = true;
  specs.forEach((spec, i) => {
    const s = read.data?.[`s${i}`] as Record<string, { stories?: Criteria[] | null } | null> | null;
    for (const st of STORY_TYPES.flatMap((t) => s?.[t]?.stories ?? []))
      criteria.set(st.id.replace(/^\^/, ""), st.acceptanceCriteria?.criteria?.length ?? 0);
    const c = (read.data?.[`c${i}`] as Cited | undefined)?.codeForNote;
    if (!c?.available) codeRead = false;
    for (const file of [...(c?.code ?? []), ...(c?.tests ?? [])]) {
      const at = code.get(file.path) ?? { file, cites: [] };
      if (!at.cites.includes(spec)) at.cites.push(spec);
      code.set(file.path, at);
    }
  });
  const efforts = [
    ...new Map<string, Effort>(
      stories
        .flatMap((s) => ctx.frozenBy.get(s.id) ?? [])
        .concat(subj.effort ? [subj.effort] : [])
        .map((e) => [e.path, e]),
    ).values(),
  ];
  const prs = new Set<string>(efforts.flatMap((e) => prsOf(ctx, e)));
  const files = [...code.values()];
  const all = stories.reduce((n, s) => n + (criteria.get(s.id) ?? 0), 0);
  const selection = useOpenPart(
    [...stories.map((s) => s.id), ...efforts.map((e) => e.path), ...files.map((f) => f.file.path)],
    undefined,
    { story: typeof params.story === "string" ? params.story : undefined },
  );
  const effort = efforts.find((e) => e.path === selection.selected);
  const file = code.get(selection.selected ?? "");
  const groups = [...new Set<string>(stories.map((s) => s.specId))].map((id) => ({
    spec: ctx.specsById.get(id),
    stories: stories.filter((s) => s.specId === id),
  }));
  const counts = [
    plural(stories.length, "story", "stories"),
    read.data && all > 0 && plural(all, "criterion", "criteria"),
    plural(efforts.length, "effort"),
    prs.size > 0 && plural(prs.size, "pull request"),
    read.data && codeRead && (files.length ? plural(files.length, "code file") : "no code"),
  ].filter((x): x is string => Boolean(x));
  return (
    <RecordLedger
      masthead={
        <Masthead
          kind={
            <>
              {subj.effort ? (
                <EffortMark position={ctx.positions.get(path)} />
              ) : (
                <SpecMark spec={subj.specs[0]} />
              )}{" "}
              Traced from <code>{subj.id}</code>
            </>
          }
          title={<RecordLink path={path}>{subj.title}</RecordLink>}
        >
          <p>{cap(listed(counts))}.</p>
          {stories.length > 0 && (
            <StoryBar states={stories.map((s) => storyState(s, ctx).key)} legend />
          )}
        </Masthead>
      }
      label="The chain"
      what="the chain"
      partial={noticeOf(
        ...notices,
        ...(read.isError ? ["Criteria and code could not be read."] : []),
        ...(specs.length && read.data && !codeRead
          ? ["Code links were not read: code intelligence is not available for this repository."]
          : []),
        ...(subj.specs.length > SPECS
          ? [`Code is read for the first ${SPECS} of ${subj.specs.length} specs.`]
          : []),
      )}
      onRetry={read.isError ? () => void read.refetch() : undefined}
      columns={recordColumns(
        <JumpLinks
          selection={selection}
          to={[
            { label: "Stories", count: stories.length, id: stories[0]?.id },
            { label: "Efforts", count: efforts.length, id: efforts[0]?.path },
            { label: "Code and tests", count: files.length, id: files[0]?.file.path },
          ]}
        />,
      )}
      selection={selection}
      leaf={
        effort ? (
          <EffortLeaf ctx={ctx} effort={effort} />
        ) : file ? (
          <CodeLeaf file={file.file} cites={file.cites} />
        ) : (
          selection.selected && <ListedStory ctx={ctx} id={selection.selected} />
        )
      }
    >
      {groups.flatMap((g) => [
        <Band
          key={g.spec?.id ?? "stories"}
          record={Boolean(subj.effort && g.spec)}
          title={
            subj.effort && g.spec ? (
              <RecordLink path={g.spec.path}>{g.spec.title}</RecordLink>
            ) : (
              "Stories"
            )
          }
          count={g.stories.length}
        />,
        ...g.stories.map((s) => (
          <Row
            key={s.id}
            id={s.id}
            mark={<StoryMark state={storyState(s, ctx).key} />}
            title={<StoryName id={s.id} title={s.title} />}
            {...openRecord({ path: s.path, kind: g.spec?.kind, params: { story: s.id } })}
          >
            {storyDate(ctx, s.id) && <StoryEfforts ctx={ctx} id={s.id} />}
            {criteria.has(s.id) ? plural(criteria.get(s.id)!, "check") : null}
          </Row>
        )),
      ])}
      {efforts.length > 0 && <Band key="efforts" title="Efforts" count={efforts.length} />}
      {efforts.map((e) => {
        const entry = liveEntry(e, ctx);
        const numbers = prsOf(ctx, e);
        return (
          <Row
            key={e.path}
            id={e.path}
            title={e.name}
            mark={<EffortMark position={ctx.positions.get(e.path)} />}
            {...openTo({ effort: e, refName: entry?.ref.name, tip: entry?.ref.tip })}
          >
            {numbers.length ? <PrList prs={numbers} ctx={ctx} /> : "No pull request"}
            {day(effortDate(e, ctx).date)}
          </Row>
        );
      })}
      {files.length > 0 && <Band key="code" title="Code and tests" count={files.length} />}
      {files.map(({ file: f }) => (
        <Row
          key={f.path}
          id={f.path}
          title={f.path.split("/").pop()}
          mark={<CodeIcon />}
          {...openRecord({ path: f.path })}
        >
          <span title={f.path}>{f.path.split("/").slice(0, -1).join("/")}</span>
          {isTest(f.path) ? "Test" : null}
        </Row>
      ))}
      {!stories.length && !efforts.length && !files.length && (
        <Empty title="Nothing follows from it yet">
          It has no stories, no effort has worked on it, and no code or test cites it.
        </Empty>
      )}
    </RecordLedger>
  );
}

export default function Trace() {
  const params = useViewParams();
  const view = useOpenView();
  const path = typeof params.path === "string" ? params.path : "";
  const { ctx, query, notices, pending } = useDelivery({ live: true, history: true });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const subj = ctx && path ? subject(ctx, path) : null;
  if (ctx && subj)
    return (
      <Page pending={pending}>
        <Chain ctx={ctx} subj={subj} path={path} notices={notices} />
      </Page>
    );
  const flying = ctx ? flightRows(ctx).map((r) => r.effort) : [];
  const byDate = (a: Effort, b: Effort) =>
    String(effortDate(b, ctx).date ?? "").localeCompare(String(effortDate(a, ctx).date ?? ""));
  return (
    <Page title="Trace" pending={pending}>
      <PickList
        ctx={ctx}
        query={query}
        label="Records to trace"
        what="specs and efforts"
        partial={noticeOf(...(ctx && path ? [`No spec or effort is at ${path}.`] : []), ...notices)}
        head="Pick a spec or an effort to trace"
        bands={
          ctx
            ? [
                { title: "Efforts in flight", efforts: flying },
                {
                  title: "Specs",
                  specs: [...ctx.portfolio.specs].sort((a, b) =>
                    String(b.lastUpdated ?? "").localeCompare(String(a.lastUpdated ?? "")),
                  ),
                },
                {
                  title: "Landed efforts",
                  efforts: ctx.efforts.filter((e) => !flying.includes(e)).sort(byDate),
                },
              ]
            : []
        }
        open={(at) => view(VIEW.trace, { path: at })}
        empty="A trace starts from a spec or an effort. There are none here yet."
      />
    </Page>
  );
}
