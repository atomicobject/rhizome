// Curation: the curator's work in one view, as four tabs. Inbox (files waiting), Check first
// (AO's ranked list of doubts other records rest on), Gaps & drift (structural gaps and sync
// drift), and Suggestions & findings. Contradictions and open questions belong to Decisions.
import { usePageNavigation, useViewParams } from "@rhizome/kit";
import { AreaHeader, AreaTabs } from "./area-tabs.tsx";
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
import { useInvariantCoverage, useNativeModelSnapshot } from "./lib/modeling.ts";
import "./areas.css";

const DEFAULT = "gaps";
/** Links made before the regroup: both old tabs land on Gaps & drift. */
const ALIASES: Record<string, string> = { review: "gaps", attention: "gaps" };
const BODIES: Record<string, () => JSX.Element> = {
  inbox: InboxTab,
  "check-first": CheckFirstTab,
  gaps: GapsTab,
  suggestions: SuggestionsTab,
  coverage: CoverageTab,
};
const positive = (n?: number) => (n ? n : undefined);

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
  const coverage = useInvariantCoverage();
  const native = useNativeModelSnapshot();
  const showCoverage = (!coverage.loading && coverage.hasRules) || Boolean(coverage.error);
  const showCheckFirst = !native.isNative || checkFirst.found;
  const showSuggestions = !native.isNative || hasReviewDocs;
  const options = [
    { value: "inbox", label: "Inbox", count: inbox.truncated ? undefined : positive(inbox.data?.length) },
    ...(showCheckFirst ? [{ value: "check-first", label: "Check first", count: positive(check) }] : []),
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
  const resolved = BODIES[raw] ? raw : (ALIASES[raw] ?? DEFAULT);
  const tab = options.some((o) => o.value === resolved) ? resolved : DEFAULT;
  const Body = BODIES[tab];
  return (
    <>
      <div className="ak-page ak-tabs-bar">
        <AreaHeader title="Curation">
          {native.isNative
            ? "Keeping the KB sound: inbox files, computed graph checks, and invariant coverage."
            : "Keeping the KB sound: what is waiting, what to check first, gaps and drift, suggestions."}
        </AreaHeader>
        <AreaTabs
          label="Curation perspective"
          value={tab}
          onChange={(value: string) => setViewParams({ tab: value === DEFAULT ? null : value })}
          options={options}
        />
      </div>
      <Body />
      <ChatTray />
    </>
  );
}
