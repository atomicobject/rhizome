// Curation's Gaps & drift tab: what the model's rules find, what is out of step, and what the notes
// leave out, as one list of records to fix. Every request names its records and goes to chat.
import { useEffect } from "react";
import type { ReactNode } from "react";
import { Answer, Leaf, LeafItem, Section, sectionStatus, useMarkReady } from "@rhizome/kit";
import { Files } from "lucide-react";
import {
  capital,
  checkLabel,
  checkSentence,
  plural,
  sentence,
  surfaceLabel,
  words,
} from "./lib/labels.ts";
import { GAPS, gap } from "./lib/site.ts";
import type { OAssertion, OSource, Root, Site } from "./lib/site.ts";
import { cmp } from "./lib/kinds.ts";
import type { DeterministicFlag, NativeModelSnapshotResult } from "./lib/modeling.ts";
import type { ChatItem } from "./lib/selection.ts";
import { incompleteNote, label, useSite } from "./site/data.tsx";
import { NotWritten, NothingFound, useDrift } from "./attention.tsx";
import { AddAll } from "./chat-action.tsx";
import { KindMark, LeafLink, PageLink, RecordLeaf, TypeMark } from "./leaves.tsx";
import { ModelLeaf, RecordName } from "./model-leaf.tsx";
import { RecordMark, listed } from "./model-record.tsx";
import type { Named } from "./model-record.tsx";
import { Problems } from "./problems.tsx";
import type { Problem, ProblemGroup } from "./problems.tsx";

const list = (lines: string[]) => lines.map((l) => `- ${l}`).join("\n");
const SEVERITIES = ["critical", "high", "medium", "low"];
const rank = (severity?: string | null) => SEVERITIES.indexOf((severity ?? "").toLowerCase()) >>> 0;
const nameOfRow = (r: Named & { title?: string | null }) => r.name || r.title || r.headline;

// ---- What the model's rules find

const challenge = (text: string) => `Using the kb skill (references/challenge.md), ${text}`;
const finding = (f: DeterministicFlag) => `${f.code} on ${f.subjectRef}: ${f.message}`;

/** What a check found on this record, where the band's words leave it open. */
function detailOf(f: DeterministicFlag, native: NativeModelSnapshotResult) {
  const d = f.details ?? {};
  const n = f.evidenceRefs.length;
  switch (f.code) {
    case "VIOLATED_INVARIANT": {
      const broken = Number(d.violatingClaimCount ?? n);
      const claim = broken === 1 ? native.byId.get(f.evidenceRefs[0] ?? "") : undefined;
      const name = claim && nameOfRow(claim);
      return name
        ? `Broken by “${name}”`
        : `${plural(broken, "claim")} ${broken === 1 ? "breaks" : "break"} it`;
    }
    case "UNGROUNDED_STEP":
      return n ? "The claims behind it record no source" : "No claim supports it";
    case "CONTESTED_STEP":
      return `${plural(n, "open claim")} ${n === 1 ? "challenges" : "challenge"} it`;
    case "FAILING_OR_UNRUN_CHECK":
    case "STALE_PROOF":
      return d.evalStatus ? `Last run: ${words(String(d.evalStatus))}` : "Never run";
    case "UNVERIFIED_QUOTE":
      return d.status === "mismatch"
        ? "The quote and its source differ"
        : "It names a place in its source, but no verified quote";
  }
  const missing = d.missingSurfaces;
  return Array.isArray(missing) && missing.length
    ? `Missing on ${listed(missing.map((m) => surfaceLabel(String(m))))}`
    : undefined;
}

/** What a finding over several records is called: how many, and what they share. */
function manyName(f: DeterministicFlag, count: number, site: Site | undefined) {
  const { source, scheme } = f.details ?? {};
  if (typeof source === "string") {
    const note = site?.byPath.get(source);
    return `${plural(count, "claim")} citing ${note ? label(note) : source.split("/").pop()}`;
  }
  return `${plural(count, "record")}${scheme ? ` citing passages by ${words(String(scheme))}` : ""}`;
}

function checkRow(
  f: DeterministicFlag,
  native: NativeModelSnapshotResult,
  site: Site | undefined,
): Problem {
  // A finding over several records has no record of its own: name the one it covers, or count them.
  const subject =
    native.byId.get(f.subjectRef) ??
    (f.evidenceRefs.length === 1 ? native.byId.get(f.evidenceRefs[0]) : undefined);
  const paths = Array.isArray(f.details?.samplePaths) ? (f.details.samplePaths as string[]) : [];
  const count = Number(f.details?.count ?? f.evidenceRefs.length);
  const single =
    !subject && count === 1 && paths.length === 1 ? site?.byPath.get(paths[0]) : undefined;
  const name =
    (subject && nameOfRow(subject)) ||
    (single && label(single)) ||
    (native.byId.has(f.subjectRef) || !count ? checkLabel(f.code) : manyName(f, count, site));
  const listedRecords = paths.length ? paths : f.evidenceRefs;
  return {
    // The model dedupes findings on this key, so it names one finding.
    id: `${f.code}|${f.subjectRef}|${f.rule}|${f.message}`,
    name,
    mark: subject ? (
      <RecordMark snap={native} record={subject} />
    ) : (
      <Files size={14} className="ak-faint" />
    ),
    detail: subject || single ? detailOf(f, native) : undefined,
    said: detailOf(f, native) ? `${detailOf(f, native)}.` : f.message,
    severity: f.severity,
    task: {
      label: "Investigate",
      prompt: challenge(
        `investigate deterministic finding ${finding(f)}. Propose a fix and write nothing until I confirm.`,
      ),
    },
    leaf: (about) =>
      subject ? (
        <ModelLeaf snap={native} record={subject} {...about} />
      ) : single && site ? (
        <RecordLeaf path={single.path} site={site} {...about} />
      ) : (
        <Leaf
          kind={checkLabel(f.code)}
          title={name}
          sentence
          facts={about.facts}
          actions={about.ask}
        >
          <Section
            title={listedRecords.length < count ? "Some of them" : "Records"}
            count={listedRecords.length}
          >
            <ul>
              {listedRecords.map((id) => (
                <LeafItem key={id}>
                  {site?.byPath.has(id) ? (
                    <LeafLink record={site.byPath.get(id)!} />
                  ) : native.byId.has(id) ? (
                    <RecordName record={native.byId.get(id)} />
                  ) : (
                    <span className="ak-key">{id}</span>
                  )}
                </LeafItem>
              ))}
            </ul>
          </Section>
        </Leaf>
      ),
  };
}

/** A band per check, the most severe first. */
function checkGroups(native: NativeModelSnapshotResult, site: Site | undefined): ProblemGroup[] {
  const byCode = new Map<string, DeterministicFlag[]>();
  for (const f of native.thinIce?.findings ?? [])
    byCode.set(f.code, [...(byCode.get(f.code) ?? []), f]);
  return [...byCode.values()]
    .map((flags) => flags.sort((a, b) => rank(a.severity) - rank(b.severity)))
    .sort(([a], [b]) => rank(a.severity) - rank(b.severity))
    .map((flags) => ({
      id: flags[0].code,
      title: checkLabel(flags[0].code),
      why: checkSentence(flags[0].code),
      ask: {
        label: `Investigate all ${flags.length.toLocaleString("en-US")}`,
        text: challenge(
          `investigate these deterministic findings. Propose a fix for each and write nothing until I confirm:\n${list(flags.map(finding))}`,
        ),
      },
      rows: flags.map((f) => checkRow(f, native, site)),
    }));
}

// ---- What the notes leave out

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
type Gap = NonNullable<ReturnType<typeof gap>>;
const gapRequest = (def: Gap, items: string[]) =>
  `Using the kb skill (${def.command ?? "references/curate.md"}), ${GAP_ASK[def.id] ?? `close the gap "${def.label}"`} (gap: ${def.label}; rule: ${def.rule}):\n${list(items)}`;
const LIST_NAME = { assertions: "Claims", concepts: "Topics", sources: "Sources" };

/** What one record's gap is, where records in the same band differ. */
function gapDetail(site: Site, id: string, r: Root) {
  const a = r as OAssertion;
  switch (id) {
    case "source-no-recorded-date": {
      const d = site.dates.get(r.path);
      return d?.unreadable
        ? "Records a date that cannot be read"
        : d?.basis === "file"
          ? "Dated only by its file name"
          : "No date at all";
    }
    case "extraction-unresolved": {
      const n = site.extraction.get(r.path)?.unresolved.length ?? 0;
      return `${n} of ${plural((r as OSource).extractedAssertionIds?.length ?? n, "extracted claim")} ${n === 1 ? "matches" : "match"} nothing`;
    }
    case "confidence-other":
      return a.confidence ? `Recorded as “${a.confidence}”` : "None recorded";
    case "kind-conflict":
      return `Recorded as ${words(a.kind)} and as ${words(a.legacyKind)}`;
  }
}

function gapGroups(site: Site): ProblemGroup[] {
  const all = GAPS.map((def) => gap(site, def.id)!).filter((g) => g.count > 0);
  return all
    .filter((g) => !g.sub)
    .map((g) => {
      const page = `kb.${g.list}`;
      // The kinds of undated source each have their own list.
      const parts = g.id === "source-no-recorded-date" ? all.filter((s) => s.sub) : [];
      const values = "values" in g && g.values ? Object.entries(g.values) : [];
      const why: ReactNode = (
        <>
          {g.rule}
          {parts.length > 0 && " All of them: "}
          {parts.map((s, i) => (
            <span key={s.id}>
              {i > 0 && ", "}
              <PageLink view={page} params={{ gap: s.id }}>
                {s.label}
              </PageLink>{" "}
              {s.count}
            </span>
          ))}
          {parts.length > 0 && "."}
          {values.length > 0 &&
            ` Recorded values: ${values
              .sort((a, b) => b[1] - a[1] || cmp(a[0], b[0]))
              .map(([v, n]) => `${v} ${n}`)
              .join(", ")}.`}
        </>
      );
      return {
        id: g.id,
        title: g.label,
        why,
        link: (
          <PageLink view={page} params={{ gap: g.id }}>
            {LIST_NAME[g.list]}
          </PageLink>
        ),
        ask: { label: `Fix all ${g.items.length}`, text: gapRequest(g, g.items) },
        rows: g.items.map((path): Problem => {
          const r = site.byPath.get(path)!;
          return {
            id: `${g.id}:${path}`,
            name: label(r),
            mark:
              g.list === "assertions" ? (
                <KindMark kind={(r as OAssertion).kind} />
              ) : (
                <TypeMark type={g.list === "concepts" ? "Concept" : "Source"} />
              ),
            detail: gapDetail(site, g.id, r),
            task: { label: "Fix", prompt: gapRequest(g, [path]) },
            leaf: (about) => <RecordLeaf path={path} site={site} {...about} />,
          };
        }),
      };
    });
}

/** `native` is the page's model snapshot: read and audited once for the tab and its count. */
export function GapsTab({ native }: { native: NativeModelSnapshotResult }) {
  const { query, site } = useSite();
  const drift = useDrift(site);
  const markReady = useMarkReady();
  // One list, so it waits for every read that decides its first rows; a drift read that failed
  // leaves out its own rows and says so.
  const settled = !native.loading && !drift.queries.some((q) => q.isPending);
  const status = settled
    ? sectionStatus(query)
    : sectionStatus(query, { ...query, isPending: true });
  useEffect(() => {
    if (site && settled) markReady();
  }, [site, settled, markReady]);
  const checks = native.hasNativeRecords ? checkGroups(native, site) : [];
  const gaps = site ? gapGroups(site) : [];
  const steps = drift.groups.filter((g) => !g.settled);
  const count = (groups: ProblemGroup[]) => groups.reduce((n, g) => n + g.rows.length, 0);
  const severe = checks.flatMap((g) => g.rows).filter((r) => rank(r.severity) < 2);
  const failed = drift.queries.filter((q) => q.error);
  const notes = [
    native.error &&
      `The model could not be read, so its checks are missing: ${native.error.message}`,
    native.truncated && incompleteNote(native),
    site && incompleteNote(site),
    failed.length > 0 && `What is out of step could not be read: ${failed[0].error?.message}`,
    ...drift.notes,
  ].filter((note) => typeof note === "string");
  const found = [
    count(checks) > 0 &&
      `${plural(count(checks), "check")} on the model ${count(checks) === 1 ? "needs" : "need"} a look${severe.length ? `, ${severe.length} of them severe` : ""}`,
    count(steps) > 0 &&
      `${plural(count(steps), "record")} ${count(steps) === 1 ? "is" : "are"} out of step`,
    count(gaps) > 0 &&
      `${plural(count(gaps), "gap")} ${count(gaps) === 1 ? "is" : "are"} left in the notes`,
  ].filter((part) => typeof part === "string");
  const [first, ...rest] = found;
  const items = [...checks, ...steps, ...gaps].flatMap((g) =>
    g.rows.flatMap((r): ChatItem[] =>
      r.task ? [{ id: r.id, title: r.name, task: r.task.label, prompt: r.task.prompt }] : [],
    ),
  );
  return (
    <Problems
      label="Gaps and drift"
      what="gaps and drift"
      groups={[...checks, ...steps, ...gaps, ...drift.groups.filter((g) => g.settled)]}
      status={status}
      partial={notes.length > 0 && notes.join(" ")}
      onRetry={
        native.error || failed.length || drift.onRetry
          ? () => {
              if (native.error) native.query.refetch();
              for (const q of failed) q.refetch();
              drift.onRetry?.();
            }
          : undefined
      }
      answer={
        settled &&
        first && (
          <Answer
            verdict={`${first}.`}
            action={<AddAll items={items.slice(0, count(checks) || undefined)} />}
          >
            {rest.length > 0 && `${capital(rest.join(", and "))}.`}
            {drift.reading && " Still comparing the product model."}
          </Answer>
        )
      }
      foot={drift.notWritten > 0 && <NotWritten n={drift.notWritten} />}
    >
      <NothingFound
        drift={drift}
        title="Nothing to fix"
        unread={[
          (!!native.error || native.truncated) && "the model's checks",
          !!site?.incomplete.length && "gaps in the notes",
        ]}
      >
        Every check passes.{" "}
      </NothingFound>
    </Problems>
  );
}
