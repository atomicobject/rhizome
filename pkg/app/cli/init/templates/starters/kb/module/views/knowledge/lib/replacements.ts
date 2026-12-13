// Replacements: an authored `supersedes` edge between two claims, read as "current replaced
// earlier". Pure, so Home, the directory, the assertion list and the record page say the same thing.
import type { Assertion, Citation } from "./knowledge.ts";
import type { Edge } from "./relations.ts";
import { makeResolver } from "./relations.ts";

type Dated = { path: string; validFrom?: string | null };
export type Replacement<T extends Dated = Assertion> = {
  current: T;
  replaced: T;
};

/** Every replacement between loaded claims, newest current position first. */
export function replacements<T extends Dated>(claims: T[], edges: Edge[]): Replacement<T>[] {
  const byPath = new Map(claims.map((a) => [a.path, a]));
  const out: Replacement<T>[] = [];
  const seen = new Set<string>();
  for (const e of edges) {
    if (e.rel !== "supersedes") continue;
    const current = byPath.get(e.from),
      replaced = byPath.get(e.to);
    const key = `${e.from}>${e.to}`;
    if (current && replaced && current !== replaced && !seen.has(key)) {
      seen.add(key);
      out.push({ current, replaced });
    }
  }
  return out.sort(
    (a, b) =>
      (b.current.validFrom ?? "").localeCompare(a.current.validFrom ?? "") ||
      a.current.path.localeCompare(b.current.path),
  );
}

/** A claim's authored supersedes links, as the decision scope read returns them: declared
 * Connections bullets (resolved by the index), frontmatter `connections:` (raw, resolved here)
 * and the Connections sections that declare `supersedes` toward it (`replacedBy`). */
export type Superseding = {
  path: string;
  kbId?: string | null;
  frontmatterSupersedes?: string[] | null;
  frontmatterSupersededBy?: string[] | null;
  connectionsSection?: {
    supersedes?: { path: string }[] | null;
    supersededBy?: { path: string }[] | null;
  } | null;
  replacedBy?: { ref?: { notePath?: string | null } | null }[] | null;
};
/** The canonical `supersedes` edges those links declare, each once; a declared inverse is turned
 * around. Raw targets resolve against `universe` (every assertion, from the orientation query) so a
 * partial read still names the far record; a target nothing resolves to is left out. */
export function supersedesEdges(
  claims: Superseding[],
  universe: { path: string; kbId?: string | null }[] = claims,
): Edge[] {
  const resolve = makeResolver(
    universe.map((a) => ({ key: a.path, kbId: a.kbId, notePath: a.path })),
  );
  const known = new Set(universe.map((a) => a.path));
  const out = new Map<string, Edge>();
  const add = (from?: string, to?: string) => {
    if (from && to && from !== to && known.has(from) && known.has(to))
      out.set(`${from}>${to}`, { from, to, rel: "supersedes", declaredBy: [] });
  };
  for (const a of claims) {
    for (const t of a.connectionsSection?.supersedes ?? []) add(a.path, t.path);
    for (const t of a.connectionsSection?.supersededBy ?? []) add(t.path, a.path);
    for (const raw of a.frontmatterSupersedes ?? []) add(a.path, resolve(raw));
    for (const raw of a.frontmatterSupersededBy ?? []) add(resolve(raw), a.path);
    for (const s of a.replacedBy ?? []) add(s.ref?.notePath ?? undefined, a.path);
  }
  return [...out.values()];
}

/** The ends of `edges` that `read` does not hold yet: what a scope read fetches next so each pair,
 * and the chain past it, has both records. */
export function unreadEnds(read: { path: string }[], edges: Edge[]): string[] {
  const have = new Set(read.map((a) => a.path));
  return [...new Set(edges.flatMap((e) => [e.from, e.to]))].filter((p) => !have.has(p)).sort();
}

const CHAIN_ROUNDS = 8;

export async function readDecisionChain<T extends Superseding>(
  paths: string[],
  universe: Superseding[] | undefined,
  readBatch: (paths: string[]) => Promise<{ nodes: T[]; complete: boolean }>,
) {
  const read = new Map<string, T>();
  let short = false;
  let next = paths;
  for (let round = 0; next.length && round < CHAIN_ROUNDS; round++) {
    const r = await readBatch(next);
    short ||= !r.complete;
    for (const n of r.nodes) if (n?.path) read.set(n.path, n);
    const rows = [...read.values()];
    next = unreadEnds(rows, supersedesEdges(rows, universe));
  }
  return { records: [...read.values()], short: short || next.length > 0 };
}

/** The replacements a claim takes part in, on either side. */
export const replacementsOf = <T extends Dated>(path: string, all: Replacement<T>[]) =>
  all.filter((r) => r.current.path === path || r.replaced.path === path);

/** The params that open the assertion list on one replacement: both records, so the link names
 * exactly one pair even when either record takes part in several. */
export const pairParams = (r: Replacement<Dated>) => ({
  compare: r.replaced.path,
  with: r.current.path,
});

/** The replacement a list should explain. `compare` and `with` name its two records in either
 * order. A link that names only `compare` (older links) reads what replaced that record, else what
 * it replaced. With neither, the newest replacement whose two claims are both among `rows`. */
export function pairFor<T extends Dated>(
  all: Replacement<T>[],
  rows: { path: string }[],
  compare = "",
  other = "",
): Replacement<T> | undefined {
  if (compare && other)
    return all.find(
      (r) =>
        (r.replaced.path === compare && r.current.path === other) ||
        (r.replaced.path === other && r.current.path === compare),
    );
  if (compare)
    return (
      all.find((r) => r.replaced.path === compare) ?? all.find((r) => r.current.path === compare)
    );
  const shown = new Set(rows.map((r) => r.path));
  return all.find((r) => shown.has(r.current.path) && shown.has(r.replaced.path));
}

/** The replacements after `path`, oldest first: what replaced it, what replaced that, and so on.
 * Where two claims replace one, the newest (first in `all`) is followed; a loop stops the walk. */
export function laterThan<T extends Dated>(path: string, all: Replacement<T>[]): Replacement<T>[] {
  const out: Replacement<T>[] = [];
  const seen = new Set([path]);
  for (let at = path; ;) {
    const next = all.find((r) => r.replaced.path === at);
    if (!next || seen.has(next.current.path)) return out;
    out.push(next);
    seen.add((at = next.current.path));
  }
}

/** How many claims a trace of `r` names: its two records and each later replacement. */
export const chainClaims = (r: Replacement<Dated>, later: Replacement<Dated>[]) =>
  new Set([r.replaced.path, r.current.path, ...later.map((l) => l.current.path)]).size;

export type SharedEvidence = {
  /** Both origins resolve to the same source note. */
  sameSource: boolean;
  /** Both origins record the same passage locator in that source. */
  samePassage: boolean;
  /** The recorded quote hashes: equal, different, or not recorded on one side. */
  hash: "same" | "different" | "missing";
};

type Lines = { start: number; end: number };
type Cited = { origin?: Citation; hash?: string | null; lines?: Lines };
/** What two origin citations share. Two citations of one source share a passage only when their
 * resolved line ranges match; while either range is unresolved, only identical locators count.
 * Hashes are compared as recorded; nothing here verifies them. */
export function sharedEvidence(current: Cited, replaced: Cited): SharedEvidence {
  const a = current.origin?.source?.path,
    b = replaced.origin?.source?.path;
  const sameSource = !!a && a === b;
  const x = current.lines,
    y = replaced.lines;
  return {
    sameSource,
    samePassage:
      sameSource &&
      (x && y
        ? x.start === y.start && x.end === y.end
        : !!current.origin?.locator && current.origin.locator === replaced.origin?.locator),
    hash:
      !current.hash || !replaced.hash
        ? "missing"
        : current.hash === replaced.hash
          ? "same"
          : "different",
  };
}

/** The last heading of a locator path ("A > B > 4.1 Pricing"), which names the passage. */
export const passageName = (locator?: string) =>
  locator
    ?.split(/\s+>\s+/)
    .pop()
    ?.trim() || undefined;

const MONTH = new Intl.DateTimeFormat("en-US", { month: "long", timeZone: "UTC" });
const SHORT = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
const time = (value?: string | null) => (value ? Date.parse(value) : NaN);
/** "November" for an ISO date, or undefined when it does not parse. */
export const monthOf = (value?: string | null) =>
  Number.isFinite(time(value)) ? MONTH.format(time(value)) : undefined;
/** "Nov 13" for an ISO date, or undefined when it does not parse. */
export const shortDate = (value?: string | null) =>
  Number.isFinite(time(value)) ? SHORT.format(time(value)) : undefined;

/** The rows an assertion list shows with a comparison pinned. Alone, the comparison lists its two
 * records. Any other filter decides on its own, so the pin never adds a row the filters exclude;
 * `hidden` says the filters left out one or both records, so the comparison cannot lead. */
export function comparisonRows<T extends { path: string }>(
  claims: T[],
  match: (a: T) => boolean,
  filtered: boolean,
  pair?: Replacement<Dated>,
): { rows: T[]; hidden: boolean } {
  const ends = new Set(pair ? [pair.current.path, pair.replaced.path] : []);
  const rows = claims.filter((a) => (filtered ? match(a) : !pair || ends.has(a.path)));
  return { rows, hidden: !!pair && rows.filter((a) => ends.has(a.path)).length < 2 };
}
