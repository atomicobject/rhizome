// Shared page parts: area anatomy, links that carry their scope, state marks, the gate track,
// requests, and the write preview sheet. Every link here opens exactly what its label names.
import { createContext, useContext, useEffect, useState, useSyncExternalStore } from "react";
import type { MouseEvent, ReactNode } from "react";
import {
  SendToChatButton,
  nodeHref,
  useActionCommand,
  usePageNavigation,
  useViewConfiguration,
  useViewHeader,
  useViewParams,
  workspaceViewHref,
} from "@rhizome/kit";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@rhizome/ui";
import { ChevronRight, Eye, MessageSquare, type LucideIcon } from "lucide-react";
import { byPrNumber } from "./lib/model.mjs";
import { applyPreview } from "./lib/requests.mjs";
import "./delivery.css";
import "./parts.css";
import "./review.css";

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

export const plural = (n: number, word: string, many = `${word}s`) =>
  `${n} ${n === 1 ? word : many}`;

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
/** "3 Dec", with the year when it is not this year's. */
export function day(iso: string | null | undefined) {
  if (!iso) return "";
  const d = new Date(iso.length === 10 ? `${iso}T00:00:00Z` : iso);
  if (Number.isNaN(d.getTime())) return iso;
  const year = d.getUTCFullYear() === new Date().getUTCFullYear() ? "" : ` ${d.getUTCFullYear()}`;
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}${year}`;
}

export const noteRef = (path: string) => ({ notePath: path, kind: "NOTE" });

// ---- Page and area anatomy ----

export function Page({ children, label }: { children: ReactNode; label?: string }) {
  return (
    <main className="aed-page" aria-label={label}>
      {children}
    </main>
  );
}

export function AreaHeader({
  title,
  record,
  children,
}: {
  title: string;
  /** The title names the record this page opened, which the workspace header does not. */
  record?: boolean;
  children?: ReactNode;
}) {
  const { shown } = useViewHeader(null);
  return (
    <header className="aed-head">
      <h1 className={shown && !record ? "aed-sr" : undefined}>{title}</h1>
      {children && <p>{children}</p>}
    </header>
  );
}

export type Tab = { value: string; label: string; count?: number };

/** The page's perspectives as an underline tab bar; tabs the data cannot fill are left out. */
export function AreaTabs({ label, tabs, value }: { label: string; tabs: Tab[]; value: string }) {
  const nav = usePageNavigation();
  return (
    <div role="tablist" aria-label={label} className="aed-tabs">
      {tabs.map((t) => (
        <button
          key={t.value}
          type="button"
          role="tab"
          aria-selected={t.value === value}
          className="aed-tab"
          onClick={() => nav.setViewParams({ tab: t.value })}
        >
          {t.label}
          {t.count !== undefined && <span className="aed-tab-n">{t.count}</span>}
        </button>
      ))}
    </div>
  );
}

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

const INLINE = /(`[^`]+`|\*\*[^*]+\*\*|\[\[[^\]]+\]\]|\[[^\]]+\]\([^)]+\))/g;
const TODO = /^\s*\[TODO\b[^\]]*\]\s*/i;
/**
 * A title or check written in Markdown: `code` and **bold** render; wiki and Markdown links show
 * their text. A leading [TODO: …] marker becomes a faint "To confirm" tag.
 */
export function InlineText({ text }: { text: string }) {
  const raw = String(text ?? "");
  const todo = TODO.test(raw);
  return (
    <>
      {todo && <span className="aed-tag aed-tag-faint">To confirm</span>}
      {todo && " "}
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

/**
 * Pull request numbers in order, the first three shown and the rest as "+N", with every number in the
 * title. Numbers an effort names only in its Actual Delivered prose are faint and say so.
 */
export function PrList({ prs, prose }: { prs: string[]; prose?: boolean }) {
  if (!prs.length) return null;
  const sorted = [...prs].sort(byPrNumber);
  const more = sorted.length - 3;
  const all = `${prose ? "Named in Actual Delivered: " : ""}${sorted.join(" ")}`;
  return (
    <span className={prose ? "aed-faint" : undefined} title={more > 0 || prose ? all : undefined}>
      {sorted.slice(0, 3).join(" ")}
      {more > 0 ? ` +${more}` : ""}
    </span>
  );
}

/** True when a story's title already starts with its short id (US3 - …), so the id need not repeat. */
export const idInTitle = (id: string, title: string) => {
  const n = /-US(\d+)$/.exec(id)?.[1];
  return Boolean(n) && new RegExp(`^US0*${n}\\b`).test(title.trim());
};

export function Notices({ items }: { items: string[] }) {
  if (!items.length) return null;
  return (
    <div className="aed-notices" role="status">
      {items.map((text) => (
        <p key={text} className="aed-notice">
          {text}
        </p>
      ))}
    </div>
  );
}

// ---- Links ----

function follow(e: MouseEvent, go: () => void) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  e.preventDefault();
  go();
}

/** A link to another Delivery view with its scope in declared params. */
export function ViewLink({
  view,
  params,
  className = "aed-pl",
  children,
  label,
}: {
  view: string;
  params?: Record<string, string | number | boolean>;
  className?: string;
  children: ReactNode;
  label?: string;
}) {
  const nav = usePageNavigation();
  const context = view === VIEW.home ? GROUP : STANDALONE;
  return (
    <a
      className={className}
      aria-label={label}
      href={workspaceViewHref(view, context, params)}
      onClick={(e) => follow(e, () => nav.openView(view, context, params))}
    >
      {children}
    </a>
  );
}

/** A record title in ink that opens the note, or its Delivery page with params. */
export function RecordLink({
  path,
  kind,
  params,
  children,
  className = "aed-title",
}: {
  path: string;
  kind?: string | null;
  params?: Record<string, string>;
  children: ReactNode;
  className?: string;
}) {
  const nav = usePageNavigation();
  const ref = noteRef(path);
  const view = (kind && (SPEC_VIEW[kind] ?? EFFORT_VIEW[kind])) || null;
  if (view && params && kind) {
    const context = { kind: "node", type: kind, ref } as const;
    return (
      <a
        className={className}
        href={workspaceViewHref(view, context, params)}
        onClick={(e) => follow(e, () => nav.openView(view, context, params))}
      >
        {children}
      </a>
    );
  }
  return (
    <a
      className={className}
      href={nodeHref(ref)}
      onClick={(e) => follow(e, () => nav.openNode(ref))}
    >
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

/** An effort: indexed ones open their note; branch-only ones open the branch reader. */
export function EffortLink({
  effort,
  refName,
  tip,
  children,
}: {
  effort: { path: string; form?: string; onDefault?: boolean };
  refName?: string | null;
  tip?: string | null;
  children: ReactNode;
}) {
  if (effort.onDefault === false && refName)
    return (
      <ViewLink
        view={VIEW.branch}
        params={branchParams(effort.path, refName, tip)}
        className="aed-title"
      >
        {children}
      </ViewLink>
    );
  return <RecordLink path={effort.path}>{children}</RecordLink>;
}

/** A story opens on its spec's page, focused on the story. */
export function StoryLink({
  story,
  specKind,
  specPath,
  params,
  children,
  className,
}: {
  story: { id: string; path: string };
  specKind?: string | null;
  specPath?: string;
  /** More scope to carry, such as the Drift cell the story was picked from. */
  params?: Record<string, string>;
  children: ReactNode;
  className?: string;
}) {
  return (
    <RecordLink
      path={specPath ?? story.path}
      kind={specKind ?? null}
      params={{ ...params, story: story.id }}
      className={className}
    >
      {children}
    </RecordLink>
  );
}

// ---- Marks ----

const STATE_CLASS: Record<string, string> = {
  satisfied: "aed-s-satisfied",
  delivered: "aed-s-delivered",
  "in-flight": "aed-s-inflight",
  ready: "aed-s-ready",
  draft: "aed-s-draft",
};
/**
 * How a block was derived, behind a quiet toggle at the end of its one-line caption. It renders
 * inline, so it can sit inside a caption paragraph.
 */
export function About({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      {" "}
      <button
        type="button"
        className="aed-about"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        About this
      </button>
      {open && <span className="aed-about-text">{children}</span>}
    </>
  );
}

export const STATE_ORDER = ["satisfied", "delivered", "in-flight", "ready", "draft"] as const;
export const STATE_LABEL: Record<string, string> = {
  satisfied: "Satisfied",
  delivered: "Delivered, not settled",
  "in-flight": "In flight",
  ready: "Ready",
  draft: "Draft",
};

export function StateMark({ state, label }: { state: string; label?: ReactNode }) {
  return (
    <span className="aed-state">
      <i className={`aed-mark ${STATE_CLASS[state] ?? "aed-s-none"}`} aria-hidden="true" />
      {label ?? STATE_LABEL[state] ?? state}
    </span>
  );
}

export function StateLegend({ states = STATE_ORDER }: { states?: readonly string[] }) {
  return (
    <p className="aed-legend">
      {states.map((s) => (
        <StateMark key={s} state={s} />
      ))}
    </p>
  );
}

type Gate = { key: string; label: string; state: string; detail: string; next?: string };
const GATE_CLASS: Record<string, string> = {
  filled: "aed-gate-yes",
  hollow: "aed-gate-no",
  unknown: "aed-gate-unknown",
};
const GATE_WORD: Record<string, string> = { filled: "yes", hollow: "no", unknown: "not read" };

const GATE_GROUPS = [
  ["scope", "approval", "closed"],
  ["pr", "checks", "review"],
  ["landed", "owed"],
];
const dated = (text: string) => text.replace(/\b\d{4}-\d{2}-\d{2}\b/g, (d) => day(d));

const NEXT: Record<string, string> = {
  scope: "freeze the scope",
  approval: "record plan approval",
  closed: "close the effort",
  pr: "open a pull request",
  checks: "pass checks",
  review: "settle review",
  landed: "land it",
  owed: "settle owed checks",
};
/**
 * The first gate not yet met, in track order, as the step it needs; null when nothing is left. A
 * pending gate that names its step (mergeability not computed yet) counts as not met. Once the work
 * has landed, the change gates are history: closing it and settling its checks remain.
 */
export function nextGate(gates: Gate[]) {
  const landed = gates.some((x) => x.key === "landed" && x.state === "filled");
  const open = (x: Gate) => x.state === "hollow" || (x.state === "unknown" && Boolean(x.next));
  const g = landed
    ? gates.find((x) => (x.key === "closed" || x.key === "owed") && x.state === "hollow")
    : gates.find(open);
  return g ? (g.next ?? NEXT[g.key] ?? g.label.toLowerCase()) : null;
}

/**
 * Eight marks in three clusters (plan, change, landing); the label lists every gate so the marks
 * are never colour or shape alone. `next` follows the marks with the first gate still open, in
 * words. The full form is a two-column list, in track order down each column.
 */
export function GateTrack({
  gates,
  full,
  next,
}: {
  gates: Gate[];
  full?: boolean;
  next?: boolean;
}) {
  if (full)
    return (
      <ul className="aed-gates-full" aria-label="Gate track">
        {gates.map((g) => (
          <li key={g.key} data-gate={GATE_WORD[g.state]}>
            <i className={`aed-gate ${GATE_CLASS[g.state]}`} aria-hidden="true" />
            <span>
              <span className="aed-gate-name">{g.label}</span>
              <span className="aed-faint"> · {dated(g.detail)}</span>
            </span>
          </li>
        ))}
      </ul>
    );
  const text = gates.map((g) => `${g.label}: ${dated(g.detail)}`).join("; ");
  const open = next ? nextGate(gates) : null;
  return (
    <span className="aed-gates-line">
      <span className="aed-gates" role="img" aria-label={text} title={text.replace(/; /g, "\n")}>
        {GATE_GROUPS.map((keys) => (
          <span key={keys[0]} className="aed-gate-group">
            {keys.map((k) => {
              const g = gates.find((x) => x.key === k);
              return g ? <i key={k} className={`aed-gate ${GATE_CLASS[g.state]}`} /> : null;
            })}
          </span>
        ))}
      </span>
      {next && (
        <span className="aed-gate-next">
          {open
            ? `next: ${open}`
            : gates.some((g) => g.state === "hollow")
              ? "landed"
              : "nothing owed"}
        </span>
      )}
    </span>
  );
}

// ---- Requests and previews ----

/**
 * The quiet request for one row: a text button naming its action. Rows show it on hover or focus,
 * and always on touch screens and narrow pages (parts.css); `shown` keeps it visible. It drafts the
 * request in Rhizome chat, or copies it where there is no chat.
 */
export function RowRequest({
  text,
  label,
  draft = true,
  shown,
}: {
  text: string | (() => Promise<string>);
  label: string;
  draft?: boolean;
  shown?: boolean;
}) {
  const nav = usePageNavigation();
  const [said, setSaid] = useState<string | null>(null);
  useEffect(() => {
    if (!said) return;
    const t = setTimeout(() => setSaid(null), 2500);
    return () => clearTimeout(t);
  }, [said]);
  async function run() {
    let request = "";
    try {
      request = typeof text === "function" ? await text() : text;
      await nav.sendToChat(request, { mode: draft ? "draft" : "send" });
      setSaid(draft ? "Drafted in chat" : "Sent to chat");
    } catch {
      try {
        await navigator.clipboard.writeText(request);
        setSaid("Copied the request");
      } catch {
        setSaid("Could not copy the request");
      }
    }
  }
  return (
    <button
      type="button"
      className={`aed-row-req${shown ? " aed-row-req-on" : ""}`}
      onClick={run}
      title={draft ? "Draft this request in Rhizome chat" : "Send this request to Rhizome chat"}
    >
      <MessageSquare aria-hidden="true" size={13} strokeWidth={1.75} />
      <span aria-live="polite">{said ?? label}</span>
    </button>
  );
}

/** A request for an agent. Record-changing requests open as drafts the person finishes. */
export function Request({
  text,
  label,
  draft = true,
}: {
  text: string | (() => Promise<string>);
  label?: string;
  draft?: boolean;
}) {
  return (
    <span className="aed-request">
      {label && <span className="aed-muted">{label}</span>}
      <SendToChatButton text={text} size="sm" mode={draft ? "draft" : undefined} />
    </span>
  );
}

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
        <span key={id} className="aed-id">
          {id}
        </span>
      ))}
      {ids.length > shown.length && (
        <button type="button" className="aed-pl" onClick={() => setAll(true)}>
          {ids.length - shown.length} more
        </button>
      )}
    </p>
  );
}

/**
 * Runs a write action as a dry run and shows its edits in a sheet, then hands the change to an
 * agent. Nothing is written from the view. When the action is not installed, the sheet offers the
 * fallback request instead.
 */
export function WritePreview({
  action,
  input,
  route,
  label,
  fallback,
  scope,
  trigger,
}: {
  action: string;
  input: Record<string, unknown>;
  route: string;
  label: string;
  fallback: string;
  /** Where the stories came from, said beside the exact count ("authored ready, from Drift"). */
  scope?: string;
  /** The opener's text when it reads as an action link rather than a request button. */
  trigger?: ReactNode;
}) {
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
  // `refused` is the action's own answer (stale plan, bad input); `notRun` is the runtime declining
  // to run it at all (untrusted repository, action not installed), which falls back to a request.
  const refused = result?.refused ?? null;
  const notRun = command.error ? (command.error.reason ?? command.error.message) : null;
  const missing =
    asked && result?.stories
      ? asked.filter((id) => !result.stories?.some((r) => r.story === id))
      : [];
  return (
    <>
      {trigger ? (
        <button type="button" className="aed-link" onClick={run}>
          {trigger}
          <Icon of={Eye} size={14} />
        </button>
      ) : (
        <button type="button" className="aed-row-req aed-row-req-on" onClick={run}>
          <Eye aria-hidden="true" size={13} strokeWidth={1.75} />
          {label}
        </button>
      )}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{label}</DialogTitle>
            <DialogDescription>
              This preview of {action} makes no edits. You can ask an agent to apply the changes
              after review.
            </DialogDescription>
          </DialogHeader>
          <div className="aed-sheet">
            {asked && (
              <>
                <p>
                  Scope: exactly {plural(asked.length, "story", "stories")}
                  {scope ? `, ${scope}` : ""}.
                </p>
                <IdList ids={asked} />
              </>
            )}
            {command.isPending && <p className="aed-muted">Running the dry run…</p>}
            {refused != null && (
              <>
                <p className="aed-refused">
                  Refused: {Array.isArray(refused) ? refused.join("; ") : String(refused)}
                </p>
                <p className="aed-muted">
                  Nothing was previewed. An agent can preview the same set where the evidence can be
                  read.
                </p>
                <Request text={fallback} />
              </>
            )}
            {notRun && (
              <>
                <p className="aed-muted">
                  The {action} action did not run: {notRun}. Hand the request to an agent instead;
                  it previews the edits before applying them.
                </p>
                <Request text={fallback} />
              </>
            )}
            {result && !refused && (
              <>
                {asked && result.stories && (
                  <p>
                    {result.stories.length === asked.length
                      ? asked.length === 1
                        ? "The selected story is in the preview."
                        : `All ${asked.length} are in the preview.`
                      : `${result.stories.length} of ${asked.length} are in the preview.`}
                  </p>
                )}
                {missing.length > 0 && (
                  <>
                    <p className="aed-muted">
                      Left out of the preview, with the reason in the notes below:
                    </p>
                    <IdList ids={missing} />
                  </>
                )}
                <p>{plural(edits.length, "edit")} previewed:</p>
                <ul className="aed-edits">
                  {edits.map((e, i) => (
                    <li key={`${e.path}-${i}`}>
                      <span className="aed-id">{e.path}</span>
                      <span className="aed-sub">{e.summary}</span>
                    </li>
                  ))}
                </ul>
                {result.notes?.map((n) => (
                  <p key={n} className="aed-cap">
                    {n}
                  </p>
                ))}
                {edits.length > 0 && (
                  <Request
                    text={applyPreview(action, input, edits, route, result.plan ?? null)}
                    label="Hand to an agent"
                  />
                )}
              </>
            )}
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}

/** A visual's table twin, closed until asked for. */
export function Twin({
  children,
  label = "Show as a table",
}: {
  children: ReactNode;
  label?: string;
}) {
  return (
    <details className="aed-twin">
      <summary>{label}</summary>
      {children}
    </details>
  );
}

// ---- Review layout: the comps' page head, split, blocks, rows and marks ----

/** A Lucide icon at the comps' weight. */
export function Icon({ of: Of, size = 16 }: { of: LucideIcon; size?: number }) {
  return <Of size={size} strokeWidth={1.5} absoluteStrokeWidth aria-hidden="true" />;
}

/** The page's title row: title, a quiet subtitle, and actions at the end. */
export function PageHead({
  title,
  subtitle,
  actions,
}: {
  title: string;
  subtitle?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header className="aed-phead">
      <h1>{title}</h1>
      {subtitle && <span className="aed-psub">{subtitle}</span>}
      {actions && <div className="aed-tail">{actions}</div>}
    </header>
  );
}

/** Tabs under a page head, full bleed, with an optional quiet link at the end. */
export function PageTabs({
  label,
  tabs,
  value,
  tail,
  param = "tab",
}: {
  label: string;
  tabs: Tab[];
  value: string;
  tail?: ReactNode;
  /** The view param the tabs set; tabs inside a page mode pass their own. */
  param?: string;
}) {
  const nav = usePageNavigation();
  return (
    <div className="aed-ptabs">
      <div role="tablist" aria-label={label} className="aed-ptabs-list">
        {tabs.map((t) => (
          <button
            key={t.value}
            type="button"
            role="tab"
            aria-selected={t.value === value}
            className="aed-tab"
            onClick={() => nav.setViewParams({ [param]: t.value })}
          >
            {t.label}
            {t.count !== undefined && <span className="aed-tab-n">{t.count}</span>}
          </button>
        ))}
      </div>
      {tail && <div className="aed-tail">{tail}</div>}
    </div>
  );
}

/** A main column beside an inspector. */
// The width at which `.aed-page`'s container query stacks the inspector under the list: an 820px
// container plus the page's 22px side padding.
const NARROW = "(max-width: 864px)";

/** True while the page is narrow enough that a side inspector would stack under the whole list. */
/** The folder all these note paths share, for a scoped search; undefined when none. */
export function commonFolder(paths: string[]) {
  const dirs = paths.map((p) => p.split("/").slice(0, -1));
  if (!dirs.length) return undefined;
  const common = dirs.reduce((a, b) => a.filter((part, i) => b[i] === part));
  return common.length ? common.join("/") : undefined;
}

export function useNarrow() {
  return useSyncExternalStore(
    (change) => {
      const query = window.matchMedia(NARROW);
      query.addEventListener("change", change);
      return () => query.removeEventListener("change", change);
    },
    () => window.matchMedia(NARROW).matches,
  );
}

export function Split({
  main,
  side,
  label,
  className,
}: {
  main: ReactNode;
  side: ReactNode;
  /** Names the inspector for assistive technology. */
  label: string;
  className?: string;
}) {
  return (
    <div className={`aed-split${className ? ` ${className}` : ""}`}>
      <section>{main}</section>
      {side != null && (
        <aside className="aed-side" aria-label={label}>
          {side}
        </aside>
      )}
    </div>
  );
}

export function Block({ children, cut }: { children: ReactNode; cut?: boolean }) {
  return <div className={`aed-block${cut ? " aed-block-cut" : ""}`}>{children}</div>;
}

export function Heading({
  title,
  count,
  tail,
}: {
  title: ReactNode;
  count?: number;
  tail?: ReactNode;
}) {
  return (
    <div className="aed-heading">
      <h2>
        {title}
        {count !== undefined && <span className="aed-num">{count}</span>}
      </h2>
      {tail && <div className="aed-tail">{tail}</div>}
    </div>
  );
}

/** A short answer: a heading, a sentence or two, and the links that act on it. */
export function Reading({
  title,
  children,
  actions,
}: {
  title: ReactNode;
  children?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <div className="aed-reading">
      <h3>{title}</h3>
      {children && <p>{children}</p>}
      {actions && <div className="aed-actions">{actions}</div>}
    </div>
  );
}

export function Crumbs({ parts }: { parts: ReactNode[] }) {
  return (
    <div className="aed-crumbs">
      {parts.map((p, i) => (
        <span key={i} className="aed-crumb">
          {i > 0 && <Icon of={ChevronRight} size={14} />}
          {p}
        </span>
      ))}
    </div>
  );
}

/** An authored status as the comps draw it: a ring for ready, dashed for draft, filled when satisfied. */
export function Mark({ status, children }: { status: string; children?: ReactNode }) {
  const kind =
    status === "satisfied" ? " aed-status-done" : status === "draft" ? " aed-status-omit" : "";
  return (
    <span className={`aed-status${kind}`}>
      <i aria-hidden="true" />
      {children ?? status[0].toUpperCase() + status.slice(1)}
    </span>
  );
}

export const Sep = () => (
  <span className="aed-sep" aria-hidden="true">
    ·
  </span>
);

/**
 * A row: a leading icon, a name with its detail, and a trailing edge. With `onClick` the whole row
 * is a button; with `view` it is a link to another Delivery view.
 */
export function Row({
  icon,
  name,
  detail,
  edge,
  size,
  picked,
  onClick,
  view,
  params,
  label,
}: {
  icon?: LucideIcon;
  name: ReactNode;
  detail?: ReactNode;
  edge?: ReactNode;
  size?: "lg" | "tight";
  picked?: boolean;
  onClick?: () => void;
  view?: string;
  params?: Record<string, string | number | boolean>;
  label?: string;
}) {
  const nav = usePageNavigation();
  const className = `aed-lrow${size ? ` aed-lrow-${size}` : ""}${picked ? " aed-lrow-pick" : ""}`;
  const body = (
    <>
      {icon && (
        <span className="aed-sym">
          <Icon of={icon} />
        </span>
      )}
      <span className="aed-grow">
        <span className="aed-rowname">{name}</span>
        {detail && <span className="aed-detail">{detail}</span>}
      </span>
      {edge && <span className="aed-edge">{edge}</span>}
    </>
  );
  if (onClick)
    return (
      <button
        type="button"
        className={className}
        aria-pressed={picked ?? false}
        aria-label={label}
        onClick={onClick}
      >
        {body}
      </button>
    );
  if (view) {
    const context = view === VIEW.home ? GROUP : STANDALONE;
    return (
      <a
        className={className}
        aria-label={label}
        href={workspaceViewHref(view, context, params)}
        onClick={(e) => follow(e, () => nav.openView(view, context, params))}
      >
        {body}
      </a>
    );
  }
  return <div className={className}>{body}</div>;
}

/** A teal action link with a trailing icon: to a Delivery view, or a button when given `onClick`. */
export function ActLink({
  children,
  icon,
  view,
  params,
  onClick,
  label,
}: {
  children: ReactNode;
  icon?: LucideIcon;
  view?: string;
  params?: Record<string, string | number | boolean>;
  onClick?: () => void;
  label?: string;
}) {
  const inner = (
    <>
      {children}
      {icon && <Icon of={icon} size={14} />}
    </>
  );
  if (view)
    return (
      <ViewLink view={view} params={params} className="aed-link" label={label}>
        {inner}
      </ViewLink>
    );
  return (
    <button type="button" className="aed-link" onClick={onClick} aria-label={label}>
      {inner}
    </button>
  );
}

/** A record opened from an action link (Open effort ↗) rather than an ink title. */
export function RecordAct({
  path,
  kind,
  params,
  icon,
  children,
}: {
  path: string;
  kind?: string | null;
  params?: Record<string, string>;
  icon?: LucideIcon;
  children: ReactNode;
}) {
  return (
    <RecordLink path={path} kind={kind} params={params} className="aed-link">
      {children}
      {icon && <Icon of={icon} size={14} />}
    </RecordLink>
  );
}

/** A request drafted in chat, drawn as an action link; it copies the text where there is no chat. */
export function ChatLink({
  text,
  children,
  icon = MessageSquare,
  draft = true,
}: {
  text: string | (() => Promise<string>);
  children: ReactNode;
  icon?: LucideIcon;
  draft?: boolean;
}) {
  const nav = usePageNavigation();
  const [said, setSaid] = useState<string | null>(null);
  useEffect(() => {
    if (!said) return;
    const t = setTimeout(() => setSaid(null), 2500);
    return () => clearTimeout(t);
  }, [said]);
  async function run() {
    let request = "";
    try {
      request = typeof text === "function" ? await text() : text;
      await nav.sendToChat(request, { mode: draft ? "draft" : "send" });
      setSaid(draft ? "Drafted in chat" : "Sent to chat");
    } catch {
      try {
        await navigator.clipboard.writeText(request);
        setSaid("Copied the request");
      } catch {
        setSaid("Could not copy the request");
      }
    }
  }
  return (
    <button type="button" className="aed-link" onClick={run}>
      <span aria-live="polite">{said ?? children}</span>
      <Icon of={icon} size={14} />
    </button>
  );
}

export function Btn({
  children,
  icon,
  focus,
  onClick,
  expanded,
  label,
}: {
  children: ReactNode;
  icon?: LucideIcon;
  /** The page's one primary move. */
  focus?: boolean;
  onClick?: () => void;
  expanded?: boolean;
  label?: string;
}) {
  return (
    <button
      type="button"
      className={`aed-btn${focus ? " aed-btn-focus" : ""}`}
      onClick={onClick}
      aria-expanded={expanded}
      aria-label={label}
    >
      {icon && <Icon of={icon} size={15} />}
      {children}
    </button>
  );
}

/** A small count in words, as a sentence reads it ("all three criteria"). */
export function words(n: number) {
  return (
    ["no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"][n] ??
    String(n)
  );
}

/** A story's short id (`US11`) from its full id (`SPEC-0143-US11`). */
export const shortId = (id: string) => /-(US\d+)$/.exec(id)?.[1] ?? id;

/** A story's title without the id some specs repeat in it ("US11 - Install…" → "Install…"). */
export const storyTitle = (title: string) =>
  title.replace(/^(?:[A-Z]+-\d+-)?US\d+\s*[-–—:]\s+/, "");
