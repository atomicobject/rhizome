// The Atlas past the claim cap (SPEC-0145 US6): too many claims to load, so the map draws a
// sample of them instead, one mark for every `per` claims, taken from the outline's counts
// alone. A sampled mark is a stand-in claim: it has its place's kinds and footings in their
// true shares, goes through the same placing and drawing as a real one, and gives way to the
// real claims of any place loaded on its own. Pure and kit-free so `node --test` can import it.
import type { ClaimDotVM, Counts, VaultOutline } from "../vault/model.ts";
import { hash } from "./geometry.ts";

/** About how many marks a sampled atlas draws. */
export const SAMPLE_MARKS = 2500;

/** A sampled mark stands for claims; it is not one, so it has no headline and cannot be opened. */
export const isSample = (d: { path: string }) => d.path.startsWith("~");

/** Claims each mark stands for: 1 while the KB fits under the cap, else the smallest of 1, 2,
 * 5, 10, 20, 50... that keeps the map to about `SAMPLE_MARKS` marks. */
export function perFor(total: number, cap: number, budget = SAMPLE_MARKS) {
  if (total <= cap) return 1;

  for (let ten = 1; ; ten *= 10)
    for (const m of [1, 2, 5]) if (total / (m * ten) <= budget) return m * ten;
}

/** Countryside claims (those naming no concept) by home area, then kind, then confidence. The
 * key "" holds a missing value: no home area, kind or confidence. */
export type Wild = Map<string, Record<string, Counts>>;

/** Grouped counts keyed [home, wild, kind, confidence] as countryside counts by home area. */
export function wildOf(groups: { values: string[][]; count: number }[]): Wild {
  const out: Wild = new Map();

  for (const g of groups) {
    const [home, , kind, confidence] = g.values.map((v) => v[0] ?? "");
    const kinds = out.get(home) ?? out.set(home, {}).get(home)!;

    (kinds[kind] ??= {})[confidence] = (kinds[kind][confidence] ?? 0) + g.count;
  }

  return out;
}

/** One sampled claim for every `per` in `cells`, each cell keeping its share: a walk through
 * the cells in a fixed order that marks every `per`-th claim, starting at a seeded offset, so
 * a cell gets its share rounded down or up and a small place gets a mark as often as it is
 * owed one. Returns each picked cell's index, in order. */
export function pick(counts: number[], per: number, seed: string): number[] {
  const out: number[] = [];
  let next = ((hash(seed) % 1000) / 1000) * per;
  let run = 0;

  counts.forEach((n, i) => {
    run += Math.max(0, n);

    for (; next < run; next += per) out.push(i);
  });

  return out;
}

const keys = (o: object) => Object.keys(o).sort();

/** The sampled claims of a whole outline: each city's from its concept's kinds and footings
 * (taken as independent, which the outline's counts are), each area's countryside from `wild`
 * when it has been read. A risk is open in its region's share of open risks. */
export function sampleClaims(
  outline: Pick<VaultOutline, "areas" | "concepts">,
  homeOf: (conceptId: string) => string | null,
  wild: Wild | null,
  per: number,
): ClaimDotVM[] {
  const out: ClaimDotVM[] = [];
  const areas = new Map(outline.areas.map((a) => [a.id, a]));

  // The share of an area's risks still open, read from the nearest area that has any.
  const openShare = (areaId: string | null) => {
    for (let a = areaId ? areas.get(areaId) : undefined; a; a = areas.get(a.parentId ?? "")) {
      const risks = a.stats.byKind.risk ?? 0;

      if (risks > 0) return Math.min(1, a.stats.openRisks / risks);
    }

    return 1;
  };

  const place = (
    id: string,
    homeId: string | null,
    conceptId: string | null,
    cells: { kind: string; confidence: string; n: number }[],
  ) => {
    const picked = pick(
      cells.map((c) => c.n),
      per,
      id,
    );
    const risks = picked.filter((i) => cells[i].kind === "risk").length;
    const open = Math.round(risks * openShare(homeId));
    let risk = 0;

    picked.forEach((i, at) => {
      const { kind, confidence } = cells[i];

      out.push({
        path: `~${id}#${at}`,
        title: "",
        kind: kind || null,
        confidence: confidence || null,
        createdAt: null,
        sensitivity: null,
        status: kind === "risk" && risk++ >= open ? "closed" : null,
        sourceId: null,
        conceptIds: conceptId ? [conceptId] : [],
        tags: [],
        products: [],
        areaIds: homeId ? [homeId] : [],
        homeId,
      });
    });
  };

  for (const c of outline.concepts) {
    if (c.members <= 0) continue;
    const all = Object.values(c.byConfidence).reduce((n, v) => n + v, 0) || 1;

    place(
      c.id,
      homeOf(c.id),
      c.id,
      keys(c.byKind).flatMap((kind) =>
        keys(c.byConfidence).map((confidence) => ({
          kind,
          confidence,
          n: (c.byKind[kind] * c.byConfidence[confidence]) / all,
        })),
      ),
    );
  }

  for (const home of [...(wild?.keys() ?? [])].sort()) {
    const kinds = wild!.get(home)!;

    place(
      `land:${home}`,
      home || null,
      null,
      keys(kinds).flatMap((kind) =>
        keys(kinds[kind]).map((confidence) => ({ kind, confidence, n: kinds[kind][confidence] })),
      ),
    );
  }

  return out;
}
