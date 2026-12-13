// The All notes Briefing (SPEC-0117 US5): what validation found across the
// whole vault, named and counted, with each case opening its exact set in
// Problems; then work in motion. The side column says when validation ran,
// what changed lately, and what each check covers. Each block paints its
// heading at once and loads, fails, and retries on its own. Reads, all through
// public APIs:
//
// - the published validation generation (`useValidationSummaries`) and
//   `POST /api/v1/validation/groups` for issues by check, code, and variant,
//   untyped and ambiguous notes included;
// - the aggregate's members part, type documentation, and one GraphQL query
//   for each type's newest records in an active lifecycle value;
// - `GET /api/v1/ontology/types/__all__?limit=N` for the newest notes.
import {
  RelativeTime,
  StatusMark,
  openCollection,
  openIssues,
  openNode,
  openView,
  useGraphQL,
  useTypeDocs,
  useValidationSummaries,
  validationScopeKey,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  ArrowUpRight,
  ChevronDown,
  ChevronRight,
  CircleAlert,
  FileText,
  RotateCw,
  Tags,
  TriangleAlert,
  Unlink,
  type LucideIcon,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";

import { isString, parseRecords, type JsonObject, type JsonValue } from "./api.ts";
import { commonMotionMetadata, MotionCount } from "./briefing-motion.tsx";
import { ageKey, ChangeRow } from "./briefing-activity.tsx";
import { Act, Glyph, Guide, GuideRow, GuideRows, Reading } from "./briefing-guide.tsx";
import { Block, BlockBody, MoreToggle, Rebuilding, lower, plural } from "./briefing-parts.tsx";
import "./components.tsx";
import { checkedPhrase, useCheckedTime } from "./validation-freshness.tsx";
import { getJSON, refetchFailedTypeDocs } from "./load.ts";
import { useRememberedOpen } from "./remembered.ts";
import {
  blockStatus,
  readOf,
  useAggregatePart,
  useTypeSummaries,
  type Read,
} from "./scope-load.ts";
import {
  foldedCounts,
  issueLead,
  issueSections,
  recentGroups,
  type IssueSection,
} from "./issue-sections.ts";
import { issueKind } from "./issue-text.ts";
import {
  MOTION_PER_TYPE,
  RECENT_NOTES,
  activeRecordsQuery,
  motionTypes,
  parseIssueGroups,
  parseRecentNotes,
  type IssueGroup,
} from "./workspace-activity.ts";

const GLOBAL = [{ kind: "global" as const }];

const fmt = (count: number) => count.toLocaleString("en-US");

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

/** Open Problems on one check and code, and on one variant unless `variant` is empty. */
function inspect(group: { check: string; code: string | null }, variant: string | null) {
  openIssues({ kind: "group", check: group.check, code: group.code ?? "", variant: variant ?? "" });
}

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

/** "Inspect 25" for repeated names, "Inspect 3 links" for findings that each sit in their own place. */
function inspectLabel(section: IssueSection, count: number) {
  const kind = issueKind(section.check, section.code);

  if (count === 1) return "Inspect issue";

  return kind.foldBy === "variants"
    ? `Inspect ${fmt(count)}`
    : `Inspect ${fmt(count)} ${kind.unit[1]}`;
}

type IssueGroups = ReturnType<typeof useIssueGroups>;

/** "Review 25 field-log files" when the case is a type name; "Review these 3 links" otherwise. */
export function focusLabel(focus: IssueGroup, kind: ReturnType<typeof issueKind>) {
  const count = fmt(focus.issueCount);

  return kind.variantNoun[0] === "type name"
    ? `Review ${count} ${focus.label} ${kind.unit[1]}`
    : `Review these ${count} ${kind.unit[1]}`;
}

function Findings({ issues }: { issues: IssueGroups }) {
  const { status, generation, health, groups, total, files } = issues;
  const sections = useMemo(() => issueSections(groups), [groups]);
  const checked = useCheckedTime();

  if (status.status !== "ready" || generation === 0 || !groups.length) {
    const clean = status.status === "ready" && generation > 0 && health === "current_clean";

    return (
      <Block title={clean ? "No validation issues" : "Validation"} className="gv-reading-block">
        <BlockBody status={status} what="validation results">
          {() => (
            <p className="gv-quiet">
              {generation === 0
                ? "Validation has not published results yet."
                : clean
                  ? `Checked ${checked ? checkedPhrase(checked) : "recently"}. Nothing needs fixing.`
                  : "The last validation run is out of date or unfinished."}
            </p>
          )}
        </BlockBody>
      </Block>
    );
  }

  const lead = issueLead(sections, total);
  const focus = lead.focus;
  const focusSection = focus && sections.find((section) => section.leaders.includes(focus));
  const focusKind = focus ? issueKind(focus.check, focus.code) : null;

  return (
    <>
      <Reading
        title={`${fmt(total)} validation ${plural(total, "issue", "issues")}${
          files ? ` in ${fmt(files)} ${plural(files, "file", "files")}` : ""
        }`}
        actions={
          <>
            {focus && focusSection && focusKind && (
              <Act icon={ArrowRight} onClick={() => inspect(focus, focus.variant)}>
                {focusLabel(focus, focusKind)}
              </Act>
            )}
            <Act onClick={() => openIssues()}>All {fmt(total)} issues</Act>
          </>
        }
      >
        {focus ? (
          <>
            {lead.share} concern the same {lead.noun}, <code>{focus.label}</code>. {lead.advice}
          </>
        ) : (
          lead.summary
        )}
      </Reading>
      {sections.map((section) => (
        <IssueSectionBlock key={section.key} section={section} />
      ))}
    </>
  );
}

/** One check and code: the cases worth naming, then the rest behind one row. */
function IssueSectionBlock({ section }: { section: IssueSection }) {
  const expanded = useRememberedOpen("briefing.expanded");
  const kind = issueKind(section.check, section.code);
  const icon = <Glyph icon={kindIcon(section.code)} />;
  const foldKey = `issues:${section.key}:folded`;
  const open = expanded.isOpen(foldKey, false);
  const folded = foldedCounts(section);
  const rows = section.leaders.length + (section.folded.length ? 1 : 0) + (section.rest ? 1 : 0);
  const [, nouns] = kind.variantNoun;

  return (
    <Block
      title={kind.title}
      count={fmt(section.issueCount)}
      info={{ text: kind.about, display: "title" }}
      controls={
        rows > 1 ? (
          <Act onClick={() => inspect(section, null)}>Review all {fmt(section.issueCount)}</Act>
        ) : undefined
      }
    >
      <GuideRows>
        {section.leaders.map((group) => (
          <GuideRow
            key={group.key}
            icon={icon}
            title={kind.row(group.label, group.issueCount, group.affectedFileCount)}
            detail={kind.hint(group.issueCount)}
            edge={
              <Act onClick={() => inspect(group, group.variant)}>
                {inspectLabel(section, group.issueCount)}
              </Act>
            }
          />
        ))}
        {section.folded.length > 0 && (
          <GuideRow
            icon={icon}
            title={
              section.leaders.length === 0
                ? kind.foldBy === "variants" && folded.singles
                  ? `${fmt(folded.variants)} ${nouns}`
                  : `${fmt(folded.issues)} ${lower(kind.title)}`
                : kind.foldBy === "variants" && folded.singles
                  ? `${fmt(folded.variants)} other ${nouns}`
                  : `${fmt(folded.issues)} other ${lower(kind.title)}`
            }
            detail={
              folded.singles
                ? `One finding for each ${kind.variantNoun[0].replace(/ name$/, "")}.`
                : `Across ${fmt(folded.variants)} ${nouns}, at most ${fmt(folded.perName)} each.`
            }
            edge={
              <Act
                icon={ChevronDown}
                expanded={open}
                onClick={() => expanded.setOpen(foldKey, !open)}
              >
                {open ? "Hide" : "Show"}{" "}
                {kind.foldBy === "variants"
                  ? `${fmt(folded.variants)} ${folded.variants === 1 ? "name" : "names"}`
                  : `${fmt(folded.issues)} ${kind.unit[folded.issues === 1 ? 0 : 1]}`}
              </Act>
            }
          >
            {open && <FoldedCases section={section} />}
          </GuideRow>
        )}
        {section.rest && (
          <GuideRow
            icon={icon}
            title={`${fmt(section.rest.issueCount)} ${plural(section.rest.issueCount, "finding", "findings")} without a specific ${kind.variantNoun[0]}`}
            detail={kind.about}
            edge={
              <Act onClick={() => inspect(section, null)}>
                {inspectLabel(section, section.rest.issueCount)}
              </Act>
            }
          />
        )}
      </GuideRows>
    </Block>
  );
}

/**
 * The folded cases, each opening its own set in Problems. The roll-up of
 * variants past the API's limit has no key to filter by, so it says it opens
 * the whole check instead of claiming its own count.
 */
function FoldedCases({ section }: { section: IssueSection }) {
  return (
    <ul className="gv-row-list">
      {section.folded.map((group: IssueGroup) =>
        group.variant === null ? (
          <li key={group.key}>
            <span>
              {fmt(group.otherVariants)} more {group.otherVariants === 1 ? "name" : "names"}
            </span>
            <button
              type="button"
              className="gv-row-list-act"
              onClick={() => inspect(section, null)}
              title={`Problems cannot list these ${fmt(group.otherVariants)} alone`}
            >
              Open all {fmt(section.issueCount)}
            </button>
          </li>
        ) : (
          <li key={group.key}>
            <button
              type="button"
              onClick={() => inspect(group, group.variant)}
              title={`Open ${group.issueCount} in Problems`}
            >
              {group.label}
            </button>
            {group.issueCount > 1 && <span className="gv-num">{group.issueCount}</span>}
          </li>
        ),
      )}
    </ul>
  );
}

/** When validation last ran, and a refresh. */
function LastValidation({ issues }: { issues: IssueGroups }) {
  const { status, health, total } = issues;
  const checked = useCheckedTime();
  const [refreshing, setRefreshing] = useState(false);
  const [failed, setFailed] = useState<string | null>(null);

  const refresh = async () => {
    setRefreshing(true);
    setFailed(null);

    try {
      const response = await fetch("/api/v2/validate/refresh", { method: "POST" });

      if (!response.ok) throw new Error(`validation refresh answered ${response.status}`);
    } catch (error) {
      setFailed(error instanceof Error ? error.message : String(error));
    } finally {
      setRefreshing(false);
    }
  };

  const current = health === "current_clean" || health === "current_issues";

  return (
    <Block
      title="Last validation"
      controls={
        <Act icon={RotateCw} onClick={() => void refresh()}>
          {refreshing || health === "running" ? "Refreshing" : "Refresh"}
        </Act>
      }
    >
      <p className="gv-guide-note">
        {checked
          ? `${current ? "Checked" : "Last checked"} ${checkedPhrase(checked)}.`
          : "Validation has not run yet."}
        {!current && checked && " A newer run has not finished."}
        {status.status === "ready" &&
          total > 0 &&
          " Each group opens its matching issues in Problems."}
      </p>
      {failed && (
        <p className="gv-guide-note" role="alert">
          Could not refresh: {failed}
        </p>
      )}
    </Block>
  );
}

/** The newest notes, grouped by type when several share one. */
function RecentlyChanged() {
  const summaries = useTypeSummaries();
  const expanded = useRememberedOpen("briefing.expanded");

  const recent = useQuery({
    queryKey: ["group-views", "recent-notes", RECENT_NOTES],
    queryFn: ({ signal }) =>
      getJSON(`/api/v1/ontology/types/__all__?limit=${RECENT_NOTES}`, signal),
    select: parseRecentNotes,
  });

  const status = blockStatus([readOf(recent), summaries.read]);
  const notes = recent.data ?? [];

  const label = (type: string | null) =>
    type ? (summaries.data?.get(type)?.label ?? type) : "Untyped";

  const groups = recentGroups(notes);

  return (
    <Block
      title="Recently changed"
      controls={
        notes.length > 0 ? (
          // Opens Recently changed: All notes' Home in its catch-up mode.
          <Act onClick={() => openView("builtin:home", { kind: "workspace" }, { home: "recent" })}>
            Latest {notes.length} {plural(notes.length, "note", "notes")}
          </Act>
        ) : undefined
      }
    >
      <BlockBody status={status} what="recent changes">
        {() => {
          if (!notes.length) return <p className="gv-quiet">No change times recorded.</p>;

          return (
            <>
              <p className="gv-guide-note">Sorted by file modification time.</p>
              <GuideRows>
                {groups
                  ? groups.map((group) => {
                      const key = `recent:${group.key}`;
                      const open = expanded.isOpen(key, false);
                      const titles = group.notes.map((note) => note.title);
                      const newest = group.notes[0]?.updatedAt ?? null;

                      return (
                        <GuideRow
                          key={group.key}
                          icon={
                            <button
                              type="button"
                              className="gv-row-fold"
                              aria-expanded={open}
                              aria-label={`${open ? "Hide" : "Show"} these ${group.notes.length} notes`}
                              onClick={() => expanded.setOpen(key, !open)}
                            >
                              <Glyph icon={ChevronRight} />
                            </button>
                          }
                          title={
                            group.type
                              ? `${group.notes.length} ${lower(label(group.type))} notes`
                              : `${group.notes.length} other notes`
                          }
                          detail={
                            group.type
                              ? titles.length > 2
                                ? `${titles[0]}, ${titles[1]} and ${titles.length - 2} more`
                                : titles.join(" and ")
                              : `Including ${titles.slice(0, 2).join(" and ")}`
                          }
                          edge={newest !== null ? <RelativeTime value={newest} /> : undefined}
                        >
                          {open && (
                            <ul className="gv-row-list gv-row-list-stack">
                              {group.notes.map((note) => (
                                <li key={note.path}>
                                  <button type="button" onClick={() => openNode(note.ref)}>
                                    {note.title}
                                  </button>
                                </li>
                              ))}
                            </ul>
                          )}
                        </GuideRow>
                      );
                    })
                  : notes.map((note) => (
                      <GuideRow
                        key={note.path}
                        icon={<Glyph icon={FileText} />}
                        title={
                          <button type="button" onClick={() => openNode(note.ref)}>
                            {note.title}
                          </button>
                        }
                        detail={label(note.type)}
                        edge={
                          note.updatedAt !== null ? (
                            <RelativeTime value={note.updatedAt} />
                          ) : undefined
                        }
                      />
                    ))}
              </GuideRows>
            </>
          );
        }}
      </BlockBody>
    </Block>
  );
}

/** What each check that found issues looks for. */
function ChecksCover({ issues }: { issues: IssueGroups }) {
  const { status, groups } = issues;
  const sections = useMemo(() => issueSections(groups), [groups]);

  if (status.status !== "ready" || !sections.length) return null;

  return (
    <Block title="What these checks cover">
      <GuideRows>
        {sections.map((section) => {
          const kind = issueKind(section.check, section.code);

          return (
            <GuideRow
              key={section.key}
              icon={<Glyph icon={kindIcon(section.code)} />}
              title={kind.title}
              detail={kind.about || undefined}
            />
          );
        })}
      </GuideRows>
      <div className="gv-guide-more">
        <Act icon={ArrowUpRight} onClick={() => openIssues()}>
          See check details
        </Act>
      </div>
    </Block>
  );
}

function InMotion() {
  const validation = useValidationSummaries(GLOBAL);
  const alone = validation.health === "current_clean";
  const limit = alone ? 20 : MOTION_PER_TYPE;
  const queryClient = useQueryClient();
  const expanded = useRememberedOpen("briefing.expanded");
  const members = useAggregatePart("members");
  const summaries = useTypeSummaries();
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

  const records = useGraphQL<JsonObject>(document, undefined, {
    enabled: document !== "",
    partial: true,
  });

  const pages = useMemo(
    () =>
      records.data
        ? parseRecords(
            records.data,
            types.flatMap((entry) => docs.docs[entry.type] ?? []),
          ).pages
        : null,
    [records.data, types, docs.docs],
  );

  const status = blockStatus([
    members.read,
    summaries.read,
    {
      pending: !rebuilding && (!figures || (!docsReady && !docs.error)),
      error: docs.error,
      retry: () => refetchFailedTypeDocs(queryClient),
    },
    ...(document ? [readOf(records)] : []),
  ]);

  const moving = types.flatMap((entry) => {
    const page = pages?.get(entry.type)?.records ?? [];

    return page.length ? [{ ...entry, records: page }] : [];
  });

  // Nothing active is not worth a block: the findings and the side column say enough.
  if (status.status === "ready" && !rebuilding && !moving.length) return null;

  const label = (type: string, many: boolean) => {
    const summary = summaries.data?.get(type);

    return many ? (summary?.pluralLabel ?? type) : (summary?.label ?? type);
  };

  const metadata = commonMotionMetadata(
    types
      .flatMap((entry) =>
        (pages?.get(entry.type)?.records ?? []).map((record) => ({
          type: label(entry.type, false),
          folder: record.path.split("/").slice(0, -1).join("/"),
          time: record.updatedAt,
        })),
      )
      .sort((a, b) => (b.time ?? 0) - (a.time ?? 0))
      .slice(0, expanded.isOpen("in-motion", false) ? undefined : limit),
  );

  return (
    <Block
      title="In motion"
      className="gv-motion"
      controls={<span className="gv-motion-age-label">Last changed</span>}
      count={
        status.status === "ready" && !rebuilding ? (
          <MotionCount
            count={types.reduce((sum, type) => sum + type.total, 0)}
            metadata={metadata}
          />
        ) : undefined
      }
      info={{
        text: "Records in an active lifecycle stage, any type, newest change first.",
        display: "title",
      }}
    >
      <BlockBody status={status} what="work in motion">
        {() => {
          if (rebuilding) return <Rebuilding />;

          const entries = moving
            .flatMap((entry) => entry.records.map((record) => ({ entry, record })))
            .sort((a, b) => (b.record.updatedAt ?? 0) - (a.record.updatedAt ?? 0));

          const open = expanded.isOpen("in-motion", false);
          const shown = open ? entries : entries.slice(0, limit);

          const mixed =
            new Set(entries.map(({ entry, record }) => record.values.get(entry.field))).size > 1;

          return (
            <>
              <ul className="gv-list gv-changes">
                {shown.map(({ entry, record }, index) => {
                  const value = record.values.get(entry.field);

                  return (
                    <ChangeRow
                      key={record.key}
                      compact={
                        !!metadata &&
                        label(entry.type, false).toLowerCase() === metadata.type.toLowerCase() &&
                        record.path.split("/").slice(0, -1).join("/") === metadata.folder
                      }
                      repeatAge={
                        index > 0 &&
                        ageKey(shown[index - 1].record.updatedAt) === ageKey(record.updatedAt)
                      }
                      line={{
                        key: record.key,
                        title: record.title,
                        type: label(entry.type, false),
                        folder: record.path.split("/").slice(0, -1).join("/"),
                        time: record.updatedAt,
                        onOpen: () => openNode(record.ref),
                      }}
                      mark={
                        mixed && isString(value) ? (
                          <StatusMark
                            value={value}
                            values={entry.values}
                            hideLabel
                            className="gv-mark"
                          />
                        ) : undefined
                      }
                    />
                  );
                })}
              </ul>
              {entries.length > limit && (
                <MoreToggle
                  hidden={entries.length - limit}
                  open={open}
                  onToggle={() => expanded.setOpen("in-motion", !open)}
                />
              )}
              {open &&
                moving
                  .filter((entry) => entry.total > entry.records.length)
                  .map((entry) => (
                    <div key={entry.type} className="gv-mo-more">
                      <button
                        type="button"
                        className="gv-link gv-more"
                        onClick={() => openCollection(entry.type)}
                      >
                        Open {lower(label(entry.type, true))}
                      </button>
                    </div>
                  ))}
            </>
          );
        }}
      </BlockBody>
    </Block>
  );
}

export default function WorkspaceBriefing(_props: ViewModuleProps) {
  // One read shared by three blocks, so an expired generation is reread once.
  const issues = useIssueGroups();

  return (
    <main className="gv-page">
      <Guide
        className="gv-guide-workspace"
        main={
          <>
            <Findings issues={issues} />
            <InMotion />
          </>
        }
        side={
          <>
            <LastValidation issues={issues} />
            <RecentlyChanged />
            <ChecksCover issues={issues} />
          </>
        }
      />
    </main>
  );
}
