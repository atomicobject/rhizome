import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";

import {
  ApiError,
  applyValidationRepairReview,
  createValidationRepairReview,
  getValidationRepairReview,
} from "../api/publicClient";
import { isJsonObject, isString, isStringArray } from "../api/parse";
import { isValidationSnapshotQuery, queryKeys } from "../api/queryKeys";
import type {
  ValidateEnvelope,
  ValidationRepairApplyResponse,
  ValidationRepairReview,
  ValidationRepairReviewApplyRequest,
} from "../api/types";

const reviewKey = "rhizome:validation-repair-review";

export function usePublishedValidationRepair(envelope?: ValidateEnvelope | null) {
  const snapshot = envelope?.snapshot;

  const current =
    snapshot &&
    envelope?.status === "ok" &&
    !envelope.refreshPending &&
    envelope.generation === envelope.publishedGeneration &&
    snapshot.generation === envelope.generation &&
    !snapshot.staleReason;

  return useValidationRepair(current ? snapshot.generation : null, snapshot?.repairPlanFingerprint);
}

function hasAuthority(review: ValidationRepairReview) {
  return Boolean(
    review.id?.trim() &&
    review.generation > 0 &&
    review.summaryFingerprint?.trim() &&
    review.planFingerprint?.trim() &&
    review.selectionFingerprint?.trim(),
  );
}

export function useValidationRepair(generation: number | null, summaryFingerprint?: string) {
  const queryClient = useQueryClient();
  const [review, setReview] = useState<ValidationRepairReview | null>(null);
  const [result, setResult] = useState<ValidationRepairApplyResponse | null>(null);
  const [busy, setBusy] = useState<"stage" | "apply" | "restore" | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const [changed, setChanged] = useState(false);

  const [recoveryFailed, setRecoveryFailed] = useState(false);

  const [expansionRequest, setExpansionRequest] = useState<{
    generation: number;
    fingerprint: string;
    actionIds: string[];
  } | null>(null);

  const expansion =
    expansionRequest?.generation === generation &&
    expansionRequest.fingerprint === summaryFingerprint
      ? expansionRequest
      : null;

  const recoverReview = useCallback(
    async (stored: ValidationRepairReview, signal?: AbortSignal) => {
      setBusy("restore");
      setError(null);
      setRecoveryFailed(false);

      try {
        const next = await getValidationRepairReview(stored.id, { signal });

        if (signal?.aborted) return;

        if (next.id !== stored.id || next.vaultIdentity !== stored.vaultIdentity) {
          throw new Error("The server returned a different fix review.");
        }

        if (next.state === "pending" && !hasAuthority(next)) {
          throw new Error("The server could not verify this fix review.");
        }

        setReview(next);
        setChanged(next.state === "stale");
      } catch (cause) {
        if (signal?.aborted) return;

        if (cause instanceof ApiError && (cause.status === 404 || cause.status === 410)) {
          if (stored.state === "applied" || stored.state === "failed") return;
          setReview({
            ...stored,
            state: "stale",
            staleReason:
              "The server restarted or no longer has this review. Stage these fixes again.",
          });
          setChanged(true);
        } else {
          setError(normalizeError(cause));
          setRecoveryFailed(true);
        }
      } finally {
        if (!signal?.aborted) setBusy(null);
      }
    },
    [],
  );

  useEffect(() => {
    let stored: ValidationRepairReview | null = null;

    try {
      const raw = window.sessionStorage.getItem(reviewKey);
      const parsed: unknown = raw ? JSON.parse(raw) : null;

      if (
        isJsonObject(parsed) &&
        isString(parsed.id) &&
        isString(parsed.vaultIdentity) &&
        isStringArray(parsed.actionIds) &&
        isStringArray(parsed.transactionIds) &&
        isStringArray(parsed.affectedPaths) &&
        Array.isArray(parsed.preview)
      ) {
        // SAFETY: cached reviews are display-only until GET replaces them, including older entries.
        stored = parsed as ValidationRepairReview;
      }
    } catch {
      setError(new Error("Saved fix review recovery data is unreadable."));
    }

    if (!stored) return;
    const controller = new AbortController();
    setReview(stored);
    void recoverReview(stored, controller.signal);

    return () => controller.abort();
  }, [recoverReview]);

  useEffect(() => {
    if (!review) return;

    try {
      window.sessionStorage.setItem(reviewKey, JSON.stringify(review));
    } catch {
      setError(new Error("Fix review recovery could not be saved in this browser."));
    }
  }, [review]);

  const pending = review?.state === "pending" && !busy && !recoveryFailed;

  const canApply =
    pending &&
    hasAuthority(review) &&
    review.generation === generation &&
    review.summaryFingerprint === summaryFingerprint;

  useEffect(() => {
    if (!pending || generation === null) return;
    const summaryChanged = summaryFingerprint && review.summaryFingerprint !== summaryFingerprint;

    if (review.generation === generation && !summaryChanged) return;
    setReview({
      ...review,
      state: "stale",
      staleReason: "Validation changed after this review was created. Stage these fixes again.",
    });
    setChanged(true);
  }, [generation, pending, summaryFingerprint, review]);

  const stage = async (actionIds: string[]) => {
    if (busy || review || !generation || !summaryFingerprint || actionIds.length === 0) return null;
    setExpansionRequest(null);
    setBusy("stage");
    setError(null);
    setResult(null);

    try {
      const next = await createValidationRepairReview({
        generation,
        planFingerprint: summaryFingerprint,
        actionIds,
      });

      if (next.state === "pending" && !hasAuthority(next)) {
        throw new Error("The server could not verify this fix review.");
      }

      setReview(next);
      setChanged(false);

      return next;
    } catch (cause) {
      if (
        cause instanceof ApiError &&
        cause.code === "REPAIR_TRANSACTION_INCOMPLETE" &&
        isJsonObject(cause.details) &&
        isStringArray(cause.details.requiredActionIds)
      ) {
        setExpansionRequest({
          generation,
          fingerprint: summaryFingerprint,
          actionIds: [...new Set([...actionIds, ...cause.details.requiredActionIds])],
        });

        return null;
      }

      if (cause instanceof ApiError && isJsonObject(cause.details)) {
        // SAFETY: the typed repair error envelope mirrors the success fields checked below.
        const details = cause.details as Partial<ValidationRepairApplyResponse>;

        if (details.review?.id) setReview(details.review);

        if (details.review && details.result) {
          setResult({
            review: details.review,
            result: details.result,
            execution: details.execution,
          });
        }
      }

      setError(normalizeError(cause));
      throw cause;
    } finally {
      setBusy(null);
    }
  };

  const apply = async (confirmations: ValidationRepairReviewApplyRequest["confirmations"]) => {
    if (!canApply) return null;
    setBusy("apply");
    setError(null);

    try {
      const next = await applyValidationRepairReview(review.id, {
        generation: review.generation,
        planFingerprint: review.planFingerprint,
        selectionFingerprint: review.selectionFingerprint,
        confirmations,
      });

      setReview(next.review);
      setResult(next);
      await queryClient.invalidateQueries({
        queryKey: queryKeys.validationAll(),
        predicate: (query) => !isValidationSnapshotQuery(query),
      });

      return next;
    } catch (cause) {
      if (cause instanceof ApiError && isJsonObject(cause.details)) {
        // SAFETY: the typed repair error envelope mirrors the success fields checked below.
        const details = cause.details as Partial<ValidationRepairApplyResponse>;

        if (details.review?.id) setReview(details.review);

        if (details.review && details.result) {
          setResult({
            review: details.review,
            result: details.result,
            execution: details.execution,
          });
        }
      }

      setError(normalizeError(cause));
      throw cause;
    } finally {
      setBusy(null);
    }
  };

  return {
    review,
    result,
    busy,
    error,
    changed,
    canApply,
    canStage: Boolean(generation && summaryFingerprint),
    expansion,
    dismissExpansion: () => setExpansionRequest(null),
    recoveryFailed,
    retryRecovery: () => {
      if (review && recoveryFailed && !busy) void recoverReview(review);
    },
    stage,
    apply,
    close: () => {
      if (busy) return;
      setReview(null);
      setRecoveryFailed(false);
      setError(null);

      try {
        window.sessionStorage.removeItem(reviewKey);
      } catch {
        setError(new Error("The saved fix review could not be removed from this browser."));
      }
    },
    clearError: () => setError(null),
  };
}

export type ValidationRepairController = ReturnType<typeof useValidationRepair>;

function normalizeError(cause: unknown) {
  return cause instanceof Error ? cause : new Error("The repair request failed.");
}
