// Trace (hidden utility): one spec's or effort's chain as hop columns, spec → story → criterion →
// effort → pull request → code. Each column shows at most CAP items and counts the rest. Focusing
// a story, from the `story` param or the keyboard, marks its route through the other columns.
import { useEffect, useState } from "react";
import {
  Section,
  sectionStatus,
  useGraphQL,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import { liveEntry, storyState } from "./lib/model.mjs";
import { ChartBox, useChart } from "./lib/chart.tsx";
import { useDelivery, type Context, type Effort, type Story } from "./data.tsx";
import {
  AreaHeader,
  EffortLink,
  Notices,
  Page,
  RecordLink,
  STANDALONE,
  VIEW,
  branchParams,
  StateMark,
  StoryLink,
  Twin,
  noteRef,
  plural,
} from "./parts.tsx";

const CAP = 12;
const STORY_TYPES = ["ProductSpec", "TechnicalSpec", "ExperienceSpec", "OperationsSpec"];

type Criteria = {
  id: string;
  acceptanceCriteria?: { criteria?: { summary: string }[] | null } | null;
};
type CodePath = { path: string; title?: string | null; line?: number | null };
type Read = Record<
  string,
  | Record<string, { stories?: Criteria[] | null } | null>
  | { available: boolean; code: CodePath[]; tests: CodePath[] }
  | null
>;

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

function effortsOf(ctx: Context, subj: NonNullable<ReturnType<typeof subject>>) {
  const all = subj.stories
    .flatMap((s) => ctx.frozenBy.get(s.id) ?? [])
    .concat(subj.effort ? [subj.effort] : []);
  return [...new Map<string, Effort>(all.map((e) => [e.path, e])).values()];
}

function prsOf(ctx: Context, e: Effort) {
  const live = liveEntry(e, ctx)?.ref.pr;
  const landed = ctx.history?.efforts?.[e.path]?.pr;
  const all = [
    live ? `#${live.number}` : null,
    landed ? `#${landed}` : null,
    ...(e.pullRequests ?? []).map((n: string) => (String(n).startsWith("#") ? n : `#${n}`)),
  ];
  return [...new Set(all.filter(Boolean) as string[])].map((n) => ({
    n,
    url: live && n === `#${live.number}` ? live.url : null,
  }));
}

export default function Trace() {
  const params = useViewParams();
  const nav = usePageNavigation();
  const path = typeof params.path === "string" ? params.path : "";
  const { ctx, query, notices } = useDelivery({ live: true, history: true });
  const subj = ctx && path ? subject(ctx, path) : null;
  const specs = subj?.specs.slice(0, 5) ?? [];
  const vars = Object.fromEntries(
    specs.flatMap((s, i) => [
      [`r${i}`, JSON.stringify(noteRef(s.path))],
      [`p${i}`, s.path],
    ]),
  );
  const read = useGraphQL<Read>(traceQuery(specs.length), vars, {
    enabled: specs.length > 0,
    partial: true,
  });
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx && (read.data || !specs.length)) markReady();
  }, [ctx, read.data, specs.length, markReady]);
  const [hover, setHover] = useState<string | null>(null);
  const efforts = ctx && subj ? effortsOf(ctx, subj) : [];
  const shownStories = subj?.stories.slice(0, CAP) ?? [];
  const shownEfforts = efforts.slice(0, CAP);
  // Keyboard order: stories, then efforts; the marks that carry a route.
  const chart = useChart(shownStories.length + shownEfforts.length);
  const keyed =
    chart.hot !== null && chart.hot < shownStories.length ? shownStories[chart.hot].id : null;
  const focus = hover ?? keyed ?? (typeof params.story === "string" ? params.story : null);

  if (!ctx || !subj)
    return (
      <Page>
        <AreaHeader title="Trace" />
        <Section
          title="Trace"
          status={sectionStatus(query)}
          what="the chain"
          empty={ctx ? `No spec or effort at ${path || "(no path given)"}.` : undefined}
        >
          {() => null}
        </Section>
      </Page>
    );

  const criteria = new Map<string, string[]>();
  const code: CodePath[] = [];
  let codeRead = true;
  specs.forEach((_, i) => {
    const s = read.data?.[`s${i}`] as Record<string, { stories?: Criteria[] | null } | null> | null;
    const stories = STORY_TYPES.flatMap((t) => s?.[t]?.stories ?? []);
    for (const st of stories)
      criteria.set(
        st.id.replace(/^\^/, ""),
        (st.acceptanceCriteria?.criteria ?? []).map((c) => c.summary),
      );
    const c = (
      read.data?.[`c${i}`] as {
        codeForNote?: { available: boolean; code: CodePath[]; tests: CodePath[] };
      } | null
    )?.codeForNote;
    if (!c?.available) codeRead = false;
    for (const p of [...(c?.code ?? []), ...(c?.tests ?? [])])
      if (!code.some((x) => x.path === p.path)) code.push(p);
  });
  const stories = subj.stories;
  const storyEfforts = (id: string) => (ctx.frozenBy.get(id) ?? []).map((e) => e.path);
  const lit = focus ? new Set(storyEfforts(focus)) : null;
  const prs = efforts.flatMap((e) => prsOf(ctx, e).map((p) => ({ ...p, effort: e.path })));
  const crit = stories.flatMap((s) =>
    (criteria.get(s.id) ?? []).map((text, i) => ({ story: s.id, text, key: `${s.id}-${i}` })),
  );
  const columns = [
    { title: "Spec", total: subj.specs.length },
    { title: "Stories", total: stories.length },
    { title: "Criteria", total: crit.length },
    { title: "Efforts", total: efforts.length },
    { title: "Pull requests", total: prs.length },
    { title: "Code and tests", total: code.length },
  ];
  const more = (n: number) => (n > CAP ? <li className="aed-faint">and {n - CAP} more</li> : null);
  const spec0 = subj.specs[0];
  return (
    <Page>
      <AreaHeader title={`Trace: ${subj.id}`} record>
        {subj.title}: {plural(stories.length, "story", "stories")},{" "}
        {plural(crit.length, "criterion", "criteria")}, {plural(efforts.length, "effort")},{" "}
        {plural(prs.length, "pull request")}, and {plural(code.length, "code file")}.
      </AreaHeader>
      <Notices
        items={[
          ...notices,
          ...(specs.length && read.data && !codeRead
            ? ["Code links not read: code intelligence is not available for this repository."]
            : []),
        ]}
      />
      <ChartBox chart={chart} label="Trace columns">
        <div
          className="aed-trace"
          data-tracing={focus ? "" : undefined}
          onMouseLeave={() => setHover(null)}
        >
          <section className="aed-hop" aria-label="Spec">
            <h2>Spec {columns[0].total}</h2>
            <ul>
              {subj.specs.map((s) => (
                <li key={s.id}>
                  <RecordLink path={s.path}>{s.title}</RecordLink>{" "}
                  <span className="aed-id">{s.id}</span>
                </li>
              ))}
            </ul>
          </section>
          <section className="aed-hop" aria-label="Stories">
            <h2>Stories {columns[1].total}</h2>
            <ul>
              {shownStories.map((s, i) => {
                const state = storyState(s, ctx);
                return (
                  <li
                    key={s.id}
                    data-focus={focus === s.id ? "" : undefined}
                    onMouseEnter={() => setHover(s.id)}
                  >
                    <span
                      {...chart.item(i, `${s.id} ${s.title}: ${state.label}`, () =>
                        nav.setViewParams({ story: s.id }),
                      )}
                    >
                      <StateMark state={state.key} label="" />
                    </span>{" "}
                    <StoryLink
                      story={{ id: s.id, path: s.path }}
                      specKind={ctx.specsById.get(s.specId)?.kind}
                      className="aed-title"
                    >
                      {s.title}
                    </StoryLink>
                  </li>
                );
              })}
              {more(stories.length)}
            </ul>
          </section>
          <section className="aed-hop" aria-label="Criteria">
            <h2>Criteria {columns[2].total}</h2>
            <ul>
              {(focus ? crit.filter((c) => c.story === focus) : crit).slice(0, CAP).map((c) => (
                <li key={c.key} data-focus={focus === c.story ? "" : undefined}>
                  <span className="aed-id">{c.story.split("-").pop()}</span>{" "}
                  <span className="aed-clamp">{c.text}</span>
                </li>
              ))}
              {more(focus ? crit.filter((c) => c.story === focus).length : crit.length)}
              {!read.data && specs.length > 0 && <li className="aed-muted">Reading criteria…</li>}
            </ul>
          </section>
          <section className="aed-hop" aria-label="Efforts">
            <h2>Efforts {columns[3].total}</h2>
            <ul>
              {shownEfforts.map((e, i) => {
                // A branch-only effort is not indexed; it opens from the branch it was read on.
                const entry = e.onDefault ? null : liveEntry(e, ctx);
                return (
                  <li key={e.path} data-focus={lit?.has(e.path) ? "" : undefined}>
                    <span
                      {...chart.item(
                        shownStories.length + i,
                        `${e.id} ${e.name}: ${ctx.positions.get(e.path)?.label}`,
                        () =>
                          entry
                            ? nav.openView(
                                VIEW.branch,
                                STANDALONE,
                                branchParams(e.path, entry.ref.name, entry.ref.tip),
                              )
                            : nav.openNode(noteRef(e.path)),
                      )}
                    >
                      <EffortLink effort={e} refName={entry?.ref.name} tip={entry?.ref.tip}>
                        {e.name}
                      </EffortLink>
                    </span>{" "}
                    <span className="aed-faint">{ctx.positions.get(e.path)?.label}</span>
                  </li>
                );
              })}
              {more(efforts.length)}
              {!efforts.length && (
                <li className="aed-muted">No effort has frozen these stories.</li>
              )}
            </ul>
          </section>
          <section className="aed-hop" aria-label="Pull requests">
            <h2>Pull requests {columns[4].total}</h2>
            <ul>
              {prs.slice(0, CAP).map((p) => (
                <li key={`${p.effort}-${p.n}`} data-focus={lit?.has(p.effort) ? "" : undefined}>
                  {p.url ? (
                    <a className="aed-pl" href={p.url} target="_blank" rel="noreferrer">
                      {p.n}
                    </a>
                  ) : (
                    <span className="aed-num">{p.n}</span>
                  )}{" "}
                  <span className="aed-faint">{ctx.effortsByPath.get(p.effort)?.id}</span>
                </li>
              ))}
              {more(prs.length)}
              {!prs.length && (
                <li className="aed-muted">
                  {efforts.length
                    ? "No effort here records a pull request yet."
                    : "None without an effort."}
                </li>
              )}
            </ul>
          </section>
          <section className="aed-hop" aria-label="Code and tests">
            <h2>Code and tests {columns[5].total}</h2>
            <ul>
              {code.slice(0, CAP).map((c) => (
                <li key={c.path}>
                  <RecordLink path={c.path} className="aed-pl">
                    {c.path.split("/").pop()}
                  </RecordLink>
                  <span className="aed-sub aed-id">{c.path}</span>
                </li>
              ))}
              {more(code.length)}
              {!code.length && (
                <li className="aed-muted">No code or test cites {spec0 ? spec0.id : "it"}.</li>
              )}
            </ul>
          </section>
        </div>
      </ChartBox>
      <p className="aed-cap">
        Each column is one hop from {spec0 ? spec0.id : "the subject"}: its stories with their
        derived state, their acceptance criteria, the efforts that froze them, those efforts' pull
        requests, and code or tests that cite the spec. Hover or focus a story to mark its route;
        Enter pins it.
      </p>
      <Twin>
        <table className="aed-table">
          <thead>
            <tr>
              <th>Story</th>
              <th>State</th>
              <th>Criteria</th>
              <th>Efforts</th>
              <th>Pull requests</th>
            </tr>
          </thead>
          <tbody>
            {stories.map((s) => {
              const es = ctx.frozenBy.get(s.id) ?? [];
              return (
                <tr key={s.id}>
                  <td data-label="Story">
                    {s.id} {s.title}
                  </td>
                  <td data-label="State">{storyState(s, ctx).label}</td>
                  <td data-label="Criteria" className="aed-num">
                    {criteria.get(s.id)?.length ?? "—"}
                  </td>
                  <td data-label="Efforts">{es.map((e) => e.id).join(", ") || "none"}</td>
                  <td data-label="Pull requests">
                    {es.flatMap((e) => prsOf(ctx, e).map((p) => p.n)).join(", ") || "none"}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </Twin>
    </Page>
  );
}
