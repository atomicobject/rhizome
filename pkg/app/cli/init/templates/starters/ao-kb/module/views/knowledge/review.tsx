// Curation's tabs (SPEC-0135 US5): files waiting in the inbox, AO's check-first list, the KB's
// structural gaps beside sync drift, and submissions with the curation registries. Every
// request names its gap and records and goes to Rhizome's chat; nothing here writes.
import { useEffect } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Count,
  NodeLink,
  NoteLink,
  Section,
  SectionBody,
  sectionStatus,
  typedRootCoverage,
  useGraphQL,
  useMarkReady,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { Request } from "./request.tsx";
import { GAPS, gap } from "./lib/site.ts";
import type { Root, Site } from "./lib/site.ts";
import { STORED_CONFIDENCE, cmp } from "./lib/kinds.ts";
import { inboxNotice, readInbox } from "./lib/inbox.ts";
import { REVIEW_DOCUMENTS_QUERY } from "./lib/queries.ts";
import { agentPrompt, useNativeModelSnapshot } from "./lib/modeling.ts";
import type { DeterministicFlag, NativeModelSnapshotResult } from "./lib/modeling.ts";
import { Incomplete, ListLink, RecordTitle, RefLink, useResolve, useSite } from "./site/data.tsx";
import { DateValue } from "./parts.tsx";
import { Drift, SavedBands } from "./attention.tsx";
import "./knowledge.css";
import "./curation.css";

const list = (lines: string[]) => lines.map((l) => `- ${l}`).join("\n");

function useReady(ready: boolean) {
  const markReady = useMarkReady();
  useEffect(() => {
    if (ready) markReady();
  }, [ready, markReady]);
}

// ---- Inbox: files waiting in _inbox/, one folder deep (no type holds them) ----
export function useInbox() {
  const query = useQuery({
    queryKey: ["ao-kb", "curation-inbox"],
    queryFn: readInbox,
  });
  return {
    ...query,
    data: query.data?.files,
    truncated: query.data?.truncated,
    omitted: query.data?.omitted ?? 0,
  };
}

export function InboxTab() {
  const inbox = useInbox();
  const native = useNativeModelSnapshot();
  const files = inbox.data ?? [];
  useReady(!!inbox.data);
  const processText = inbox.truncated
    ? agentPrompt(
        native.isNative,
        "/ao-kb:process process inbox. List the full inbox on disk first. The view only read part of it.",
        "Using the ao-kb skill (references/ingest.md), inspect _inbox/ on disk and ingest waiting files into sources/ and model/ with verified quote hashes. The view only read part of _inbox/.",
      )
    : agentPrompt(
        native.isNative,
        `/ao-kb:process process inbox. Files waiting in _inbox/:\n${list(files.map((f) => f.path))}`,
        `Using the ao-kb skill (references/ingest.md), ingest these files from _inbox/ into sources/ and model/ with verified quote hashes:\n${list(files.map((f) => f.path))}`,
      );
  return (
    <main className="ak-page ak-site akc-tab">
      {inbox.truncated && <p role="alert" className="ak-incomplete">{inboxNotice(inbox.omitted)}</p>}
      <Section
        title="Waiting in _inbox/"
        count={inbox.truncated ? undefined : files.length || undefined}
        caption="Files one folder deep, README files aside. Processing the inbox routes each file into sources, claims and concepts."
        controls={
          (files.length > 0 || inbox.truncated) && (
            <Request label="Process inbox" text={processText} />
          )
        }
        status={sectionStatus(inbox)}
        what="the inbox"
        empty={inbox.data && !files.length && !inbox.truncated ? "Nothing is waiting in _inbox/." : undefined}
      >
        {() => (
          <ul className="ak-list">
            {files.map((f) => (
              <li key={f.path}>
                {f.note ? (
                  <NoteLink path={f.path}>{f.path.replace(/^_inbox\//, "")}</NoteLink>
                ) : (
                  <span className="ak-path">{f.path}</span>
                )}
              </li>
            ))}
          </ul>
        )}
      </Section>
    </main>
  );
}

// ---- Check first: AO's ranked list in .kb/curation/_check_first.md ----
export type CheckItem = {
  rank: number;
  kind: string;
  target: string;
  otherTarget?: string;
  dependents: number;
  layers?: string;
  reason: string;
  band?: string;
  detail: string[];
  conflict?: { id: string; impact: string };
};
const ITEM =
  /^\s*(\d+)\.\s+\*\*([^*]+)\*\*\s+\[\[([^\]|#]+)[^\]]*\]\](?:\s+↔\s+\[\[([^\]|#]+)[^\]]*\]\])?\s+—\s+dependents\s+(\d+)(?:\s+\(([^)]*)\))?\s+—\s+(.+?)\s*$/;
/** The registry's numbered items, as conflicts.py writes them, and its "Showing N of M" note. */
export function parseCheckFirst(content: string) {
  const items: CheckItem[] = [];
  let total: number | undefined;
  for (const line of content.split("\n")) {
    const m = ITEM.exec(line);
    if (m) {
      const [, rank, kind, target, otherTarget, count, layers, explanation] = m;
      const dependents = Number(count);
      const [reason, ...notes] = explanation.split(" — ");
      const detail = notes.join(" — ")
        .split(" · ")
        .map((s) => s.trim())
        .filter(Boolean);
      const cf = detail.map((d) => /^(cf-\d+)\s+([\w-]+)$/.exec(d)).find(Boolean);
      const band = kind.trim() === "assertion"
        ? detail.find((value) => /^(thin|contested|hypothesis|guess)$/.test(value)) ??
          /^(thin|contested|hypothesis|guess)\b/.exec(reason)?.[0]
        : undefined;
      items.push({
        rank: Number(rank),
        kind: kind.trim(),
        target: target.trim(),
        otherTarget: otherTarget?.trim(),
        dependents,
        layers: layers?.trim(),
        reason: reason.replace(/thing\(s\)/g, dependents === 1 ? "thing" : "things"),
        band,
        detail: detail.filter((d) => d !== band && d !== cf?.[0]),
        conflict: cf ? { id: cf[1], impact: cf[2] } : undefined,
      });
      continue;
    }
    const shown = /Showing\s+(\d+)\s+of\s+(\d+)/i.exec(line);
    if (shown) total = Number(shown[2]);
  }
  return { items, total: total ?? items.length };
}

const CHECK_FIRST = ".kb/curation/_check_first.md";
export function useCheckFirst() {
  const query = useGraphQL<{ node: { content?: string | null } | null }>(
    `{ node(ref: ".kb/curation/_check_first.md") { ... on CurationDocument { content } } }`,
  );
  const content = query.data?.node?.content;
  return {
    query,
    parsed: content == null ? undefined : parseCheckFirst(content),
    found: !!query.data?.node,
  };
}

function checkRequest(item: CheckItem, paths: string[]) {
  const conflict = item.conflict ? `, ${item.conflict.id} ${item.conflict.impact}` : "";
  const fix = item.conflict
    ? `firm it up with a second source or a review, or settle ${item.conflict.id} in .kb/curation/_conflicts.md`
    : item.kind === "conflict"
      ? "review both claims and settle the conflict in .kb/curation/_conflicts.md"
      : item.kind === "artifact"
        ? "re-sync it with the claims it cites"
        : "firm it up with a second source or a review, or lower what rests on it";
  return `/ao-kb:curate Check-first item ${item.rank}: ${paths.join(" ↔ ")} (${item.kind}${item.band ? `, ${item.band}` : ""}, ${item.dependents} dependents${conflict}). ${item.reason.charAt(0).toUpperCase()}${item.reason.slice(1)}. Please ${fix}, then rerun conflicts.py --check-first.`;
}

function CheckRow({
  item,
  site,
  resolve,
}: {
  item: CheckItem;
  site: Site;
  resolve?: (t: string) => string | undefined;
}) {
  const targets = [item.target, ...(item.otherTarget ? [item.otherTarget] : [])]
    .map((slug) => ({ slug, path: resolve?.(slug) }));
  const risk = item.conflict?.impact === "blocking";
  return (
    <li className="akc-item">
      <span className="akc-rank">{item.rank}</span>
      <div className="akc-main">
        <div className="akc-line">
          {targets.map(({ slug, path }, index) => (
            <span key={index}>
              {index > 0 && <> ↔ </>}
              {path ? <RecordTitle site={site} path={path} /> : <span className="ak-path">[[{slug}]]</span>}
            </span>
          ))}
          {item.band && <span className="ak-status">{item.band}</span>}
          <span className="akc-deps">
            <Count>{item.dependents}</Count> {item.dependents === 1 ? "dependent" : "dependents"}
            {item.layers && (
              <span title="↓ at a more concrete layer, ↑ at a more abstract one">
                {" "}
                ({item.layers})
              </span>
            )}
          </span>
        </div>
        <p className="akc-why">
          {item.reason.charAt(0).toUpperCase() + item.reason.slice(1)}
          {item.detail.length > 0 && ` · ${item.detail.join(" · ")}`}
          {item.conflict && (
            <>
              {" · "}
              <span className={risk ? "text-risk" : undefined}>
                {item.conflict.id} {item.conflict.impact}
              </span>
            </>
          )}
        </p>
      </div>
      <Request label="Request a check" text={checkRequest(item, targets.map(({ path, slug }) => path ?? `[[${slug}]]`))} />
    </li>
  );
}

function StoredConfidence({ site }: { site: Site }) {
  const counts = STORED_CONFIDENCE.map((value) => ({
    value,
    n: site.assertions.filter((a) => a.confidence === value).length,
  })).filter((c) => c.n > 0);
  if (!counts.length) return null;
  return (
    <Section
      title="Stored confidence"
      caption="Assertions whose authored confidence is still hypothesis or guess. A value set at extraction, not a verdict."
    >
      <p className="ak-stored-counts">
        {counts.map(({ value, n }, i) => (
          <span key={value}>
            {i > 0 && " · "}
            <ListLink view="ao-kb.assertions" params={{ confidence: value }}>
              {`${value} ${n.toLocaleString("en-US")}`}
            </ListLink>
          </span>
        ))}
      </p>
    </Section>
  );
}

export function CheckFirstTab() {
  const { query: siteQuery, site } = useSite();
  const resolve = useResolve(site);
  const { query, parsed, found } = useCheckFirst();
  const items = parsed?.items ?? [];
  const total = parsed?.total ?? 0;
  useReady(!!site && !!query.data);
  return (
    <main className="ak-page ak-site akc-tab">
      <Section
        title="Check first"
        count={
          parsed ? (total > items.length ? `${items.length} of ${total}` : items.length) : undefined
        }
        caption="AO's ranked list of what other records already rest on and is still in doubt: open conflicts, soft claims, and artifacts synced before a claim they cite. Most dependents first. From .kb/curation/_check_first.md, which conflicts.py rewrites on every run."
        controls={
          parsed && (
            <Request
              label="Refresh the list"
              text={`/ao-kb:curate Regenerate the check-first list (${CHECK_FIRST}) with conflicts.py --check-first${total > items.length ? `, raising --check-first-limit to at least ${total} so all ${total} items are listed (the file shows ${items.length})` : ""}.`}
            />
          )
        }
        status={sectionStatus(query, siteQuery)}
        what="the check-first list"
        empty={
          query.data && !found
            ? `No check-first list recorded: ${CHECK_FIRST} is missing.`
            : parsed && !items.length
              ? "Nothing to check first: no doubt that other records rest on."
              : undefined
        }
      >
        {() =>
          site && (
            <>
              <ol className="akc-ranked">
                {items.map((item) => (
                  <CheckRow key={item.rank} item={item} site={site} resolve={resolve} />
                ))}
              </ol>
              {total > items.length && (
                <p className="ak-footnote">
                  The file lists the top {items.length} of {total}; the rest rank lower.
                </p>
              )}
            </>
          )
        }
      </Section>
      {site && <StoredConfidence site={site} />}
      <SavedBands />
    </main>
  );
}

// ---- Gaps & drift ----
/** What each gap asks for, in the words a request sends. */
const GAP_ASK: Record<string, string> = {
  "assertion-no-concept":
    "Link each of these assertions to the concept it belongs to, or say why none fits",
  "concept-no-members": "Link member assertions to each of these concepts, or propose retiring it",
  "source-no-recorded-date":
    "Record an ISO sourceDate on each of these sources, from its file name or its text",
  "source-no-extraction":
    "Extract assertions from each of these sources and record extractedAssertionIds",
  "extraction-unresolved":
    "Fix the extractedAssertionIds in these sources that resolve to no assertion, or to several",
  "confidence-other":
    "Set the stored confidence on each of these assertions to validated, hypothesis, or guess",
  "kind-conflict": "Make kind and assertionKind agree on each of these assertions",
};
const gapRequest = (
  def: NonNullable<ReturnType<typeof gap>>,
  items: string[],
  isNative: boolean,
) =>
  agentPrompt(
    isNative,
    `${def.command ? `${def.command} ` : ""}${GAP_ASK[def.id] ?? `Close the gap "${def.label}"`} (gap: ${def.label}; rule: ${def.rule})\n${list(items)}`,
    `Using the ao-kb skill (references/curate.md), ${GAP_ASK[def.id] ?? `close the gap "${def.label}"`} (gap: ${def.label}; rule: ${def.rule}):\n${list(items)}`,
  );

function Gaps({ site, isNative }: { site: Site; isNative: boolean }) {
  const rows = GAPS.map((def) => gap(site, def.id)!).filter((g) => g.count > 0);
  return (
    <Section
      title="Gaps"
      count={rows.filter((g) => !g.sub).length}
      caption="Structural observations Rhizome can prove from the indexed records, each with its rule. A gap is not a defect, a recommendation, or an AO verdict."
      empty={rows.length ? undefined : "No gaps by these rules in the current index."}
    >
      <div className="ak-gaps">
        {rows.map((g) => (
          <div key={g.id} className={`ak-gap${g.sub ? " ak-gap-sub" : ""}`}>
            <span className="ak-gap-count">{g.count.toLocaleString("en-US")}</span>
            <div>
              <ListLink view={`ao-kb.${g.list}`} params={{ gap: g.id }} className="link-title">
                {g.label}
              </ListLink>
              <span className="ak-rule">{g.rule}</span>
              {"values" in g && g.values && Object.keys(g.values).length > 0 && (
                <span className="ak-rule">
                  Recorded values:{" "}
                  {Object.entries(g.values)
                    .sort((a, b) => b[1] - a[1] || cmp(a[0], b[0]))
                    .map(([v, n]) => `${v} ${n}`)
                    .join(", ")}
                </span>
              )}
            </div>
            {!g.sub && <Request label="Request a fix" text={gapRequest(g, g.items, isNative)} />}
          </div>
        ))}
      </div>
    </Section>
  );
}

function ComputedChecksSection({ native }: { native: NativeModelSnapshotResult }) {
  const report = native.thinIce;
  if (!report) return null;
  const findings = report.findings;
  const checkRequest = (f: DeterministicFlag) =>
    agentPrompt(
      native.isNative,
      `/ao-kb:curate Investigate computed check ${f.code} on ${f.subjectRef}: ${f.message}`,
      `Using the ao-kb skill (references/challenge.md), investigate deterministic finding ${f.code} on ${f.subjectRef}: ${f.message}. Propose a fix and write nothing until I confirm.`,
    );
  return (
    <Section
      title="Computed checks"
      count={findings.length}
      caption="Deterministic rule-based checks over model/ records (distinct from authored truth and Agent-as-Judge verdicts)."
      empty={findings.length ? undefined : "No deterministic thin-ice findings in the current model/ graph."}
    >
      {() => (
        <ul className="ak-list">
          {findings.map((f, index) => {
            const subject = native.byId.get(f.subjectRef);
            const subjectRef = subject?.ref;
            const highRisk = f.severity === "critical" || f.severity === "high";
            return (
              <li key={`${f.code}:${f.subjectRef}:${index}`} className="ak-gap">
                <span className={highRisk ? "ak-tag ak-tag-risk" : "ak-tag"}>{f.severity}</span>
                <div>
                  <div className="ak-mrow-head">
                    <span className="ak-key">{f.code}</span>
                    {subjectRef?.notePath && subjectRef.kind ? (
                      <NodeLink node={subjectRef as ViewNodeRef} className="link-title">
                        {subject.name || subject.title || subject.headline || f.subjectRef}
                      </NodeLink>
                    ) : (
                      <span className="ak-path">{f.subjectRef}</span>
                    )}
                  </div>
                  <span className="ak-rule">{f.message}</span>
                </div>
                <Request label="Investigate" text={checkRequest(f)} />
              </li>
            );
          })}
        </ul>
      )}
    </Section>
  );
}

export function GapsTab() {
  const { query, site } = useSite();
  const native = useNativeModelSnapshot();
  useReady(!!site && !native.loading);
  return (
    <main className="ak-page ak-site akc-tab">
      {native.truncated && <Incomplete site={{ incomplete: native.incomplete }} />}
      <SectionBody status={sectionStatus(query)} what="the KB's gaps">
        {() =>
          site && (
            <>
              <Incomplete site={site} />
              {native.hasNativeRecords && <ComputedChecksSection native={native} />}
              <Gaps site={site} isNative={native.isNative} />
            </>
          )
        }
      </SectionBody>
      <Drift />
    </main>
  );
}

// ---- Suggestions & findings, and the curation registries ----
type Doc = Root & {
  status?: string | null;
  recordType?: string | null;
  recordedUpdatedAt?: string | null;
};
type Documents = { submission: Doc[]; curationDocument: Doc[]; conflictRegistry: Doc[] };
export function useReviewDocuments() {
  const query = useGraphQL<Documents>(REVIEW_DOCUMENTS_QUERY);
  const subs = query.data?.submission ?? [];
  const suggestions = subs.filter((s) => s.recordType !== "finding");
  return {
    query,
    suggestions,
    findings: subs.filter((s) => s.recordType === "finding"),
    pending: suggestions.filter((s) => s.status === "pending"),
  };
}

const byStatus = (docs: Doc[]) => {
  const groups = new Map<string, Doc[]>();
  for (const d of docs) {
    const status = d.status ?? "Status not recorded";
    groups.set(status, [...(groups.get(status) ?? []), d]);
  }
  // pending first, then the other recorded statuses by name, each shown verbatim.
  return [...groups].sort(([a], [b]) => +(b === "pending") - +(a === "pending") || cmp(a, b));
};

function DocList({ docs }: { docs: Doc[] }) {
  return (
    <>
      {byStatus(docs).map(([status, rows]) => (
        <div key={status} className="ak-status-group">
          <h3>
            {status} <Count>{rows.length}</Count>
          </h3>
          <ul className="ak-list">
            {rows
              .sort((a, b) => cmp(a.title, b.title) || cmp(a.path, b.path))
              .map((d) => (
                <li key={d.path}>
                  <RefLink record={d} />
                  <span className="ak-path">{d.path}</span>
                </li>
              ))}
          </ul>
        </div>
      ))}
    </>
  );
}

/** The earliest recorded source date, to say when a curation date comes before any source. */
function earliestSource(site?: Site) {
  let first: string | undefined;
  for (const d of site?.dates.values() ?? [])
    if (d.basis === "recorded" && d.date && (!first || d.date < first)) first = d.date;
  return first;
}

export function SuggestionsTab() {
  const { query, suggestions, findings, pending } = useReviewDocuments();
  const { site } = useSite();
  useReady(!!query.data);
  const coverage = typedRootCoverage(query.data);
  const incomplete = (["submission", "curationDocument", "conflictRegistry"] as const).flatMap(
    (root) => {
      const c = coverage?.[root];
      return c?.status === "complete"
        ? []
        : [
            {
              root,
              status: c?.status ?? "not reported",
              returned: c?.returnedCount ?? query.data?.[root].length ?? 0,
            },
          ];
    },
  );
  const curation = [
    ...(query.data?.conflictRegistry ?? []),
    ...(query.data?.curationDocument ?? []),
  ].sort((a, b) => cmp(a.path, b.path));
  const first = earliestSource(site);
  const none = query.data && !suggestions.length && !findings.length;
  return (
    <main className="ak-page ak-site akc-tab">
      {query.data && <Incomplete site={{ incomplete }} />}
      {(none || !query.data) && (
        <Section
          title="Suggestions and findings"
          status={sectionStatus(query)}
          what="suggestions"
          empty={none ? "No suggestions or findings recorded under _improvements/." : undefined}
        >
          {() => null}
        </Section>
      )}
      {suggestions.length > 0 && (
        <Section
          title="Suggestions"
          count={`${pending.length} pending`}
          controls={
            pending.length > 0 && (
              <Request
                label="Request a review"
                text={`/ao-kb:suggest-review Review the ${pending.length} pending ${pending.length === 1 ? "suggestion" : "suggestions"} under _improvements/:\n${list(pending.map((s) => s.path))}`}
              />
            )
          }
        >
          <DocList docs={suggestions} />
        </Section>
      )}
      {findings.length > 0 && (
        <Section title="Findings" count={findings.length}>
          <DocList docs={findings} />
        </Section>
      )}
      {!none && query.data && (
        <p className="ak-footnote">
          Statuses are shown as recorded; pending counts status pending only. Archived submissions
          (_improvements/_archive/) are not listed.
        </p>
      )}
      <Section
        title="Curation registries and reports"
        count={query.data ? curation.length : undefined}
        caption="Every Markdown document directly under .kb/curation/, with the updatedAt it records. A file's modification time is never shown as a curation date."
        status={sectionStatus(query)}
        what="curation documents"
        empty={
          query.data && !curation.length
            ? "No curation documents recorded under .kb/curation/."
            : undefined
        }
      >
        {() => (
          <ul className="ak-list">
            {curation.map((d) => {
              const date = d.recordedUpdatedAt?.slice(0, 10);
              return (
                <li key={d.path}>
                  <RefLink record={d} />
                  <span className="ak-meta">
                    {d.recordedUpdatedAt ? (
                      <>
                        updatedAt recorded in the file: <DateValue value={d.recordedUpdatedAt} />
                        {first &&
                          date &&
                          date < first &&
                          " (earlier than every dated source in this KB)"}
                      </>
                    ) : (
                      "No updatedAt recorded in the file"
                    )}
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </Section>
    </main>
  );
}
