// Decisions' other two lists of open calls: questions for meeting prep, and the scope calls the
// model offers options for.
import { Fragment, useState } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Ledger,
  LeafAction,
  Mark,
  Row,
  RowAction,
  Section,
  Segmented,
  useLedgerSelection,
} from "@rhizome/kit";
import { ListChecks, ListPlus, ListX } from "lucide-react";
import { REQUESTS } from "./lib/decision-requests.ts";
import { openQuestion } from "./lib/decisions.ts";
import type { QuestionRow, ScopeCall } from "./lib/decisions.ts";
import { listed, plural, sentence } from "./lib/labels.ts";
import type { OAssertion } from "./lib/site.ts";
import { ClaimItem, uniq } from "./decisions-parts.tsx";
import { CallItem, GateItem, callState, modelName } from "./names.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { ClaimLeaf } from "./leaves.tsx";
import { CallLeaf } from "./scope-call.tsx";
import { DateValue } from "./parts.tsx";
import { Chip, Tools, useFold } from "./sheet.tsx";

const GROUPS = [
  { value: "who", label: "Who can answer" },
  { value: "gates", label: "What it holds up" },
];
const NOBODY = "Nobody is named to answer";
const HOLDS = "Holds up parts of the model";
const HOLDS_NOTHING = "Holds up nothing yet";

export function QuestionsTab({ k, rows }: { k: Shared; rows: QuestionRow[] }) {
  const [group, setGroup] = useState("who");
  // Questions put on a meeting's agenda, to ask for together.
  const [agenda, setAgenda] = useState<ReadonlySet<string>>(() => new Set());
  const onAgenda = (r: QuestionRow) => agenda.has(r.claim.path);
  const toggle = (r: QuestionRow) =>
    setAgenda((all) => {
      const next = new Set(all);
      if (!next.delete(r.claim.path)) next.add(r.claim.path);
      return next;
    });
  const open = rows.filter((r) => openQuestion(r.claim));
  const settled = rows.filter((r) => !openQuestion(r.claim));
  // Each question is listed once, under the first of its keys in the bands' order.
  const bandsBy = (g: string) => {
    const keysOf = (r: QuestionRow) =>
      g === "who" ? (r.who.length ? r.who : [NOBODY]) : [r.gates.length ? HOLDS : HOLDS_NOTHING];
    const size = (name: string) => open.filter((r) => keysOf(r).includes(name)).length;
    const last = (name: string) => Number(name === NOBODY || name === HOLDS_NOTHING);
    const order = uniq(open.flatMap(keysOf)).sort(
      (a, b) => last(a) - last(b) || size(b) - size(a) || a.localeCompare(b),
    );
    const home = (r: QuestionRow) => order.find((name) => keysOf(r).includes(name))!;
    return order.flatMap((name) => {
      const list = open.filter((r) => home(r) === name);
      return list.length ? [{ name, list }] : [];
    });
  };
  const bands = bandsBy(group);
  // A choice whose every value gives one band changes nothing.
  const regroups = GROUPS.some((g) => bandsBy(g.value).length > 1);
  const fold = useFold("item", (id) => settled.some((r) => r.claim.path === id), !open.length);
  const listedRows = [...bands.flatMap((b) => b.list), ...(fold.open ? settled : [])];
  const selection = useLedgerSelection({
    ids: listedRows.map((r) => r.claim.path),
    param: "item",
  });
  const selected = rows.find((r) => r.claim.path === selection.selected);
  const picked = open.filter(onAgenda);
  const holding = open.filter((r) => r.gates.length || r.calls.length).length;
  const speakers = rows.some((r) => r.claim.speaker);
  const dates = rows.some((r) => r.claim.date);
  const nobody = open.filter((r) => !r.who.length).length;
  const holds = (r: QuestionRow) =>
    listed(
      r.gates.length > 2
        ? [modelName(k.rowOf, r.gates[0]).label, `${r.gates.length - 1} more`]
        : r.gates.map((g) => modelName(k.rowOf, g).label),
    ) || (r.calls.length ? plural(r.calls.length, "scope call") : "");
  const outcome = (r: QuestionRow) =>
    r.claim.resolved
      ? "Answered"
      : r.claim.supersededBy.length
        ? "Superseded"
        : sentence(r.claim.status) || "Withdrawn";
  const row = (r: QuestionRow, band?: string) => (
    <Row
      key={r.claim.path}
      id={r.claim.path}
      mark={
        <Mark
          kind="decision"
          fill={band ? "ring" : "done"}
          label={band ? "Open question" : outcome(r)}
        />
      }
      title={
        <>
          {r.claim.headline}{" "}
          {band && onAgenda(r) && (
            <ListChecks className="ak-gathered" size={14} aria-label="On the agenda" />
          )}
        </>
      }
      wrap
      detail={
        !band
          ? outcome(r)
          : group === "gates"
            ? r.who.length > 0 && `${listed(r.who)} can answer`
            : r.who.length > 1 && `${listed(r.who.filter((w) => w !== band))} can answer too`
      }
      actions={
        band && (
          <RowAction
            icon={onAgenda(r) ? <ListX /> : <ListPlus />}
            label={onAgenda(r) ? "Take off the agenda" : "Put on the agenda"}
            onClick={() => toggle(r)}
          />
        )
      }
    >
      {[
        ...(holding ? [holds(r)] : []),
        ...(speakers ? [r.claim.speaker] : []),
        ...(dates ? [r.claim.date && <DateValue key="date" value={r.claim.date} short />] : []),
      ]}
    </Row>
  );
  return (
    <Ledger
      label="Open questions"
      what="open questions"
      status={k.status}
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Question" },
        ...(holding ? [{ label: "Holds up", width: "150px", narrow: "hide" as const }] : []),
        ...(speakers ? [{ label: "Raised by", width: "116px", narrow: "hide" as const }] : []),
        ...(dates ? [{ label: "Raised", width: "64px", align: "end" as const }] : []),
      ]}
      answer={
        <>
          {open.length > 0 && (
            <Answer
              mark={<Mark kind="decision" fill="ring" label="Open" />}
              verdict={`${plural(open.length, "question")} ${open.length === 1 ? "is" : "are"} open${holding ? `, and ${holding === open.length ? "all of them hold" : `${holding} ${holding === 1 ? "holds" : "hold"}`} up parts of the model` : ""}.`}
              after={
                nobody > 1 && nobody === open.length
                  ? "None of them names who can answer."
                  : nobody
                    ? `${nobody === open.length ? "It does" : nobody === 1 ? "1 does" : `${nobody} do`} not name who can answer.`
                    : undefined
              }
              action={
                <Ask
                  text={REQUESTS.agenda(picked.length ? picked : open, k.product)}
                  label={picked.length ? `Draft an agenda for ${picked.length}` : "Draft an agenda"}
                  shortcut={null}
                  end={false}
                />
              }
            />
          )}
          {(k.products || regroups || picked.length > 0) && (
            <Tools>
              {regroups && (
                <Segmented
                  label="Group by"
                  showLabel
                  value={group}
                  onChange={setGroup}
                  options={GROUPS}
                />
              )}
              {k.products}
              {picked.length > 0 && (
                <Chip label="every question from the agenda" onClear={() => setAgenda(new Set())}>
                  {plural(picked.length, "question")} on the agenda
                </Chip>
              )}
            </Tools>
          )}
        </>
      }
      foot={
        open.length > nobody && group === "who"
          ? "Who can answer is read from each question’s own words, not from a recorded field."
          : undefined
      }
      leaf={
        selected && (
          <QuestionLeaf
            key={selected.claim.path}
            k={k}
            r={selected}
            state={openQuestion(selected.claim) ? undefined : outcome(selected)}
            picked={onAgenda(selected)}
            pick={() => toggle(selected)}
          />
        )
      }
    >
      {bands.map(({ name, list }) => (
        <Fragment key={name}>
          <Band title={name} count={list.length} />
          {list.map((r) => row(r, name))}
        </Fragment>
      ))}
      {settled.length > 0 && (
        <Fragment key="settled">
          <Band title="Settled" count={settled.length} open={fold.open} onToggle={fold.toggle} />
          {fold.open && settled.map((r) => row(r))}
        </Fragment>
      )}
      {!rows.length && (
        <Empty title={k.product ? "No question is open for this product" : "No question is open"}>
          A claim of kind question shows here until another claim answers it.
        </Empty>
      )}
    </Ledger>
  );
}

function QuestionLeaf({
  k,
  r,
  state,
  picked,
  pick,
}: {
  k: Shared;
  r: QuestionRow;
  state?: string;
  picked: boolean;
  pick: () => void;
}) {
  const claim = k.site.byPath.get(r.claim.path) as OAssertion | undefined;
  if (!claim) return null;
  const by = r.claim.resolved ? r.claim.resolvedBy : r.claim.supersededBy;
  return (
    <ClaimLeaf
      claim={claim}
      site={k.site}
      states={state ? [state] : []}
      facts={[
        {
          label: "Who can answer",
          value: !state && (r.who.length ? listed(r.who) : "Nobody is named"),
        },
        { label: "Raised by", value: r.claim.speaker },
        { label: "In the model", value: r.model?.note },
      ]}
      ask={
        state ? undefined : (
          <>
            <LeafAction
              icon={picked ? <ListX /> : <ListPlus />}
              title={
                picked ? "Take it off the agenda" : "Ask about several questions in one agenda"
              }
              onClick={pick}
            >
              {picked ? "Take off agenda" : "Put on agenda"}
            </LeafAction>
            <Ask text={REQUESTS.agenda([r], k.product)} label="Draft an agenda" />
          </>
        )
      }
    >
      {by.length > 0 && (
        <Section title={r.claim.resolved ? "Answered by" : "Superseded by"} count={by.length}>
          <ul>
            {by.map((s) => (
              <ClaimItem key={s} k={k} slug={s} />
            ))}
          </ul>
        </Section>
      )}
      {!state && r.gates.length + r.calls.length > 0 && (
        <Section title="What it holds up" count={r.gates.length + r.calls.length}>
          <ul>
            {r.gates.map((g) => (
              <GateItem key={g} k={k} gate={g} />
            ))}
            {r.calls.map((s) => (
              <CallItem key={s.id} call={s} />
            ))}
          </ul>
        </Section>
      )}
    </ClaimLeaf>
  );
}

// ---- Scope calls

const contested = (s: ScopeCall) => !s.decision && (s.contested || s.conflicts.length > 0);

export function ScopeTab({ k, calls }: { k: Shared; calls: ScopeCall[] }) {
  // Contested calls first, then open ones, then decided ones; a section takes its first call's place.
  const rank = (s: ScopeCall) => (s.decision ? 2 : contested(s) ? 0 : 1);
  const ordered = [...calls].sort(
    (a, b) => rank(a) - rank(b) || a.section.localeCompare(b.section) || a.id.localeCompare(b.id),
  );
  const sections = uniq(ordered.map((s) => s.section)).map((section) => ({
    section,
    list: ordered.filter((s) => s.section === section),
  }));
  const selection = useLedgerSelection({
    ids: sections.flatMap((s) => s.list.map((c) => c.id)),
    param: "item",
  });
  const selected = calls.find((s) => s.id === selection.selected);
  const open = calls.filter((s) => !s.decision).length;
  const fought = calls.filter(contested).length;
  return (
    <Ledger
      label="Scope calls"
      what="scope calls"
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Scope call" },
        { label: "Options", width: "64px", align: "end", narrow: "hide" },
        { label: "Touches", width: "64px", align: "end", narrow: "hide" },
        { label: "State", width: "84px" },
      ]}
      answer={
        <>
          {calls.length > 0 && (
            <Answer
              mark={<Mark kind="decision" fill={open ? "ring" : "done"} label="Scope calls" />}
              verdict={
                open
                  ? `${plural(open, "scope call")} ${open === 1 ? "waits" : "wait"} on an answer.`
                  : "Every scope call is decided."
              }
              after={fought ? `${fought} ${fought === 1 ? "is" : "are"} contested.` : undefined}
            />
          )}
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      leaf={selected && <CallLeaf key={selected.id} k={k} s={selected} />}
    >
      {sections.map(({ section, list }) => (
        <Fragment key={section}>
          {(sections.length > 1 || section !== "Other") && (
            <Band title={section} count={list.length} />
          )}
          {list.map((s) => (
            <Row
              key={s.id}
              id={s.id}
              mark={
                <Mark kind="decision" fill={s.decision ? "done" : "ring"} label={callState(s)} />
              }
              title={s.q}
              wrap
            >
              {s.options.length || null}
              {s.touches.length || null}
              {callState(s)}
            </Row>
          ))}
        </Fragment>
      ))}
      {!calls.length && (
        <Empty title="No scope call is modelled for this product">
          A question in scope-questions.yaml shows here with its options.
        </Empty>
      )}
    </Ledger>
  );
}
