// Home's answer: whether anything needs fixing, from the last vault check, and
// what moved, from file dates. A check that is running, out of date, unfinished
// or failed says so and never reads as all clear.
import { RotateCw, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";

import type { ValidationIssueGroupResponse } from "../api/types";
import { Answer, Band, Count, Mark, Row, sectionStatus } from "./ledger";
import { StatusIcon } from "./StatusMark";
import { useValidationQuery } from "./useNotesQueries";
import { useValidationRefresh } from "./useValidationRefresh";
import { useValidationIssueGroups } from "./useValidationScopeSummaries";
import { snapshotTime, validationHealth } from "./validation/validationPresentation";
import type { HomeContext } from "./WorkspaceHome";
import { findingOf, type Finding } from "./WorkspaceHomeLeaf";
import {
  BlockState,
  HomeIcon,
  ListNote,
  Moved,
  QuietButton,
  TextButton,
} from "./WorkspaceHomeParts";
import { changeSentence, plural, shortDate, topFolder, whenPhrase } from "./workspaceHomeModel";

const GLOBAL = { kind: "global" } as const;

const NO_FILTER = {};

/** Kinds of problem listed on Home; Problems has the rest. */
const FINDINGS = 5;

export type Findings = ReturnType<typeof useFindings>;

/** The last check's problems by kind, the widest spread first. Read only when it found some. */
export function useFindings() {
  // HomeTab owns the check's read and its polling.
  const check = useValidationQuery(false);
  const snapshot = check.data?.snapshot ?? null;
  const count = snapshot?.issueCount ?? 0;

  const groups = useValidationIssueGroups(
    snapshot?.generation ?? null,
    GLOBAL,
    NO_FILTER,
    count > 0,
  );

  const at = snapshotTime(snapshot ?? undefined, check.data?.computedAt)?.getTime() ?? null;

  const all = [...(groups.data?.groups ?? NO_GROUPS)].sort(
    (a, b) => b.affectedFileCount - a.affectedFileCount || b.issueCount - a.issueCount,
  );

  return {
    check,
    count,
    notes: snapshot?.affectedNoteCount ?? 0,
    at,
    checked: at === null ? "" : `Checked ${shortDate(at, Date.now())}`,
    groups,
    list: all.slice(0, FINDINGS).map(findingOf),
    more: all.length - FINDINGS,
  };
}

const NO_GROUPS: ValidationIssueGroupResponse["groups"] = [];

/** What needs a look: one row per kind of problem, and no band when there are none. */
export const FindingRows = ({ findings, context }: { findings: Findings; context: HomeContext }) =>
  findings.count > 0 && (
    <>
      <Band title="Needs a look" count={plural(findings.count, "problem")}>
        {null}
        <QuietButton onClick={() => context.services.onOpenIssues?.()}>Open Problems</QuietButton>
      </Band>
      {findings.groups.isSuccess ? (
        findings.list.map((finding) => (
          <FindingRow key={finding.id} finding={finding} context={context} />
        ))
      ) : (
        <BlockState status={sectionStatus(findings.groups)} what="the problems by kind" />
      )}
      {findings.more > 0 && (
        <ListNote>
          <TextButton onClick={() => context.services.onOpenIssues?.()}>
            {plural(findings.more, "more kind", "more kinds")} in Problems
          </TextButton>
        </ListNote>
      )}
    </>
  );

function FindingRow({ finding, context }: { finding: Finding; context: HomeContext }) {
  return (
    <Row
      id={finding.id}
      mark={<StatusIcon tone="risk" />}
      title={finding.title}
      onOpen={() =>
        context.services.onOpenIssues?.({
          kind: "group",
          check: finding.check,
          code: finding.code ?? "",
          variant: finding.variant?.key ?? "",
        })
      }
    >
      {`In ${plural(finding.affectedFileCount, "file")}`}
      <Count tone="risk">{finding.issueCount.toLocaleString()}</Count>
    </Row>
  );
}

const Clear = () => <Mark fill="done" color="var(--success)" label="All clear" />;

const Unsure = () => <HomeIcon icon={TriangleAlert} />;

type Verdict = { verdict: ReactNode; mark?: ReactNode; text?: ReactNode; again?: string };

/** The check's state as a verdict. Only a complete, current check can say nothing needs fixing. */
function verdictOf(
  { check, count, notes, at }: Findings,
  total: number | null,
  now: number,
): Verdict {
  const when = at === null ? "" : ` ${whenPhrase(at, now)}`;
  const found = count > 0 ? `found ${plural(count, "problem")}` : "found nothing to fix";
  const before = at === null ? "" : `The check${when} ${found}.`;

  // A result read earlier can be out of date by now.
  if (check.isError)
    return {
      verdict: "The last check could not be read.",
      mark: <Unsure />,
      text: before
        ? `From the last successful read: ${before}`
        : "Home cannot say whether anything needs fixing.",
      again: "Try again",
    };

  if (!check.data)
    return { verdict: total === null ? "Loading this vault." : `${plural(total, "note")}.` };

  switch (validationHealth(check.data)) {
    case "current_clean":
      return {
        verdict: "Nothing needs fixing.",
        mark: <Clear />,
        text: `${total === null ? "Every note was" : total === 1 ? "The one note was" : `All ${plural(total, "note")} were`} checked${when}.`,
        again: "Check again",
      };
    case "current_issues":
      return {
        verdict: `${plural(count, "problem")} in ${plural(notes, "note")}.`,
        mark: <StatusIcon tone="risk" />,
        text:
          total !== null && total > notes
            ? `The other ${(total - notes).toLocaleString()} have none. Checked${when}.`
            : `Checked${when}.`,
        again: "Check again",
      };
    case "running":
      return { verdict: "Checking this vault now.", text: before };
    case "stale":
      return {
        verdict: "Notes changed since the last check.",
        mark: <Unsure />,
        text: before,
        again: "Check again",
      };
    case "incomplete":
      return {
        verdict: "The last check did not finish.",
        mark: <Unsure />,
        text:
          count > 0
            ? `It ${found} before it stopped, and there may be more.`
            : "Some notes may have problems it did not reach.",
        again: "Check again",
      };
    case "failed":
      return {
        verdict: "The last check failed.",
        mark: <Unsure />,
        text: [check.data.error, before].filter(Boolean).join(" "),
        again: "Check again",
      };
    default:
      return { verdict: "This vault has not been checked yet.", again: "Check now" };
  }
}

/** The page's one sentence, and what moved under it. */
export function HomeAnswer({
  context,
  findings,
  marker,
  whole,
}: {
  context: HomeContext;
  findings: Findings;
  marker: number | null;
  /** Home has every note in hand, not only the newest. */
  whole: boolean;
}) {
  const { home, now } = context;
  const refresh = useValidationRefresh();
  const { check } = findings;

  const answer: Verdict = home.indexing
    ? { verdict: "Indexing this vault.", text: "Its lists fill in when that is done." }
    : verdictOf(findings, home.total, now);

  const clean = check.data && !check.isError && validationHealth(check.data) === "current_clean";

  // In a new vault, what is here matters more than a check that had little to find.
  if (home.fresh && whole && clean && !home.groups.length)
    return (
      <Answer
        verdict={`${plural(home.recentTotal, "note")}${folderPhrase(context)},`}
        after={
          <Moved>
            Every file carries the same date, as in any fresh copy, so they are listed by folder.
          </Moved>
        }
      >
        all indexed and ready to search.
      </Answer>
    );

  const moved = home.fresh
    ? `${whole ? "Every file was" : `The newest ${plural(home.recentList.length, "note")} were`} saved together, as in any fresh copy, so dates say little yet.`
    : home.recent.isSuccess && !home.recent.isError
      ? changeSentence(home.recentList, { marker, total: home.recentTotal, now })
      : "";

  return (
    <Answer
      verdict={refresh.busy ? "Checking this vault now." : answer.verdict}
      mark={refresh.busy ? undefined : answer.mark}
      after={
        <>
          {refresh.error && <Moved>The check could not start: {refresh.error.message}</Moved>}
          {moved && <Moved>{moved}</Moved>}
        </>
      }
      action={
        answer.again && (
          <QuietButton
            icon={RotateCw}
            disabled={refresh.busy}
            title={answer.again}
            onClick={() => (check.isError ? void check.refetch() : refresh.refresh())}
          >
            {answer.again}
          </QuietButton>
        )
      }
    >
      {!refresh.busy && answer.text}
    </Answer>
  );
}

function folderPhrase({ home }: HomeContext) {
  const folders = new Set(home.recentList.map((note) => topFolder(note.path)).filter(Boolean)).size;

  return folders ? ` in ${plural(folders, "folder")}` : "";
}
