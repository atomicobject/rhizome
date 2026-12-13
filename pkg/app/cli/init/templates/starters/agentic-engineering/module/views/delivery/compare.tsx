// Upkeep › Compare review lists: Settle's list, from the index, beside the settle action's default
// preview, which reads the repository. Both are compared by story id, so equal totals never hide
// different stories, and each difference says why before anyone acts on either list.
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useActionQuery, useGraphQL, usePageNavigation, useViewParams } from "@rhizome/kit";
import {
  ArrowUpRight,
  ChevronRight,
  FileText,
  List,
  ListChecks,
  RefreshCw,
  TriangleAlert,
} from "lucide-react";
import { compareLists, frontmatterSuspect } from "./lib/model.mjs";
import type { Context } from "./data.tsx";
import {
  ActLink,
  Block,
  Btn,
  Crumbs,
  Heading,
  Icon,
  Reading,
  RecordAct,
  RecordLink,
  Row,
  Split,
  plural,
  shortId,
  words,
} from "./parts.tsx";

type Candidate = {
  story: string;
  spec?: string;
  status?: string;
  evidence?: "link" | "text";
  efforts?: { id?: string; path: string }[];
};
type SettlePreview = {
  stories?: Candidate[];
  notes?: string[];
  refused?: unknown;
};
type Group = ReturnType<typeof compareLists>["groups"][number];

export const COMPARE_TABS = (c: ReturnType<typeof compareLists> | null) => [
  {
    value: "differences",
    label: "Differences",
    count: c ? c.reviewOnly.length + c.previewOnly.length : undefined,
  },
  { value: "both", label: "In both", count: c?.both.length },
  { value: "all", label: "All stories", count: c?.all.length },
];

/** Why the dry run refused, as one line; empty when it did not. A refused run's candidates are no list. */
export function refusalOf(data: SettlePreview | undefined) {
  const refused = data?.refused;
  return Array.isArray(refused) ? refused.map(String).join("; ") : refused ? String(refused) : "";
}

/**
 * The preview's list when its latest run succeeded: none while it runs, after it refused, or after a
 * failed run, even with an earlier run's stories still cached. The tabs and the table share this.
 */
export function previewStories(preview: ReturnType<typeof usePreview>) {
  const data = preview.data;
  return preview.isPending || preview.error || !data?.stories || refusalOf(data)
    ? null
    : data.stories;
}

/** The settle action's default preview: every candidate it finds, dry run only. */
export function usePreview(enabled: boolean) {
  return useActionQuery<SettlePreview>(
    "agentic-engineering/settle",
    { full: true, "dry-run": true },
    { enabled, refetchInterval: false, retry: false },
  );
}

/** "US1 to US5" when the ids run on, else "US1, US3 and US6". */
function idRange(ids: string[]) {
  const ns = ids.map((id) => Number(/US(\d+)$/.exec(id)?.[1] ?? NaN));
  const run = ns.every((n, i) => i === 0 || n === ns[i - 1] + 1);
  const short = ids.map(shortId);
  if (ids.length > 2 && run && ns.every(Number.isFinite))
    return `${short[0]} to ${short[short.length - 1]}`;
  return short.length > 1
    ? `${short.slice(0, -1).join(", ")} and ${short[short.length - 1]}`
    : short[0];
}

type Side = "preview" | "review";

/** Each effort that names one of a spec's stories only as plain text, with the stories it names. */
function textEfforts(ctx: Context, g: Group) {
  const by = new Map<string, string[]>();
  for (const id of g.text)
    for (const path of new Set([
      ...(g.effortsOf[id] ?? []),
      ...(ctx.deliveredBy.get(id) ?? []).map((e) => e.path),
    ]))
      by.set(path, [...(by.get(path) ?? []), id]);
  return [...by];
}

/**
 * An effort note the index could not read, as the file-view API serves it: its name and the
 * frontmatter line most likely at fault. A hint, not a diagnosis; null until read or when unreadable.
 */
function useNoteHint(path: string, enabled: boolean) {
  return useQuery({
    queryKey: ["agentic-engineering", "note-hint", path],
    enabled,
    retry: false,
    queryFn: async () => {
      const response = await fetch(`/api/v1/files/view?path=${encodeURIComponent(path)}`);
      if (!response.ok) return null;
      const data = (await response.json()) as { title?: string; content?: string };
      const content = data.content ?? "";
      const name =
        /^name:\s*["']?(.+?)["']?\s*$/m.exec(content.split(/\n---\s*\n/)[0] ?? "")?.[1] ??
        /^#\s+(.+)$/m.exec(content)?.[1] ??
        data.title ??
        null;
      return { name, lines: content.split("\n"), suspect: frontmatterSuspect(content) };
    },
  });
}

/** A long header line cut to the stretch around its second ": ", where YAML reads a new key. */
function excerpt(line: string) {
  const at = line.indexOf(": ", line.indexOf(":") + 1);
  if (line.length <= 140) return line;
  if (at < 0) return `${line.slice(0, 140)}…`;
  const from = Math.max(0, at - 70);
  return `${from ? "…" : ""}${line.slice(from, at + 60)}…`;
}

const METADATA_ISSUE = `query AgenticEngineeringMetadataIssue($path: String!) {
  validation(scopeKind: "file", scopeKey: $path, firstIssues: 20) { checks { issues { code field line } } }
}`;

type MetadataRead = {
  validation?: { checks?: { issues?: { code?: string; field?: string; line?: number }[] }[] };
};

/**
 * Where a note's header stops reading: the field and line validation's `note_metadata_invalid`
 * names when it has run, else the line the hint suspects, with that line's text. Null when neither knows.
 */
function useHeaderFault(path: string, enabled: boolean) {
  const hint = useNoteHint(path, enabled);
  const read = useGraphQL<MetadataRead>(METADATA_ISSUE, { path }, { enabled, partial: true });
  const issue = read.data?.validation?.checks
    ?.flatMap((c) => c.issues ?? [])
    .find((i) => i.code === "note_metadata_invalid");
  const suspect = hint.data?.suspect;
  const line = issue?.line || suspect?.line;
  if (!line) return { hint, fault: null };
  const key = issue ? issue.field || "" : (suspect?.key ?? "");
  return {
    hint,
    fault: {
      key,
      line,
      text: hint.data?.lines[line - 1] ?? (suspect?.line === line ? suspect.text : ""),
      // Validation read it; otherwise the hint is a guess about an unquoted colon.
      checked: Boolean(issue),
    },
  };
}

/** One effort behind a difference: indexed or not, and for one the index could not read, its hint. */
function EffortBlock({
  ctx,
  effort,
  ids,
  specId,
}: {
  ctx: Context;
  effort: { id?: string; path: string };
  ids: string[];
  specId: string;
}) {
  const indexed = ctx.effortsByPath.get(effort.path);
  const { hint, fault } = useHeaderFault(effort.path, !indexed);
  const spec = ctx.specsById.get(specId);
  return (
    <Block>
      <Heading
        title={indexed?.name ?? hint.data?.name ?? effort.id ?? effort.path}
        tail={
          <RecordAct path={effort.path} icon={ArrowUpRight}>
            Open effort
          </RecordAct>
        }
      />
      {!indexed &&
        (fault ? (
          <>
            <Row
              icon={TriangleAlert}
              size="lg"
              name={`${fault.key ? fault.key.replace(/^./, (c) => c.toUpperCase()) : "Note header"}, line ${fault.line}`}
              detail={
                fault.checked
                  ? `Validation reports the note header does not parse${fault.key ? ` at the ${fault.key}` : ""}, so the index skips this note.`
                  : `An unquoted colon inside the ${fault.key} can make the note header invalid.`
              }
            />
            {fault.text && (
              <pre
                className="aed-quote aed-mono aed-fault"
                aria-label={`Line ${fault.line}`}
                title={fault.text}
              >
                {excerpt(fault.text)}
              </pre>
            )}
          </>
        ) : (
          <Row
            icon={TriangleAlert}
            size="lg"
            name="The index has no record of this note"
            detail={<span className="aed-mono">{effort.path}</span>}
          />
        ))}
      <Row
        icon={ListChecks}
        size="lg"
        name={`${plural(ids.length, "story", "stories")} in scope`}
        detail={idRange(ids)}
        edge={
          spec ? (
            <RecordLink path={spec.path} className="aed-edge-go">
              <Icon of={ChevronRight} />
              <span className="aed-sr">Open {spec.title}</span>
            </RecordLink>
          ) : undefined
        }
      />
    </Block>
  );
}

/** Why some of one spec's stories are on one list only, from what each list reads. */
function Reason({
  ctx,
  group,
  side,
  notes,
}: {
  ctx: Context;
  group: Group;
  side: Side;
  /** What the preview says it skipped. */
  notes: string[];
}) {
  const ids: string[] = group[side];
  const missingFromSettle = side === "preview";
  // Settle's own stories name their efforts in the index; the preview's come with its candidates.
  const efforts = [
    ...new Map(
      [
        ...group.efforts[side],
        ...(missingFromSettle
          ? []
          : ids.flatMap((id) =>
              (ctx.deliveredBy.get(id) ?? []).map((e) => ({ id: e.id, path: e.path })),
            )),
      ].map((e) => [e.path, e]),
    ).values(),
  ];
  const unindexed = efforts.filter((e) => !ctx.effortsByPath.get(e.path));
  const one = ids.length === 1;
  // Missing from the preview has two causes, each said of its own stories: named only as plain
  // text, or not found at all, where the preview's notes may say why.
  const text = missingFromSettle ? [] : ids.filter((id) => group.text.includes(id));
  const absent = missingFromSettle ? [] : ids.filter((id) => !group.text.includes(id));
  const said = absent.length
    ? notes.filter(
        (n) =>
          n.includes(group.spec) || absent.some((id) => n.includes(id)) || /story range/.test(n),
      )
    : [];
  const these = (list: string[]) =>
    list.length === ids.length
      ? one
        ? "It is"
        : "They are"
      : `${idRange(list)} ${list.length === 1 ? "is" : "are"}`;
  const body = missingFromSettle
    ? unindexed.length
      ? `Rhizome could not read the completed effort that includes ${one ? "this story" : "these stories"}. Without that effort, the index misses the link to ${one ? "it" : `these ${words(ids.length)} stories`}.`
      : `The effort that includes ${one ? "it" : "them"} is indexed, but the index does not place ${one ? "this story" : "these stories"} in a completed effort. Check the effort's frozen scope and status.`
    : [
        text.length
          ? `${these(text)} mentioned only as plain text, and the default preview reads only linked stories. Naming ${text.length === 1 ? "it" : "them"} in a review request would include ${text.length === 1 ? "it" : "them"}.`
          : null,
        absent.length
          ? `${these(absent)} in no completed effort the default preview found. ${said.length ? "Its notes below say what it skipped." : "Its notes name nothing for them."}`
          : null,
      ]
        .filter(Boolean)
        .join(" ");
  return (
    <>
      <Block>
        <Crumbs parts={[<span className="aed-mono">{group.spec}</span>, idRange(ids)]} />
        <Reading
          title={`Why ${ids.length} ${one ? "is" : "are"} missing from ${missingFromSettle ? "Settle" : "the preview"}`}
        >
          {body}
        </Reading>
        {said.map((n) => (
          <div key={n} className="aed-quote">
            {n}
          </div>
        ))}
      </Block>
      {efforts.map((e) => (
        <EffortBlock
          key={e.path}
          ctx={ctx}
          effort={e}
          specId={group.spec}
          ids={ids.filter((id) =>
            (missingFromSettle
              ? (group.effortsOf[id] ?? [])
              : [
                  ...(group.effortsOf[id] ?? []),
                  ...(ctx.deliveredBy.get(id) ?? []).map((x) => x.path),
                ]
            ).includes(e.path),
          )}
        />
      ))}
    </>
  );
}

/** Why one spec's stories differ between the lists, each direction in turn, and how to check again. */
function Why({
  ctx,
  group,
  notes,
  refetch,
}: {
  ctx: Context;
  group: Group;
  notes: string[];
  refetch: () => void;
}) {
  const nav = usePageNavigation();
  const sides = (["preview", "review"] as const).filter((side) => group[side].length > 0);
  const unindexed = [...group.efforts.preview, ...group.efforts.review].find(
    (e) => !ctx.effortsByPath.get(e.path),
  );
  const { fault } = useHeaderFault(unindexed?.path ?? "", Boolean(unindexed));
  const first = unindexed ?? group.efforts.preview[0] ?? group.efforts.review[0];
  return (
    <>
      {sides.map((side) => (
        <Reason key={side} ctx={ctx} group={group} side={side} notes={notes} />
      ))}
      <Block cut>
        <Heading title="Check the list again" />
        <p className="aed-subtle">
          {unindexed
            ? `After correcting ${fault?.key ? `the ${fault.key} on line ${fault.line}` : "the note"}, let the index catch up and compare the story IDs again before drafting a request.`
            : "After changing the effort, compare the story IDs again before drafting a request."}
        </p>
        <div className="aed-actions">
          {/* The note opens at its title, not a line, so the button promises only the note. */}
          {first && (
            <Btn focus icon={FileText} onClick={() => nav.openNote(first.path)}>
              Open note
            </Btn>
          )}
          <ActLink icon={RefreshCw} onClick={refetch}>
            Compare again
          </ActLink>
        </div>
      </Block>
    </>
  );
}

/** Spec rows with each list's count; differing rows pick the spec for the inspector. */
function ScopeTable({
  rows,
  both,
  total,
  picked,
  pick,
}: {
  rows: { spec: string; review: number; preview: number }[];
  both?: number;
  total: [number, number];
  picked: string | null;
  pick?: (spec: string) => void;
}) {
  return (
    <div className="aed-scope" role="group" aria-label="Stories on each list">
      <div className="aed-scope-hd">
        <span>Stories</span>
        <span>Review list</span>
        <span>Default preview</span>
      </div>
      {both !== undefined && (
        <div>
          <span>In both</span>
          <span>{both}</span>
          <span>{both}</span>
        </div>
      )}
      {rows.map((r) =>
        pick ? (
          <button
            key={r.spec}
            type="button"
            aria-pressed={picked === r.spec}
            onClick={() => pick(r.spec)}
          >
            <span className="aed-mono">{r.spec}</span>
            <span>{r.review}</span>
            <span>{r.preview}</span>
          </button>
        ) : (
          <div key={r.spec}>
            <span className="aed-mono">{r.spec}</span>
            <span>{r.review}</span>
            <span>{r.preview}</span>
          </div>
        ),
      )}
      <div className="aed-scope-sum">
        <span>Total</span>
        <span>{total[0]}</span>
        <span>{total[1]}</span>
      </div>
    </div>
  );
}

export function CompareTab({
  ctx,
  review,
  preview,
}: {
  ctx: Context;
  review: string[];
  preview: ReturnType<typeof usePreview>;
}) {
  const params = useViewParams();
  const nav = usePageNavigation();
  const [ids, setIds] = useState(false);
  const specOf = (id: string) => ctx.storiesById.get(id)?.specId ?? id.replace(/-US\d+$/, "");
  if (preview.isPending)
    return (
      <Block>
        <Reading title="Running the default preview…">
          The settle action reads the repository as a dry run. It changes no files.
        </Reading>
      </Block>
    );
  const refusal = refusalOf(preview.data);
  const stories = previewStories(preview);
  // A refused dry run's candidates are not the preview's list, so nothing is compared against them.
  if (!stories)
    return (
      <Block>
        <Reading
          title={refusal ? "The default preview refused" : "The default preview did not run"}
          actions={
            <ActLink icon={RefreshCw} onClick={() => preview.refetch()}>
              Compare again
            </ActLink>
          }
        >
          {preview.error?.reason ??
            preview.error?.message ??
            (refusal ? `It refused: ${refusal}.` : "It returned no stories.")}{" "}
          Without it, only Settle's own list can be read.
        </Reading>
      </Block>
    );
  const c = compareLists(review, stories, specOf);
  const list = params.list === "both" || params.list === "all" ? params.list : "differences";
  const diffs = c.groups.filter((g) => g.review.length + g.preview.length > 0);
  const picked =
    diffs.find((g) => g.spec === params.spec) ??
    diffs.find((g) => g.preview.length > 0) ??
    diffs[0] ??
    null;
  const textGroups = diffs.filter((g) => g.text.length > 0);
  const same = c.reviewCount === c.previewCount;
  const title = !diffs.length
    ? `Both lists show the same ${plural(c.reviewCount, "story", "stories")}.`
    : same
      ? `Both lists show ${c.reviewCount}. Only ${c.both.length} match.`
      : `Settle shows ${c.reviewCount}; the preview shows ${c.previewCount}. ${c.both.length} match.`;
  const countRows = (keep: (id: string) => boolean) => {
    const bySpec = new Map<string, { spec: string; review: number; preview: number }>();
    const add = (id: string, side: "review" | "preview") => {
      if (!keep(id)) return;
      const spec = specOf(id);
      const row = bySpec.get(spec) ?? { spec, review: 0, preview: 0 };
      row[side]++;
      bySpec.set(spec, row);
    };
    review.forEach((id) => add(id, "review"));
    stories.filter((s) => s.evidence !== "text").forEach((s) => add(s.story, "preview"));
    return [...bySpec.values()].sort((a, b) => a.spec.localeCompare(b.spec));
  };
  const inBoth = new Set(c.both);
  return (
    <div className="aed-compare">
      <Split
        className="aed-split-compare"
        label="Why the lists differ"
        main={
          <>
            <Block>
              <Reading title={title}>
                The review list comes from indexed notes. The default preview reads the repository
                and skips stories mentioned only by ID.
              </Reading>
            </Block>
            {list === "differences" ? (
              <Block>
                <Heading
                  title="Where the lists differ"
                  tail={
                    diffs.length ? (
                      <ActLink icon={List} onClick={() => setIds(!ids)}>
                        {ids
                          ? "Hide the ids"
                          : `Show all ${c.reviewOnly.length + c.previewOnly.length} IDs`}
                      </ActLink>
                    ) : undefined
                  }
                />
                {diffs.length ? (
                  <ScopeTable
                    rows={diffs.map((g) => ({
                      spec: g.spec,
                      review: g.review.length,
                      preview: g.preview.length,
                    }))}
                    both={c.both.length}
                    total={[c.reviewCount, c.previewCount]}
                    picked={picked?.spec ?? null}
                    pick={(spec) => nav.setViewParams({ spec })}
                  />
                ) : (
                  <p className="aed-subtle">Every story on one list is on the other.</p>
                )}
                {ids && (
                  <dl className="aed-sources">
                    {c.reviewOnly.length > 0 && (
                      <div>
                        <dt>Only in Settle</dt>
                        <dd className="aed-mono">{c.reviewOnly.join(", ")}</dd>
                      </div>
                    )}
                    {c.previewOnly.length > 0 && (
                      <div>
                        <dt>Only in the preview</dt>
                        <dd className="aed-mono">{c.previewOnly.join(", ")}</dd>
                      </div>
                    )}
                  </dl>
                )}
              </Block>
            ) : (
              <Block>
                <Heading
                  title={list === "both" ? "Stories on both lists" : "Every story on either list"}
                />
                <ScopeTable
                  rows={countRows(list === "both" ? (id) => inBoth.has(id) : () => true)}
                  total={
                    list === "both"
                      ? [c.both.length, c.both.length]
                      : [c.reviewCount, c.previewCount]
                  }
                  picked={null}
                />
              </Block>
            )}
            {list === "differences" &&
              textGroups.map((g) => (
                <Block key={g.spec}>
                  <Heading
                    title={
                      <>
                        Why the preview skips {g.text.length} in{" "}
                        <span className="aed-mono">{g.spec}</span>
                      </>
                    }
                  />
                  <p className="aed-subtle">
                    The effort mentions these stories as plain text. Naming them explicitly in a
                    review request would include them.
                  </p>
                  <div className="aed-actions">
                    {textEfforts(ctx, g).map(([path, list]) => (
                      <RecordAct key={path} path={path} icon={ArrowUpRight}>
                        {idRange(list)} in{" "}
                        {ctx.effortsByPath.get(path)?.name ??
                          g.efforts.review.find((e) => e.path === path)?.id ??
                          path}
                      </RecordAct>
                    ))}
                  </div>
                </Block>
              ))}
          </>
        }
        side={
          picked ? (
            <Why
              ctx={ctx}
              group={picked}
              notes={preview.data?.notes ?? []}
              refetch={() => preview.refetch()}
            />
          ) : (
            <Block>
              <Reading
                title="Nothing to explain"
                actions={
                  <ActLink icon={RefreshCw} onClick={() => preview.refetch()}>
                    Compare again
                  </ActLink>
                }
              >
                Settle and the default preview list the same stories.
              </Reading>
            </Block>
          )
        }
      />
    </div>
  );
}
