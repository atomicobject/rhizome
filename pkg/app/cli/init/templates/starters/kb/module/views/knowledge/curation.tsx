// Curation: the curator's work in one view. Inbox (files waiting), Check first (a ranked list of
// doubts other records rest on), Gaps & drift (the model's checks, what is out of step and what the
// notes leave out), Suggestions & findings, and Invariant coverage. Contradictions and open
// questions belong to Decisions.
import { useMemo } from "react";
import { usePageNavigation, useViewParams } from "@rhizome/kit";
import {
  CheckFirstTab,
  InboxTab,
  SuggestionsTab,
  useCheckFirst,
  useInbox,
  useReviewDocuments,
} from "./review.tsx";
import { GapsTab } from "./curation-gaps.tsx";
import { CoverageTab } from "./coverage.tsx";
import { ChatTray } from "./chat-action.tsx";
import { PageHead } from "./sheet.tsx";
import { buildScopedInvariantCoverage, useNativeModelSnapshot } from "./lib/modeling.ts";
import type { InvariantCoverageResult, NativeModelSnapshotResult } from "./lib/modeling.ts";

const DEFAULT = "gaps";
/** Links made before the regroup: both old tabs land on Gaps & drift. */
const ALIASES: Record<string, string> = { review: "gaps", attention: "gaps" };
const TABS = ["inbox", "check-first", "gaps", "suggestions", "coverage"];
const positive = (n?: number) => (n ? n : undefined);

/** The snapshot roots the coverage matrix is built from. */
const COVERAGE_ROOTS = ["kbRule", "kbItem", "kbTransition", "kbCheck", "kbClaim"];
/** Invariant coverage from the model snapshot this page reads for its checks, so the tab, its
 * count and the checks come from one read of the model. */
function useSnapshotCoverage(native: NativeModelSnapshotResult): InvariantCoverageResult {
  const {
    loading,
    rules,
    items,
    transitions,
    checks,
    claims,
    selectedProduct,
    registeredProducts,
  } = native;
  const scoped = useMemo(
    () =>
      loading
        ? undefined
        : buildScopedInvariantCoverage(
            {
              kbRule: rules,
              components: items,
              kbTransition: transitions,
              kbCheck: checks,
              kbClaim: claims,
            },
            { selectedProduct, registeredProducts },
          ),
    [loading, rules, items, transitions, checks, claims, selectedProduct, registeredProducts],
  );
  const incomplete = native.incomplete.filter((r) => COVERAGE_ROOTS.includes(r.root));
  return {
    // A failed read has no matrix: no rules read is not the same as no rules recorded.
    data: native.error ? undefined : scoped?.data,
    isNative: native.isNative,
    loading,
    error: native.error,
    truncated: incomplete.length > 0,
    incomplete,
    hasRules: scoped?.hasRules ?? false,
    gapCount: scoped?.gapCount ?? 0,
    query: native.query,
  };
}

export default function Curation() {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const inbox = useInbox();
  const checkFirst = useCheckFirst();
  const check = checkFirst.parsed?.items.length;
  const reviewDocs = useReviewDocuments();
  const pending = reviewDocs.pending.length;
  const hasReviewDocs =
    reviewDocs.suggestions.length > 0 ||
    reviewDocs.findings.length > 0 ||
    (reviewDocs.query.data?.curationDocument.length ?? 0) > 0 ||
    (reviewDocs.query.data?.conflictRegistry.length ?? 0) > 0;
  const native = useNativeModelSnapshot();
  const coverage = useSnapshotCoverage(native);
  const showCoverage = (!coverage.loading && coverage.hasRules) || Boolean(coverage.error);
  const showCheckFirst = !native.isNative || checkFirst.found;
  const showSuggestions = !native.isNative || hasReviewDocs;
  const options = [
    {
      value: "inbox",
      label: "Inbox",
      count: inbox.truncated ? undefined : positive(inbox.data?.length),
    },
    ...(showCheckFirst
      ? [{ value: "check-first", label: "Check first", count: positive(check) }]
      : []),
    {
      value: "gaps",
      label: "Gaps & drift",
      count: native.hasNativeRecords ? positive(native.thinIce?.counts.total) : undefined,
    },
    ...(showSuggestions
      ? [{ value: "suggestions", label: "Suggestions & findings", count: positive(pending) }]
      : []),
    ...(showCoverage
      ? [{ value: "coverage", label: "Invariant coverage", count: positive(coverage.gapCount) }]
      : []),
  ];
  const raw = typeof params.tab === "string" ? params.tab : DEFAULT;
  const resolved = TABS.includes(raw) ? raw : (ALIASES[raw] ?? DEFAULT);
  const tab = options.some((o) => o.value === resolved) ? resolved : DEFAULT;
  return (
    <main className="ak-sheet">
      <PageHead
        title="Curation"
        about="What keeps the knowledge base sound: files to process and records to fix."
        tabs={{
          label: "Curation perspective",
          value: tab,
          options,
          onChange: (value) => setViewParams({ tab: value === DEFAULT ? null : value, item: null }),
        }}
      />
      {tab === "inbox" ? (
        <InboxTab />
      ) : tab === "check-first" ? (
        <CheckFirstTab />
      ) : tab === "suggestions" ? (
        <SuggestionsTab />
      ) : tab === "coverage" ? (
        <CoverageTab coverage={coverage} native={native} />
      ) : (
        <GapsTab native={native} />
      )}
      <ChatTray />
    </main>
  );
}
