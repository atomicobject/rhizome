// Curation: the curator's work in one view. Inbox (files waiting), Check first (AO's ranked list
// of doubts other records rest on), Gaps & drift (what is out of step and what the notes leave
// out), and Suggestions & findings. Contradictions and open questions belong to Decisions.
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
import { PageHead } from "./sheet.tsx";

const DEFAULT = "gaps";
/** Links made before the regroup: both old tabs land on Gaps & drift. */
const ALIASES: Record<string, string> = { review: "gaps", attention: "gaps" };
const positive = (n?: number) => (n ? n : undefined);

export default function Curation() {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const inbox = useInbox();
  const check = useCheckFirst().parsed?.items.length;
  const pending = useReviewDocuments().pending.length;
  const options = [
    {
      value: "inbox",
      label: "Inbox",
      count: inbox.truncated ? undefined : positive(inbox.data?.length),
    },
    { value: "check-first", label: "Check first", count: positive(check) },
    { value: "gaps", label: "Gaps & drift" },
    { value: "suggestions", label: "Suggestions & findings", count: positive(pending) },
  ];
  const raw = typeof params.tab === "string" ? params.tab : DEFAULT;
  const tab = options.some((o) => o.value === raw) ? raw : (ALIASES[raw] ?? DEFAULT);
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
      ) : (
        <GapsTab />
      )}
    </main>
  );
}
