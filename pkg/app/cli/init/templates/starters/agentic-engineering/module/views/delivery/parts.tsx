// Shared page parts: area anatomy, links that carry their scope, state marks, the gate track,
// requests, and the write preview sheet. Every link here opens exactly what its label names.
import { createContext, useContext, useEffect, useState } from "react";
import type { MouseEvent, ReactNode } from "react";
import {
  SendToChatButton,
  nodeHref,
  useActionCommand,
  usePageNavigation,
  useViewConfiguration,
  useViewParams,
  workspaceViewHref,
} from "@rhizome/kit";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@rhizome/ui";
import { Eye, MessageSquare } from "lucide-react";
import { byPrNumber } from "./lib/model.mjs";
import { applyPreview } from "./lib/requests.mjs";
import "./delivery.css";
import "./parts.css";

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
  hideTitle,
  children,
}: {
  title: string;
  /** The host already shows this title above the page (Home under the Agentic Engineering group header). */
  hideTitle?: boolean;
  children?: ReactNode;
}) {
  return (
    <header className="aed-head">
      <h1 className={hideTitle ? "aed-sr" : undefined}>{title}</h1>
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
  children,
  className,
}: {
  story: { id: string; path: string };
  specKind?: string | null;
  specPath?: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <RecordLink
      path={specPath ?? story.path}
      kind={specKind ?? null}
      params={{ story: story.id }}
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
};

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
}: {
  action: string;
  input: Record<string, unknown>;
  route: string;
  label: string;
  fallback: string;
}) {
  const command = useActionCommand<Preview>(`agentic-engineering/${action}`);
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
  return (
    <>
      <button type="button" className="aed-row-req aed-row-req-on" onClick={run}>
        <Eye aria-hidden="true" size={13} strokeWidth={1.75} />
        {label}
      </button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{label}</DialogTitle>
            <DialogDescription>
              A dry run of {action}. Nothing has been written; an agent applies it on a branch after
              you check the edits.
            </DialogDescription>
          </DialogHeader>
          <div className="aed-sheet">
            {command.isPending && <p className="aed-muted">Running the dry run…</p>}
            {refused != null && (
              <p className="aed-refused">
                Refused: {Array.isArray(refused) ? refused.join("; ") : String(refused)}
              </p>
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
