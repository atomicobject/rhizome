import type { ViewExecuteResponse } from "../api/types";

type Warning = NonNullable<ViewExecuteResponse["warnings"]>[number];

const LINKS = "Some linked records could not be read, so a title or a status may be missing.";

const CAPPED = "This view reads only part of a large collection, so some records may be missing.";

const PERSON = "Rhizome does not know who you are here, so filters for “me” match nothing.";

/** What each of the server's warnings means to someone reading the list. Null means nothing is wrong. */
const WORDS = new Map<string, string | null>([
  ["current_user_missing", PERSON],
  ["current_user_unavailable", PERSON],
  // The filter or sort still covers every record; it only runs later.
  ["interface_partial_field_residual", null],
  ["target_ambiguous", LINKS],
  ["target_unresolved", LINKS],
  ["node_unresolved", LINKS],
  ["view_filter_cap_bound", CAPPED],
  ["view_kanban_column_unsupported", "This view's column field cannot make a board."],
  [
    "view_kanban_lane_unsupported",
    "This view's lane field cannot make lanes, so the usual ones show.",
  ],
  ["view_relation_hydration_failed", LINKS],
  ["view_relation_resolution_failed", LINKS],
  ["view_residual_constraints_cap_bound", CAPPED],
  ["view_search_cap_bound", CAPPED],
  ["view_sort_cap_bound", CAPPED],
  [
    "view_source_hydration_failed",
    "Some records could not be read, so this list may be incomplete.",
  ],
  [
    "view_source_items_unresolved",
    "Some records could not be read, so this list may be incomplete.",
  ],
  ["view_source_may_be_truncated", CAPPED],
  ["view_source_residual_constraints_after_cap", CAPPED],
]);

/**
 * The warnings of one read in plain words, each said once, with the server's
 * own text for whoever fixes the cause. An unknown code keeps its message.
 */
export function warningsInWords(warnings: readonly Warning[] = []) {
  const byText = new Map<string, Set<string>>();

  for (const { code, message } of warnings) {
    const known = WORDS.get(code);

    if (known === null) continue;
    const text = known ?? message;

    if (!text) continue;
    const details = byText.get(text) ?? new Set();

    if (message && message !== text) details.add(message);
    byText.set(text, details);
  }

  return [...byText].map(([text, details]) => ({ text, details: [...details] }));
}
