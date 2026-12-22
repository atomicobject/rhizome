// Briefing (SPEC-0111, SPEC-0117 US6): what a display group's records say
// needs a look, each record once with every finding on it, then the work in an
// active stage, what else changed, and the optional checks. The open row
// explains itself on the leaf. A group with nothing flagged leads with when its
// records last changed. The group's structure is on Overview.
import {
  Answer,
  Segmented,
  openCollection,
  openIssues,
  useTypeColors,
  useViewHeader,
  type ViewModuleProps,
} from "@rhizome/kit";
import { TriangleAlert } from "lucide-react";
import { useMemo } from "react";

import { isAttention, needsAttention } from "./activity.ts";
import { guideLines, memberLines, stageHintLines } from "./briefing-about.tsx";
import { BriefingLedger, BriefingState, DayStrip, modelNotice } from "./briefing-ledger.tsx";
import {
  QuietAnswer,
  WorthALook,
  activeBand,
  changeBands,
  checkBand,
  findingBand,
  findingCheckBand,
  optionalSignals,
  type Page,
} from "./briefing-lines.tsx";
import { lower, plural } from "./briefing-parts.tsx";
import { dayStrip } from "./changes.ts";
import { openMemberIssues } from "./components.tsx";
import { findingsByRecord, findingsLead, listWords } from "./findings.ts";
import { linkGraph } from "./graph.ts";
import { useGroupModel, type GroupModelState, type GroupRead } from "./load.ts";
import { memberLabel, type GroupModel } from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";

/** Everything but the notes linking in from outside, which Overview counts. */
const READ: GroupRead = { neighbors: "NONE" };

const BY_CHECK = "findings:by-check";

const LIST_BY = [
  { value: "records", label: "Records" },
  { value: "checks", label: "Checks" },
] as const;

function GroupBriefing({
  model,
  state,
}: {
  model: GroupModel;
  state: Extract<GroupModelState, { status: "ready" }>;
}) {
  const colors = useTypeColors();
  const remembered = useRememberedOpen("briefing.expanded");
  const byCheck = remembered.isOpen(BY_CHECK, false);
  const now = Date.now();
  const page: Page = { model, colors, now, remembered };
  const signals = useMemo(() => needsAttention(model, linkGraph(model), Date.now()), [model]);
  const flagged = useMemo(() => signals.filter(isAttention), [signals]);
  const rows = useMemo(() => findingsByRecord(model, flagged), [model, flagged]);
  const optional = optionalSignals(signals);
  const records = [...model.records.values()];

  const listBy = {
    id: "findings",
    label: "List findings by",
    value: byCheck ? "checks" : "records",
    options: [...LIST_BY],
    onChange: (value: string) => remembered.setOpen(BY_CHECK, value === "checks"),
  };

  const { shown } = useViewHeader(rows.length > 0 ? { switch: listBy } : null);
  const { title, lead } = findingsLead(model, rows);
  // The read stops at the newest records, so only a type's own count can speak for its older ones.
  const older = model.members.filter((member) => member.truncated && member.issueCount > 0);

  const strip = dayStrip(
    records,
    (record) => record.updatedAt,
    (record) => record.member,
    now,
  );

  const above = [
    byCheck ? findingCheckBand(page, flagged) : findingBand(page, rows),
    activeBand(page),
  ];

  return (
    <BriefingLedger
      // Either listing opens on its own first row.
      key={listBy.value}
      label={`${model.name} briefing`}
      typed
      busy={state.refreshing}
      partial={modelNotice(state)}
      answer={(select) =>
        records.length === 0 ? (
          <Answer verdict="No records yet.">
            Nothing has been written in {model.name}. Its types are below, with what each one is
            for.
          </Answer>
        ) : rows.length > 0 ? (
          <Answer
            verdict={`${title}.`}
            mark={<TriangleAlert size={16} strokeWidth={1.75} className="gv-warn" aria-hidden />}
            after={
              !shown && (
                <Segmented
                  label={listBy.label}
                  value={listBy.value}
                  options={listBy.options}
                  onChange={listBy.onChange}
                />
              )
            }
          >
            {lead}
          </Answer>
        ) : older.length > 0 ? (
          <Answer
            verdict={`Older ${listWords(older.map((member) => lower(memberLabel(model, member, { plural: true }))))} have validation issues.`}
            mark={<TriangleAlert size={16} strokeWidth={1.75} className="gv-warn" aria-hidden />}
          >
            The most recently changed records show none.{" "}
            <button
              type="button"
              className="rz-text-button"
              onClick={() => (older.length === 1 ? openMemberIssues(older[0]) : openIssues())}
            >
              See them in Problems
            </button>
          </Answer>
        ) : (
          <QuietAnswer
            verdict={model.truncated ? "Nothing recent needs attention." : undefined}
            subject={`${model.truncated ? "most recently changed " : ""}${records.length.toLocaleString("en-US")} ${plural(records.length, "record", "records")}`}
            after={
              <>
                <WorthALook model={model} signals={optional} select={select} />
                {strip && (
                  <DayStrip
                    strip={strip}
                    noun="records"
                    kind={(name) => {
                      const member = model.memberIndex.get(name);

                      return {
                        label: member ? memberLabel(model, member, { plural: true }) : name,
                        color: colors(name),
                      };
                    }}
                  />
                )}
              </>
            }
          />
        )
      }
      bands={
        records.length === 0
          ? [
              {
                key: "types",
                title: "What goes here",
                count: model.members.length,
                lines: memberLines(page, openCollection),
              },
            ]
          : [
              ...above,
              ...changeBands(page, records, above),
              checkBand(page, optional),
              {
                key: "about",
                title: `About ${model.name}`,
                lines: [...guideLines(page), ...stageHintLines(page)],
              },
            ]
      }
    />
  );
}

export default function Briefing(_props: ViewModuleProps) {
  const state = useGroupModel({ views: false, read: READ });

  return state.status === "ready" ? (
    <GroupBriefing model={state.model} state={state} />
  ) : (
    <BriefingState state={state} subject="group" typed />
  );
}
