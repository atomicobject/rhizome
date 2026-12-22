// Replacements: an authored `supersedes` edge between two claims, read as "current replaced
// earlier". Pure, so the list, the record page and Decisions say the same thing.
import type { Assertion } from "./knowledge.ts";
import type { Edge } from "./relations.ts";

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

/** The replacements a claim takes part in, on either side. */
export const replacementsOf = <T extends Dated>(path: string, all: Replacement<T>[]) =>
  all.filter((r) => r.current.path === path || r.replaced.path === path);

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

const MONTH = new Intl.DateTimeFormat("en-US", { month: "long", timeZone: "UTC" });
const SHORT = new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
const time = (value?: string | null) => (value ? Date.parse(value) : NaN);
/** "November" for an ISO date, or undefined when it does not parse. */
export const monthOf = (value?: string | null) =>
  Number.isFinite(time(value)) ? MONTH.format(time(value)) : undefined;
/** "Nov 13" for an ISO date, or undefined when it does not parse. */
export const shortDate = (value?: string | null) =>
  Number.isFinite(time(value)) ? SHORT.format(time(value)) : undefined;
