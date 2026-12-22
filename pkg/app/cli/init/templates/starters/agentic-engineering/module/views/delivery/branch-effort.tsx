// Branch effort (hidden utility): an effort note that exists only on a branch, read from Git by
// the `show` action and labelled with the ref and commit it came from. Links pass the commit the live
// read saw as `ref` and the branch's name as `name`, and the stages read that same snapshot; when the
// live read no longer has it, stages and pull-request requests are left out. It is not indexed, so it
// has no links into the graph beyond what the live read places. With no ref, it lists what is on a branch.
import { useEffect } from "react";
import {
  Ask,
  Empty,
  LeafAction,
  Masthead,
  RecordLedger,
  Row,
  sectionStatus,
  useActionQuery,
  useLedgerSelection,
  useMarkReady,
  useViewParams,
} from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { parseFrontmatter, snapshotEntry } from "./lib/model.mjs";
import { cap, itemCount, reasonOf, sectionsOf } from "./lib/answers.mjs";
import { resumeEffort } from "./lib/requests.mjs";
import { useDelivery } from "./data.tsx";
import { PickList } from "./pick.tsx";
import { TextLeaf, recordColumns } from "./record-parts.tsx";
import {
  EffortMark,
  Page,
  RECORD,
  StageTrack,
  VIEW,
  branchParams,
  day,
  useOpenView,
  noticeOf,
} from "./parts.tsx";
import { changeAction, effortState, flightRows } from "./inflight.tsx";

type Shown = { ref: string; sha: string; path: string; truncated: boolean; text: string };

function OnBranch({ at, path, label }: { at: string; path: string; label: string }) {
  const shown = useActionQuery<Shown>(
    "agentic-engineering/show",
    { ref: at, path },
    { refetchInterval: false, retry: false },
  );
  const { ctx, notices } = useDelivery({ live: true, history: false });
  const markReady = useMarkReady();
  useEffect(() => {
    if (shown.data || shown.error) markReady();
  }, [shown.data, shown.error, markReady]);
  const text = shown.data?.text ?? "";
  const fm = (text ? parseFrontmatter(text) : {}) as Record<string, unknown>;
  const sections = sectionsOf(text.replace(/^---\n[\s\S]*?\n---\n?/, "")).map((s, i) => ({
    ...s,
    id: `section-${i + 1}`,
  }));
  const effort = ctx?.effortsByPath.get(path) ?? null;
  // The live snapshot this page shows: the one at the commit read under this ref's name, since a local
  // branch and a fork's pull request can share a commit. Another commit's stages would not be this note's.
  const sha = shown.data?.sha ?? at;
  const entry = ctx ? snapshotEntry(ctx, path, sha, label) : null;
  const state = effort && ctx && entry ? effortState(ctx, effort, entry) : null;
  const name = String(fm.name ?? effort?.name ?? path.split("/").pop() ?? "Effort");
  const locator = { id: String(fm.id ?? effort?.id ?? ""), title: name, path, ref: label };
  const pr = entry?.ref.pr ?? null;
  const ask =
    effort && ctx && entry
      ? changeAction(ctx, effort, state?.position, locator, entry)
      : { label: "Resume it", text: resumeEffort(locator) };
  const error = shown.error as { reason?: string; message?: string } | null;
  const selection = useLedgerSelection({ ids: sections.map((s) => s.id), param: RECORD });
  const open = sections.find((s) => s.id === selection.selected);
  return (
    <RecordLedger
      masthead={
        <Masthead
          kind={
            <>
              <EffortMark position={state?.position} /> Effort on a branch{" "}
              {locator.id && <code>{locator.id}</code>}
            </>
          }
          title={name}
          facts={[
            { label: "Branch", wide: true, value: <code>{label}</code> },
            { label: "Commit", value: shown.data && <code>{shown.data.sha.slice(0, 8)}</code> },
            { label: "Last commit", value: entry?.ref.tipDate && day(entry.ref.tipDate) },
            { label: "Status", value: fm.status ? cap(String(fm.status)) : null },
            {
              label: "Pull request",
              value: pr && (
                <a href={pr.url} target="_blank" rel="noreferrer">
                  #{pr.number}
                </a>
              ),
            },
          ]}
          figure={state && <StageTrack gates={state.gates} full />}
        >
          <p>
            {state ? (
              <>
                <b>{state.answer.verdict}</b> {state.answer.rest}
              </>
            ) : (
              shown.data && "Read from the branch as it was at this commit, and not in the index."
            )}
          </p>
        </Masthead>
      }
      label="Sections of the note"
      what={`the note on ${label}`}
      status={
        error
          ? {
              status: "error",
              error: new Error(`Not read from ${label}: ${reasonOf(error)}.`),
              retry: () => void shown.refetch(),
            }
          : sectionStatus(shown)
      }
      partial={noticeOf(
        ...notices,
        ...(shown.data?.truncated
          ? ["This note is larger than 512 KB; the rest is not shown."]
          : []),
        ...(ctx && shown.data && !entry
          ? [`Stages are left out: the branch read did not report this commit under ${label}.`]
          : []),
      )}
      columns={recordColumns("The note, as the branch has it")}
      selection={selection}
      leaf={
        open && (
          <TextLeaf
            kind="The note"
            title={open.title}
            sentence
            body={open.body}
            actions={
              <>
                {pr && (
                  <LeafAction icon={<ArrowUpRight />} shortcut="Enter" href={pr.url}>
                    Open pull request
                  </LeafAction>
                )}
                <Ask label={ask.label} text={ask.text} />
              </>
            }
          />
        )
      }
    >
      {sections.map((s) => (
        <Row key={s.id} id={s.id} title={s.title}>
          {null}
          {itemCount(s.body) || null}
        </Row>
      ))}
      {!sections.length && <Empty title="The note has no text on this branch" />}
    </RecordLedger>
  );
}

function PickBranch() {
  const { ctx, query, notices, pending } = useDelivery({ live: true, history: false });
  const view = useOpenView();
  const markReady = useMarkReady();
  useEffect(() => {
    if (ctx) markReady();
  }, [ctx, markReady]);
  const rows = ctx ? flightRows(ctx).filter((r) => r.refName) : [];
  const of = (key: string) => rows.filter((r) => r.position.key === key).map((r) => r.effort);
  return (
    <Page title="Efforts on a branch" pending={pending}>
      <PickList
        ctx={ctx}
        query={query}
        label="Efforts on a branch"
        what="efforts"
        partial={noticeOf(...notices)}
        head="Pick an effort to read from its branch"
        bands={[
          { title: "In review", efforts: of("in-review") },
          { title: "On a branch", efforts: of("on-branch") },
        ]}
        open={(path) => {
          const row = rows.find((r) => r.effort.path === path);
          return view(VIEW.branch, branchParams(path, row?.refName ?? "", row?.tip));
        }}
        empty="No branch or pull request carries an effort right now."
      />
    </Page>
  );
}

export default function BranchEffort() {
  const params = useViewParams();
  const ref = typeof params.ref === "string" ? params.ref : "";
  const path = typeof params.path === "string" ? params.path : "";
  const label = typeof params.name === "string" && params.name ? params.name : ref;
  return ref && path ? (
    <Page>
      <OnBranch at={ref} path={path} label={label} />
    </Page>
  ) : (
    <PickBranch />
  );
}
