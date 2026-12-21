import type { ValidationIssueGroup } from "../../api/types";
import { checkLabel, issueLabel } from "./issueLabels";

/** A kind (check and code) or one of its variants; null selects every issue. */
export type KindSelection = { check: string; code?: string; variant?: string } | null;

export type KindRow = {
  key: string;
  selection: KindSelection;
  label: string;
  /** Kind rows: the variant they collapsed into, else their check. */
  meta?: string;
  count: number;
  /** Issues with a repair the browser can stage. */
  fixable: number;
  nested: boolean;
  /** The issue kind's label and code, for the findings header. */
  kindLabel: string;
  code?: string;
  check?: string;
  variantLabel?: string;
};

export function kindSelectionKey(selection: KindSelection) {
  return selection
    ? JSON.stringify([selection.check, selection.code ?? "", selection.variant ?? ""])
    : "all";
}

const sum = (groups: ValidationIssueGroup[], field: "issueCount" | "applicableRepairCount") =>
  groups.reduce((total, group) => total + group[field], 0);

/**
 * Rows in display order: All, then each kind with its variants nested.
 * A kind whose only issues share one variant collapses into a single row.
 */
export function kindRows(groups: ValidationIssueGroup[]): KindRow[] {
  const kinds = new Map<string, ValidationIssueGroup[]>();

  for (const group of groups) {
    const id = `${group.check}\u0000${group.code ?? ""}`;
    kinds.set(id, [...(kinds.get(id) ?? []), group]);
  }

  const all: KindRow = {
    key: "all",
    selection: null,
    label: "All issues",
    kindLabel: "All issues",
    count: sum(groups, "issueCount"),
    fixable: sum(groups, "applicableRepairCount"),
    nested: false,
  };

  return [
    all,
    ...[...kinds.values()].flatMap((members) => {
      const [first] = members;
      const { check, code } = first;
      // Code-less kinds group by check, as their issues have nothing finer.
      const kindLabel = issueLabel(code ?? check);
      const variants = members.filter((group) => group.variant);

      const row = (selection: NonNullable<KindSelection>, fields: Partial<KindRow>): KindRow => ({
        key: kindSelectionKey(selection),
        selection,
        label: kindLabel,
        kindLabel,
        code,
        check,
        count: sum(members, "issueCount"),
        fixable: sum(members, "applicableRepairCount"),
        nested: false,
        ...fields,
      });

      if (members.length === 1 && first.variant) {
        return [
          row(
            { check, code, variant: first.variant.key },
            { meta: first.variant.label, variantLabel: first.variant.label },
          ),
        ];
      }

      // The server rolls variants past its per-code limit into one row.
      const rollup = members.find((group) => group.otherVariants);

      return [
        row({ check, code }, { meta: checkLabel(check) }),
        ...variants.map((group) =>
          row(
            { check, code, variant: group.variant?.key },
            {
              label: group.variant?.label ?? "",
              variantLabel: group.variant?.label,
              count: group.issueCount,
              fixable: group.applicableRepairCount,
              nested: true,
            },
          ),
        ),
        ...(rollup
          ? [
              row(
                { check, code },
                {
                  key: `more:${kindSelectionKey({ check, code })}`,
                  label: `${rollup.otherVariants} more cases`,
                  count: rollup.issueCount,
                  fixable: rollup.applicableRepairCount,
                  nested: true,
                },
              ),
            ]
          : []),
      ];
    }),
  ];
}
