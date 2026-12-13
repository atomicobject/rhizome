// A type's Table limited to named records for one visit, such as the type
// Briefing's "Open these 3 in Table". The note paths ride on the workspace URL
// as the view param `records`, one per line, so Back and a restored tab return
// to the same rows; the Table adds them to its query as a filter it never
// saves as a preference.
import type { ViewExecuteRequest } from "../api/types";

type ViewFilterSpec = NonNullable<ViewExecuteRequest["filters"]>[number];

export const RECORDS_PARAM = "records";

// Under the Notes route's 2048-character bound on all view params together.
const RECORDS_MAX_LENGTH = 1500;

/** The `openView` params that limit a Table to `paths`; none when they would not fit on the URL. */
export function recordsParams(paths: readonly string[]): Record<string, string> | undefined {
  const value = [...new Set(paths.filter((path) => path.trim()))].join("\n");

  return value && encodeURIComponent(value).length <= RECORDS_MAX_LENGTH
    ? { [RECORDS_PARAM]: value }
    : undefined;
}

/** The records a location's view params name, in order and once each. */
export function recordsFromViewParams(viewParams: string | null | undefined): string[] {
  const value = new URLSearchParams(viewParams ?? "").get(RECORDS_PARAM) ?? "";

  return [...new Set(value.split("\n").filter((path) => path.trim()))];
}

/** The filter that keeps only `paths`' rows. */
export const recordsFilter = (paths: readonly string[]): ViewFilterSpec => ({
  field: "path",
  op: "in",
  values: [...paths],
});

/** The current Notes URL without the records limit, as Back's next entry. */
export function withoutRecords(href: string) {
  const url = new URL(href, window.location.origin);
  url.searchParams.delete(RECORDS_PARAM);

  return `${url.pathname}${url.search}${url.hash}`;
}
