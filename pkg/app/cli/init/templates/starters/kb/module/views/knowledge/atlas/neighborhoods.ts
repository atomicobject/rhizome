// A dense city's neighborhoods on the Atlas (SPEC-0146 US4): the city-scoped read's result
// (lib/neighborhoods-core.mjs, shared with `reads/neighborhoods.js`) turned into the quarters
// its claims stand in, the lens that chooses them, and what the field guide shows. Nothing here
// touches the world outline. Pure and kit-free so `node --test` can import it.
// @ts-ignore -- plain browser-safe .mjs module shared with Node scripts
import * as core from "../lib/neighborhoods-core.mjs";
import type { ClaimDotVM, Counts, FindingVM } from "../vault/model.ts";
import type { Split } from "./claims.ts";

/** A member row of the city read (MEMBER_SELECTION). */
export type MemberRow = {
  path: string;
  kbId: string | null;
  headline: string | null;
  kind: string | null;
  confidence: string | null;
  createdAt: string | null;
  sensitivity: string | null;
};

type Finding = {
  text: string | null;
  ok: boolean;
  withheld?: boolean;
  problems: { target: string | null; path?: string; reason: string }[];
  citations: { target: string; path: string | null; headline: string | null }[];
};

/** One neighborhood, computed (`computeCity`): live counts over all its eligible members. */
export type Nb = {
  path: string;
  id: string;
  title: string;
  /** The neighborhood's own products, as authored; empty is every product. */
  products?: string[];
  summary: string | null;
  findings: Finding[];
  summarizedAt: string | null;
  membershipStale: boolean;
  memberIds: string[];
  memberPaths: string[];
  memberCount: number;
  newSince: number;
  editedMembers: number;
  restrictedCount: number;
  failingFindings: number;
  kinds: Counts;
  confidence: Counts;
  tooBig: boolean;
  clientWithheld: boolean;
  fresh: boolean;
};

/** A concept's neighborhoods from the city-scoped read (`readConceptNeighborhoods`). */
export type CityNb = {
  concept: string;
  split: boolean;
  eligibleCount: number;
  unassigned: MemberRow[];
  unassignedCount: number;
  neighborhoods: Nb[];
  notes: { id: string; members: string[] }[];
  rows: MemberRow[];
};

export const UNASSIGNED = "unassigned";

/** Claims drawn in the city that are no eligible member of it (withdrawn or superseded). */
export const RETIRED = "retired";

export const WITHHELD: string = core.WITHHELD;

export const TOO_BIG: number = core.TOO_BIG;

export const badgeText: (n: Nb) => string = core.badge;

/** Neighborhoods in sector order: by id hash, so new claims never reorder them. */
export const sectorOrder = (ns: Nb[]): Nb[] => core.sectorOrder(ns);

/** The quarters a split city's claims stand in: its neighborhoods in sector order, then the
 * concept's unassigned claims, then any drawn claim that is no eligible member. Matches the
 * scoped membership used for neighborhood counts and the unassigned list. */
export function splitOf(city: CityNb | null): Split | null {
  if (!city?.split) return null;
  const owner = new Map<string, string>();

  for (const n of city.neighborhoods) for (const id of n.memberIds) owner.set(id, n.id);
  const rows = new Map(city.rows.map((r) => [r.path, r]));

  return {
    order: [
      ...sectorOrder(city.neighborhoods).map((n) => ({ id: n.id, label: n.title, pick: true })),
      { id: UNASSIGNED, label: "Unassigned", pick: true },
      { id: RETIRED, label: "Withdrawn or superseded" },
    ],
    of: (d: ClaimDotVM) => {
      const r = rows.get(d.path);

      if (!r || !core.isEligible(r, city.concept)) return RETIRED;

      return r.kbId ? (owner.get(r.kbId) ?? UNASSIGNED) : UNASSIGNED;
    },
  };
}

export type CityLens = "neighborhoods" | "kind";

/** Which quarters a city shows. Neighborhoods are the default when it has them and its own
 * claims are drawn (`held`); a sampled city stands its marks by kind whatever was asked. */
export function lensFor(city: CityNb | null, held: boolean, want: string) {
  const toggle = !!city?.split;
  const forced = toggle && !held;
  const lens: CityLens = toggle && held && want !== "kind" ? "neighborhoods" : "kind";

  return { toggle, forced, lens };
}

type Problem = NonNullable<FindingVM["citations"][number]["problem"]>;

const PROBLEM = new Map<string, Problem>([
  ["unresolved", "missing"],
  ["not-member", "not-member"],
  ["superseded", "superseded"],
  ["withdrawn", "withdrawn"],
  ["edited", "edited"],
  ["restricted", "restricted"],
]);

type ShownFinding = FindingVM & { withheld?: boolean };

export const FINDING_WITHHELD = "Finding withheld pending client-safe refresh";

/** A finding as the field guide shows it: withheld prose and restricted headlines never
 * reach it, and each failing citation carries its problem. */
export function findingOf(f: Finding): ShownFinding {
  const citations = f.citations.map((c) => {
    // A restricted citation says so first: its headline is withheld whatever else is wrong.
    const reasons = f.problems.filter((p) => p.target === c.target).map((p) => p.reason);
    const problem = reasons.includes("restricted") ? "restricted" : PROBLEM.get(reasons[0] ?? "");

    const out: ShownFinding["citations"][number] = {
      path: c.path ?? c.target,
      title: c.headline ?? (problem === "restricted" ? "A restricted claim" : c.target),
    };

    if (problem) out.problem = problem;

    return out;
  });

  const out: ShownFinding = {
    text: f.withheld || f.text === null ? FINDING_WITHHELD : f.text,
    citations,
  };

  if (f.withheld) out.withheld = true;

  if (f.problems.some((p) => p.reason === "uncited")) out.problem = "uncited";

  return out;
}

/** What a neighborhood's panel shows: its summary or the withheld notice, the freshness badge,
 * and its findings. */
export function nbView(n: Nb) {
  return {
    summary: n.summary,
    withheld: n.clientWithheld,
    badge: badgeText(n),
    stale: !n.fresh,
    findings: n.findings.map(findingOf),
  };
}

/** A neighborhood's members, or the concept's unassigned claims, as rows in claim order. */
export function membersOf(city: CityNb, id: string): MemberRow[] {
  if (id === UNASSIGNED) return city.unassigned;
  const n = city.neighborhoods.find((x) => x.id === id);

  if (!n) return [];
  const want = new Set(n.memberPaths);

  return city.rows.filter((r) => want.has(r.path)).sort((a, b) => (a.path < b.path ? -1 : 1));
}
