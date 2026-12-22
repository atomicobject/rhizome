// The All notes Briefing (SPEC-0117 US5): what validation found across the
// whole vault, named and counted, then the work in an active stage and what
// changed. A row about findings opens the notes behind it on the leaf, with
// what fixes them and the exact set in Problems. Reads, all through public
// APIs, each failing and retrying apart from the others:
//
// - the published validation generation (`useValidationSummaries`) and
//   `POST /api/v1/validation/groups` for issues by check, code, and variant,
//   untyped and ambiguous notes included; the open row's own findings from
//   `GET /api/v1/validation/diagnostics`;
// - the aggregate's members part, type documentation, and one GraphQL query
//   for each type's newest records in an active lifecycle value;
// - `GET /api/v1/ontology/types/__all__?limit=N` for the newest notes.
import {
  Answer,
  LeafAction,
  LeafItem,
  Mark,
  StatusMark,
  openCollection,
  openIssues,
  openView,
  useGraphQL,
  useTypeColors,
  useTypeDocs,
  useValidationSummaries,
  validationScopeKey,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowUpRight,
  CircleAlert,
  Ellipsis,
  History,
  ListChecks,
  Tags,
  TriangleAlert,
  Unlink,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useMemo, useState, type ReactNode } from "react";

import {
  isNumber,
  isJsonObject,
  isString,
  parseRecords,
  type JsonObject,
  type JsonValue,
  type ParsedRecord,
} from "./api.ts";
import {
  BriefingLedger,
  ListLeaf,
  RecordLeaf,
  labelFrom,
  pathLines,
  type Item,
  type Line,
  type LineBand,
  type TypeLabel,
} from "./briefing-ledger.tsx";
import { ageOf, dayBands, glyph, noteWords, quietAges, savedLine } from "./briefing-lines.tsx";
import { lower, plural, readableTitle } from "./briefing-parts.tsx";
import "./components.tsx";
import { foldedCounts, issueLead, issueSections, type IssueSection } from "./issue-sections.ts";
import { caseNotes, issueKind, parseFindings } from "./issue-text.ts";
import { getJSON, refetchFailedTypeDocs } from "./load.ts";
import { fileTitle } from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";
import {
  blockStatus,
  readOf,
  useAggregatePart,
  useTypeSummaries,
  type BlockStatus,
  type Read,
} from "./scope-load.ts";
import { checkedPhrase, useCheckedTime } from "./validation-freshness.tsx";
import {
  MOTION_READ,
  RECENT_NOTES,
  activeRecordsQuery,
  motionNote,
  motionTypes,
  parseIssueGroups,
  parseRecentNotes,
  type IssueGroup,
  type MotionType,
  type RecentNote,
} from "./workspace-activity.ts";

/** Checks with a band of their own; the rest take one row each. */
const CHECK_BANDS = 3;

/** Active records listed before one row stands for the rest. */
const ACTIVE_ROWS = 8;

/** Findings read for the open row. */
const CASE_FINDINGS = 50;

type Labels = ReturnType<typeof useTypeSummaries>["data"];

const GLOBAL = [{ kind: "global" as const }];

const fmt = (count: number) => count.toLocaleString("en-US");

/** "EffortNote · status" with the type's own label: "effort note · status". */
function withTypeLabel(group: IssueGroup, labels: Labels): IssueGroup {
  const [type, field] = group.label.split(" · ");

  return field && labels?.has(type)
    ? { ...group, label: `${lower(labelFrom(labels, type))} · ${field}` }
    : group;
}

/** A generation-bound read answered 410 Gone: a newer generation replaced it. */
class GenerationExpired extends Error {}

async function postJSON(path: string, body: JsonObject, signal: AbortSignal): Promise<JsonValue> {
  const response = await fetch(path, {
    method: "POST",
    signal,
    headers: { accept: "application/json", "content-type": "application/json" },
    body: JSON.stringify(body),
  });

  if (response.status === 410) throw new GenerationExpired(`${path} answered 410`);

  if (!response.ok) throw new Error(`${path} answered ${response.status}`);

  return response.json();
}

/** The published run's issues by check, code, and variant, with the reads behind them. */
function useIssueGroups() {
  const queryClient = useQueryClient();
  const validation = useValidationSummaries(GLOBAL);
  const generation = validation.generation ?? 0;
  const { refreshGeneration } = validation;

  const groups = useQuery({
    queryKey: ["group-views", "issue-groups", generation],
    queryFn: async ({ signal }) =>
      parseIssueGroups(
        await postJSON(
          "/api/v1/validation/groups",
          { generation, scope: { kind: "global" } },
          signal,
        ),
      ),
    enabled: generation > 0,
    retry: (failures, error) => !(error instanceof GenerationExpired) && failures < 3,
  });

  // An expired generation means a newer one was published: reread it once,
  // and the new generation keys a fresh read.
  const expired = groups.error instanceof GenerationExpired;

  useEffect(() => {
    if (expired) void refreshGeneration();
  }, [expired, refreshGeneration]);

  const reads: Read[] = [
    {
      pending: validation.isLoading,
      error: validation.error,
      retry: () =>
        queryClient.refetchQueries({
          predicate: (query) =>
            query.state.status === "error" && query.queryKey.includes("validation"),
        }),
    },
    ...(generation > 0
      ? [
          {
            ...readOf(groups),
            retry: async () => {
              if (expired) await refreshGeneration();

              await groups.refetch();
            },
          },
        ]
      : []),
  ];

  const list = groups.data ?? [];
  const summary = validation.summaries.get(validationScopeKey(GLOBAL[0]));

  return {
    status: blockStatus(reads),
    generation,
    health: validation.health,
    groups: list,
    total: list.reduce((sum, group) => sum + group.issueCount, 0),
    files: summary?.affectedFileCount,
  };
}

type IssueGroups = ReturnType<typeof useIssueGroups>;

/* ---- Findings ---- */

/** A check and code in Problems; one variant of it when named. */
type Case = { check: string; code: string | null; variant: string | null };

const inspect = ({ check, code, variant }: Case) =>
  openIssues({ kind: "group", check, code: code ?? "", variant: variant ?? "" });

const KIND_ICONS = {
  unknown_declared_type: Tags,
  declared_type_mismatch: Tags,
  broken_note_link: Unlink,
  broken_heading_link: Unlink,
  broken_block_link: Unlink,
  missing_required_field: TriangleAlert,
} satisfies Record<string, LucideIcon>;

const kindIcon = (code: string | null): LucideIcon =>
  // SAFETY: `in` checked that code is one of KIND_ICONS' keys.
  (code && code in KIND_ICONS ? KIND_ICONS[code as keyof typeof KIND_ICONS] : null) ?? CircleAlert;

/** The notes behind one row of findings, read when the row opens. */
function CaseLeaf({
  generation,
  of,
  count,
  title,
  section,
}: {
  generation: number;
  of: Case;
  count: number;
  title: string;
  section: IssueSection;
}) {
  const kind = issueKind(of.check, of.code);

  const read = useQuery({
    queryKey: ["group-views", "case", generation, of],
    queryFn: async ({ signal }) => {
      const params = new URLSearchParams({
        generation: String(generation),
        check: of.check,
        limit: String(CASE_FINDINGS),
      });

      if (of.code) params.set("code", of.code);

      if (of.variant) params.set("variant", of.variant);

      const page = await getJSON(`/api/v1/validation/diagnostics?${params}`, signal);

      return {
        notes: caseNotes(parseFindings(page), of.variant),
        more: isJsonObject(page) && isString(page.nextCursor) && page.nextCursor !== "",
      };
    },
  });

  const notes = read.data?.notes ?? [];
  const hint = kind.hint(count);

  const items = notes.map(({ path, detail, line, findings }): Item => {
    const name = fileTitle(path);

    return {
      key: path,
      title: readableTitle(name) ?? name,
      path,
      detail: detail ?? path,
      note: findings > 1 ? `${findings} findings` : line && `line ${line}`,
    };
  });

  return (
    <ListLeaf
      kind={kind.title}
      title={title}
      lead={
        <>
          {kind.about && <p>{kind.about}</p>}
          {hint && <p>{hint}</p>}
        </>
      }
      items={items}
      actions={
        <>
          <LeafAction icon={glyph(ListChecks)} shortcut="Enter" onClick={() => inspect(of)}>
            {count === 1 ? "Open it in Problems" : `Open ${fmt(count)} in Problems`}
          </LeafAction>
          {count < section.issueCount && (
            <LeafAction
              icon={glyph(ListChecks)}
              shortcut="P"
              onClick={() => inspect({ ...of, variant: null })}
            >
              All {fmt(section.issueCount)}
            </LeafAction>
          )}
        </>
      }
      ask={`${title}. ${kind.about} Help me fix ${count === 1 ? "it" : "them"}:\n${pathLines(notes.map(({ path }) => path))}`}
    >
      {read.isPending && <p className="gv-leaf-note">Reading the notes…</p>}
      {read.isError && (
        <p className="gv-leaf-note" role="alert">
          Could not read these notes.{" "}
          <button type="button" className="rz-text-button" onClick={() => void read.refetch()}>
            Retry
          </button>
        </p>
      )}
      {read.data?.more && (
        <p className="gv-leaf-note">The first {CASE_FINDINGS} findings. Problems lists them all.</p>
      )}
    </ListLeaf>
  );
}

/**
 * Cases as a leaf lists them, each opening its own set in Problems. The
 * roll-up of variants past the API's limit has no key to filter by, so it
 * opens nothing of its own instead of claiming the whole check.
 */
const caseItems = (groups: readonly IssueGroup[]): Item[] =>
  groups.map((group) =>
    group.variant === null && group.otherVariants > 0
      ? {
          key: group.key,
          title: `${fmt(group.otherVariants)} more ${group.otherVariants === 1 ? "name" : "names"}`,
          note: fmt(group.issueCount),
        }
      : {
          key: group.key,
          title: group.label,
          note: fmt(group.issueCount),
          onOpen: () => inspect(group),
        },
  );

/** Several cases of one check behind a row. */
function CasesLeaf({
  section,
  groups,
  title,
}: {
  section: IssueSection;
  groups: readonly IssueGroup[];
  title: string;
}) {
  const kind = issueKind(section.check, section.code);

  return (
    <ListLeaf
      kind={kind.title}
      title={title}
      lead={
        <>
          {kind.about && <p>{kind.about}</p>}
          <p>Each one opens its own findings in Problems.</p>
        </>
      }
      items={caseItems(groups)}
      actions={
        <LeafAction
          icon={glyph(ListChecks)}
          shortcut="P"
          onClick={() => inspect({ ...section, variant: null })}
        >
          All {fmt(section.issueCount)} in Problems
        </LeafAction>
      }
      ask={`${title}. ${kind.about} Help me work through them:\n${groups.map((group) => `- ${group.label}: ${group.issueCount}`).join("\n")}`}
    />
  );
}

/** "7 other type names", or "15 other broken note links" when each sits in its own place. */
function foldedTitle(section: IssueSection) {
  const kind = issueKind(section.check, section.code);
  const { issues, variants, singles } = foldedCounts(section);
  const other = section.leaders.length > 0 ? "other " : "";

  return kind.foldBy === "variants" && singles
    ? `${fmt(variants)} ${other}${kind.variantNoun[1]}`
    : `${fmt(issues)} ${other}${lower(kind.title)}`;
}

/** One check and code: the cases worth naming, then the rest behind one row. */
function sectionLines(section: IssueSection, generation: number): Line[] {
  const kind = issueKind(section.check, section.code);
  const mark = glyph(kindIcon(section.code));

  const caseLine = (group: IssueGroup, title: string): Line => ({
    id: `case:${group.key}`,
    title,
    detail: kind.hint(group.issueCount) || kind.about || undefined,
    mark,
    leaf: () => (
      <CaseLeaf
        generation={generation}
        of={group}
        count={group.issueCount}
        title={title}
        section={section}
      />
    ),
  });

  const folded = foldedTitle(section);

  return [
    ...section.leaders.map((group) =>
      caseLine(group, kind.row(group.label, group.issueCount, group.affectedFileCount)),
    ),
    ...(section.folded.length > 0
      ? [
          {
            id: `cases:${section.key}`,
            title: folded,
            detail: section.folded
              .map((group) => group.label)
              .slice(0, 4)
              .join(", "),
            mark: glyph(Ellipsis),
            leaf: () => <CasesLeaf section={section} groups={section.folded} title={folded} />,
          },
        ]
      : []),
    ...(section.rest
      ? [
          caseLine(
            section.rest,
            section.leaders.length + section.folded.length > 0
              ? `${fmt(section.rest.issueCount)} without a specific ${kind.variantNoun[0]}`
              : `${fmt(section.rest.issueCount)} ${plural(section.rest.issueCount, lower(kind.one), lower(kind.title))}`,
          ),
        ]
      : []),
  ];
}

/** A check past the first few, as one row with all its cases. */
function sectionLine(section: IssueSection, generation: number): Line {
  const lines = sectionLines(section, generation);

  if (lines.length === 1) return lines[0];
  const kind = issueKind(section.check, section.code);
  const title = `${fmt(section.issueCount)} ${lower(kind.title)}`;

  return {
    id: `check:${section.key}`,
    title,
    detail: kind.about || undefined,
    mark: glyph(kindIcon(section.code)),
    leaf: () => (
      <CasesLeaf
        section={section}
        groups={[...section.leaders, ...section.folded, ...(section.rest ? [section.rest] : [])]}
        title={title}
      />
    ),
  };
}

function issueBands(sections: readonly IssueSection[], generation: number): LineBand[] {
  // One check left over takes its own band rather than one called "Other checks".
  const own = sections.length <= CHECK_BANDS + 1 ? sections.length : CHECK_BANDS;
  const others = sections.slice(own);

  return [
    ...sections.slice(0, own).map((section) => ({
      key: section.key,
      title: issueKind(section.check, section.code).title,
      count: section.issueCount,
      lines: sectionLines(section, generation),
    })),
    {
      key: "other-checks",
      title: "Other checks",
      count: others.reduce((sum, section) => sum + section.issueCount, 0),
      lines: others.map((section) => sectionLine(section, generation)),
    },
  ];
}

/* ---- The answer ---- */

/** Reruns validation. The server's event brings the new result in. */
function useRefresh(running: boolean) {
  const [asked, setAsked] = useState(false);
  const [failed, setFailed] = useState<string | null>(null);

  const refresh = async () => {
    setAsked(true);
    setFailed(null);

    try {
      const response = await fetch("/api/v2/validate/refresh", { method: "POST" });

      if (!response.ok) throw new Error(`validation refresh answered ${response.status}`);
    } catch (error) {
      setFailed(error instanceof Error ? error.message : String(error));
    } finally {
      setAsked(false);
    }
  };

  return { busy: asked || running, failed, refresh };
}

const isCurrent = (health: IssueGroups["health"]) =>
  health === "current_clean" || health === "current_issues";

/** When validation last ran, whether that run still holds, and a way to run it again. */
function Checked({ issues, children }: { issues: IssueGroups; children?: ReactNode }) {
  const checked = useCheckedTime();
  const { busy, failed, refresh } = useRefresh(issues.health === "running");

  return (
    <>
      <p className="gv-answer-note">
        {checked ? `Checked ${checkedPhrase(checked)}.` : "Not checked yet."}
        {issues.generation > 0 &&
          !isCurrent(issues.health) &&
          " That run is old or unfinished."}{" "}
        {busy ? (
          <span role="status">Checking again…</span>
        ) : (
          <button type="button" className="rz-text-button" onClick={() => void refresh()}>
            Check again
          </button>
        )}
        {children}
      </p>
      {failed && (
        <p className="gv-answer-note" role="alert">
          Could not check again: {failed}
        </p>
      )}
    </>
  );
}

const unsure = (label: string) => <Mark fill="dashed" color="var(--warning)" label={label} />;

function WorkspaceAnswer({
  issues,
  sections,
  noteCount,
}: {
  issues: IssueGroups;
  sections: readonly IssueSection[];
  /** Notes in the vault; null until the list is read. */
  noteCount: number | null;
}) {
  const { status, generation, health, total, files } = issues;

  if (status.status === "loading")
    return (
      <Answer verdict="Reading the last validation run…" mark={<Mark fill="dashed" label="" />} />
    );

  if (status.status === "error")
    return (
      <Answer verdict="Could not read the last validation run." mark={unsure("Not read")}>
        The vault may have issues this page does not show.{" "}
        <button type="button" className="rz-text-button" onClick={status.retry}>
          Retry
        </button>
      </Answer>
    );

  if (noteCount === 0)
    return (
      <Answer verdict="No notes yet." mark={<Mark fill="dashed" label="Empty" />}>
        Add a Markdown file to the vault and it appears here.
      </Answer>
    );

  const checkedNote = <Checked issues={issues} />;

  if (generation === 0)
    return (
      <Answer
        verdict="Validation has not finished a run yet."
        mark={unsure("Not checked")}
        after={checkedNote}
      >
        Its findings appear here when it does.
      </Answer>
    );

  const current = isCurrent(health);

  if (total === 0)
    return current ? (
      <Answer
        verdict="No validation issues."
        mark={<Mark fill="done" color="var(--success)" label="Checked" />}
        after={checkedNote}
      >
        {noteCount
          ? `${fmt(noteCount)} ${plural(noteCount, "note passes", "notes pass")} the vault's checks.`
          : "Nothing needs fixing."}
      </Answer>
    ) : (
      <Answer verdict="Validation is out of date." mark={unsure("Out of date")} after={checkedNote}>
        The last run found nothing, but it may have missed issues.
      </Answer>
    );

  const { focus, share, noun, advice, summary } = issueLead(sections, total);

  return (
    <Answer
      verdict={`${fmt(total)} validation ${plural(total, "issue", "issues")}${
        files ? ` in ${fmt(files)} ${plural(files, "file", "files")}` : ""
      }.`}
      mark={<TriangleAlert size={16} strokeWidth={1.75} className="gv-warn" aria-hidden />}
      after={
        <Checked issues={issues}>
          {" · "}
          <button type="button" className="rz-text-button" onClick={() => openIssues()}>
            {total === 1 ? "See it" : `See all ${fmt(total)}`} in Problems
          </button>
        </Checked>
      }
    >
      {focus ? (
        <>
          {share} concern the same {noun}, <code className="gv-leaf-code">{focus.label}</code>.{" "}
          {advice}
        </>
      ) : (
        summary
      )}
    </Answer>
  );
}

/* ---- Active work ---- */

type Active = { entry: MotionType; record: ParsedRecord };

/** The newest records in an active stage, any type, and how many there are. */
function useActive() {
  const queryClient = useQueryClient();
  const members = useAggregatePart("members");
  // While the index rebuilds, its figures are empty: read nothing until it finishes.
  const rebuilding = members.data?.facts.rebuilding ?? false;
  const figures = rebuilding ? undefined : members.data?.members;

  const names = useMemo(
    () =>
      figures
        ? [...figures.types.values()].flatMap((type) =>
            type.lifecycle && type.count ? [type.name] : [],
          )
        : [],
    [figures],
  );

  const docs = useTypeDocs(names);
  const docsReady = names.every((name) => docs.docs[name] !== undefined);

  const types = useMemo(
    () => (figures && docsReady ? motionTypes(figures, docs.docs) : []),
    [figures, docsReady, docs.docs],
  );

  const document = activeRecordsQuery(types);

  const read = useGraphQL<JsonObject>(document, undefined, {
    enabled: document !== "",
    partial: true,
  });

  const active = useMemo((): Active[] => {
    if (!read.data) return [];

    const { pages } = parseRecords(
      read.data,
      types.flatMap((entry) => docs.docs[entry.type] ?? []),
    );

    return types
      .flatMap((entry) =>
        (pages.get(entry.type)?.records ?? []).map((record) => ({ entry, record })),
      )
      .sort((a, b) => (b.record.updatedAt ?? 0) - (a.record.updatedAt ?? 0));
  }, [read.data, types, docs.docs]);

  const status = blockStatus([
    members.read,
    {
      pending: !rebuilding && (!figures || (!docsReady && !docs.error)),
      error: docs.error,
      retry: () => refetchFailedTypeDocs(queryClient),
    },
    ...(document ? [readOf(read)] : []),
  ]);

  // A read that stopped short of its limit is the whole count; past it, the lifecycle's figure is.
  const counted = types.map((entry) => {
    const found = active.filter((item) => item.entry === entry).length;

    return { ...entry, found, total: found < MOTION_READ ? found : Math.max(found, entry.total) };
  });

  return { status, rebuilding, types: counted, active };
}

/* ---- Recent notes ---- */

function useRecentNotes() {
  const read = useQuery({
    queryKey: ["group-views", "recent-notes", RECENT_NOTES],
    queryFn: ({ signal }) =>
      getJSON(`/api/v1/ontology/types/__all__?limit=${RECENT_NOTES}`, signal),
    select: (json) => ({
      notes: parseRecentNotes(json),
      count: isJsonObject(json) && isNumber(json.count) ? json.count : null,
    }),
  });

  return { ...read, status: blockStatus([readOf(read)]) };
}

/* ---- The page ---- */

const isLoading = ({ status }: BlockStatus) => status === "loading";

export default function WorkspaceBriefing(_props: ViewModuleProps) {
  const issues = useIssueGroups();
  const work = useActive();
  const recent = useRecentNotes();
  const summaries = useTypeSummaries();
  const colors = useTypeColors();
  const remembered = useRememberedOpen("briefing.expanded");
  const page = { now: Date.now(), remembered };
  const labels = summaries.data;

  const sections = useMemo(
    () => issueSections(issues.groups.map((group) => withTypeLabel(group, labels))),
    [issues.groups, labels],
  );

  const labelOf: TypeLabel = (type) => labelFrom(labels, type);

  const pluralOf = (type: string) => labels?.get(type)?.pluralLabel ?? type;
  const colorOf = (type: string | null) => (type ? colors(type) : undefined);

  const typeMark = (type: string | null) => (
    <Mark kind="type" fill={type ? "solid" : "ring"} color={colorOf(type)} label={labelOf(type)} />
  );

  const subjectOf = ({ ref, title, type, updatedAt }: ParsedRecord | RecentNote) => ({
    ref,
    title,
    type,
    typeLabel: labelOf(type),
    updatedAt,
    color: colorOf(type),
  });

  const recentLine = (note: RecentNote, when: ReactNode): Line => ({
    id: note.path,
    node: note.ref,
    title: note.title,
    // An untyped note says nothing of itself in this list, so its folder places it.
    detail: note.type ? undefined : note.folder.split("/").slice(-2).join("/") || undefined,
    mark: typeMark(note.type),
    kind: labelOf(note.type),
    when,
    leaf: () => <RecordLeaf subject={subjectOf(note)} labelOf={labelOf} />,
  });

  const notes = recent.data?.notes ?? [];
  // A full read may stop inside a save, so its last row and day are lower bounds.
  const cut = notes.length >= RECENT_NOTES ? notes.at(-1) : undefined;

  const activeTotal = work.types.reduce((sum, type) => sum + type.total, 0);

  const ages = quietAges(
    work.active.map(({ record }) => record),
    page.now,
  );

  const active = activeLines({ ...work, total: activeTotal, ages, subjectOf, labelOf, pluralOf });
  // A note listed as active is not listed again as changed.
  const listed = new Set(active.map((line) => line.record));

  const changes = dayBands<RecentNote>(
    notes.filter((note) => !listed.has(note.path)),
    (note) => note.updatedAt,
    page,
    ({ time, items }, when) =>
      items.length === 1
        ? recentLine(items[0], when)
        : savedLine({
            time,
            noun: `${cut && items.includes(cut) ? "At least " : ""}${items.length} notes`,
            items: items.map((note) => ({
              key: note.path,
              title: note.title,
              node: note.ref,
              mark: typeMark(note.type),
              note: labelOf(note.type),
            })),
            kinds: [...new Set(items.map((note) => labelOf(note.type)))],
            subject: "All notes",
            paths: items.map((note) => note.path),
            when,
          }),
  );

  // The three reads fail apart: a failed one is named above what did load.
  const failed = [
    { what: "active work", status: work.status },
    { what: "recent changes", status: recent.status },
  ].flatMap(({ what, status }) => (status.status === "error" ? [{ what, status }] : []));

  // The list fills from the top, so a slow read never moves a row that is already there.
  const reading = {
    issues: isLoading(issues.status) || isLoading(blockStatus([summaries.read])),
    active: isLoading(work.status),
    changes: isLoading(work.status) || isLoading(recent.status),
  };

  const retryAll = () => {
    for (const { status } of failed) status.retry();
  };

  const status: BlockStatus = reading.issues ? { status: "loading" } : { status: "ready" };

  return (
    <BriefingLedger
      label="All notes briefing"
      typed
      status={status}
      partial={
        failed.length > 0
          ? `Could not load ${failed.map(({ what }) => what).join(" or ")}.`
          : work.rebuilding
            ? "The index is rebuilding. Active work appears when it finishes."
            : undefined
      }
      onRetry={failed.length > 0 ? retryAll : undefined}
      answer={() => (
        <WorkspaceAnswer
          issues={issues}
          sections={sections}
          noteCount={recent.data?.count ?? null}
        />
      )}
      bands={[
        ...issueBands(sections, issues.generation),
        {
          key: "active",
          title: "Active",
          count: reading.active ? undefined : activeTotal,
          note: ages.note,
          lines: reading.active ? [] : active,
          reading: reading.active,
        },
        ...(reading.changes
          ? [{ key: "changed", title: "Recently changed", lines: [], reading: true }]
          : changes),
        {
          key: "more",
          title: "Before these",
          lines: cut && !reading.changes ? [homeLine(notes.length)] : [],
        },
      ]}
    />
  );
}

/** Active records, newest change first, then one row for the rest and the types that have more. */
function activeLines({
  active,
  types,
  total,
  ages,
  subjectOf,
  labelOf,
  pluralOf,
}: {
  active: readonly Active[];
  types: readonly (MotionType & { found: number })[];
  total: number;
  ages: ReturnType<typeof quietAges>;
  subjectOf: (record: ParsedRecord) => Parameters<typeof RecordLeaf>[0]["subject"];
  labelOf: TypeLabel;
  pluralOf: (type: string) => string;
}): Line[] {
  const stage = ({ entry, record }: Active) => {
    const value = record.values.get(entry.field);

    return isString(value) ? (
      <StatusMark value={value} values={entry.values} hideLabel />
    ) : undefined;
  };

  const line = (item: Active): Line => {
    const { entry, record } = item;
    const note = motionNote(entry, record.values);

    return {
      id: `active:${record.key}`,
      record: record.key,
      node: record.ref,
      title: record.title,
      detail: note ? noteWords(note) : undefined,
      mark: stage(item),
      kind: labelOf(entry.type),
      when: ages.when(record),
      leaf: () => (
        <RecordLeaf subject={subjectOf(record)} labelOf={labelOf} finding={ages.finding(record)} />
      ),
    };
  };

  if (total <= ACTIVE_ROWS + 1) return active.map(line);
  const rest = active.slice(ACTIVE_ROWS);
  const hidden = total - ACTIVE_ROWS;
  const title = `${fmt(hidden)} more active ${plural(hidden, "record", "records")}`;

  // A type past the read's limit opens its own page for the rest.
  const more = types.filter((entry) => entry.total > entry.found);

  return [
    ...active.slice(0, ACTIVE_ROWS).map(line),
    {
      id: "more:active",
      title,
      detail: types
        .filter((entry) => entry.total > 0)
        .map(
          (entry) =>
            `${fmt(entry.total)} ${lower(entry.total === 1 ? labelOf(entry.type) : pluralOf(entry.type))}`,
        )
        .join(", "),
      mark: glyph(Ellipsis),
      leaf: () => (
        <ListLeaf
          kind="All notes"
          title={title}
          lead="In an active lifecycle stage, newest change first."
          items={rest.map((item) => ({
            key: item.record.key,
            title: item.record.title,
            node: item.record.ref,
            mark: stage(item),
            note: ageOf(item.record),
          }))}
        >
          {more.length > 0 && (
            <ul>
              {more.map((entry) => (
                <LeafItem key={entry.type} note={`${fmt(entry.total)} active`}>
                  <button
                    type="button"
                    className="rz-text-button"
                    onClick={() => openCollection(entry.type)}
                  >
                    Open {lower(pluralOf(entry.type))}
                  </button>
                </LeafItem>
              ))}
            </ul>
          )}
        </ListLeaf>
      ),
    },
  ];
}

/** The way to changes older than the ones read: All notes' Home, in its catch-up mode. */
const homeLine = (count: number): Line => ({
  id: "more:changes",
  title: "Everything changed recently",
  detail: `The ${count} newest notes are above`,
  mark: glyph(History),
  leaf: () => (
    <ListLeaf
      kind="All notes"
      title="Everything changed recently"
      lead={`This page lists the ${count} notes changed most recently. Home lists the ones before them, by day.`}
      items={[]}
      actions={
        <LeafAction
          icon={glyph(ArrowUpRight)}
          shortcut="Enter"
          onClick={() => openView("builtin:home", { kind: "workspace" }, { home: "recent" })}
        >
          Open recent changes
        </LeafAction>
      }
    />
  ),
});
