/** Pure windowing and citation-scope helpers for large Assertions tables. Kit-free so
 * `node --test` can verify pagination, reset, coverage-sort, and disclosure rules directly. */

/** Initial rows rendered and checked for citations on large assertion lists. */
export const ASSERTIONS_PAGE_SIZE = 40;
/** Additional rows revealed per incremental expansion step. */
export const ASSERTIONS_PAGE_STEP = 40;

export type AssertionScopeParts = {
  find: string;
  concept: string;
  assertionKind: string;
  confidence: string;
  gap: string;
  product: string;
  sortKey: string;
  sortDirection: string;
  match?: string;
  compare?: string;
  other?: string;
};

/** Stable key for the current filter/sort/comparison state; changing it resets the row window. */
export function assertionScopeKey(parts: AssertionScopeParts): string {
  return JSON.stringify([
    parts.find,
    parts.concept,
    parts.assertionKind,
    parts.confidence,
    parts.gap,
    parts.product,
    parts.match ?? "",
    parts.compare ?? "",
    parts.other ?? "",
    parts.sortKey,
    parts.sortDirection,
  ]);
}

export type AssertionWindowState = {
  effectiveLimit: number;
  visibleCount: number;
  remaining: number;
  limited: boolean;
  expanded: boolean;
  canStepMore: boolean;
  nextStepCount: number;
  nextLimit: number;
  showPager: boolean;
};

/** Compute bounded window state over the full sorted match count `total`. Printing expands all rows. */
export function assertionWindowState(
  total: number,
  limit: number,
  printing = false,
): AssertionWindowState {
  const clampedTotal = Math.max(0, total);
  const clampedLimit = Math.max(ASSERTIONS_PAGE_SIZE, limit);
  const effectiveLimit = printing ? clampedTotal : Math.min(clampedTotal, clampedLimit);
  const remaining = Math.max(0, clampedTotal - effectiveLimit);
  const limited = !printing && remaining > 0;
  const expanded = !printing && clampedTotal > ASSERTIONS_PAGE_SIZE && !limited;
  const canStepMore = limited && remaining > ASSERTIONS_PAGE_STEP;
  const nextStepCount = Math.min(ASSERTIONS_PAGE_STEP, remaining);
  const nextLimit = Math.min(clampedTotal, effectiveLimit + ASSERTIONS_PAGE_STEP);
  return {
    effectiveLimit,
    visibleCount: effectiveLimit,
    remaining,
    limited,
    expanded,
    canStepMore,
    nextStepCount,
    nextLimit,
    showPager: !printing && clampedTotal > ASSERTIONS_PAGE_SIZE,
  };
}

/** Which rows need citation evidence before rendering the table. Coverage sorting needs every
 * matching row so the global order is exact; comparison panels read only their pair separately;
 * every other table order reads only the rows currently in the visible window. */
export function evidenceRowsForTable<T>(
  rows: readonly T[],
  limit: number,
  sortKey: string,
  hasPanel: boolean,
): T[] {
  if (hasPanel) return [];
  if (sortKey === "sources") return [...rows];
  const bound = Math.min(rows.length, Math.max(ASSERTIONS_PAGE_SIZE, limit));
  return rows.slice(0, bound);
}

/** Canonical deduplicated path list for order-independent citation cache keys. */
export function canonicalEvidencePaths(paths: readonly string[]): string[] {
  return [...new Set(paths)].sort();
}

/** Plain-language disclosure of bounded DOM and citation state for Find, accessibility, and printing. */
export function windowDisclosure(total: number, visibleCount: number, limited: boolean): string {
  const totalText = total.toLocaleString("en-US");
  if (!limited) return `Showing all ${totalText} assertions.`;
  const shownText = visibleCount.toLocaleString("en-US");
  return `Showing ${shownText} of ${totalText} assertions. Search and filters cover all ${totalText}. Choose Show all to use browser Find or print every citation.`;
}
