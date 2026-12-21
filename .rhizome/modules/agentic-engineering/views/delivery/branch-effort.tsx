// Branch effort (hidden utility): an effort note that exists only on a branch, read from Git by
// the `show` action and labelled with the ref and commit it came from. Links pass the commit the live
// read saw as `ref` and the branch's name as `name`, and the gates read that same snapshot; when the
// live read no longer has it, gates and pull-request actions are left out. It is not indexed, so it
// has no links into the graph beyond what the live read places.
import { useEffect } from "react";
import { Section, sectionStatus, useActionQuery, useMarkReady, useViewParams } from "@rhizome/kit";
import { effortPosition, gateTrack, parseFrontmatter, snapshotEntry } from "./lib/model.mjs";
import { resumeEffort, reviewChange } from "./lib/requests.mjs";
import { useDelivery } from "./data.tsx";
import { MarkdownBody } from "./record-parts.tsx";
import { AreaHeader, GateTrack, Notices, Page, RowRequest } from "./parts.tsx";
import { changeAction } from "./inflight.tsx";

type Shown = { ref: string; sha: string; path: string; truncated: boolean; text: string };

export default function BranchEffort() {
  const params = useViewParams();
  const ref = typeof params.ref === "string" ? params.ref : "";
  const path = typeof params.path === "string" ? params.path : "";
  const label = typeof params.name === "string" && params.name ? params.name : ref;
  const shown = useActionQuery<Shown>(
    "agentic-engineering/show",
    { ref, path },
    { enabled: Boolean(ref && path), refetchInterval: false, retry: false },
  );
  const { ctx, notices } = useDelivery({ live: true, history: false });
  const markReady = useMarkReady();
  useEffect(() => {
    if (shown.data || shown.error) markReady();
  }, [shown.data, shown.error, markReady]);
  const text = shown.data?.text ?? "";
  const fm = (text ? parseFrontmatter(text) : {}) as Record<string, unknown>;
  const body = text.replace(/^---\n[\s\S]*?\n---\n?/, "");
  const effort = ctx?.effortsByPath.get(path) ?? null;
  // The live snapshot this page shows: the one at the commit read under this ref's name, since a local
  // branch and a fork's pull request can share a commit. Another commit's gates would not be this note's.
  const sha = shown.data?.sha ?? ref;
  const entry = ctx ? snapshotEntry(ctx, path, sha, label) : null;
  const position = effort && ctx && entry ? effortPosition(effort, ctx, entry) : null;
  const name = String(fm.name ?? effort?.name ?? path.split("/").pop() ?? "Effort");
  const locator = { id: String(fm.id ?? effort?.id ?? ""), title: name, path, ref: label };
  const pr = entry?.ref.pr ?? null;
  const error = shown.error as { status?: string; reason?: string; message?: string } | null;
  return (
    <Page>
      <AreaHeader title={name} record>
        {shown.data ? (
          <>
            Read from <span className="aed-id">{label}</span> at{" "}
            <span className="aed-id">{shown.data.sha.slice(0, 8)}</span>, not indexed.{" "}
          </>
        ) : null}
        {position ? `${position.label}: ${position.reason}` : null}
      </AreaHeader>
      <Notices
        items={[
          ...notices,
          ...(shown.data?.truncated
            ? ["This note is larger than 512 KB; the rest is not shown."]
            : []),
        ]}
      />
      {!ref || !path ? (
        <p className="aed-cap">
          Give a ref and a path under docs/ to read an effort from a branch.
        </p>
      ) : error ? (
        <p className="aed-refused">
          Not read from {label}: {error.reason ?? error.message ?? "the show action failed"}.
        </p>
      ) : !shown.data ? (
        <Section title="Effort" status={sectionStatus(shown)} what={`${path} at ${label}`}>
          {() => null}
        </Section>
      ) : (
        <>
          <div className="aed-row-meta">
            {fm.id ? <span className="aed-id">{String(fm.id)}</span> : null}
            {fm.status ? <span>authored {String(fm.status)} on the branch</span> : null}
            {pr && (
              <a className="aed-pl" href={pr.url} target="_blank" rel="noreferrer">
                #{pr.number} {pr.isDraft ? "draft" : String(pr.state ?? "open").toLowerCase()}
              </a>
            )}
            <RowRequest
              shown
              {...(effort && ctx && entry
                ? changeAction(ctx, effort, position, locator, entry)
                : pr
                  ? {
                      label: "Check it is ready to merge",
                      text: reviewChange(locator, `#${pr.number}`),
                      draft: false,
                    }
                  : { label: "Resume it", text: resumeEffort(locator), draft: true })}
            />
          </div>
          {effort && ctx && entry ? (
            <Section title="Gates">
              <GateTrack gates={gateTrack(effort, ctx, entry)} full />
            </Section>
          ) : ctx ? (
            <p className="aed-cap">
              Gates and pull-request actions are not shown: the branch read did not report this
              commit under {label}.
            </p>
          ) : null}
          <article className="aed-record">
            <MarkdownBody source={body} />
          </article>
        </>
      )}
    </Page>
  );
}
