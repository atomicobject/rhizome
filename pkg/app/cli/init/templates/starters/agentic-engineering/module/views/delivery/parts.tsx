// What every Delivery page shares: its views and links, the tabs on the header line, the marks for a
// story, an effort and a check, the story bar, the stage track, and the preview of a write.
import {
  LeafAction,
  Mark,
  Segmented,
  SendToChatButton,
  nodeHref,
  useActionCommand,
  useLedgerSelection,
  usePageNavigation,
  useViewConfiguration,
  useViewHeader,
  useViewParams,
  workspaceViewHref,
  type LedgerSelection,
} from "@rhizome/kit";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@rhizome/ui";
import { Eye, MousePointerClick } from "lucide-react";
import {
  createContext,
  useContext,
  useEffect,
  useState,
  type MouseEvent,
  type ReactNode,
} from "react";
import { byPrNumber, isDecision, pullRequestUrl, retiredSpec } from "./lib/model.mjs";
import { STORY_BANDS, plural, reasonOf, stageSummary, stages } from "./lib/answers.mjs";
import { applyPreview } from "./lib/requests.mjs";
import type { Context } from "./data.tsx";
import "./delivery.css";

export { plural };

export const GROUP = { kind: "group", group: "Agentic Engineering" } as const;
export const STANDALONE = { kind: "standalone" } as const;
export const VIEW = {
  home: "agentic-engineering.home",
  work: "agentic-engineering.work",
  specs: "agentic-engineering.specs",
  decisions: "agentic-engineering.decisions",
  upkeep: "agentic-engineering.upkeep",
  trace: "agentic-engineering.trace",
  branch: "agentic-engineering.branch-effort",
} as const;
const SPEC_VIEW: Record<string, string> = {
  ProcessSpec: "agentic-engineering.spec.process",
  ProductSpec: "agentic-engineering.spec.product",
  TechnicalSpec: "agentic-engineering.spec.technical",
  ExperienceSpec: "agentic-engineering.spec.experience",
  OperationsSpec: "agentic-engineering.spec.operations",
};
const EFFORT_VIEW: Record<string, string> = {
  note: "agentic-engineering.effort.note",
  workspace: "agentic-engineering.effort.workspace",
};

/** The param that keeps a list's open row on the URL. */
export const RECORD = "record";
/** Home's row that says what each source answered, and why any was not read. */
export const READ = "what-was-read";

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
/** "Dec 3", with the year when it is not this year's. */
export function day(iso: string | null | undefined) {
  if (!iso) return "";
  const d = new Date(iso.length === 10 ? `${iso}T00:00:00Z` : iso);
  if (Number.isNaN(d.getTime())) return iso;
  const year = d.getUTCFullYear() === new Date().getUTCFullYear() ? "" : `, ${d.getUTCFullYear()}`;
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}${year}`;
}

export const noteRef = (path: string) => ({ notePath: path, kind: "NOTE" });

/** A story's short id (`US11`) from its full id (`SPEC-0143-US11`). */
export const shortId = (id: string) => /-(US\d+)$/.exec(id)?.[1] ?? id;

/** A story's title without the id some specs repeat in it ("US11 - Install…" → "Install…"). */
export const storyTitle = (title: string) =>
  title.replace(/^(?:[A-Z]+-\d+-)?US\d+\s*[-–—:]\s+/, "");

/** A story by name, its short id quiet before it. */
export const StoryName = ({ id, title }: { id: string; title: string }) => (
  <>
    <span className="aed-sid">{shortId(id)}</span>
    <InlineText text={storyTitle(title)} />
  </>
);

/** The folder all these note paths share, for a scoped search; undefined when none. */
export function commonFolder(paths: string[]) {
  const dirs = paths.map((p) => p.split("/").slice(0, -1));
  if (!dirs.length) return undefined;
  const common = dirs.reduce((a, b) => a.filter((part, i) => b[i] === part));
  return common.length ? common.join("/") : undefined;
}

// ---- The header line ----

export type Tab = { value: string; label: string; count?: number };
type HeaderInput = NonNullable<Parameters<typeof useViewHeader>[0]>;
export type HeaderAction = NonNullable<HeaderInput["actions"]>[number];

/** The tab an old stage alias opens on; see stage.tsx. */
export const AliasTab = createContext<string | undefined>(undefined);

/**
 * The chosen tab: the URL param, then an alias's configured tab, then the first tab with something
 * in it, so an area never opens on an empty tab when another has rows.
 */
export function useTab(tabs: Tab[]) {
  const params = useViewParams();
  const configured = useViewConfiguration() as { tab?: unknown } | undefined;
  const alias = useContext(AliasTab);
  const wanted = typeof params.tab === "string" ? params.tab : (configured?.tab ?? alias);
  return (
    tabs.find((t) => t.value === wanted)?.value ??
    tabs.find((t) => t.count === undefined || t.count > 0)?.value ??
    tabs[0]?.value ??
    ""
  );
}

/**
 * A page's tabs and tools on the workspace's header line. A host without one gets the same controls
 * in a line above the page, so nothing is out of reach there. A tab starts on its own first row.
 */
export function useHeaderLine({
  label,
  tabs = [],
  value = "",
  actions = [],
}: {
  label: string;
  tabs?: Tab[];
  value?: string;
  actions?: HeaderAction[];
}): ReactNode {
  const nav = usePageNavigation();
  const onChange = (tab: string) => nav.setViewParams({ tab, [RECORD]: null });
  const { shown } = useViewHeader({
    ...(tabs.length > 1 && {
      switch: { id: "tab", label, value, options: tabs, place: "tabs" as const, onChange },
    }),
    actions,
  });
  if (shown || (tabs.length < 2 && !actions.length)) return null;
  return (
    <div className="aed-line">
      {tabs.length > 1 && (
        <Segmented label={label} value={value} onChange={onChange} options={tabs} />
      )}
      {actions.map((a) => (
        <button key={a.id} type="button" className="aed-text-button" onClick={a.onSelect}>
          {a.label}
        </button>
      ))}
    </div>
  );
}

/** False while a read still to come could put another record first. */
const Settled = createContext(true);
/** How long a page waits for Git and GitHub before it goes by what it has. */
const PATIENCE_MS = 4000;
export function useLate() {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setLate(true), PATIENCE_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return late;
}

/** A page that fills the window: an optional line of its own controls, then its list. */
export function Page({
  title,
  line,
  pending = false,
  children,
}: {
  /** The page's name for screen readers; the header line shows it. A record page has its own. */
  title?: string;
  line?: ReactNode;
  /** A read that places records has not answered. */
  pending?: boolean;
  children: ReactNode;
}) {
  const late = useLate();
  return (
    <main className="aed-page">
      {title && <h1 className="sr-only">{title}</h1>}
      {line}
      <Settled value={!pending || late}>{children}</Settled>
    </main>
  );
}

/**
 * The open record of a list. Reads arrive one after another, so until the order is settled the first
 * record follows the list, and then it stays open. A record the reader opened never moves.
 */
export function useOpenRow({
  ids,
  param,
  first,
  settled = true,
}: {
  ids: string[];
  param?: string;
  first?: string;
  settled?: boolean;
}): LedgerSelection {
  const params = useViewParams();
  const placed = useContext(Settled) && settled;
  const following = !placed && !first && !(param && params[param]);
  const selection = useLedgerSelection({ ids: following ? [] : ids, first, param });
  return following ? { ...selection, ids, selected: ids[0] } : selection;
}

// ---- Text ----

const INLINE = /(`[^`]+`|\*\*[^*]+\*\*|\[\[[^\]]+\]\]|\[[^\]]+\]\([^)]+\))/g;
const TODO = /^\s*\[TODO\b[^\]]*\]\s*/i;
/**
 * A title or check written in Markdown: `code` and **bold** render; wiki and Markdown links show
 * their text. A leading [TODO: …] marker becomes "To confirm" in quiet words.
 */
export function InlineText({ text }: { text: string }) {
  const raw = String(text ?? "");
  return (
    <>
      {TODO.test(raw) && <span className="aed-quiet">To confirm: </span>}
      {raw
        .replace(TODO, "")
        .split(INLINE)
        .map((part, i) => {
          if (i % 2 === 0) return part;
          if (part.startsWith("`")) return <code key={i}>{part.slice(1, -1)}</code>;
          if (part.startsWith("**")) return <strong key={i}>{part.slice(2, -2)}</strong>;
          if (part.startsWith("[["))
            return part.slice(2, -2).split("|").pop()!.split("#").pop()!.replace(/^\^/, "");
          return part.slice(1, part.indexOf("]("));
        })}
    </>
  );
}

/** Holds a masthead title's line while the note is read. */
export const TitleWait = () => (
  <span className="aed-title-wait">
    <span className="sr-only">Loading</span>
  </span>
);

/** What a page could not read, as one line above its list; nothing when it read everything. */
export const noticeOf = (...notices: (string | false | null | undefined)[]) => {
  const text = notices.filter(Boolean).join(" ");
  return text ? (
    <>
      <InlineText text={text} />{" "}
      <ViewLink className="aed-text-button" view={VIEW.home} params={{ [RECORD]: READ }}>
        What was read
      </ViewLink>
    </>
  ) : undefined;
};

// ---- Links ----

function follow(e: MouseEvent, go: () => void) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  e.preventDefault();
  go();
}

type Params = Record<string, string | number | boolean>;
const contextOf = (view: string) => (view === VIEW.home ? GROUP : STANDALONE);

/** Where another Delivery view opens, for an action or a row: its address and the way there. */
export function useOpenView() {
  const nav = usePageNavigation();
  return (view: string, params?: Params) => ({
    href: workspaceViewHref(view, contextOf(view), params),
    onOpen: () => nav.openView(view, contextOf(view), params),
  });
}

/** A link to another Delivery view with its scope in declared params. */
export function ViewLink({
  view,
  params,
  className,
  children,
  label,
}: {
  view: string;
  params?: Params;
  className?: string;
  children: ReactNode;
  label?: string;
}) {
  const { href, onOpen } = useOpenView()(view, params);
  return (
    <a
      className={className}
      aria-label={label}
      href={href}
      onClick={(e) => follow(e, () => void onOpen())}
    >
      {children}
    </a>
  );
}

type Place = { path: string; kind?: string | null; params?: Record<string, string> };

/** Where a record opens: its note, or its Delivery page when there are params to carry. */
export function useOpenRecord() {
  const nav = usePageNavigation();
  return ({ path, kind, params }: Place) => {
    const ref = noteRef(path);
    const view = kind && params ? (SPEC_VIEW[kind] ?? EFFORT_VIEW[kind]) : undefined;
    if (view && kind) {
      const context = { kind: "node", type: kind, ref } as const;
      return {
        href: workspaceViewHref(view, context, params),
        onOpen: () => nav.openView(view, context, params),
      };
    }
    return {
      href: nodeHref(ref),
      onOpen: (options?: { beside: boolean }) => nav.openNode(ref, options),
    };
  };
}

export function RecordLink({
  children,
  className,
  ...place
}: Place & { children: ReactNode; className?: string }) {
  const { href, onOpen } = useOpenRecord()(place);
  return (
    <a href={href} className={className} onClick={(e) => follow(e, () => void onOpen())}>
      {children}
    </a>
  );
}

/**
 * The branch reader's params: the commit the live read saw, so a fork's `owner:branch` label or a
 * local branch that moved since still opens that snapshot, and the ref name as its label.
 */
export const branchParams = (path: string, name: string, tip?: string | null) => ({
  ref: tip || name,
  name,
  path,
});

type EffortPlace = {
  effort: { path: string; form?: string; onDefault?: boolean };
  refName?: string | null;
  tip?: string | null;
};

/** Where an effort opens: its note, or the branch reader for one that is only on a branch. */
export function useOpenEffort() {
  const view = useOpenView();
  const record = useOpenRecord();
  return ({ effort, refName, tip }: EffortPlace) =>
    effort.onDefault === false && refName
      ? view(VIEW.branch, branchParams(effort.path, refName, tip))
      : record({ path: effort.path });
}

export function EffortLink({ children, ...place }: EffortPlace & { children: ReactNode }) {
  const { href, onOpen } = useOpenEffort()(place);
  return (
    <a href={href} onClick={(e) => follow(e, () => void onOpen())}>
      {children}
    </a>
  );
}

/**
 * Pull request numbers in order, the first three shown and the rest as "+N", each a link where its
 * page is known. Numbers an effort names only in its Actual Delivered prose say so on hover.
 */
export function PrList({ prs, prose, ctx }: { prs: string[]; prose?: boolean; ctx: Context }) {
  const sorted = [...prs].sort(byPrNumber);
  const more = sorted.length - 3;
  return (
    <span title={`${prose ? "Named in Actual Delivered: " : ""}${sorted.join(" ")}`}>
      {sorted.slice(0, 3).map((pr, i) => {
        const url = pullRequestUrl(pr, ctx);
        const label = /(\d+)\D*$/.exec(pr)?.[1];
        const text = label ? `#${label}` : pr;
        return (
          <span key={pr}>
            {i > 0 && " "}
            {url ? (
              <a href={url} target="_blank" rel="noreferrer">
                {text}
              </a>
            ) : (
              text
            )}
          </span>
        );
      })}
      {more > 0 && ` +${more}`}
    </span>
  );
}

/** A band's one way on, at its end: a link to where its rows are worked through. */
export function BandLink({
  view,
  params,
  children,
}: {
  view: string;
  params?: Params;
  children: ReactNode;
}) {
  return (
    <span className="aed-go">
      <ViewLink view={view} params={params}>
        {children}
      </ViewLink>
    </span>
  );
}

/** Drafts a request in Rhizome chat, or copies it where there is no chat; `said` tells which. */
export function useDraft(text: string) {
  const nav = usePageNavigation();
  const [said, setSaid] = useState<string | null>(null);
  const run = () =>
    void nav.sendToChat(text, { mode: "draft" }).catch(() =>
      navigator.clipboard.writeText(text).then(
        () => setSaid("Copied the request"),
        () => setSaid("Could not copy the request"),
      ),
    );
  return { run, said };
}

/** A band's one request, for all its rows at once. */
export function BandRequest({ text, children }: { text: string; children: string }) {
  const { run, said } = useDraft(text);
  return (
    <span className="aed-go">
      <button type="button" onClick={run}>
        <span aria-live="polite">{said ?? children}</span>
      </button>
    </span>
  );
}

// ---- Marks ----

export const STATE_ORDER = ["satisfied", "delivered", "in-flight", "ready", "draft"] as const;
export const STATE_LABEL: Record<string, string> = Object.fromEntries(
  STORY_BANDS.map((b) => [b.key, b.title]),
);

const STORY_MARK: Record<string, { fill: "done" | "half" | "ring" | "dashed"; color?: string }> = {
  satisfied: { fill: "done" },
  delivered: { fill: "half" },
  "in-flight": { fill: "half", color: "var(--info)" },
  ready: { fill: "ring" },
  draft: { fill: "dashed" },
};

/** A story's state: a check once satisfied, half once landed, a ring when ready, dashed as a draft. */
export function StoryMark({ state, showLabel }: { state: string; showLabel?: boolean }) {
  return (
    <Mark
      {...(STORY_MARK[state] ?? { fill: "dashed" })}
      label={STATE_LABEL[state] ?? "Not in the index"}
      showLabel={showLabel}
    />
  );
}

/** "Experience" from "ExperienceSpec": the type without the word every spec shares. */
export const kindLabel = (kind: string) => kind.replace(/Spec$/, "") || "Spec";

/** A spec's dot, grey once the spec is archived or superseded. */
export const SpecMark = ({ spec }: { spec: { kind: string; status: string } }) => (
  <Mark
    kind="type"
    color={retiredSpec(spec) ? "var(--mark-quiet)" : "var(--type-11)"}
    label={`${kindLabel(spec.kind)} spec, ${spec.status}`}
  />
);

/** An effort's position: half and blue while it is worked on, half while something is owed. */
export function EffortMark({
  position,
}: {
  position: { key: string; label: string } | null | undefined;
}) {
  const key = position?.key ?? "";
  const quiet = position?.label.endsWith("quiet");
  return (
    <Mark
      {...(key === "done"
        ? { fill: "done" as const }
        : key === "archived" || quiet
          ? { fill: "dashed" as const }
          : key === "in-review" || key === "on-branch"
            ? { fill: "half" as const, color: "var(--info)" }
            : key === "landed-open"
              ? { fill: "ring" as const }
              : { fill: "half" as const })}
      label={position?.label ?? "Position not read"}
    />
  );
}

export const CHECK_KIND: Record<string, string> = {
  decision: "Decision",
  "click-through": "Walkthrough",
  "live run": "Live run",
  soak: "Soak",
  install: "Install",
  check: "Check",
};
export const checkKind = (kind: string) =>
  CHECK_KIND[kind.toLowerCase()] ?? kind.replace(/^./, (c) => c.toUpperCase());

/** What an owed check asks for: a decision's diamond, a pointer for a walk through the app, else a box. */
export function CheckMark({ kind, yours }: { kind: string; yours?: boolean }) {
  const label = `${checkKind(kind)}${yours ? ", yours" : ""}`;
  if (kind.toLowerCase() === "click-through")
    return (
      <span className="aed-icon" title={label}>
        <MousePointerClick size={15} strokeWidth={1.75} aria-hidden="true" />
        <span className="sr-only">{label}</span>
      </span>
    );
  return (
    <Mark
      kind={isDecision(kind) ? "decision" : "commitment"}
      fill={yours ? "solid" : "ring"}
      label={label}
    />
  );
}

// ---- Bars ----

const BAR_LIMIT = 40;
const BAR_WORDS: Record<string, string> = {
  satisfied: "satisfied",
  delivered: "landed, to settle",
  "in-flight": "in flight",
  ready: "ready, no effort yet",
  draft: "draft",
};

/**
 * A spec's stories as one bar, a segment for each: solid is satisfied, grey has landed, half is in
 * flight, hollow is ready, dashed is a draft. Past forty, a segment stands for a whole state. `legend`
 * adds the counts in words under it.
 */
export function StoryBar({
  states,
  legend,
  small,
}: {
  states: string[];
  legend?: boolean;
  small?: boolean;
}) {
  const parts = STATE_ORDER.map((key) => ({
    key,
    n: states.filter((s) => s === key).length,
  })).filter((p) => p.n);
  if (!parts.length) return null;
  const whole = states.length > (small ? BAR_LIMIT / 2 : BAR_LIMIT);
  const text = parts.map((p) => `${p.n} ${BAR_WORDS[p.key]}`).join(", ");
  return (
    <>
      <span
        className="aed-bar"
        data-small={small || undefined}
        role="img"
        aria-label={text}
        title={text}
      >
        {parts.flatMap((p) =>
          whole
            ? [<i key={p.key} data-state={p.key} style={{ flexGrow: p.n }} />]
            : Array.from({ length: p.n }, (_, i) => <i key={`${p.key}${i}`} data-state={p.key} />),
        )}
      </span>
      {legend && (
        <span className="aed-bar-key" aria-hidden="true">
          {parts.map((p) => (
            <span key={p.key}>
              <i data-state={p.key} />
              <b>{p.n}</b> {BAR_WORDS[p.key]}
            </span>
          ))}
        </span>
      )}
    </>
  );
}

type Gate = Parameters<typeof stages>[0][number];
const STAGE_WORD: Record<string, string> = {
  done: "done",
  next: "next",
  open: "not yet",
  unread: "not read",
};
const dated = (text: string) => text.replace(/\b\d{4}-\d{2}-\d{2}\b/g, (d) => day(d));

/**
 * An effort's eight stages, plan to owed checks: solid is done, the outlined one is next, hollow is
 * still to come, and dashed was not read, so it is never mistaken for a failure. `full` puts each
 * stage's name and detail under it.
 */
export function StageTrack({
  gates,
  full,
  reading,
}: {
  gates: Gate[];
  full?: boolean;
  /** Git and GitHub have not answered, so the stages may still change. */
  reading?: boolean;
}) {
  const list = stages(gates);
  const { text: done, next } = stageSummary(list);
  if (full)
    return (
      <>
        <ol className="aed-track" aria-label="Stages" aria-busy={reading || undefined}>
          {list.map((s) => (
            <li key={s.key} data-state={s.state} title={dated(s.detail)}>
              <i aria-hidden="true" />
              <b>{s.label}</b>
              <span className="sr-only">, {STAGE_WORD[s.state]}: </span>
              <span className="aed-track-detail">{dated(s.detail)}</span>
            </li>
          ))}
        </ol>
        {/* Where the stages have no room for their names. */}
        <p className="aed-track-said" aria-hidden="true">
          <span>{done}</span>
          {next && !reading && <b>Next: {next}</b>}
        </p>
      </>
    );
  const text = list.map((s) => `${s.label}: ${STAGE_WORD[s.state]}, ${dated(s.detail)}`);
  return (
    <span
      className="aed-track-mini"
      role="img"
      aria-label={text.join("; ")}
      title={text.join("\n")}
    >
      {list.map((s) => (
        <i key={s.key} data-state={s.state} />
      ))}
    </span>
  );
}

/** The stage track with its next step in words, as the In hand panel lists an effort. */
export function GateTrack({ gates, next }: { gates: Gate[]; next?: boolean }) {
  const step = next ? stageSummary(stages(gates)).next : null;
  return (
    <span className="aed-gates">
      <StageTrack gates={gates} />
      {step && <span className="aed-quiet">next: {step}</span>}
    </span>
  );
}

// ---- Previews ----

type Preview = {
  dryRun?: boolean;
  plan?: string;
  edits?: { path: string; summary: string }[];
  refused?: unknown;
  notes?: string[];
  /** Settle's rows: the stories the dry run would mark. */
  stories?: { story: string }[];
};

/** Ids, the first eight shown and the rest behind a toggle. */
function IdList({ ids }: { ids: string[] }) {
  const [all, setAll] = useState(false);
  const shown = all ? ids : ids.slice(0, 8);
  return (
    <p className="aed-ids">
      {shown.map((id) => (
        <code key={id}>{id}</code>
      ))}
      {ids.length > shown.length && (
        <button type="button" className="aed-text-button" onClick={() => setAll(true)}>
          {ids.length - shown.length} more
        </button>
      )}
    </p>
  );
}

const Hand = ({ text, label }: { text: string; label?: string }) => (
  <p className="aed-hand">
    {label && <span className="aed-quiet">{label}</span>}
    <SendToChatButton text={text} size="sm" mode="draft" />
  </p>
);

export type WriteProps = {
  action: string;
  input: Record<string, unknown>;
  route: string;
  /** Names the dialog: what the preview would change. */
  label: string;
  fallback: string;
  /** Where the stories came from, said beside the counts ("ready in a completed effort, picked in Drift"). */
  scope?: string;
};

/**
 * Runs a write action as a dry run and shows its edits, then hands the change to an agent. Nothing is
 * written from the view. When the action does not run, it offers the same request to an agent instead.
 */
export function useWritePreview({ action, input, route, label, fallback, scope }: WriteProps) {
  const command = useActionCommand<Preview>(`agentic-engineering/${action}`);
  const asked = Array.isArray(input.stories) ? (input.stories as string[]) : null;
  const [open, setOpen] = useState(false);
  const run = () => {
    setOpen(true);
    command.reset();
    command.mutate({ ...input, "dry-run": true } as never);
  };
  const result = command.data;
  const edits = result?.edits ?? [];
  const byNote = new Map<string, string[]>();
  for (const e of edits) byNote.set(e.path, [...(byNote.get(e.path) ?? []), e.summary]);
  const notes = [...byNote];
  // `refused` is the action's own answer (stale plan, bad input); `notRun` is the runtime declining
  // to run it at all (untrusted repository, action not installed), which falls back to a request.
  const refused = result?.refused ?? null;
  const notRun = command.error ? reasonOf(command.error) : null;
  const missing =
    asked && result?.stories
      ? asked.filter((id) => !result.stories?.some((r) => r.story === id))
      : [];
  const dialog = (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{label}</DialogTitle>
          <DialogDescription>
            This preview of {action} makes no edits. You can ask an agent to apply the changes after
            review.
          </DialogDescription>
        </DialogHeader>
        <div className="aed-sheet">
          {command.isPending && <p className="aed-quiet">Running the dry run…</p>}
          {refused != null && (
            <>
              <p className="aed-refused">
                Refused: {Array.isArray(refused) ? refused.join("; ") : String(refused)}
              </p>
              <p className="aed-quiet">
                Nothing was previewed. An agent can preview the same set where the evidence can be
                read.
              </p>
              <Hand text={fallback} />
            </>
          )}
          {notRun && (
            <>
              <p className="aed-quiet">
                The {action} action did not run: <InlineText text={notRun} />. Hand the request to
                an agent instead; it previews the edits before applying them.
              </p>
              <Hand text={fallback} />
            </>
          )}
          {result && !refused && (
            <>
              <p>
                <b>
                  {plural(edits.length, "edit")} in {plural(notes.length, "note")}
                </b>
                {asked && result.stories && (
                  <>
                    {scope ? `, for ${scope}` : ""}.{" "}
                    {missing.length
                      ? `${result.stories.length} of ${plural(asked.length, "story", "stories")} are covered.`
                      : asked.length === 1
                        ? "The one story in scope is covered."
                        : `All ${asked.length} stories in scope are covered.`}
                  </>
                )}
              </p>
              <div className="aed-sheet-body">
                {missing.length > 0 && (
                  <>
                    <p className="aed-quiet">Left out, for the reasons the run gives below:</p>
                    <IdList ids={missing} />
                  </>
                )}
                {notes.map(([path, summaries]) => (
                  <div key={path} className="aed-edits">
                    <code>{path}</code>
                    <ul>
                      {summaries.map((said) => (
                        <li key={said}>{said}</li>
                      ))}
                    </ul>
                  </div>
                ))}
                {result.notes && result.notes.length > 0 && (
                  <details open={missing.length > 0 || !edits.length}>
                    <summary>What the run did not read ({result.notes.length})</summary>
                    <ul>
                      {result.notes.map((n) => (
                        <li key={n}>
                          <InlineText text={n} />
                        </li>
                      ))}
                    </ul>
                  </details>
                )}
              </div>
              {edits.length > 0 && (
                <Hand
                  text={applyPreview(action, input, edits, route, result.plan ?? null)}
                  label="Hand to an agent"
                />
              )}
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
  return { run, dialog };
}

/** A write preview as an action in a leaf's foot. */
export function WriteAction({
  children,
  shortcut,
  ...write
}: WriteProps & { children: ReactNode; shortcut?: string }) {
  const { run, dialog } = useWritePreview(write);
  return (
    <>
      <LeafAction icon={<Eye />} shortcut={shortcut} onClick={run}>
        {children}
      </LeafAction>
      {dialog}
    </>
  );
}
