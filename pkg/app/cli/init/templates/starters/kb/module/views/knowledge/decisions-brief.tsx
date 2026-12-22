// One tension, conflict, risk or opportunity on its leaf: the claims on each side, who decides,
// what rests on it, and the requests that prepare and record the call.
import { Leaf, LeafAction, LeafItem, Mark, Section } from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { REQUESTS } from "./lib/decision-requests.ts";
import { answerers, callsFor, sidesOf } from "./lib/decisions.ts";
import type { Conflict } from "./lib/decisions.ts";
import { sentence, sentenceCase } from "./lib/labels.ts";
import { isRestrictedSensitivityValue } from "./lib/modeling.ts";
import { idOf } from "./lib/records.ts";
import type { ChatItem } from "./chat-action.tsx";
import type { Data } from "./decisions.tsx";
import { ClaimItem, Linked, conflictState, uniq } from "./decisions-parts.tsx";
import { CallItem, ClaimName, GateItem } from "./names.tsx";
import { Options } from "./scope-call.tsx";
import type { Shared } from "./decisions-parts.tsx";
import type { Item } from "./decisions-tensions.tsx";
import { ModelLeaf, RecordName } from "./model-leaf.tsx";
import { MoreTasks, Tasks } from "./asks.tsx";
import { RecordMark, listed } from "./model-record.tsx";
import type { Task } from "./model-record.tsx";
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

/** What an item is, in one word: its native kind or subkind, a conflict, or a tension. */
export function kindWord(i: Item) {
  const c = i.nativeClaim;
  if (c) {
    const sub = (c.subkind ?? "").trim();
    return sub ? sentenceCase(sub) : c.kind === "risk" ? "Risk" : "Tension";
  }
  return i.tension ? "Tension" : "Conflict";
}

/** The next steps an open item offers, as task and request; the first is the item's default. */
function nextActions(k: Shared, item: Item): Task[] {
  const claim = item.nativeClaim;
  if (claim) {
    if (item.nativeOpen === false) return [];
    const id = String(claim.kbId ?? claim.id ?? item.key);
    return [
      {
        label: "Plan approach",
        prompt: `Using the kb skill (references/steer.md), help decide a concrete approach for ${id} ("${item.title}") and recommend the cheapest effective definition strategy. Write nothing until I confirm.`,
      },
      {
        label: "Record decision",
        prompt: `Using the kb skill (references/steer.md), once I confirm what we decided for ${id} ("${item.title}"), record a KbClaim(kind: "decision", predicate: "resolves", objects: ["${id}"]) with deciders and reopeningCondition and mark ${id} resolved. Write nothing until I confirm.`,
      },
    ];
  }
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

/** The item's first request, for a request that gathers several; none when nothing is left to do. */
export function chatItem(k: Shared, item: Item): ChatItem | undefined {
  const [first] = nextActions(k, item);
  return first && { id: item.key, title: item.title, task: first.label, prompt: first.prompt };
}

/** A tension recorded in the model, with the options it is choosing between. */
function NativeLeaf({ k, item }: { k: Shared; item: Item }) {
  const claim = item.nativeClaim!;
  const group = claim.optionGroup;
  const arena = k.native.hypothesisArena?.groups ?? [];
  const options = group
    ? k.native.items.filter(
        (it) =>
          (it.kind ?? "").toLowerCase() === "option" &&
          (it.subkind === group ||
            arena.some((g) => g.optionGroup === group && g.options.some((o) => o.id === idOf(it)))),
      )
    : [];
  return (
    <ModelLeaf
      snap={k.native}
      record={claim}
      tasks={nextActions(k, item)}
      pick
      facts={[
        {
          label: "Shared with",
          value: isRestrictedSensitivityValue(claim.sensitivity) && sentence(claim.sensitivity),
        },
      ]}
    >
      {options.length > 0 && (
        <Section title="Competing options" count={options.length}>
          <ul>
            {options.map((o) => (
              <LeafItem
                key={idOf(o)}
                mark={<RecordMark snap={k.native} record={o} />}
                note={sentence(o.status)}
              >
                <RecordName record={o} />
              </LeafItem>
            ))}
          </ul>
        </Section>
      )}
    </ModelLeaf>
  );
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
  if (item.nativeClaim) return <NativeLeaf k={k} item={item} />;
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
          <Tasks id={item.key} title={item.title} tasks={nextActions(k, item)} pick />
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
