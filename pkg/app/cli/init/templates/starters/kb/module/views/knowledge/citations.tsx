// US3 citation states (SPEC-0135): one state per citation, from SPEC-0133's evidence states plus
// whether the cited source's body links the assertion, and "Open in source", which passes the
// assertion as the source view's `assertion` param so the target survives tabs and reloads.
import { sectionStatus } from "@rhizome/kit";
import { markdownLinks } from "@rhizome/kit/markdown";
import { COVERAGE_LABEL, coverage } from "./lib/knowledge.ts";
import { noteBody } from "./lib/locators.ts";
import type { AssertionEvidence } from "./lib/record-scope.ts";
import { citationState, linkedBlock } from "./lib/site.ts";
import type { CitationState } from "./lib/site.ts";
import { useEvidencePassages } from "./record-data.tsx";
import type { useUniverse } from "./record-data.tsx";

type Universe = ReturnType<typeof useUniverse>;

export function useCitationStates(
  evidence: AssertionEvidence | null | undefined,
  { query, universe }: Universe,
) {
  const passages = useEvidencePassages(evidence);
  // Only a citation with a source and no locator reads the source body's links, which resolve
  // against every record. The others never wait for the inventory.
  const links = !!passages.data?.some(({ citation: c }) => c.source && !c.locator);
  const resolve = universe?.resolve;
  const rows =
    evidence && (resolve || !links)
      ? passages.data?.map(({ citation, passage }) => {
          // The source offset of the first authored link to the assertion, found without rendering.
          const at =
            citation.source && !citation.locator && resolve
              ? linkedBlock(
                  markdownLinks(noteBody(citation.source.content)),
                  evidence.a.path,
                  resolve,
                )
              : undefined;
          return {
            citation,
            passage,
            at,
            state: citationState(citation, passage, at !== undefined) as CitationState,
          };
        })
      : undefined;
  return { rows, status: sectionStatus(passages, ...(links ? [query] : [])) };
}
export type CitationStateRow = NonNullable<ReturnType<typeof useCitationStates>["rows"]>[number];

/** What a citation shows inline. */
export function inlineState(row: CitationStateRow) {
  switch (row.state) {
    case "passage":
      return "Recorded passage";
    case "locator":
      return COVERAGE_LABEL[coverage(row.citation, row.passage)];
    case "unresolved":
      return "Source not found";
    default:
      return "No passage recorded";
  }
}
