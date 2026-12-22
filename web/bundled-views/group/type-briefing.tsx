// The type Briefing (SPEC-0112): for one type or interface collection, what
// needs doing, then what is active, what changed, and how its records connect
// and spread. Findings come first; then the first blank key field on
// unfinished records, apart from finished ones only when the lifecycle
// declares those stages. A type nobody has written in yet says what goes here.
// It is the group Briefing's page over a one-member model.
import {
  Answer,
  LeafAction,
  Mark,
  NoteLink,
  openIssues,
  openView,
  recordsParams,
  useTypeColors,
  useTypeDocs,
  useValidationSummaries,
  useViewContext,
  validationScopeKey,
  type ViewModuleProps,
} from "@rhizome/kit";
import { Table2, TriangleAlert } from "lucide-react";
import { useMemo, type ReactNode } from "react";

import { needsAttention, reverseGaps, type AttentionSignal } from "./activity.ts";
import {
  connectionLines,
  fieldLines,
  guideLines,
  spreadLines,
  spreadWords,
  stageHintLines,
  stageSpread,
  viewLines,
} from "./briefing-about.tsx";
import {
  BriefingLedger,
  BriefingState,
  DayStrip,
  modelNotice,
  type LineBand,
} from "./briefing-ledger.tsx";
import {
  FindingItem,
  MemberLeaf,
  QuietAnswer,
  WorthALook,
  activeBand,
  ageOf,
  capital,
  capped,
  changeBands,
  checkBand,
  findingBand,
  flaggedBand,
  optionalSignals,
  recordLine,
  type Page,
} from "./briefing-lines.tsx";
import { lower, plural } from "./briefing-parts.tsx";
import { dayStrip } from "./changes.ts";
import {
  closedWords,
  findingsByRecord,
  findingsLead,
  gapLead,
  recordContext,
  splitByStage,
} from "./findings.ts";
import { linkGraph } from "./graph.ts";
import { useCollectionModel, type GroupModelState } from "./load.ts";
import {
  fieldLabel,
  firstSentence,
  memberLabel,
  type GroupModel,
  type GroupRecord,
  type Member,
} from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";

type Scopes = Parameters<typeof useValidationSummaries>[0];

/** The gap the page leads with: one with a policy, else the one with the most unfinished records. */
function leadGap(model: GroupModel, signals: readonly AttentionSignal[]) {
  const scored = signals.flatMap((signal) => {
    if (signal.kind !== "gap") return [];
    const member = model.memberIndex.get(signal.member);

    if (!member) return [];
    const split = splitByStage(member, signal.records);

    return [{ signal, member, split, open: split ? split.open : signal.records }];
  });

  return (
    scored
      .filter((entry) => entry.open.length > 0)
      .sort(
        (a, b) =>
          Number(!!b.signal.policyReason) - Number(!!a.signal.policyReason) ||
          b.open.length - a.open.length,
      )
      .at(0) ?? null
  );
}

type Lead = NonNullable<ReturnType<typeof leadGap>>;

/** Records that leave the lead's field blank: unfinished ones, then finished ones, closed. */
function blankBands(page: Page, { signal, member, split, open }: Lead): LineBand[] {
  const { guide } = page.model;
  const field = lower(fieldLabel(signal.field));
  const reason = signal.policyReason?.replace(/^[“"]|[”"]$/g, "");
  const closed = split?.closed.flatMap((entry) => entry.records) ?? [];
  const closedKey = `unfinished:${signal.field}:closed`;
  const showClosed = page.remembered.isOpen(closedKey, false);

  const line = (record: GroupRecord) =>
    recordLine(page, record, {
      id: `blank:${signal.field}:${record.key}`,
      detail: recordContext(member, record) ?? undefined,
      when: ageOf(record),
      leaf: () => (
        <MemberLeaf
          page={page}
          record={record}
          finding={
            <ul className="gv-leaf-findings">
              <FindingItem title={`No ${field}`}>
                {reason ? `“${reason}” ` : "The schema treats it as a key field. "}
                Fill it in, and the record leaves this list.
                {reason && guide && (
                  <>
                    {" "}
                    <NoteLink path={guide.path}>Read the guide</NoteLink>
                  </>
                )}
              </FindingItem>
            </ul>
          }
          ask={`Help me fill in the ${field} of "${record.title}" (${record.path}).`}
        />
      ),
    });

  return [
    {
      key: "blank",
      title: split ? `Unfinished, with no ${field}` : `No ${field}`,
      count: open.length,
      lines: capped(page, open, line, {
        key: "blank",
        title: (count) => `${count} more with no ${field}`,
      }),
    },
    ...(split && closed.length > 0
      ? [
          {
            key: "blank-closed",
            title: `${capital(closedWords(split))}, with no ${field}`,
            count: closed.length,
            open: showClosed,
            onToggle: () => page.remembered.setOpen(closedKey, !showClosed),
            lines: closed.map(line),
          },
        ]
      : []),
  ];
}

/** Opens records in the type's Table, alone and unsaved, when their paths can name them. */
function useOpenInTable(model: GroupModel) {
  const context = useViewContext();
  const { tableChoice } = model;

  return useMemo(() => {
    if (!tableChoice) return undefined;

    return (records: readonly GroupRecord[]): (() => void) | null =>
      // A note path names every record embedded in it, so those open no set.
      records.every((record) => record.ref.kind === "NOTE")
        ? () =>
            openView(
              tableChoice,
              context,
              recordsParams(records.map((record) => record.ref.notePath)),
            )
        : null;
  }, [tableChoice, context]);
}

/** The records of a truncated read that validation may still have issues on. */
function useOlderIssues(member: Member) {
  // Only a truncated read needs the type's whole count to know it is clean.
  const scopes = useMemo<Scopes>(
    () => (member.truncated ? [{ kind: member.kind, key: member.name }] : []),
    [member],
  );

  const { summaries } = useValidationSummaries(scopes);

  return scopes[0] ? (summaries.get(validationScopeKey(scopes[0]))?.issueCount ?? null) : 0;
}

/** What goes here, for a type with no records: its fields, its guide, and its views. */
function EmptyType({ page, member, busy }: { page: Page; member: Member; busy: boolean }) {
  const names = useMemo(() => [member.name], [member.name]);
  const doc = useTypeDocs(names).docs[member.name];
  const fields = fieldLines(page, doc);

  return (
    <BriefingLedger
      label={`${member.pluralLabel} briefing`}
      columns={["Field", ""]}
      busy={busy}
      answer={() => (
        <Answer
          verdict={`No ${lower(memberLabel(page.model, member, { plural: true }))} yet.`}
          mark={<Mark fill="dashed" label="Empty" />}
        >
          {firstSentence(member.description)}
        </Answer>
      )}
      bands={[
        {
          key: "about",
          title: "How to write one",
          lines: guideLines(page),
        },
        { key: "fields", title: "What each one records", count: fields.length, lines: fields },
      ]}
    />
  );
}

function TypeBody({
  model,
  member,
  state,
}: {
  model: GroupModel;
  member: Member;
  state: Extract<GroupModelState, { status: "ready" }>;
}) {
  const context = useViewContext();
  const colors = useTypeColors();
  const remembered = useRememberedOpen("briefing.expanded");
  const openInTable = useOpenInTable(model);
  const olderIssues = useOlderIssues(member);
  const names = useMemo(() => [member.name], [member.name]);
  const doc = useTypeDocs(names).docs[member.name];
  const now = Date.now();
  const read = member.records.length;
  const one = lower(memberLabel(model, member, { count: 1 }));
  const many = lower(memberLabel(model, member, { plural: true }));

  const page: Page = {
    model,
    colors,
    now,
    remembered,
    openAll: (records) => {
      const open = openInTable?.(records);

      return (
        open && (
          <LeafAction
            icon={<Table2 size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
            shortcut="Enter"
            onClick={open}
          >
            Open {records.length === 1 ? "it" : `these ${records.length}`} in Table
          </LeafAction>
        )
      );
    },
  };

  const signals = useMemo(
    () => [...needsAttention(model, linkGraph(model), Date.now()), ...reverseGaps(member)],
    [model, member],
  );

  const rows = useMemo(
    () =>
      findingsByRecord(
        model,
        signals.filter((signal) => signal.kind === "issues"),
      ),
    [model, signals],
  );

  if (read === 0) return <EmptyType page={page} member={member} busy={state.refreshing} />;

  const lead = leadGap(model, signals);
  const optional = optionalSignals(signals).filter((signal) => signal !== lead?.signal);
  const gaps = signals.some((signal) => signal.kind === "gap");
  const stages = stageSpread(member);
  const showFields = remembered.isOpen("fields", false);
  const fields = fieldLines(page, doc);

  const strip = dayStrip(
    member.records,
    (record) => record.updatedAt,
    (record) => record.type,
    now,
  );

  const answer = (select: (id: string) => void): ReactNode => {
    if (rows.length > 0) {
      const { title, lead: text } = findingsLead(model, rows);

      return (
        <Answer verdict={`${title}.`} mark={<Warn />}>
          {text}
        </Answer>
      );
    }

    if (lead) {
      const { title, lead: text } = gapLead(model, member, lead.signal, lead.split);
      const open = openInTable?.(lead.open);

      return (
        <Answer verdict={`${title}.`} mark={<Warn />}>
          {text}{" "}
          {open && (
            <button type="button" className="rz-text-button" onClick={open}>
              Open {lead.open.length === 1 ? "this one" : `these ${lead.open.length}`} in Table
            </button>
          )}
        </Answer>
      );
    }

    // A truncated read cannot see older records, so only the type's own count may call it clean.
    if (olderIssues)
      return (
        <Answer
          verdict={`${olderIssues} validation ${plural(olderIssues, "issue", "issues")} on older ${many}.`}
          mark={<Warn />}
        >
          The {read} most recently changed show none.{" "}
          <button
            type="button"
            className="rz-text-button"
            onClick={() => openIssues({ kind: member.kind, key: member.name })}
          >
            {olderIssues === 1 ? "See it" : `See all ${olderIssues}`} in Problems
          </button>
        </Answer>
      );

    return (
      <QuietAnswer
        subject={
          member.truncated
            ? `most recently changed ${read.toLocaleString("en-US")} ${many}`
            : `${read.toLocaleString("en-US")} ${read === 1 ? one : many}`
        }
        unread={olderIssues === null}
        after={
          <>
            <WorthALook model={model} signals={optional} select={select} />
            {strip && (
              <DayStrip
                strip={strip}
                noun={many}
                kind={(type) => ({
                  label: model.typeLabels.get(type)?.pluralLabel ?? fieldLabel(type),
                  color: member.kind === "interface" ? colors(type) : colors(member.name),
                })}
              />
            )}
          </>
        }
      >
        {stages && `${capital(spreadWords(stages))}.`}
        {member.gapFields.length > 0 && !gaps && !member.truncated && " No key field is blank."}
      </QuietAnswer>
    );
  };

  const above = [
    findingBand(page, rows),
    ...(lead ? blankBands(page, lead) : []),
    ...signals.flatMap((signal) => (signal.kind === "tone" ? [flaggedBand(page, signal)] : [])),
    activeBand(page),
  ];

  return (
    <BriefingLedger
      label={`${member.pluralLabel} briefing`}
      typed={member.kind === "interface"}
      busy={state.refreshing}
      partial={modelNotice(state)}
      answer={answer}
      bands={[
        ...above,
        ...changeBands(page, member.records, above),
        checkBand(page, optional),
        { key: "connects", title: "How they connect", lines: connectionLines(page) },
        {
          key: "about",
          title: `About ${many}`,
          lines: [
            ...spreadLines(page, context),
            ...stageHintLines(page),
            ...guideLines(page),
            ...viewLines(page, context),
          ],
        },
        {
          key: "fields",
          title: "What each one records",
          count: fields.length,
          open: showFields,
          onToggle: () => remembered.setOpen("fields", !showFields),
          lines: fields,
        },
      ]}
    />
  );
}

const Warn = () => (
  <TriangleAlert size={16} strokeWidth={1.75} className="gv-warn" aria-hidden="true" />
);

export default function TypeBriefing(_props: ViewModuleProps) {
  const state = useCollectionModel();
  const member = state.status === "ready" ? state.model.members[0] : undefined;

  if (state.status !== "ready") return <BriefingState state={state} subject="collection" />;

  return member ? <TypeBody model={state.model} member={member} state={state} /> : null;
}
