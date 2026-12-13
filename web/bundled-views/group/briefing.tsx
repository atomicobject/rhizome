// Briefing (SPEC-0111, SPEC-0117 US6): a display group's findings, each record
// once with every finding on it explained, and a Checks view for maintainers;
// beside them, active work, optional checks, and recent changes. The group's
// structure is on Overview. The frame and every block's heading paint at once.
// Each block reads only the record fields it shows, in its own request, so it
// fills in when its read arrives and fails on its own with a retry.
import {
  HighlightProvider,
  openView,
  useValidationSummaries,
  useViewContext,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useMemo } from "react";

import { needsAttention } from "./activity.ts";
import { typeLabelOf } from "./briefing-activity.tsx";
import { SignalList, isAttention } from "./briefing-attention.tsx";
import { ActiveWork, CheckRows, FindingsByRecord, RecentRows } from "./briefing-findings.tsx";
import { Guide, Reading, Seg } from "./briefing-guide.tsx";
import { Block, ModelBlock, lower } from "./briefing-parts.tsx";
import { GroupFrame, openPair, openRecord } from "./components.tsx";
import { findingsByRecord, findingsLead } from "./findings.ts";
import { linkGraph } from "./graph.ts";
import { useGroupModel, type GroupRead } from "./load.ts";
import { memberLabel, type GroupModel } from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";
import { checkedPhrase, useCheckedTime } from "./validation-freshness.tsx";

const NO_SCOPES: Parameters<typeof useValidationSummaries>[0] = [];

/**
 * Records of each type Recent changes reads, newest first.
 * ponytail: a burst past this many records in one minute shows this many; raise it if that matters.
 */
export const RECENT_RECORDS = 100;

/** The frame: each record's change time and issue count, and the guide. */
const FACTS_READ: GroupRead = { neighbors: "NONE", links: false, scalars: false };

/** Values, gap fields, and the links among records; no neighbors. */
const ATTENTION_READ: GroupRead = { neighbors: "NONE", guide: false };

/** Lifecycle values, key text, and summaries; no links. */
const MOTION_READ: GroupRead = { neighbors: "NONE", links: false, guide: false };

/** The newest records of each type, with the lifecycle values their marks show. */
const RECENT_READ: GroupRead = {
  neighbors: "NONE",
  links: false,
  guide: false,
  perType: RECENT_RECORDS,
};

const signalsOf = (model: GroupModel) => needsAttention(model, linkGraph(model), Date.now());

/** The lead, then the findings by record or by check. */
function GroupFindings({ model }: { model: GroupModel }) {
  const expanded = useRememberedOpen("briefing.expanded");
  const byCheck = expanded.isOpen("findings:by-check", false);
  const signals = useMemo(() => signalsOf(model), [model]);
  const attention = signals.filter(isAttention);
  const rows = useMemo(() => findingsByRecord(model, attention), [model, attention]);
  const { title, lead } = findingsLead(model, rows);
  const { health } = useValidationSummaries(NO_SCOPES);
  const checked = useCheckedTime();

  if (!rows.length) {
    const count = `${model.records.size} ${model.records.size === 1 ? "record" : "records"}`;

    // Only a current run may call the group clean.
    return health === "current_clean" || health === "current_issues" ? (
      <Reading title="Nothing needs attention">
        Validation found no issues on these {count}, and none holds a value the schema flags.
        {checked && ` Checked ${checkedPhrase(checked)}.`}
      </Reading>
    ) : (
      <Reading title="Validation out of date">
        None of these {count} holds a value the schema flags, but the last validation run is out of
        date or unfinished, so it may have missed issues.
      </Reading>
    );
  }

  return (
    <>
      <Reading title={title}>{lead}</Reading>
      <Block
        title={byCheck ? "Findings by check" : "Findings by record"}
        info={{ text: "Validation issues and declared warning values.", display: "title" }}
        controls={
          <Seg
            label="List findings by"
            value={byCheck ? "checks" : "records"}
            options={[
              { value: "records", label: "Records" },
              { value: "checks", label: "Checks" },
            ]}
            onChange={(value) => expanded.setOpen("findings:by-check", value === "checks")}
          />
        }
      >
        {byCheck ? (
          <SignalList model={model} signals={attention} />
        ) : (
          <FindingsByRecord model={model} rows={rows} />
        )}
      </Block>
    </>
  );
}

function FindingsBlock() {
  const state = useGroupModel({ views: false, read: ATTENTION_READ });

  return (
    <ModelBlock state={state} title="Findings" what="what needs attention">
      {(model) => <GroupFindings model={model} />}
    </ModelBlock>
  );
}

function ActiveBlock() {
  const state = useGroupModel({ views: false, read: MOTION_READ });

  return (
    <ModelBlock state={state} title="Active work" what="active work">
      {(model) => <ActiveWork model={model} />}
    </ModelBlock>
  );
}

function OptionalChecks({ model }: { model: GroupModel }) {
  const signals = useMemo(() => signalsOf(model).filter((signal) => !isAttention(signal)), [model]);

  if (!signals.length) return null;

  return (
    <Block
      title="Optional checks"
      info={{
        text: "Optional fields, connections, and update age. These observations do not imply required work.",
        display: "title",
      }}
    >
      <CheckRows
        model={model}
        signals={signals}
        action={(records, member) =>
          records.length === 1
            ? {
                label: `View ${lower(member ? memberLabel(model, member, { count: 1 }) : typeLabelOf(model, records[0]))}`,
                run: () => openRecord(records[0]),
              }
            : { label: "Open 2", run: () => openPair([records[0], records[1]]) }
        }
      />
    </Block>
  );
}

function ChecksBlock() {
  const state = useGroupModel({ views: false, read: ATTENTION_READ });

  if (state.status !== "ready") return null;

  return <OptionalChecks model={state.model} />;
}

function RecentBlock() {
  const state = useGroupModel({ views: false, read: RECENT_READ });
  const context = useViewContext();

  return (
    <ModelBlock state={state} title="Recent changes" what="recent changes">
      {(model) => (
        <Block title="Recent changes">
          <RecentRows model={model} onSeeAll={() => openView("group.sections", context)} />
        </Block>
      )}
    </ModelBlock>
  );
}

export default function Briefing(_props: ViewModuleProps) {
  const state = useGroupModel({ views: false, read: FACTS_READ });

  return (
    <GroupFrame state={state} warningsOnly>
      <HighlightProvider>
        <Guide
          className="gv-guide-group"
          main={<FindingsBlock />}
          side={
            <>
              <ActiveBlock />
              <ChecksBlock />
              <RecentBlock />
            </>
          }
        />
      </HighlightProvider>
    </GroupFrame>
  );
}
