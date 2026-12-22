// Upkeep › Compare: Settle's list, from the index, beside the settle action's default preview, which
// reads the repository. Both are compared by story id, so equal totals never hide different stories,
// and each difference says why before anyone acts on either list.
import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Answer,
  Band,
  Empty,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  Row,
  Section,
  useActionQuery,
  useGraphQL,
} from "@rhizome/kit";
import { ArrowUpRight, RefreshCw } from "lucide-react";
import { compareLists, frontmatterSuspect, storyState } from "./lib/model.mjs";
import { cap, inline, reasonOf } from "./lib/answers.mjs";
import type { Context } from "./data.tsx";
import { SpecLeaf } from "./leaves.tsx";
import {
  InlineText,
  RECORD,
  RecordLink,
  SpecMark,
  StoryMark,
  plural,
  shortId,
  storyTitle,
  useOpenRecord,
  useOpenRow,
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

/** Why the dry run refused, as one line; empty when it did not. A refused run's candidates are no list. */
function refusalOf(data: SettlePreview | undefined) {
  const refused = data?.refused;
  return Array.isArray(refused) ? refused.map(String).join("; ") : refused ? String(refused) : "";
}

/**
 * The preview's list when its latest run succeeded: none while it runs, after it refused, or after a
 * failed run, even with an earlier run's stories still cached.
 */
function previewStories(preview: ReturnType<typeof usePreview>) {
  const data = preview.data;
  return preview.isPending || preview.error || !data?.stories || refusalOf(data)
    ? null
    : data.stories;
}

/** The settle action's default preview: every candidate it finds, dry run only. */
function usePreview() {
  return useActionQuery<SettlePreview>(
    "agentic-engineering/settle",
    { full: true, "dry-run": true },
    { refetchInterval: false, retry: false },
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

type Side = "preview" | "review";

/** The effort behind a difference: indexed, or what stops the index from reading its note. */
function EffortBehind({
  ctx,
  effort,
  ids,
}: {
  ctx: Context;
  effort: { id?: string; path: string };
  ids: string[];
}) {
  const indexed = ctx.effortsByPath.get(effort.path);
  const { hint, fault } = useHeaderFault(effort.path, !indexed);
  return (
    <LeafItem
      mark={
        indexed ? (
          <Mark fill="done" label="In the index" />
        ) : (
          <Mark fill="ring" color="var(--accent-ink)" label="Not in the index" />
        )
      }
      note={idRange(ids)}
      detail={
        !indexed &&
        (fault ? (
          <>
            <p>
              {fault.checked
                ? `Line ${fault.line}: the note header does not parse${fault.key ? ` at the ${fault.key}` : ""}, so the index skips this note.`
                : `Line ${fault.line}: an unquoted colon inside the ${fault.key} can make the note header invalid.`}
            </p>
            {fault.text && (
              <pre className="aed-fault" title={fault.text}>
                {excerpt(fault.text)}
              </pre>
            )}
          </>
        ) : (
          <p>The index has no record of this note.</p>
        ))
      }
    >
      <RecordLink path={effort.path}>
        {indexed?.name ?? hint.data?.name ?? effort.id ?? effort.path}
      </RecordLink>
    </LeafItem>
  );
}

/** The efforts that name one side's stories: from the index for Settle, from its candidates for the preview. */
function effortsBehind(ctx: Context, group: Group, side: Side) {
  const own =
    side === "preview"
      ? []
      : group.review.flatMap((id) =>
          (ctx.deliveredBy.get(id) ?? []).map((e) => ({ id: e.id, path: e.path })),
        );
  const all = [...new Map([...group.efforts[side], ...own].map((e) => [e.path, e])).values()];
  return all.map((effort) => ({
    effort,
    ids: group[side].filter((id) =>
      [
        ...(group.effortsOf[id] ?? []),
        ...(side === "preview" ? [] : (ctx.deliveredBy.get(id) ?? []).map((x) => x.path)),
      ].includes(effort.path),
    ),
  }));
}

/** Why some of one spec's stories are on one list only, from what each list reads. */
function reasonFor(ctx: Context, group: Group, side: Side, notes: string[]) {
  const ids: string[] = group[side];
  const one = ids.length === 1;
  if (side === "preview")
    return {
      text: effortsBehind(ctx, group, side).some((e) => !ctx.effortsByPath.has(e.effort.path))
        ? `The index could not read the completed effort that includes ${one ? "it" : "them"}, so it misses the link to ${one ? "the story" : `these ${inline(ids.length)} stories`}.`
        : `The effort that includes ${one ? "it" : "them"} is indexed, but the index does not place ${one ? "the story" : "these stories"} in a completed effort. Check the effort's frozen scope and status.`,
      said: [] as string[],
    };
  // Missing from the preview has two causes, each said of its own stories: named only as plain text,
  // or not found at all, where the preview's notes may say why.
  const text = ids.filter((id) => group.text.includes(id));
  const absent = ids.filter((id) => !group.text.includes(id));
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
  return {
    text: [
      text.length &&
        `${these(text)} mentioned only as plain text, and the preview reads only linked stories. Naming ${text.length === 1 ? "it" : "them"} in a review request would include ${text.length === 1 ? "it" : "them"}.`,
      absent.length &&
        `${these(absent)} in no completed effort the preview found. ${said.length ? "Its notes say what it skipped." : "Its notes name nothing for them."}`,
    ]
      .filter(Boolean)
      .join(" "),
    said,
  };
}

/** One spec whose stories differ between the lists: which ones, why, and how to check again. */
function DifferenceLeaf({
  ctx,
  group,
  notes,
  again,
}: {
  ctx: Context;
  group: Group;
  notes: string[];
  again: () => void;
}) {
  const openRecord = useOpenRecord();
  const spec = ctx.specsById.get(group.spec);
  const sides = (["preview", "review"] as const).filter((side) => group[side].length > 0);
  // An effort behind stories on both sides is one row, with every story it names.
  const each = sides.flatMap((side) => effortsBehind(ctx, group, side));
  const behind = [...new Map(each.map((e) => [e.effort.path, e.effort])).values()].map(
    (effort) => ({
      effort,
      ids: each
        .filter((e) => e.effort.path === effort.path)
        .flatMap((e) => e.ids)
        .sort(),
    }),
  );
  const unread = behind.find((e) => !ctx.effortsByPath.has(e.effort.path));
  const first = (unread ?? behind[0])?.effort;
  return (
    <Leaf
      kind={
        <>
          {spec && <SpecMark spec={spec} />} Spec <code>{group.spec}</code>
        </>
      }
      title={spec ? <RecordLink path={spec.path}>{spec.title}</RecordLink> : group.spec}
      lead={sides
        .map(
          (side) =>
            `${idRange(group[side])} ${group[side].length === 1 ? "is" : "are"} missing from ${side === "preview" ? "Settle" : "the preview"}.`,
        )
        .join(" ")}
      facts={sides.map((side) => {
        const { text, said } = reasonFor(ctx, group, side, notes);
        return {
          label:
            sides.length > 1 ? `Not in ${side === "preview" ? "Settle" : "the preview"}` : "Why",
          value: (
            <>
              <p>{text}</p>
              {said.map((n) => (
                <p key={n} className="aed-said">
                  {n}
                </p>
              ))}
            </>
          ),
        };
      })}
      actions={
        <>
          {/* The note opens at its title, not a line, so the action promises only the note. */}
          {first && (
            <LeafAction
              icon={<ArrowUpRight />}
              shortcut="Enter"
              {...openRecord({ path: first.path })}
            >
              Open effort
            </LeafAction>
          )}
          <LeafAction icon={<RefreshCw />} shortcut="R" onClick={again}>
            Compare again
          </LeafAction>
        </>
      }
    >
      {behind.length > 0 && (
        <Section title={behind.length === 1 ? "The effort" : "The efforts"}>
          <ul>
            {behind.map((e) => (
              <EffortBehind key={e.effort.path} ctx={ctx} {...e} />
            ))}
          </ul>
        </Section>
      )}
      {sides.map((side) => (
        <Section
          key={side}
          title={side === "preview" ? "Only in the preview" : "Only in Settle"}
          count={group[side].length}
        >
          <ul>
            {group[side].map((id) => {
              const story = ctx.storiesById.get(id);
              return (
                <LeafItem
                  key={id}
                  mark={<StoryMark state={story ? storyState(story, ctx).key : ""} />}
                  note={shortId(id)}
                >
                  {story ? (
                    <RecordLink
                      className="aed-name"
                      path={story.path}
                      kind={spec?.kind}
                      params={{ story: id }}
                    >
                      <InlineText text={storyTitle(story.title)} />
                    </RecordLink>
                  ) : (
                    id
                  )}
                </LeafItem>
              );
            })}
          </ul>
        </Section>
      ))}
    </Leaf>
  );
}

const COLUMNS = [
  { label: "Spec" },
  { label: "In Settle", width: "80px", align: "end" as const, narrow: "hide" as const },
  { label: "In the preview", width: "112px", align: "end" as const, narrow: "hide" as const },
];

export function CompareTab({
  ctx,
  review,
  partial,
}: {
  ctx: Context;
  review: string[];
  partial?: ReactNode;
}) {
  const preview = usePreview();
  const openRecord = useOpenRecord();
  const specOf = (id: string) => ctx.storiesById.get(id)?.specId ?? id.replace(/-US\d+$/, "");
  const refusal = refusalOf(preview.data);
  const stories = previewStories(preview);
  const c = stories ? compareLists(review, stories, specOf) : null;
  const diffs = c?.groups ?? [];
  // Both lists' counts for one spec, so a row reads as its spec's own totals.
  const counts = new Map<string, { review: number; preview: number }>();
  const add = (id: string, side: Side) => {
    const row = counts.get(specOf(id)) ?? { review: 0, preview: 0 };
    row[side]++;
    counts.set(specOf(id), row);
  };
  if (stories) {
    review.forEach((id) => add(id, "review"));
    stories.filter((s) => s.evidence !== "text").forEach((s) => add(s.story, "preview"));
  }
  const differs = new Set(diffs.map((g) => g.spec));
  const same = [...counts.keys()].filter((id) => !differs.has(id)).sort();
  const selection = useOpenRow({
    ids: [...diffs.map((g) => g.spec), ...same],
    param: RECORD,
  });
  const again = () => void preview.refetch();
  const picked = diffs.find((g) => g.spec === selection.selected);
  const spec = ctx.specsById.get(selection.selected ?? "");
  const row = (id: string, detail?: string) => {
    const s = ctx.specsById.get(id);
    return (
      <Row
        key={id}
        id={id}
        title={s?.title ?? id}
        mark={s && <SpecMark spec={s} />}
        detail={detail}
        {...(s ? openRecord({ path: s.path }) : {})}
      >
        {counts.get(id)?.review ?? 0}
        {counts.get(id)?.preview ?? 0}
      </Row>
    );
  };
  const retry = (
    <button type="button" className="aed-text-button" onClick={again}>
      Compare again
    </button>
  );
  return (
    <Ledger
      label="Settle beside the preview"
      what="the preview, a dry run that changes no files"
      partial={partial}
      status={preview.isPending ? { status: "loading" } : undefined}
      answer={
        c && (
          <Answer
            verdict={
              !diffs.length
                ? `Settle and the preview list the same ${plural(c.reviewCount, "story", "stories")}.`
                : c.reviewCount === c.previewCount
                  ? `Settle and the preview both list ${c.reviewCount} stories, but only ${c.both.length} match.`
                  : `Settle lists ${c.reviewCount}, the preview lists ${c.previewCount}, and ${c.both.length} match.`
            }
          >
            Settle reads the index. The preview reads each completed effort from the repository and
            skips stories named only as plain text.
          </Answer>
        )
      }
      columns={c ? COLUMNS : []}
      selection={selection}
      leaf={
        picked ? (
          <DifferenceLeaf
            ctx={ctx}
            group={picked}
            notes={preview.data?.notes ?? []}
            again={again}
          />
        ) : (
          spec && <SpecLeaf ctx={ctx} spec={spec} />
        )
      }
    >
      {c ? (
        <>
          {diffs.length > 0 && <Band key="differ" title="The lists differ" count={diffs.length} />}
          {diffs.map((g) =>
            row(
              g.spec,
              cap(
                [
                  g.review.length && `${idRange(g.review)} only in Settle`,
                  g.preview.length && `${idRange(g.preview)} only in the preview`,
                ]
                  .filter(Boolean)
                  .join(", "),
              ),
            ),
          )}
          {same.length > 0 && <Band key="same" title="The same on both" count={same.length} />}
          {same.map((id) => row(id))}
          {!counts.size && (
            <Empty title="Both lists are empty">
              No story a completed effort included is left to settle. {retry}
            </Empty>
          )}
        </>
      ) : (
        <Empty title={refusal ? "The preview refused" : "The preview did not run"}>
          <p>
            <InlineText
              text={
                preview.error
                  ? `${cap(reasonOf(preview.error))}.`
                  : refusal
                    ? `It refused: ${refusal}.`
                    : "It returned no stories."
              }
            />
          </p>
          <p>Without it, only Settle's own list can be read. {retry}</p>
        </Empty>
      )}
    </Ledger>
  );
}
