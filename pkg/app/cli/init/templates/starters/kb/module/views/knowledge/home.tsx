// Decision check: look up a decision by name or topic and see what it replaced; with nothing
// looked up, the project's most pressing risks and why each is here, the open questions and gaps,
// what people owe, and the workflows and components to start from. Counts come from the functions
// the linked pages use, so they agree.
import { Fragment, useEffect, useMemo, useState } from "react";
import type { ReactNode } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Flag,
  Leaf,
  LeafItem,
  Ledger,
  Mark,
  Row,
  Section,
  sectionStatus,
  useLedgerSelection,
  useMarkReady,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight, ListChecks } from "lucide-react";
import { useStanding } from "./decisions.tsx";
import { tensionItems } from "./decisions-tensions.tsx";
import { openQuestion } from "./lib/decisions.ts";
import { byOwed, isOpen, orgShort, owedLabel, sidesOf } from "./lib/follow-ups.ts";
import { plural, sentence, severity } from "./lib/labels.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import type { NativeModelSnapshotResult } from "./lib/modeling.ts";
import {
  idOf,
  lookup,
  nameOf,
  openRisksFor,
  ruleGaps,
  stepsHandledBy,
  workflowScope,
  workflowsOf,
} from "./lib/records.ts";
import { Gathered, PickAction } from "./asks.tsx";
import { ChatTray } from "./chat-action.tsx";
import { REQUESTS, useFollowUps } from "./follow-ups.tsx";
import { isDecision, useFoundDecisions } from "./home-decisions.tsx";
import type { Listing } from "./home-decisions.tsx";
import { useHomeHeader } from "./home-header.ts";
import { WHY, failing, needsOf, tally } from "./home-needs.ts";
import type { Need } from "./home-needs.ts";
import { LeafLinks, PageAction, PageLink } from "./leaves.tsx";
import { ModelLeaf, RecordName } from "./model-leaf.tsx";
import { FollowUpMark, Owed, RecordMark, kindOfRecord, listed } from "./model-record.tsx";
import type { Named } from "./model-record.tsx";
import { useFreshnessNote } from "./parts.tsx";
import { Find, PageHead, Pick, Rule, Tools } from "./sheet.tsx";
import { incompleteNote, useSite } from "./site/data.tsx";

const LIST_MAX = 8;
const KEY_COMPONENTS = 4;

/** One line of the list: a record, or a list elsewhere with what is at the top of it. */
type Line = {
  id: string;
  mark: ReactNode;
  title: ReactNode;
  detail?: ReactNode;
  kind?: ReactNode;
  state?: ReactNode;
  record?: Named;
  need?: Need;
  leaf: () => ReactNode;
};
type Group = { id: string; title: string; lines: Line[]; quiet?: boolean };

const chat = (n: Need) => ({
  id: n.id,
  title: n.title,
  task: n.task.label,
  prompt: n.task.prompt,
});
const risks = (n: number) => (n ? plural(n, "open risk") : "");

const PAGES = {
  "kb.decisions": "Decisions",
  "kb.review": "Curation",
  "kb.delivery": "Definition & delivery",
};

/** A list kept on another page: what is at the top of it, and the way to it. */
function ListLeaf({
  title,
  about,
  count,
  view,
  params,
  ask,
  children,
}: {
  title: string;
  about: string;
  count: number;
  view: keyof typeof PAGES;
  params?: Record<string, string>;
  ask?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Leaf
      kind={PAGES[view]}
      aside={count.toLocaleString("en-US")}
      title={title}
      lead={about}
      actions={
        <>
          <PageAction view={view} params={params} icon={<ArrowUpRight />} shortcut="Enter">
            Open in {PAGES[view]}
          </PageAction>
          {ask}
        </>
      }
    >
      <Section title={count > LIST_MAX ? "The first of them" : "What is on it"}>
        {children}
        {count > LIST_MAX && (
          <p>
            <PageLink view={view} params={params}>
              and {count - LIST_MAX} more
            </PageLink>
          </p>
        )}
      </Section>
    </Leaf>
  );
}

function useGroups(native: NativeModelSnapshotResult): Group[] {
  const { site } = useSite();
  const standing = useStanding().data;
  const { list, today } = useFollowUps();
  const needs = useMemo(() => needsOf(native), [native]);
  const open = useMemo(
    () =>
      standing && {
        tensions: tensionItems(standing, native).open,
        // One Open questions row per question claim, so the open rows are the open claims.
        questions: standing.claims.filter(openQuestion),
      },
    [standing, native],
  );
  const gaps = ruleGaps(native);
  const owed = (list ?? []).filter(isOpen).sort(byOwed(today));
  const workflows = workflowsOf(native);
  const components = useMemo(
    () =>
      (native.systemMap?.components ?? [])
        .map((c) => ({
          c,
          steps: stepsHandledBy(native, c.id).reduce((n, g) => n + g.steps.length, 0),
          risks: openRisksFor(native, c.id).length,
        }))
        .filter((x) => x.steps + x.risks > 0)
        .sort((a, b) => b.steps + b.risks - (a.steps + a.risks) || a.c.name.localeCompare(b.c.name))
        .slice(0, KEY_COMPONENTS),
    [native],
  );

  const needLine = (n: Need): Line => ({
    id: n.id,
    mark: <RecordMark snap={native} record={n.record} />,
    title: n.title,
    detail: n.reason,
    kind: sentence(n.kind),
    state: severity(n.severity).word,
    record: n.record,
    need: n,
    leaf: () => (
      <ModelLeaf
        snap={native}
        record={n.record}
        facts={[{ label: "Why it is here", value: n.reason }]}
        tasks={[n.task]}
        pick
      />
    ),
  });
  const recordLine = (record: Named, state: string, detail?: string): Line => ({
    id: idOf(record),
    mark: <RecordMark snap={native} record={record} />,
    title: nameOf(record),
    detail,
    kind: kindOfRecord(native, record),
    state,
    record,
    leaf: () => <ModelLeaf snap={native} record={record} />,
  });
  const work = (
    id: string,
    title: string,
    about: string,
    count: number,
    to: { view: keyof typeof PAGES; params?: Record<string, string> },
    items: ReactNode,
  ): Line[] =>
    count
      ? [
          {
            id: `list:${id}`,
            mark: <Mark kind="decision" fill="ring" label="Open" />,
            title,
            detail: about,
            state: `${count.toLocaleString("en-US")} open`,
            leaf: () => (
              <ListLeaf title={title} about={`${about}.`} count={count} {...to}>
                {items}
              </ListLeaf>
            ),
          },
        ]
      : [];

  const sides = sidesOf(owed, today);
  const late = sides.filter((s) => s.overdue).length;
  const groups: Group[] = [
    {
      id: "failing",
      title: "Linked to failing checks",
      lines: needs.filter(failing).map(needLine),
    },
    {
      id: "risks",
      title: needs.some(failing) ? "Other severe risks" : "Severe risks",
      lines: needs.filter((n) => !failing(n)).map(needLine),
    },
    {
      id: "open",
      title: "Open questions and gaps",
      lines: [
        ...work(
          "questions",
          "Open questions",
          "What still needs an answer",
          open?.questions.length ?? 0,
          { view: "kb.decisions", params: { tab: "questions" } },
          site && open && (
            <LeafLinks site={site} paths={open.questions.slice(0, LIST_MAX).map((q) => q.path)} />
          ),
        ),
        ...work(
          "tensions",
          "Tensions",
          "Where claims pull against each other",
          open?.tensions.length ?? 0,
          { view: "kb.decisions" },
          <ul>
            {open?.tensions.slice(0, LIST_MAX).map((t) => (
              <LeafItem
                key={t.key}
                mark={<Mark kind="decision" fill="ring" label="Open" />}
                note={sentence(t.nativeClaim?.severity)}
              >
                <PageLink view="kb.decisions" params={{ item: t.key }}>
                  {t.title}
                </PageLink>
              </LeafItem>
            ))}
          </ul>,
        ),
        ...work(
          "gaps",
          "Rule gaps",
          "Rules that something should enforce or check, and nothing does",
          gaps.length,
          { view: "kb.review", params: { tab: "coverage" } },
          <ul>
            {gaps.slice(0, LIST_MAX).map((g) => (
              <LeafItem
                key={idOf(g.rule)}
                mark={<RecordMark snap={native} record={g.rule} />}
                note={severity(g.rule.severity).word}
              >
                <RecordName record={g.rule} />
              </LeafItem>
            ))}
          </ul>,
        ),
      ],
    },
    {
      id: "owed",
      title: "Follow-ups owed",
      lines: sides.map((s): Line => {
        const mine = owed.filter((f) => f.owners.some((o) => o.orgId === s.id));
        const next = mine.at(0);
        const params = { tab: "followups", owner: `org:${s.id}` };
        const state = s.overdue
          ? `${s.overdue} overdue`
          : s.week
            ? `${s.week} due this week`
            : "None due this week";
        return {
          id: `owes:${s.id}`,
          mark: <Mark kind="commitment" fill="ring" label="Open" />,
          title: `${orgShort(s.name)} owes ${s.open}`,
          detail:
            next &&
            `Next: ${next.headline}, ${lowerFirst(owedLabel(next, today).text.replace(" · ", ", "))}`,
          state:
            s.overdue && (sides.length === 1 || late < sides.length) ? (
              <Flag tone="risk" label="Its date has passed">
                {state}
              </Flag>
            ) : (
              state
            ),
          leaf: () => (
            <ListLeaf
              title={`${s.name} owes ${s.open}`}
              about={
                s.overdue ? `${state}${s.week ? `, ${s.week} due this week` : ""}.` : `${state}.`
              }
              count={s.open}
              view="kb.delivery"
              params={params}
              ask={
                <Ask
                  text={REQUESTS.sweep(mine, today)}
                  label="Check what is done"
                  icon={<ListChecks />}
                />
              }
            >
              <ul>
                {mine.slice(0, LIST_MAX).map((f) => (
                  <LeafItem
                    key={f.id}
                    mark={<FollowUpMark f={f} />}
                    detail={
                      <>
                        {listed(f.owners.map((o) => o.name))}. <Owed f={f} today={today} />
                      </>
                    }
                  >
                    <RecordName
                      record={
                        lookup(native, f.id) ??
                        ({ kbId: f.id, headline: f.headline, ref: f.ref } as Named)
                      }
                    />
                  </LeafItem>
                ))}
              </ul>
            </ListLeaf>
          ),
        };
      }),
    },
    {
      id: "start",
      title: "Start here",
      lines: [
        ...workflows.map((wf) =>
          recordLine(
            wf.item as Named,
            risks(openRisksFor(native, workflowScope(wf)).length),
            wf.steps.length ? plural(wf.steps.length, "step") : undefined,
          ),
        ),
        ...components.map(({ c, steps, risks: n }) =>
          recordLine(
            c.item as Named,
            risks(n),
            steps ? `Handles ${plural(steps, "step")}` : undefined,
          ),
        ),
      ],
    },
  ];
  // A record that is a risk above is not listed again as a place to start.
  const seen = new Set<string>();
  return groups
    .map((g) => ({
      ...g,
      lines: g.lines.filter((l) => !seen.has(l.id) && !!seen.add(l.id)),
    }))
    .filter((g) => g.lines.length);
}
const lowerFirst = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);

/** The page's list while nothing is looked up. */
function useWhatNeedsALook(native: NativeModelSnapshotResult): Listing {
  const [why, setWhy] = useState(false);
  const { site } = useSite();
  const freshness = useFreshnessNote();
  const groups = useGroups(native);
  const lines = groups.flatMap((g) => g.lines);
  const needs = lines.flatMap((l) => l.need ?? []);
  const bad = needs.filter(failing).length;
  const decisions = site?.assertions.filter(isDecision).length ?? 0;
  // The first row is read as soon as there is one, so the list waits for the model's risks: what
  // people owe arrives sooner and stands lower.
  const settled = !native.loading;
  return {
    label: "What needs a look",
    what: "the model",
    ids: settled ? lines.map((l) => l.id) : [],
    status: sectionStatus(native.query),
    partial:
      [site && incompleteNote(site), native.truncated && incompleteNote(native), freshness]
        .filter(Boolean)
        .join(" ") || undefined,
    columns: [
      { label: "What needs a look" },
      { label: "Kind", width: "124px", narrow: "hide" },
      { label: "State", width: "132px" },
    ],
    leafOf: (id) => lines.find((l) => l.id === id)?.leaf(),
    answer: (
      <>
        {needs.length > 0 && (
          <Answer
            mark={
              <Mark
                kind="outcome"
                fill={bad ? "solid" : "ring"}
                color={bad ? "var(--accent-ink)" : undefined}
                label="Risks"
              />
            }
            verdict={`${listed(tally(needs))} ${needs.length === 1 ? "needs" : "need"} a look.`}
            after={
              bad
                ? bad === needs.length
                  ? `${bad === 1 ? "It relates" : "All relate"} to a failing check.`
                  : `${bad} ${bad === 1 ? "relates" : "relate"} to a failing check.`
                : undefined
            }
            action={
              <button
                type="button"
                className="ak-clear"
                aria-expanded={why}
                onClick={() => setWhy(!why)}
              >
                Why {needs.length === 1 ? "this one" : `these ${needs.length}`}?
              </button>
            }
          />
        )}
        {why && <Rule>{WHY}</Rule>}
      </>
    ),
    foot: site && site.assertions.length > 0 && (
      <span>
        Browse{" "}
        {decisions > 0 && (
          <>
            <PageLink view="kb.assertions" params={{ assertionKind: "decision" }}>
              {plural(decisions, "decision")}
            </PageLink>
            ,{" "}
          </>
        )}
        <PageLink view="kb.assertions">{plural(site.assertions.length, "claim")}</PageLink>,{" "}
        <PageLink view="kb.overview">{plural(site.concepts.length, "topic")}</PageLink>,{" "}
        <PageLink view="kb.overview" params={{ tab: "sources" }}>
          {plural(site.dated.length, "dated source")}
        </PageLink>{" "}
        or the{" "}
        <PageLink view="kb.decisions" params={{ tab: "log" }}>
          decision log
        </PageLink>
        , or <PageLink view="kb.trace">trace a claim</PageLink>.
      </span>
    ),
    children: (
      <>
        {groups.map((g) => (
          <Fragment key={g.id}>
            <Band title={g.title} count={g.lines.length} />
            {g.lines.map((l) => (
              <Row
                key={l.id}
                id={l.id}
                node={l.record?.ref?.kind ? (l.record.ref as ViewNodeRef) : undefined}
                mark={l.mark}
                title={
                  l.need ? (
                    <>
                      {l.title} <Gathered id={l.id} />
                    </>
                  ) : (
                    l.title
                  )
                }
                wrap
                detail={l.detail}
                actions={l.need && <PickAction item={chat(l.need)} />}
              >
                {l.kind}
                {l.state}
              </Row>
            ))}
          </Fragment>
        ))}
        {!lines.length && (
          <Empty title="Nothing needs a look yet">
            Severe risks, open questions, rule gaps and what people owe show here as the knowledge
            base records them.
          </Empty>
        )}
      </>
    ),
  };
}

export default function Home() {
  const native = useNativeModelSnapshot(),
    { site } = useSite(),
    params = useViewParams(),
    { setViewParams } = usePageNavigation(),
    markReady = useMarkReady(),
    { searchRef, about, ...head } = useHomeHeader<HTMLInputElement>();
  // Ready as soon as the model read settles: the risks and the places to start draw from it alone.
  useEffect(() => {
    if (!native.loading) markReady();
  }, [native.loading, markReady]);
  const find = typeof params.find === "string" ? params.find.trim() : "";
  const concept = typeof params.concept === "string" ? params.concept : "";
  const topics = useMemo(
    () =>
      (site?.concepts ?? [])
        .map((c) => ({ value: c.path, label: c.name || c.title }))
        .sort((a, b) => a.label.localeCompare(b.label)),
    [site],
  );
  // One Ledger for both lists, so the search field keeps its focus when a search begins.
  const found = useFoundDecisions(find, concept);
  const needs = useWhatNeedsALook(native);
  const { ids, leafOf, answer, ...list } = find || concept ? found : needs;
  const selection = useLedgerSelection({ ids, param: "item" });
  return (
    <main className="ak-sheet">
      <PageHead
        title="Decision check"
        about={about ?? "The position held now, what it replaced, and what needs a look."}
        {...head}
      />
      <Ledger
        {...list}
        selection={selection}
        answer={
          <>
            <Fragment key="answer">{answer}</Fragment>
            <Tools key="tools">
              <Find
                ref={searchRef}
                label="Find a decision by name"
                placeholder="Find a decision by name"
                value={find}
                onChange={(v) => setViewParams({ find: v.trim() || null, item: null })}
              />
              <Pick
                label="Topic"
                all="All topics"
                clear="the topic"
                value={concept}
                options={topics}
                onChange={(v) => setViewParams({ concept: v, item: null })}
              />
            </Tools>
          </>
        }
        leaf={
          selection.selected && (
            <Fragment key={selection.selected}>{leafOf(selection.selected)}</Fragment>
          )
        }
      />
      <ChatTray />
    </main>
  );
}
