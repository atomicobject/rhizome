// A claim and the claim that replaced it, side by side: the earlier one on the left and the later
// one on the right, each as it reads anywhere else, under one line that says which came later, what
// the decision log records about them, and whether they cite the same words. Every word comes from
// the records, their sources, the authored `supersedes` links and the log entry naming both.
import { Answer } from "@rhizome/kit";
import { useQuery } from "@tanstack/react-query";
import type { Assertion } from "./lib/knowledge.ts";
import { logEntryKey, loggedReplacement, parseLog } from "./lib/decisions.ts";
import type { LoggedReplacement } from "./lib/decisions.ts";
import { readVaultText } from "./lib/passage.ts";
import { makeResolver } from "./lib/relations.ts";
import { laterThan, sharedEvidence, shortDate } from "./lib/replacements.ts";
import type { Replacement } from "./lib/replacements.ts";
import type { OAssertion, Site } from "./lib/site.ts";
import { ClaimLeaf, LeafLink, PageLink } from "./leaves.tsx";
import { LOG } from "./decisions-parts.tsx";
import { DateValue } from "./parts.tsx";
import { useAssertionEvidence, useEvidencePassages } from "./record-data.tsx";
import { productSlug } from "./site/data.tsx";

type Logged = LoggedReplacement & { path: string; product?: string };
/** The decision log entry that links both records: the vault's log, then each of their products'
 * logs. Null when no entry names both. */
function useLogged(r: Replacement) {
  const products = [
    ...new Set([...(r.current.products ?? []), ...(r.replaced.products ?? [])]),
  ].filter(productSlug);
  return useQuery({
    queryKey: ["kb", "decision-log-entry", r.current.path, r.replaced.path, products.join(",")],
    queryFn: async (): Promise<Logged | null> => {
      const resolve = makeResolver(
        [r.current, r.replaced].map((a) => ({ key: a.path, kbId: a.kbId, notePath: a.path })),
      );
      const files = [
        { path: LOG, product: undefined },
        ...products.map((product) => ({ path: `products/${product}/${LOG}`, product })),
      ];
      for (const file of files) {
        const text = await readVaultText(file.path).catch(() => undefined);
        const found =
          text &&
          loggedReplacement(parseLog(text), (t) => resolve(t), r.current.path, r.replaced.path);
        if (found) return { ...found, ...file };
      }
      return null;
    },
    staleTime: 60_000,
  });
}

/** A claim's origin citation, and the lines its passage was found at. */
function useOrigin(path: string) {
  const evidence = useAssertionEvidence(path);
  const passages = useEvidencePassages(evidence.data);
  const row = passages.data?.find((p) => p.citation.origin);
  return {
    origin: row?.citation,
    lines:
      row?.passage.status === "resolved"
        ? { start: row.passage.startLine, end: row.passage.endLine }
        : undefined,
  };
}

/** One sentence that ends once, whatever the stored words end with. */
const stop = (text: string) => `${text.trim().replace(/[.\s]+$/, "")}.`;

export function Comparison({
  r,
  all,
  site,
}: {
  r: Replacement;
  /** Every recorded replacement, so a pair whose later claim was itself replaced says so. */
  all: Replacement[];
  site: Site;
}) {
  const logged = useLogged(r);
  const shared = sharedEvidence(useOrigin(r.current.path), useOrigin(r.replaced.path));
  const later = laterThan(r.current.path, all);
  const next = later[0];
  const head = later.at(-1)?.current;
  const others = all.filter((x) => x !== r);
  const entry = logged.data;
  const side = (a: Assertion, position: string) => (
    <ClaimLeaf
      key={a.path}
      claim={{ ...(site.byPath.get(a.path) as OAssertion | undefined), ...a }}
      site={site}
      all={others}
      facts={[{ label: "Position", value: position }]}
      keys={false}
    />
  );
  const since = shortDate(r.current.validFrom);
  return (
    <>
      <Answer verdict={next ? "Neither holds now." : "The later one replaced the earlier one."}>
        {next && (
          <>
            <LeafLink record={next.current} /> replaced the later one
            {next.current.validFrom && (
              <>
                {" "}
                on <DateValue value={next.current.validFrom} short />
              </>
            )}
            {head !== next.current && (
              <>
                , and <LeafLink record={head!} /> is the latest
              </>
            )}
            .{" "}
          </>
        )}
        {entry && (
          <>
            {entry.rejected
              ? `The decision log ruled the earlier one out: ${stop(entry.rejected)}`
              : "The decision log names both."}{" "}
            <PageLink
              view="kb.decisions"
              params={{
                tab: "log",
                item: logEntryKey(entry.entry),
                ...(entry.product ? { product: entry.product } : {}),
              }}
            >
              Read the entry
            </PageLink>
            .{" "}
          </>
        )}
        {shared.samePassage
          ? "Both cite the same passage, so only the recorded replacement tells them apart."
          : shared.sameSource && "Both cite one source, at different passages."}
      </Answer>
      <div className="ak-versus" role="group" aria-label="Earlier and later claim">
        {side(r.replaced, since ? `Earlier, until ${since}` : "Earlier")}
        {side(
          r.current,
          next
            ? "Later, replaced since"
            : `Later, replaces the earlier one${since ? ` from ${since}` : ""}`,
        )}
      </div>
    </>
  );
}
