// The reads every Delivery page shares: the portfolio summary from the index, the live plane from
// the in-flight action, and landing history from the history action. Positions, states, ranking
// and counts all come from lib/model.mjs; this file only reads and says what was not read.
import { useMemo } from "react";
import { typedRootCoverage, useActionQuery, useGraphQL } from "@rhizome/kit";
import {
  ACTION_ITEMS_QUERY,
  PORTFOLIO_QUERY,
  buildContext,
  normalizePortfolio,
} from "./lib/model.mjs";
import { listed, reasonOf } from "./lib/answers.mjs";

export type Context = ReturnType<typeof buildContext> & {
  /** Branches and pull requests are from the last answer: enough to place a record, not to act on it. */
  lastRead?: boolean;
};
export type Portfolio = ReturnType<typeof normalizePortfolio>;
export type Effort = Context["efforts"][number];
export type Spec = Portfolio["specs"][number];
export type Story = Portfolio["stories"][number];
/** One spec as `ledgerRows` gives it: its stories with their states, and its efforts, oldest first. */
export type SpecRow = Pick<Spec, "id" | "title" | "path" | "kind" | "status" | "lastUpdated"> & {
  stories: (Pick<Story, "id" | "title" | "status"> & { state: { key: string; label: string } })[];
  efforts: {
    id: string;
    name: string;
    path: string;
    position: string | null;
    date: string | null;
  }[];
  open: number;
};

type Live = Parameters<typeof buildContext>[1];
type History = Parameters<typeof buildContext>[2];

const ROOTS: Record<string, [string, string]> = {
  specLike: ["spec", "specs"],
  userStory: ["story", "stories"],
  effort: ["effort", "efforts"],
  decision: ["decision", "decisions"],
  actionItem: ["action item", "action items"],
};

/**
 * The portfolio summary, normalized by the shared model, with owed checks read beside it. The
 * action-items add-on is optional, so its read may fail; then owed checks are unread, never zero.
 * The portfolio waits for that read to settle so a page never shows a count it then takes back.
 */
export function usePortfolio() {
  const query = useGraphQL<Record<string, unknown>>(PORTFOLIO_QUERY, undefined, { partial: true });
  const owed = useGraphQL<{ actionItem?: unknown[] }>(ACTION_ITEMS_QUERY, undefined, {
    partial: true,
  });
  const owedItems = owed.data?.actionItem;
  const owedCoverage = owed.data && typedRootCoverage(owed.data)?.actionItem;
  const owedReason = owed.error
    ? `owed checks not read (${owed.error.message})${/cannot query field/i.test(owed.error.message) ? "; the action-items add-on may be off" : ""}`
    : owedCoverage && owedCoverage.status !== "complete"
      ? "owed checks not all read"
      : null;
  const portfolio = useMemo(
    () =>
      query.data && !owed.isPending
        ? {
            ...normalizePortfolio({ ...query.data, actionItem: owedItems }),
            // Checks from a capped or failed read still show; only a whole read can say none are owed.
            owedRead: Array.isArray(owedItems) && !owedReason,
          }
        : null,
    [query.data, owed.isPending, owedItems, owedReason],
  );
  const { notices, leftOut } = useMemo(() => {
    const out: string[] = [];
    const coverage = query.data
      ? { ...typedRootCoverage(query.data), ...(owed.data ? typedRootCoverage(owed.data) : {}) }
      : undefined;
    for (const [alias, [, label]] of Object.entries(ROOTS)) {
      const c = coverage?.[alias];
      if (c && c.status !== "complete")
        out.push(`Read ${c.returnedCount} ${label}; more exist, so ${label} counts are partial.`);
    }
    // Group tolerated errors by root so the notice names what is missing and why.
    const failed = new Map<string, { n: number; why: string }>();
    for (const e of [...(query.partialErrors ?? []), ...(owed.partialErrors ?? [])]) {
      const root = e.path?.[0] ?? "";
      const f = failed.get(root) ?? { n: 0, why: e.message };
      failed.set(root, { ...f, n: f.n + 1 });
    }
    const leftOut = [...failed].map(([root, { n, why }]) => ({
      what: `${n} ${(ROOTS[root] ?? ["record", "records"])[n === 1 ? 0 : 1]}`,
      why,
    }));
    if (leftOut.length) {
      const one = failed.size === 1 && [...failed.values()][0].n === 1;
      out.push(
        `${listed(leftOut.map((l) => l.what))} could not be read whole and ${one ? "is" : "are"} left out.`,
      );
    }
    return { notices: out, leftOut };
  }, [query.data, query.partialErrors, owed.data, owed.partialErrors]);
  return { query, portfolio, notices, leftOut, owedReason };
}

/** What the live read said about itself, as one sentence each for Git and for pull requests. */
export type LiveRead = {
  /** No fresh answer yet, also while the last one shows. */
  pending: boolean;
  git: string | null;
  gh: string | null;
};

/**
 * Work on branches, worktrees and pull requests, from the in-flight action. GitHub takes a second or
 * more, so with `last` the action's last answer places records until the fresh one arrives.
 */
export function useLive(enabled = true, every = 60_000, showLast = false) {
  const query = useActionQuery<NonNullable<Live>>(
    "agentic-engineering/in-flight",
    {},
    { enabled, refetchInterval: every, retry: false },
  );
  const pending = enabled && query.isPending;
  const last = useActionQuery<Live>(
    "agentic-engineering/in-flight",
    { last: true },
    { enabled: pending && showLast, refetchInterval: false, retry: false },
  );
  const live = query.data ?? (pending && showLast ? last.data : null) ?? null;
  const read: LiveRead = {
    pending,
    git: null,
    gh: null,
  };
  if (enabled && !query.isPending) {
    if (query.error) read.git = reasonOf(query.error);
    else if (!query.data?.read.git) read.git = query.data?.read.reason ?? "Git was not read";
    else if (!query.data.read.gh) read.gh = query.data.read.reason ?? "gh not found";
  }
  return { query, live, read };
}

/** Landing commits and release tags, from the history action. */
export function useHistory(enabled = true) {
  const query = useActionQuery<NonNullable<History>>(
    "agentic-engineering/history",
    {},
    { enabled, refetchInterval: false, retry: false },
  );
  const reason =
    enabled && !query.isPending
      ? query.error
        ? reasonOf(query.error)
        : query.data && !query.data.read.git
          ? (query.data.read.reason ?? "Git history was not read")
          : null
      : null;
  return { query, history: query.data ?? null, reason };
}

export type User = { path: string; name: string };
type UserRead = {
  ontology?: {
    currentUser?: {
      found: boolean;
      path?: string | null;
      title?: string | null;
      errorCode?: string | null;
    };
  };
};
const USER_QUERY = `query AgenticEngineeringCurrentUser { ontology { currentUser { found path title errorCode } } }`;

/** The configured current user (`rzm agent current-user set`), or null when none resolves to a Person. */
export function useCurrentUser(enabled = true): User | null {
  const query = useGraphQL<UserRead>(USER_QUERY, undefined, { enabled, partial: true });
  const user = query.data?.ontology?.currentUser;
  return user?.found && !user.errorCode && user.path
    ? { path: user.path, name: user.title ?? user.path }
    : null;
}

/**
 * The model context for a page. Pages that show nothing from Git pass live/history false and read
 * only the index. The context rebuilds when any read lands; until the live read answers, the
 * default branch alone, or the last live answer with `last`, places records.
 */
export function useDelivery(
  options: {
    live?: boolean;
    /** Milliseconds between live reads, when once a minute is more than the page needs. */
    liveEvery?: number;
    history?: boolean;
    /**
     * Place records by the last live answer until the fresh one lands. For lists: a page
     * that says what to do next, such as merge or settle, waits.
     */
    last?: boolean;
    /** False when the page says what Git and pull requests it read in a block of its own. */
    readNotices?: boolean;
  } = {},
) {
  const { query, portfolio, notices: partial, leftOut, owedReason } = usePortfolio();
  const live = useLive(options.live ?? true, options.liveEvery, options.last);
  const history = useHistory(options.history ?? false);
  const lastRead = live.read.pending && live.live !== null;
  const ctx = useMemo(
    (): Context | null =>
      portfolio && {
        ...buildContext(portfolio, live.live, history.history, { owedReason }),
        lastRead,
      },
    [portfolio, live.live, history.history, owedReason, lastRead],
  );
  const notices: string[] = [...partial];
  const unread = ctx && !ctx.reads.owed ? (ctx.reads.owedReason ?? "owed checks not read") : null;
  if (unread) notices.push(`${unread[0].toUpperCase()}${unread.slice(1)}.`);
  const reads = options.readNotices !== false;
  if (reads && options.live !== false) {
    if (live.read.git && history.reason === live.read.git)
      notices.push(
        `Git was not read, so this shows the default branch and the notes' own dates: ${live.read.git}.`,
      );
    else if (live.read.git) notices.push(`Only the default branch is shown: ${live.read.git}.`);
    else if (live.read.gh) notices.push(`Pull requests were not read: ${live.read.gh}.`);
  }
  if (reads && options.history && history.reason && history.reason !== live.read.git)
    notices.push(`Landing dates are the notes' own, not read from Git: ${history.reason}.`);
  /** A read that places records has not answered, so the order of a list may still change. */
  const pending = live.read.pending || (options.history === true && history.query.isPending);
  /** Every record and branch was read, so a page may say that no effort has taken something. */
  const whole =
    !query.error &&
    partial.length === 0 &&
    !live.read.pending &&
    !live.read.git &&
    !live.live?.refs.some((ref) => ref.unread);
  return { query, ctx, notices, leftOut, live, history, pending, whole };
}
