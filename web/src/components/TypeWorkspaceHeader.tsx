import type { ReactNode } from "react";
import type { ValidationHealth } from "../api/types";
import { ViewHeader } from "./ConfiguredViewHeader";
import { ValidationIssueBadge } from "./validation/ValidationIssueBadge";

export type TypeWorkspaceHeaderProps = {
  /** Resolved type or interface name. */
  typeName: string;
  /** Display label (falls back to typeName if empty). */
  label: string;
  /** "Type", "Interface", or other kind text; it links to the ontology type. */
  eyebrow: string;
  description?: string | null;
  /** Null while the counts are unknown (loading or failed); renders a dash, never a zero. */
  totalNotes: number | null;
  issueCount: number | undefined;
  validationHealth?: ValidationHealth;
  meanRelations: number | null;
  viewSelector?: ReactNode;
  onOpenIssues?: () => void;
  /**
   * False for All notes and display groups, and for every type or interface
   * view but Overview: a collection view fills the count slot with its own
   * row count. The collection issues badge stays either way.
   */
  showStats?: boolean;
  /** Slots a collection view below fills with its count and its Filter, Display, and Find. */
  countRef?: (element: HTMLElement | null) => void;
  toolsRef?: (element: HTMLElement | null) => void;
  /** Slots a framed view below fills: the info tip's subtitle (else `eyebrow`), and its own tools. */
  subtitleRef?: (element: HTMLElement | null) => void;
  tabToolsRef?: (element: HTMLElement | null) => void;
};

/** The type, interface, group, or All notes header: the shared header line. */
export function TypeWorkspaceHeader({
  typeName,
  label,
  eyebrow,
  description,
  totalNotes,
  issueCount,
  validationHealth = "never_checked",
  meanRelations,
  viewSelector,
  onOpenIssues,
  showStats = true,
  countRef,
  toolsRef,
  subtitleRef,
  tabToolsRef,
}: TypeWorkspaceHeaderProps) {
  return (
    <ViewHeader
      className="type-workspace-header"
      title={label || typeName || "Untitled type"}
      titleHint={label || typeName}
      // A type's collection view fills the count slot with its own rows; All notes
      // shows the vault's note count, since its Briefing reports none.
      count={showStats ? (totalNotes ?? "—") : !typeName ? (totalNotes ?? undefined) : undefined}
      countRef={countRef}
      // A type's Briefing has no rows to count; it shows the type's record count.
      countFallback={typeName && totalNotes !== null ? String(totalNotes) : undefined}
      about={
        <>
          {description && <span>{description}</span>}
          {typeName && (
            <a
              href={`/ontology/type/${encodeURIComponent(typeName)}`}
              aria-label={`View ontology type ${typeName}`}
            >
              {eyebrow}: {typeName}
            </a>
          )}
          {!typeName && (
            <span
              className="view-header__subtitle"
              ref={subtitleRef}
              data-fallback={eyebrow || undefined}
            />
          )}
          {showStats && (
            <span className="view-header__fact" title="Average relations per note">
              <span>{meanRelations ?? "—"}</span> avg links
            </span>
          )}
        </>
      }
      facts={
        <ValidationIssueBadge
          count={issueCount ?? 0}
          health={validationHealth}
          label={`Validation issues in ${label}`}
          onClick={onOpenIssues}
          showUnit
        />
      }
      toolsRef={toolsRef}
      tabs={viewSelector}
      tabToolsRef={tabToolsRef}
    />
  );
}
