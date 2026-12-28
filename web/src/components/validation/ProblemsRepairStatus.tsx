import type { ValidationRepairController } from "../useValidationRepair";
import { errorMessage } from "./ValidationRepairReviewPanel";

/** Connected-transaction consent, staging failures, and stale-validation notices. */
export function RepairNotices({
  repair,
  onIncludeConnected,
  onReviewChanges,
}: {
  repair: ValidationRepairController;
  onIncludeConnected: (actionIds: string[]) => void;
  onReviewChanges?: () => void;
}) {
  const { expansion } = repair;

  return (
    <>
      {expansion && (
        <p className="problems-notice" role="note">
          These fixes belong to a connected transaction with {expansion.actionIds.length} fixes.
          Include all connected fixes to review the complete changes.{" "}
          <button
            type="button"
            className="rz-text-button"
            onClick={() => onIncludeConnected(expansion.actionIds)}
          >
            Include connected fixes and review
          </button>{" "}
          <button type="button" className="rz-text-button" onClick={repair.dismissExpansion}>
            Cancel
          </button>
        </p>
      )}
      {Boolean(repair.error) && (
        <p className="problems-notice" data-tone="risk" role="alert">
          {errorMessage(repair.error)} Your selection is still available.{" "}
          {onReviewChanges && (
            <button type="button" className="rz-text-button" onClick={onReviewChanges}>
              Review drafts
            </button>
          )}
        </p>
      )}
      {repair.changed && (
        <p className="problems-notice" role="status">
          Validation changed. Select the current fixes and create a new review before saving.
        </p>
      )}
    </>
  );
}

/** The repairs selected across findings, and the one step that reviews them together. */
export function RepairActionBar({
  selectedCount,
  hasPlan,
  canStage,
  staging,
  onClear,
  onStage,
}: {
  selectedCount: number;
  hasPlan: boolean;
  canStage: boolean;
  staging: boolean;
  onClear: () => void;
  onStage: () => void;
}) {
  if (selectedCount === 0) return null;

  return (
    <div className="ledger-bar" role="region" aria-label="Selected repairs">
      <span>
        <strong>{selectedCount}</strong> {selectedCount === 1 ? "repair" : "repairs"} selected
        {!hasPlan && (
          <>
            . To preview {selectedCount === 1 ? "it" : "them"}, run <code>rzm validate fix</code>.
          </>
        )}
      </span>
      <button type="button" className="button" onClick={onClear}>
        Clear
      </button>
      {hasPlan && (
        <button
          type="button"
          className="button button--primary"
          disabled={!canStage}
          onClick={onStage}
        >
          {staging ? "Staging…" : `Stage ${selectedCount} ${selectedCount === 1 ? "fix" : "fixes"}`}
        </button>
      )}
    </div>
  );
}
