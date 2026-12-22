// One tension or conflict on its leaf: the claims on each side, who decides,
// what rests on it, and the requests that prepare and record the call.
import { Leaf, LeafAction, LeafItem, Mark, Section } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { REQUESTS } from "./lib/decision-requests.ts";
import { answerers, callsFor, sidesOf } from "./lib/decisions.ts";
import type { Conflict } from "./lib/decisions.ts";
import { listed } from "./lib/labels.ts";
import type { Data } from "./decisions.tsx";
import { ClaimItem, Linked, conflictState, uniq } from "./decisions-parts.tsx";
import { CallItem, ClaimName, GateItem } from "./names.tsx";
import { Options } from "./scope-call.tsx";
import type { Shared } from "./decisions-parts.tsx";
import type { Item } from "./decisions-tensions.tsx";
import { MoreTasks, Tasks } from "./asks.tsx";
import type { Task } from "./asks.tsx";
import { DateValue } from "./parts.tsx";

/** The question claims a tension is asked as, their model questions, and who the text names as
 * deciding. */
export function briefParts(d: Data, item: Item, expand: (name: string) => string) {
  const questions = item.slugs.flatMap((s) => {
    const c = d.claimOf(s);
    return c?.kind === "question" ? [c] : [];
  });
  const asked = questions.map((q) => q.slug);
  const modelQuestions = d.questions.filter((q) => asked.includes(q.slug));
  const who = uniq(
    answerers(
      [item.tension?.text, ...questions.map((q) => q.text), ...modelQuestions.map((q) => q.note)]
        .filter(Boolean)
        .join("\n"),
    ).map(expand),
  );
  return { questions, asked, modelQuestions, who };
}

/** What an item is, in one word. */
export const kindWord = (i: Item) => (i.tension ? "Tension" : "Conflict");

/** The next steps an open item offers, as task and request; the first is the item's default. */
function nextActions(k: Shared, item: Item): Task[] {
  const { d } = k;
  const openConflicts = item.conflicts.filter((c) => c.open);
  if (item.conflicts.length > 0 && !openConflicts.length) return [];
  const { asked, who } = briefParts(d, item, k.expand);
  const calls = callsFor(
    d.calls,
    asked,
    item.conflicts.map((c) => c.id),
  );
  const claims = item.slugs.map(d.claimOf);
  const ask = item.conflicts.length || calls.length || who.length;
  return [
    ask
      ? {
          label: "Prepare the ask",
          prompt: REQUESTS.prepareAsk({
            title: item.title,
            who,
            conflicts: openConflicts.map((c) => c.id),
            claims,
            calls,
            product: k.product,
          }),
        }
      : {
          label: "Draft a brief",
          prompt: REQUESTS.tensionBrief({ title: item.title, claims, product: k.product }),
        },
    ...(openConflicts.length
      ? [
          {
            label: "Record resolution",
            prompt: REQUESTS.recordResolution(openConflicts, d.claimOf),
          },
        ]
      : []),
  ];
}

/** One conflict's registry entry, as the leaf's facts. */
const conflictFacts = (k: Shared, c: Conflict) => [
  { label: "Found", value: c.fields.Detected && <DateValue value={c.fields.Detected} short /> },
  {
    label: "Stands",
    value: !c.open && c.fields.Winner && <ClaimName k={k} slug={c.fields.Winner} />,
  },
  { label: c.open ? "Still open because" : "Rule", value: c.fields.Rule },
  {
    label: "Resolution",
    value: c.fields.Resolution && <Linked k={k} text={c.fields.Resolution} />,
  },
];

export function TensionLeaf({ k, item }: { k: Shared; item: Item }) {
  const { d } = k;
  const { questions, asked, modelQuestions, who } = briefParts(d, item, k.expand);
  const calls = callsFor(
    d.calls,
    asked,
    item.conflicts.map((c) => c.id),
  );
  const settled = item.conflicts.length > 0 && !item.conflicts.some((c) => c.open);
  const inPairs = new Set(item.conflicts.flatMap((c) => c.pair));
  const asQuestion = new Set(questions.map((q) => q.path));
  const also = item.slugs.filter((s) => !inPairs.has(s) && !asQuestion.has(s));
  const gates = uniq([
    ...modelQuestions.flatMap((q) => q.gates),
    ...calls.flatMap((s) => s.touches),
  ]);
  const dependents = item.conflicts.flatMap((c) => c.dependents);
  const [entry] = item.conflicts;
  return (
    <Leaf
      kind={
        <>
          <Mark
            kind="decision"
            fill={settled ? "done" : "ring"}
            label={settled ? "Settled" : "Open"}
          />{" "}
          {kindWord(item)}
          {item.conflicts.map((c) => (
            <code key={c.id} className="ak-key">
              {c.id}
            </code>
          ))}
        </>
      }
      aside={listed(uniq(item.conflicts.map(conflictState)))}
      title={item.title}
      sentence
      lead={item.tension && item.sub && <Linked k={k} text={item.sub} />}
      facts={[
        {
          label: "Who decides",
          value: !settled && (
            <>
              {who.length ? listed(who) : <span className="ak-none">Nobody is named</span>}
              {who.length > 0 && <span className="ak-none"> (read from the question’s words)</span>}
            </>
          ),
        },
        {
          label: "Asked as",
          value: questions.length > 0 && (
            <ul>
              {questions.map((q) => (
                <LeafItem key={q.path}>
                  <ClaimName k={k} slug={q.path} />
                </LeafItem>
              ))}
            </ul>
          ),
        },
        ...item.conflicts.flatMap((c) => conflictFacts(k, c)),
      ]}
      actions={
        <>
          {entry?.ref != null && (
            <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={entry.ref as ViewNodeRef}>
              Open
            </LeafAction>
          )}
          <Tasks tasks={nextActions(k, item)} />
        </>
      }
    >
      {sidesOf(item.conflicts).map((s) => (
        <Section key={s.key} title="The two sides">
          <ul>
            {[...s.left, ...s.right].map((c) => (
              <ClaimItem key={c.slug} k={k} slug={c.slug} note={c.tag} />
            ))}
          </ul>
        </Section>
      ))}
      {also.length > 0 && (
        <Section
          title={item.conflicts.length ? "Also bears on it" : "Claims on it"}
          count={also.length}
        >
          <ul>
            {also.map((s) => (
              <ClaimItem key={s} k={k} slug={s} />
            ))}
          </ul>
        </Section>
      )}
      {!settled && !calls.length && (
        <Section title="Options" empty="No scope call offers options for this yet." />
      )}
      {!settled &&
        calls.map((s) => (
          <Section key={s.id} title="Options" count={s.options.length || undefined}>
            <ul>
              <CallItem call={s} />
            </ul>
            <Options call={s} />
          </Section>
        ))}
      {!settled && (
        <Section
          title="What rests on it"
          count={dependents.length + gates.length || undefined}
          empty={
            dependents.length + gates.length ? undefined : "Nothing is recorded as waiting on this."
          }
        >
          <ul>
            {dependents.map((x) => (
              <LeafItem
                key={`${x.slug}>${x.on}`}
                detail={
                  <>
                    {x.kind === "artifact" ? "Cites" : "Rests on"} <ClaimName k={k} slug={x.on} />
                  </>
                }
              >
                <ClaimName k={k} slug={x.slug} />
              </LeafItem>
            ))}
            {gates.map((g) => (
              <GateItem key={g} k={k} gate={g} />
            ))}
          </ul>
        </Section>
      )}
      <MoreTasks tasks={nextActions(k, item)} />
    </Leaf>
  );
}
